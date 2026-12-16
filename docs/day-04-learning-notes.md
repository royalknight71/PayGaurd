# PayGuard — Day 4 Learning & Interview Notes

This guide explains how PayGuard's Day 4 Levenshtein fuzzy duplicate detection engine works in actual code (`internal/detection/levenshtein.go`, `internal/detection/fuzzy.go`, `internal/detection/repository.go`, `internal/detection/service.go`, and `internal/http/handlers/detection.go`) and prepares you for SDE Intern / SDE-1 technical interviews on Dynamic Programming, space optimization, Unicode handling, candidate blocking, and FinTech duplicate detection trade-offs.

---

## Part 1: Core Concepts in Day 4 Implementation

### 1. Exact Matching vs. Fuzzy Matching
- **Day 3 Exact Matching (`exact.go`):** Groups transactions with identical `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)`. Fast ($O(N)$ average), high precision, zero time-window limit, but misses human typing errors such as `INV-1001` vs. `INV-1007` or `INV-2001` vs. `INV-20001`.
- **Day 4 Fuzzy Matching (`fuzzy.go`):** Keeps `(VendorID, Currency, AmountMinor)` identical, adds a `30`-day time window, excludes exact normalized matches, and uses Levenshtein edit distance to catch small character typos (`edit_distance` in `{1, 2}` and similarity $\ge 80\%$).

### 2. Levenshtein Distance
Levenshtein distance is the minimum number of single-character edits needed to transform string `a` into string `b`.

### 3. Insertion, Deletion, and Substitution
Standard Levenshtein distance supports three operations (each costing `1`):
- **Insertion:** `"INV2001"` $\rightarrow$ `"INV20001"` (insert `'0'`, distance `1`).
- **Deletion:** `"INV20001"` $\rightarrow$ `"INV2001"` (delete `'0'`, distance `1`).
- **Substitution:** `"INV1001"` $\rightarrow$ `"INV1007"` (replace `'1'` with `'7'`, distance `1`).

Note: PayGuard implements **standard** Levenshtein distance, not Damerau-Levenshtein—so an adjacent character swap (`"AB"` $\rightarrow$ `"BA"`) costs `2` (one deletion + one insertion, or two substitutions), not `1`.

### 4. Dynamic Programming Recurrence
Let `dp[i][j]` represent the minimum edit distance between the first `i` runes of `a` (`a[:i]`) and the first `j` runes of `b` (`b[:j]`):

```text
dp[i][j] = min(
    dp[i-1][j] + 1,                  // delete a[i-1]
    dp[i][j-1] + 1,                  // insert b[j-1]
    dp[i-1][j-1] + substitutionCost  // match (0) or substitute (1)
)
```

where `substitutionCost = 0` if `ra[i-1] == rb[j-1]`, and `1` otherwise.

### 5. Base Cases
- `dp[i][0] = i`: converting a prefix of length `i` into an empty string requires `i` deletions.
- `dp[0][j] = j`: converting an empty string into a prefix of length `j` requires `j` insertions.

### 6. DP Matrix Construction (Example: `"INV1001"` vs. `"INV1007"`)
At `(i=7, j=7)`, the first 6 characters match along the diagonal (`dp[6][6] = 0`), and at the last character `'1' != '7'`, `dp[7][7] = min(dp[6][7]+1, dp[7][6]+1, dp[6][6]+1) = 1`.

### 7. Rolling-Row Space Optimization
Because row `i` only reads from row `i-1` (`prev`) and the previous cell of row `i` (`curr[j-1]`), `levenshteinDistanceRunes` (`internal/detection/levenshtein.go`) does **not** allocate a full $(m+1) \times (n+1)$ 2D matrix:
- First, it swaps `ra` and `rb` if `len(ra) < len(rb)` so `rb` is always the shorter slice (`n = min(m, n)`).
- It allocates two 1D integer slices `prev` and `curr` of length `min(m, n) + 1` ($O(\min(m, n))$ DP working space).
- After each outer loop iteration, `prev, curr = curr, prev` swaps the slice headers in $O(1)$ without re-allocating memory.

### 8. Unicode Code Points (`[]rune`) vs. UTF-8 Bytes
In Go, `len(s)` and `s[i]` operate on raw **UTF-8 bytes**, not logical characters. Multi-byte characters like `'₹'` (3 bytes) or `'é'` (2 bytes) would distort edit distances and string lengths if indexed as bytes. PayGuard converts both strings to `[]rune` (`O(m + n)` temporary rune storage) and uses `utf8.RuneCountInString` consistently for length checks, DP, and similarity math.

### 9. Similarity Calculation
Normalized similarity is defined as:

```text
similarity = 1 - distance / max(lenA, lenB)
```

For alert `detection_details` JSON (`SimilarityPercent`), PayGuard expresses it as a percentage rounded to 2 decimal places:
- `INV1001` vs. `INV1007` (length `7`, distance `1`): $1 - 1/7 = 85.71\%$
- `INV2001` vs. `INV20001` (length `8`, distance `1`): $1 - 1/8 = 87.50\%$
- `INV1001` vs. `INV1010` (length `7`, distance `2`): $1 - 2/7 = 71.43\%$ (rejected)
- `ABCD1` vs. `ABCD2` (length `5`, distance `1`): $1 - 1/5 = 80.00\%$ (accepted)

### 10. Threshold Boundary Handling
Floating-point division can introduce tiny rounding drift near `0.80`. Instead of comparing `float64` percentages, `MeetsSimilarityThreshold` checks the `80%` threshold using exact `int64` cross-multiplication:

```go
int64(100)*int64(maxLen-distance) >= int64(minPercent)*int64(maxLen)
```

Financial amounts (`amount_minor`) remain strictly `int64` paise everywhere; `float64` is used only for non-financial similarity percentage display.

### 11. HashMap-Based Candidate Grouping (`FuzzyGroupKey`)
Running Levenshtein distance across all $N(N-1)/2$ pairs is prohibitive ($49.995$ million DP calls for $N = 10,000$). `DetectFuzzyDuplicates` first groups transactions in $O(N)$ average time using:

```go
type FuzzyGroupKey struct {
    VendorID    string
    Currency    string
    AmountMinor int64
}
```

Singleton groups (`len(group) < 2`) are skipped immediately. Notice `NormalizedInvoiceReference` is **excluded** from `FuzzyGroupKey` so invoice typos still land in the same group.

### 12. Timestamp Sorting
Multi-row groups are sorted deterministically by `TransactionTimestamp` ascending, with internal `ID` ascending as a tie-breaker (`a.TransactionTimestamp.Compare(b.TransactionTimestamp)`, then `cmp.Compare(a.ID, b.ID)`). Because `time.Time.Compare` compares UTC instants, identical moments written in `+05:30` vs. `Z` sort cleanly.

### 13. Time-Window Filtering
Because each group is sorted chronologically, for anchor transaction `a = group[i]`, PayGuard computes `windowEnd := a.TransactionTimestamp.Add(FuzzyTimeWindow)` (`30 * 24 * time.Hour`). When scanning `j = i+1 ...`:
- If `b.TransactionTimestamp.After(windowEnd)`, it executes `break` immediately—all subsequent entries in that group are guaranteed to be outside the 30-day window too.
- Checking `b.TransactionTimestamp.After(a.TransactionTimestamp.Add(FuzzyTimeWindow))` avoids calling `b.Sub(a)` on timestamps separated by >292 years (which would saturate `time.Duration`).

### 14. Safe Length-Difference Pre-Filtering
Before calling `LevenshteinDistance`:
1. Exclude exact normalized matches (`a.NormalizedInvoiceReference == b.NormalizedInvoiceReference`, incrementing `exact_matches_skipped`).
2. Require `lenA >= 5` and `lenB >= 5` code points (`MinFuzzyInvoiceLength = 5`).
3. Check `|lenA - lenB| <= 2`. Because deleting/inserting characters is the minimum work to equalize lengths, `|lenA - lenB|` is a mathematical lower bound on Levenshtein distance—if `|lenA - lenB| > 2`, distance must be `> 2`.
4. Also check `MeetsSimilarityThreshold(lenDiff, maxLen, 80)`—if even the theoretical minimum distance `lenDiff` cannot reach `80%` (e.g., lengths `5` and `7`, where `lenDiff = 2` yields at most `5/7 = 71.43%`), DP is skipped safely.

### 15. Candidate Comparison Explosion
Even inside one `(VendorID, Currency, AmountMinor)` group within 30 days, $k = 500$ recurring same-amount invoices produce $500 \times 499 / 2 = 124,750$ pairs. `MaxFuzzyComparisonsPerRun = 50,000` counts **all** examined in-window pairs (including exact/short pairs rejected by cheap pre-filters) and rejects oversized workloads with HTTP `422` (`FUZZY_COMPARISON_LIMIT_EXCEEDED`).

### 16. DP Computation Budgeting
To guard against many comparisons on long 128-character invoices consuming excessive CPU, `DetectFuzzyDuplicates` tracks cumulative `lenA * lenB` DP cells using overflow-safe `int64` division against `MaxFuzzyDPCellsPerRun = 20,000,000` (`422 FUZZY_COMPUTATION_LIMIT_EXCEEDED`), and checks `ctx.Err()` for cancellation.

### 17. Deterministic Unordered Candidate Pairs
For every qualifying pair, PayGuard canonicalizes `FirstTransactionID = min(a.ID, b.ID)` and `SecondTransactionID = max(a.ID, b.ID)` and swaps `NormalizedInvoiceReference` alongside the IDs so `normalized_invoice_reference_a` always belongs to `transaction_id` and `normalized_invoice_reference_b` always belongs to `related_transaction_id`. Candidates are sorted deterministically by `(FirstTransactionID, SecondTransactionID)`.

### 18. Explainable Near-Duplicate Alerts
`BuildNearDuplicateAlert` creates `AlertToPersist` with:
- `alert_type = "near_duplicate"`, `status = "pending"`, provisional `risk_score = 60`, `severity = "medium"`, `rule_code = NULL`.
- Structured `detection_details` JSONB containing `algorithm`, `vendor_id`, `currency`, `amount_minor`, `normalized_invoice_reference_a`, `normalized_invoice_reference_b`, `edit_distance`, `similarity_percent`, `similarity_threshold_percent`, `max_edit_distance`, `time_difference_seconds`, `max_time_window_days`, and `minimum_invoice_length`.

### 19. Shared PostgreSQL Alert Persistence
`PostgresRepository.PersistDuplicateAlerts` replaces the Day 3-only method, validates `alert_type IN ('exact_duplicate', 'near_duplicate')` (explicitly rejecting `rule_anomaly`), and executes `INSERT ... ON CONFLICT (LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), alert_type) WHERE alert_type IN ('exact_duplicate', 'near_duplicate') AND related_transaction_id IS NOT NULL DO NOTHING RETURNING id` inside one `READ COMMITTED` transaction.

### 20. Idempotency and Concurrency
Repeated runs and concurrent `POST /api/v1/detection/fuzzy` or `POST /api/v1/detection/exact` calls cannot insert duplicate or reversed-order alerts thanks to `uq_alerts_pair_type`, and existing `confirmed` or `dismissed` alerts keep their status, risk score, reason, and `updated_at`.

---

## Part 2: Fresher-Level Interview Questions & Answers

1. **Why did you introduce fuzzy matching after exact matching?**
   Exact matching misses duplicate disbursements caused by minor invoice typos (e.g., `INV-1001` vs. `INV-1007` or `INV-2001` vs. `INV-20001`). Fuzzy matching catches small character edits while keeping exact matching separate for fast $O(N)$ precision.

2. **What is Levenshtein distance?**
   It is the minimum number of single-character insertions, deletions, or substitutions required to transform one string into another.

3. **Explain its Dynamic Programming recurrence.**
   If `ra[i-1] == rb[j-1]`, `dp[i][j]` can take `dp[i-1][j-1]` with cost `0`; otherwise `dp[i][j] = 1 + min(dp[i-1][j], dp[i][j-1], dp[i-1][j-1])`, representing deletion, insertion, and substitution respectively.

4. **What are the base cases?**
   `dp[i][0] = i` (deleting `i` characters to get an empty string) and `dp[0][j] = j` (inserting `j` characters from an empty string).

5. **What is its time complexity?**
   $O(m \cdot n)$ per string pair, where $m$ and $n$ are the Unicode code-point lengths of the two invoice references.

6. **How did you optimize its space complexity?**
   By keeping only two 1D rolling rows (`prev` and `curr`) and swapping the shorter string into the column dimension so DP working space is $O(\min(m, n))$ instead of an $O(m \cdot n)$ 2D matrix.

7. **What additional memory is required for rune conversion?**
   Converting Go UTF-8 `string`s to `[]rune` allocates $O(m + n)$ temporary slice storage per `LevenshteinDistance` call, separate from the $O(\min(m, n))$ DP rolling buffers.

8. **Why not compare every transaction against every other transaction?**
   Comparing all $N$ transactions takes $N(N-1)/2$ pairs (nearly 50 million pairs for $N=10,000$), wasting CPU on unrelated vendors and amounts. Grouping by `(VendorID, Currency, AmountMinor)` reduces comparisons dramatically.

9. **Why is the invoice reference excluded from the fuzzy grouping key?**
   Because if `NormalizedInvoiceReference` were in `FuzzyGroupKey`, typo variants like `INV1001` and `INV1007` would hash to different buckets and never be compared.

10. **Why must vendor, currency, and amount match?**
    Different vendors often reuse generic invoice numbers (`INV-1001`), different currencies are not directly comparable without FX, and differing amounts usually indicate distinct legitimate invoices—matching on all three keeps false positives manageable in the MVP.

11. **How do you calculate similarity?**
    Using `1 - distance / max(lenA, lenB)`, expressed as a percentage for alert evidence and checked via exact `int64` cross-multiplication (`100 * (maxLen - distance) >= 80 * maxLen`) to avoid float rounding drift.

12. **Why do you use both a similarity threshold (`>= 80%`) and a maximum edit distance (`<= 2`)?**
    Edit distance `<= 2` alone is too loose for short strings (2 edits in a 4-char string is 50% similarity), while `>= 80%` alone is too loose for very long strings (e.g., 10 edits in a 50-char string). Combining both bounds relative and absolute typo size.

13. **Why exclude identical normalized references?**
    Identical normalized references belong to Day 3 exact duplicate detection (`exact_duplicate`, provisional score `80`/`high`). Excluding them prevents duplicate alerts across detectors even if exact detection hasn't run yet.

14. **How do you handle payments outside the time window?**
    Each comparable group is sorted by `(TransactionTimestamp, ID)`, and the inner loop breaks immediately once `b.TransactionTimestamp.After(a.TransactionTimestamp.Add(30 * 24 * time.Hour))`, skipping all later entries in that bucket.

15. **How do you prevent expensive fuzzy comparisons?**
    Through four layers: (1) financial grouping, (2) 30-day time window with early loop break, (3) cheap pre-filters (exact match skip, min length 5, `|lenA - lenB| <= 2`), and (4) explicit HTTP `422` budgets (`50,000` examined pairs, `20,000,000` DP cells, `10,000` candidates).

16. **How do you prevent redundant near-duplicate alerts?**
    Candidates are canonicalized (`minID < maxID`), and `PersistDuplicateAlerts` uses PostgreSQL's `uq_alerts_pair_type` partial unique index (`LEAST`/`GREATEST`, `alert_type`) with `INSERT ... ON CONFLICT DO NOTHING`.

17. **What happens when multiple fuzzy detection requests run concurrently?**
    Both requests load committed transactions, compute the same deterministic sorted candidate set, and race inside `READ COMMITTED` transactions on `uq_alerts_pair_type`; PostgreSQL serializes conflicting inserts so only one request inserts each new pair while the other skips it via `ON CONFLICT DO NOTHING`.

18. **Can fuzzy matching produce false positives?**
    Yes. Legitimate recurring fixed-amount invoices numbered sequentially (e.g., `INV-10001` in Week 1 and `INV-10002` in Week 2 for the same vendor and ₹12,500) have edit distance `1` and `87.5%` similarity, which is why fuzzy alerts stay `pending` for human review.

19. **Can conservative matching thresholds produce false negatives?**
    Yes. Genuine duplicates with 3+ character typos, transposed characters on 5-char invoices (distance `2` -> `60%` similarity), short invoice codes (`< 5` chars), different vendor aliases, slight amount discrepancies, or >30-day delays will not match.

20. **How would you scale fuzzy matching to millions of transactions?**
    Move away from full-table `LIMIT 10001` in-memory loads toward indexed SQL blocking queries (`(vendor_id, currency, amount_minor, transaction_timestamp)`), incremental detection on newly ingested batches against a 30-day rolling DB window, asynchronous job queues, and table partitioning by `transaction_timestamp`.

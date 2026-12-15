# PayGuard — Day 3 Learning & Interview Notes

This guide explains how PayGuard's Day 3 exact duplicate payment detection engine works in actual code (`internal/detection`, `internal/http/handlers/detection.go`) and prepares you for SDE Intern / SDE-1 technical interviews on HashMap algorithms, complexity analysis, PostgreSQL uniqueness guarantees, and financial correctness.

---

## Part 1: Core Concepts in Day 3 Implementation

### 1. Exact Duplicate Payment Detection
In PayGuard, an **exact duplicate candidate** is two persisted transactions with **different internal `id`s** (and different `external_transaction_id`s) that share identical values across four business attributes:
- `vendor_id`
- `normalized_invoice_reference` (pre-normalized during Day 2 ingestion)
- `currency` (`INR`)
- `amount_minor` (`int64` paise)

Crucially, exact matching flags **potential duplicate payments**, not confirmed fraud. A vendor might legitimately reuse an invoice code across retainers, or an ERP retry might trigger two payouts for one invoice—an analyst makes the final determination during manual review.

### 2. Composite Matching Keys (`DuplicateKey`)
`DuplicateKey` (`internal/detection/model.go`) groups the four matching attributes into a single key while intentionally **excluding** internal `id`, `external_transaction_id`, `ingestion_batch_id`, `vendor_name`, raw `invoice_reference`, and `transaction_timestamp`.
- Including `id` or `external_transaction_id` would give every row a unique key and prevent any duplicate from ever matching.
- Excluding `ingestion_batch_id` enables **cross-batch detection** across separate CSV uploads.
- Excluding `transaction_timestamp` catches duplicates paid days or weeks apart (no mandatory Day 3 time window).
- Using the already persisted `normalized_invoice_reference` ensures ingestion and detection follow one consistent normalization rule (`INV-9902` and `inv/9902` both stored as `INV9902`).

### 3. Go Maps & Comparable Struct Keys
Instead of concatenating strings (`vendor + "|" + invoice + ...`), `DetectExactDuplicates` uses `map[DuplicateKey][]TransactionSnapshot`. Because every field of `DuplicateKey` (`string`, `int64`) is comparable in Go, the struct itself is a valid map key—eliminating delimiter collisions (e.g., if a `vendor_id` ever contained `"|"`) and avoiding extra string allocations per lookup.

### 4. Hashing and Equality
When Go looks up `groups[key]` on `map[DuplicateKey][]TransactionSnapshot`:
1. The runtime hashes the struct's fields to pick a hash bucket.
2. Within that bucket, Go checks **exact field-by-field equality** (`==` on `VendorID`, `NormalizedInvoiceReference`, `Currency`, `AmountMinor`) before treating two keys as equal.

### 5. HashMap Grouping vs. Brute-Force Comparisons
A brute-force nested loop over $N$ transactions checks $N(N-1)/2$ pairs even when zero duplicates exist ($49,995,000$ comparisons for $N = 10,000$). HashMap grouping scans all $N$ transactions in a single pass ($O(N)$ average time), places rows with identical `DuplicateKey`s into the same bucket, and immediately skips buckets of size `< 2`.

### 6. Hash Collisions vs. Business Matching (and vs. Day 2 SHA-256)
- **Day 2 SHA-256 (`ComputeSHA256Hex`)** hashes raw CSV file bytes into a 64-char digest to detect identical file re-uploads.
- **Day 3 HashMap (`map[DuplicateKey][]TransactionSnapshot`)** groups individual transaction records in memory by normalized business attributes.
- **Hash collisions vs. business key equality:** If two distinct `DuplicateKey`s happen to land in the same internal Go map bucket (a hash collision), Go's map implementation compares the actual struct fields so they are **never** merged into one duplicate group. Conversely, if two transactions share the same `DuplicateKey` (business-level equality), they always group together.

### 7. Unordered Pair Generation
Within each matching group of size $k \ge 2$, PayGuard emits unique unordered pairs:
- A group `{A, B}` emits `A–B` (1 pair).
- A group `{A, B, C}` emits `A–B`, `A–C`, `B–C` (3 pairs).
- A group `{A, B, C, D}` emits 6 pairs.
Each pair is canonicalized using `FirstTransactionID = min(a.ID, b.ID)` and `SecondTransactionID = max(a.ID, b.ID)`. Self-pairs (`a.ID == b.ID`) and repeated copies of the same internal `id` are defensively prevented via a `seenIDs` set.

### 8. Candidate Explosion
A single bucket of $k$ matching transactions produces $k(k-1)/2$ unordered pairs. For $k = 1,000$, that is $499,500$ pairs from just $1,000$ rows! To prevent memory exhaustion and huge alert bursts, PayGuard enforces `MaxTransactionsPerRun = 10,000` and `MaxCandidatePairsPerRun = 10,000`, counting group pairs safely (`CountGroupPairs` checks for integer multiplication overflow before accumulating) and rejecting oversized runs with HTTP `422` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED` / `DETECTION_PAIR_LIMIT_EXCEEDED`) without persisting partial alerts.

### 9. Average and Worst-Case Complexity of the Actual Implementation
Let $N$ = scanned transactions ($N \le 10,000$), $G$ = matching groups, $P$ = generated unordered candidate pairs ($P \le 10,000$), and $M$ = existing alerts in PostgreSQL:
- **In-memory HashMap grouping:** $O(N)$ average time and $O(N)$ space (treating bounded column lengths as constant).
- **In-memory sorting & pair generation:** Sorting transactions within matching groups takes at most $O(N \log N)$ total; generating pairs takes $O(P)$ time and $O(P)$ space; global canonical sorting of `candidates` takes $O(P \log P)$ time. Total in-memory cost: $O(N \log N + P \log P)$ time (or $O(N + P)$ before sorting) and $O(N + P)$ space.
- **Worst-case pair generation:** If all $N$ transactions share one `DuplicateKey`, unconstrained pair generation is quadratic $O(N^2)$—which is why `MaxCandidatePairsPerRun = 10,000` rejects $k \ge 142$ before allocation.
- **Database costs (separate from in-memory Big-O):**
  - 1 bounded read query (`SELECT ... ORDER BY id ASC LIMIT 10001`): $O(N)$ row scan/transfer.
  - $P$ parameterized `INSERT ... ON CONFLICT ... DO NOTHING` round-trips inside 1 `READ COMMITTED` transaction, each performing B-tree uniqueness checks against `uq_alerts_pair_type` ($O(\log M)$ per check) plus network/transaction commit overhead.

### 10. Deterministic Output Ordering
Go intentionally randomizes map iteration order. To ensure reproducible API responses, deterministic test assertions, and consistent database lock order across concurrent requests, `DetectExactDuplicates` sorts each matching group by `ID` ascending and sorts the final `Candidates` slice by `(FirstTransactionID, SecondTransactionID)` ascending.

### 11. PostgreSQL Expression Indexes & Partial Unique Indexes
Migration `000002` defines:
```sql
CREATE UNIQUE INDEX uq_alerts_pair_type
    ON alerts (
        LEAST(transaction_id, related_transaction_id),
        GREATEST(transaction_id, related_transaction_id),
        alert_type
    )
    WHERE alert_type IN ('exact_duplicate', 'near_duplicate')
      AND related_transaction_id IS NOT NULL;
```
- **Expression index (`LEAST`/`GREATEST`):** Treats `(10, 20)` and `(20, 10)` as the exact same index key, blocking reversed-pair duplicates even if inserted out of order.
- **Partial index (`WHERE ...`):** Applies only to pair-based duplicate alerts (`exact_duplicate`, `near_duplicate`), leaving `rule_anomaly` alerts to use `uq_alerts_rule_single` and `uq_alerts_rule_pair` without conflict.

### 12. Alert Idempotency & Preserving Reviewed State
`PersistExactDuplicateAlerts` uses targeted `INSERT INTO alerts (...) VALUES (...) ON CONFLICT (LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), alert_type) WHERE alert_type IN ('exact_duplicate', 'near_duplicate') AND related_transaction_id IS NOT NULL DO NOTHING RETURNING id`.
- First run: `RETURNING id` yields a row -> `alerts_created++`.
- Rerun: `ON CONFLICT DO NOTHING` returns `pgx.ErrNoRows` -> `alerts_already_existing++`.
- Reviewed alerts (`confirmed`, `dismissed`) are never touched (`status`, `risk_score`, `reason`, and `updated_at` remain intact).

### 13. Transactional Alert Persistence & Concurrent Execution
All alert inserts for a detection run execute inside a single `pgx.Tx` (`READ COMMITTED`) with `defer tx.Rollback(...)`. If any insert fails (e.g., FK error or connection drop), all new alerts in that run roll back cleanly while previously committed alerts survive. Under concurrent `POST /api/v1/detection/exact` requests, PostgreSQL's unique index serializes conflicting inserts on `(LEAST, GREATEST, alert_type)`, and deterministic ascending pair order prevents `A->B` vs `B->A` deadlocks.

### 14. Explainable Financial Alerts & Provisional Risk Score
Each alert stores a plain-English `reason` and structured `detection_details` JSONB (`matched_fields`, `vendor_id`, `normalized_invoice_reference`, `currency`, `amount_minor`, `algorithm: "hashmap_exact_match"`). Day 3 assigns placeholder constants `risk_score = 80` and `severity = "high"` (with `rule_code = NULL`) until Day 5 implements configurable risk scoring.

### 15. False Positives Caused by Normalization & Missing Time Windows
Aggressive separator stripping (`INV-10-1` and `INV-101` both normalize to `INV101`) or reused vendor invoice codes across distant dates can produce legitimate transactions that match on `DuplicateKey`. That is why every new alert starts in `status = 'pending'` for human verification.

### 16. Database Snapshot Semantics
`LoadTransactionsForDetection` runs a single `SELECT ... ORDER BY id ASC LIMIT 10001` query. Under `READ COMMITTED`, a detection run evaluates only the committed transactions visible when that scan executes; transactions committed after the scan are picked up on the next run.

### 17. REST API Design & Future Scalability Trade-Offs
- `POST /api/v1/detection/exact` triggers synchronous detection (`25s` timeout) and returns execution counts (`200 OK`, or `422` on limit exceeded).
- `GET /api/v1/alerts` enforces bounded pagination (`limit` default `20`, max `100`; `offset >= 0`; optional `alert_type`) with a single `JOIN` (`INNER JOIN` + `LEFT JOIN`) and `ORDER BY a.id DESC` (avoiding N+1 queries).
- **Scaling beyond 10,000 rows:** Future phases can use SQL `GROUP BY` / `HAVING COUNT(*) > 1` on indexed `(vendor_id, currency, amount_minor, normalized_invoice_reference)` or cursor/windowed batching + `pgx.Batch` / `COPY` instead of loading all rows into Go memory.

---

## Part 2: 17 Interview Questions & Answers

1. **How does your duplicate detection algorithm work?**
   `PostgresRepository.LoadTransactionsForDetection` loads up to `10,001` committed transactions into lightweight `TransactionSnapshot` structs. `DetectExactDuplicates` builds a 4-field `DuplicateKey` `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)` for each transaction, groups them in a Go `map[DuplicateKey][]TransactionSnapshot`, skips groups of size `< 2`, verifies pair limits, and emits deterministically sorted canonical unordered pairs (`minID < maxID`), which are persisted atomically via `INSERT ... ON CONFLICT ... DO NOTHING`.

2. **Why use a HashMap instead of nested loops?**
   Nested loops compare every pair ($O(N^2)$), doing ~50 million comparisons for 10,000 rows even with zero duplicates. HashMap grouping partitions rows into exact buckets in $O(N)$ average time so non-matching transactions are never compared against each other.

3. **Why not use SQL `GROUP BY` exclusively?**
   Keeping the grouping logic in pure Go (`DetectExactDuplicates`) separates business matching rules from SQL, makes the core algorithm unit-testable in milliseconds without a database, and creates a clean foundation for Day 4's grouped Levenshtein fuzzy matcher. For datasets much larger than 10,000 rows, SQL `GROUP BY ... HAVING COUNT(*) > 1` pre-filtering would be the natural next step.

4. **Why use a composite struct as a map key instead of a concatenated string?**
   A Go `DuplicateKey` struct avoids delimiter ambiguity (e.g., if an ID contains `"|"`) and intermediate string-concatenation allocations while leveraging Go's built-in type-safe hashing and equality.

5. **How are hash collisions handled?**
   Go's `map` handles hash collisions internally: if two different `DuplicateKey` structs hash to the same bucket, Go performs field-by-field struct equality (`==`) before matching them, so distinct keys are never merged into the same duplicate group.

6. **Why are external transaction IDs excluded from matching?**
   Because `external_transaction_id` is unique per persisted row (`uq_transactions_external_id`). Including it in `DuplicateKey` would give every payment its own bucket of size 1, making detection of duplicate payments under different payment IDs impossible.

7. **What happens when three transactions have identical attributes?**
   A group of size $k = 3$ (`A, B, C`) generates $k(k-1)/2 = 3$ unique unordered pairs: `(A, B)`, `(A, C)`, and `(B, C)`—never self-pairs like `(A, A)` or reversed duplicates like `(B, A)`.

8. **Is your detection algorithm always $O(N)$?**
   No. Grouping is $O(N)$ average time, but if all $N$ transactions share the same `DuplicateKey`, generating all unordered pairs is $O(N^2)$ (and sorting candidates adds $O(P \log P)$). Plus, PostgreSQL reads and $O(P)$ `INSERT` round-trips add DB and network latency. Our `10,000`-row and `10,000`-pair limits bound worst-case execution.

9. **How do you prevent duplicate alerts on repeated runs?**
   PostgreSQL enforces `uq_alerts_pair_type` on `(LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), alert_type)` for duplicate alert types, and `PersistExactDuplicateAlerts` uses `INSERT ... ON CONFLICT ... DO NOTHING RETURNING id` so repeated runs skip existing pairs and report them in `alerts_already_existing`.

10. **What happens when two detection requests execute concurrently?**
    Both execute inside `READ COMMITTED` transactions and insert canonical pairs in deterministic ascending `(transaction_id, related_transaction_id)` order. PostgreSQL serializes conflicting inserts on `uq_alerts_pair_type` so one transaction inserts and the other gets `pgx.ErrNoRows` (`DO NOTHING`)—preventing duplicate alerts and avoiding lock-order deadlocks.

11. **What happens when the database fails during alert creation?**
    `PersistExactDuplicateAlerts` wraps all inserts in one `pgx.Tx` with `defer tx.Rollback(...)`. If any insert or commit fails, every alert inserted during that run is rolled back atomically while previously committed alerts stay untouched.

12. **Why not reset existing alert status on a rerun?**
    Because `confirmed` and `dismissed` represent human audit decisions. Overwriting them back to `pending` (or resetting `risk_score`/`reason`) on a rerun would destroy analyst work and corrupt the audit queue. `ON CONFLICT DO NOTHING` leaves existing rows untouched.

13. **How do you detect duplicate payments across different CSV files?**
    `LoadTransactionsForDetection` queries `transactions` across all ingestion batches (`ORDER BY id ASC LIMIT 10001`), and `DuplicateKey` excludes `ingestion_batch_id`. Matching payments imported in separate batches therefore land in the same HashMap bucket.

14. **How do you avoid excessive candidate generation?**
    `LoadTransactionsForDetection` loads at most `10,001` rows (`MaxTransactionsPerRun + 1`), and `DetectExactDuplicates` runs an overflow-safe counting pass (`CountGroupPairs`) before allocating the `candidates` slice—rejecting runs with `> 10,000` transactions or `> 10,000` pairs with HTTP `422` and zero partial alerts.

15. **Does an exact match guarantee a fraudulent payment?**
    No. Exact matching identifies *potential* duplicate payments (such as accidental double entries, ERP retries, or reused invoice numbers on recurring bills). Every alert defaults to `pending` for human verification rather than claiming fraud or summing pair amounts as confirmed loss.

16. **How would you scale the detection engine to millions of transactions?**
    Push initial exact-match filtering into PostgreSQL using `GROUP BY (vendor_id, normalized_invoice_reference, currency, amount_minor) HAVING COUNT(*) > 1` backed by a composite index, process candidates in cursor/keyset batches or async worker jobs, and batch alert writes with `pgx.Batch` or `UNNEST` inserts.

17. **Why is SHA-256 file hashing different from exact duplicate detection?**
    Day 2's SHA-256 `file_hash` checks byte-for-byte file identity to prevent re-importing the same CSV upload. Day 3's HashMap `DuplicateKey` compares normalized business attributes across distinct `external_transaction_id` records—even across differently formatted or completely separate CSV files.

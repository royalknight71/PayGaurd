# PayGuard — Day 5 Learning & Interview Notes

This guide explains how PayGuard's Day 5 rule-based anomaly detection and centralized risk scoring engine work in actual code (`internal/detection/anomaly.go`, `internal/detection/risk.go`, `internal/config/config.go`, `internal/detection/repository.go`, `internal/detection/service.go`, and `internal/http/handlers/detection.go`) and prepares you for SDE Intern / SDE-1 technical interviews on sliding windows, robust baselines, integer financial arithmetic, configurable risk scoring, and PostgreSQL idempotency.

---

## Part 1: Core Concepts in Day 5 Implementation

### 1. Duplicate Detection vs. Anomaly Detection
- **Duplicate Detection (`exact_duplicate` in Day 3, `near_duplicate` in Day 4):** Compares **pairs** of transactions (`transaction_id` and `related_transaction_id`) that share the same vendor, currency, and exact amount with identical or typo-similar invoice references.
- **Anomaly Detection (`rule_anomaly` in Day 5):** Evaluates a **single transaction** (`related_transaction_id IS NULL`) against a vendor's **historical payment behavior** across differing amounts and invoice references (for example, 3 payments in 24 hours, or a 5× amount spike over recent history).

### 2. Rule-Based Financial Monitoring
PayGuard uses deterministic rules (`HIGH_PAYMENT_FREQUENCY` and `UNUSUAL_PAYMENT_AMOUNT`) instead of machine learning. Every alert records exact numeric evidence (counts, window timestamps, median, integer multiplier) and an explicit factor breakdown (`risk_assessment`), making findings reproducible and auditable for AP analysts.

### 3. Vendor History Grouping (`VendorHistoryKey`)
`DetectAnomalies` groups committed transactions into `map[VendorHistoryKey][]TransactionSnapshot` keyed on `(VendorID, Currency)`, deliberately **omitting** `AmountMinor` and `NormalizedInvoiceReference`. Comparing across amounts and invoices lets Rule 1 count rapid bursts of varied bills and lets Rule 2 compare a large bill against smaller historical bills for the same vendor.

### 4. Sliding Window Technique (`HIGH_PAYMENT_FREQUENCY`)
After sorting each vendor group by `(TransactionTimestamp ASC, ID ASC)`, PayGuard maintains a monotonic left pointer `freqLeft` as `right` advances from `0` to `len(group)-1`:
- Compute `freqCutoff := current.TransactionTimestamp.Add(-24 * time.Hour)`.
- Advance `freqLeft` while `group[freqLeft].TransactionTimestamp.Before(freqCutoff)`.
- The inclusive 24-hour window size is `right - freqLeft + 1`; if `>= 3`, emit a `HIGH_PAYMENT_FREQUENCY` candidate for `group[right]`.
Because `Before(freqCutoff)` is strict, a payment **exactly** 24 hours earlier stays inside the window, while `24h + 1ns` is evicted.

### 5. Two-Pointer Complexity
Both `freqLeft` and `right` only move forward (`0 -> G-1`) within a vendor group of size $G$. Each element enters and leaves the window at most once, so scanning all sorted groups takes $O(N)$ total time and $O(1)$ extra window state (excluding the stored transactions and emitted candidates).

### 6. Historical Baseline Calculation (`UNUSUAL_PAYMENT_AMOUNT`)
For a transaction `current = group[right]` with `AmountMinor >= 1,000,000` paise (INR `10,000`), PayGuard maintains a monotonic `lookbackLeft` pointer at `current.TransactionTimestamp.Add(-90 * 24 * time.Hour)` (inclusive). Among eligible preceding observations `group[lookbackLeft : right]`:
- If fewer than `5` exist, the rule skips `current` (insufficient history).
- Otherwise, PayGuard copies the `AmountMinor` values of the most recent `min(eligibleCount, 20)` preceding transactions into a reusable `amountsBuf` slice (`<= 20` elements), sorts that copy, and takes the median.

### 7. Median vs. Mean
The arithmetic mean is sensitive to outliers: a single prior huge payment (or past anomaly) pulls the mean up and hides later anomalies. The **median** ignores extreme values as long as fewer than half of the historical observations are outliers.

### 8. Lower Median and Integer Arithmetic
For an even count $n$ (for example, $n = 6$ or $n = 20$), PayGuard selects the **lower median** `amounts[(n-1)/2]` instead of averaging `(a + b) / 2`. This preserves exact `int64` paise semantics without rounding drift or addition overflow. Similarly, the multiplier check uses `currentAmountMinor / medianAmountMinor >= threshold` (`3` for rule trigger, `5` for high-ratio bonus) so multiplying `median * 3` can never overflow `int64`.

### 9. Lookback Windows
PayGuard uses fixed elapsed `time.Duration` constants (`24 * time.Hour` for frequency, `90 * 24 * time.Hour` for amount history) checked via `Add(-window)` + `Before(cutoff)` rather than `Sub(...)` across arbitrary spans (which can saturate `time.Duration` beyond ~292 years) or calendar months (`28..31` days).

### 10. Insufficient Historical Data
If a vendor has fewer than `5` preceding payments within the 90-day lookback (e.g., `TXN-ANO-012` in `anomaly_detection_scenarios.csv`), `UNUSUAL_PAYMENT_AMOUNT` does not trigger—preventing noisy false positives during vendor onboarding.

### 11. Future-Data Leakage
If an offline detector built baselines from the entire dataset unsorted, later transactions would alter an earlier transaction's median, and including the current transaction in its own baseline would pull the median upward. Sorting each group by `(TransactionTimestamp ASC, ID ASC)` and slicing strictly `group[startIdx : right]` guarantees only preceding records influence a transaction's baseline.

### 12. Weighted Risk Scoring (`risk_policy_v1`)
`internal/detection/risk.go` centralizes scoring for all 4 detection paths using integer weights:
- **Exact Duplicate:** `80` base + `10` if timestamp diff `<= 24h` (`90`/`critical` vs. `80`/`high`).
- **Near Duplicate:** `50` base + `10` if `edit_distance == 1` + `10` if exact integer similarity `>= 90%` + `10` if timestamp diff `<= 7d`.
- **High Payment Frequency:** `45` base + `15` if `payment_count >= 5`.
- **Unusual Payment Amount:** `55` base + `15` if `current / median >= 5`.
These weights are operational triage heuristics—not calibrated fraud probabilities.

### 13. Configuration Validation
`internal/config/config.go` loads all 10 `RISK_*` environment variables once at startup, validates each as an integer in `[0, 100]` (allowing explicit `0`, rejecting non-integers, negative numbers, and `> 100`), and passes an immutable `detection.RiskPolicy` to `NewServiceWithPolicy`. Config and detection remain decoupled with zero circular imports.

### 14. Score Clamping
`finalizeRiskAssessment` computes `raw_score = sum(awarded_points)` and clamps `final_score = min(100, raw_score)`, setting `clamped: true` whenever custom weights push `raw_score > 100`. This satisfies PostgreSQL's `CHECK (risk_score BETWEEN 0 AND 100)` without hiding the raw sum from analysts.

### 15. Severity Classification
`ClassifySeverity` maps `final_score` into the four tiers already enforced by PostgreSQL's `chk_alerts_severity` constraint:
- `0–39`: `low`
- `40–69`: `medium`
- `70–89`: `high`
- `90–100`: `critical`

### 16. Explainable Score Evidence
Every newly generated alert stores `risk_assessment` inside `detection_details` JSONB containing `policy_version`, an ordered `factors` array (both triggered factors and non-triggered factors with `awarded_points: 0` plus their `configured_weight`), `raw_score`, `final_score`, `clamped`, and `severity`. Pre-existing Day 3/4 alerts keep their original JSONB without `risk_assessment` under the immutable-on-conflict policy.

### 17. Rule-Level Idempotency
Repeating `POST /api/v1/detection/anomalies` on unchanged data generates `alerts_created: 0` and `alerts_already_existing: N` without creating duplicates or mutating `confirmed`/`dismissed` alerts, historical scores, or `updated_at`.

### 18. Partial Unique Indexes (`uq_alerts_rule_single`)
Migration `000002` created:
```sql
CREATE UNIQUE INDEX uq_alerts_rule_single
    ON alerts (transaction_id, rule_code)
    WHERE alert_type = 'rule_anomaly'
      AND related_transaction_id IS NULL;
```
`PersistAnomalyAlerts` targets this exact predicate with `ON CONFLICT ... DO NOTHING`, allowing one transaction to persist two separate alerts (`HIGH_PAYMENT_FREQUENCY` and `UNUSUAL_PAYMENT_AMOUNT`) while blocking duplicate rows for the same `(transaction_id, rule_code)`.

### 19. Concurrent Detection
All persistence paths (`PersistDuplicateAlerts` and `PersistAnomalyAlerts`) sort candidates deterministically and run inside `READ COMMITTED` transactions. Under concurrent exact, fuzzy, and anomaly detection workers, PostgreSQL serializes conflicting unique-index inserts so the sum of `alerts_created` across workers equals the exact count of new rows persisted.

### 20. False Positives and False Negatives
- **False Positives:** Month-end invoice batches, legitimate split deliveries within 24h, or annual/quarterly lump-sum renewals after small monthly retainers can trigger `HIGH_PAYMENT_FREQUENCY` or `UNUSUAL_PAYMENT_AMOUNT`—hence `status = 'pending'` for human review.
- **False Negatives:** Vendors with `< 5` payments in 90 days, anomalies just below `3x` or below INR `10,000`, or structured splits timed 25 hours apart will not trigger these conservative MVP rules.

---

## Part 2: Technical Interview Questions & Answers

1. **Why did you choose rule-based anomaly detection instead of ML?**
   Rule-based detection gives 100% explainable evidence (`payment_count`, `historical_median_minor`, `risk_assessment` factors), requires no labeled fraud training corpus, introduces zero external ML infrastructure, and satisfies auditability for AP teams.

2. **How does your sliding window algorithm work?**
   Transactions are grouped by `(VendorID, Currency)`, sorted by `(TransactionTimestamp, ID)`, and scanned with two pointers (`freqLeft` and `right`). As `right` advances, `freqLeft` advances past any record older than `right.TransactionTimestamp - 24h`. When `right - freqLeft + 1 >= 3`, `group[right]` is flagged.

3. **Why do you sort vendor transactions?**
   Sorting by `(TransactionTimestamp ASC, ID ASC)` establishes causal order so the two-pointer sliding window runs in $O(N)$ after sorting, historical slices exclude future observations, and equal-timestamp tie-breaking is deterministic across runs.

4. **Why is median more robust than mean?**
   One extreme outlier (e.g., an anomalous ₹5,00,000 invoice among four ₹2,000 invoices) shifts the mean above ₹1,00,000 while leaving the median at ₹2,000, preventing past anomalies from masking new ones.

5. **Why exclude the current transaction from its own baseline?**
   Including the current ₹12,000 spike inside a 5-item window shifts the median upward; keeping the baseline strictly `group[startIdx : right]` measures how unusual the current transaction is relative to prior normal behavior.

6. **How do you prevent future-data leakage?**
   By sorting chronologically and constructing both the 24-hour frequency window and the 90-day amount history exclusively from indices `< right` (and never mutating the sorted slice when sorting a temporary copy of `<= 20` amounts).

7. **What happens when vendor history is insufficient?**
   If fewer than `5` preceding payments fall inside the inclusive 90-day lookback window, `UNUSUAL_PAYMENT_AMOUNT` skips that transaction without raising an alert or error.

8. **How do you prevent integer overflow?**
   Monetary values use `int64` paise. Instead of multiplying `median * 3` (which can overflow near `math.MaxInt64`), PayGuard computes `currentAmountMinor / medianAmountMinor >= 3`, which is overflow-safe and exact for positive integers.

9. **How is the risk score calculated?**
   `internal/detection/risk.go` sums configured integer factor weights (`0..100`) applicable to the alert, clamps the total at `100` (`raw_score` preserved alongside `final_score`), maps to `low`/`medium`/`high`/`critical`, and embeds `risk_assessment` in `detection_details`.

10. **Why is a risk score not a fraud probability?**
    Weights like `45 + 15` or `80 + 10` are heuristic triage scores chosen to rank analyst queues—they are not statistically calibrated probabilities derived from confirmed fraud labels.

11. **How are risk weights configured?**
    Through 10 `RISK_*` environment variables validated at startup in `internal/config/config.go` (`0..100` integers, explicit `0` allowed) and passed into an immutable `detection.RiskPolicy` via `NewServiceWithPolicy`.

12. **Why do previously persisted scores remain unchanged?**
    `ON CONFLICT DO NOTHING` preserves existing `risk_score`, `severity`, `status`, `detection_details`, and `updated_at`. Automatically overwriting prior alerts on restart or config change would erase historical audit context and analyst review decisions.

13. **How can one transaction trigger multiple anomaly alerts?**
    Each rule emits its own `AnomalyCandidate` with a distinct `RuleCode`, and `uq_alerts_rule_single` enforces uniqueness on `(transaction_id, rule_code)` rather than `(transaction_id, alert_type)`, allowing both `HIGH_PAYMENT_FREQUENCY` and `UNUSUAL_PAYMENT_AMOUNT` on the same transaction.

14. **How does PostgreSQL prevent repeated anomaly alerts?**
    `PersistAnomalyAlerts` executes `INSERT INTO alerts ... ON CONFLICT (transaction_id, rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NULL DO NOTHING RETURNING id` inside a `READ COMMITTED` transaction.

15. **What happens when concurrent detection requests execute?**
    PostgreSQL's unique index (`uq_alerts_pair_type` for duplicates, `uq_alerts_rule_single` for anomalies) serializes racing inserts for the same key: one worker inserts (`AlertsCreated++`) and concurrent workers receive `pgx.ErrNoRows` (`AlertsAlreadyExisting++`) with zero duplicate rows.

16. **Why did you use `related_transaction_id IS NULL` for single-transaction anomalies instead of `0`?**
    `related_transaction_id` has a foreign key `REFERENCES transactions(id)`—storing `0` would fail FK validation and misrepresent a non-existent counterpart transaction; SQL `NULL` cleanly matches `uq_alerts_rule_single` and omits the field in JSON responses.

17. **What are the time and space complexities of Day 5 anomaly detection?**
    For $N$ scanned transactions, $K = 20$ max historical observations, and $A$ anomaly candidates: vendor grouping is $O(N)$ average time/$O(N)$ space, chronological sorting is at most $O(N \log N)$, frequency sliding window is $O(N)$ scanning, median sorting is at most $O(N \cdot K \log K)$ with $O(K)$ scratch space, scoring is $O(1)$ per alert, and candidate sorting is $O(A \log A)$—separate from the bounded `LIMIT 10001` DB read and $A$ transactional inserts.

18. **How would you scale this system to millions of transactions?**
    Replace full-table `LIMIT 10001` in-memory scans with indexed SQL queries over `(vendor_id, currency, transaction_timestamp)` (e.g., querying only the last 90 days for vendors present in a newly ingested batch), partition `transactions` by `transaction_timestamp`, and run detection asynchronously via a PostgreSQL-backed job queue.

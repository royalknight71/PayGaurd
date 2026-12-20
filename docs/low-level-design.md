# PayGuard — Low-Level Design (LLD)

## 1. Design Philosophy & Layering

PayGuard follows a **practical, idiomatic Go modular monolith** layout. The codebase avoids unnecessary enterprise abstractions (no generic repository interfaces, no abstract factories, no DI containers, no reflection-heavy ORMs).

### Separation of Concerns
1. **HTTP Handlers (`internal/http/handlers`):** Parse and validate HTTP inputs, call application/service functions with `r.Context()`, and write standardized JSON responses via `internal/http/response`. Handlers contain **zero SQL** and **zero core detection math**.
2. **Business Logic / Application Services (Days 2–7 modules under `internal/`):** Orchestrate validation, normalization, exact/fuzzy/anomaly detection, risk scoring, and review workflows.
3. **Database Operations (`internal/database` & module-specific queries):** Execute parameterized SQL queries via `pgxpool`, manage DB transactions (`pgx.Tx`), and map rows to Go structs.
4. **Domain Models:** Plain Go structs using `int64` for `AmountMinor` (paise), `time.Time` for timestamps, and explicit string constants/enums for statuses and alert types.

### Policy on Interfaces
Interfaces in Go are defined **at the consumer only when needed** for decoupling or unit testing (for example, a minimal `DBPinger` interface in the readiness handler so `/ready` can be unit-tested with both healthy and failing mocks without needing a live PostgreSQL instance).

---

## 2. Module Responsibilities

### Implemented in Days 1–5

| Package | Responsibility |
|---|---|
| `cmd/server/main.go` | Application entry point: loads config (including `RISK_*` weights), initializes `slog` logger, opens `pgxpool`, wires `ingestion` and `detection` repositories and `Service` (with validated `RiskPolicy`), configures HTTP router & bounded timeouts (`ReadTimeout`/`WriteTimeout: 30s`), listens for `SIGINT`/`SIGTERM`, and performs graceful shutdown before closing the DB pool. |
| `internal/config` | Parses environment variables (`APP_ENV`, `APP_HOST`, `APP_PORT`, `DATABASE_URL`, `LOG_LEVEL`, and `RISK_*` scoring weights in `0..100`), applies safe defaults, validates required fields/ranges, and returns an immutable `Config` struct with `LogValue` redaction. |
| `internal/database` | Creates and configures `pgxpool.Pool`, exposes bounded `Ping(ctx)` health check, and cleanly closes the pool on shutdown. |
| `internal/ingestion` | Day 2 ingestion domain and pipeline: `model.go`, `normalization.go`, `parser.go`, `validation.go`, `service.go`, and `repository.go` (atomic `pgx.Tx` persistence & conflict handling). |
| `internal/detection` | Days 3–5 duplicate & anomaly detection engine: `model.go`, `exact.go` (HashMap exact duplicate grouping), `levenshtein.go` (rolling-row Unicode Levenshtein DP and exact integer similarity threshold), `fuzzy.go` (`FuzzyGroupKey` grouping, 30-day window, workload budgets), `anomaly.go` (`VendorHistoryKey` grouping, 24h sliding-window `HIGH_PAYMENT_FREQUENCY`, 90d bounded lower-median `UNUSUAL_PAYMENT_AMOUNT`), `risk.go` (`RiskPolicy`, `Assess*`, `ClassifySeverity`, `RiskAssessment` factor breakdowns), `service.go` (exact, fuzzy, anomaly orchestration, pagination validation, `slog` metrics), and `repository.go` (`LIMIT 10001` snapshot scan, `PersistDuplicateAlerts` targeting `uq_alerts_pair_type`, `PersistAnomalyAlerts` targeting `uq_alerts_rule_single`, and `JOIN`ed `ListAlerts`). |
| `internal/http/router.go` | Registers `/health`, `/ready`, `POST /api/v1/transactions/import`, `GET /api/v1/ingestion/batches/{id}`, `POST /api/v1/detection/exact`, `POST /api/v1/detection/fuzzy`, `POST /api/v1/detection/anomalies`, and `GET /api/v1/alerts` on Go's `http.ServeMux` wrapped in `RequestLogger` and `Recover` middleware. |
| `internal/http/middleware` | Implements `Recover` and `RequestLogger` using `statusRecorder`. |
| `internal/http/response` | Provides `JSON(w, status, data)` and `Error(w, status, code, message)` helpers. |
| `internal/http/handlers` | Implements `Health`, `Ready`, `IngestionHandler`, and `DetectionHandler` (`RunExactDetection`, `RunFuzzyDetection`, `RunAnomalyDetection` with `25s` timeout, and `ListAlerts` with `5s` timeout and query validation). |

### Implemented in Day 7

| Module | Phase | Responsibility |
|---|---|---|
| **Manual Review (`internal/detection/review.go`, `repository.go`, `service.go`)** | Day 7 | Validate terminal transitions (`pending` -> `confirmed` / `dismissed`), require 1..500-rune justification notes, lock rows via `SELECT ... FOR UPDATE`, handle idempotent replays and `409` conflicts, and preserve immutable evidence/risk scores. |
| **Transactional Audit Logging (`audit_logs`)** | Day 7 | Insert append-only `audit_logs` records (`actor = "local-reviewer"`, JSON `details`) inside the same PostgreSQL transaction as `UPDATE alerts`, plus read-only paginated `GET /api/v1/audit-logs`. |
| **Reporting (`GET /api/v1/reports/alerts.csv`, `GET /api/v1/dashboard/summary`)** | Day 7 | Expose database-backed `pending_alerts`, `confirmed_alerts`, and `dismissed_alerts` counts, and generate formula-injection-safe `encoding/csv` alert exports capped at `10,000` rows. |

---

## 3. Detection Strategies

### A. Exact Duplicate Matching (Implemented: Day 3)
- **Composite Key (`DuplicateKey`):** Comparable Go struct containing `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)`, grouped in `map[DuplicateKey][]TransactionSnapshot`. Using a struct instead of concatenated strings avoids delimiter ambiguity (e.g., if a vendor ID or invoice contained `"|"`).
- **Excluded Fields:** Internal `id`, `external_transaction_id`, `ingestion_batch_id`, `vendor_name`, raw `invoice_reference`, and `transaction_timestamp` are excluded so cross-batch duplicates and formatting variants still group together.
- **Unordered Pair Generation & Safety Caps:** Groups with `< 2` rows are skipped; multi-row groups count `k*(k-1)/2` overflow-safely before allocating, enforce `MaxTransactionsPerRun = 10,000` and `MaxCandidatePairsPerRun = 10,000`, canonicalize pairs (`FirstTransactionID < SecondTransactionID`), and sort deterministically before transactional PostgreSQL persistence.

### B. Fuzzy Matching via Levenshtein Distance (Implemented: Day 4)
- **Why Candidate Grouping Comes First:** Computing Levenshtein edit distance between strings of rune lengths $m$ and $n$ takes $O(m \cdot n)$ time. Running fuzzy comparison across all $N$ transactions in the database would require $O(N^2)$ pairs and potentially quadratic DP work even when transactions belong to different vendors or amounts.
- **Grouping & Blocking Strategy (`FuzzyGroupKey`):** Group transactions into `map[FuzzyGroupKey][]TransactionSnapshot` keyed on `(VendorID, Currency, AmountMinor)`—intentionally excluding `NormalizedInvoiceReference` so typo variants bucket together—then sort each multi-item group by `(TransactionTimestamp, ID)` and examine only subsequent pairs within an inclusive `30 * 24h` elapsed window (terminating the inner loop early once `b.TransactionTimestamp > a.TransactionTimestamp + 30 days`).
- **Pre-Filters, DP & Threshold Policy:** Exclude identical normalized invoice references (`exact_matches_skipped`), enforce minimum length `5` Unicode code points and `|lenA - lenB| <= 2` (plus theoretical best-case similarity check) before running space-optimized rolling-row Levenshtein DP (`O(min(m, n))` DP working rows plus `O(m + n)` rune slices). Pairs with `edit_distance` in `{1, 2}` and `100 * (maxLen - dist) >= 80 * maxLen` emit canonical `pending` `near_duplicate` alerts (`risk_score = 60`, `severity = "medium"`), bounded by `10,000` scanned rows, `50,000` examined pairs, `20,000,000` DP cells, and `10,000` generated candidates.

#### Fuzzy Pipeline Complexity Analysis
Let $N$ = scanned transactions, $C$ = examined in-window candidate pairs, $D$ = actual Levenshtein calculations, $P$ = qualifying near-duplicate pairs, and $(m_i, n_i)$ = rune lengths for comparison $i$:
- **HashMap Grouping:** $O(N)$ average time and $O(N)$ space (assuming bounded key lengths).
- **Within-Group Timestamp Sorting:** At most $O(N \log N)$ total across groups.
- **Candidate Filtering:** $O(C)$ examined in-window pairs plus bounded traversal and rune-length inspection costs.
- **Levenshtein DP Calculations:** $O(m_i \cdot n_i)$ time and $O(\min(m_i, n_i))$ DP working space (plus $O(m_i + n_i)$ rune conversion storage) per comparison; total DP work across $D$ comparisons is $\sum_{i=1}^{D} m_i \cdot n_i$ (capped at `20,000,000` cells).
- **Candidate Storage & Final Sort:** $O(P)$ space and $O(P \log P)$ time for canonical sorting before persistence.
- **Database I/O (Separate from In-Memory Complexity):** One bounded `LIMIT 10001` read query plus $P$ parameterized `INSERT ... ON CONFLICT ... DO NOTHING` statements inside one `READ COMMITTED` transaction (`uq_alerts_pair_type` B-tree lookups). Without grouping, windowing, pre-filters, and workload limits, unrestricted all-pairs fuzzy matching degrades to quadratic pair growth with expensive DP per pair.

### C. Rule-Based Anomaly Detection & Centralized Risk Scoring (Implemented: Day 5)
1. **Vendor History Grouping (`VendorHistoryKey`):** Groups transactions in `map[VendorHistoryKey][]TransactionSnapshot` keyed on `(VendorID, Currency)`—excluding `AmountMinor` and `NormalizedInvoiceReference`—and sorts each group deterministically by `(TransactionTimestamp ASC, ID ASC)`. Only preceding items (`index < right`) form historical baselines (zero future-data leakage).
2. **Rule 1 (`HIGH_PAYMENT_FREQUENCY`):** Uses a monotonic two-pointer sliding window (`freqLeft`, `right`) over each sorted vendor group, advancing `freqLeft` while `group[freqLeft].TransactionTimestamp < current.TransactionTimestamp - 24h`, and flagging when `right - freqLeft + 1 >= 3`.
3. **Rule 2 (`UNUSUAL_PAYMENT_AMOUNT`):** Uses a monotonic lookback pointer (`lookbackLeft`) for the inclusive `90 * 24h` window, selects at most `K = 20` most recent preceding payments (requiring `>= 5` observations and `current.AmountMinor >= 1,000,000` paise), sorts a copy of those `<= 20` `int64` amounts, computes the **lower median** `amounts[(n-1)/2]`, and checks overflow-safely whether `current.AmountMinor / median >= 3`.
4. **Centralized Risk Scoring (`internal/detection/risk.go`):** Evaluates `RiskPolicy` (`risk_policy_v1`) in $O(1)$ per alert across `exact_duplicate`, `near_duplicate`, `HIGH_PAYMENT_FREQUENCY`, and `UNUSUAL_PAYMENT_AMOUNT`, clamps `final_score = min(100, raw_score)`, maps `0–39: low`, `40–69: medium`, `70–89: high`, `90–100: critical`, and embeds `risk_assessment` in `detection_details`.

#### Anomaly & Scoring Pipeline Complexity Analysis
Let $N$ = scanned transactions, $A$ = generated anomaly candidates, and $K = 20$ (maximum historical observations):
- **Vendor Grouping:** $O(N)$ average time and $O(N)$ space.
- **Chronological Sorting:** At most $O(N \log N)$ total across vendor groups.
- **Frequency Sliding Window:** $O(N)$ total scanning after sorting (`freqLeft` and `right` advance monotonically) with $O(1)$ window state.
- **Unusual Amount Median Calculation:** $O(N)$ amortized lookback pointer advancement plus $O(K \log K)$ sorting on a reusable $O(K)$ slice for eligible transactions, giving at most $O(N \cdot K \log K)$ in-memory comparison/median work.
- **Risk Scoring & Candidate Ordering:** $O(1)$ per alert for fixed factors and $O(A \log A)$ to sort candidates deterministically by `(TransactionID, RuleCode)`.
- **Database I/O (Separate):** One bounded `LIMIT 10001` read query plus $A$ parameterized `INSERT ... ON CONFLICT ... DO NOTHING` statements in one `READ COMMITTED` transaction (`uq_alerts_rule_single` B-tree lookups).

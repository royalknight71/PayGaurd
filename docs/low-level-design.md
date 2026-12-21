# PayGuard — Low-Level Design (LLD)

## 1. Design Philosophy & Layering

PayGuard follows a **practical, idiomatic Go modular monolith** layout avoiding unnecessary enterprise abstractions (no generic repository frameworks, no DI containers, no reflection-heavy ORMs).

### Separation of Concerns
1. **HTTP Handlers (`internal/http/handlers`):** Parse and validate HTTP inputs, pass `r.Context()` with bounded timeouts to services, and write standardized JSON or CSV responses. Handlers contain **zero SQL** and **zero core detection math**.
2. **Application Services & Domain Logic (`internal/ingestion`, `internal/detection`):** Orchestrate CSV parsing, validation, normalization, exact/fuzzy/anomaly detection, risk scoring, manual reviews, and CSV reporting.
3. **Database Operations (`internal/database`, `repository.go`):** Execute parameterized SQL queries via `pgxpool`, manage `READ COMMITTED` transactions (`pgx.Tx`), and map rows to Go structs.
4. **Frontend SPA (`frontend/src`):** React 18 + TypeScript + Tailwind CSS v4 + Recharts dashboard split by route (`React.lazy`) and backed by a typed `fetch` API client (`src/api/client.ts`).

---

## 2. Module Responsibilities (`v1.0.0`)

| Package / Directory | Responsibility |
|---|---|
| `cmd/server/main.go` | Entry point: loads & validates env config (`internal/config`), initializes `log/slog`, connects `pgxpool`, constructs `ingestion.Service` and `detection.Service`, starts `http.Server` with `ReadHeaderTimeout=5s`, `ReadTimeout=30s`, `WriteTimeout=30s`, `IdleTimeout=60s`, and handles graceful `SIGINT`/`SIGTERM` shutdown (`10s` drain). |
| `cmd/generate-dataset/main.go` | Deterministic PCG seeded synthetic CSV generator CLI (`ordinary`, `exact`, `fuzzy`, `frequency`, `unusual_amount`, `mixed`, `concentrated`) emitting Day 2-compliant CSVs and JSON manifests. |
| `internal/config` | Parses & validates `APP_ENV`, `APP_HOST`, `APP_PORT`, `DATABASE_URL`, `LOG_LEVEL`, and 10 `RISK_*` integer weights (`0..100`) with `LogValue` credential redaction. |
| `internal/database` | Configures `pgxpool.Pool` (`MaxConns=10`, `MinConns=2`, `MaxConnLifetime=30m`, `MaxConnIdleTime=5m`, `HealthCheckPeriod=1m`) and runs initial connectivity `Ping`. |
| `internal/ingestion` | `model.go`, `normalization.go` (SHA-256 + `int64` paise parser + invoice normalizer), `parser.go` (UTF-8/BOM + `encoding/csv`), `validation.go`, `service.go` (batch orchestration, intra-file duplicate/conflict checks, pagination), `repository.go` (atomic `pgx.Tx` batch persistence + `transactions` / `ingestion_batches` queries). |
| `internal/detection` | `model.go`, `exact.go`, `levenshtein.go`, `fuzzy.go`, `anomaly.go`, `risk.go`, `review.go` (review validation & formula-safe CSV encoding), `service.go`, and `repository.go` (detection scans, `PersistDuplicateAlerts`, `PersistAnomalyAlerts`, `ListAlerts`, `ListAlertsForExport`, `GetAlertByID`, `GetDashboardSummary`, `ReviewAlert`, `ListAuditLogs`). |
| `internal/http` | `router.go` (14 Go 1.22+ `http.ServeMux` routes), `middleware/middleware.go` (`RequestLogger`, `Recover`), `response/response.go`, and `handlers/{health,ingestion,detection}.go`. |
| `frontend/src` | Route-split pages (`OverviewPage`, `TransactionsPage`, `DetectionPage`, `AlertsPage`, `AuditTrailPage`, `NotFoundPage`), `AlertDetailsDialog`, `FileUpload`, `IngestionResultPanel`, UI primitives, `api/client.ts`, and `utils/formatters.ts` (`BigInt` INR paise formatting). |

---

## 3. Detection Algorithms & Complexity Analysis

### A. Exact Duplicate Matching (`internal/detection/exact.go`)
- **Composite Key (`DuplicateKey`):** Comparable Go struct `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)`, used directly as a map key in `map[DuplicateKey][]TransactionSnapshot` to eliminate delimiter-concatenation bugs.
- **Unordered Pair Generation & Safety Caps:** Groups with `< 2` rows are skipped. Multi-row groups compute $k(k-1)/2$ using overflow-safe `CountGroupPairs`, enforce `MaxTransactionsPerRun = 10,000` and `MaxCandidatePairsPerRun = 10,000`, canonicalize pairs (`FirstTransactionID < SecondTransactionID`), and sort deterministically before `PersistDuplicateAlerts`.
- **Complexity (Exact):** Let $N$ = scanned transactions, $G$ = multi-row duplicate groups, $k_i$ = size of group $i$, and $P = \sum \binom{k_i}{2}$ = total emitted pairs.
  - **Time:** $O(N)$ average for HashMap grouping + $O(\sum k_i \log k_i)$ sorting within multi-row groups + $O(P \log P)$ global pair emission and sorting = **$O(N \log N + P \log P)$** (effectively $O(N)$ when $P \ll N$, and quadratic $O(N^2)$ worst-case within a single giant matching bucket—bounded explicitly by `MaxCandidatePairsPerRun = 10,000`, which caps the largest unsplit bucket at $k \le 141$).
  - **Space:** $O(N + P)$ in-memory snapshots and candidate pairs.

### B. Fuzzy Matching via Levenshtein Distance (`internal/detection/levenshtein.go`, `fuzzy.go`)
- **Grouping & Blocking (`FuzzyGroupKey`):** Groups transactions by `(VendorID, Currency, AmountMinor)` (excluding `NormalizedInvoiceReference`), sorts each multi-row bucket by `(TransactionTimestamp, ID)`, and scans subsequent entries inside the inclusive `30 * 24h` elapsed window with early loop termination once `b.TransactionTimestamp > a.TransactionTimestamp + 30 days`.
- **Pre-Filters & Space-Optimized DP:** Excludes identical normalized invoices (`exact_matches_skipped`), requires `>= 5` Unicode code points, checks `|lenA - lenB| <= 2` and exact integer theoretical best similarity `>= 80%`, and runs rolling-row DP (`levenshteinDistanceBytesWithScratch` for pure ASCII invoices; `levenshteinDistanceRunesWithScratch` for multi-byte UTF-8) reusing caller-allocated `prevDP` and `currDP` slices across pairs.
- **Complexity (Fuzzy):** Let $N$ = scanned transactions, $C$ = examined in-window pairs, $D$ = DP evaluations, $P$ = qualifying pairs, and $L = \max(m, n)$ = max invoice length (bounded by `128` runes).
  - **Time:** $O(N \log N)$ for grouping and timestamp sorting + $O(C)$ pre-filtering + $O(\sum_{i=1}^D m_i n_i)$ DP work + $O(P \log P)$ candidate sorting. Worst case (all $N$ transactions in one vendor/currency/amount/30-day bucket) would approach $O(N^2 L^2)$ without limits; PayGuard bounds worst-case execution via `MaxTransactionsPerRun = 10,000`, `MaxFuzzyComparisonsPerRun = 50,000`, `MaxFuzzyDPCellsPerRun = 20,000,000`, and `MaxCandidatePairsPerRun = 10,000`.
  - **Space:** $O(N + P)$ for snapshots and candidates, **$O(\min(m, n))$** reusable DP working buffers (plus lazy $O(m + n)$ rune slices only for non-ASCII invoices).

### C. Rule-Based Anomaly Detection & Risk Scoring (`internal/detection/anomaly.go`, `risk.go`)
- **Vendor History Grouping (`VendorHistoryKey`):** Groups transactions by `(VendorID, Currency)` and sorts chronologically by `(TransactionTimestamp ASC, ID ASC)`. Baselines strictly use preceding records (`index < right`) so future transactions never leak into earlier evaluations.
- **Rule 1 (`HIGH_PAYMENT_FREQUENCY`):** Monotonic two-pointer sliding window (`freqLeft`, `right`) over `[T - 24h, T]`, flagging `payment_count >= 3`.
- **Rule 2 (`UNUSUAL_PAYMENT_AMOUNT`):** Monotonic lookback pointer (`lookbackLeft`) over `[T - 90*24h, T)`, copying up to $K = 20$ most recent preceding amounts into a reusable buffer (requiring `>= 5` observations and `amount_minor >= 1,000,000` paise), sorting those `<= 20` integers, selecting lower median `amounts[(len-1)/2]`, and evaluating `current / median >= 3`.
- **Complexity (Anomaly):** Let $N$ = scanned transactions, $A$ = generated candidates, and $K = 20$.
  - **Time:** $O(N)$ grouping + $O(N \log N)$ sorting + $O(N)$ sliding-window scanning + $O(N \cdot K \log K)$ bounded median sorting (with fixed $K \le 20$, $K \log K$ is a small constant) + $O(A \log A)$ output sorting = **$O(N \log N + A \log A)$** worst-case (bounded by `MaxTransactionsPerRun = 10,000` and `MaxAnomalyCandidatesPerRun = 10,000`).
  - **Space:** $O(N + A)$ plus $O(K)$ reusable median slice.
- **Centralized Risk Scoring (`risk_policy_v1`):** $O(1)$ per alert; sums configured factor weights (`0..100`), clamps `final_score = min(100, raw_score)`, maps `0–39: low`, `40–69: medium`, `70–89: high`, `90–100: critical`, and embeds `risk_assessment` inside `detection_details`.

---

## 4. Concurrency & Transactional Consistency

- **CSV Ingestion Idempotency:** Byte-level SHA-256 `UNIQUE (file_hash)` plus per-row `UNIQUE (external_transaction_id)` inside a single `READ COMMITTED` `pgx.Tx`. Candidates are sorted by `external_transaction_id` prior to insertion to enforce a deterministic lock acquisition order across concurrent uploads.
- **Alert Deduplication:** `PersistDuplicateAlerts` (`uq_alerts_pair_type` via `LEAST`/`GREATEST`) and `PersistAnomalyAlerts` (`uq_alerts_rule_single`) use `INSERT ... ON CONFLICT ... DO NOTHING RETURNING id` inside one `READ COMMITTED` transaction, preserving existing alert states (`confirmed`/`dismissed`) on reruns and concurrent triggers.
- **Manual Alert Reviews (`ReviewAlert`):** Executes `BEGIN` (`READ COMMITTED`) -> `SELECT status, updated_at FROM alerts WHERE id = $1 FOR UPDATE` -> state/replay validation -> `UPDATE alerts ... WHERE id = $1 AND status = 'pending'` -> `INSERT INTO audit_logs` -> `COMMIT`. Concurrent conflicting requests block on `FOR UPDATE` and observe either an idempotent replay (`200`, `replayed: true`) or `409 REVIEW_CONFLICT`.

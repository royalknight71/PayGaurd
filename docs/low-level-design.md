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

### Implemented in Days 1–4

| Package | Responsibility |
|---|---|
| `cmd/server/main.go` | Application entry point: loads config, initializes `slog` logger, opens `pgxpool`, wires `ingestion` and `detection` repositories and services, configures HTTP router & bounded timeouts (`ReadTimeout`/`WriteTimeout: 30s`), listens for `SIGINT`/`SIGTERM`, and performs graceful shutdown before closing the DB pool. |
| `internal/config` | Parses environment variables (`APP_ENV`, `APP_HOST`, `APP_PORT`, `DATABASE_URL`, `LOG_LEVEL`), applies safe defaults, validates required fields/ranges, and returns a `Config` struct with `LogValue` redaction. |
| `internal/database` | Creates and configures `pgxpool.Pool`, exposes bounded `Ping(ctx)` health check, and cleanly closes the pool on shutdown. |
| `internal/ingestion` | Day 2 ingestion domain and pipeline: `model.go`, `normalization.go`, `parser.go`, `validation.go`, `service.go`, and `repository.go` (atomic `pgx.Tx` persistence & conflict handling). |
| `internal/detection` | Days 3–4 duplicate detection engine: `model.go` (`TransactionSnapshot`, `DuplicateKey`, `FuzzyGroupKey`, `DuplicateCandidate`, `FuzzyDuplicateCandidate`, summaries, `Alert`, limits & errors), `exact.go` (HashMap exact duplicate grouping), `levenshtein.go` (rolling-row Unicode Levenshtein DP and exact integer similarity threshold), `fuzzy.go` (financial grouping, 30-day time-window filtering, exact exclusion, length pre-filters, workload budgets, and `near_duplicate` evidence), `service.go` (exact + fuzzy orchestration, pagination validation, `slog` metrics), and `repository.go` (`LIMIT 10001` snapshot scan, shared `PersistDuplicateAlerts` with `ON CONFLICT DO NOTHING` targeting `uq_alerts_pair_type`, and `JOIN`ed `ListAlerts`). |
| `internal/http/router.go` | Registers `/health`, `/ready`, `POST /api/v1/transactions/import`, `GET /api/v1/ingestion/batches/{id}`, `POST /api/v1/detection/exact`, `POST /api/v1/detection/fuzzy`, and `GET /api/v1/alerts` on Go's `http.ServeMux` wrapped in `RequestLogger` and `Recover` middleware. |
| `internal/http/middleware` | Implements `Recover` and `RequestLogger` using `statusRecorder`. |
| `internal/http/response` | Provides `JSON(w, status, data)` and `Error(w, status, code, message)` helpers. |
| `internal/http/handlers` | Implements `Health`, `Ready`, `IngestionHandler`, and `DetectionHandler` (`RunExactDetection` and `RunFuzzyDetection` with `25s` timeout, and `ListAlerts` with `5s` timeout and query validation). |

### Planned for Days 5–7 (Documented Only — Not Implemented Yet)

| Planned Module | Phase | Responsibility |
|---|---|---|
| **Anomaly Detector** | Day 5 | Rule-based anomaly checks (`rule_anomaly`). |
| **Risk Scoring** | Day 5 | Combine detector outputs into a `0–100` `risk_score`, derive `severity` (`low`, `medium`, `high`, `critical`), and replace Day 3/Day 4 provisional baselines (`80`/`high` and `60`/`medium`). |
| **Manual Review** | Day 7 | Validate state transitions (`pending` -> `confirmed` or `dismissed`), update alert status and `updated_at`, and block invalid transitions. |
| **Audit Logging** | Day 7 | Insert append-only `audit_logs` records inside the same database transaction as ingestion completions or alert reviews. |
| **Reporting** | Day 7 | Aggregate exposure totals, alert counts by severity/status, and stream downloadable CSV/JSON audit reports. |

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

### C. Rule-Based Anomaly Detection (Planned: Day 5)
Simple, deterministic, and explainable rules:
1. **Repeated Invoice Reference Rule:** Same `vendor_id` and `normalized_invoice_reference` appearing across multiple transactions even if amounts differ slightly (catches partial double-billing or split duplicates).
2. **Repeated Vendor Payment Window Rule:** Same `vendor_id`, `currency`, and `amount_minor` occurring multiple times within a configurable short window (e.g., 24 hours or 7 days), even with completely different invoice references.
3. **High-Value Outlier Rule:** A transaction's `amount_minor` exceeds a configurable multiplier (e.g., $3\times$) of that vendor's historical median or average payment (when the vendor has a minimum baseline number of prior transactions, e.g., $\ge 5$), flagging potential fat-finger extra zeros (e.g., ₹2,50,000 instead of ₹25,000).

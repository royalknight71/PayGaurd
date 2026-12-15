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

### Implemented in Days 1–3

| Package | Responsibility |
|---|---|
| `cmd/server/main.go` | Application entry point: loads config, initializes `slog` logger, opens `pgxpool`, wires `ingestion` and `detection` repositories and services, configures HTTP router & bounded timeouts (`ReadTimeout`/`WriteTimeout: 30s`), listens for `SIGINT`/`SIGTERM`, and performs graceful shutdown before closing the DB pool. |
| `internal/config` | Parses environment variables (`APP_ENV`, `APP_HOST`, `APP_PORT`, `DATABASE_URL`, `LOG_LEVEL`), applies safe defaults, validates required fields/ranges, and returns a `Config` struct with `LogValue` redaction. |
| `internal/database` | Creates and configures `pgxpool.Pool`, exposes bounded `Ping(ctx)` health check, and cleanly closes the pool on shutdown. |
| `internal/ingestion` | Day 2 ingestion domain and pipeline: `model.go`, `normalization.go`, `parser.go`, `validation.go`, `service.go`, and `repository.go` (atomic `pgx.Tx` persistence & conflict handling). |
| `internal/detection` | Day 3 exact duplicate detection engine: `model.go` (`TransactionSnapshot`, `DuplicateKey`, `DuplicateCandidate`, `DetectionSummary`, `Alert`, limits & errors), `exact.go` (pure HashMap grouping, overflow-safe pair counting, canonical pair emission, alert payload builder), `service.go` (orchestration, pagination validation, `slog` metrics), and `repository.go` (`LIMIT 10001` snapshot scan, `READ COMMITTED` transactional `ON CONFLICT DO NOTHING` alert persistence, and `JOIN`ed `ListAlerts`). |
| `internal/http/router.go` | Registers `/health`, `/ready`, `POST /api/v1/transactions/import`, `GET /api/v1/ingestion/batches/{id}`, `POST /api/v1/detection/exact`, and `GET /api/v1/alerts` on Go's `http.ServeMux` wrapped in `RequestLogger` and `Recover` middleware. |
| `internal/http/middleware` | Implements `Recover` and `RequestLogger` using `statusRecorder`. |
| `internal/http/response` | Provides `JSON(w, status, data)` and `Error(w, status, code, message)` helpers. |
| `internal/http/handlers` | Implements `Health`, `Ready`, `IngestionHandler`, and `DetectionHandler` (`RunExactDetection` with `25s` timeout and `ListAlerts` with `5s` timeout and query validation). |

### Planned for Days 4–7 (Documented Only — Not Implemented Yet)

| Planned Module | Phase | Responsibility |
|---|---|---|
| **Fuzzy & Anomaly Detectors** | Days 4–5 | Grouped Levenshtein fuzzy matching (`near_duplicate`) and rule-based anomaly checks (`rule_anomaly`). |
| **Risk Scoring** | Day 5 | Combine detector outputs into a `0–100` `risk_score`, derive `severity` (`low`, `medium`, `high`, `critical`), and replace Day 3's provisional `80`/`high` baseline. |
| **Manual Review** | Day 7 | Validate state transitions (`pending` -> `confirmed` or `dismissed`), update alert status and `updated_at`, and block invalid transitions. |
| **Audit Logging** | Day 7 | Insert append-only `audit_logs` records inside the same database transaction as ingestion completions or alert reviews. |
| **Reporting** | Day 7 | Aggregate exposure totals, alert counts by severity/status, and stream downloadable CSV/JSON audit reports. |

---

## 3. Detection Strategies

### A. Exact Duplicate Matching (Implemented: Day 3)
- **Composite Key (`DuplicateKey`):** Comparable Go struct containing `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)`, grouped in `map[DuplicateKey][]TransactionSnapshot`. Using a struct instead of concatenated strings avoids delimiter ambiguity (e.g., if a vendor ID or invoice contained `"|"`).
- **Excluded Fields:** Internal `id`, `external_transaction_id`, `ingestion_batch_id`, `vendor_name`, raw `invoice_reference`, and `transaction_timestamp` are excluded so cross-batch duplicates and formatting variants still group together.
- **Unordered Pair Generation & Safety Caps:** Groups with `< 2` rows are skipped; multi-row groups count `k*(k-1)/2` overflow-safely before allocating, enforce `MaxTransactionsPerRun = 10,000` and `MaxCandidatePairsPerRun = 10,000`, canonicalize pairs (`FirstTransactionID < SecondTransactionID`), and sort deterministically before transactional PostgreSQL persistence.

### B. Fuzzy Matching via Levenshtein Distance (Planned: Day 4)
- **Why Candidate Grouping Comes First:** Computing Levenshtein edit distance between two strings of length $L$ takes $O(L^2)$ time. Running fuzzy comparison across all $N$ transactions in the database would be $O(N^2 \cdot L^2)$, which degrades rapidly as transaction volume grows.
- **Pre-Filtering / Blocking Strategy:** Before running Levenshtein distance, query only candidate transactions that share:
  1. Same `vendor_id`
  2. Same `currency` (`INR`)
  3. Same `amount_minor` (or optionally a very tight amount tolerance if configured)
  4. Within a configurable `transaction_timestamp` window (e.g., $\pm 30$ days)
- **Comparison:** For each candidate pair in that small bucket (excluding exact matches already caught by Exact Matching), compute normalized Levenshtein distance between their `normalized_invoice_reference` values. If distance $\le$ threshold (e.g., `1` or `2`, or similarity ratio $\ge 0.80$), emit a `near_duplicate` alert.

### C. Rule-Based Anomaly Detection (Planned: Day 5)
Simple, deterministic, and explainable rules:
1. **Repeated Invoice Reference Rule:** Same `vendor_id` and `normalized_invoice_reference` appearing across multiple transactions even if amounts differ slightly (catches partial double-billing or split duplicates).
2. **Repeated Vendor Payment Window Rule:** Same `vendor_id`, `currency`, and `amount_minor` occurring multiple times within a configurable short window (e.g., 24 hours or 7 days), even with completely different invoice references.
3. **High-Value Outlier Rule:** A transaction's `amount_minor` exceeds a configurable multiplier (e.g., $3\times$) of that vendor's historical median or average payment (when the vendor has a minimum baseline number of prior transactions, e.g., $\ge 5$), flagging potential fat-finger extra zeros (e.g., ₹2,50,000 instead of ₹25,000).

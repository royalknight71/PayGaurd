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

### Implemented in Days 1–2

| Package | Responsibility |
|---|---|
| `cmd/server/main.go` | Application entry point: loads config, initializes `slog` logger, opens `pgxpool`, wires `ingestion.PostgresRepository` and `ingestion.Service`, configures HTTP router & bounded timeouts (`ReadTimeout`/`WriteTimeout: 30s`), listens for `SIGINT`/`SIGTERM`, and performs graceful shutdown before closing the DB pool. |
| `internal/config` | Parses environment variables (`APP_ENV`, `APP_HOST`, `APP_PORT`, `DATABASE_URL`, `LOG_LEVEL`), applies safe defaults, validates required fields/ranges, and returns a `Config` struct with `LogValue` redaction. |
| `internal/database` | Creates and configures `pgxpool.Pool`, exposes bounded `Ping(ctx)` health check, and cleanly closes the pool on shutdown. |
| `internal/ingestion` | Day 2 ingestion domain and pipeline: `model.go` (domain types, limits, identity comparison), `normalization.go` (SHA-256, exact `ParseAmountMinor` paise parser, `NormalizeInvoiceReference`), `parser.go` (UTF-8/BOM + `encoding/csv` parser), `validation.go` (row field validation & UTC timestamp checks), `service.go` (intra-file policy, deterministic sorting, error capping), and `repository.go` (atomic `pgx.Tx` persistence & conflict handling). |
| `internal/http/router.go` | Registers `/health`, `/ready`, `POST /api/v1/transactions/import`, and `GET /api/v1/ingestion/batches/{id}` on Go's `http.ServeMux` wrapped in `RequestLogger` and `Recover` middleware. |
| `internal/http/middleware` | Implements `Recover` and `RequestLogger` using `statusRecorder`. |
| `internal/http/response` | Provides `JSON(w, status, data)` and `Error(w, status, code, message)` helpers. |
| `internal/http/handlers` | Implements `Health` (`GET /health`), `Ready` (`GET /ready`), and `IngestionHandler` (`ImportTransactions` with bounded multipart parsing and `GetIngestionBatch`). |

### Planned for Days 3–7 (Documented Only — Not Implemented Yet)

| Planned Module | Phase | Responsibility |
|---|---|---|
| **Detection Algorithms** | Days 3–5 | Run exact hash duplicate detection, grouped Levenshtein fuzzy matching, and rule-based anomaly checks against existing `transactions`. |
| **Risk Scoring** | Day 5 | Combine detector outputs into a `0–100` `risk_score`, derive `severity` (`low`, `medium`, `high`, `critical`), and construct the human-readable `reason` and `detection_details` JSONB payload. |
| **Alert Management** | Days 3–5 | Insert deduplicated `alerts` rows (defaulting to `status = 'pending'`), query/filter alerts for the API, and link `transaction_id` / `related_transaction_id`. |
| **Manual Review** | Day 7 | Validate state transitions (`pending` -> `confirmed` or `dismissed`), update alert status and `updated_at`, and block invalid transitions. |
| **Audit Logging** | Day 7 | Insert append-only `audit_logs` records inside the same database transaction as ingestion completions or alert reviews. |
| **Reporting** | Day 7 | Aggregate exposure totals, alert counts by severity/status, and stream downloadable CSV/JSON audit reports. |

---

## 3. Planned Detection Strategies (Design Specification Only)

> **Note:** None of these algorithms are implemented on Day 1. They are specified here to ensure the Day 1 database schema and indexes align with Days 3–5 requirements.

### A. Exact Duplicate Matching (Planned: Day 3)
- **Canonical Key:** Construct a canonical string from:
  `vendor_id + "|" + normalized_invoice_reference + "|" + currency + "|" + strconv.FormatInt(amount_minor, 10)`
- **Hashing:** Compute a deterministic hash (e.g., SHA-256 hex digest) of the canonical tuple, or index directly on `(vendor_id, normalized_invoice_reference, currency, amount_minor)`.
- **Why Hash-Based Matching Helps:** Comparing every incoming transaction against all historical transactions pairwise costs $O(N \times M)$ string comparisons. Using a hash map (in memory for a batch) and an indexed lookup in PostgreSQL reduces exact candidate identification to $O(1)$ average lookup time per transaction, avoiding unnecessary pairwise scans.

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

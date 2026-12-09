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

### Implemented in Day 1

| Package | Responsibility |
|---|---|
| `cmd/server/main.go` | Application entry point: loads config, initializes `slog` logger, opens `pgxpool`, verifies initial DB connectivity with bounded timeout, wires router & HTTP server with timeouts, listens for `SIGINT`/`SIGTERM`, and performs graceful shutdown before closing the DB pool. |
| `internal/config` | Parses environment variables (`APP_ENV`, `APP_PORT`, `DATABASE_URL`, `LOG_LEVEL`), applies safe defaults for non-sensitive settings, validates required fields/ranges, and returns an immutable `Config` struct. |
| `internal/database` | Creates and configures `pgxpool.Pool`, exposes bounded `Ping(ctx)` health check, and cleanly closes the pool on shutdown. |
| `internal/http/router.go` | Registers routes on Go's standard `http.ServeMux` (using Go 1.22+ method+path patterns like `GET /health`) and wraps the mux in essential middleware. |
| `internal/http/middleware` | Implements `Recover` (catches panics, logs error, returns HTTP 500 JSON error) and `RequestLogger` (wraps `http.ResponseWriter` to capture exact status code and logs method, path, status, duration). |
| `internal/http/response` | Provides lightweight helpers `JSON(w, status, data)` and `Error(w, status, code, message)` ensuring consistent `Content-Type: application/json` headers and uniform error envelopes. |
| `internal/http/handlers` | Implements `Health` (`GET /health`) and `Ready` (`GET /ready`) using a minimal `Pinger` interface and short context timeout. |

### Planned for Days 2–7 (Documented Only — Not Implemented on Day 1)

| Planned Module | Phase | Responsibility |
|---|---|---|
| **Transaction Ingestion** | Day 2 | Stream-read uploaded CSVs, compute SHA-256 `file_hash`, create `ingestion_batches` row, track `total_rows`, `accepted_rows`, `rejected_rows`, and persist valid rows inside a transaction. |
| **Transaction Validation & Normalization** | Day 2 | Verify required columns, parse INR decimal strings safely to `int64` paise without `float64` (e.g., string-splitting rupees and paise), enforce `currency == "INR"` and `amount_minor > 0`, and produce `normalized_invoice_reference` (trim, uppercase, strip separators like `-`, `/`, spaces). |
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

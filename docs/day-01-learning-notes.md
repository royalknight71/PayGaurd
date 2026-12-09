# PayGuard — Day 1 Learning & Interview Notes

This guide summarizes the core backend, database, and architecture concepts actually implemented in PayGuard on Day 1, along with interview-ready Q&A.

---

## Part 1: Concepts Implemented in Day 1

### 1. Go Modules (`backend/go.mod`, `backend/go.sum`)
- `go.mod` defines the module path (`github.com/royalknight71/PayGaurd/backend`), the Go toolchain version, and direct/indirect dependencies (`github.com/jackc/pgx/v5`).
- `go.sum` stores cryptographic checksums of every dependency version to guarantee reproducible, tamper-evident builds.

### 2. Go Application Entry Point (`backend/cmd/server/main.go`)
- Placing `main.go` under `cmd/server/` follows standard Go project layout, keeping `main` minimal: wiring configuration, logging, DB pool, router, HTTP server timeouts, and signal-driven graceful shutdown.
- Delegating startup logic to a `run() error` helper allows `defer` cleanup (`pool.Close()`, `cancel()`) to execute reliably before `os.Exit(1)` on startup failure (`os.Exit` alone skips deferred functions).

### 3. Modular Monolith (`backend/internal/`)
- Go enforces encapsulation via the special `internal/` directory: packages under `backend/internal/...` cannot be imported by external Go modules.
- Day 1 separates `internal/config`, `internal/database`, and `internal/http` (`handlers`, `middleware`, `response`, `router.go`) cleanly without premature microservices or heavy frameworks.

### 4. Environment-Based Configuration (`internal/config`)
- Configuration is read from environment variables (`APP_ENV`, `APP_HOST`, `APP_PORT`, `LOG_LEVEL`, `DATABASE_URL`) rather than hardcoded constants.
- Safe defaults exist for non-sensitive settings (`APP_ENV=development`, `APP_HOST=127.0.0.1`, `APP_PORT=8080`, `LOG_LEVEL=info`), keeping the unauthenticated local server bound to loopback while `DATABASE_URL` is strictly required and validated (scheme, host, DB name).
- `Config` implements `slog.LogValuer` so `DatabaseURL` is redacted (`[REDACTED]`) if ever logged.

### 5. Database Connection Pooling (`internal/database`)
- `pgxpool.NewWithConfig` maintains a thread-safe pool of PostgreSQL connections (`MaxConns=10`, `MinConns=2`, `MaxConnLifetime=30m`, `MaxConnIdleTime=5m`).
- Connections are reused across concurrent HTTP request goroutines, avoiding per-request TCP/authentication overhead.

### 6. Database Migrations (`backend/migrations/`)
- Schema changes are tracked as versioned SQL pairs: `000001_initial_schema` and `000002_alert_deduplication_and_rules` (`.up.sql` forward and `.down.sql` rollback).
- Never silently edit a migration that has already been applied to a persistent database; add a forward migration instead so existing databases stay in sync without losing data.
- Wrapping DDL in `BEGIN; ... COMMIT;` ensures atomic execution in PostgreSQL—either the entire schema migration succeeds or none of it applies.

### 7. Primary Keys and Foreign Keys
- Every table uses `BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY`, a SQL-standard sequential 64-bit surrogate key.
- Foreign keys (`transactions.ingestion_batch_id -> ingestion_batches.id`, `alerts.transaction_id -> transactions.id`) use `ON DELETE RESTRICT` so parent financial records cannot be accidentally deleted while dependent records exist.

### 8. Database Constraints
- **Domain Integrity:** `CHECK (amount_minor > 0)` prevents zero/negative payments in MVP; `CHECK (currency = 'INR')` restricts currency; `CHECK (risk_score BETWEEN 0 AND 100)` bounds scores; `CHECK (status IN (...))` restricts state enums.
- **Self-Reference Guard:** `CHECK (related_transaction_id IS NULL OR related_transaction_id <> transaction_id)` guarantees an alert never links a transaction to itself.
- **Idempotency Constraints:** `UNIQUE (file_hash)` on `ingestion_batches` and `UNIQUE (external_transaction_id)` on `transactions` prevent duplicate technical imports while deliberately allowing distinct business payments sharing invoice/amount.

### 9. Database Indexes
- B-tree composite index `idx_transactions_candidate_match (vendor_id, currency, amount_minor, transaction_timestamp)` accelerates future duplicate/fuzzy candidate grouping and also serves `vendor_id` lookups via leftmost prefix.
- Expression and partial unique indexes (`uq_alerts_pair_type`, `uq_alerts_rule_single`, `uq_alerts_rule_pair`) prevent duplicate and reversed-order `(101, 102)` / `(102, 101)` alerts using `LEAST`/`GREATEST`, while allowing multiple distinct `rule_code` findings on the same transaction.

### 10. Integer Representation of Financial Amounts
- Money is stored as `int64` / `BIGINT` in **paise** (`amount_minor`), eliminating binary floating-point rounding errors (like `0.1 + 0.2 = 0.30000000000000004`).

### 11. REST API Foundations (`internal/http/response`, `router.go`)
- Uses Go's standard `http.ServeMux` with method-specific routing (`GET /health`, `GET /ready`).
- `response.JSON` and `response.Error` serialize payloads before writing headers so encoding failures never leave a half-written `200 OK` response.

### 12. HTTP Middleware (`internal/http/middleware`)
- Middleware wraps `http.Handler` using the standard `func(http.Handler) http.Handler` pattern.
- `RequestLogger` wraps `http.ResponseWriter` in a `statusRecorder` to capture the real status code (defaulting to `200` if `Write` is called without `WriteHeader`) and logs method, path (excluding query string), status, and duration.
- `Recover` catches panics via `defer recover()`, logs stack traces server-side, and sends a safe generic HTTP `500` JSON error only if response headers have not yet been flushed.

### 13. Structured Logging (`log/slog`)
- Uses Go's standard `log/slog` with typed attributes (`slog.String`, `slog.Int`, `slog.Duration`). Uses text format in `development` for readability and JSON format in `staging`/`production` for log aggregation.

### 14. Liveness vs. Readiness (`GET /health` vs. `GET /ready`)
- `/health` checks only whether the HTTP process is running (no DB call).
- `/ready` checks PostgreSQL connectivity via a minimal `Pinger` interface and returns `200` (`ready`) or `503` (`not_ready`) without exposing raw DB errors.

### 15. Context Timeouts
- Startup DB verification (`10s` overall, `5s` ping), readiness checks (`2s`), and graceful shutdown (`10s`) all use `context.WithTimeout` with `defer cancel()` so hung network calls cannot block indefinitely or leak timers.

### 16. Graceful Shutdown
- `signal.NotifyContext` listens for `SIGINT` and `SIGTERM`. Upon signal, `srv.Shutdown(shutdownCtx)` stops accepting new connections, waits for active HTTP requests to finish (up to 10s), and then closes `pgxpool.Pool`.

### 17. Unit Testing (`testing` and `net/http/httptest`)
- Config tests inject a map lookup function (`LoadFromLookup`) to test validation without mutating global env state.
- Handler and middleware tests use `httptest.NewRequest` and `httptest.NewRecorder` plus a `fakePinger` mock implementing `handlers.Pinger` to test both healthy (`200`) and failing (`503`) readiness paths deterministically.

---

## Part 2: 15 Technical Interview Questions & Answers

1. **Why did you store monetary amounts in `BIGINT` paise instead of `float64` or `DOUBLE PRECISION`?**
   Binary floating-point numbers cannot represent base-10 decimals like `0.1` or `0.2` exactly, leading to rounding drift and unreliable equality checks (`a == b`). Integer minor units (`int64` paise) make comparisons, sums, and indexing 100% exact.

2. **Why does `transactions` have a `UNIQUE` constraint on `external_transaction_id` but NOT on `(vendor_id, normalized_invoice_reference, amount_minor)`?**
   `external_transaction_id` uniqueness blocks importing the exact same technical record twice across overlapping CSVs. By contrast, two distinct payment IDs (`TXN-1001`, `TXN-1009`) with the same vendor, invoice, and amount represent an actual duplicate payment—which PayGuard must store in order to detect and flag.

3. **How do the partial unique indexes on `alerts` prevent both reversed duplicate pairs and suppressed anomaly rules?**
   `uq_alerts_pair_type` indexes `(LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), alert_type)` so `(101, 102)` and `(102, 101)` map to the same canonical key. For `rule_anomaly`, `rule_code` is required non-null and indexed (`uq_alerts_rule_single`, `uq_alerts_rule_pair`) so different rules on the same transaction remain distinct while repeated runs for the same `rule_code` are deduplicated.

4. **What is the difference between `/health` and `/ready`?**
   `/health` is a liveness probe checking whether the Go process itself is alive (independent of DB). `/ready` is a readiness probe checking whether dependencies like PostgreSQL are reachable (`200` vs `503`). Separating them prevents orchestrators from restarting healthy app containers during a brief DB blip.

5. **Why is `RequestLogger` placed outside `Recover` in the middleware chain (`RequestLogger(Recover(mux))`)?**
   If a handler panics, the inner `Recover` middleware catches it and writes a `500` response. Because `RequestLogger` is outer, execution returns normally to `RequestLogger`, which logs the `500` status code and request duration. If `Recover` were outer, the panic would skip `RequestLogger`.

6. **How does `statusRecorder` handle handlers that write body bytes without calling `WriteHeader`?**
   In `net/http`, calling `Write` without `WriteHeader` implicitly sends `200 OK`. `statusRecorder` initializes `statusCode` to `http.StatusOK` and guards `WriteHeader` with a `wroteHeader` boolean so the captured status is always accurate and duplicate `WriteHeader` calls are ignored.

7. **Why does `Recover` track `wroteHeader` before sending HTTP 500?**
   Once headers/bytes have been flushed to the client, HTTP forbids changing the status code. Checking `!rec.wroteHeader` ensures `Recover` sends a clean JSON `500` when possible without corrupting an already-started stream.

8. **Why use `pgxpool` instead of opening a connection per request?**
   Opening a new PostgreSQL connection requires TCP handshakes and authentication on every request, adding milliseconds of latency and risking `max_connections` exhaustion. `pgxpool` maintains reusable, health-checked connections safely across goroutines.

9. **Why define the `Pinger` interface inside `internal/http/handlers` instead of `internal/database`?**
   Following Go's "accept interfaces, return structs" idiom, defining the tiny `Pinger` interface at the consumer (`handlers`) decouples HTTP handler tests from PostgreSQL without forcing `database` to export unnecessary abstractions, while `*pgxpool.Pool` satisfies `Pinger` implicitly.

10. **How does graceful shutdown work in `cmd/server/main.go`?**
    `signal.NotifyContext` catches `SIGINT`/`SIGTERM`. When triggered, `srv.Shutdown(shutdownCtx)` stops accepting new TCP connections and waits up to 10 seconds for in-flight requests to complete before `defer pool.Close()` closes database connections.

11. **Why configure `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, and `IdleTimeout` on `http.Server`?**
    `http.ListenAndServe` uses a default `http.Server` with no timeouts, leaving the server vulnerable to Slowloris attacks and hung connections consuming goroutines/file descriptors. Explicit timeouts bound resource usage.

12. **Why did you use `internal/` in the Go directory layout?**
    The Go compiler enforces that packages inside `internal/` can only be imported by packages rooted inside the parent directory (`github.com/royalknight71/PayGaurd/backend`). This cleanly enforces modular monolith boundaries.

13. **What is the purpose of `BEGIN; ... COMMIT;` in the SQL migrations?**
    PostgreSQL supports transactional DDL. Wrapping table and index creation in a transaction ensures that if any statement fails midway, the entire migration rolls back cleanly instead of leaving a half-created schema.

14. **Why does `idx_transactions_candidate_match` put `(vendor_id, currency, amount_minor, transaction_timestamp)` in that order?**
    Equality columns (`vendor_id`, `currency`, `amount_minor`) come before the range column (`transaction_timestamp`). This allows PostgreSQL to narrow straight to exact/fuzzy candidate buckets in the B-tree and range-scan only the configured time window, while also serving `vendor_id`-only queries via leftmost prefix.

15. **Why choose a modular monolith over microservices for PayGuard?**
    A modular monolith gives clean code separation with zero distributed-systems overhead (no network latency, no eventual consistency, no Kafka/Kubernetes ops), making it faster to build, easier to debug, and well-matched to a single-team FinTech auditing MVP.

# PayGuard — Engineering Decisions Log (Days 1–2)

This document records the key architectural and technical decisions made across PayGuard. Each entry captures the decision, rationale, alternatives considered, and trade-offs.

---

### ED-01: Go (Golang) as Backend Language
- **Decision:** Use Go with the standard library `net/http` router and `log/slog`.
- **Reason:** Go provides strong static typing, fast compilation, low memory overhead, built-in concurrency and graceful shutdown primitives, and a mature standard library (`net/http`, `testing`, `log/slog`) that minimizes third-party dependency bloat.
- **Alternative Considered:** Node.js/Express or Python/FastAPI.
- **Trade-Off:** Go requires explicit error handling and slightly more boilerplate for JSON serialization than Python/JS, in exchange for compile-time safety, predictable performance, and fewer runtime surprises.

### ED-02: PostgreSQL as Primary Database
- **Decision:** Use PostgreSQL 16 via `pgx/v5` (`pgxpool`).
- **Reason:** Financial auditing workflows require ACID transactions, strong relational integrity (foreign keys, `CHECK` constraints, partial unique indexes), exact `BIGINT` storage, and composite indexing for candidate transaction grouping.
- **Alternative Considered:** SQLite or MongoDB.
- **Trade-Off:** PostgreSQL requires running a database service (handled via Docker Compose) rather than an embedded file like SQLite, but offers superior concurrency, richer constraint enforcement, and production-realistic SQL patterns.

### ED-03: Modular Monolith Architecture
- **Decision:** Build PayGuard as a single Go modular monolith with separate internal packages (`config`, `database`, `http`, and future domain modules).
- **Reason:** PayGuard serves a cohesive single domain (AP transaction auditing) developed by one engineer. A modular monolith keeps module boundaries clean while allowing atomic cross-module database transactions and single-binary execution.
- **Alternative Considered:** Microservices (separate ingestion, detection, and review services).
- **Trade-Off:** Individual modules cannot scale independently on separate servers without refactoring later, but avoiding network boundaries eliminates distributed failure modes, serialization overhead, and unnecessary deployment complexity.

### ED-04: Integer Minor Units (Paise) for Financial Amounts
- **Decision:** Represent all INR monetary values as `int64` in Go and `BIGINT` in PostgreSQL (`amount_minor`, where `1 INR = 100 paise`).
- **Reason:** Binary floating-point types (`float64`, `DOUBLE PRECISION`) suffer from IEEE 754 representation drift (e.g., `0.1 + 0.2 != 0.3`), which breaks exact amount comparisons and financial totals.
- **Alternative Considered:** `float64` or PostgreSQL `NUMERIC(18,2)` mapped to decimal libraries.
- **Trade-Off:** Displaying values in UI/reports requires dividing/formatting paise into rupees (`₹`), and fractional sub-paise calculations (not needed in PayGuard MVP) would require scaling; however, integer arithmetic is exact, fast, and standard across payment infrastructure.

### ED-05: Separate Exact Matching and Fuzzy Matching Mechanisms
- **Decision:** Implement exact duplicate detection (canonical hash/equality) and near-duplicate detection (grouped Levenshtein edit distance) as distinct detectors in future phases.
- **Reason:** Exact matching runs in $O(1)$ per record via hashing/index lookup with high precision, whereas Levenshtein matching is computationally heavier ($O(L^2)$ per string pair) and must be restricted to pre-filtered candidate buckets (same vendor, currency, amount, time window).
- **Alternative Considered:** Running fuzzy string matching across all pairs or relying solely on exact string equality.
- **Trade-Off:** Two detection paths require separate alert types (`exact_duplicate` vs. `near_duplicate`) and risk weights, but this separation improves both performance and explainability for analysts.

### ED-06: Mandatory Manual Review for Suspicious Alerts
- **Decision:** Default every generated alert to `status = 'pending'` and require an analyst to mark it `confirmed` or `dismissed`.
- **Reason:** Automated rules cannot reliably distinguish intentional fraud from human entry mistakes or legitimate recurring retainers without business context. Automatically blocking or labeling payments as "fraud" risks false accusations and operational disruption.
- **Alternative Considered:** Auto-blocking or auto-confirming high-score alerts.
- **Trade-Off:** Requires human review bandwidth for pending queues, but preserves accountability, auditability, and zero false-positive automated blocks.

### ED-07: Preserving Duplicate Business Payments in `transactions`
- **Decision:** Enforce `UNIQUE (external_transaction_id)` to block duplicate technical record ingestion, while **omitting** any unique constraint on `(vendor_id, normalized_invoice_reference, amount_minor)`.
- **Reason:** If the database rejected rows sharing `(vendor_id, invoice_reference, amount_minor)`, PayGuard could never store two actual duplicate payments made under separate payment IDs (`TXN-1001` and `TXN-1009`)—rendering duplicate payment detection impossible. PayGuard MVP assumes a single logical transaction source where `external_transaction_id` values are stable and unique; supporting multiple independent sources in the future would require a source-aware key such as `UNIQUE (source_system, external_transaction_id)`.
- **Alternative Considered:** Enforcing a unique constraint on `(vendor_id, invoice_reference, amount_minor)` at the table level, or adding multi-source tables on Day 1.
- **Trade-Off:** Application ingestion logic (Day 2) must clearly distinguish identical source re-uploads from conflicting financial attributes on the same `external_transaction_id` (treating conflicts as data integrity errors rather than silently ignoring them).

### ED-08: Separate `/health` (Liveness) and `/ready` (Readiness) Endpoints
- **Decision:** Expose `GET /health` without database checks and `GET /ready` with a bounded-timeout PostgreSQL ping.
- **Reason:** Liveness answers whether the Go process is alive and responsive; if PostgreSQL blips momentarily, restarting the Go process will not fix the database and can cause crash loops. Readiness answers whether the backend can actually serve DB-backed traffic (`200` vs. `503`).
- **Alternative Considered:** A single `/health` endpoint that always pings the database.
- **Trade-Off:** Requires maintaining two small endpoints instead of one, which is negligible and aligns with standard container/orchestrator health probe semantics.

### ED-09: Database Connection Pooling (`pgxpool`)
- **Decision:** Use `pgxpool.Pool` with explicit `MaxConns`, `MinConns`, `MaxConnLifetime`, `MaxConnIdleTime`, and `HealthCheckPeriod`.
- **Reason:** Opening a new TCP + TLS/auth PostgreSQL connection per HTTP request adds high latency and exhausts database connection limits under load. Pooling reuses validated connections safely across concurrent HTTP goroutines.
- **Alternative Considered:** Creating a single `*pgx.Conn` per request or sharing one unpooled connection with a mutex.
- **Trade-Off:** Pool sizing must be tuned appropriately if deployed with multiple replicas, though `MaxConns = 10` is well-suited for local and single-instance MVP workloads.

### ED-10: Excluding Message Brokers (Kafka / RabbitMQ)
- **Decision:** Do not introduce Kafka, RabbitMQ, or background broker infrastructure.
- **Reason:** MVP batch sizes are modest and synchronous in-process execution inside the Go modular monolith is dramatically simpler to build, test, debug, and explain.
- **Alternative Considered:** Event-driven ingestion using Kafka/RabbitMQ consumers.
- **Trade-Off:** Very large multi-million-row CSV uploads would block an HTTP request longer unless moved to an in-process worker or DB-backed job queue later, which is out of scope for the MVP.

### ED-11: Synthetic Financial Data for Educational Use
- **Decision:** Build and test PayGuard exclusively with synthetic INR transaction data.
- **Reason:** Real corporate payment datasets contain sensitive PII, bank details, and proprietary vendor contracts, and connecting to real payment rails requires strict regulatory and security compliance beyond an educational project.
- **Alternative Considered:** Attempting to source anonymized real corporate AP exports.
- **Trade-Off:** Synthetic datasets may not capture every messy real-world ERP edge case, but allow controlled, reproducible testing of exact duplicates, typos, and anomalies.

### ED-12: Canonical Unordered Pair & `rule_code` Alert Deduplication
- **Decision:** Use PostgreSQL `LEAST`/`GREATEST` expression partial unique indexes (`uq_alerts_pair_type`, `uq_alerts_rule_pair`) for pair-based alerts and introduce a `rule_code` column (`uq_alerts_rule_single`) required on `rule_anomaly` alerts, alongside `CHECK` constraints requiring `related_transaction_id` on `exact_duplicate`/`near_duplicate`.
- **Reason:** Simple `(transaction_id, related_transaction_id, alert_type)` uniqueness allowed reversed pairs `(101, 102)` and `(102, 101)` to create duplicate alerts, and a single `(transaction_id, alert_type)` index would have prevented two distinct anomaly rules (e.g., `HIGH_VALUE_OUTLIER` and `REPEATED_VENDOR_WINDOW`) from coexisting on the same transaction.
- **Alternative Considered:** Enforcing `transaction_id < related_transaction_id` ordering on inserts or bundling all rules into one row without `rule_code`.
- **Trade-Off:** `LEAST`/`GREATEST` preserves whichever transaction was flagged as primary in `transaction_id` without requiring callers to swap IDs, while `rule_code` remains lightweight and avoids a separate rules lookup table on Day 1.

### ED-13: Default Localhost Binding (`APP_HOST=127.0.0.1`)
- **Decision:** Default `APP_HOST` to `127.0.0.1` instead of binding `:8080` (`0.0.0.0:8080`).
- **Reason:** Because Day 1 does not implement authentication yet, binding to `0.0.0.0` would expose the local server to other devices on the same LAN. Defaulting to `127.0.0.1` keeps development endpoints loopback-only while allowing explicit `APP_HOST=0.0.0.0` override for future container deployments.
- **Alternative Considered:** Binding `:8080` unconditionally or adding early authentication middleware on Day 1.
- **Trade-Off:** Container deployments in later phases must explicitly set `APP_HOST=0.0.0.0`, which is standard 12-factor configuration.

---

## Day 2 Decisions (Transaction Ingestion, Validation, Normalization & Idempotency)

### ED-14: CSV as the MVP Ingestion Format
- **Decision:** Accept vendor transaction uploads as RFC-4180-style UTF-8 CSV files with a fixed 7-column header order.
- **Reason:** Every accounting/ERP tool (Tally, SAP, Zoho Books, Excel) exports payment ledgers as CSV, making it simple to inspect, generate synthetic datasets for, and parse with Go's standard library.
- **Alternative Considered:** JSON array uploads or Excel (`.xlsx`) files.
- **Trade-Off:** CSV lacks native column data types (requiring strict string parsing for amounts and timestamps) and requires an exact column contract, but avoids external spreadsheet libraries and keeps synthetic datasets human-readable.

### ED-15: Synchronous Bounded Ingestion Over Async Workers
- **Decision:** Process CSV uploads synchronously inside the HTTP request handler using bounded in-memory buffers (`5 MiB`, `10,000` records, `25s` ingestion timeout, `30s` HTTP read/write timeouts).
- **Reason:** For MVP batch sizes, synchronous processing gives clients immediate `201`/`200` results with row-level validation feedback without needing job queues, polling UIs, object storage, or background workers.
- **Alternative Considered:** Uploading files to disk/S3 and processing asynchronously via goroutine workers or a message queue.
- **Trade-Off:** Large multi-million-row files are intentionally unsupported in the MVP and would need asynchronous chunked ingestion later, but synchronous execution keeps failure handling and transaction boundaries straightforward.

### ED-16: Using Go's Standard `encoding/csv` Package
- **Decision:** Parse uploaded bytes with `encoding/csv.NewReader` (`FieldsPerRecord = 7`) rather than splitting lines with `strings.Split`.
- **Reason:** Real-world vendor names frequently contain commas (`"Alpha Supplies, Pvt. Ltd."`), escaped quotes, or embedded newlines inside quoted fields. Manual splitting breaks on quoted commas and miscounts columns.
- **Alternative Considered:** Manual `strings.Split(line, ",")` or third-party CSV reflection libraries.
- **Trade-Off:** `encoding/csv` requires explicit index mapping per column, which is slightly verbose for 7 fields, in exchange for zero dependencies and RFC-4180 compliance.

### ED-17: SHA-256 for File-Level Identity
- **Decision:** Compute a lowercase hex SHA-256 digest (`crypto/sha256`) over the exact raw uploaded file bytes and enforce `UNIQUE (file_hash)` on `ingestion_batches`.
- **Reason:** SHA-256 is cryptographically collision-resistant and deterministic across identical byte streams regardless of filename or upload time.
- **Alternative Considered:** MD5, CRC32, or checking only `original_filename`.
- **Trade-Off:** SHA-256 only catches byte-identical re-uploads (different whitespace or row order produces a new hash), and MD5/CRC32 are weaker/non-cryptographic; cross-file row overlap must still be caught per transaction.

### ED-18: File Hashing Alone Is Insufficient for Row Deduplication
- **Decision:** Pair SHA-256 `file_hash` idempotency with per-row `UNIQUE (external_transaction_id)` checks inside `transactions`.
- **Reason:** Finance teams routinely export overlapping date ranges (e.g., `week1.csv` and `week1_and_week2.csv`). Those files have different SHA-256 hashes even though they share many identical transaction IDs.
- **Alternative Considered:** Relying solely on file-level hashing.
- **Trade-Off:** Requires per-row uniqueness checking and conflict comparison against PostgreSQL, but guarantees overlapping exports neither duplicate rows nor hide conflicts.

### ED-19: Decimal-String Parsing to `int64` Paise Without Floating Point
- **Decision:** Parse rupee strings in `ParseAmountMinor` by splitting integer and fractional digits into `int64` paise with explicit overflow checks—never using `float32`/`float64` or `strconv.ParseFloat`.
- **Reason:** Binary floating-point types cannot represent decimals like `0.10` or `1250.75` exactly and can silently round excessive decimal places.
- **Alternative Considered:** `strconv.ParseFloat(s, 64)` multiplied by `100`, or adding an external decimal package.
- **Trade-Off:** Custom string parsing requires handling edge cases (`"100"`, `"100.5"`, `"100.50"`, overflow, negative/scientific rejection) via unit tests, but has zero dependencies and exact precision.

### ED-20: Storing Original and Normalized Invoice References Separately
- **Decision:** Persist both `invoice_reference` (trimmed original) and `normalized_invoice_reference` (uppercased, whitespace/`-`/`_`/`/` stripped) in separate columns.
- **Reason:** Normalization can map distinct raw strings (like `INV-101` and `INV/101`) to the same canonical value (`INV101`). Keeping the raw string preserves auditability for analysts while the normalized value enables fast matching.
- **Alternative Considered:** Overwriting `invoice_reference` with the normalized string, or computing normalization on the fly during queries.
- **Trade-Off:** Adds one extra `VARCHAR(128)` column per row, which is negligible compared to preserving original evidence and enabling indexed lookups.

### ED-21: Distinguishing Repeated Source Records from Duplicate Business Payments
- **Decision:** Reject repeated `external_transaction_id` records as `DUPLICATE_SOURCE_RECORD` (or `TRANSACTION_ID_CONFLICT` if financial attributes differ), while accepting distinct `external_transaction_id`s that share vendor, normalized invoice, and amount.
- **Reason:** Same-ID retries are technical pipeline duplicates, whereas distinct payment IDs (`TXN-DUP-001`, `TXN-DUP-002`) with identical invoice/amount represent potential real duplicate disbursements that Day 3 detection must analyze.
- **Alternative Considered:** Deduplicating on `(vendor_id, normalized_invoice_reference, amount_minor)` during ingestion.
- **Trade-Off:** Requires careful identity comparison (`SameFinancialIdentity`) during ingestion, but prevents ingestion from silently hiding actual duplicate payments.

### ED-22: PostgreSQL Unique Constraints for Concurrency Protection
- **Decision:** Rely on PostgreSQL `UNIQUE (file_hash)` and `UNIQUE (external_transaction_id)` with `INSERT ... ON CONFLICT DO NOTHING` under `READ COMMITTED` isolation, plus deterministic candidate sorting by `external_transaction_id`.
- **Reason:** Application-level `SELECT`-then-`INSERT` checks race under simultaneous uploads. PostgreSQL's unique index serializes conflicting inserts safely; `READ COMMITTED` lets a blocked concurrent replay read the winning committed batch; and sorting candidates prevents `A->B` vs `B->A` lock-order deadlocks.
- **Alternative Considered:** Distributed locks (Redis), table locks, or application-level mutexes (which wouldn't scale beyond one process).
- **Trade-Off:** Consumes an identity sequence value when `ON CONFLICT DO NOTHING` skips an insert (creating harmless gaps in `batch_id`/`id`), in exchange for race-free correctness without external infrastructure.

### ED-23: Single Database Transaction for Batch Consistency
- **Decision:** Wrap batch creation, accepted `transactions` inserts, and final batch count/status updates inside a single `pgx.Tx` transaction.
- **Reason:** Guarantees `ingestion_batches` counts (`total_rows`, `accepted_rows`, `rejected_rows`) always match the actual committed `transactions` rows for that batch.
- **Alternative Considered:** Auto-committing each row independently and updating batch counts afterwards.
- **Trade-Off:** Holds one transaction open for up to 10,000 row inserts, which is fast locally (`<1s`–few seconds) and avoids half-imported batches if the process crashes midway.

### ED-24: Row-Level Rejection Without Aborting Valid Rows
- **Decision:** Reject invalid, repeated, or conflicting individual records (`RowError` list capped at 100 items) while still accepting valid rows in the same syntactically valid CSV, and count all rejected categories under `rejected_rows` (`total_rows = accepted_rows + rejected_rows`).
- **Reason:** Real-world ERP exports often contain a few bad or repeated rows alongside hundreds of valid ones; failing the whole batch over one bad row blocks operational workflows, and reusing `rejected_rows` avoids adding extra Day 2 schema columns.
- **Alternative Considered:** All-or-nothing rejection on any row error, or adding separate `duplicate_rows` / `conflict_rows` columns.
- **Trade-Off:** `rejected_rows` aggregates validation, duplicate, and conflict rejections in batch totals, while detailed `errors[].code` explains the exact breakdown on the initial import response.

### ED-25: Complete Rollback on Unexpected Infrastructure Failures
- **Decision:** Roll back the entire PostgreSQL transaction via `defer tx.Rollback(...)` whenever an unexpected database or context error occurs, rather than committing a partial `'failed'` batch.
- **Reason:** Partial commits leave ambiguous state and block retries under `UNIQUE (file_hash)`. Rolling back ensures failed imports leave zero residue and remain cleanly retryable.
- **Alternative Considered:** Persisting a `'failed'` batch row outside the transaction or committing partial rows.
- **Trade-Off:** Operators inspect server `slog` logs (not `ingestion_batches`) to diagnose unexpected DB outages, which is acceptable for the MVP.

### ED-26: File Size (5 MiB) and Record Count (10,000) Limits
- **Decision:** Enforce a `5 MiB` CSV payload cap (plus `256 KiB` multipart overhead via `http.MaxBytesReader`) and a `10,000`-row cap, returning HTTP `413 Payload Too Large` when exceeded.
- **Reason:** Protects the synchronous in-memory Go server from OOM exhaustion or multi-minute request stalls caused by oversized or malicious uploads.
- **Alternative Considered:** Unbounded `io.ReadAll` or streaming unlimited rows into PostgreSQL.
- **Trade-Off:** Larger legitimate exports must be split into <=10,000-row batches until async chunked ingestion is built in a future phase.

# PayGuard — Engineering Decisions Log (Days 1–5)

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

---

## Day 3 Decisions (Exact Duplicate Payment Detection Engine)

### ED-27: Composite Key for Exact Duplicate Matching
- **Decision:** Define an exact duplicate candidate using the 4-field composite key `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)`.
- **Reason:** Two separate payments to the same vendor for the same normalized invoice, currency, and exact paise amount are strong candidates for accidental double payment, whereas differing vendor, invoice, currency, or amount indicates a distinct obligation or belongs to Day 4/5 fuzzy/rule detectors.
- **Alternative Considered:** Matching only on `(VendorID, NormalizedInvoiceReference)` or adding `transaction_timestamp`.
- **Trade-Off:** Excluding timestamp catches duplicates days or months apart, at the cost of potential false positives if a vendor legitimately reuses an invoice reference for the same amount much later.

### ED-28: Comparable Go Struct Key Instead of Concatenated Strings
- **Decision:** Represent the composite key as a comparable Go struct `DuplicateKey` used directly in `map[DuplicateKey][]TransactionSnapshot`.
- **Reason:** String concatenation (`vendor + "|" + invoice + ...`) breaks if any field contains the delimiter (`"|"`) unless escaping is added, and allocates intermediate strings on every lookup. A Go struct compiles to direct field equality and hashing with zero delimiter ambiguity.
- **Alternative Considered:** Delimiter-joined string keys or custom SHA-256 hashing of the tuple.
- **Trade-Off:** All key fields must remain Go-comparable types (strings and `int64`), which already matches the domain model.

### ED-29: HashMap Grouping Over All-Pairs Nested Loops
- **Decision:** Group transactions into `map[DuplicateKey][]TransactionSnapshot` in $O(N)$ average time and only generate pairs within buckets where `len(group) >= 2`.
- **Reason:** Brute-force all-pairs comparison requires $N(N-1)/2$ comparisons (nearly 50 million comparisons for $N = 10,000$) even when zero duplicates exist, whereas HashMap grouping scans each transaction once and skips unique buckets immediately.
- **Alternative Considered:** Nested $O(N^2)$ loop in Go or SQL self-join / `GROUP BY` exclusively.
- **Trade-Off:** Loads up to 10,000 lightweight `TransactionSnapshot` structs into Go memory, keeping detection logic pure, unit-testable without a DB, and cleanly extensible for Day 4.

### ED-30: Excluding Unique Transaction Identifiers from the Matching Key
- **Decision:** Exclude both internal `id` and `external_transaction_id` (plus `ingestion_batch_id`, `vendor_name`, raw `invoice_reference`, and `transaction_timestamp`) from `DuplicateKey`.
- **Reason:** Every distinct payment row in `transactions` has a unique `id` and unique `external_transaction_id` (`uq_transactions_external_id`). Including either unique identifier in `DuplicateKey` would give every row a distinct bucket of size 1, making duplicate payment detection impossible.
- **Alternative Considered:** Grouping by `external_transaction_id`.
- **Trade-Off:** Requires tracking internal IDs inside each bucket to prevent self-pairs (`A–A`), which is trivial.

### ED-31: Including Vendor Identity in the Matching Key
- **Decision:** Include `VendorID` in `DuplicateKey`.
- **Reason:** Independent vendors frequently issue identical generic invoice numbers such as `INV-001` or `1001` for identical round amounts (e.g., ₹5,000.00). Matching without `VendorID` would generate false duplicates across unrelated suppliers.
- **Alternative Considered:** Matching on `(NormalizedInvoiceReference, Currency, AmountMinor)` across all vendors.
- **Trade-Off:** Duplicate payments recorded under two different `vendor_id` aliases for the same real-world company will not match under Day 3 exact detection.

### ED-32: Using Pre-Normalized Invoice References
- **Decision:** Group on the `normalized_invoice_reference` persisted by Day 2 ingestion rather than raw `invoice_reference` or re-normalizing at detection time.
- **Reason:** Day 2 already normalizes formatting noise (`INV-9902` and `inv/9902` -> `INV9902`) while preserving leading zeros; reusing the persisted column ensures ingestion and detection apply one consistent policy.
- **Alternative Considered:** Matching on raw `invoice_reference` or recomputing normalization in SQL/Go during detection.
- **Trade-Off:** Aggressive separator stripping (`-`, `_`, `/`, whitespace) can occasionally merge distinct invoices (e.g., `INV-10-1` vs `INV-101`), producing explainable candidates that analysts verify during review.

### ED-33: Cross-Batch Detection Across All Supported Transactions
- **Decision:** Scan across the entire committed `transactions` table (bounded to 10,000 rows) rather than restricting detection to a single `ingestion_batch_id`.
- **Reason:** Real duplicate payments frequently happen across separate CSV exports (e.g., Monday's upload and Friday's upload); batch-only scanning would miss cross-file duplicates.
- **Alternative Considered:** Requiring a `batch_id` parameter on `POST /api/v1/detection/exact`.
- **Trade-Off:** Full-dataset scans hit the `10,000`-row MVP ceiling sooner than single-batch scans, documented as a bounded MVP limit.

### ED-34: Canonical Unordered Candidate Pair Generation
- **Decision:** Emit each unordered matching pair once with `FirstTransactionID = min(idA, idB)` and `SecondTransactionID = max(idA, idB)`, sorted deterministically by `(FirstTransactionID, SecondTransactionID)`.
- **Reason:** A matching group of $k$ transactions has $k(k-1)/2$ unordered pairs; emitting both `(A, B)` and `(B, A)` or `(A, A)` would double alert noise. Canonical ascending order also ensures concurrent detection requests acquire PostgreSQL index locks in the same global order.
- **Alternative Considered:** Emitting directed pairs or star-linking only to the earliest transaction (`A–B`, `A–C` without `B–C`).
- **Trade-Off:** A group of $k$ transactions generates $O(k^2)$ pair alerts (3 alerts for $k=3$, 6 for $k=4$), mitigated by the candidate pair limit.

### ED-35: Candidate Explosion Protection (10,000-Row and 10,000-Pair Limits)
- **Decision:** Enforce `MaxTransactionsPerRun = 10,000` (via `LIMIT 10001` DB scan) and `MaxCandidatePairsPerRun = 10,000` (using overflow-safe `CountGroupPairs`), returning HTTP `422` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED` / `DETECTION_PAIR_LIMIT_EXCEEDED`) with zero partial persistence if exceeded.
- **Reason:** A single matching bucket of size $k$ produces $k(k-1)/2$ pairs (e.g., $k = 1,000 \rightarrow 499,500$ pairs), which could exhaust memory or stall PostgreSQL. Explicit `422` rejection prevents silent truncation or partial alert states.
- **Alternative Considered:** Silently scanning only the first 10,000 rows or truncating pairs at 10,000.
- **Trade-Off:** Cumulative tables exceeding 10,000 rows require future SQL `GROUP BY` pre-filtering or cursor/windowed batching.

### ED-36: PostgreSQL Partial Unique Expression Index for Alert Idempotency
- **Decision:** Rely on PostgreSQL's `uq_alerts_pair_type` (`LEAST`/`GREATEST`, `alert_type`) with targeted `INSERT ... ON CONFLICT (...) WHERE ... DO NOTHING RETURNING id` inside `READ COMMITTED` transactions.
- **Reason:** Application-level `SELECT`-then-`INSERT` checks race under concurrent requests. PostgreSQL serializes conflicting index entries atomically and detects reversed pairs (`(2, 1)` vs `(1, 2)`) without external locks or Redis.
- **Alternative Considered:** Pre-fetching all existing alerts into a Go HashMap or using Redis/advisory locks.
- **Trade-Off:** Skipped `ON CONFLICT DO NOTHING` inserts consume PostgreSQL identity sequence numbers (leaving harmless gaps in `alerts.id`).

### ED-37: Preserving Reviewed Alert State on Reruns
- **Decision:** Never update or reset existing `alerts` rows when detection is rerun (`ON CONFLICT ... DO NOTHING`).
- **Reason:** Once an analyst marks an alert `confirmed` or `dismissed` (or adjusts notes/scores), re-running detection must never revert it back to `pending` or wipe human decisions.
- **Alternative Considered:** `ON CONFLICT DO UPDATE` refreshing `reason`, `risk_score`, or `status`.
- **Trade-Off:** If an alert's provisional wording changes in a future version, existing alerts keep their historical snapshot at creation time.

### ED-38: Transactional Alert Persistence
- **Decision:** Persist all new alerts for a detection run inside one `pgx.Tx` (`READ COMMITTED`) transaction.
- **Reason:** Ensures either all newly discovered alerts commit atomically or unexpected DB errors roll back the entire batch cleanly, leaving previously committed alerts untouched.
- **Alternative Considered:** Auto-committing each alert independently.
- **Trade-Off:** Holds one transaction open for up to `MaxCandidatePairsPerRun` inserts (acceptable for MVP bounds).

### ED-39: Bounded Synchronous Detection and Pagination APIs
- **Decision:** Expose `POST /api/v1/detection/exact` (25s timeout) synchronously and `GET /api/v1/alerts` (`limit` default `20`, max `100`, `offset >= 0`, optional `alert_type`) with `ORDER BY a.id DESC`.
- **Reason:** For bounded MVP datasets ($\le 10,000$ rows/pairs), synchronous execution returns immediate statistics (`transactions_scanned`, `duplicate_groups`, `candidate_pairs`, `alerts_created`, `alerts_already_existing`) without job tables or polling workers, while bounded pagination protects clients and DB memory.
- **Alternative Considered:** Background job queue with `202 Accepted` or unbounded `SELECT * FROM alerts`.
- **Trade-Off:** Multi-hundred-thousand-row datasets would exceed synchronous HTTP timeouts and require async execution later.

### ED-40: Provisional Baseline Risk Score (`80` / `high`)
- **Decision:** Assign fixed named constants `ProvisionalExactDuplicateRiskScore = 80` and `ProvisionalExactDuplicateSeverity = "high"` for Day 3 exact duplicates, leaving `rule_code` as `NULL`.
- **Reason:** Satisfies `alerts` schema constraints cleanly while deferring multi-signal weighted risk scoring to Day 5.
- **Alternative Considered:** Hardcoding an uncalibrated rule engine prematurely on Day 3.
- **Trade-Off:** All Day 3 exact duplicate alerts share the same baseline score until Day 5 policy scoring is introduced.

### ED-41: Potential Duplicate Alerts Are Not Confirmed Fraud
- **Decision:** Phrase alert reasons (`"Potential duplicate payment..."`) and API docs explicitly as candidate findings requiring human review (`status = 'pending'`), never as confirmed fraud or financial loss, and do not sum pair amounts into loss totals.
- **Reason:** Identical attributes can reflect legitimate recurring fees, split invoices, or reused vendor invoice numbers, and summing pairs in groups of $k \ge 3$ double-counts exposure.
- **Alternative Considered:** Labeling alerts as fraud or summing pair `amount_minor` across alerts.
- **Trade-Off:** Analysts must triage `pending` alerts manually, and exposure reporting waits for group-level deduplicated aggregation in a later phase.

### ED-42: Per-Package Isolated Integration Test Databases & Strict Cleanup Guards
- **Decision:** Isolate PostgreSQL integration tests by package using dedicated databases and environment variables (`payguard_ingestion_test` via `PAYGUARD_INGESTION_TEST_DATABASE_URL` for `internal/ingestion`, and `payguard_detection_test` via `PAYGUARD_DETECTION_TEST_DATABASE_URL` for `internal/detection`), guarded by URL allowlist validation and `SELECT current_database()` verification before any `TRUNCATE`.
- **Reason:** Go's `go test ./...` executes packages concurrently by default; sharing one `payguard_test` database caused parallel `TRUNCATE` calls between `internal/ingestion` and `internal/detection` to wipe each other's fixtures mid-test unless suppressed with `-p 1`. Separate per-package databases eliminate cross-package interference natively while strictly protecting the persistent `payguard` development database.
- **Alternative Considered:** Relying on `go test -p 1`, adding cross-process PostgreSQL advisory locks, or spinning up per-test containers via `testcontainers-go`.
- **Trade-Off:** Developers create and migrate two lightweight test databases once in the existing PostgreSQL container, in exchange for zero extra Go dependencies, fast parallel package tests, and strict protection against accidental cleanup of `payguard` or cross-package interference.

---

## Day 4 Decisions (Fuzzy Duplicate Payment Detection Engine)

### ED-43: Adding Fuzzy Matching Alongside Exact Matching
- **Decision:** Introduce Levenshtein-based near-duplicate detection (`near_duplicate`) in addition to Day 3 exact duplicate detection (`exact_duplicate`).
- **Reason:** Exact matching misses duplicate payments caused by minor clerical invoice typos during manual AP entry (such as `INV-1001` vs. `INV-1007` or an extra digit `INV-2001` vs. `INV-20001`).
- **Alternative Considered:** Relying solely on Day 2 invoice normalization (`-`, `_`, `/`, whitespace stripping) and Day 3 exact matching.
- **Trade-Off:** Fuzzy matching catches character-level typos at the cost of higher per-comparison CPU work and a greater chance of false positives if thresholds are too loose.

### ED-44: Selecting Standard Levenshtein Distance Over Alternatives
- **Decision:** Implement standard Levenshtein distance (insertion, deletion, substitution, each cost 1) in pure Go without external libraries or Damerau-Levenshtein / Jaro-Winkler.
- **Reason:** Levenshtein distance is deterministic, symmetric, mathematically intuitive to explain in interviews, requires zero external dependencies, and directly models single-character typing mistakes (`1..2` edits).
- **Alternative Considered:** Damerau-Levenshtein (adds adjacent transposition), Jaro-Winkler, or third-party fuzzy string packages.
- **Trade-Off:** Adjacent transpositions (e.g., `AB` vs. `BA`) count as distance `2` instead of `1`, which is slightly stricter but keeps the DP recurrence simple and standard.

### ED-45: Dynamic Programming Over Naive Recursion
- **Decision:** Compute Levenshtein distance iteratively using Dynamic Programming instead of top-down recursion without memoization.
- **Reason:** Naive recursion recomputes overlapping prefix subproblems exponentially ($O(3^{\max(m,n)})$), whereas DP evaluates each $(i, j)$ prefix pair once in $O(m \cdot n)$ time.
- **Alternative Considered:** Recursive memoization with a map or 2D slice.
- **Trade-Off:** Iterative DP is slightly less declarative than recursion, but far faster, stack-safe, and free of recursion/hash-map overhead.

### ED-46: Rolling-Row Space Optimization (`O(min(m, n))` DP Buffers)
- **Decision:** Use two 1D rolling DP rows sized to `min(m, n) + 1` instead of allocating a full $(m+1) \times (n+1)$ 2D matrix.
- **Reason:** Each DP row `i` only depends on row `i-1` and the current row `i`. Swapping the shorter string into the column dimension reduces DP working memory from $O(m \cdot n)$ to $O(\min(m, n))$ with zero matrix row-pointer allocations.
- **Alternative Considered:** Full 2D DP matrix (only needed if reconstructing edit scripts) or single-row in-place DP with a diagonal scalar.
- **Trade-Off:** Two rolling rows do not retain backpointers to reconstruct the exact sequence of edits (which PayGuard does not need), while remaining much clearer to trace and explain than single-row in-place mutation.

### ED-47: Unicode Code Points (`[]rune`) Instead of UTF-8 Bytes
- **Decision:** Convert invoice strings to `[]rune` before running Levenshtein DP and minimum-length checks.
- **Reason:** In Go, indexing a `string` iterates raw UTF-8 bytes rather than characters, so a single multi-byte character change (e.g., `₹` or `é`) could look like 2–3 edits. Using `[]rune` measures edits consistently per Unicode code point.
- **Alternative Considered:** Byte-level DP (`string` indexing) or full grapheme-cluster segmentation via external libraries.
- **Trade-Off:** Converting strings to `[]rune` allocates $O(m + n)$ temporary slice storage per comparison, in exchange for UTF-8 correctness without third-party dependencies.

### ED-48: Grouping by Financial Attributes Before String Comparison
- **Decision:** Group transactions in `map[FuzzyGroupKey][]TransactionSnapshot` by `(VendorID, Currency, AmountMinor)` before running any string similarity logic.
- **Reason:** Comparing every transaction against every other transaction requires $O(N^2)$ expensive DP calls. Financial grouping ensures only transactions from the same vendor, currency, and amount are ever paired.
- **Alternative Considered:** All-pairs Levenshtein or PostgreSQL trigram (`pg_trgm`) extensions.
- **Trade-Off:** Keeps all detection math in pure, unit-testable Go code without PostgreSQL extension dependencies, while restricting matches to identical financial buckets.

### ED-49: Excluding Invoice Reference from `FuzzyGroupKey`
- **Decision:** Omit `NormalizedInvoiceReference` from `FuzzyGroupKey` (unlike Day 3's `DuplicateKey`).
- **Reason:** Including the invoice reference in the hash key would place `INV1001` and `INV1007` in completely separate buckets, preventing fuzzy matching from ever comparing them.
- **Alternative Considered:** Prefix-bucketing on the first 3 characters of the invoice reference.
- **Trade-Off:** Prefix-bucketing would miss typos in the first 3 characters (e.g., `INV1001` vs. `JNV1001`); omitting invoice from `FuzzyGroupKey` catches prefix typos as well, bounded by windowing and comparison caps.

### ED-50: Requiring Exact Payment Amount Match
- **Decision:** Require identical integer `AmountMinor` (paise) inside `FuzzyGroupKey` rather than matching fuzzy amounts.
- **Reason:** Two invoices with slightly different numbers (`INV-1001` vs. `INV-1002`) for completely different amounts (₹9,500 vs. ₹9,600) are usually legitimate sequential invoices, not duplicate payments.
- **Alternative Considered:** Allowing a percentage amount tolerance (e.g., $\pm 1\%$).
- **Trade-Off:** Misses rare cases where a duplicate payment had both an invoice typo and a small fee/rounding difference (conservative false negative), in exchange for dramatically fewer false positives.

### ED-51: Fixed 30-Day Elapsed Time Window (`30 * 24h`)
- **Decision:** Restrict fuzzy matches to transactions whose normalized timestamps differ by at most `30 * 24 * time.Hour` (inclusive), sorted by `(TransactionTimestamp, ID)` for early loop termination.
- **Reason:** Invoice typos from duplicate disbursements typically occur within a billing/settlement cycle; restricting to 30 days both limits false positives across unrelated fiscal periods and lets the sorted inner loop `break` early.
- **Alternative Considered:** Unbounded time window (like Day 3 exact matching) or calendar-month arithmetic.
- **Trade-Off:** A fixed `30 * 24h` elapsed duration avoids calendar-month irregularities (`28`/`30`/`31` days and DST ambiguity) while missing fuzzy duplicates separated by more than 30 days.

### ED-52: Excluding Exact Normalized Matches Before Fuzzy Comparison
- **Decision:** Check `a.NormalizedInvoiceReference == b.NormalizedInvoiceReference` and skip the pair (`exact_matches_skipped++`) without querying the `alerts` table.
- **Reason:** Identical normalized invoice references belong exclusively to Day 3 (`exact_duplicate`) and carry a higher provisional baseline (`80`/`high`). Skipping them via transaction fields keeps fuzzy detection independent of whether exact detection has already run.
- **Alternative Considered:** Querying `alerts` to see if an `exact_duplicate` alert exists, or emitting both exact and near-duplicate alerts.
- **Trade-Off:** Zero extra DB reads and zero cross-detector alert clutter; exact matches never leak into `near_duplicate` even if Day 3 hasn't been triggered yet.

### ED-53: Combining Maximum Edit Distance (`<= 2`) and Minimum Similarity (`>= 80%`)
- **Decision:** Require both `edit_distance` in `{1, 2}` and exact integer `100 * (maxLen - dist) >= 80 * maxLen`, rather than using either threshold alone.
- **Reason:** Distance `<= 2` alone would match 3-character strings with 2 edits (only 33% similar), while `>= 80%` alone would allow 10 edits on a 50-character invoice code. Combining both prevents loose matches on both short and long strings.
- **Alternative Considered:** Using only edit distance `<= 2` or only similarity `>= 80%`.
- **Trade-Off:** These thresholds are initial conservative MVP heuristics—not empirically validated FinTech standards—and may reject genuine duplicates with 3+ character typos even on long references.

### ED-54: Excluding Short Normalized Invoice References (`< 5` Code Points)
- **Decision:** Require both normalized invoice references to have at least `5` Unicode code points (`MinFuzzyInvoiceLength = 5`).
- **Reason:** For 1–4 character codes (e.g., `INV1` vs. `INV2`), a single edit gives at most 75% similarity anyway (`< 80%`), and short generic numeric/sequential codes collide frequently across routine invoices.
- **Alternative Considered:** Allowing 3–4 character invoice codes with distance `1`.
- **Trade-Off:** Safely excludes short sequential codes before allocating DP rows, while missing genuine typos on very short 3–4 character invoice numbers.

### ED-55: Bounding Transactions, Comparisons, DP Cells, and Candidate Pairs
- **Decision:** Enforce four named MVP limits (`MaxTransactionsPerRun = 10,000`, `MaxFuzzyComparisonsPerRun = 50,000`, `MaxFuzzyDPCellsPerRun = 20,000,000`, `MaxCandidatePairsPerRun = 10,000`), returning HTTP `422` with zero partial persistence if any is exceeded.
- **Reason:** Even with grouping and a 30-day window, a single vendor sending hundreds of same-amount transactions within 30 days generates quadratic comparisons and high DP CPU cost without necessarily producing any alerts.
- **Alternative Considered:** Silently truncating comparisons or relying only on HTTP request timeouts.
- **Trade-Off:** Large single-vendor same-amount bursts are rejected explicitly (`422`) rather than silently skipped or causing request stalls, until future async/indexed batching is introduced.

### ED-56: Reusing `alerts` Table and Shared `PersistDuplicateAlerts`
- **Decision:** Generalize Day 3's persistence method into `PersistDuplicateAlerts`, validating `alert_type IN ('exact_duplicate', 'near_duplicate')` and targeting `uq_alerts_pair_type` on the existing `alerts` table without adding migration `000003`.
- **Reason:** Migration `000002` already created `uq_alerts_pair_type` covering both `exact_duplicate` and `near_duplicate` with `LEAST`/`GREATEST` canonical pair protection. Reusing it eliminates duplicated SQL and preserves reviewed (`confirmed`/`dismissed`) alert state.
- **Alternative Considered:** Creating a separate `fuzzy_alerts` table or duplicating repository SQL methods.
- **Trade-Off:** Explicit validation in `PersistDuplicateAlerts` is required so `rule_anomaly` alerts (Day 5) cannot accidentally use an incompatible `ON CONFLICT` target.

### ED-57: Provisional Medium Severity (`60` / `medium`) for Near-Duplicates
- **Decision:** Assign fixed baseline constants `ProvisionalNearDuplicateRiskScore = 60` and `ProvisionalNearDuplicateSeverity = "medium"` (lower than Day 3's `80` / `"high"`).
- **Reason:** Near-duplicate invoice matches carry higher uncertainty than exact invoice matches because sequential vendor invoices (e.g., `INV-10010` vs. `INV-10011`) naturally differ by 1 digit.
- **Alternative Considered:** Assigning `80`/`high` identically to exact matches or building Day 5 weighted scoring prematurely.
- **Trade-Off:** All Day 4 `near_duplicate` alerts share one baseline score until Day 5 introduces multi-signal risk scoring.

### ED-58: Mandatory Manual Review for Near-Duplicate Findings
- **Decision:** Persist all new `near_duplicate` alerts with `status = 'pending'` and document them strictly as potential near-duplicate candidates requiring human review—not confirmed fraud.
- **Reason:** Legitimate sequential billing (`INV-10001`, `INV-10002`) for recurring fixed-fee services frequently looks identical to a single-digit typo.
- **Alternative Considered:** Auto-confirming high-similarity fuzzy alerts or blocking vendor payouts automatically.
- **Trade-Off:** Requires AP analyst review capacity, but avoids false fraud accusations and preserves full auditability.

---

## Day 5 Decisions (Rule-Based Anomaly Detection & Configurable Risk Scoring)

### ED-59: Explainable Financial Rules Instead of Machine Learning
- **Decision:** Implement deterministic, rule-based anomaly detection (`HIGH_PAYMENT_FREQUENCY` and `UNUSUAL_PAYMENT_AMOUNT`) rather than ML/statistical black-box models.
- **Reason:** Financial auditing and FinTech operations require transparent, reproducible reasons for every alert (`risk_assessment` factor breakdown and exact rule thresholds) without training datasets or model drift.
- **Alternative Considered:** Unsupervised ML clustering (Isolation Forest) or external fraud-scoring APIs.
- **Trade-Off:** Rigid rule thresholds require manual tuning and miss multi-feature non-linear fraud patterns, in exchange for 100% explainability, zero external dependencies, and straightforward interview defensibility.

### ED-60: Vendor-Specific Historical Baselines (`VendorHistoryKey`)
- **Decision:** Group transactions by `(VendorID, Currency)`—excluding `AmountMinor` and `NormalizedInvoiceReference`—to build vendor-specific baselines.
- **Reason:** Typical payment sizes and frequencies vary drastically across vendors (e.g., an office stationery vendor vs. a cloud hosting provider); a global average across all vendors would flood large vendors with false positives and miss spikes on small vendors.
- **Alternative Considered:** Global dataset-wide thresholds or `(VendorID, AmountMinor)` grouping.
- **Trade-Off:** Vendors with fewer than 5 historical payments in 90 days cannot establish an amount baseline yet.

### ED-61: Two-Pointer Sliding Window for Frequency Detection
- **Decision:** Sort each vendor bucket by `(TransactionTimestamp, ID)` and evaluate `HIGH_PAYMENT_FREQUENCY` using a monotonic two-pointer sliding window over `[T - 24h, T]`.
- **Reason:** Advancing `freqLeft` monotonically scans each sorted group in $O(N)$ total time and $O(1)$ extra window state, avoiding $O(N^2)$ nested pair loops and avoiding emitting $k(k-1)/2$ pair alerts per burst.
- **Alternative Considered:** Nested all-pairs timestamp comparison or fixed calendar-day (`DATE_TRUNC('day', ...)`) buckets.
- **Trade-Off:** A burst crossing midnight is caught cleanly by a rolling 24h window, while sustained bursts emit one alert per 3rd+ transaction in the window rather than collapsing the entire burst into a single alert.

### ED-62: Median Rather Than Mean for Historical Amount Baselines
- **Decision:** Use the median of recent historical vendor payments rather than the arithmetic mean.
- **Reason:** A single prior high-value invoice or past anomaly inflates the arithmetic mean (skewing future baselines upward and hiding subsequent anomalies), whereas the median resists outliers as long as fewer than half of the historical observations are extreme.
- **Alternative Considered:** Arithmetic mean or mean plus standard deviation ($z$-score).
- **Trade-Off:** Median ignores dispersion/variance across a vendor's invoices, so vendors with bimodal billing (small retainers plus large quarterly milestones) can still trigger false positives.

### ED-63: Lower Median for Even Observation Counts
- **Decision:** Select `amounts[(len-1)/2]` (the lower median) when the historical observation count is even, rather than averaging the two middle values.
- **Reason:** Preserves exact `int64` paise arithmetic without truncation/rounding ambiguity (`(a + b) / 2` losing 0.5 paise or overflowing `a + b` near `math.MaxInt64`).
- **Alternative Considered:** `(a + b) / 2` integer average or `float64` midpoint.
- **Trade-Off:** Slightly conservative (picks the lower of the two middle values on even counts), making the `3x`/`5x` threshold marginally easier to reach when `N` is even.

### ED-64: Bounded Historical Observations (`90` Days, `5..20` Payments)
- **Decision:** Restrict `UNUSUAL_PAYMENT_AMOUNT` baselines to at most the `20` most recent preceding payments within an inclusive `90`-day elapsed window, requiring at least `5` eligible observations and `amount_minor >= 1,000,000` (INR 10,000).
- **Reason:** Bounding history to $K = 20$ caps median sorting cost to $O(K \log K)$ per eligible transaction and keeps baselines responsive to recent vendor pricing, while the `5`-payment and INR `10,000` floors prevent noisy alerts on new vendors or tiny petty-cash variations.
- **Alternative Considered:** Unbounded all-time vendor history without a minimum amount floor.
- **Trade-Off:** Dormant vendors paying once a quarter (only 1–3 payments in 90 days) will not receive an unusual-amount baseline.

### ED-65: Strictly Causal Ordering to Prevent Future-Data Leakage
- **Decision:** Sort each vendor group by `(TransactionTimestamp ASC, ID ASC)` and build baselines exclusively from preceding records (`index < right`), excluding the current transaction and all later records.
- **Reason:** In offline batch analysis, including future payments (or the current spike itself) in a transaction's baseline leaks future knowledge and masks an anomalous spike inside its own median.
- **Alternative Considered:** Including all 90-day transactions regardless of timestamp order relative to the target payment.
- **Trade-Off:** Equal timestamps break ties deterministically by internal `ID`, which is a documented offline convention rather than a guarantee of physical settlement order at identical timestamps.

### ED-66: Overflow-Safe Integer Financial Threshold Comparisons
- **Decision:** Check `currentAmountMinor / medianAmountMinor >= multiplier` using exact `int64` division rather than `current >= median * multiplier` or `float64` ratios.
- **Reason:** Since all persisted `amount_minor` values are strictly positive (`> 0`), `current / median >= M` is mathematically equivalent to `current >= M * median` for positive integers `M` (`3`, `5`), while completely avoiding `int64` multiplication overflow and IEEE-754 floating-point drift.
- **Alternative Considered:** `median * 3` (risks `int64` overflow for very large values) or `float64` division `>= 3.0`.
- **Trade-Off:** `display_amount_ratio` in JSON evidence is computed separately as a rounded `float64` for human readability only and never governs rule activation.

### ED-67: Independent Rule-Level Alerts Instead of Combined Anomaly Rows
- **Decision:** Emit one independent `rule_anomaly` alert per `(transaction_id, rule_code)` rather than merging multiple triggered rules on the same transaction into one alert.
- **Reason:** Each rule has its own `rule_code`, algorithm-specific evidence schema, risk breakdown, and independent analyst review disposition (`confirmed` vs. `dismissed`), directly matching `uq_alerts_rule_single`.
- **Alternative Considered:** Combining multiple rules into one `rule_anomaly` row with an array of rule codes.
- **Trade-Off:** A single transaction triggering both rules generates two alerts in `/api/v1/alerts`, requiring analysts to review each rule finding separately.

### ED-68: Centralized Weighted Risk Scoring (`risk_policy_v1`)
- **Decision:** Route score calculation and severity mapping for all new alerts (`exact_duplicate`, `near_duplicate`, `HIGH_PAYMENT_FREQUENCY`, `UNUSUAL_PAYMENT_AMOUNT`) through pure functions in `internal/detection/risk.go`.
- **Reason:** Eliminates scattered hardcoded provisional constants (`80`/`high`, `60`/`medium`), keeps scoring deterministic and unit-testable without HTTP/DB dependencies, and records every triggered and non-triggered factor inside `detection_details.risk_assessment`.
- **Alternative Considered:** Keeping per-detector hardcoded scores or storing scoring formulas in database tables.
- **Trade-Off:** Scores remain educational heuristics for prioritization rather than empirically calibrated fraud probabilities.

### ED-69: Startup-Validated Environment Scoring Configuration
- **Decision:** Load 10 `RISK_*` integer weights (`0..100`) once at startup in `internal/config`, pass them into an immutable `detection.RiskPolicy` via `NewServiceWithPolicy`, and keep `internal/config` and `internal/detection` decoupled (no circular imports).
- **Reason:** Fails fast on invalid/negative/`>100`/non-integer weights at startup, avoids global mutable policy state across concurrent HTTP requests, and avoids over-engineered hot-reload or admin policy DB editors.
- **Alternative Considered:** Database-stored dynamic policy tables, YAML rule DSLs, or mutable runtime settings APIs.
- **Trade-Off:** Changing risk weights requires restarting the server process.

### ED-70: Explicit Score Clamping at `[0, 100]` and Four-Tier Severity
- **Decision:** Clamp `final_score = min(100, raw_score)` (recording both `raw_score` and `clamped: true/false` in `risk_assessment`) and classify severity into `low` (`0–39`), `medium` (`40–69`), `high` (`70–89`), and `critical` (`90–100`).
- **Reason:** Enforces `chk_alerts_risk_score` (`BETWEEN 0 AND 100`) and uses all four tiers already supported by `chk_alerts_severity` in `000001_initial_schema.up.sql` without adding an unnecessary migration, while transparently surfacing when custom weights exceed 100.
- **Alternative Considered:** Rejecting requests whose weights sum above 100 or omitting `critical`.
- **Trade-Off:** Two alerts with raw scores `105` and `130` both persist `risk_score = 100` (`critical`), distinguished only via `risk_assessment.raw_score`.

### ED-71: Historical Alert Preservation (Immutable-on-Conflict Policy)
- **Decision:** Keep all existing alerts (including Day 3/4 provisional scores `80`/`high` and `60`/`medium` without `risk_assessment` metadata, plus reviewed `confirmed`/`dismissed` alerts) completely unchanged on detection reruns and config changes.
- **Reason:** Automatically rewriting historical scores via `ON CONFLICT DO UPDATE` or bulk migrations would invalidate prior analyst audit decisions and mutate `updated_at` timestamps without an audit trail.
- **Alternative Considered:** Running an automatic rescore migration or overwriting pending alerts on config change.
- **Trade-Off:** Older pre-Day 5 alerts in `/api/v1/alerts` lack `risk_assessment` JSON metadata; a future controlled re-evaluation workflow with `audit_logs` can address intentional rescoring.

### ED-72: PostgreSQL Rule-Level Idempotency via `uq_alerts_rule_single`
- **Decision:** Implement `PersistAnomalyAlerts` targeting `ON CONFLICT (transaction_id, rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NULL DO NOTHING RETURNING id`, keeping `PersistDuplicateAlerts` strictly limited to pair-based duplicate types.
- **Reason:** Directly matches migration `000002`'s partial unique index so concurrent or repeated anomaly runs remain atomic and idempotent without suppressing distinct `rule_code` findings on the same transaction or polluting pair indexes with `NULL`.
- **Alternative Considered:** Merging duplicate and anomaly persistence into one dynamic SQL query with branching `ON CONFLICT` clauses.
- **Trade-Off:** Two focused repository methods share a small `persistAlertsInTx` helper, making conflict targets explicit and verifiable.

### ED-73: Bounded Synchronous Execution (`10,000` Transactions & `10,000` Anomaly Candidates)
- **Decision:** Reuse `MaxTransactionsPerRun = 10,000` (`LIMIT 10001` read detection) and enforce `MaxAnomalyCandidatesPerRun = 10,000` (`HTTP 422 ANOMALY_CANDIDATE_LIMIT_EXCEEDED`), checking `ctx.Err()` throughout loops and computing all candidates before opening a persistence transaction.
- **Reason:** Prevents OOM or request timeouts on oversized synchronous runs and guarantees zero partial alert persistence if any budget or context deadline is exceeded.
- **Alternative Considered:** Silently truncating datasets at 10,000 rows or persisting candidates incrementally in chunks.
- **Trade-Off:** Datasets exceeding 10,000 transactions require moving to indexed SQL window queries or asynchronous batch jobs in a future phase.

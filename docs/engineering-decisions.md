# PayGuard — Engineering Decisions Log (Day 1)

This document records the key architectural and technical decisions made during Day 1 of PayGuard. Each entry captures the decision, rationale, alternatives considered, and trade-offs.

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

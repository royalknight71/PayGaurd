# PayGuard — Requirements & Project Scope

## 1. Problem Statement

Organizations processing hundreds or thousands of vendor payments regularly face operational leakage caused by duplicate invoice submissions, manual data-entry errors, ERP retry glitches, and unusual payment amounts. Detecting these issues manually in spreadsheets after funds have already left the bank is slow, error-prone, and difficult to audit.

**PayGuard** solves this problem by providing a structured transaction auditing pipeline that ingests vendor payment records, validates and normalizes them, applies deterministic and explainable detection techniques (exact hash matching, fuzzy invoice reference matching, and configurable anomaly rules), scores financial risk transparently, and routes suspicious candidates to an auditable manual review workflow.

### Target Users
- **Financial Operations (FinOps) Teams:** Monitor incoming payment batches before or after settlement and catch accidental repeat submissions.
- **Accounts Payable (AP) Teams:** Investigate flagged duplicate invoices and resolve exceptions with vendors.
- **Financial Auditors:** Inspect historical alerts, risk exposure summaries, and the audit trail of review decisions.
- **Risk Analysts:** Tune rule thresholds, evaluate false positives/negatives, and generate exception reports.

### Expected Business Value
- Early identification of potential duplicate disbursements and overpayments.
- Quantified visibility into potential financial risk exposure (in INR).
- Faster manual exception triage through ranked, explainable alerts instead of raw spreadsheet inspection.
- Traceable compliance-ready review history via structured audit logs.

---

## 2. Project Implementation Status Note

This document captures the **complete project-level requirements** across PayGuard's planned 9-day roadmap. **On Day 1**, only the project foundation (documentation, database schema & migrations, configuration, Dockerized PostgreSQL, Go HTTP server, health/readiness endpoints, and foundation tests) is implemented. All business features below are scheduled for Days 2–9.

---

## 3. Functional Requirements (Project-Level)

| ID | Requirement | Description | Planned Phase |
|---|---|---|---|
| **FR-01** | **CSV Transaction Ingestion** | Upload and parse vendor payment CSV datasets into batch-tracked database records. | Day 2 |
| **FR-02** | **Transaction Validation & Normalization** | Validate required fields, parse ISO timestamps, convert INR amounts strictly to integer paise (`BIGINT`), and normalize invoice references (case, whitespace, delimiters). | Day 2 |
| **FR-03** | **Idempotent Ingestion** | Prevent duplicate ingestion of identical CSV files (via SHA-256 `file_hash`) and duplicate technical imports of the same `external_transaction_id`, while still allowing distinct payment records sharing an invoice/amount to be stored for business-level detection. | Day 2 |
| **FR-04** | **Exact Duplicate Detection** | Detect exact duplicate payment candidates using canonical hashing over normalized `(vendor_id, normalized_invoice_reference, currency, amount_minor)`. | Day 3 |
| **FR-05** | **Near-Duplicate Detection (Fuzzy Matching)** | Group candidate transactions by vendor, currency, amount, and time window, then apply Levenshtein edit distance on normalized invoice references to detect typos and formatting variants. | Day 4 |
| **FR-06** | **Rule-Based Anomaly Detection** | Evaluate configurable, deterministic rules (e.g., repeated vendor payments of identical amounts within a short time window, unusually large payment relative to vendor history, repeated invoice references). | Day 5 |
| **FR-07** | **Explainable Risk Scoring** | Compute a bounded risk score (`0–100`), map it to severity (`low`, `medium`, `high`, `critical`), and store human-readable reasons and structured detection metadata. | Day 5 |
| **FR-08** | **Duplicate & Anomaly Alerts** | Persist deduplicated alert records in `pending` state without treating candidates as confirmed fraud. | Days 3–5 |
| **FR-09** | **Financial Analytics Dashboard** | React + Tailwind + Recharts UI showing summary metrics (total transactions, flagged count, risk exposure in INR, severity distribution, recent alerts). | Day 6 |
| **FR-10** | **Transaction Filtering & Searching** | Filter and search transactions and alerts by vendor, severity, alert status, alert type, and date range. | Days 6–7 |
| **FR-11** | **Manual Alert Review & Resolution** | Allow reviewers to inspect alert evidence and transition alerts from `pending` to `confirmed` or `dismissed` with resolution notes. | Day 7 |
| **FR-12** | **Audit Trail** | Record append-only audit log entries for batch uploads, detection runs, and manual alert state transitions. | Day 7 |
| **FR-13** | **Downloadable Reports** | Export filtered alerts and exception review summaries (e.g., CSV/JSON summary reports) for offline auditing. | Day 7 |

---

## 4. Non-Functional Requirements

| Category | Requirement |
|---|---|
| **Financial Data Correctness** | Monetary amounts must never use floating-point types. Store all INR amounts as `BIGINT` minor units (paise) and enforce positive amounts and explicit `INR` currency constraints at the database level. |
| **Explainability** | Every generated alert must include a clear human-readable `reason` and structured `detection_details` explaining *why* the transaction was flagged and how its risk score was derived. |
| **Data Integrity** | Enforce relational integrity with foreign keys, `NOT NULL` constraints, `CHECK` constraints, and database transactions for multi-step writes. |
| **Maintainability** | Structure the backend as a clean Go modular monolith with clear separation between HTTP transport, business logic, database queries, and domain models—avoiding overengineered abstractions. |
| **Testability** | Design core logic (config validation, HTTP handlers, middleware, normalization, detection algorithms, risk scoring) to be independently testable with Go's standard `testing` and `httptest` packages. |
| **Reliability** | Support graceful HTTP server shutdown on OS termination signals (`SIGINT`/`SIGTERM`), bounded context timeouts for DB calls, and dedicated `/health` and `/ready` probes. |
| **Observability** | Emit structured JSON/text logs using Go's `log/slog` capturing HTTP method, path, status code, duration, and database/startup events—without logging secrets or credentials. |
| **Security** | Load configuration via environment variables, ignore `.env` files in Git, sanitize error responses (never leak raw SQL/DB errors or panic stack traces to clients), and document that authentication/authorization must be added before handling real financial data or public deployment. |
| **Performance (Targets, Not Measured Benchmarks)** | Design database indexes and candidate-grouping strategies to target sub-second API responses for typical moderate batch sizes (e.g., thousands of synthetic rows) without $O(n^2)$ full-table fuzzy comparisons. *Note: Actual latency and throughput will only be measured and reported during Day 8 benchmarking.* |
| **Usability** | Provide consistent JSON error shapes, clear API contracts, reproducible PowerShell setup instructions, and an intuitive review dashboard (Day 6). |

---

## 5. Explicitly Out of Scope

To keep PayGuard focused, maintainable, and realistic for its 9-day educational scope, the following are **explicitly excluded**:

- Real payment execution, settlement, or money movement.
- Live banking, UPI, NPCI, or ERP API integrations.
- Cryptocurrency trading or blockchain ledgers.
- Machine learning (ML) models or training pipelines.
- LLM-based or generative AI financial analysis.
- Microservices architecture.
- Distributed message brokers (Kafka, RabbitMQ, NATS).
- Kubernetes orchestration.
- Distributed transactions (Saga, 2PC).
- Full double-entry accounting or general ledger systems.
- Multi-currency FX conversion (MVP is strictly INR).
- Production financial regulatory compliance certifications (PCI-DSS, SOC 2, RBI licensing).

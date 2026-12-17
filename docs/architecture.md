# PayGuard — High-Level Architecture (HLD)

## 1. Architectural Style: Modular Monolith

PayGuard is designed as a **Modular Monolith** with a React + TypeScript Single-Page Application (SPA) frontend communicating over REST/JSON with a Go backend backed by PostgreSQL.

```text
React Dashboard (Day 6+)
       |
       v (REST / JSON)
Go REST API (net/http)
       |
       v
Application Services
       |
       +-- Transaction Ingestion Module (Day 2)
       |
       +-- Detection Engine (Days 3–5)
       |      +-- Exact Duplicate Detection (Day 3 - Implemented)
       |      +-- Fuzzy Matching (Day 4 - Implemented)
       |      +-- Rule-Based Anomaly Detection (Day 5 - Implemented)
       |
       +-- Risk Scoring Module (Day 5 - Implemented)
       |
       +-- Review and Audit Module (Day 7 - Planned)
       |
       v
PostgreSQL (pgxpool)
```

### Mermaid Architecture Diagram

```mermaid
flowchart TB
    User["FinOps / AP Analyst / Auditor"]
    Frontend["React + TypeScript + Tailwind SPA<br/>(Planned: Day 6)"]

    subgraph Backend["Go Modular Monolith Backend (net/http)"]
        Router["HTTP Router & Middleware<br/>(Logging, Panic Recovery) [Day 1]"]
        Health["Health & Readiness Handlers<br/>(/health, /ready) [Day 1]"]
        Ingest["Transaction Ingestion Module<br/>(CSV Parse, Validate, Normalize) [Day 2]"]

        subgraph Detection["Detection & Scoring Engine [Days 3-5]"]
            Exact["Exact Duplicate Detector<br/>(HashMap Composite Key) [Implemented: Day 3]"]
            Fuzzy["Fuzzy Matcher<br/>(Rolling-Row Levenshtein DP) [Implemented: Day 4]"]
            Rules["Rule-Based Anomaly Detector<br/>(Sliding Window & Historical Median) [Implemented: Day 5]"]
            Scorer["Explainable Risk Scorer<br/>(risk_policy_v1) [Implemented: Day 5]"]
        end

        Review["Review, Audit & Reporting Module<br/>[Planned: Day 7]"]
        DBLayer["Database Pool & Queries (pgx/v5)<br/>[Day 1+]"]
    end

    DB[("PostgreSQL 16<br/>ingestion_batches, transactions,<br/>alerts, audit_logs [Day 1]")]

    User --> Frontend
    Frontend -->|"REST / JSON over HTTP"| Router
    Router --> Health
    Router --> Ingest
    Router --> Exact
    Router --> Fuzzy
    Router --> Rules
    Router -.-> Review
    Exact --> Scorer
    Fuzzy --> Scorer
    Rules --> Scorer
    Health --> DBLayer
    Ingest --> DBLayer
    Scorer --> DBLayer
    Review -.-> DBLayer
    DBLayer -->|"pgxpool TCP"| DB
```

---

## 2. Implemented vs. Planned Components (Day 5 Status)

| Component | Status (Day 5) | Notes |
|---|---|---|
| **PostgreSQL Schema & SQL Migrations** | **Implemented (Day 1)** | `ingestion_batches`, `transactions`, `alerts`, `audit_logs` tables, constraints, and indexes created via SQL migrations. |
| **Docker Compose (PostgreSQL)** | **Implemented (Day 1)** | Local PostgreSQL 16 container with health check and named persistent volume. |
| **Application Config & Logging** | **Implemented (Day 1, Extended Day 5)** | Environment-based validated config (`internal/config`, including `RISK_*` weights in `0..100`) and `log/slog` structured logging. |
| **Database Pool (`pgxpool`)** | **Implemented (Day 1)** | Managed connection pool with bounded startup and readiness ping timeouts (`internal/database`). |
| **HTTP Server, Middleware & Probes** | **Implemented (Day 1)** | `net/http` server, panic recovery & request logging middleware, JSON response helpers, `/health`, `/ready`, and graceful shutdown. |
| **Transaction Ingestion Module** | **Implemented (Day 2)** | Multipart CSV upload (`POST /api/v1/transactions/import`), `5 MiB` / `10,000`-row limits, SHA-256 idempotency, paise parsing, invoice normalization, conflict checks, and `GET /api/v1/ingestion/batches/{id}`. |
| **Exact Duplicate Detection & Alert Listing** | **Implemented (Day 3, Scored Day 5)** | `internal/detection/exact.go`, `POST /api/v1/detection/exact`, `GET /api/v1/alerts`, Go HashMap grouping on `DuplicateKey`, canonical unordered pairs, `10,000`-row/`10,000`-pair limits, centralized risk scoring (`risk_policy_v1`), and PostgreSQL `ON CONFLICT` idempotency. |
| **Fuzzy Matching (Levenshtein)** | **Implemented (Day 4, Scored Day 5)** | `internal/detection/levenshtein.go`, `internal/detection/fuzzy.go`, `POST /api/v1/detection/fuzzy`, rolling-row Unicode Levenshtein DP (`O(min(m, n))` DP working space), `FuzzyGroupKey` grouping, inclusive `30`-day window, exact-match exclusion, `50,000`-comparison / `20,000,000`-DP-cell / `10,000`-pair limits, centralized risk scoring (`risk_policy_v1`) via shared `PersistDuplicateAlerts`. |
| **Rule-Based Anomalies & Risk Scoring** | **Implemented (Day 5)** | `internal/detection/anomaly.go`, `internal/detection/risk.go`, `POST /api/v1/detection/anomalies`, vendor history grouping (`VendorHistoryKey`), sliding-window `HIGH_PAYMENT_FREQUENCY` (24h, >=3), bounded 90-day lower-median `UNUSUAL_PAYMENT_AMOUNT` (5..20 obs, >=INR 10,000, >=3x), configurable `0–100` scoring, 4-tier severity (`low`/`medium`/`high`/`critical`), and atomic `PersistAnomalyAlerts` targeting `uq_alerts_rule_single`. |
| **React Frontend & Dashboard** | Planned (Day 6) | Dashboard charts (Recharts), transaction/alert tables, CSV upload UI. |
| **Review Workflow, Audit Logs & Export** | Planned (Day 7) | Alert status transitions, audit trail writes, downloadable CSV/JSON reports. |

---

## 3. Component Responsibilities

1. **HTTP Router & Middleware (`internal/http`)**: Routes incoming requests, attaches request logging (method, path, status, duration), recovers from unexpected handler panics without leaking stack traces, and serializes standardized JSON responses.
2. **Health & Readiness Handlers**: Exposes `/health` (process liveness, DB-independent) and `/ready` (DB connectivity check with short timeout).
3. **Transaction Ingestion Module (Day 2)**: Accepts CSV uploads, computes SHA-256 `file_hash` for file-level idempotency, validates rows, converts INR amounts to `int64` paise, normalizes invoice references, and inserts `ingestion_batches` and `transactions` rows.
4. **Detection Engine (Days 3–5)**: Evaluates newly ingested transactions against historical transactions using exact canonical hashes, grouped Levenshtein matching, and rule-based anomaly checks.
5. **Risk Scoring Module (Day 5)**: Aggregates triggered signals into a `0–100` risk score, assigns severity (`low`, `medium`, `high`, `critical`), and generates human-readable explanations and `detection_details` JSON.
6. **Review and Audit Module (Day 7)**: Supports analyst review (`pending` -> `confirmed` or `dismissed`), records append-only entries in `audit_logs`, and generates summary reports.
7. **PostgreSQL Storage**: Single source of truth ensuring ACID transactions, strict numeric/currency constraints, and indexed lookups for candidate matching and dashboard queries.

---

## 4. Data & Request Flows

### Transaction Ingestion Flow (Implemented: Day 2)
1. An analyst or client uploads a synthetic CSV file via `POST /api/v1/transactions/import` (`multipart/form-data`, field `file`, bounded to `5 MiB` and `10,000` records).
2. The parser validates UTF-8 encoding, optional BOM, exact 7-column MVP header, and CSV structure (`encoding/csv`). Structurally malformed files fail with `400` or `413` before touching PostgreSQL.
3. The Ingestion Module hashes raw file bytes with SHA-256, validates and normalizes each row (exact `int64` paise, `INR` currency, normalized invoice reference, UTC microsecond-bounded timestamp), enforces a deterministic first-valid-record policy within the file, and sorts candidates by `external_transaction_id`.
4. Inside a single PostgreSQL `READ COMMITTED` transaction, `INSERT INTO ingestion_batches ... ON CONFLICT (file_hash) DO NOTHING` creates a batch or detects a replay (`200 OK` with `replayed: true`). New batches insert candidates via `ON CONFLICT (external_transaction_id) DO NOTHING`, classify collisions as `DUPLICATE_SOURCE_RECORD` or `TRANSACTION_ID_CONFLICT`, finalize batch counts, and commit (`201 Created`).
5. Batch metadata and counts can be queried anytime via `GET /api/v1/ingestion/batches/{id}`.

### Exact Duplicate Detection Flow (Implemented: Day 3)
1. A client triggers `POST /api/v1/detection/exact` (bounded `25s` context timeout).
2. `detection.PostgresRepository.LoadTransactionsForDetection` loads up to `10,001` committed rows from `transactions` ordered by `id ASC` in a single query. If `> 10,000` rows exist, the run aborts with HTTP `422` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED`) before persisting anything.
3. `detection.DetectExactDuplicates` groups transactions in a Go `map[DuplicateKey][]TransactionSnapshot` keyed on `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)`, ignoring groups of size `< 2`, checking overflow-safe pair counts against the `10,000`-pair cap (`422 DETECTION_PAIR_LIMIT_EXCEEDED`), and emitting canonical unordered pairs (`FirstTransactionID < SecondTransactionID`) sorted deterministically.
4. `detection.Service` builds explainable `pending` `exact_duplicate` alerts (`risk_score: 80`, `severity: "high"`, structured `detection_details` JSONB) and persists them atomically inside a `READ COMMITTED` PostgreSQL transaction via `INSERT ... ON CONFLICT ... DO NOTHING` targeting `uq_alerts_pair_type`, returning `{status, transactions_scanned, duplicate_groups, candidate_pairs, alerts_created, alerts_already_existing}`.
5. Analysts or clients retrieve bounded, stably sorted (`id DESC`) alerts via `GET /api/v1/alerts?limit=20&offset=0` (with optional `alert_type` filter).

### Fuzzy Near-Duplicate Detection Flow (Implemented: Day 4)
1. A client triggers `POST /api/v1/detection/fuzzy` (bounded `25s` context timeout).
2. `detection.PostgresRepository.LoadTransactionsForDetection` loads up to `10,001` committed rows ordered by `id ASC` (`422 DETECTION_TRANSACTION_LIMIT_EXCEEDED` if `> 10,000`).
3. `detection.DetectFuzzyDuplicates` groups rows into `map[FuzzyGroupKey][]TransactionSnapshot` keyed on `(VendorID, Currency, AmountMinor)`, skips singleton groups, sorts each group deterministically by `(TransactionTimestamp, ID)`, and examines subsequent entries within the inclusive `30 * 24h` elapsed window.
4. For each in-window pair (bounded by `MaxFuzzyComparisonsPerRun = 50,000`), exact normalized invoice matches are excluded (`exact_matches_skipped++`), cheap length bounds (`>= 5` code points, `|lenA - lenB| <= 2`, and theoretical best similarity `>= 80%`) filter impossible pairs before DP, and `LevenshteinDistance` computes edit distance within the `20,000,000` DP cell budget.
5. Qualifying pairs (`1 <= distance <= 2` and `100 * (maxLen - dist) >= 80 * maxLen`, bounded by `10,000` candidate pairs) produce canonical `pending` `near_duplicate` alerts (`risk_score: 60`, `severity: "medium"`) persisted atomically via `PersistDuplicateAlerts` (`ON CONFLICT ... DO NOTHING` on `uq_alerts_pair_type`). Note: `near_duplicate` findings indicate potential duplicate/typo payments requiring manual review, not confirmed fraud.

### Rule-Based Anomaly Detection & Centralized Risk Scoring Flow (Implemented: Day 5)
1. A client triggers `POST /api/v1/detection/anomalies` (bounded `25s` context timeout).
2. `LoadTransactionsForDetection` loads up to `10,001` committed rows (`422 DETECTION_TRANSACTION_LIMIT_EXCEEDED` if `> 10,000`).
3. `detection.DetectAnomalies` groups rows by `VendorHistoryKey{VendorID, Currency}`, sorts each group deterministically by `(TransactionTimestamp, ID)`, and evaluates two strictly causal rules using only preceding records:
   - `HIGH_PAYMENT_FREQUENCY`: monotonic two-pointer sliding window over an inclusive `24`-hour window (`payment_count >= 3`).
   - `UNUSUAL_PAYMENT_AMOUNT`: bounded `90`-day lookback of `5..20` most recent preceding payments, computing lower median `amounts[(n-1)/2]` and checking `amount_minor >= 1,000,000` and `currentAmountMinor / medianAmountMinor >= 3`.
4. `detection.AssessAnomalyCandidate`, `AssessExactDuplicate`, and `AssessNearDuplicate` compute deterministic `0–100` scores, four-tier severity (`low`, `medium`, `high`, `critical`), and `risk_assessment` factor breakdowns using the immutable startup-loaded `RiskPolicy` (`risk_policy_v1`).
5. `PersistAnomalyAlerts` writes `rule_anomaly` alerts (`related_transaction_id = NULL`, explicit `rule_code`, `status = 'pending'`) inside a `READ COMMITTED` transaction via `ON CONFLICT (transaction_id, rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NULL DO NOTHING`, leaving pre-existing Day 3/4 alerts and reviewed alerts unchanged.

### Future Manual Review Flow (Day 7)
1. The React frontend fetches `pending` alerts sorted by risk score/severity.
2. An analyst inspects both the flagged `transaction` and `related_transaction` (when applicable) alongside the explanation string.
3. The analyst submits `confirmed` or `dismissed` with a reason; the Review Module updates `alerts.status` and `alerts.updated_at` and appends a record to `audit_logs` within a single database transaction.

### Frontend-to-Backend Communication (Day 6+)
- The React + TypeScript SPA will communicate exclusively through versioned REST endpoints under `/api/v1/*` using JSON payloads and standard HTTP status codes (`200`, `201`, `400`, `404`, `409`, `500`).
- During local development, CORS or a Vite dev proxy will forward `/api/v1` calls to the Go server on `APP_PORT` (default `8080`).

---

## 5. Architectural Rationale

### Why PostgreSQL Is Suitable
- **ACID Guarantees:** Financial batch imports, alert generation, and review+audit updates require atomic transactions.
- **Strict Data Integrity:** Native `BIGINT`, `TIMESTAMPTZ`, `CHECK` constraints, and foreign keys enforce domain invariants at the storage layer.
- **Composite Indexing:** B-tree indexes on `(vendor_id, currency, amount_minor)` and `normalized_invoice_reference` make candidate grouping fast without needing a separate search cluster.
- **Targeted `JSONB`:** Useful for storing structured `detection_details` payloads per alert while keeping core financial columns strongly typed.

### Why a Modular Monolith Is Sufficient
- PayGuard has a single cohesive domain (accounts payable transaction auditing) and one small engineering team (one developer).
- In-process module calls in Go have zero network serialization overhead, simple debugging, single-binary deployment, and straightforward transactional boundaries.
- Clean package boundaries inside `backend/internal/` maintain separation of concerns without distributed-systems tax.

### Why Microservices and Message Brokers Are Unnecessary
- Introducing Kafka, RabbitMQ, or separate ingestion/detection microservices would add network partitions, eventual-consistency bugs, schema registry overhead, and operational complexity while providing zero benefit at MVP scale.
- If PayGuard ever needed asynchronous background execution later, Go goroutines or a simple PostgreSQL-backed job table would suffice before considering external brokers.

---

## 6. Failure Scenarios, Limitations, and Future Scalability

### Expected Failure Scenarios
- **Database Unavailable at Startup:** Backend logs the error and exits cleanly with non-zero status rather than serving broken traffic.
- **Transient Database Outage at Runtime:** `/health` remains `200 OK` (process is alive), while `/ready` returns `503 Service Unavailable` so load balancers stop routing traffic.
- **Unexpected Handler Panic:** Panic recovery middleware catches the panic, logs diagnostic details server-side, and returns `500 Internal Server Error` without crashing the server or exposing stack traces.
- **Partial/Malformed CSV Upload (Day 2):** Validated row-by-row; malformed rows are counted in `rejected_rows` or rejected transactionally with clear validation error codes.

### Current Limitations
- No authentication, authorization, or multi-tenant isolation in Day 1 (must be added before handling real financial data).
- Single-currency (`INR`) MVP; no FX conversion.
- Synchronous request processing; large multi-million-row CSVs are outside MVP scope.

### Future Scalability Possibilities (Not Implemented)
- Read replicas for analytical dashboard queries.
- Asynchronous worker queue for very large CSV batch imports.
- Time-based table partitioning on `transactions` by `transaction_timestamp` if row counts grow into tens of millions.
- Pluggable authentication middleware (JWT/OIDC) in `internal/http/middleware`.

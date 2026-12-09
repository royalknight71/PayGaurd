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
       |      +-- Exact Duplicate Detection (Day 3)
       |      +-- Fuzzy Matching (Day 4)
       |      +-- Rule-Based Anomaly Detection (Day 5)
       |
       +-- Risk Scoring Module (Day 5)
       |
       +-- Review and Audit Module (Day 7)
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
            Exact["Exact Duplicate Detector<br/>(Canonical Hash) [Day 3]"]
            Fuzzy["Fuzzy Matcher<br/>(Levenshtein Distance) [Day 4]"]
            Rules["Rule-Based Anomaly Detector<br/>(Frequency & Amount Rules) [Day 5]"]
            Scorer["Explainable Risk Scorer [Day 5]"]
        end

        Review["Review, Audit & Reporting Module<br/>[Day 7]"]
        DBLayer["Database Pool & Queries (pgx/v5)<br/>[Day 1+]"]
    end

    DB[("PostgreSQL 16<br/>ingestion_batches, transactions,<br/>alerts, audit_logs [Day 1]")]

    User --> Frontend
    Frontend -->|"REST / JSON over HTTP"| Router
    Router --> Health
    Router --> Ingest
    Router --> Review
    Ingest --> Exact
    Ingest --> Fuzzy
    Ingest --> Rules
    Exact --> Scorer
    Fuzzy --> Scorer
    Rules --> Scorer
    Health --> DBLayer
    Ingest --> DBLayer
    Scorer --> DBLayer
    Review --> DBLayer
    DBLayer -->|"pgxpool TCP"| DB
```

---

## 2. Day 1 Implemented vs. Planned Components

| Component | Status on Day 1 | Notes |
|---|---|---|
| **PostgreSQL Schema & SQL Migrations** | **Implemented** | `ingestion_batches`, `transactions`, `alerts`, `audit_logs` tables, constraints, and indexes created via SQL migrations. |
| **Docker Compose (PostgreSQL)** | **Implemented** | Local PostgreSQL 16 container with health check and named persistent volume. |
| **Application Config & Logging** | **Implemented** | Environment-based validated config (`internal/config`) and `log/slog` structured logging. |
| **Database Pool (`pgxpool`)** | **Implemented** | Managed connection pool with bounded startup and readiness ping timeouts (`internal/database`). |
| **HTTP Server, Middleware & Probes** | **Implemented** | `net/http` server, panic recovery & request logging middleware, JSON response helpers, `/health`, `/ready`, and graceful shutdown. |
| **Transaction Ingestion Module** | Planned (Day 2) | CSV parsing, validation, paise conversion, invoice normalization, batch tracking. |
| **Detection Engine (Exact, Fuzzy, Rules)** | Planned (Days 3–5) | Exact hash matching, Levenshtein candidate comparison, anomaly rules. |
| **Risk Scoring Module** | Planned (Day 5) | Deterministic weighted scoring (`0–100`) and severity mapping. |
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

## 4. Planned Data & Request Flows

### Transaction Movement Through the System (Days 2–5)
1. An analyst uploads a synthetic CSV file via `POST /api/v1/batches` (future endpoint).
2. The Ingestion Module hashes the raw file bytes; if `file_hash` already exists in `ingestion_batches`, the duplicate upload is rejected idempotently.
3. Each CSV row is validated (positive INR amount, valid timestamp, non-empty vendor & invoice reference), normalized, and persisted in `transactions` under the batch ID (skipping/recording rows whose `external_transaction_id` already exists).
4. Once committed, the Detection Engine queries candidate transactions and runs Exact, Fuzzy, and Anomaly detectors.
5. Triggered findings pass through the Risk Scoring Module, which writes deduplicated `alerts` rows with `status = 'pending'`.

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

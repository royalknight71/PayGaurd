# PayGuard — High-Level Architecture (HLD)

## 1. Architectural Style: Modular Monolith

PayGuard (`v1.0.0`) is designed as a **Modular Monolith** with a React + TypeScript Single-Page Application (SPA) frontend communicating over REST/JSON with a Go backend backed by PostgreSQL 16.

```text
React Dashboard (`frontend/`)
       |
       v (Same-origin proxy -> REST / JSON)
Go REST API (`net/http`)
       |
       v
Application Services
       |
       +-- Transaction Ingestion Module (`internal/ingestion`)
       |
       +-- Detection Engine (`internal/detection`)
       |      +-- Exact Duplicate Detection (`exact.go`)
       |      +-- Fuzzy Matching (`levenshtein.go`, `fuzzy.go`)
       |      +-- Rule-Based Anomaly Detection (`anomaly.go`)
       |
       +-- Explainable Risk Scoring Module (`risk.go`)
       |
       +-- Alert Review, Audit & Reporting Module (`review.go`, `repository.go`)
       |
       v
PostgreSQL 16 (`pgxpool`)
```

### Mermaid Architecture Diagram

```mermaid
flowchart TB
    User["FinOps / AP Analyst / Auditor"]
    Frontend["React 18 + TypeScript + Tailwind SPA<br/>(Vite Dev Proxy / Nginx Reverse Proxy)"]

    subgraph Backend["Go Modular Monolith Backend (net/http, :18080)"]
        Router["HTTP Router & Middleware<br/>(RequestLogger, Recover)"]
        Health["Health & Readiness Probes<br/>(/health, /ready)"]
        Ingest["Transaction Ingestion Module<br/>(CSV Parse, Validate, Paise, SHA-256)"]

        subgraph Detection["Detection & Scoring Engine"]
            Exact["Exact Duplicate Detector<br/>(HashMap Composite Key)"]
            Fuzzy["Fuzzy Matcher<br/>(Rolling-Row Levenshtein DP)"]
            Rules["Rule-Based Anomaly Detector<br/>(Sliding Window & Historical Median)"]
            Scorer["Explainable Risk Scorer<br/>(risk_policy_v1)"]
        end

        Review["Review, Audit & CSV Export Module<br/>(FOR UPDATE, audit_logs, Formula-Safe CSV)"]
        DBLayer["Database Pool & Repositories (pgx/v5)"]
    end

    DB[("PostgreSQL 16<br/>ingestion_batches, transactions,<br/>alerts, audit_logs")]

    User --> Frontend
    Frontend -->|"REST / JSON & CSV over HTTP"| Router
    Router --> Health
    Router --> Ingest
    Router --> Exact
    Router --> Fuzzy
    Router --> Rules
    Router --> Review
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

## 2. Implemented Components (`v1.0.0`)

| Component | Status | Notes |
|---|---|---|
| **PostgreSQL Schema & SQL Migrations** | **Implemented** | `ingestion_batches`, `transactions`, `alerts`, `audit_logs` tables, constraints, and indexes created via SQL migrations (`000001` and `000002`). |
| **Docker Compose Full Stack** | **Implemented** | Multi-service stack (`postgres`, idempotent `migrate`, `backend`, `frontend` Nginx proxy) with health checks and persistent `payguard_pgdata` volume. |
| **Application Config & Logging** | **Implemented** | Environment-based validated config (`internal/config`, including `RISK_*` weights in `0..100`) and `log/slog` structured logging with DSN redaction. |
| **Database Pool (`pgxpool`)** | **Implemented** | Managed connection pool with bounded startup and readiness ping timeouts (`internal/database`). |
| **HTTP Server, Middleware & Probes** | **Implemented** | `net/http` server, panic recovery & request logging middleware, JSON response helpers, `/health`, `/ready`, and graceful `SIGINT`/`SIGTERM` shutdown. |
| **Transaction Ingestion Module** | **Implemented** | Multipart CSV upload (`POST /api/v1/transactions/import`), `5 MiB` / `10,000`-row limits, SHA-256 idempotency, `int64` paise parsing, invoice normalization, conflict classification, and transaction/batch queries. |
| **Exact Duplicate Detection** | **Implemented** | `internal/detection/exact.go`, `POST /api/v1/detection/exact`, Go HashMap grouping on `DuplicateKey`, canonical unordered pairs, `10,000`-row/`10,000`-pair limits, centralized `risk_policy_v1` scoring, and PostgreSQL `ON CONFLICT DO NOTHING` idempotency. |
| **Fuzzy Matching (Levenshtein)** | **Implemented** | `internal/detection/levenshtein.go`, `internal/detection/fuzzy.go`, `POST /api/v1/detection/fuzzy`, rolling-row Unicode Levenshtein DP + ASCII byte fast-path (`O(min(m, n))` DP working space), `FuzzyGroupKey` grouping, inclusive `30`-day window, exact-match exclusion, and bounded comparisons/DP cells/pairs. |
| **Rule-Based Anomalies & Risk Scoring** | **Implemented** | `internal/detection/anomaly.go`, `internal/detection/risk.go`, `POST /api/v1/detection/anomalies`, vendor history grouping (`VendorHistoryKey`), sliding-window `HIGH_PAYMENT_FREQUENCY` (24h, `>=3`), bounded 90-day lower-median `UNUSUAL_PAYMENT_AMOUNT` (`5..20` obs, `>= INR 10,000`, `>= 3x`), configurable `0–100` scoring, 4-tier severity, and atomic `PersistAnomalyAlerts`. |
| **React Frontend & Dashboard** | **Implemented** | React 18 + TypeScript + Vite + Tailwind CSS v4 + Recharts SPA (`frontend/`) with route-based `React.lazy` splitting across Overview, Transactions, Detection Center, Alerts, and Audit Trail. |
| **Review Workflow, Audit Logs & Export** | **Implemented** | Atomic `pending -> confirmed | dismissed` transitions (`POST /api/v1/alerts/{id}/review`) via `SELECT ... FOR UPDATE`, idempotent replays, `409` conflict checks, append-only `GET /api/v1/audit-logs`, and formula-injection-safe `GET /api/v1/reports/alerts.csv`. |
| **CI Pipeline & Synthetic Benchmarks** | **Implemented** | GitHub Actions CI (`.github/workflows/ci.yml`), deterministic dataset generator CLI (`cmd/generate-dataset`), Go benchmarks, and PostgreSQL `EXPLAIN (ANALYZE, BUFFERS)` verification. |

---

## 3. Component Responsibilities

1. **HTTP Router & Middleware (`internal/http`)**: Routes incoming requests, attaches request logging (method, path, status, duration without query strings), recovers from unexpected handler panics without leaking stack traces, and serializes standardized JSON responses.
2. **Health & Readiness Handlers**: Exposes `/health` (process liveness, DB-independent) and `/ready` (DB connectivity check with bounded 2s timeout).
3. **Transaction Ingestion Module (`internal/ingestion`)**: Accepts CSV uploads, computes SHA-256 `file_hash` for file-level idempotency, validates rows, converts INR amounts to `int64` paise, normalizes invoice references, and persists `ingestion_batches` and `transactions`.
4. **Detection Engine (`internal/detection`)**: Evaluates persisted transactions across exact hash grouping, grouped Levenshtein matching, and causal vendor-history anomaly rules.
5. **Risk Scoring Module (`internal/detection/risk.go`)**: Aggregates triggered signals into a `0–100` clamped risk score, assigns severity (`low`, `medium`, `high`, `critical`), and generates explainable `risk_assessment` factor breakdowns inside `detection_details`.
6. **Review, Audit & Reporting Module (`internal/detection/review.go`, `repository.go`)**: Executes atomic analyst reviews (`pending -> confirmed | dismissed`), appends structured entries to `audit_logs`, serves dashboard aggregates, and builds formula-safe CSV alert exports.
7. **PostgreSQL Storage**: Single source of truth ensuring ACID transactions, strict numeric/currency constraints, partial unique expression indexes, and B-tree indexes for pagination and candidate lookups.

---

## 4. Data & Request Flows

### Transaction Ingestion Flow
1. A client uploads a synthetic CSV file via `POST /api/v1/transactions/import` (`multipart/form-data`, field `file`, bounded to `5 MiB` and `10,000` records).
2. The parser validates UTF-8 encoding, optional BOM, exact 7-column header, and CSV structure (`encoding/csv`). Structurally malformed files fail with `400` or `413` before touching PostgreSQL.
3. The Ingestion Module hashes raw file bytes with SHA-256, validates and normalizes each row (exact `int64` paise, `INR` currency, normalized invoice reference, UTC microsecond-bounded timestamp), enforces a deterministic first-valid-record policy within the file, and sorts candidates by `external_transaction_id`.
4. Inside a single PostgreSQL `READ COMMITTED` transaction, `INSERT INTO ingestion_batches ... ON CONFLICT (file_hash) DO NOTHING` creates a batch or detects a replay (`200 OK` with `replayed: true`). New batches insert candidates via `ON CONFLICT (external_transaction_id) DO NOTHING`, classify collisions as `DUPLICATE_SOURCE_RECORD` or `TRANSACTION_ID_CONFLICT`, finalize batch counts, and commit (`201 Created`).

### Exact Duplicate Detection Flow
1. A client triggers `POST /api/v1/detection/exact` (bounded `25s` context timeout).
2. `detection.PostgresRepository.LoadTransactionsForDetection` loads up to `10,001` committed rows from `transactions` ordered by `id ASC`. If `> 10,000` rows exist, the run aborts with HTTP `422` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED`).
3. `detection.DetectExactDuplicates` groups transactions in `map[DuplicateKey][]TransactionSnapshot` keyed on `(VendorID, NormalizedInvoiceReference, Currency, AmountMinor)`, checks overflow-safe pair counts against the `10,000`-pair cap (`422 DETECTION_PAIR_LIMIT_EXCEEDED`), and emits canonical unordered pairs (`FirstTransactionID < SecondTransactionID`).
4. `detection.Service` scores each pair via `risk_policy_v1` and persists alerts atomically inside a `READ COMMITTED` transaction via `INSERT ... ON CONFLICT ... DO NOTHING` targeting `uq_alerts_pair_type`.

### Fuzzy Near-Duplicate Detection Flow
1. A client triggers `POST /api/v1/detection/fuzzy` (bounded `25s` context timeout).
2. Up to `10,001` committed rows are loaded (`422` if `> 10,000`).
3. `detection.DetectFuzzyDuplicates` groups rows into `map[FuzzyGroupKey][]TransactionSnapshot` keyed on `(VendorID, Currency, AmountMinor)`, sorts each group by `(TransactionTimestamp, ID)`, and examines subsequent entries within the inclusive `30 * 24h` elapsed window (`50,000`-pair cap).
4. Exact normalized invoice matches are excluded (`exact_matches_skipped++`), cheap length bounds (`>= 5` code points, `|lenA - lenB| <= 2`, theoretical similarity `>= 80%`) filter impossible pairs, and space-optimized Levenshtein DP runs within the `20,000,000` DP cell budget.
5. Qualifying pairs (`1 <= distance <= 2` and `100 * (maxLen - dist) >= 80 * maxLen`, bounded by `10,000` candidate pairs) emit canonical `pending` `near_duplicate` alerts scored via `risk_policy_v1` and persisted via `PersistDuplicateAlerts`.

### Rule-Based Anomaly Detection & Risk Scoring Flow
1. A client triggers `POST /api/v1/detection/anomalies` (bounded `25s` context timeout).
2. `detection.DetectAnomalies` groups rows by `VendorHistoryKey{VendorID, Currency}`, sorts each group by `(TransactionTimestamp, ID)`, and evaluates strictly causal rules using only preceding records:
   - `HIGH_PAYMENT_FREQUENCY`: monotonic two-pointer sliding window over an inclusive `24`-hour window (`payment_count >= 3`).
   - `UNUSUAL_PAYMENT_AMOUNT`: bounded `90`-day lookback of `5..20` most recent preceding payments, computing lower median `amounts[(n-1)/2]` and checking `amount_minor >= 1,000,000` and `currentAmountMinor / medianAmountMinor >= 3`.
3. `AssessAnomalyCandidate` computes deterministic `0–100` scores, four-tier severity, and `risk_assessment` factor breakdowns.
4. `PersistAnomalyAlerts` writes `rule_anomaly` alerts (`related_transaction_id = NULL`, explicit `rule_code`) inside a `READ COMMITTED` transaction via `ON CONFLICT (transaction_id, rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NULL DO NOTHING`.

### Manual Alert Review, Audit Logging & CSV Export Flow
1. An analyst inspects an alert on `/alerts` (`GET /api/v1/alerts/{id}` + `GET /api/v1/audit-logs?entity_type=alert&entity_id={id}`).
2. Submitting `confirmed` or `dismissed` with a `1..500`-rune note invokes `POST /api/v1/alerts/{id}/review`.
3. Inside a `READ COMMITTED` transaction, PostgreSQL locks the target row (`SELECT status, updated_at FROM alerts WHERE id = $1 FOR UPDATE`), validates terminal state or idempotent replay, updates `alerts.status`/`updated_at`, and inserts an `audit_logs` row (`actor = "local-reviewer"`).
4. Analysts can inspect all audit events on `/audit-logs` (`GET /api/v1/audit-logs`) and export filtered alerts via `GET /api/v1/reports/alerts.csv` (capped at `10,000` rows with spreadsheet formula-injection neutralization).

### Frontend-to-Backend Communication & CORS Posture
- The React + TypeScript SPA communicates exclusively through same-origin `/api/v1/*`, `/health`, and `/ready` endpoints.
- In local Vite development (`npm run dev`), Vite proxies `/api`, `/health`, and `/ready` to `VITE_API_PROXY_TARGET` (default `http://127.0.0.1:18080`). In Docker Compose, Nginx serves the static bundle and reverse-proxies `/api/`, `/health`, and `/ready` to `http://backend:18080`.
- The Go backend deliberately omits wildcard CORS (`Access-Control-Allow-Origin: *`), enforcing strict browser same-origin isolation.

---

## 5. Architectural Rationale

### Why PostgreSQL Is Suitable
- **ACID Guarantees:** Financial batch imports, alert generation, and review + audit updates require atomic transactions and row-level locking (`SELECT ... FOR UPDATE`).
- **Strict Data Integrity:** Native `BIGINT`, `TIMESTAMPTZ`, `CHECK` constraints, partial unique expression indexes, and foreign keys enforce domain invariants at the storage layer.
- **Composite Indexing:** B-tree indexes on `(vendor_id, currency, amount_minor, transaction_timestamp)` and `(status, severity, created_at DESC)` serve detection and review queue queries efficiently.

### Why a Modular Monolith Is Sufficient
- PayGuard serves one cohesive domain (accounts payable transaction auditing) with single-binary Go execution, zero network serialization tax between modules, simple debugging, and atomic cross-table transactions.
- Package boundaries (`config`, `database`, `ingestion`, `detection`, `http`) preserve clean modularity without microservices complexity.

---

## 6. Failure Scenarios, Limitations & Trade-Offs

### Expected Failure Scenarios
- **Database Unavailable at Startup:** Backend logs the error (with `DATABASE_URL` redacted) and exits with non-zero status.
- **Transient Database Outage at Runtime:** `/health` remains `200 OK` (process liveness), while `/ready` returns `503 Service Unavailable`.
- **Unexpected Handler Panic:** `Recover` middleware logs diagnostic details server-side and returns `500 INTERNAL_ERROR` without exposing stack traces or SQL errors.
- **Workload Limit Exceeded:** Oversized CSVs (`> 5 MiB` / `> 10,000` rows) return `413`; detection runs exceeding `10,000` transactions, `10,000` pairs/anomalies, `50,000` fuzzy comparisons, or `20,000,000` DP cells return `422` with zero partial persistence.

### Current Limitations
- **Educational Scope / No Authentication:** No user login, RBAC, TLS, or rate limiting; manual reviews record simulated actor `local-reviewer`.
- **INR Only:** Single-currency MVP without FX conversion.
- **Synchronous Bounded Execution:** Multi-million-row imports or >10,000-row detection scans require asynchronous batching/cursor pagination in a future phase.
- **Heuristic Risk Policy:** `risk_policy_v1` weights prioritize alerts deterministically; they are not ML fraud probabilities.

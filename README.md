# PayGuard (`v1.0.0`)

**Financial Transaction Risk Monitoring, Duplicate Payment Detection & Auditable Review System**

PayGuard is an educational FinTech modular monolith built with **Go**, **PostgreSQL 16**, **React 18**, **TypeScript**, **Tailwind CSS**, **Recharts**, and **Docker**. It helps accounts payable (AP) and financial operations teams identify potential duplicate disbursements, near-duplicate invoice typos, and unusual payment patterns using deterministic, explainable algorithms and an auditable manual review workflow.

> **Educational Disclaimer:** PayGuard is an **educational financial risk monitoring application** operating exclusively on **synthetic INR data**. It is **not** a production fraud prevention system, does not process real money or connect to live payment rails, and does not include user authentication or RBAC in `v1.0.0`.

---

## Problem Statement & Real-World Relevance

Organizations processing hundreds or thousands of vendor payments frequently suffer operational leakage from accidental duplicate invoice submissions, minor clerical typos in invoice numbers (e.g., `INV-1001` vs `INV-1007`), ERP retry glitches, and unexpected payment spikes. Detecting these anomalies manually in spreadsheets after settlement is slow, error-prone, and difficult to audit.

PayGuard addresses this by providing a structured transaction auditing pipeline that:
1. Ingests vendor payment CSV exports with byte-level SHA-256 idempotency and exact `int64` minor-unit (`paise`) parsing—eliminating IEEE-754 floating-point drift.
2. Runs three independent, deterministic detection engines (**Exact Duplicate**, **Levenshtein Fuzzy Near-Duplicate**, and **Rule-Based Anomaly**).
3. Computes transparent, configurable `0–100` risk scores (`risk_policy_v1`) with factor-by-factor `detection_details` evidence.
4. Routes alerts into a `pending -> confirmed | dismissed` manual review workflow protected by PostgreSQL row-level locking (`SELECT ... FOR UPDATE`), append-only `audit_logs`, and formula-injection-safe CSV reporting.

---

## Key Features

- **Idempotent CSV Ingestion:** `5 MiB` / `10,000`-row bounded UTF-8 CSV upload (`encoding/csv`) with optional BOM stripping, SHA-256 `file_hash` replay protection (`replayed: true`), and `DUPLICATE_SOURCE_RECORD` vs `TRANSACTION_ID_CONFLICT` classification.
- **Exact Integer Monetary Arithmetic:** All rupee inputs convert strictly to `int64` paise (`1 INR = 100 paise`) in Go and `BIGINT` in PostgreSQL (`INR` only in `v1.0.0`), serialized as decimal strings in JSON list APIs to preserve 64-bit precision in JavaScript.
- **Three Complementary Detection Engines:**
  - **Exact Duplicate:** HashMap grouping on `(vendor_id, normalized_invoice_reference, currency, amount_minor)` across all committed batches.
  - **Fuzzy Near-Duplicate:** Grouped Unicode Levenshtein DP (`O(min(m, n))` rolling-row space + ASCII byte fast-path) within `(vendor_id, currency, amount_minor)` and a 30-day window.
  - **Rule-Based Anomaly:** Strictly causal vendor-history evaluation for `HIGH_PAYMENT_FREQUENCY` (rolling 24h `>= 3` payments) and `UNUSUAL_PAYMENT_AMOUNT` (`>= INR 10,000` and `>= 3x` 90-day lower median).
- **Explainable Risk Scoring (`risk_policy_v1`):** Startup-validated `RISK_*` environment weights (`0..100`), clamped `[0, 100]` scores, four severity tiers (`low`, `medium`, `high`, `critical`), and structured factor breakdowns.
- **Transactional Alert Review & Audit Trail:** Atomic `SELECT ... FOR UPDATE` transitions (`pending -> confirmed | dismissed`) with mandatory `1..500`-rune justification notes, idempotent replays, `409 REVIEW_CONFLICT` protection, and append-only `audit_logs`.
- **Dashboard & Formula-Safe CSV Export:** Route-split React SPA with Overview charts (`Recharts`), searchable/paginated Transactions, sequential Detection Center, filterable Alerts queue with evidence dialog, Audit Trail viewer, and CSV export (`10,000`-row cap, `= + - @` neutralization).
- **Reproducible Tooling:** Multi-service `docker-compose.yml` (`postgres`, `migrate`, `backend`, `frontend`), GitHub Actions CI (`.github/workflows/ci.yml`), deterministic dataset generator CLI (`cmd/generate-dataset`), and isolated test databases.

---

## Technology Stack

| Layer | Technologies |
|---|---|
| **Backend** | Go (`go1.27.1`), `net/http`, `encoding/csv`, `crypto/sha256`, `log/slog`, `testing`, `net/http/httptest` |
| **Database** | PostgreSQL 16 (`postgres:16-alpine`), `github.com/jackc/pgx/v5` (`pgxpool`) |
| **Frontend** | React 18, TypeScript 5.7, Vite 6, Tailwind CSS v4, React Router v6, Recharts 2.15, Lucide React, Vitest + React Testing Library |
| **Infrastructure & CI** | Docker, Docker Compose, Nginx (`1.27-alpine`), GitHub Actions |

---

## System Architecture

```mermaid
flowchart TB
    User["FinOps / AP Analyst / Auditor"]
    Frontend["React 18 + TypeScript + Tailwind SPA<br/>(Vite Proxy in Dev / Nginx in Docker, :5173)"]

    subgraph Backend["Go Modular Monolith Backend (net/http, :18080)"]
        Router["HTTP Router & Middleware<br/>(RequestLogger, Recover)"]
        Health["Probes<br/>(GET /health, GET /ready)"]
        Ingest["Transaction Ingestion<br/>(CSV Parse, Paise, SHA-256)"]

        subgraph Detection["Detection & Risk Engine"]
            Exact["Exact Duplicate<br/>(HashMap Composite Key)"]
            Fuzzy["Fuzzy Matcher<br/>(Rolling-Row Levenshtein DP)"]
            Rules["Rule-Based Anomaly<br/>(24h Window & 90d Median)"]
            Scorer["Risk Scorer<br/>(risk_policy_v1)"]
        end

        Review["Review, Audit & CSV Export<br/>(FOR UPDATE, audit_logs)"]
        DBLayer["pgxpool & Repositories"]
    end

    DB[("PostgreSQL 16<br/>ingestion_batches, transactions,<br/>alerts, audit_logs")]

    User --> Frontend
    Frontend -->|"Same-Origin REST / JSON & CSV"| Router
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

See [docs/architecture.md](docs/architecture.md), [docs/low-level-design.md](docs/low-level-design.md), and [docs/api-reference.md](docs/api-reference.md) for deep technical details.

---

## Transaction Ingestion Workflow

1. **CSV Upload & File Validation (`POST /api/v1/transactions/import`):** Rejects non-multipart requests (`415`), payloads exceeding `5 MiB` CSV / `10,000` data rows (`413`), and empty, header-only, invalid UTF-8, or structurally malformed CSVs (`400`) before touching PostgreSQL.
2. **Normalization & Row Validation:** Trims fields, converts INR decimals into exact `int64` paise (`"1250.75"` -> `125075`), enforces `INR` currency and microsecond-bounded RFC3339 UTC timestamps, and produces `normalized_invoice_reference` (uppercased, whitespace/`-`/`_`/`/` stripped, leading zeros preserved).
3. **SHA-256 File Idempotency:** Computes SHA-256 over the exact uploaded bytes (`ingestion_batches.file_hash`, `UNIQUE`). Byte-identical re-uploads return `200 OK` with `"replayed": true` and persisted batch counts without reinserting rows.
4. **Source Duplicate vs. Business Duplicate Policy:**
   - Repeated `external_transaction_id` with matching financial attributes -> rejected as `DUPLICATE_SOURCE_RECORD`.
   - Repeated `external_transaction_id` with differing financial attributes -> rejected as `TRANSACTION_ID_CONFLICT`.
   - Distinct `external_transaction_id` values sharing `(vendor_id, normalized_invoice_reference, amount_minor, currency)` -> **both accepted** into `transactions` so detection engines can flag business duplicate payments.

---

## Detection Algorithms & Differences

| Dimension | Exact Duplicate (`exact_duplicate`) | Fuzzy Near-Duplicate (`near_duplicate`) | Rule-Based Anomaly (`rule_anomaly`) |
|---|---|---|---|
| **Endpoint** | `POST /api/v1/detection/exact` | `POST /api/v1/detection/fuzzy` | `POST /api/v1/detection/anomalies` |
| **Grouping Key** | `(VendorID, NormalizedInvoiceRef, Currency, AmountMinor)` | `(VendorID, Currency, AmountMinor)` | `(VendorID, Currency)` |
| **Core Algorithm** | HashMap grouping + canonical unordered pairs (`idA < idB`) | Timestamp-sorted 30-day window + length pre-filters + rolling-row Unicode Levenshtein DP (`<= 2` edits, `>= 80%` integer similarity, `>= 5` runes) | Causal preceding-only checks: 24h two-pointer sliding window (`HIGH_PAYMENT_FREQUENCY`, `>= 3`) & 90d bounded lower median (`UNUSUAL_PAYMENT_AMOUNT`, `5..20` obs, `>= INR 10,000`, `>= 3x`) |
| **Time Window** | Unbounded across committed batches | Inclusive `30 * 24h` elapsed window | `24h` (frequency) / `90 * 24h` (amount lookback) |
| **Exact Match Handling** | Target finding | Explicitly excluded (`exact_matches_skipped++`) | Evaluated independently per transaction |
| **Workload Caps (`422`)** | `10,000` txns, `10,000` pairs | `10,000` txns, `50,000` examined pairs, `20,000,000` DP cells, `10,000` pairs | `10,000` txns, `10,000` anomaly candidates |
| **Persistence Conflict Target** | `uq_alerts_pair_type` (`LEAST`/`GREATEST`) | `uq_alerts_pair_type` (`LEAST`/`GREATEST`) | `uq_alerts_rule_single` (`transaction_id`, `rule_code`) |

---

## Risk Scoring & Alert Review Workflow

### Centralized Risk Scoring (`risk_policy_v1`)
All newly generated alerts are scored deterministically in [risk.go](backend/internal/detection/risk.go) using startup-validated integer weights (`0..100`), clamped to `[0, 100]`, and classified into four severity tiers (`0–39: low`, `40–69: medium`, `70–89: high`, `90–100: critical`):

- **Exact Duplicate:** `RISK_EXACT_BASE` (`80`) + `RISK_EXACT_CLOSE_TIME_BONUS` (`10` if `<= 24h`)
- **Near Duplicate:** `RISK_FUZZY_BASE` (`50`) + `RISK_FUZZY_SINGLE_EDIT_BONUS` (`10` if edit `== 1`) + `RISK_FUZZY_HIGH_SIMILARITY_BONUS` (`10` if `>= 90%`) + `RISK_FUZZY_CLOSE_TIME_BONUS` (`10` if `<= 7d`)
- **High Payment Frequency:** `RISK_FREQUENCY_BASE` (`45`) + `RISK_FREQUENCY_HIGH_COUNT_BONUS` (`15` if `>= 5` payments in 24h)
- **Unusual Payment Amount:** `RISK_AMOUNT_BASE` (`55`) + `RISK_AMOUNT_HIGH_RATIO_BONUS` (`15` if `current / median >= 5`)

### Manual Alert Review Lifecycle
- All alerts start as `pending`. Analysts confirm or dismiss findings (`pending -> confirmed | dismissed`) with a mandatory `1..500`-rune justification note via `POST /api/v1/alerts/{id}/review`.
- Executed inside a `READ COMMITTED` PostgreSQL transaction with `SELECT ... FOR UPDATE` row locking, updating `alerts.status`/`updated_at` and appending to `audit_logs` (`actor = "local-reviewer"`).
- Identical retries return `200 OK` (`replayed: true`) without duplicate audit rows; conflicting retries return `409 REVIEW_CONFLICT`. Repeated detection runs (`ON CONFLICT DO NOTHING`) preserve reviewed alert states.

---

## Database Design Overview

PostgreSQL 16 schema managed via [000001_initial_schema.up.sql](backend/migrations/000001_initial_schema.up.sql) and [000002_alert_deduplication_and_rules.up.sql](backend/migrations/000002_alert_deduplication_and_rules.up.sql):

- **`ingestion_batches`:** Tracks CSV uploads, `UNIQUE (file_hash)` SHA-256 digests, and `total_rows = accepted_rows + rejected_rows`.
- **`transactions`:** Stores `BIGINT` `amount_minor` (`> 0`), `CHAR(3)` `currency = 'INR'`, raw + normalized invoice references, `TIMESTAMPTZ`, and `UNIQUE (external_transaction_id)`—intentionally **allowing** multiple distinct payment IDs with identical vendor/invoice/amount so business duplicates can be detected.
- **`alerts`:** Stores `alert_type`, optional `rule_code`, `risk_score` (`0..100`), `severity`, `status`, `detection_details` (`JSONB`), and three partial unique expression indexes (`uq_alerts_pair_type`, `uq_alerts_rule_single`, `uq_alerts_rule_pair`) preventing duplicate or reversed-order alerts.
- **`audit_logs`:** Polymorphic append-only log (`entity_type`, `entity_id`, `action`, `actor`, `details`, `created_at`).

See [docs/database-design.md](docs/database-design.md) for the ER diagram, column constraints, and index justifications.

---

## API Endpoint Summary

| Method & Path | Purpose | Status Codes |
|---|---|---|
| `GET /health` | Process liveness probe | `200` |
| `GET /ready` | Database readiness probe (`pgxpool.Ping`) | `200`, `503` |
| `POST /api/v1/transactions/import` | Multipart CSV upload & SHA-256 replay | `201`, `200`, `400`, `413`, `415` |
| `GET /api/v1/transactions` | Paginated transactions + search (`amount_minor` as string) | `200`, `400` |
| `GET /api/v1/ingestion/batches` | Paginated ingestion batch list | `200`, `400` |
| `GET /api/v1/ingestion/batches/{id}` | Single batch summary | `200`, `400`, `404` |
| `POST /api/v1/detection/exact` | Run exact duplicate detection | `200`, `422` |
| `POST /api/v1/detection/fuzzy` | Run Levenshtein fuzzy detection | `200`, `422` |
| `POST /api/v1/detection/anomalies` | Run frequency & amount anomaly rules | `200`, `422` |
| `GET /api/v1/dashboard/summary` | SQL-aggregated KPI & alert counts | `200` |
| `GET /api/v1/alerts` | Filtered & paginated alerts queue | `200`, `400` |
| `GET /api/v1/alerts/{id}` | Alert detail & `detection_details` JSONB | `200`, `400`, `404` |
| `POST /api/v1/alerts/{id}/review` | Transactional alert review (`FOR UPDATE`) | `200`, `400`, `404`, `409`, `413`, `415` |
| `GET /api/v1/audit-logs` | Read-only paginated audit trail | `200`, `400` |
| `GET /api/v1/reports/alerts.csv` | Formula-safe filtered CSV export (`<= 10,000` rows) | `200`, `400`, `422` |

Full request/response schemas are documented in [docs/api-reference.md](docs/api-reference.md).

---

## Prerequisites & Setup

- **Option A (Docker Full Stack):** Docker Desktop (with Docker Compose v2) and Git.
- **Option B (Manual Local Development on Windows PowerShell):** Go `1.22+` (verified on `go1.27.1`), Node.js `24+` & npm, and Docker Desktop (for PostgreSQL 16).

### Option A: Quick Start with Docker Compose (Full Stack)

1. Clone the repository and create your local `.env` from `.env.example`:
   ```powershell
   Copy-Item .env.example .env
   docker compose up -d --build
   ```
   Docker Compose starts `postgres` (with persistent volume `payguard_pgdata` on `127.0.0.1:5433`), runs the idempotent `migrate` service (`000001` and `000002`), starts `backend` on `http://127.0.0.1:18080`, and serves `frontend` via Nginx on `http://127.0.0.1:5173`.
2. Verify service health:
   ```powershell
   docker compose ps
   curl.exe "http://127.0.0.1:18080/ready"
   ```
3. Open `http://127.0.0.1:5173` in your browser. To stop without deleting persisted data: `docker compose down`.

### Option B: Manual Local Development (Windows PowerShell)

1. Start PostgreSQL and apply migrations (fresh database):
   ```powershell
   Copy-Item .env.example .env
   docker compose up -d postgres
   Get-Content backend/migrations/000001_initial_schema.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard -v ON_ERROR_STOP=1
   Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard -v ON_ERROR_STOP=1
   ```
2. Load `.env` into PowerShell and start the Go backend on port `18080`:
   ```powershell
   Get-Content .env | ForEach-Object {
       if ($_ -match '^\s*([^#][^=]+)=(.*)$') {
           Set-Item -Path "Env:$($matches[1].Trim())" -Value $matches[2].Trim()
       }
   }
   cd backend
   go run ./cmd/server
   ```
3. In a second PowerShell terminal, start the React frontend on `http://127.0.0.1:5173`:
   ```powershell
   cd frontend
   npm ci
   npm run dev
   ```
   Vite proxies `/api`, `/health`, and `/ready` to `VITE_API_PROXY_TARGET` (default `http://127.0.0.1:18080`).

---

## Environment Variable Configuration

All backend variables are documented in [.env.example](.env.example); optional frontend proxy overrides live in [frontend/.env.example](frontend/.env.example).

| Variable | Default / Example | Purpose |
|---|---|---|
| `APP_ENV` | `development` | `development`, `test`, `staging`, or `production` (switches `slog` text/JSON output) |
| `APP_HOST` | `127.0.0.1` | Loopback-only locally (`0.0.0.0` inside Docker container) |
| `APP_PORT` | `18080` | Established local backend HTTP port (`config.Load` falls back to `8080` if unset) |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error` |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `POSTGRES_PORT` | `payguard` / `local_dev_password` / `payguard` / `5433` | Docker PostgreSQL container settings |
| `DATABASE_URL` | `postgres://payguard:...@localhost:5433/payguard?sslmode=disable` | Required PostgreSQL connection string (redacted in logs) |
| `RISK_*` (10 weights) | `80`, `10`, `50`, `10`, `10`, `10`, `45`, `15`, `55`, `15` | Startup-validated integer scoring weights (`0..100`) for `risk_policy_v1` |
| `VITE_API_PROXY_TARGET` | `http://127.0.0.1:18080` | Frontend Vite dev proxy target |

---

## Sample Datasets & Demo Walkthrough

Nine curated synthetic CSV fixtures are provided under `data/samples/` alongside a 10,000-row generated mixed fixture under `data/generated/mixed_10000.csv`. Follow the step-by-step UI and `curl.exe` walkthrough in [docs/demo-guide.md](docs/demo-guide.md) to demonstrate ingestion, replay protection, invalid row rejection, all three detection engines, risk scoring, manual alert review, audit trail, and CSV export.

---

## Testing & Verification Commands

### Backend (Unit, Race Detector, Coverage & Build)
```powershell
cd backend
go vet ./...
go test -count=1 -cover ./...
go test -race -count=1 ./...
go build ./...
```

### Backend (Isolated PostgreSQL Integration Tests)
PayGuard protects your persistent `payguard` development database by requiring separate allowlisted test databases (`payguard_ingestion_test` and `payguard_detection_test`) verified via `SELECT current_database()` before any `TRUNCATE`:

```powershell
docker exec payguard-postgres psql -U payguard -d postgres -c "CREATE DATABASE payguard_ingestion_test;" -c "CREATE DATABASE payguard_detection_test;"
Get-Content backend/migrations/000001_initial_schema.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_ingestion_test -v ON_ERROR_STOP=1
Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_ingestion_test -v ON_ERROR_STOP=1
Get-Content backend/migrations/000001_initial_schema.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_detection_test -v ON_ERROR_STOP=1
Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_detection_test -v ON_ERROR_STOP=1

cd backend
$env:PAYGUARD_INGESTION_TEST_DATABASE_URL="postgres://payguard:<POSTGRES_PASSWORD>@127.0.0.1:5433/payguard_ingestion_test?sslmode=disable"
$env:PAYGUARD_DETECTION_TEST_DATABASE_URL="postgres://payguard:<POSTGRES_PASSWORD>@127.0.0.1:5433/payguard_detection_test?sslmode=disable"
go test -count=1 -cover ./...
go test -race -count=1 ./...
```

### Frontend (Typecheck, Lint, Tests & Production Build)
```powershell
cd frontend
npm ci
npm run typecheck
npm run lint
npm test
npm run build
```

---

## Performance Benchmarks (Local Synthetic Datasets)

> **Benchmark Scope Note:** All metrics below were measured locally against **synthetic datasets** in a Windows (`13th Gen Intel Core i5-13420H`, `go1.27.1`) + Docker PostgreSQL 16 environment. They quantify local algorithm and test-database behavior—**not** production throughput, live banking latency, or real-world fraud detection accuracy.

- **In-Memory `10,000`-Transaction Synthetic Benchmarks (`-count=3` mean, [docs/performance.md](docs/performance.md)):**
  - `DetectExactDuplicates`: `6.44 ms` (`mostly_unique`, 100 pairs) to `7.35 ms` (`concentrated_duplicates`, 9,100 pairs).
  - `DetectFuzzyDuplicates` (Post-Optimization): `5.78 ms` (`small_buckets`, 2,000 pairs) to `20.34 ms` (`concentrated_buckets`, 39,000 DP pairs). Reusing rolling-row DP scratch buffers and adding a pure-ASCII byte fast-path cut `n = 10,000` heap allocations by **28.3%–90.1%** (e.g., `86,530 -> 8,532 allocs/op` on `concentrated_buckets`) and latency by **18.5%–40.8%**.
  - `DetectAnomalies`: `3.82 ms` (`concentrated_vendors`) to `18.01 ms` (`unusual_amount`).
- **Isolated PostgreSQL + HTTP API (`5,000` Synthetic Rows):**
  - CSV Import: `12.39 s` fresh transactional insert; `36.30 ms` SHA-256 replay.
  - Full Detection Runs: `92.81 ms` (exact), `91.75 ms` (fuzzy), `130.74 ms` (anomalies).
  - Read & Export Endpoints (`N = 30` samples, p50): `4.49 ms` (`/dashboard/summary`), `5.31 ms` (`/transactions`), `9.31 ms` (`/alerts`), `4.47 ms` (`/audit-logs`), `7.74 ms` (`/reports/alerts.csv`).
- **Test Coverage & Bundle Optimization:**
  - Backend statement coverage with isolated PostgreSQL tests: `90.6%` (`internal/detection`), `91.6%` (`internal/ingestion`), `93.1%` (`internal/config`), `86.4%` (`internal/http/handlers`), `89.2%` (`internal/http/middleware`), `100.0%` (`internal/http`, `internal/http/response`).
  - Route-based `React.lazy` splitting reduced the initial frontend entry JS chunk by **73.3%** (`716.48 kB` -> `191.21 kB` raw; `197.66 kB` -> `61.93–61.94 kB` gzip) by isolating `Recharts` to the Overview route.

---

## Known Limitations

- **Not Production-Ready / No Authentication:** No login, JWT/OIDC, RBAC, rate limiting, or TLS termination. All manual reviews record simulated actor `local-reviewer`. Do not expose PayGuard publicly or ingest real financial data.
- **INR Only:** Only `INR` is accepted (`BIGINT` paise); no multi-currency FX conversion.
- **Bounded Synchronous Execution:** CSV uploads are capped at `5 MiB` / `10,000` rows; detection engines scan up to `10,000` transactions per run; CSV alert export is capped at `10,000` matching rows.
- **Heuristic Risk Scores:** `risk_policy_v1` weights prioritize alerts deterministically; they are not calibrated fraud probabilities, and flagged alerts require human verification.
- **Terminal MVP Reviews:** Once an alert is marked `confirmed` or `dismissed`, it cannot be reopened or edited in `v1.0.0`.

---

## Future Improvements

- JWT/OIDC authentication and role-based access control (`Analyst`, `Reviewer`, `Auditor`) replacing simulated `local-reviewer`.
- PostgreSQL-backed asynchronous worker queue and cursor/windowed SQL pre-filtering for >10,000-row cumulative datasets.
- Multi-source `UNIQUE (source_system, external_transaction_id)` support and multi-currency FX normalization.
- Controlled alert re-evaluation and reopening workflow with append-only audit history.

---

## Documentation Index

- [High-Level Architecture](docs/architecture.md)
- [Low-Level Design & Complexity](docs/low-level-design.md)
- [PostgreSQL Database Design](docs/database-design.md)
- [REST API Reference](docs/api-reference.md)
- [Demo Guide & Sample Datasets](docs/demo-guide.md)
- [Performance & Benchmarks](docs/performance.md)
- [Engineering Decisions Log](docs/engineering-decisions.md)
- [Domain Fundamentals](docs/domain-fundamentals.md)
- [Requirements & Scope](docs/requirements.md)
- [Changelog](CHANGELOG.md)

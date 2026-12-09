# PayGuard

**Duplicate Payment & Transaction Anomaly Detection System**

PayGuard is a financial transaction auditing and risk detection platform designed to help organizations identify potentially duplicate payments, near-duplicate invoices, and suspicious transaction patterns with explainable risk assessments and a structured manual review workflow.

---

## Problem Statement & Real-World Relevance

Organizations processing large volumes of vendor payments frequently experience operational leakage due to duplicate invoice submissions, minor formatting discrepancies in invoice references, accidental repeat submissions, and unusual payment amounts. Detecting these issues manually in spreadsheets after settlement is slow, error-prone, and hard to audit.

PayGuard addresses this by ingesting vendor payment records, normalizing monetary amounts (in INR paise) and invoice references, running deterministic detection checks, assigning explainable risk scores, and maintaining an auditable exception review workflow.

---

## Current Implementation Status (Day 1)

PayGuard is being built incrementally over a 9-day roadmap. **Only Day 1 foundation work is implemented so far.**

### Implemented (Day 1)
- Financial domain fundamentals, requirements, HLD, LLD, database design, engineering decision log, and interview learning notes under `docs/`
- Versioned PostgreSQL schema migrations (`backend/migrations/000001_initial_schema.*` and `000002_alert_deduplication_and_rules.*`)
- Local PostgreSQL 16 infrastructure via `docker-compose.yml`
- Go (`go1.27.1`) backend module (`backend/`) with:
  - Environment-based validated configuration (`internal/config`, defaulting `APP_HOST=127.0.0.1`)
  - Structured logging via `log/slog`
  - PostgreSQL connection pooling via `pgx/v5` (`internal/database`)
  - `net/http` router, standardized JSON responses, request logging, and panic recovery middleware
  - `GET /health` (liveness) and `GET /ready` (database readiness) endpoints
  - Signal-driven graceful server shutdown
  - Foundation unit tests (`go test ./...`)

### Planned Features (Days 2–9)
- **Day 2:** CSV transaction ingestion, validation, paise conversion, and invoice normalization
- **Day 3:** Hash-based exact duplicate detection
- **Day 4:** Levenshtein distance-based fuzzy near-duplicate matching
- **Day 5:** Rule-based anomaly detection and explainable risk scoring (`0–100`)
- **Day 6:** React + TypeScript + Tailwind CSS + Recharts analytics dashboard (`frontend/`)
- **Day 7:** Manual exception review workflow, audit trail logging, and downloadable reports
- **Day 8:** Synthetic dataset evaluation, integration testing, and performance benchmarking
- **Day 9:** CI/CD (GitHub Actions), container polish, and final documentation

---

## Technology Stack

- **Backend:** Go (`go1.27.1`), standard library `net/http`, `log/slog`, `testing`
- **Database:** PostgreSQL 16 with `github.com/jackc/pgx/v5` (`pgxpool`)
- **Frontend (Day 6+):** React, TypeScript, Tailwind CSS, Recharts
- **Architecture:** Modular Monolith (REST / JSON)
- **Local Infrastructure:** Docker & Docker Compose
- **CI/CD (Planned):** GitHub Actions

---

## High-Level Architecture

```text
React Dashboard (Day 6+)
       |
       v
Go REST API (net/http) [Day 1]
       |
       v
Application Services
       |
       +-- Transaction Ingestion Module (Day 2)
       +-- Detection Engine (Days 3–5)
       |      +-- Exact Duplicate Detection
       |      +-- Fuzzy Matching
       |      +-- Rule-Based Anomaly Detection
       +-- Risk Scoring Module (Day 5)
       +-- Review and Audit Module (Day 7)
       |
       v
PostgreSQL 16 (pgxpool) [Day 1]
```

See [docs/architecture.md](docs/architecture.md), [docs/low-level-design.md](docs/low-level-design.md), and [docs/database-design.md](docs/database-design.md) for details.

---

## Prerequisites (Windows / Local Development)

- **Go:** `1.22+` (verified with `go1.27.1 windows/amd64`)
- **Docker Desktop** (for running local PostgreSQL 16)
- **Git**

---

## Local Setup Instructions (Windows PowerShell)

All commands below assume you start from the repository root (`D:\Development\Projects\PayGaurd`).

### 1. Configure Environment Variables

Copy `.env.example` to `.env` (never commit `.env` to Git):

```powershell
Copy-Item .env.example .env
```

To load `.env` variables into your current PowerShell session before running the Go backend:

```powershell
Get-Content .env | ForEach-Object {
    if ($_ -match '^\s*([^#][^=]+)=(.*)$') {
        Set-Item -Path "Env:$($matches[1].Trim())" -Value $matches[2].Trim()
    }
}
```

### 2. Start PostgreSQL with Docker Compose

`docker-compose.yml` binds PostgreSQL to `127.0.0.1:5433` by default (configurable via `POSTGRES_PORT` in `.env`) so it does not conflict with a host PostgreSQL installation on port `5432`.

Start PostgreSQL in the background:

```powershell
docker compose up -d
```

Inspect container status and health:

```powershell
docker compose ps
docker compose logs postgres
```

Stop PostgreSQL (preserving database volume data):

```powershell
docker compose stop
```

### 3. Run Database Migrations

Migrations live under `backend/migrations/` and must be applied **in version order** (`000001`, then `000002`). Using `-v ON_ERROR_STOP=1` ensures any SQL error immediately aborts the command with a non-zero exit code.

When using `psql` directly (without `golang-migrate`), each `.up.sql` script is a **one-time** forward migration. Before running migrations on an existing development database, inspect what is already applied:

```powershell
# Check existing tables (000001 applied if all 4 tables exist)
docker exec -it payguard-postgres psql -U payguard -d payguard -c "\dt"

# Check whether 000002 has already been applied (returns 'rule_code' if applied)
docker exec -it payguard-postgres psql -U payguard -d payguard -c "SELECT column_name FROM information_schema.columns WHERE table_name = 'alerts' AND column_name = 'rule_code';"
```

Apply the migrations in order on a fresh database:

```powershell
Get-Content backend/migrations/000001_initial_schema.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard -v ON_ERROR_STOP=1
Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard -v ON_ERROR_STOP=1
```

If `000001` was already applied previously, apply **only** `000002` forward to synchronize the database without resetting data or deleting volumes:

```powershell
Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard -v ON_ERROR_STOP=1
```

Inspect the updated `alerts` table and indexes:

```powershell
docker exec -it payguard-postgres psql -U payguard -d payguard -c "\d alerts"
```

If using [`golang-migrate`](https://github.com/golang-migrate/migrate) CLI:

```powershell
migrate -path backend/migrations -database $env:DATABASE_URL up
```

> **Note:** Only run `.down.sql` rollback scripts against disposable test databases—never against a database containing data you want to keep.

### 4. Start the Go Backend

By default, the backend binds to `127.0.0.1:8080` (`APP_HOST=127.0.0.1`, `APP_PORT=8080`) so unauthenticated development endpoints are not exposed to the local network. Set `APP_HOST=0.0.0.0` explicitly only when deploying inside an isolated container/network.

```powershell
cd backend
go run ./cmd/server
```

Press `Ctrl+C` in the terminal to trigger graceful shutdown.

### 5. Verify Health & Readiness Endpoints

In a second PowerShell window:

```powershell
Invoke-RestMethod -Uri http://localhost:8080/health
Invoke-RestMethod -Uri http://localhost:8080/ready
```

Expected responses:
- `GET /health` -> HTTP `200`: `{"status":"ok","service":"payguard"}`
- `GET /ready` (DB up) -> HTTP `200`: `{"status":"ready","database":"connected"}`
- `GET /ready` (DB down) -> HTTP `503`: `{"status":"not_ready","database":"unavailable"}`

### 6. Run Automated Tests & Checks

```powershell
cd backend
go fmt ./...
go vet ./...
go test -v ./...
go test -race ./...
go build ./...
```

---

## Documentation Index

- [Domain Fundamentals](docs/domain-fundamentals.md)
- [Requirements & Scope](docs/requirements.md)
- [High-Level Architecture](docs/architecture.md)
- [Low-Level Design](docs/low-level-design.md)
- [PostgreSQL Database Design](docs/database-design.md)
- [Engineering Decisions Log](docs/engineering-decisions.md)
- [Day 1 Learning & Interview Notes](docs/day-01-learning-notes.md)

---

## Project Limitations

- Not production-ready: authentication, authorization (RBAC), and rate limiting are not implemented yet and **must** be added before exposing real financial data or deploying publicly.
- Supports **INR only** (amounts stored as integer paise).
- Flags suspicious candidates for manual review; does not automatically confirm fraud or block live payments.

## Disclaimer

PayGuard is an **educational FinTech project** using synthetic financial data. It does not process real money, connect to real bank accounts, or provide certified financial/regulatory compliance.

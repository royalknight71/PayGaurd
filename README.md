# PayGuard

**Duplicate Payment & Transaction Anomaly Detection System**

PayGuard is an educational FinTech platform designed to help organizations identify potentially duplicate payments, near-duplicate invoices, and suspicious financial transaction patterns using explainable algorithms and an auditable manual review workflow.

---

## Problem Statement & Real-World Relevance

Organizations processing large volumes of vendor payments frequently experience operational leakage due to duplicate invoice submissions, minor formatting discrepancies in invoice references, accidental repeat submissions, and unusual payment amounts. Detecting these issues manually in spreadsheets after settlement is slow, error-prone, and hard to audit.

PayGuard addresses this by ingesting vendor payment records, normalizing monetary amounts (in INR paise) and invoice references, running deterministic detection checks, assigning explainable risk scores, and maintaining an auditable exception review workflow.

---

## Current Implementation Status (Day 2)

PayGuard is being built incrementally over a 9-day roadmap. **Days 1 and 2 are implemented.** Duplicate payment detection, fuzzy matching, risk scoring, and dashboard UI are **not implemented yet** (scheduled for Days 3–9).

### Implemented (Days 1–2)
- **Day 1 Foundation:**
  - Financial domain fundamentals, requirements, HLD, LLD, database design, engineering decision log, and Day 1 interview learning notes under `docs/`
  - Versioned PostgreSQL 16 schema migrations (`000001_initial_schema.*` and `000002_alert_deduplication_and_rules.*`) and `docker-compose.yml`
  - Go (`go1.27.1`) modular monolith (`backend/`) with validated env config (`internal/config`), `log/slog` structured logging, `pgxpool` (`internal/database`), `net/http` router, JSON response helpers, request logging & panic recovery middleware, `GET /health`, `GET /ready`, and graceful shutdown
- **Day 2 Transaction Ingestion Pipeline (`internal/ingestion`, `internal/http/handlers/ingestion.go`):**
  - Multipart CSV upload (`POST /api/v1/transactions/import`) and batch retrieval (`GET /api/v1/ingestion/batches/{id}`)
  - File size (`5 MiB`) and record count (`10,000` records) limits with `413 Payload Too Large` enforcement
  - UTF-8 validation, optional UTF-8 BOM handling, and strict header/column parsing via `encoding/csv`
  - Exact decimal-string financial amount parsing to `int64` paise without floating-point arithmetic
  - Deterministic invoice reference normalization (trim, uppercase, strip whitespace/`-`/`_`/`/`) while preserving original references and leading zeros
  - RFC3339 timezone-aware timestamp validation, UTC normalization, and microsecond precision enforcement compatible with PostgreSQL `TIMESTAMPTZ`
  - SHA-256 `file_hash` computation and transactional PostgreSQL file-level idempotency (`200 OK` with `replayed: true`)
  - Repeated source record (`DUPLICATE_SOURCE_RECORD`) and conflicting transaction ID (`TRANSACTION_ID_CONFLICT`) detection, while preserving distinct payment IDs sharing identical business attributes for Day 3 detection
  - Row-level rejection reporting (capped at `100` items with `errors_truncated`) and atomic PostgreSQL batch persistence
  - Synthetic test CSV datasets under `data/samples/` and unit + PostgreSQL integration tests

### Planned Features (Days 3–9)
- **Day 3:** Hash-based exact duplicate detection
- **Day 4:** Levenshtein distance-based fuzzy near-duplicate matching
- **Day 5:** Rule-based anomaly detection and explainable risk scoring (`0–100`)
- **Day 6:** React + TypeScript + Tailwind CSS + Recharts analytics dashboard (`frontend/`)
- **Day 7:** Manual exception review workflow, audit trail logging, and downloadable reports
- **Day 8:** Synthetic dataset evaluation, integration testing, and performance benchmarking
- **Day 9:** CI/CD (GitHub Actions), container polish, and final documentation

---

## Technology Stack

- **Backend:** Go (`go1.27.1`), standard library (`net/http`, `encoding/csv`, `crypto/sha256`, `encoding/hex`, `log/slog`, `testing`, `net/http/httptest`)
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
Go REST API (net/http) [Days 1–2]
       |
       v
Application Services
       |
       +-- Transaction Ingestion Module [Day 2]
       +-- Detection Engine (Days 3–5)
       |      +-- Exact Duplicate Detection
       |      +-- Fuzzy Matching
       |      +-- Rule-Based Anomaly Detection
       +-- Risk Scoring Module (Day 5)
       +-- Review and Audit Module (Day 7)
       |
       v
PostgreSQL 16 (pgxpool) [Days 1–2]
```

See [docs/architecture.md](docs/architecture.md), [docs/low-level-design.md](docs/low-level-design.md), and [docs/database-design.md](docs/database-design.md) for details.

---

## CSV Input Contract (Day 2)

### Required Header (Exact Names & Column Order)

```csv
external_transaction_id,vendor_id,vendor_name,invoice_reference,amount,currency,transaction_timestamp
```

### Example Input Records

```csv
external_transaction_id,vendor_id,vendor_name,invoice_reference,amount,currency,transaction_timestamp
TXN001,V001,"Alpha Supplies, Pvt. Ltd.",INV101,5000.00,INR,2026-12-01T10:30:00Z
TXN002,V002,Beta Technologies,INV202,1250.75,INR,2026-12-01T11:00:00+05:30
TXN003,V001,"Alpha Supplies, Pvt. Ltd.",INV-101,5000.00,INR,2026-12-01T12:00:00Z
```

### Field Specification

| Field | Meaning | Validation & Normalization Rules |
|---|---|---|
| `external_transaction_id` | Stable source payment identifier | Required, trimmed, max 128 chars, control chars rejected |
| `vendor_id` | Stable vendor identifier | Required, trimmed, max 64 chars, control chars rejected |
| `vendor_name` | Human-readable vendor name | Required, trimmed, max 255 chars, unsupported control chars rejected (quoted commas/newlines supported) |
| `invoice_reference` | Original invoice identifier | Required, trimmed, max 128 chars; original preserved + normalized copy generated |
| `amount` | Payment amount in rupees | Required positive decimal (`> 0`), max 2 decimal places, exact conversion to `int64` paise (no floats) |
| `currency` | Currency code | Trimmed, uppercased; **`INR` only** |
| `transaction_timestamp` | RFC3339 timestamp with timezone | Required timezone (`Z` or `±HH:MM`), normalized to UTC, max microsecond precision |

### Upload Limits & File-Level Rules

- **Multipart Field Name:** `file` (`Content-Type: multipart/form-data`)
- **Maximum CSV File Size:** `5 MiB` (`5,242,880` bytes; request body bounded with separate `256 KiB` multipart overhead)
- **Maximum Data Records per Upload:** `10,000` records (excluding header)
- **UTF-8 & BOM:** Input must be valid UTF-8; an optional UTF-8 BOM (`0xEF 0xBB 0xBF`) at offset 0 is stripped automatically.
- **Logical Record Numbers:** Header occupies `record_number = 1`; the first data row is `record_number = 2`.
- **File-Level Rejection:** Empty files, header-only files, invalid UTF-8, incorrect headers, missing/extra columns, and malformed CSV quotes are rejected at the request level (`400`) without persisting a partial batch. Oversized uploads or `> 10,000` records return `413`.

---

## Financial Normalization, Idempotency & Conflict Rules

### Financial Amount Representation (`int64` Paise)
All rupee amounts are parsed strictly as decimal strings into `int64` paise (`1 INR = 100 paise`) using overflow-safe integer arithmetic (`"100"` -> `10000`, `"100.5"` -> `10050`, `"1250.75"` -> `125075`). Floating-point types (`float32`/`float64`) are never used. Zero, negative values, `> 2` decimal places, commas, scientific notation, `NaN`, `Inf`, and `int64` overflows are rejected.

### Invoice Reference Normalization
`NormalizeInvoiceReference` trims surrounding whitespace, converts to uppercase, and strips whitespace plus `-`, `_`, and `/` while preserving leading zeros and digits (`"inv_0042"` -> `"INV0042"`, `"INV-101"` -> `"INV101"`). Both original and normalized forms are persisted separately. Different original formats can share the same normalized value; normalization identifies matching candidates rather than proving invoice identity alone.

### File-Level Idempotency (SHA-256)
PayGuard hashes the exact uploaded CSV bytes using SHA-256 (`ingestion_batches.file_hash`, `UNIQUE`). Re-uploading the identical bytes (even under a different filename) returns HTTP `200 OK` with `"replayed": true` and the persisted batch statistics without creating a new batch or reinserting transactions. Replayed responses do not reconstruct historical row-level error arrays.

### Repeated Source Records vs. Conflicts vs. Duplicate Payments
- **Repeated Source Record (`DUPLICATE_SOURCE_RECORD`):** Same `external_transaction_id` with matching `(vendor_id, normalized_invoice_reference, amount_minor, currency, UTC transaction_timestamp)`—rejected without overwriting or duplicating the stored row.
- **Transaction ID Conflict (`TRANSACTION_ID_CONFLICT`):** Same `external_transaction_id` with differing financial attributes—rejected as a data integrity conflict without overwriting the original record.
- **Distinct Payment IDs, Same Business Attributes:** Two separate `external_transaction_id` rows sharing vendor, normalized invoice, amount, and currency are **both accepted** into `transactions` so Day 3 detection can flag potential duplicate business payments.
- **MVP Batch Counting Policy:** `total_rows = accepted_rows + rejected_rows`, where `rejected_rows` counts field validation errors, repeated source records, and conflicting identifiers together (distinguished via `errors[].code`).

---

## REST API Endpoints (Days 1–2)

### 1. Health & Readiness (Day 1)
- `GET /health` -> `200`: `{"status":"ok","service":"payguard"}`
- `GET /ready` -> `200` (`{"status":"ready","database":"connected"}`) or `503` (`{"status":"not_ready","database":"unavailable"}`)

### 2. Import CSV Transactions (Day 2)
`POST /api/v1/transactions/import` (`Content-Type: multipart/form-data`, form field `file`)

**Fresh Upload Response (`201 Created`):**
```json
{
  "batch_id": 3,
  "status": "completed",
  "replayed": false,
  "total_rows": 9,
  "accepted_rows": 2,
  "rejected_rows": 7,
  "errors": [
    {
      "record_number": 4,
      "field": "amount",
      "code": "INVALID_AMOUNT",
      "message": "Payment amount must be positive"
    }
  ],
  "errors_truncated": false
}
```

**Replayed Identical File Response (`200 OK`):**
```json
{
  "batch_id": 1,
  "status": "completed",
  "replayed": true,
  "total_rows": 5,
  "accepted_rows": 5,
  "rejected_rows": 0
}
```

### 3. Get Ingestion Batch Summary (Day 2)
`GET /api/v1/ingestion/batches/{id}`

**Response (`200 OK`):**
```json
{
  "batch_id": 1,
  "original_filename": "valid_transactions.csv",
  "file_hash": "de52582c19948d1c9a03adcdc1d9ce4c85bcee3c56e3c21f13ae0e7ea173ffa5",
  "status": "completed",
  "total_rows": 5,
  "accepted_rows": 5,
  "rejected_rows": 0,
  "created_at": "2026-12-14T21:18:21.68496+05:30",
  "completed_at": "2026-12-14T21:18:21.68496+05:30"
}
```
Returns `400` for non-positive/non-integer IDs and `404` when the batch does not exist.

---

## Synthetic Sample Datasets (`data/samples/`)

| File | Purpose | Expected Ingestion Result |
|---|---|---|
| [valid_transactions.csv](data/samples/valid_transactions.csv) | 5 valid INR records including quoted vendor names with commas and leading-zero invoices | `total_rows: 5`, `accepted_rows: 5`, `rejected_rows: 0` |
| [mixed_transactions.csv](data/samples/mixed_transactions.csv) | Mix of valid rows, zero amount, `USD` currency, timezone-less timestamp, empty `vendor_id`, intra-file duplicate (`TXN-MIX-001`), conflicting ID (`TXN-MIX-002`), and 3-decimal amount | `total_rows: 9`, `accepted_rows: 2`, `rejected_rows: 7` |
| [duplicate_payment_candidates.csv](data/samples/duplicate_payment_candidates.csv) | Distinct `TXN-DUP-*` IDs with identical `(vendor_id, normalized_invoice_reference, amount_minor, currency)` for Day 3 detection | `total_rows: 4`, `accepted_rows: 4`, `rejected_rows: 0` |
| [normalization_cases.csv](data/samples/normalization_cases.csv) | Invoice formatting variants (`INV101`, `INV-101`, `inv_101`, `INV 101`, `INV/0042`) | `total_rows: 5`, `accepted_rows: 5`, `rejected_rows: 0` |
| [malformed_transactions.csv](data/samples/malformed_transactions.csv) | Unclosed CSV quote and extra column | HTTP `400` (`MALFORMED_CSV`), zero rows persisted |

---

## Prerequisites & Local Setup (Windows PowerShell)

- **Go:** `1.22+` (verified with `go1.27.1 windows/amd64`)
- **Docker Desktop** (for local PostgreSQL 16)
- **Git**

### 1. Configure Environment & Start PostgreSQL
Copy `.env.example` to `.env` if not already present (preserve your local `.env`, e.g., `APP_PORT=18080` on Windows if port `8080` is unavailable):

```powershell
Copy-Item .env.example .env
docker compose up -d
```

Load `.env` variables into your current PowerShell session:

```powershell
Get-Content .env | ForEach-Object {
    if ($_ -match '^\s*([^#][^=]+)=(.*)$') {
        Set-Item -Path "Env:$($matches[1].Trim())" -Value $matches[2].Trim()
    }
}
```

### 2. Apply Migrations (Fresh Database Only)

```powershell
Get-Content backend/migrations/000001_initial_schema.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard -v ON_ERROR_STOP=1
Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard -v ON_ERROR_STOP=1
```

### 3. Run the Backend & Upload CSVs with `curl.exe`

```powershell
cd backend
go run ./cmd/server
```

In a second PowerShell window (replace `18080` with your configured `APP_PORT`):

```powershell
curl.exe "http://127.0.0.1:18080/health"
curl.exe "http://127.0.0.1:18080/ready"
curl.exe -X POST "http://127.0.0.1:18080/api/v1/transactions/import" -F "file=@data/samples/valid_transactions.csv"
curl.exe "http://127.0.0.1:18080/api/v1/ingestion/batches/1"
```

### 4. Run Automated Tests & Checks

```powershell
cd backend
go fmt ./...
go vet ./...
go test -count=1 -v ./...
go test -count=1 -cover ./...
go test -race -count=1 ./...
go build ./...
```

To run the PostgreSQL integration tests against an isolated disposable database (never against the persistent development database):

```powershell
$env:PAYGUARD_TEST_DATABASE_URL="postgres://payguard:local_dev_password@127.0.0.1:5433/payguard_test?sslmode=disable"
go test -count=1 -v ./internal/ingestion -run TestPostgresIntegration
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
- [Day 2 Learning & Interview Notes](docs/day-02-learning-notes.md)

---

## Known Limitations

- **Not production-ready:** Authentication, authorization (RBAC), rate limiting, and TLS termination are not implemented yet and **must** be added before exposing real financial data.
- **INR only:** Only `INR` is accepted, stored in integer paise (`BIGINT`).
- **Synchronous bounded ingestion:** Uploads are processed in memory up to `5 MiB` / `10,000` rows per request using individual transactional `INSERT` statements; multi-million-row bulk imports are out of MVP scope.
- **Incomplete batch rollback:** Unexpected DB/application errors roll back the entire ingestion transaction so failed batches are retryable and incomplete batches are not persisted.
- **Replay statistics only:** Replayed uploads (`replayed: true`) return persisted batch counts without historical row-level error arrays.
- **Detection deferred:** Exact duplicate detection, fuzzy matching, anomaly rules, and alert generation are not implemented until Days 3–5.

## Disclaimer

PayGuard is an **educational FinTech project** using synthetic financial data. It does not process real money, connect to real bank accounts, or provide certified financial/regulatory compliance.

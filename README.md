# PayGuard

**Duplicate Payment & Transaction Anomaly Detection System**

PayGuard is an educational FinTech platform designed to help organizations identify potentially duplicate payments, near-duplicate invoices, and suspicious financial transaction patterns using explainable algorithms and an auditable manual review workflow.

---

## Problem Statement & Real-World Relevance

Organizations processing large volumes of vendor payments frequently experience operational leakage due to duplicate invoice submissions, minor formatting discrepancies in invoice references, accidental repeat submissions, and unusual payment amounts. Detecting these issues manually in spreadsheets after settlement is slow, error-prone, and hard to audit.

PayGuard addresses this by ingesting vendor payment records, normalizing monetary amounts (in INR paise) and invoice references, running deterministic detection checks, assigning explainable risk scores, and maintaining an auditable exception review workflow.

---

## Current Implementation Status (Day 8)

PayGuard is being built incrementally over a 9-day roadmap. **Days 1 through 8 are implemented.** CI/CD (GitHub Actions), container polish, and final wrap-up remain planned for **Day 9**.

### Implemented (Days 1–8)
- **Day 1 Foundation:**
  - Financial domain fundamentals, requirements, HLD, LLD, database design, engineering decision log, and Day 1 interview learning notes under `docs/`
  - Versioned PostgreSQL 16 schema migrations (`000001_initial_schema.*` and `000002_alert_deduplication_and_rules.*`) and `docker-compose.yml`
  - Go (`go1.27.1`) modular monolith (`backend/`) with validated env config (`internal/config`), `log/slog` structured logging, `pgxpool` (`internal/database`), `net/http` router, JSON response helpers, request logging & panic recovery middleware, `GET /health`, `GET /ready`, and graceful shutdown
- **Day 2 Transaction Ingestion Pipeline (`internal/ingestion`, `internal/http/handlers/ingestion.go`):**
  - Multipart CSV upload (`POST /api/v1/transactions/import`) and batch retrieval (`GET /api/v1/ingestion/batches/{id}`)
  - File size (`5 MiB`) and record count (`10,000` records) limits, UTF-8/BOM parsing (`encoding/csv`), exact `int64` paise parsing, invoice normalization, SHA-256 `file_hash` idempotency, and conflict classification (`DUPLICATE_SOURCE_RECORD`, `TRANSACTION_ID_CONFLICT`)
- **Day 3 Exact Duplicate Payment Detection Engine (`internal/detection/exact.go`, `internal/http/handlers/detection.go`):**
  - Composite matching key (`DuplicateKey`: `VendorID`, `NormalizedInvoiceReference`, `Currency`, `AmountMinor`) grouped via Go HashMap (`map[DuplicateKey][]TransactionSnapshot`) across all committed batches
  - Canonical unordered pair generation (`FirstTransactionID < SecondTransactionID`) with self-pair prevention and deterministic sorting
  - Candidate explosion protection (`MaxTransactionsPerRun = 10,000`, `MaxCandidatePairsPerRun = 10,000`, overflow-safe `CountGroupPairs`, HTTP `422` rejection without partial persistence)
  - Explainable `exact_duplicate` alerts (`status = 'pending'`, centralized Day 5 weighted scoring, structured `detection_details` JSONB)
  - Transactional PostgreSQL persistence with `INSERT ... ON CONFLICT ... DO NOTHING` targeting `uq_alerts_pair_type`, guaranteeing idempotency across reruns and concurrent requests while preserving reviewed (`confirmed`/`dismissed`) alert states
  - REST endpoints: `POST /api/v1/detection/exact` and bounded `GET /api/v1/alerts` (`limit`, `offset`, `alert_type`)
- **Day 4 Fuzzy Near-Duplicate Payment Detection Engine (`internal/detection/levenshtein.go`, `internal/detection/fuzzy.go`):**
  - Pure Unicode (`[]rune`) Levenshtein edit distance (`LevenshteinDistance`) using space-optimized rolling-row Dynamic Programming (`O(min(m, n))` DP working space plus `O(m + n)` rune slice storage)
  - Normalized similarity (`1 - distance / max(lenA, lenB)`) with exact integer threshold evaluation (`100 * (maxLen - dist) >= 80 * maxLen`)
  - Financially comparable candidate grouping (`FuzzyGroupKey`: `VendorID`, `Currency`, `AmountMinor`, excluding invoice reference), deterministic sorting by `(TransactionTimestamp, ID)`, and inclusive `30 * 24h` elapsed time-window filtering with early loop termination
  - Exact normalized invoice match exclusion (without querying `alerts`), minimum 5-code-point invoice length check, and safe `|lenA - lenB|` pre-filtering before DP
  - Workload budgets (`MaxTransactionsPerRun = 10,000`, `MaxFuzzyComparisonsPerRun = 50,000`, `MaxFuzzyDPCellsPerRun = 20,000,000`, `MaxCandidatePairsPerRun = 10,000`, HTTP `422` rejection with zero partial persistence)
  - Explainable `near_duplicate` alerts (`status = 'pending'`, centralized Day 5 weighted scoring, structured `detection_details` JSONB) reusing shared `PersistDuplicateAlerts` and `GET /api/v1/alerts?alert_type=near_duplicate`
  - REST endpoint: `POST /api/v1/detection/fuzzy`
- **Day 5 Rule-Based Anomaly Detection & Configurable Risk Scoring (`internal/detection/anomaly.go`, `internal/detection/risk.go`, `internal/config/config.go`):**
  - Vendor history grouping (`VendorHistoryKey`: `VendorID`, `Currency`) across differing amounts and invoice references, sorted deterministically by `(TransactionTimestamp, ID)` with strictly causal preceding-only baselines (zero future-data leakage)
  - **Rule 1 (`HIGH_PAYMENT_FREQUENCY`):** Two-pointer sliding window flagging the 3rd+ distinct payment to the same vendor and currency within an inclusive `24`-hour elapsed window
  - **Rule 2 (`UNUSUAL_PAYMENT_AMOUNT`):** Bounded recent-history baseline (`5..20` most recent preceding payments within an inclusive `90`-day lookback) using lower median (`amounts[(n-1)/2]`), minimum eligible amount `INR 10,000` (`1,000,000` paise), and overflow-safe integer quotient check `currentAmountMinor / medianAmountMinor >= 3`
  - **Centralized Configurable Risk Scoring (`risk_policy_v1`):** Startup-validated environment weights (`RISK_*` in `0..100`), pure scoring across `exact_duplicate`, `near_duplicate`, `HIGH_PAYMENT_FREQUENCY`, and `UNUSUAL_PAYMENT_AMOUNT`, `0–100` score clamping, four-tier severity (`low`, `medium`, `high`, `critical`), explainable `risk_assessment` factor breakdown, and immutable historical alert preservation (pre-Day 5 scores remain untouched)
  - Atomic rule-level persistence (`PersistAnomalyAlerts` targeting `uq_alerts_rule_single` with `related_transaction_id = NULL`) allowing multiple distinct `rule_code` findings on the same transaction
  - REST endpoint: `POST /api/v1/detection/anomalies` and `GET /api/v1/alerts?alert_type=rule_anomaly`
- **Day 6 Frontend Dashboard & Read APIs (`frontend/`, `internal/http/handlers/`):**
  - Read and aggregation endpoints: `GET /api/v1/dashboard/summary`, `GET /api/v1/transactions` (with server-side pagination, search, and precision-safe decimal string `amount_minor`), `GET /api/v1/ingestion/batches`, extended `GET /api/v1/alerts` (`severity`, `status`, `search`, `total`), and `GET /api/v1/alerts/{id}`
  - React + TypeScript + Vite + Tailwind CSS + Recharts financial monitoring dashboard (`frontend/`) with Overview, Transactions (CSV drag-and-drop import, outcome & rejected row viewer, searchable table), Detection Center (sequential execution of Exact, Fuzzy, and Anomaly engines), and Alerts (filterable queue + read-only explainable evidence & `risk_assessment` dialog)
  - Vite development proxy (`/api`, `/health`, `/ready` -> `VITE_API_PROXY_TARGET`, default `http://127.0.0.1:18080`)
- **Day 7 Alert Review, Transactional Audit Logging & CSV Reporting (`internal/detection/review.go`, `frontend/src/pages/AuditTrailPage.tsx`):**
  - Terminal manual review workflow (`pending` -> `confirmed` or `dismissed`) with mandatory trimmed justification note (`1..500` Unicode runes) via `POST /api/v1/alerts/{id}/review`
  - Atomic PostgreSQL `READ COMMITTED` transaction locking the alert row with `SELECT ... FOR UPDATE`, updating `alerts.status`/`updated_at`, and appending an `audit_logs` record using simulated actor `local-reviewer`
  - Safe idempotent replay (`replayed: true` preserving original timestamp without duplicate audit entries) and strict `409 REVIEW_CONFLICT` protection under concurrent or conflicting requests
  - Read-only paginated audit trail (`GET /api/v1/audit-logs`), extended dashboard review counts (`pending_alerts`, `confirmed_alerts`, `dismissed_alerts`), and formula-injection-safe filtered CSV export (`GET /api/v1/reports/alerts.csv`, capped at `10,000` rows)
  - Frontend review confirmation workflow in `AlertDetailsDialog`, filtered **Export CSV** action on `AlertsPage`, review breakdown on `OverviewPage`, and dedicated `AuditTrailPage` (`/audit-logs`)
- **Day 8 Testing, Benchmarking & Optimization (`backend/cmd/generate-dataset/`, `docs/performance.md`):**
  - Deterministic synthetic dataset CLI (`go run ./cmd/generate-dataset -count 1000 -seed 42 -scenario mixed -out ../data/generated/mixed_1000.csv`) supporting `ordinary`, `exact`, `fuzzy`, `frequency`, `unusual_amount`, `mixed`, and `concentrated` workloads
  - Go detection algorithm benchmarks (`BenchmarkDetectExactDuplicates`, `BenchmarkLevenshteinDistance`, `BenchmarkDetectFuzzyDuplicates`, `BenchmarkDetectAnomalies`), reusable rolling-row DP scratch buffers + ASCII fast-path in fuzzy matching, edge-case coverage, and isolated PostgreSQL end-to-end + `EXPLAIN (ANALYZE, BUFFERS)` verification
  - Route-based `React.lazy` + `Suspense` code splitting in `frontend/src/App.tsx` reducing initial entry JS from `716.48 kB` (`197.66 kB` gzip) to `191.21 kB` (`61.93 kB` gzip)

### Planned Features (Day 9)
- **Day 9:** CI/CD (GitHub Actions), container polish, and final documentation

---

## Technology Stack

- **Backend:** Go (`go1.27.1`), standard library (`net/http`, `encoding/csv`, `crypto/sha256`, `encoding/hex`, `log/slog`, `testing`, `net/http/httptest`)
- **Database:** PostgreSQL 16 with `github.com/jackc/pgx/v5` (`pgxpool`)
- **Frontend (Day 6):** React 18, TypeScript, Vite 6, Tailwind CSS v4, React Router v6, Recharts, Lucide React, Native Fetch API, Vitest + React Testing Library
- **Architecture:** Modular Monolith (REST / JSON)
- **Local Infrastructure:** Docker & Docker Compose
- **CI/CD (Planned):** GitHub Actions

---

## High-Level Architecture

```text
React Dashboard (`frontend/`, Day 6)
       |
       v
Go REST API (net/http) [Days 1–6]
       |
       v
Application Services
       |
       +-- Transaction Ingestion Module [Day 2]
       +-- Detection Engine (Days 3–5)
       |      +-- Exact Duplicate Detection [Day 3]
       |      +-- Fuzzy Matching (Levenshtein) [Day 4]
       |      +-- Rule-Based Anomaly Detection [Day 5]
       +-- Risk Scoring Module [Day 5]
       +-- Review and Audit Module (Day 7)
       |
       v
PostgreSQL 16 (pgxpool) [Days 1–5]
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

## Exact Duplicate Payment Detection Engine (Day 3)

### Definition & Composite Matching Key
Two persisted transactions are flagged as an exact duplicate candidate pair when they have **distinct internal `id`s** (and distinct `external_transaction_id`s) and identical values for:
- `vendor_id`
- `normalized_invoice_reference` (pre-normalized during Day 2 ingestion)
- `currency` (`INR`)
- `amount_minor` (`BIGINT` integer paise)

`id`, `external_transaction_id`, `ingestion_batch_id`, `vendor_name`, raw `invoice_reference`, and `transaction_timestamp` are intentionally excluded so duplicates imported across separate CSV batches or with differing invoice formatting still group together.

### Algorithm, Pair Generation & Safety Limits
- **HashMap Grouping (`internal/detection/exact.go`):** Transactions are grouped into `map[DuplicateKey][]TransactionSnapshot` using a comparable Go struct (avoiding delimiter-concatenation bugs).
- **Unordered Candidate Pairs:** Groups with `< 2` rows are skipped. A matching group of size $k$ produces $k(k-1)/2$ canonical pairs (`FirstTransactionID < SecondTransactionID`), sorted deterministically by `(FirstTransactionID, SecondTransactionID)` with self-pairs prevented.
- **Safety Limits:** Bounded to `10,000` scanned transactions (`DETECTION_TRANSACTION_LIMIT_EXCEEDED`, HTTP `422`) and `10,000` candidate pairs (`DETECTION_PAIR_LIMIT_EXCEEDED`, HTTP `422`), verified before partial persistence.
- **Provisional Risk Score Policy:** Day 3 exact duplicate alerts receive baseline constants `risk_score = 80`, `severity = "high"`, `status = "pending"`, and `rule_code = NULL`. These are provisional placeholders—**not** fraud probabilities—and exact matches represent *potential duplicate payments* requiring manual review, not confirmed fraud.
- **Idempotency & Concurrency:** Alerts are written in a single `READ COMMITTED` transaction via `INSERT ... ON CONFLICT ... DO NOTHING` targeting PostgreSQL's `uq_alerts_pair_type` partial unique index (`LEAST`/`GREATEST`), preventing duplicate or reversed-order alerts and preserving existing `confirmed`/`dismissed` review statuses.

---

## Fuzzy Duplicate Payment Detection Engine (Day 4)

### Matching Policy & Exact Match Exclusion
Two distinct persisted transactions qualify as a `near_duplicate` candidate only when **all** of the following hold:
1. Internal `id`s differ and `external_transaction_id`s represent distinct payment records.
2. `vendor_id`, `currency`, and exact integer `amount_minor` match (`FuzzyGroupKey`).
3. Both `normalized_invoice_reference` values contain at least `5` Unicode code points and are **not identical** (identical normalized invoices are excluded before DP and belong to Day 3 exact matching).
4. Absolute timestamp difference is within the inclusive `30`-day elapsed window (`30 * 24 hours`).
5. Standard Levenshtein edit distance is `1` or `2`, and normalized similarity `1 - distance / max(lenA, lenB)` is at least `80%` (checked via exact integer cross-multiplication `100 * (maxLen - dist) >= 80 * maxLen`).

These thresholds are conservative initial MVP heuristics, not empirically validated financial risk standards. Near-duplicate alerts carry provisional `risk_score = 60`, `severity = "medium"`, and `status = "pending"`—they signal potential invoice typos or repeat submissions requiring manual review, not confirmed fraud.

### Space-Optimized Levenshtein DP & Workload Protections
- **Algorithm (`internal/detection/levenshtein.go`):** Computes standard Levenshtein distance (insertion, deletion, substitution; cost `1` each; transposition like `AB` -> `BA` has distance `2`) over `[]rune` Unicode code points using two rolling DP rows sized to `min(m, n) + 1` (`O(min(m, n))` DP working space plus `O(m + n)` rune slice conversion).
- **Candidate Grouping & Time-Window Filtering (`internal/detection/fuzzy.go`):** Groups rows into `map[FuzzyGroupKey][]TransactionSnapshot` (omitting `normalized_invoice_reference` so typo variants bucket together), sorts each group by `(TransactionTimestamp, ID)`, terminates inner window loops early once `b.TransactionTimestamp > a.TransactionTimestamp + 30 days`, and applies safe `|lenA - lenB| <= 2` pre-filters before running DP.
- **Workload Limits (HTTP `422` with zero partial persistence):**
  - `MaxTransactionsPerRun = 10,000` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED`)
  - `MaxFuzzyComparisonsPerRun = 50,000` (`FUZZY_COMPARISON_LIMIT_EXCEEDED`, counting all examined in-window pairs including pre-filtered rejections)
  - `MaxFuzzyDPCellsPerRun = 20,000,000` (`FUZZY_COMPUTATION_LIMIT_EXCEEDED`, cumulative `lenA * lenB` budget)
  - `MaxCandidatePairsPerRun = 10,000` (`DETECTION_PAIR_LIMIT_EXCEEDED`)

---

## Rule-Based Anomaly Detection & Risk Scoring Engine (Day 5)

### Vendor History Grouping & Ordering
`DetectAnomalies` (`internal/detection/anomaly.go`) groups committed transactions by `VendorHistoryKey{VendorID, Currency}` (intentionally omitting amount and invoice reference so disparate payments to the same vendor are analyzed together), then sorts each group deterministically by `(TransactionTimestamp ASC, ID ASC)`. Only strictly preceding elements (`index < right`) form a transaction's historical baseline—preventing future-data leakage.

### Rule 1: `HIGH_PAYMENT_FREQUENCY`
- **Condition:** Flags a transaction when it is the **3rd or subsequent** distinct persisted payment to the same `(VendorID, Currency)` within an inclusive rolling `24`-hour elapsed window (`[T - 24h, T]`).
- **Algorithm:** Monotonic two-pointer sliding window (`freqLeft`, `right`) over timestamp-sorted vendor buckets (`O(N)` scanning after sorting, `O(1)` extra window state).

### Rule 2: `UNUSUAL_PAYMENT_AMOUNT`
- **Condition:** Flags a transaction when:
  1. `amount_minor >= 1,000,000` (INR `10,000`),
  2. At least `5` preceding payments exist within an inclusive `90`-day elapsed lookback window (`[T - 90*24h, T)`), using at most the `20` most recent eligible observations, and
  3. `currentAmountMinor / historicalMedianMinor >= 3` (overflow-safe integer quotient against the **lower median** `sorted[(len-1)/2]`, excluding the current transaction).

### Centralized Configurable Risk Scoring (`risk_policy_v1`)
`internal/detection/risk.go` scores all newly generated alerts (`exact_duplicate`, `near_duplicate`, `HIGH_PAYMENT_FREQUENCY`, `UNUSUAL_PAYMENT_AMOUNT`) using immutable startup-validated environment weights (`RISK_*` in `0..100`), clamps `final_score = min(100, raw_score)`, maps severity (`0–39: low`, `40–69: medium`, `70–89: high`, `90–100: critical`), and records a structured `risk_assessment` factor breakdown inside `detection_details`. Pre-existing Day 3/4 alerts retain their original scores, evidence, statuses, and `updated_at` timestamps (`ON CONFLICT DO NOTHING`—no bulk rescoring).

---

## REST API Endpoints (Days 1–7)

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

### 4. Trigger Exact Duplicate Detection (Day 3)
`POST /api/v1/detection/exact` (no request body required)

**First Run Response (`200 OK`):**
```json
{
  "status": "completed",
  "transactions_scanned": 11,
  "duplicate_groups": 2,
  "candidate_pairs": 2,
  "alerts_created": 2,
  "alerts_already_existing": 0
}
```

**Repeated Run Response (`200 OK`):**
```json
{
  "status": "completed",
  "transactions_scanned": 11,
  "duplicate_groups": 2,
  "candidate_pairs": 2,
  "alerts_created": 0,
  "alerts_already_existing": 2
}
```
Returns `422` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED` or `DETECTION_PAIR_LIMIT_EXCEEDED`) if safety limits are exceeded, or `500` on unexpected internal errors.

### 5. Trigger Fuzzy Duplicate Detection (Day 4)
`POST /api/v1/detection/fuzzy` (no request body required)

**First Run Response (`200 OK`, illustrative after importing `fuzzy_duplicate_candidates.csv` on top of Day 3 data):**
```json
{
  "status": "completed",
  "transactions_scanned": 23,
  "candidate_groups": 6,
  "candidate_pairs_examined": 5,
  "exact_matches_skipped": 2,
  "similarity_comparisons": 3,
  "near_duplicate_pairs": 2,
  "alerts_created": 2,
  "alerts_already_existing": 0
}
```
Returns `422` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED`, `FUZZY_COMPARISON_LIMIT_EXCEEDED`, `FUZZY_COMPUTATION_LIMIT_EXCEEDED`, or `DETECTION_PAIR_LIMIT_EXCEEDED`) if workload limits are exceeded, or `500` on unexpected internal errors.

### 6. Trigger Rule-Based Anomaly Detection (Day 5)
`POST /api/v1/detection/anomalies` (no request body required)

**First Run Response (`200 OK`, illustrative after importing `anomaly_detection_scenarios.csv`):**
```json
{
  "status": "completed",
  "transactions_scanned": 28,
  "vendor_groups": 13,
  "rules_evaluated": 2,
  "high_payment_frequency_candidates": 1,
  "unusual_payment_amount_candidates": 1,
  "anomaly_candidates": 2,
  "alerts_created": 2,
  "alerts_already_existing": 0
}
```
Returns `422` (`DETECTION_TRANSACTION_LIMIT_EXCEEDED` or `ANOMALY_CANDIDATE_LIMIT_EXCEEDED`) if workload limits are exceeded, or `500` on unexpected internal errors.

### 7. List Alerts (Days 3–5)
`GET /api/v1/alerts?limit=20&offset=0` (optional `alert_type`: `exact_duplicate`, `near_duplicate`, or `rule_anomaly`)

**Exact Duplicate Example (`alert_type=exact_duplicate`):**
```json
{
  "alerts": [
    {
      "id": 1,
      "alert_type": "exact_duplicate",
      "transaction_id": 8,
      "related_transaction_id": 9,
      "external_transaction_id": "TXN-DUP-001",
      "related_external_transaction_id": "TXN-DUP-002",
      "risk_score": 80,
      "severity": "high",
      "status": "pending",
      "reason": "Potential duplicate payment: both transactions share the same vendor, normalized invoice reference, currency, and payment amount.",
      "detection_details": {
        "algorithm": "hashmap_exact_match",
        "amount_minor": 2500000,
        "currency": "INR",
        "matched_fields": [
          "vendor_id",
          "normalized_invoice_reference",
          "currency",
          "amount_minor"
        ],
        "normalized_invoice_reference": "INV8801",
        "vendor_id": "VND-301"
      },
      "created_at": "2026-12-15T05:27:13.448183Z",
      "updated_at": "2026-12-15T05:27:13.448183Z"
    }
  ],
  "limit": 20,
  "offset": 0
}
```

**Near-Duplicate Example (`alert_type=near_duplicate`):**
```json
{
  "alerts": [
    {
      "id": 3,
      "alert_type": "near_duplicate",
      "transaction_id": 12,
      "related_transaction_id": 13,
      "external_transaction_id": "TXN-FUZ-001",
      "related_external_transaction_id": "TXN-FUZ-002",
      "risk_score": 60,
      "severity": "medium",
      "status": "pending",
      "reason": "Potential near-duplicate payment: matching vendor, currency, and amount with similar invoice references within the configured transaction time window.",
      "detection_details": {
        "algorithm": "levenshtein_fuzzy_match",
        "vendor_id": "VND-FUZ-001",
        "currency": "INR",
        "amount_minor": 500000,
        "normalized_invoice_reference_a": "INV1001",
        "normalized_invoice_reference_b": "INV1007",
        "edit_distance": 1,
        "similarity_percent": 85.71,
        "similarity_threshold_percent": 80,
        "max_edit_distance": 2,
        "time_difference_seconds": 86400,
        "max_time_window_days": 30,
        "minimum_invoice_length": 5
      },
      "created_at": "2026-12-16T13:00:00Z",
      "updated_at": "2026-12-16T13:00:00Z"
    }
  ],
  "limit": 20,
  "offset": 0
}
```
Returns `400` (`INVALID_LIMIT`, `INVALID_OFFSET`, `INVALID_ALERT_TYPE`, `INVALID_SEVERITY`, `INVALID_ALERT_STATUS`, `INVALID_SEARCH`) for invalid query parameters (`limit` must be `1..100`, `offset >= 0`, `search <= 128` characters). Day 6 extends `GET /api/v1/alerts` with optional `severity` (`low`, `medium`, `high`, `critical`), `status` (`pending`, `confirmed`, `dismissed`), `search`, and `total` matching record count.

### 8. Dashboard Summary, Transactions, Batches & Alert Detail (Day 6–7)
- `GET /api/v1/dashboard/summary`: Returns SQL-aggregated totals (`total_transactions`, `total_ingestion_batches`, `total_alerts`, `pending_alerts`, `confirmed_alerts`, `dismissed_alerts`, `high_and_critical_alerts`, `alerts_by_type`, `alerts_by_severity`).
- `GET /api/v1/transactions?limit=20&offset=0&search=`: Returns paginated transactions ordered by `(transaction_timestamp DESC, id DESC)` with `total` matching count. `amount_minor` is serialized as a decimal string (e.g., `"500000"`) to avoid IEEE-754 precision loss in JavaScript clients for values exceeding `Number.MAX_SAFE_INTEGER`.
- `GET /api/v1/ingestion/batches?limit=20&offset=0`: Returns paginated ingestion batches ordered by `(created_at DESC, id DESC)` with `total` count.
- `GET /api/v1/alerts/{id}`: Returns a single persisted alert with transaction references and `detection_details` JSONB (`400` for invalid ID, `404` when missing).

### 9. Manual Alert Review, Audit History & CSV Reporting (Day 7)

#### Alert Lifecycle & State Transitions
- Supported statuses: `pending`, `confirmed`, `dismissed`.
- Allowed transitions: `pending -> confirmed` and `pending -> dismissed` (both are terminal in this MVP; reopening, deletion, and escalation are not supported).
- Reviewing an alert updates only `alerts.status` and `alerts.updated_at`. Original transaction records, `alert_type`, `rule_code`, `risk_score`, `severity`, `detection_details`, and `created_at` remain untouched, and repeated detection runs preserve reviewed alert states.
- **Domain boundary:** A `confirmed` alert records analyst acceptance of a suspicious finding after review; it does not establish legal fraud, initiate a refund, or block a payment.

#### Why PostgreSQL Transactions Are Required for Alert Reviews
Without a database transaction and row-level locking, a crash or write failure between `UPDATE alerts` and `INSERT INTO audit_logs` can leave a finalized alert with no audit history, and concurrent review requests can read `status = 'pending'` simultaneously and overwrite each other or create duplicate audit logs. PayGuard executes every review inside a `READ COMMITTED` PostgreSQL transaction (`BEGIN` -> `SELECT status, updated_at FROM alerts WHERE id = $1 FOR UPDATE` -> state validation -> `UPDATE alerts ... WHERE id = $1 AND status = 'pending'` -> `INSERT INTO audit_logs` -> `COMMIT`). If audit insertion fails, PostgreSQL rolls back the alert status update automatically.

#### Review Alert (`POST /api/v1/alerts/{id}/review`)
- **Request:**
```json
{
  "decision": "confirmed",
  "note": "Invoice references and payment amounts match the supporting records."
}
```
- **Validation:** Positive integer `{id}`, `decision` in `{confirmed, dismissed}`, trimmed non-empty `note` (`1..500` Unicode runes, unsafe control characters rejected), strict JSON (`DisallowUnknownFields`, `16 KiB` body cap).
- **Response (`200 OK`):**
```json
{
  "alert_id": 12,
  "previous_status": "pending",
  "status": "confirmed",
  "actor": "local-reviewer",
  "note": "Invoice references and payment amounts match the supporting records.",
  "reviewed_at": "2026-12-20T10:00:00Z",
  "replayed": false
}
```
- **Idempotency & Concurrency:** Repeating the exact same decision and normalized note against an already-reviewed alert with matching `audit_logs` evidence returns `200` with `"replayed": true` and the original review timestamp without inserting a duplicate audit row. Conflicting decisions, altered notes, or terminal rows lacking matching audit evidence return `409` (`REVIEW_CONFLICT`).

#### Read-Only Audit History (`GET /api/v1/audit-logs`)
- Example: `GET /api/v1/audit-logs?entity_type=alert&entity_id=12&limit=20&offset=0`
- Returns `audit_logs` ordered deterministically by `(created_at DESC, id DESC)` along with `limit`, `offset`, and `total` (empty array `[]` when empty). No `PUT`, `PATCH`, or `DELETE` endpoints exist; `audit_logs` is append-only through the application.

#### Filtered CSV Alert Export (`GET /api/v1/reports/alerts.csv`)
- Supports the same filters as `GET /api/v1/alerts`: `alert_type`, `severity`, `status`, `search`.
- Exports all matching alerts up to `10,000` rows (`EXPORT_ROW_LIMIT_EXCEEDED`, HTTP `422` returned before sending partial CSV if exceeded).
- Uses Go's `encoding/csv` writer (`Content-Type: text/csv; charset=utf-8`, `Content-Disposition: attachment; filename="payguard-alerts-report.csv"`).
- **CSV Formula-Injection Protection:** Textual cells starting with `=`, `+`, `-`, `@`, control characters, or leading whitespace followed by a formula trigger are prefixed with `'` in the exported CSV without modifying stored PostgreSQL values.

---

## Synthetic Sample Datasets (`data/samples/`)

| File | Purpose | Expected Ingestion Result |
|---|---|---|
| [valid_transactions.csv](data/samples/valid_transactions.csv) | 5 valid INR records including quoted vendor names with commas and leading-zero invoices | `total_rows: 5`, `accepted_rows: 5`, `rejected_rows: 0` |
| [mixed_transactions.csv](data/samples/mixed_transactions.csv) | Mix of valid rows, zero amount, `USD` currency, timezone-less timestamp, empty `vendor_id`, intra-file duplicate (`TXN-MIX-001`), conflicting ID (`TXN-MIX-002`), and 3-decimal amount | `total_rows: 9`, `accepted_rows: 2`, `rejected_rows: 7` |
| [duplicate_payment_candidates.csv](data/samples/duplicate_payment_candidates.csv) | Distinct `TXN-DUP-*` IDs with identical `(vendor_id, normalized_invoice_reference, amount_minor, currency)` for Day 3 detection | `total_rows: 4`, `accepted_rows: 4`, `rejected_rows: 0` |
| [normalization_cases.csv](data/samples/normalization_cases.csv) | Invoice formatting variants (`INV101`, `INV-101`, `inv_101`, `INV 101`, `INV/0042`) | `total_rows: 5`, `accepted_rows: 5`, `rejected_rows: 0` |
| [malformed_transactions.csv](data/samples/malformed_transactions.csv) | Unclosed CSV quote and extra column | HTTP `400` (`MALFORMED_CSV`), zero rows persisted |
| [detection_scenarios.csv](data/samples/detection_scenarios.csv) | Different vendors (`VND-501`/`VND-502`), different amounts (`12000`/`12500`), 3-way matching group (`VND-504` -> 3 pairs), and cross-batch seed (`TXN-SCN-008`) | `8` accepted rows; `1` duplicate group (`3` pairs) internally |
| [cross_batch_duplicate.csv](data/samples/cross_batch_duplicate.csv) | Single transaction (`TXN-CB-001`) matching `TXN-SCN-008` in a separate batch | `1` accepted row; `1` cross-batch exact duplicate pair when combined with `detection_scenarios.csv` |
| [fuzzy_duplicate_candidates.csv](data/samples/fuzzy_duplicate_candidates.csv) | 12 synthetic transactions covering substitution (`INV-1001`/`INV-1007`), insertion (`INV-2001`/`INV-20001`), different vendor, different amount, >30-day window, and <80% similarity (`INV-1001`/`INV-1010`) | `12` accepted rows; `2` qualifying `near_duplicate` pairs (`TXN-FUZ-001`/`002` and `TXN-FUZ-003`/`004`) |
| [anomaly_detection_scenarios.csv](data/samples/anomaly_detection_scenarios.csv) | 12 synthetic transactions covering 24h high-frequency burst (`TXN-ANO-001..003`), 90d historical median outlier (`TXN-ANO-004..009`), normal 2-payment vendor (`TXN-ANO-010..011`), and insufficient history (`TXN-ANO-012`) | `12` accepted rows; `2` qualifying `rule_anomaly` alerts (`TXN-ANO-003` at `45`/`medium`, `TXN-ANO-009` at `70`/`high`); `0` duplicate pairs |

---

## Prerequisites & Local Setup (Windows PowerShell)

- **Go:** `1.22+` (verified with `go1.27.1 windows/amd64`)
- **Node.js & npm:** `Node v24+` (`v24.22.2` / `npm 11.19.1` verified)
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
curl.exe -X POST "http://127.0.0.1:18080/api/v1/detection/exact"
curl.exe -X POST "http://127.0.0.1:18080/api/v1/detection/fuzzy"
curl.exe -X POST "http://127.0.0.1:18080/api/v1/detection/anomalies"
curl.exe "http://127.0.0.1:18080/api/v1/alerts?alert_type=rule_anomaly"
curl.exe "http://127.0.0.1:18080/api/v1/alerts?limit=20&offset=0"
curl.exe -X POST "http://127.0.0.1:18080/api/v1/alerts/1/review" -H "Content-Type: application/json" -d "{\"decision\":\"confirmed\",\"note\":\"Verified against vendor ledger.\"}"
curl.exe "http://127.0.0.1:18080/api/v1/audit-logs?entity_type=alert&entity_id=1&limit=20&offset=0"
curl.exe "http://127.0.0.1:18080/api/v1/reports/alerts.csv?status=confirmed" -o alerts-confirmed.csv
```

### 4. Run the Frontend Dashboard (`frontend/`)

1. Install frontend dependencies:
```powershell
cd frontend
npm install
```

2. Configure proxy target if your backend is not on `http://127.0.0.1:18080` (optional — copy `frontend/.env.example` to `frontend/.env.local` and set `VITE_API_PROXY_TARGET`):
```powershell
npm run dev
```

Open `http://127.0.0.1:5173`. Vite proxies `/api`, `/health`, and `/ready` to `VITE_API_PROXY_TARGET` (default `http://127.0.0.1:18080`).

Frontend verification commands:
```powershell
cd frontend
npm run typecheck
npm run lint
npm test
npm run build
```

### 5. Run Automated Backend Tests & Checks

#### Unit Tests (No Database Required)
```powershell
cd backend
go fmt ./...
go vet ./...
go test -count=1 -v ./...
go test -count=1 -cover ./...
go test -race -count=1 ./...
go build ./...
```

#### Isolated PostgreSQL Integration Tests (Parallel-Safe)
PayGuard separates the **persistent development database** (`payguard`, which stores your local API/manual verification data and is never truncated by tests) from **disposable per-package integration test databases**:
- `payguard_ingestion_test` (`PAYGUARD_INGESTION_TEST_DATABASE_URL`) — used exclusively by `internal/ingestion` integration tests.
- `payguard_detection_test` (`PAYGUARD_DETECTION_TEST_DATABASE_URL`) — used exclusively by `internal/detection` integration tests.

**Safety Guard:** Before running any `TRUNCATE`, each integration harness requires its package-specific environment variable (never falling back to `DATABASE_URL`), parses and allowlists the exact expected database name, and re-verifies `SELECT current_database()` from PostgreSQL itself—refusing to execute destructive cleanup against `payguard` or any other non-allowlisted database.

1. Create both isolated test databases and apply existing migrations (`000001` and `000002`):
```powershell
docker exec payguard-postgres psql -U payguard -d postgres -c "CREATE DATABASE payguard_ingestion_test;" -c "CREATE DATABASE payguard_detection_test;"
Get-Content backend/migrations/000001_initial_schema.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_ingestion_test -v ON_ERROR_STOP=1
Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_ingestion_test -v ON_ERROR_STOP=1
Get-Content backend/migrations/000001_initial_schema.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_detection_test -v ON_ERROR_STOP=1
Get-Content backend/migrations/000002_alert_deduplication_and_rules.up.sql -Raw | docker exec -i payguard-postgres psql -U payguard -d payguard_detection_test -v ON_ERROR_STOP=1
```

2. Configure both test-only environment variables (replace `<POSTGRES_PASSWORD>` with your local container password from `.env`) and run the complete test suite and race detector in parallel:
```powershell
cd backend
$env:PAYGUARD_INGESTION_TEST_DATABASE_URL="postgres://payguard:<POSTGRES_PASSWORD>@127.0.0.1:5433/payguard_ingestion_test?sslmode=disable"
$env:PAYGUARD_DETECTION_TEST_DATABASE_URL="postgres://payguard:<POSTGRES_PASSWORD>@127.0.0.1:5433/payguard_detection_test?sslmode=disable"
go test -count=1 -v ./...
go test -count=1 -cover ./...
go test -race -count=1 ./...
```

---

## Documentation Index

- [Domain Fundamentals](docs/domain-fundamentals.md)
- [Requirements & Scope](docs/requirements.md)
- [High-Level Architecture](docs/architecture.md)
- [Low-Level Design](docs/low-level-design.md)
- [PostgreSQL Database Design](docs/database-design.md)
- [Performance & Benchmarks (Day 8)](docs/performance.md)
- [Engineering Decisions Log](docs/engineering-decisions.md)
- [Day 1 Learning & Interview Notes](docs/day-01-learning-notes.md)
- [Day 2 Learning & Interview Notes](docs/day-02-learning-notes.md)
- [Day 3 Learning & Interview Notes](docs/day-03-learning-notes.md)
- [Day 4 Learning & Interview Notes](docs/day-04-learning-notes.md)
- [Day 5 Learning & Interview Notes](docs/day-05-learning-notes.md)

---

## Known Limitations

- **Not production-ready:** Authentication, authorization (RBAC), rate limiting, and TLS termination are not implemented yet and **must** be added before exposing real financial data.
- **INR only:** Only `INR` is accepted, stored in integer paise (`BIGINT`).
- **Synchronous bounded ingestion:** Uploads are processed in memory up to `5 MiB` / `10,000` rows per request using individual transactional `INSERT` statements; multi-million-row bulk imports are out of MVP scope.
- **Incomplete batch rollback:** Unexpected DB/application errors roll back the entire ingestion transaction so failed batches are retryable and incomplete batches are not persisted.
- **Replay statistics only:** Replayed uploads (`replayed: true`) return persisted batch counts without historical row-level error arrays.
- **Heuristic risk scores & potential false positives/negatives:** Risk weights (`risk_policy_v1`) are configurable heuristics for alert prioritization, not calibrated fraud probabilities. Pre-Day 5 alerts retain their original provisional scores (`80`/`high` and `60`/`medium`) without `risk_assessment` metadata unless re-evaluated in a future version. Conservative fuzzy and rule thresholds can miss edge cases (false negatives) while still flagging legitimate recurring bursts or seasonal vendor spikes (false positives). All alerts represent **potential** issues requiring human review, not confirmed fraud.
- **Bounded synchronous detection:** Exact, fuzzy, and anomaly detection scan at most `10,000` transactions per run (`10,000` exact/fuzzy/anomaly candidate limits; fuzzy detection additionally caps comparisons at `50,000` and DP cells at `20,000,000`). Larger cumulative tables will require indexed SQL pre-filtering or asynchronous batched processing.
- **Local reviewer identity limitation:** PayGuard has no user authentication or RBAC in this MVP. All manual alert reviews record a fixed server-side simulated actor (`local-reviewer`) and must not be interpreted as cryptographically verified or authenticated human identities. Audit logs are append-only by application design, not database-level tamper-proof cryptography.
- **CSV export bounds:** `GET /api/v1/reports/alerts.csv` is capped at `10,000` matching records per request (`422 EXPORT_ROW_LIMIT_EXCEEDED` when exceeded).
- **Remaining roadmap:** CI/CD (GitHub Actions) and container polish remain planned for Day 9.

## Disclaimer

PayGuard is an **educational FinTech project** using synthetic financial data. It does not process real money, connect to real bank accounts, or provide certified financial/regulatory compliance.

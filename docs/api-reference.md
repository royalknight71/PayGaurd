# PayGuard — REST API Reference (v1.0.0)

> **Scope & Security Notice:** PayGuard is an educational financial transaction risk monitoring application using **synthetic INR data**. Authentication, authorization (RBAC), rate limiting, and TLS termination are **not** implemented in `v1.0.0`. Do not expose unauthenticated PayGuard APIs publicly.

## Common Conventions

- **Base URL (Local Dev / Docker):** `http://127.0.0.1:18080` (or via frontend reverse proxy at `http://127.0.0.1:5173/api/...`)
- **Monetary Precision:** Amounts are stored and scored as `int64` paise (`1 INR = 100 paise`). In `GET /api/v1/transactions`, `amount_minor` is serialized as a decimal string to preserve full 64-bit integer precision in JavaScript clients.
- **Timestamps:** Persisted and returned in UTC RFC3339 format.
- **Standard Error Envelope:**
  ```json
  {
    "error": {
      "code": "INVALID_LIMIT",
      "message": "Query parameter 'limit' must be an integer between 1 and 100"
    }
  }
  ```
- **Error Sanitization:** Database errors and panic stack traces are logged server-side via `log/slog` and never exposed in HTTP responses (`500 INTERNAL_ERROR`).

---

## 1. Health & Readiness

### `GET /health`
Process liveness probe (does not query PostgreSQL).

**Response (`200 OK`):**
```json
{
  "status": "ok",
  "service": "payguard"
}
```

### `GET /ready`
Database readiness probe with a bounded 2-second `pgxpool.Ping` timeout.

**Response (`200 OK`):**
```json
{
  "status": "ready",
  "database": "connected"
}
```

**Response (`503 Service Unavailable`):**
```json
{
  "status": "not_ready",
  "database": "unavailable"
}
```

---

## 2. CSV Transaction Ingestion & Queries

### `POST /api/v1/transactions/import`
Uploads a UTF-8 CSV file (`multipart/form-data`, field name `file`, max `5 MiB` CSV / `10,000` data rows).

**Required CSV Header (Exact Order):**
`external_transaction_id,vendor_id,vendor_name,invoice_reference,amount,currency,transaction_timestamp`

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

**Byte-Identical Replay Response (`200 OK`):**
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

**File-Level Rejection Codes:**
- `400`: `MISSING_FILE`, `INVALID_MULTIPART_REQUEST`, `INVALID_FILE_UPLOAD`, `EMPTY_FILE`, `HEADER_ONLY_FILE`, `INVALID_CSV_HEADER`, `MALFORMED_CSV`, `INVALID_UTF8`
- `413`: `FILE_TOO_LARGE`, `RECORD_LIMIT_EXCEEDED`
- `415`: `UNSUPPORTED_MEDIA_TYPE`

**Row-Level Rejection Codes (`errors[].code`):**
`INVALID_EXTERNAL_TRANSACTION_ID`, `INVALID_VENDOR_ID`, `INVALID_VENDOR_NAME`, `INVALID_INVOICE_REFERENCE`, `INVALID_AMOUNT`, `UNSUPPORTED_CURRENCY`, `INVALID_TIMESTAMP`, `DUPLICATE_SOURCE_RECORD`, `TRANSACTION_ID_CONFLICT`

### `GET /api/v1/transactions`
Returns paginated persisted transactions ordered by `(transaction_timestamp DESC, id DESC)`.

**Query Parameters:**
- `limit` (optional, `1..100`, default `20`)
- `offset` (optional, `>= 0`, default `0`)
- `search` (optional, `<= 128` Unicode runes; case-insensitive substring match against `external_transaction_id`, `vendor_id`, `vendor_name`, `invoice_reference`, `normalized_invoice_reference`)

**Response (`200 OK`):**
```json
{
  "transactions": [
    {
      "id": 1,
      "ingestion_batch_id": 1,
      "external_transaction_id": "TXN-VAL-001",
      "vendor_id": "VND-101",
      "vendor_name": "Alpha Supplies, Pvt. Ltd.",
      "invoice_reference": "INV-1001",
      "normalized_invoice_reference": "INV1001",
      "amount_minor": "500000",
      "currency": "INR",
      "transaction_timestamp": "2026-12-01T10:30:00Z",
      "created_at": "2026-12-20T09:00:00Z"
    }
  ],
  "limit": 20,
  "offset": 0,
  "total": 1
}
```

### `GET /api/v1/ingestion/batches`
Returns paginated ingestion batches ordered by `(created_at DESC, id DESC)`.

**Query Parameters:** `limit` (`1..100`, default `20`), `offset` (`>= 0`, default `0`).

**Response (`200 OK`):**
```json
{
  "batches": [
    {
      "batch_id": 1,
      "original_filename": "valid_transactions.csv",
      "file_hash": "de52582c19948d1c9a03adcdc1d9ce4c85bcee3c56e3c21f13ae0e7ea173ffa5",
      "status": "completed",
      "total_rows": 5,
      "accepted_rows": 5,
      "rejected_rows": 0,
      "created_at": "2026-12-20T09:00:00Z",
      "completed_at": "2026-12-20T09:00:00Z"
    }
  ],
  "limit": 20,
  "offset": 0,
  "total": 1
}
```

### `GET /api/v1/ingestion/batches/{id}`
Returns metadata for a single ingestion batch (`400 INVALID_BATCH_ID`, `404 BATCH_NOT_FOUND`).

---

## 3. Detection Engines

All three detection endpoints run synchronously (`25s` timeout), persist newly discovered alerts inside a `READ COMMITTED` PostgreSQL transaction using `ON CONFLICT ... DO NOTHING`, and reject runs exceeding workload bounds with `422 Unprocessable Entity` and zero partial persistence.

### `POST /api/v1/detection/exact`
Groups committed transactions by `(vendor_id, normalized_invoice_reference, currency, amount_minor)`.

**Response (`200 OK`):**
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
**Limits (`422`):** `DETECTION_TRANSACTION_LIMIT_EXCEEDED` (`10,000` rows), `DETECTION_PAIR_LIMIT_EXCEEDED` (`10,000` pairs).

### `POST /api/v1/detection/fuzzy`
Groups committed transactions by `(vendor_id, currency, amount_minor)` and detects Levenshtein near-duplicates (`1 <= distance <= 2`, `>= 80%` similarity, `>= 5` runes, `<= 30` days, excluding exact matches).

**Response (`200 OK`):**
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
**Limits (`422`):** `DETECTION_TRANSACTION_LIMIT_EXCEEDED`, `FUZZY_COMPARISON_LIMIT_EXCEEDED` (`50,000` pairs), `FUZZY_COMPUTATION_LIMIT_EXCEEDED` (`20,000,000` DP cells), `DETECTION_PAIR_LIMIT_EXCEEDED` (`10,000` pairs).

### `POST /api/v1/detection/anomalies`
Evaluates `HIGH_PAYMENT_FREQUENCY` (rolling 24h, `>= 3` payments) and `UNUSUAL_PAYMENT_AMOUNT` (`>= INR 10,000`, `>= 3x` 90-day lower median over `5..20` preceding payments) per `(vendor_id, currency)`.

**Response (`200 OK`):**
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
**Limits (`422`):** `DETECTION_TRANSACTION_LIMIT_EXCEEDED`, `ANOMALY_CANDIDATE_LIMIT_EXCEEDED` (`10,000` candidates).

---

## 4. Dashboard, Alerts, Review, Audit Logs & Export

### `GET /api/v1/dashboard/summary`
Returns SQL-aggregated counts across `transactions`, `ingestion_batches`, and `alerts`.

**Response (`200 OK`):**
```json
{
  "total_transactions": 35,
  "total_ingestion_batches": 4,
  "total_alerts": 6,
  "pending_alerts": 4,
  "confirmed_alerts": 1,
  "dismissed_alerts": 1,
  "high_and_critical_alerts": 3,
  "alerts_by_type": {
    "exact_duplicate": 2,
    "near_duplicate": 2,
    "rule_anomaly": 2
  },
  "alerts_by_severity": {
    "low": 0,
    "medium": 3,
    "high": 2,
    "critical": 1
  }
}
```

### `GET /api/v1/alerts`
Returns paginated alerts ordered by `id DESC`.

**Query Parameters:**
- `limit` (`1..100`, default `20`), `offset` (`>= 0`, default `0`)
- `alert_type`: `exact_duplicate` | `near_duplicate` | `rule_anomaly`
- `severity`: `low` | `medium` | `high` | `critical`
- `status`: `pending` | `confirmed` | `dismissed`
- `search`: `<= 128` runes (matches primary/related `external_transaction_id`, `reason`, `rule_code`)

### `GET /api/v1/alerts/{id}`
Returns a single alert with structured `detection_details` JSONB (`400 INVALID_ALERT_ID`, `404 ALERT_NOT_FOUND`).

### `POST /api/v1/alerts/{id}/review`
Atomically transitions a `pending` alert to `confirmed` or `dismissed` inside a `READ COMMITTED` transaction using `SELECT ... FOR UPDATE` and appends an `audit_logs` entry (`actor: "local-reviewer"`).

**Request (`Content-Type: application/json`, max `16 KiB`, unknown fields rejected):**
```json
{
  "decision": "confirmed",
  "note": "Invoice references and payment amounts match the supporting records."
}
```

**Response (`200 OK`):**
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

**Errors:** `400` (`INVALID_ALERT_ID`, `INVALID_JSON`, `INVALID_REVIEW_DECISION`, `INVALID_REVIEW_NOTE`), `404` (`ALERT_NOT_FOUND`), `409` (`REVIEW_CONFLICT`), `413` (`REQUEST_TOO_LARGE`), `415` (`UNSUPPORTED_MEDIA_TYPE`).

### `GET /api/v1/audit-logs`
Read-only paginated audit trail ordered by `(created_at DESC, id DESC)`.

**Query Parameters:**
- `limit` (`1..100`, default `20`), `offset` (`>= 0`, default `0`)
- `entity_type`: `alert` | `ingestion_batch`
- `entity_id`: positive integer

### `GET /api/v1/reports/alerts.csv`
Exports filtered alerts as formula-injection-safe CSV (`Content-Type: text/csv; charset=utf-8`, `Content-Disposition: attachment; filename="payguard-alerts-report.csv"`, `X-Export-Row-Count`).

**Query Parameters:** Same filters as `GET /api/v1/alerts` (`alert_type`, `severity`, `status`, `search`).
**Limits:** Rejects exports exceeding `10,000` matching rows with `422 EXPORT_ROW_LIMIT_EXCEEDED` before streaming CSV output.

# PayGuard — PostgreSQL Database Design

## 1. Design Principles

- **PostgreSQL-Native Types:** Uses `BIGINT GENERATED ALWAYS AS IDENTITY` for primary keys, `BIGINT` for monetary amounts in paise, `TIMESTAMPTZ` for timezone-aware timestamps, and `JSONB` strictly where structured semi-dynamic metadata (`alerts.detection_details`) adds clear value.
- **Financial Data Correctness:** All monetary amounts are stored as signed 64-bit integers (`amount_minor`) in **INR paise** (`1 INR = 100 paise`). Floating-point types (`REAL`, `DOUBLE PRECISION`, `FLOAT`) are never used.
- **No Premature Complexity:** No partitioning, no soft-delete columns (`deleted_at`), no database triggers, and no generic EAV tables.
- **Ingestion vs. Business Deduplication:**
  - Technical/file-level duplicates (`ingestion_batches.file_hash` and `transactions.external_transaction_id`) are prevented via `UNIQUE` constraints.
  - Business-level duplicate payments (two distinct `external_transaction_id` rows sharing the same `vendor_id`, `normalized_invoice_reference`, `currency`, and `amount_minor`) **must be allowed** in `transactions` so the detection engine can inspect them and raise `alerts`. Therefore, **no unique constraint** exists on `(vendor_id, normalized_invoice_reference, amount_minor)`.

---

## 2. Entity-Relationship Diagram

```mermaid
erDiagram
    ingestion_batches ||--o{ transactions : "contains"
    transactions ||--o{ alerts : "triggers (transaction_id)"
    transactions ||--o{ alerts : "relates to (related_transaction_id)"

    ingestion_batches {
        bigint id PK
        text original_filename
        varchar file_hash UK
        varchar status
        integer total_rows
        integer accepted_rows
        integer rejected_rows
        timestamptz created_at
        timestamptz completed_at
    }

    transactions {
        bigint id PK
        bigint ingestion_batch_id FK
        varchar external_transaction_id UK
        varchar vendor_id
        varchar vendor_name
        varchar invoice_reference
        varchar normalized_invoice_reference
        bigint amount_minor
        char currency
        timestamptz transaction_timestamp
        timestamptz created_at
    }

    alerts {
        bigint id PK
        bigint transaction_id FK
        bigint related_transaction_id FK
        varchar alert_type
        varchar rule_code
        smallint risk_score
        varchar severity
        text reason
        jsonb detection_details
        varchar status
        timestamptz created_at
        timestamptz updated_at
    }

    audit_logs {
        bigint id PK
        varchar entity_type
        bigint entity_id
        varchar action
        varchar actor
        text details
        timestamptz created_at
    }
```

> **Note on `audit_logs`:** `audit_logs` uses a polymorphic reference (`entity_type`, `entity_id`) rather than multiple nullable foreign keys so it can record events across batches, transactions, and alerts without schema churn. Referential validity of `entity_id` is maintained by the application service layer.

---

## 3. Table Specifications

### 3.1 `ingestion_batches`

Tracks each CSV dataset import attempt and its processing summary.

| Column | Type | Constraints | Description |
|---|---|---|---|
| `id` | `BIGINT` | `GENERATED ALWAYS AS IDENTITY PRIMARY KEY` | Internal batch ID. |
| `original_filename` | `TEXT` | `NOT NULL`, `CHECK (btrim(original_filename) <> '')` | Name of the uploaded CSV file. |
| `file_hash` | `VARCHAR(64)` | `NOT NULL`, `UNIQUE`, `CHECK (char_length(file_hash) = 64)` | Lowercase hex SHA-256 hash of the uploaded file contents. |
| `status` | `VARCHAR(32)` | `NOT NULL DEFAULT 'processing'`, `CHECK (status IN ('processing', 'completed', 'failed'))` | Current ingestion lifecycle state. |
| `total_rows` | `INTEGER` | `NOT NULL DEFAULT 0`, `CHECK (total_rows >= 0)` | Total data rows parsed from the file. |
| `accepted_rows` | `INTEGER` | `NOT NULL DEFAULT 0`, `CHECK (accepted_rows >= 0)` | Rows inserted into `transactions`. |
| `rejected_rows` | `INTEGER` | `NOT NULL DEFAULT 0`, `CHECK (rejected_rows >= 0)` | Rows rejected due to validation errors or duplicate `external_transaction_id`. |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | Batch creation time. |
| `completed_at` | `TIMESTAMPTZ` | Nullable | Batch completion/failure timestamp. |

- **Additional Table Constraint:** `CHECK (accepted_rows + rejected_rows <= total_rows)` prevents inconsistent row accounting.
- **Day 2 Implementation Alignment:** Day 2 runs entirely on the Day 1 schema without requiring a `000003` migration. Under the MVP counting policy, `total_rows = accepted_rows + rejected_rows`, where `rejected_rows` includes field validation errors, `DUPLICATE_SOURCE_RECORD`, and `TRANSACTION_ID_CONFLICT` rows (distinguished in API responses via `errors[].code`). Unexpected database errors roll back the entire `READ COMMITTED` transaction, so incomplete `'processing'` or `'failed'` batches are not left behind on unexpected failures.
- **File-Level Idempotency Limitation:** `UNIQUE (file_hash)` stops exact byte-for-byte re-uploads of the same file. However, it **does not** detect overlapping rows across two different CSV exports (e.g., `week1.csv` and `week1_and_week2.csv` will have different `file_hash` values). Overlapping technical records across files are handled by `UNIQUE (external_transaction_id)` on `transactions`.

---

### 3.2 `transactions`

Stores validated, normalized financial transaction records imported from CSV batches.

| Column | Type | Constraints | Description |
|---|---|---|---|
| `id` | `BIGINT` | `GENERATED ALWAYS AS IDENTITY PRIMARY KEY` | Internal surrogate primary key. |
| `ingestion_batch_id` | `BIGINT` | `NOT NULL REFERENCES ingestion_batches(id) ON DELETE RESTRICT` | Batch that imported this record. |
| `external_transaction_id` | `VARCHAR(128)` | `NOT NULL`, `UNIQUE`, `CHECK (btrim(external_transaction_id) <> '')` | Source system / ERP payment identifier kept separate from internal `id`. |
| `vendor_id` | `VARCHAR(64)` | `NOT NULL`, `CHECK (btrim(vendor_id) <> '')` | Vendor identifier from source system. |
| `vendor_name` | `VARCHAR(255)` | `NOT NULL`, `CHECK (btrim(vendor_name) <> '')` | Vendor display name. |
| `invoice_reference` | `VARCHAR(128)` | `NOT NULL`, `CHECK (btrim(invoice_reference) <> '')` | Original raw invoice reference from CSV. |
| `normalized_invoice_reference` | `VARCHAR(128)` | `NOT NULL`, `CHECK (btrim(normalized_invoice_reference) <> '')` | Uppercased, trimmed, delimiter-stripped invoice reference used for matching. |
| `amount_minor` | `BIGINT` | `NOT NULL`, `CHECK (amount_minor > 0)` | Positive payment amount in INR paise (`1 INR = 100 paise`). |
| `currency` | `CHAR(3)` | `NOT NULL DEFAULT 'INR'`, `CHECK (currency = 'INR')` | ISO-4217 currency code restricted to `INR` for MVP. |
| `transaction_timestamp` | `TIMESTAMPTZ` | `NOT NULL` | Timestamp when the payment occurred in the source data. |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | Row insertion timestamp in PayGuard. |

- **Why `external_transaction_id` is separate from `id`:** Source identifiers can be arbitrary strings and vary in length/format. Keeping `id` as an internal `BIGINT` identity key yields smaller foreign keys in `alerts` and faster joins, while `UNIQUE (external_transaction_id)` prevents technical duplicate record ingestion.
- **Single-Source MVP Identity Assumptions:**
  - PayGuard MVP assumes a **single logical transaction source** where `external_transaction_id` values are stable and unique within that source.
  - Repeated ingestion of the same `external_transaction_id` with identical financial attributes represents a repeated source record (technical duplicate).
  - Repeated ingestion of the same `external_transaction_id` with **conflicting** financial attributes must be treated as a data integrity conflict during Day 2 ingestion—not silently discarded.
  - Supporting multiple independent financial sources in a future release would require replacing `UNIQUE (external_transaction_id)` with a source-aware composite constraint such as `UNIQUE (source_system, external_transaction_id)`.
- **Why there is NO unique constraint on `(vendor_id, normalized_invoice_reference, amount_minor)`:** Two separate payments (`TXN-1001` and `TXN-1009`) for the same vendor, invoice, and amount represent an actual business duplicate payment. Blocking them at the DB level would hide the very risk PayGuard exists to detect.

---

### 3.3 `alerts`

Stores explainable duplicate payment and anomaly candidates awaiting manual review.

| Column | Type | Constraints | Description |
|---|---|---|---|
| `id` | `BIGINT` | `GENERATED ALWAYS AS IDENTITY PRIMARY KEY` | Internal alert ID. |
| `transaction_id` | `BIGINT` | `NOT NULL REFERENCES transactions(id) ON DELETE RESTRICT` | Primary transaction that triggered the alert. |
| `related_transaction_id` | `BIGINT` | Nullable `REFERENCES transactions(id) ON DELETE RESTRICT` | Counterpart transaction; **required** for `exact_duplicate` and `near_duplicate`, optional for `rule_anomaly`. |
| `alert_type` | `VARCHAR(32)` | `NOT NULL`, `CHECK (alert_type IN ('exact_duplicate', 'near_duplicate', 'rule_anomaly'))` | Detection mechanism that produced the alert. |
| `rule_code` | `VARCHAR(64)` | Nullable (`NOT NULL` and non-empty when `alert_type = 'rule_anomaly'`) | Identifier of the anomaly rule (e.g., `HIGH_PAYMENT_FREQUENCY`, `UNUSUAL_PAYMENT_AMOUNT`). |
| `risk_score` | `SMALLINT` | `NOT NULL`, `CHECK (risk_score BETWEEN 0 AND 100)` | Deterministic risk score (`0–100`). |
| `severity` | `VARCHAR(16)` | `NOT NULL`, `CHECK (severity IN ('low', 'medium', 'high', 'critical'))` | Severity tier derived from risk score. |
| `reason` | `TEXT` | `NOT NULL`, `CHECK (btrim(reason) <> '')` | Human-readable explanation of why the alert was raised. |
| `detection_details` | `JSONB` | `NOT NULL DEFAULT '{}'::jsonb` | Structured evidence (e.g., edit distance, matched hash, rule thresholds). |
| `status` | `VARCHAR(16)` | `NOT NULL DEFAULT 'pending'`, `CHECK (status IN ('pending', 'confirmed', 'dismissed'))` | Manual review workflow state (defaults to `pending`). |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | Alert creation time. |
| `updated_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | Last review/update time. |

- **Self-Reference & Duplicate Pair Guards:**
  - `chk_alerts_distinct_transactions`: `CHECK (related_transaction_id IS NULL OR related_transaction_id <> transaction_id)` prevents a transaction from being flagged against itself.
  - `chk_alerts_duplicate_requires_related`: `CHECK (alert_type NOT IN ('exact_duplicate', 'near_duplicate') OR related_transaction_id IS NOT NULL)` ensures pair-based duplicate alerts always reference a counterpart transaction.
  - `chk_alerts_rule_anomaly_requires_rule_code`: `CHECK (alert_type <> 'rule_anomaly' OR (rule_code IS NOT NULL AND btrim(rule_code) <> ''))` guarantees anomaly findings cannot bypass rule-level deduplication with a `NULL` or blank `rule_code`.
- **Preventing Duplicate Alerts Across Detection Runs (Added in `000002_alert_deduplication_and_rules`):**
  - Three partial unique indexes enforce idempotency if detection is re-run, while preventing reversed pairs `(101, 102)` / `(102, 101)` and allowing distinct anomaly rules per transaction:
    1. `uq_alerts_pair_type` on `(LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), alert_type) WHERE alert_type IN ('exact_duplicate', 'near_duplicate') AND related_transaction_id IS NOT NULL`
    2. `uq_alerts_rule_single` on `(transaction_id, rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NULL`
    3. `uq_alerts_rule_pair` on `(LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NOT NULL`
  - Future detection writes can safely use `INSERT ... ON CONFLICT DO NOTHING` against these indexes without suppressing distinct anomaly rules on the same transaction.
- **Days 3–5 Implementation Alignment:** Days 3, 4, and 5 run entirely on the existing migrations (`000001` and `000002`) without adding a `000003` migration. Shared `PersistDuplicateAlerts` validates `alert_type IN ('exact_duplicate', 'near_duplicate')` and targets `uq_alerts_pair_type` (`LEAST`/`GREATEST`, `related_transaction_id IS NOT NULL`). Day 5's `PersistAnomalyAlerts` validates `alert_type = 'rule_anomaly'`, `related_transaction_id = 0` (persisted as SQL `NULL`), and supported `rule_code` (`HIGH_PAYMENT_FREQUENCY`, `UNUSUAL_PAYMENT_AMOUNT`), targeting `uq_alerts_rule_single` (`ON CONFLICT (transaction_id, rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NULL DO NOTHING RETURNING id`). Both paths preserve pre-existing Day 3/4 alert scores, evidence, `status` (`confirmed`/`dismissed`/`pending`), and `updated_at` timestamps on conflicts.

---

### 3.4 `audit_logs`

Records chronological review actions and key application events.

| Column | Type | Constraints | Description |
|---|---|---|---|
| `id` | `BIGINT` | `GENERATED ALWAYS AS IDENTITY PRIMARY KEY` | Internal log ID. |
| `entity_type` | `VARCHAR(64)` | `NOT NULL`, `CHECK (btrim(entity_type) <> '')` | Target entity category (e.g., `'alert'`, `'ingestion_batch'`). |
| `entity_id` | `BIGINT` | `NOT NULL`, `CHECK (entity_id > 0)` | Internal ID of the target entity. |
| `action` | `VARCHAR(64)` | `NOT NULL`, `CHECK (btrim(action) <> '')` | Action performed (e.g., `'alert_review'`). |
| `actor` | `VARCHAR(128)` | `NOT NULL DEFAULT 'system'`, `CHECK (btrim(actor) <> '')` | Simulated reviewer label (`'local-reviewer'`) or `'system'` (MVP has no auth/RBAC). |
| `details` | `TEXT` | `NOT NULL DEFAULT ''` | JSON-serialized review metadata (`previous_status`, `new_status`, `note`) stored cleanly inside the existing `TEXT` column without requiring a migration. |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | Event timestamp matching the alert review transaction. |

- **Append-Only Policy Note:** `audit_logs` is append-only through the **application workflow** (Day 7 services only `INSERT` into `audit_logs` inside the same `READ COMMITTED` transaction as `UPDATE alerts ... FOR UPDATE`, and no `UPDATE`/`DELETE` endpoints exist). Database-level immutability triggers or cryptographic tamper-proofing are not enforced in this MVP.

---

## 4. Index Justification & Trade-Offs

Every index increases write/storage overhead on `INSERT`, so only indexes with a clear query pattern are included:

| Index | Table & Columns | Query Pattern Supported | Trade-Off |
|---|---|---|---|
| `idx_transactions_ingestion_batch_id` | `transactions(ingestion_batch_id)` | Filtering transactions by upload batch and checking batch contents. | Slight insert overhead per row; avoids sequential scans on batch drill-down. |
| `idx_transactions_candidate_match` | `transactions(vendor_id, currency, amount_minor, transaction_timestamp)` | Candidate grouping for exact matching, fuzzy blocking, and vendor payment window rules. Its leftmost prefix `(vendor_id)` also serves general vendor lookups without needing a separate `vendor_id` index. | Composite 4-column B-tree adds moderate write cost on insert, justified because candidate lookup is the hottest read path in detection. |
| `idx_transactions_normalized_invoice_ref` | `transactions(normalized_invoice_reference)` | Cross-vendor or direct invoice reference searches and repeated invoice checks. | Moderate string-index size; acceptable for synthetic MVP volumes. |
| `idx_transactions_timestamp` | `transactions(transaction_timestamp DESC)` | Dashboard chronological feeds and date-range filtering. | Minimal overhead; avoids sorting large transaction tables on every dashboard load. |
| `idx_alerts_status_severity_created` | `alerts(status, severity, created_at DESC)` | Main review queue: e.g., `WHERE status = 'pending'` ordered/filtered by `severity` and recency. | Small write cost since alert count is much smaller than transaction count. |
| `idx_alerts_transaction_id` | `alerts(transaction_id)` | Joining alerts back to the flagged transaction. | Necessary for FK lookups and avoiding seq scans on alert joins. |
| `idx_alerts_related_transaction_id` | `alerts(related_transaction_id) WHERE related_transaction_id IS NOT NULL` | Joining counterpart transactions for pair alerts while skipping `NULL` entries. | Partial index keeps size smaller when `related_transaction_id` is `NULL`. |
| `uq_alerts_pair_type` | `UNIQUE alerts(LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), alert_type) WHERE alert_type IN ('exact_duplicate', 'near_duplicate') AND related_transaction_id IS NOT NULL` | Prevents duplicate and reversed-order pair alerts across detection re-runs. | Expression index enforces canonical unordered pair uniqueness; negligible overhead. |
| `uq_alerts_rule_single` | `UNIQUE alerts(transaction_id, rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NULL` | Prevents repeated alerts for the same anomaly rule while allowing distinct `rule_code` findings on the same transaction. | Partial index covers only non-paired anomaly alerts. |
| `uq_alerts_rule_pair` | `UNIQUE alerts(LEAST(transaction_id, related_transaction_id), GREATEST(transaction_id, related_transaction_id), rule_code) WHERE alert_type = 'rule_anomaly' AND related_transaction_id IS NOT NULL` | Prevents repeated/reversed pair-based anomaly rule findings for the same `rule_code`. | Partial index covers only paired anomaly alerts. |
| `idx_audit_logs_entity` | `audit_logs(entity_type, entity_id, created_at)` | Fetching chronological audit history for a given alert or batch. | Low overhead on append-only audit writes. |

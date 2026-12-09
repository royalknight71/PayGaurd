-- PayGuard Initial Schema Migration (Up)
-- Creates core tables, domain constraints, and justified indexes.

BEGIN;

CREATE TABLE ingestion_batches (
    id                BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    original_filename TEXT        NOT NULL,
    file_hash         VARCHAR(64) NOT NULL,
    status            VARCHAR(32) NOT NULL DEFAULT 'processing',
    total_rows        INTEGER     NOT NULL DEFAULT 0,
    accepted_rows     INTEGER     NOT NULL DEFAULT 0,
    rejected_rows     INTEGER     NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at      TIMESTAMPTZ,

    CONSTRAINT uq_ingestion_batches_file_hash UNIQUE (file_hash),
    CONSTRAINT chk_ingestion_batches_filename_nonempty CHECK (btrim(original_filename) <> ''),
    CONSTRAINT chk_ingestion_batches_file_hash_len CHECK (char_length(file_hash) = 64),
    CONSTRAINT chk_ingestion_batches_status CHECK (status IN ('processing', 'completed', 'failed')),
    CONSTRAINT chk_ingestion_batches_total_rows CHECK (total_rows >= 0),
    CONSTRAINT chk_ingestion_batches_accepted_rows CHECK (accepted_rows >= 0),
    CONSTRAINT chk_ingestion_batches_rejected_rows CHECK (rejected_rows >= 0),
    CONSTRAINT chk_ingestion_batches_row_counts CHECK (accepted_rows + rejected_rows <= total_rows)
);

CREATE TABLE transactions (
    id                           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ingestion_batch_id           BIGINT       NOT NULL REFERENCES ingestion_batches(id) ON DELETE RESTRICT,
    external_transaction_id      VARCHAR(128) NOT NULL,
    vendor_id                    VARCHAR(64)  NOT NULL,
    vendor_name                  VARCHAR(255) NOT NULL,
    invoice_reference            VARCHAR(128) NOT NULL,
    normalized_invoice_reference VARCHAR(128) NOT NULL,
    amount_minor                 BIGINT       NOT NULL,
    currency                     CHAR(3)      NOT NULL DEFAULT 'INR',
    transaction_timestamp        TIMESTAMPTZ  NOT NULL,
    created_at                   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT uq_transactions_external_id UNIQUE (external_transaction_id),
    CONSTRAINT chk_transactions_external_id_nonempty CHECK (btrim(external_transaction_id) <> ''),
    CONSTRAINT chk_transactions_vendor_id_nonempty CHECK (btrim(vendor_id) <> ''),
    CONSTRAINT chk_transactions_vendor_name_nonempty CHECK (btrim(vendor_name) <> ''),
    CONSTRAINT chk_transactions_invoice_ref_nonempty CHECK (btrim(invoice_reference) <> ''),
    CONSTRAINT chk_transactions_norm_invoice_ref_nonempty CHECK (btrim(normalized_invoice_reference) <> ''),
    CONSTRAINT chk_transactions_amount_positive CHECK (amount_minor > 0),
    CONSTRAINT chk_transactions_currency_inr CHECK (currency = 'INR')
);

CREATE INDEX idx_transactions_ingestion_batch_id
    ON transactions (ingestion_batch_id);

CREATE INDEX idx_transactions_candidate_match
    ON transactions (vendor_id, currency, amount_minor, transaction_timestamp);

CREATE INDEX idx_transactions_normalized_invoice_ref
    ON transactions (normalized_invoice_reference);

CREATE INDEX idx_transactions_timestamp
    ON transactions (transaction_timestamp DESC);

CREATE TABLE alerts (
    id                     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transaction_id         BIGINT      NOT NULL REFERENCES transactions(id) ON DELETE RESTRICT,
    related_transaction_id BIGINT      REFERENCES transactions(id) ON DELETE RESTRICT,
    alert_type             VARCHAR(32) NOT NULL,
    risk_score             SMALLINT    NOT NULL,
    severity               VARCHAR(16) NOT NULL,
    reason                 TEXT        NOT NULL,
    detection_details      JSONB       NOT NULL DEFAULT '{}'::jsonb,
    status                 VARCHAR(16) NOT NULL DEFAULT 'pending',
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_alerts_distinct_transactions CHECK (related_transaction_id IS NULL OR related_transaction_id <> transaction_id),
    CONSTRAINT chk_alerts_type CHECK (alert_type IN ('exact_duplicate', 'near_duplicate', 'rule_anomaly')),
    CONSTRAINT chk_alerts_risk_score CHECK (risk_score BETWEEN 0 AND 100),
    CONSTRAINT chk_alerts_severity CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    CONSTRAINT chk_alerts_reason_nonempty CHECK (btrim(reason) <> ''),
    CONSTRAINT chk_alerts_status CHECK (status IN ('pending', 'confirmed', 'dismissed'))
);

CREATE INDEX idx_alerts_status_severity_created
    ON alerts (status, severity, created_at DESC);

CREATE INDEX idx_alerts_transaction_id
    ON alerts (transaction_id);

CREATE INDEX idx_alerts_related_transaction_id
    ON alerts (related_transaction_id)
    WHERE related_transaction_id IS NOT NULL;

CREATE UNIQUE INDEX uq_alerts_pair_type
    ON alerts (transaction_id, related_transaction_id, alert_type)
    WHERE related_transaction_id IS NOT NULL;

CREATE UNIQUE INDEX uq_alerts_single_type
    ON alerts (transaction_id, alert_type)
    WHERE related_transaction_id IS NULL;

CREATE TABLE audit_logs (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entity_type VARCHAR(64)  NOT NULL,
    entity_id   BIGINT       NOT NULL,
    action      VARCHAR(64)  NOT NULL,
    actor       VARCHAR(128) NOT NULL DEFAULT 'system',
    details     TEXT         NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_audit_logs_entity_type_nonempty CHECK (btrim(entity_type) <> ''),
    CONSTRAINT chk_audit_logs_entity_id_positive CHECK (entity_id > 0),
    CONSTRAINT chk_audit_logs_action_nonempty CHECK (btrim(action) <> ''),
    CONSTRAINT chk_audit_logs_actor_nonempty CHECK (btrim(actor) <> '')
);

CREATE INDEX idx_audit_logs_entity
    ON audit_logs (entity_type, entity_id, created_at);

COMMIT;

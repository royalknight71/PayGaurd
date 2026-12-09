-- PayGuard Alert Deduplication & Anomaly Rule Identity Migration (Up)
-- Enforces canonical unordered pair uniqueness, rule_code tracking for anomalies,
-- and requires related_transaction_id for duplicate alert types.

BEGIN;

ALTER TABLE alerts
    ADD COLUMN rule_code VARCHAR(64);

ALTER TABLE alerts
    ADD CONSTRAINT chk_alerts_duplicate_requires_related
        CHECK (alert_type NOT IN ('exact_duplicate', 'near_duplicate') OR related_transaction_id IS NOT NULL),
    ADD CONSTRAINT chk_alerts_rule_code_nonempty
        CHECK (rule_code IS NULL OR btrim(rule_code) <> ''),
    ADD CONSTRAINT chk_alerts_rule_anomaly_requires_rule_code
        CHECK (alert_type <> 'rule_anomaly' OR (rule_code IS NOT NULL AND btrim(rule_code) <> ''));

DROP INDEX IF EXISTS uq_alerts_pair_type;
DROP INDEX IF EXISTS uq_alerts_single_type;

CREATE UNIQUE INDEX uq_alerts_pair_type
    ON alerts (
        LEAST(transaction_id, related_transaction_id),
        GREATEST(transaction_id, related_transaction_id),
        alert_type
    )
    WHERE alert_type IN ('exact_duplicate', 'near_duplicate')
      AND related_transaction_id IS NOT NULL;

CREATE UNIQUE INDEX uq_alerts_rule_single
    ON alerts (transaction_id, rule_code)
    WHERE alert_type = 'rule_anomaly'
      AND related_transaction_id IS NULL;

CREATE UNIQUE INDEX uq_alerts_rule_pair
    ON alerts (
        LEAST(transaction_id, related_transaction_id),
        GREATEST(transaction_id, related_transaction_id),
        rule_code
    )
    WHERE alert_type = 'rule_anomaly'
      AND related_transaction_id IS NOT NULL;

COMMIT;

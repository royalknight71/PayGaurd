-- PayGuard Alert Deduplication & Anomaly Rule Identity Migration (Down)
-- Reverts alerts deduplication indexes, rule constraints, and rule_code column.

BEGIN;

DROP INDEX IF EXISTS uq_alerts_rule_pair;
DROP INDEX IF EXISTS uq_alerts_rule_single;
DROP INDEX IF EXISTS uq_alerts_pair_type;

CREATE UNIQUE INDEX uq_alerts_pair_type
    ON alerts (transaction_id, related_transaction_id, alert_type)
    WHERE related_transaction_id IS NOT NULL;

CREATE UNIQUE INDEX uq_alerts_single_type
    ON alerts (transaction_id, alert_type)
    WHERE related_transaction_id IS NULL;

ALTER TABLE alerts
    DROP CONSTRAINT IF EXISTS chk_alerts_rule_anomaly_requires_rule_code,
    DROP CONSTRAINT IF EXISTS chk_alerts_rule_code_nonempty,
    DROP CONSTRAINT IF EXISTS chk_alerts_duplicate_requires_related,
    DROP COLUMN IF EXISTS rule_code;

COMMIT;

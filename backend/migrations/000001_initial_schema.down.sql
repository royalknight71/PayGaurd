-- PayGuard Initial Schema Migration (Down)
-- Drops tables in reverse dependency order.

BEGIN;

DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS alerts;
DROP TABLE IF EXISTS transactions;
DROP TABLE IF EXISTS ingestion_batches;

COMMIT;

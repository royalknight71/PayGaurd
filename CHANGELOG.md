# Changelog

All notable changes to PayGuard are documented in this file.

## [1.0.0] - 2026-12-21

PayGuard `v1.0.0` completes the 9-day educational FinTech release of the Duplicate Payment & Transaction Anomaly Detection System.

### Added
- **Foundation & Schema (Day 1):**
  - Go modular monolith (`backend/`) with validated environment config (`internal/config`), `log/slog` structured logging, `pgxpool` connection pooling, `net/http` router, request logging & panic recovery middleware, `/health` and `/ready` probes, and graceful shutdown.
  - Versioned PostgreSQL 16 schema migrations (`000001_initial_schema` and `000002_alert_deduplication_and_rules`) with integer paise (`BIGINT`), `INR` checks, foreign keys, and partial unique expression indexes.
- **CSV Ingestion Pipeline (Day 2):**
  - `POST /api/v1/transactions/import` and `GET /api/v1/ingestion/batches/{id}` with `5 MiB` / `10,000`-row limits, UTF-8/BOM handling, exact `int64` paise parsing, invoice normalization, SHA-256 `file_hash` idempotency, and `DUPLICATE_SOURCE_RECORD` / `TRANSACTION_ID_CONFLICT` classification.
- **Detection Engines & Configurable Risk Scoring (Days 3–5):**
  - **Exact Duplicate Detection** (`POST /api/v1/detection/exact`): Go HashMap grouping on `(vendor_id, normalized_invoice_reference, currency, amount_minor)`, canonical unordered pairs, workload caps, and `ON CONFLICT DO NOTHING` persistence on `uq_alerts_pair_type`.
  - **Fuzzy Near-Duplicate Detection** (`POST /api/v1/detection/fuzzy`): Space-optimized rolling-row Unicode Levenshtein DP (`edit_distance` 1–2, `>= 80%` integer similarity, `>= 5` code points, `30`-day window) with comparison and DP cell budgets.
  - **Rule-Based Anomaly Detection** (`POST /api/v1/detection/anomalies`): Causal vendor-history sliding-window `HIGH_PAYMENT_FREQUENCY` (24h, `>= 3`) and 90-day bounded lower-median `UNUSUAL_PAYMENT_AMOUNT` (`>= INR 10,000`, `>= 3x`) persisted via `uq_alerts_rule_single`.
  - **Centralized Risk Scoring (`risk_policy_v1`):** Startup-validated `RISK_*` weights (`0..100`), `0–100` score clamping, four-tier severity (`low`, `medium`, `high`, `critical`), and structured `risk_assessment` breakdowns.
- **Monitoring Dashboard & Review Workflow (Days 6–7):**
  - Read APIs (`GET /api/v1/dashboard/summary`, `GET /api/v1/transactions`, `GET /api/v1/ingestion/batches`, filtered `GET /api/v1/alerts`, `GET /api/v1/alerts/{id}`).
  - Transactional manual alert review (`POST /api/v1/alerts/{id}/review`) with `SELECT ... FOR UPDATE`, mandatory `1..500`-rune justification notes, idempotent replays, `409 REVIEW_CONFLICT` protection, append-only `GET /api/v1/audit-logs`, and formula-injection-safe `GET /api/v1/reports/alerts.csv`.
  - React 18 + TypeScript + Vite + Tailwind CSS + Recharts SPA (`frontend/`) with Overview, Transactions, Detection Center, Alerts (evidence dialog + review confirmation + CSV export), and Audit Trail pages.
- **Optimization, Benchmarks & Synthetic Generator (Day 8):**
  - Deterministic synthetic CSV generator CLI (`backend/cmd/generate-dataset`), Go algorithm benchmarks (`benchmark_test.go`), reusable DP scratch buffers + ASCII fast-path in fuzzy matching (`84.7%–90.1%` allocation reduction at `10,000` rows), PostgreSQL `EXPLAIN (ANALYZE, BUFFERS)` verification (`performance_integration_test.go`), and `React.lazy` route splitting (`73.3%` initial entry JS reduction).
- **Release Engineering & Polish (Day 9):**
  - Full-stack containerization (`backend/Dockerfile`, `frontend/Dockerfile`, `frontend/nginx.conf`, and `docker-compose.yml` with `postgres`, `migrate`, `backend`, and `frontend` services, health checks, and persistent volume).
  - GitHub Actions CI workflow (`.github/workflows/ci.yml`) running `gofmt`, `go vet`, `go build`, unit + isolated PostgreSQL integration + `-race` tests, and frontend `npm ci`, `typecheck`, `lint`, `vitest`, and production `vite build`.
  - Complete API reference (`docs/api-reference.md`), reproducible demo guide (`docs/demo-guide.md`), updated architecture/LLD docs, and polished `README.md`.

### Known Limitations
- **Educational Scope & No Auth:** No authentication, authorization (RBAC), rate limiting, or TLS termination; manual reviews record simulated actor `local-reviewer`.
- **Single Currency (`INR`):** Only `INR` is accepted, stored in integer paise (`BIGINT`).
- **Bounded Synchronous Processing:** Uploads capped at `5 MiB` / `10,000` rows; detection engines scan up to `10,000` transactions per run; CSV alert export capped at `10,000` rows.
- **Heuristic Scoring:** Risk weights (`risk_policy_v1`) are configurable heuristics for alert prioritization, not calibrated fraud probabilities.
- **Terminal MVP Review Decisions:** `confirmed` and `dismissed` alerts cannot be reopened or edited after submission.

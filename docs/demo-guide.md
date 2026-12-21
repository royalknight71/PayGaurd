# PayGuard — End-to-End Demo Guide

> **Synthetic Data Notice:** Every CSV file in `data/samples/` and `data/generated/` contains **100% synthetic INR payment data** created exclusively for educational demonstration and testing.

---

## Sample Dataset Catalog (`data/samples/`)

| File | Rows | Scenario Covered | Expected Ingestion Outcome |
|---|---:|---|---|
| [valid_transactions.csv](../data/samples/valid_transactions.csv) | 5 | Quoted vendor names with commas, timezone offsets (`+05:30`), decimal precision (`18999.5`), leading-zero invoices (`INV_0045`) | `accepted_rows: 5`, `rejected_rows: 0` |
| [mixed_transactions.csv](../data/samples/mixed_transactions.csv) | 9 | Valid rows mixed with zero amount, `USD` currency, missing timezone, blank `vendor_id`, intra-file duplicate (`TXN-MIX-001`), ID conflict (`TXN-MIX-002`), and 3-decimal amount | `accepted_rows: 2`, `rejected_rows: 7` (with row-level `errors[]`) |
| [malformed_transactions.csv](../data/samples/malformed_transactions.csv) | 2 | Unclosed CSV quote and extra column | HTTP `400 MALFORMED_CSV`, `0` rows persisted |
| [normalization_cases.csv](../data/samples/normalization_cases.csv) | 5 | Invoice formatting variants (`INV101`, `INV-101`, `inv_101`, `INV 101`, `INV/0042`) | `accepted_rows: 5`, `rejected_rows: 0` |
| [duplicate_payment_candidates.csv](../data/samples/duplicate_payment_candidates.csv) | 4 | Distinct `TXN-DUP-*` IDs sharing vendor, normalized invoice, amount, and INR | `accepted_rows: 4`; produces `2` `exact_duplicate` pairs |
| [detection_scenarios.csv](../data/samples/detection_scenarios.csv) | 8 | Negative controls (`VND-501`/`502`, differing amounts `12000`/`12500`), 3-way group (`VND-504` -> 3 pairs), cross-batch seed (`TXN-SCN-008`) | `accepted_rows: 8`; `3` internal exact pairs |
| [cross_batch_duplicate.csv](../data/samples/cross_batch_duplicate.csv) | 1 | `TXN-CB-001` matching `TXN-SCN-008` from a separate CSV upload | `accepted_rows: 1`; `1` cross-batch exact pair |
| [fuzzy_duplicate_candidates.csv](../data/samples/fuzzy_duplicate_candidates.csv) | 12 | 1-edit substitution (`INV-1001`/`INV-1007`), 1-edit insertion (`INV-2001`/`INV-20001`), plus negative controls (>30d gap, <80% similarity, different vendor/amount) | `accepted_rows: 12`; `2` `near_duplicate` pairs |
| [anomaly_detection_scenarios.csv](../data/samples/anomaly_detection_scenarios.csv) | 12 | 24h 3-payment burst (`VND-ANO-001`), 90d historical median outlier (`VND-ANO-002`: `12,000` vs median `2,400` = `5x`), plus normal 2-payment and single-payment negative controls | `accepted_rows: 12`; `2` `rule_anomaly` alerts (`HIGH_PAYMENT_FREQUENCY` + `UNUSUAL_PAYMENT_AMOUNT`) |

For benchmarking or larger synthetic workloads, generate up to `10,000` rows with:
```powershell
cd backend
go run ./cmd/generate-dataset -count 10000 -seed 42 -scenario mixed -out ../data/generated/mixed_10000.csv -manifest ../data/generated/mixed_10000.manifest.json
```

---

## Step-by-Step Demo Walkthrough

Start the application via Docker Compose (`docker compose up -d --build`) or manually (`postgres` + `go run ./cmd/server` + `npm run dev`), then open `http://127.0.0.1:5173`.

### 1. Verify Connectivity
- Check the header status badge shows **API & PostgreSQL connected** (backed by `GET /ready`).
- Alternatively via PowerShell:
  ```powershell
  curl.exe "http://127.0.0.1:18080/health"
  curl.exe "http://127.0.0.1:18080/ready"
  ```

### 2. Successful Ingestion & File Replay Protection
1. Open **Transactions**, upload `data/samples/valid_transactions.csv`.
   - Expected: HTTP `201`, `total_rows: 5`, `accepted_rows: 5`, `rejected_rows: 0`.
2. Re-upload the **exact same file** `data/samples/valid_transactions.csv`.
   - Expected: HTTP `200` with the **Idempotent Replay** badge (`replayed: true`), no duplicate transactions created.

### 3. Invalid Record Rejection
1. Upload `data/samples/mixed_transactions.csv`.
   - Expected: HTTP `201`, `accepted_rows: 2`, `rejected_rows: 7`, with the rejected-records table listing `INVALID_AMOUNT`, `UNSUPPORTED_CURRENCY`, `INVALID_TIMESTAMP`, `INVALID_VENDOR_ID`, `DUPLICATE_SOURCE_RECORD`, and `TRANSACTION_ID_CONFLICT`.
2. Upload `data/samples/malformed_transactions.csv`.
   - Expected: HTTP `400 MALFORMED_CSV` error banner; zero rows persisted.

### 4. Exact, Near-Duplicate & Rule-Based Anomaly Scenarios
Upload the detection sample datasets on **Transactions**:
- `data/samples/duplicate_payment_candidates.csv`
- `data/samples/fuzzy_duplicate_candidates.csv`
- `data/samples/anomaly_detection_scenarios.csv`

*(Optional PowerShell batch upload)*:
```powershell
foreach ($f in @("duplicate_payment_candidates.csv", "fuzzy_duplicate_candidates.csv", "anomaly_detection_scenarios.csv")) {
  curl.exe -s -X POST "http://127.0.0.1:18080/api/v1/transactions/import" -F "file=@data/samples/$f"
  Write-Host ""
}
```

### 5. Run All Three Detection Engines & Verify Idempotency
1. Open **Detection Center** (`POST /api/v1/detection/exact`, `/fuzzy`, `/anomalies`).
2. Click **Run Detection** sequentially on:
   - **Exact Duplicate Detection**: flags `TXN-DUP-001` / `TXN-DUP-002` and `TXN-DUP-003` / `TXN-DUP-004` (`risk_score: 90`, `critical` because within 24h under default `risk_policy_v1`).
   - **Fuzzy Near-Duplicate Detection**: flags `TXN-FUZ-001` / `TXN-FUZ-002` (`INV1001` vs `INV1007`, edit distance `1`, similarity `85.71%`) and `TXN-FUZ-003` / `TXN-FUZ-004` (`INV2001` vs `INV20001`, edit distance `1`, similarity `87.50%`).
   - **Rule-Based Anomaly Detection**: flags `TXN-ANO-003` (`HIGH_PAYMENT_FREQUENCY`, `3` payments in 24h -> score `45`/`medium`) and `TXN-ANO-009` (`UNUSUAL_PAYMENT_AMOUNT`, `₹12,000.00` vs median `₹2,400.00` = `5.00x` -> score `70`/`high`).
3. Re-run any engine: verify `alerts_created: 0` and `alerts_already_existing` matches the existing alerts.

### 6. Inspect Risk Evidence, Submit Review & Verify Audit Trail
1. Open **Alerts**, filter or search (e.g., `TXN-DUP-001`), and click **Inspect**.
2. Review **Detection Evidence**, **Explainable Risk Scoring** (`risk_policy_v1` factor breakdown), and raw JSONB payload.
3. Enter a justification note (e.g., `"Verified duplicate vendor disbursement against AP ledger."`), click **Confirm Alert**, and confirm in the finality prompt.
4. Verify the status updates to **Confirmed**, **Review Audit History** shows `Pending Review -> Confirmed` by `local-reviewer`, and **Audit Trail** (`/audit-logs`) displays the persisted log entry.

### 7. Dashboard Analytics & CSV Export
1. Return to **Overview** and verify KPI cards, **Review Queue Status** (`pending`, `confirmed`, `dismissed`), **Alert Type Distribution**, and **Risk Severity Distribution** match the database state.
2. On **Alerts**, filter by `status = Confirmed` and click **Export CSV (All Matching)** (or curl `GET /api/v1/reports/alerts.csv?status=confirmed`) to download the formula-injection-safe report.

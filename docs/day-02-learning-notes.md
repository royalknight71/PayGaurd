# PayGuard — Day 2 Learning & Interview Notes

This guide explains how PayGuard's Day 2 CSV ingestion pipeline actually works in code (`internal/ingestion`, `internal/http/handlers/ingestion.go`) and prepares you for SDE Intern / SDE-1 interview questions on data ingestion, financial correctness, and concurrency.

---

## Part 1: Core Concepts in Day 2 Implementation

### 1. Complete Upload Request Lifecycle
When a client calls `POST /api/v1/transactions/import`:
1. **Middleware:** `RequestLogger` starts a timer and wraps `http.ResponseWriter` in `statusRecorder`; `Recover` sets up panic safety.
2. **HTTP Handler (`IngestionHandler.ImportTransactions`):**
   - Verifies `Content-Type` is `multipart/form-data` (`415` otherwise).
   - Wraps `r.Body` in `http.MaxBytesReader` (`5 MiB + 256 KiB`), parses multipart form (`r.ParseMultipartForm`), extracts the `"file"` part (`400` if missing), and reads at most `5 MiB + 1` bytes via `io.LimitReader` (`413` if exceeded).
   - Creates a bounded `25s` context timeout and calls `Service.ImportCSV`.
3. **CSV Parser (`ParseCSV`):** Strips an optional UTF-8 BOM, verifies valid UTF-8, rejects empty/header-only/malformed files (`400`) or `> 10,000` records (`413`) before touching PostgreSQL.
4. **Service (`Service.ImportCSV`):** Computes SHA-256 `file_hash`, sanitizes filename, runs `ValidateAndNormalizeRow` per record, enforces a first-valid-record policy within the CSV, and sorts unique valid candidates by `external_transaction_id`.
5. **PostgreSQL Repository (`PostgresRepository.PersistBatch`):** Starts a `READ COMMITTED` transaction, runs `INSERT ... ON CONFLICT (file_hash) DO NOTHING`, handles replays (`200 OK`) or inserts candidates with `ON CONFLICT (external_transaction_id) DO NOTHING`, classifies DB collisions, updates batch counts, and commits (`201 Created`).

### 2. Multipart Form-Data (`multipart/form-data`)
Unlike `application/json`, file uploads use `multipart/form-data`, where the HTTP body contains boundary-separated parts (headers like `Content-Disposition: form-data; name="file"; filename="valid.csv"` plus raw file bytes). Because boundaries and headers add extra bytes, PayGuard reserves `MaxMultipartOverheadBytes` (`256 KiB`) on top of `MaxCSVFileBytes` (`5 MiB`), and calls `r.MultipartForm.RemoveAll()` in `defer` so any temporary files are cleaned up. Untrusted client filenames are sanitized (`sanitizeFilename`) and never used as filesystem paths.

### 3. CSV Parsing (`encoding/csv`)
PayGuard uses Go's `encoding/csv.NewReader` with `FieldsPerRecord = 7` (matching the 7 expected columns) instead of `strings.Split(line, ",")`. This automatically handles quoted fields containing commas (`"Alpha Supplies, Pvt. Ltd."`) and multiline quoted values while counting **logical CSV record numbers** (header = `1`, first data row = `2`). Structural errors (`csv.ErrFieldCount`, unclosed quotes, invalid UTF-8) fail at the file level (`400`) without creating a batch.

### 4. Data Validation (`ValidateAndNormalizeRow`)
Each parsed record is checked for:
- Non-empty trimmed strings within PostgreSQL `VARCHAR` rune limits (`128` for `external_transaction_id`/`invoice_reference`, `64` for `vendor_id`, `255` for `vendor_name`).
- No NUL (`\x00`) or unsupported control characters (`< 0x20` or `0x7F`, while allowing `\n`, `\r`, `\t` inside quoted `vendor_name`).
- Strict `INR` currency (trimmed & uppercased).
- RFC3339 timestamp with explicit timezone (`time.RFC3339Nano`), converted to UTC, and rejecting sub-microsecond precision (`ts.Nanosecond()%1000 != 0`) so Go comparisons match PostgreSQL `TIMESTAMPTZ` (microsecond resolution) exactly.

### 5. Data Normalization (`NormalizeInvoiceReference` & Timestamp UTC)
- **Invoices:** Trims whitespace, converts to uppercase, and strips whitespace plus `-`, `_`, and `/` while preserving leading zeros (`"inv_0042"` -> `"INV0042"`). Original `invoice_reference` and `normalized_invoice_reference` are stored separately so audit evidence is never lost.
- **Timestamps:** `"2026-12-01T16:00:00+05:30"` and `"2026-12-01T10:30:00Z"` both normalize to `2026-12-01T10:30:00Z`, allowing consistent cross-timezone identity comparison.

### 6. Integer Financial Amount Parsing (`ParseAmountMinor`)
`ParseAmountMinor` converts rupee strings directly into `int64` paise (`1 INR = 100 paise`) using digit-by-digit integer math—zero `float32`/`float64` usage. Before multiplying or adding, it checks `rupees > (math.MaxInt64-digit)/10` and `rupees > (math.MaxInt64-paise)/100` to prevent silent integer overflow. Zero, negative values, commas, scientific notation (`1e5`), `NaN`/`Inf`, and `> 2` decimal places are rejected.

### 7. SHA-256 Hashing (`ComputeSHA256Hex`)
Uses `crypto/sha256` and `encoding/hex` over the raw uploaded bytes (`data`) to produce a 64-character lowercase hex digest stored in `ingestion_batches.file_hash`. Filenames, upload times, and random salts are excluded so uploading the identical file under a new name produces the exact same hash.

### 8. Idempotency
Uploading the same CSV file twice produces the same database state as uploading it once:
- First upload creates batch `id = 1`, inserts valid transactions, and returns `201 Created` (`replayed: false`).
- Second upload of the same bytes detects the existing `file_hash`, creates zero new batches or transactions, and returns `200 OK` (`replayed: true`) with persisted batch counts.

### 9. Database Unique Constraints
PostgreSQL enforces two distinct technical uniqueness rules:
- `uq_ingestion_batches_file_hash` (`UNIQUE (file_hash)`): prevents duplicate file ingestion.
- `uq_transactions_external_id` (`UNIQUE (external_transaction_id)`): prevents importing the same source payment record twice across overlapping files, while **intentionally allowing** different `external_transaction_id`s with identical `(vendor_id, normalized_invoice_reference, amount_minor)` so Day 3 duplicate detection can catch real double payments.

### 10. Race Conditions During Ingestion
Two race conditions can happen under concurrent uploads:
1. **Simultaneous identical file uploads:** Both requests hash the same file. Instead of a racy `SELECT`-then-`INSERT`, both execute `INSERT INTO ingestion_batches ... ON CONFLICT (file_hash) DO NOTHING`. PostgreSQL locks the unique index key for the first transaction until it commits; the second transaction then sees `0` inserted rows and runs `SELECT ... WHERE file_hash = $1` under `READ COMMITTED`, receiving the first transaction's committed batch!
2. **Simultaneous overlapping files in opposite row orders:** File A (`TXN001, TXN002`) and File B (`TXN002, TXN001`) could deadlock if inserted in file order. `Service.ImportCSV` sorts unique valid candidates by `ExternalTransactionID` ascending before DB insertion, ensuring all transactions acquire locks in the same global order.

### 11. PostgreSQL Transactions (`pgx.Tx`)
`PersistBatch` runs inside `pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})`. Why `READ COMMITTED`? Because when a concurrent identical upload waits on `INSERT ... ON CONFLICT DO NOTHING`, `READ COMMITTED` lets the subsequent `SELECT` take a fresh snapshot and see the newly committed batch (whereas `REPEATABLE READ` would freeze the snapshot at transaction start and miss it).

### 12. Commit and Rollback
`defer tx.Rollback(rollbackCtx)` (using a short `2s` background cleanup context) ensures that if any panic, context cancellation, or unexpected SQL error returns early, PostgreSQL rolls back the entire batch and any already-inserted transactions. `tx.Commit(ctx)` only runs after `completeBatch` updates `status = 'completed'` and final counts.

### 13. Partial Record Rejection
A single bad amount or repeated `external_transaction_id` does not abort a valid CSV. Each failed row increments `rejected_rows` and appends a `RowError` (sorted by `record_number`, capped at `100` items with `errors_truncated: true` if exceeded). Because `ON CONFLICT (external_transaction_id) DO NOTHING` is used instead of letting PostgreSQL raise a unique violation error (`23505`), the transaction never enters an aborted (`25P02`) state.

### 14. Parameterized SQL
Every SQL query in `repository.go` uses `$1, $2, ...` bind parameters via `pgx` (`tx.QueryRow(ctx, query, ...)`), completely preventing SQL injection even when CSV text fields contain quotes or semicolons.

### 15. HTTP Status Codes
- `201 Created`: New completed CSV import.
- `200 OK`: Replayed identical file import, or `GET /api/v1/ingestion/batches/{id}` found.
- `400 Bad Request`: Missing `file` field, invalid multipart body, empty/header-only/malformed CSV, invalid UTF-8, or invalid `{id}` path param.
- `404 Not Found`: Unknown ingestion batch ID.
- `413 Payload Too Large`: Request/file exceeds `5 MiB` or `> 10,000` data records.
- `415 Unsupported Media Type`: Request `Content-Type` is not `multipart/form-data`.
- `500 Internal Server Error`: Sanitized generic message on unexpected DB/server errors.

### 16. Context Cancellation
`IngestionHandler` derives bounded contexts (`25s` for import, `5s` for batch GET) from `r.Context()` with `defer cancel()`. If the client disconnects or the deadline expires, `pgx` aborts in-flight queries and `PersistBatch` rolls back cleanly.

### 17. Input Size Limitations
`http.MaxBytesReader` stops reading oversized HTTP bodies at the socket level before allocating unbounded memory, `io.LimitReader(file, MaxCSVFileBytes+1)` caps the CSV part at `5 MiB`, and `ParseCSV` stops immediately at `10,001` data records.

### 18. Time and Space Complexity of Actual Implementation
Let $N$ = number of data rows in the CSV ($N \le 10,000$), $K$ = number of unique valid `external_transaction_id` candidates ($K \le N$), $E$ = number of row errors ($E \le N$), and $B$ = raw CSV byte size ($B \le 5\text{ MiB}$):
- **Time Complexity:**
  - Reading + SHA-256 hashing + `encoding/csv` parsing + row validation: $O(B + N)$ linear in file size and row count.
  - Sorting unique valid candidates by `ExternalTransactionID`: $O(K \log K)$.
  - PostgreSQL persistence: $O(K)$ sequential parameterized `INSERT` queries (plus up to $O(K)$ `SELECT` lookups on `external_transaction_id` conflicts, each $O(\log M)$ via the B-tree unique index on `transactions`, where $M$ is existing table size).
  - Sorting `RowError`s by `RecordNumber`: $O(E \log E)$.
  - **Overall:** $O(B + N + K \log K + E \log E)$ in Go memory plus $O(K)$ database round-trips inside one transaction. Because $K$ DB round-trips dominate wall-clock latency, this synchronous row-by-row design is bounded to $\le 10,000$ rows.
- **Space Complexity:**
  - $O(B + N)$ in memory: raw `data []byte` ($\le 5\text{ MiB}$), `parsedRows` slice, `seenByExternalID` map, `candidates` slice, and `rowErrors` slice (all bounded by $5\text{ MiB}$ / $10,000$ rows).

---

## Part 2: 18 Fresher-Level Interview Questions & Answers

1. **What happens when the same CSV is uploaded twice?**
   `ComputeSHA256Hex` produces the same 64-char hex digest. In `PersistBatch`, `INSERT INTO ingestion_batches ... ON CONFLICT (file_hash) DO NOTHING` returns zero rows, so the repository fetches the existing completed batch and returns HTTP `200 OK` with `"replayed": true` and persisted counts—without creating a new batch or inserting duplicate transactions.

2. **Why use SHA-256 instead of MD5 or filename matching?**
   Filenames are untrusted and can change when a file is copied (`export.csv` vs `export_copy.csv`), while different files can share the same name (`today.csv`). MD5 has known collision vulnerabilities. SHA-256 is deterministic over exact file bytes and collision-resistant.

3. **Can two different files contain the same transaction?**
   Yes—for example, `week1.csv` and `week1_and_week2.csv` have different SHA-256 hashes. File-level hashing won't catch that overlap, which is why PayGuard also checks `UNIQUE (external_transaction_id)` row-by-row in `transactions`.

4. **Why are financial amounts stored as integers (`int64` paise) instead of floats?**
   IEEE 754 floats (`float64`) cannot represent base-10 decimals like `0.1` or `1250.75` exactly, causing rounding drift and broken equality checks. Storing `amount_minor` as `int64`/`BIGINT` paise and parsing with `ParseAmountMinor` guarantees exact arithmetic.

5. **How do you prevent repeated transaction records?**
   Within a single CSV, `Service.ImportCSV` keeps a `seenByExternalID` map implementing a first-valid-record policy. Across files and concurrent requests, `transactions` enforces `UNIQUE (external_transaction_id)` with `INSERT ... ON CONFLICT (external_transaction_id) DO NOTHING`.

6. **How is a repeated record different from a duplicate payment?**
   A **repeated record** (`DUPLICATE_SOURCE_RECORD`) has the same `external_transaction_id`—it's the same payment event imported twice due to a retry or overlapping export, so ingestion rejects it. A **duplicate payment** has *different* `external_transaction_id`s (`TXN-DUP-001`, `TXN-DUP-002`) for the same vendor, invoice, and amount—meaning two actual payouts may have happened, so ingestion stores both for Day 3 detection.

7. **What happens when two users upload the same file concurrently?**
   Both requests execute `INSERT INTO ingestion_batches ... ON CONFLICT (file_hash) DO NOTHING` inside `READ COMMITTED` transactions. PostgreSQL blocks the second transaction on the `file_hash` unique index until the first commits. Then the second transaction sees zero inserted rows, queries the committed batch, and returns `200 OK` (`replayed: true`), resulting in exactly 1 batch in PostgreSQL.

8. **What happens when a transaction identifier has conflicting financial data?**
   When `external_transaction_id` already exists (either earlier in the same CSV or in PostgreSQL) and `SameFinancialIdentity` returns `false` (e.g., different amount, vendor ID, normalized invoice, currency, or UTC timestamp), PayGuard rejects the new record with `TRANSACTION_ID_CONFLICT` and never overwrites the original transaction.

9. **What happens if the database fails midway through ingestion?**
   Because `PersistBatch` wraps batch creation, transaction inserts, and batch completion in a single `pgx.Tx` with `defer tx.Rollback(...)`, any unexpected DB error rolls back the entire transaction. Zero partial transactions or incomplete batch rows are left behind, so the upload can be safely retried.

10. **Why not use a message queue like Kafka or RabbitMQ?**
    With a `5 MiB` / `10,000`-row MVP cap, synchronous processing inside the Go modular monolith finishes quickly and returns immediate row-level feedback. Adding Kafka/RabbitMQ would introduce broker operations, eventual consistency, and dead-letter complexity with no benefit at MVP scale.

11. **How would you scale the system for larger datasets (e.g., 500,000+ rows)?**
    First, replace row-by-row `INSERT`s with PostgreSQL `COPY` (`pgx.CopyFrom`) or batched inserts into a staging table to cut network round-trips. Second, stream CSV parsing instead of buffering the whole file in memory. Third, move long-running imports to an asynchronous job table/worker pool returning `202 Accepted` with a polling `GET /batches/{id}` endpoint.

12. **Why did you sort valid candidates by `external_transaction_id` before inserting into PostgreSQL?**
    If two concurrent transactions insert overlapping IDs in opposite orders (`TXN1` then `TXN2` vs `TXN2` then `TXN1`), they can acquire unique-index locks in opposite order and deadlock. Sorting candidates ascending ensures consistent global lock ordering.

13. **Why does `INSERT ... ON CONFLICT DO NOTHING` avoid needing PostgreSQL `SAVEPOINT`s?**
    A standard `INSERT` that hits a unique constraint throws SQLSTATE `23505` and puts the whole PostgreSQL transaction into an aborted state (`25P02`) where all further queries fail unless you roll back to a `SAVEPOINT`. `ON CONFLICT DO NOTHING` handles expected uniqueness collisions cleanly without aborting the transaction.

14. **Why did you reject sub-microsecond timestamps in `ValidateAndNormalizeRow`?**
    PostgreSQL `TIMESTAMPTZ` stores microsecond precision (`1e-6` s), whereas Go `time.Time` supports nanoseconds (`1e-9` s). Rejecting sub-microsecond precision guarantees a timestamp stored in PostgreSQL equals the in-memory `time.Time` during `SameFinancialIdentity` checks without silent truncation.

15. **Why is `RequestLogger` safe with `http.MaxBytesReader` and `io.LimitReader`?**
    `http.MaxBytesReader` enforces a cap at the HTTP body reader level before `ParseMultipartForm` reads unbounded bytes, while `io.LimitReader(file, MaxCSVFileBytes+1)` caps the CSV part itself. Both return controlled `413` responses without crashing the server with OOM.

16. **Why do you separate `ParseCSV` (file-level errors) from `ValidateAndNormalizeRow` (row-level errors)?**
    Structural errors (empty file, wrong headers, broken CSV quotes, invalid UTF-8) make the entire dataset untrustworthy and return `400` without creating a batch. Data errors on one row (e.g., `amount = 0` or `USD`) shouldn't discard 999 valid rows, so they are recorded as `RowError`s under `rejected_rows`.

17. **What happens if `TXN001` appears twice in one file where row 2 has an invalid amount and row 3 is valid?**
    `Service.ImportCSV` applies a **first-valid-record policy**: row 2 fails field validation and is rejected as `INVALID_AMOUNT` without claiming `TXN001`. Row 3 is the first *valid* occurrence of `TXN001`, so it is accepted.

18. **Why does a replayed upload omit the `errors` array in JSON?**
    In the MVP schema, `ingestion_batches` stores summary counts (`total_rows`, `accepted_rows`, `rejected_rows`) rather than individual row-level error payloads. Omitting `errors` on `replayed: true` avoids fabricating or misleading clients about historical row errors.

package ingestion

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/royalknight71/PayGaurd/backend/internal/database"
)

const (
	ingestionTestDBEnvVar   = "PAYGUARD_INGESTION_TEST_DATABASE_URL"
	expectedIngestionTestDB = "payguard_ingestion_test"
)

func verifyAllowedIngestionTestDBName(dbName string) error {
	if dbName == "" || dbName == "payguard" || dbName != expectedIngestionTestDB {
		return fmt.Errorf("refusing destructive test cleanup on database %q: %s must target exact allowlisted database %q", dbName, ingestionTestDBEnvVar, expectedIngestionTestDB)
	}
	return nil
}

func validateIsolatedIngestionTestDSN(rawDSN string) (string, error) {
	trimmed := strings.TrimSpace(rawDSN)
	if trimmed == "" {
		return "", fmt.Errorf("%s is empty", ingestionTestDBEnvVar)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid %s format", ingestionTestDBEnvVar)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return "", fmt.Errorf("%s must use postgres or postgresql scheme (got %q)", ingestionTestDBEnvVar, parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("%s must include a database host", ingestionTestDBEnvVar)
	}
	dbName := strings.TrimPrefix(parsed.Path, "/")
	if err := verifyAllowedIngestionTestDBName(dbName); err != nil {
		return "", err
	}
	return dbName, nil
}

func resetIsolatedIngestionTestTables(ctx context.Context, pool *pgxpool.Pool) error {
	var actualDBName string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&actualDBName); err != nil {
		return fmt.Errorf("verify connected database name: %w", err)
	}
	if err := verifyAllowedIngestionTestDBName(actualDBName); err != nil {
		return err
	}

	var txnsRegClass *string
	if err := pool.QueryRow(ctx, "SELECT to_regclass('public.transactions')").Scan(&txnsRegClass); err != nil || txnsRegClass == nil {
		return fmt.Errorf("test database %q is missing required transactions table (apply migrations 000001 and 000002 first): %v", actualDBName, err)
	}

	if _, err := pool.Exec(ctx, "TRUNCATE TABLE alerts, audit_logs, transactions, ingestion_batches RESTART IDENTITY CASCADE"); err != nil {
		return fmt.Errorf("reset test database tables: %w", err)
	}
	return nil
}

func setupIntegrationTestDB(t *testing.T) (*pgxpool.Pool, *PostgresRepository, *Service) {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv(ingestionTestDBEnvVar))
	if dsn == "" {
		t.Skipf("%s is not set; skipping PostgreSQL integration test", ingestionTestDBEnvVar)
	}

	if _, err := validateIsolatedIngestionTestDSN(dsn); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("failed to connect to isolated ingestion test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := resetIsolatedIngestionTestTables(ctx, pool); err != nil {
		t.Fatal(err)
	}

	repo := NewPostgresRepository(pool)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := NewService(repo, logger)
	return pool, repo, svc
}

func TestValidateIsolatedIngestionTestDSN(t *testing.T) {
	tests := []struct {
		name    string
		dsn     string
		wantErr bool
	}{
		{name: "valid allowlisted ingestion test DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard_ingestion_test?sslmode=disable", wantErr: false},
		{name: "rejects empty dsn", dsn: "", wantErr: true},
		{name: "rejects persistent payguard DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard?sslmode=disable", wantErr: true},
		{name: "rejects detection test DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard_detection_test?sslmode=disable", wantErr: true},
		{name: "rejects generic test DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard_test?sslmode=disable", wantErr: true},
		{name: "rejects missing db name", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/", wantErr: true},
		{name: "rejects wrong scheme", dsn: "mysql://payguard:secret_pw@127.0.0.1:5433/payguard_ingestion_test", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateIsolatedIngestionTestDSN(tc.dsn)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s, got db=%q", tc.name, got)
				}
				if strings.Contains(err.Error(), "secret_pw") {
					t.Fatalf("error leaked password: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != expectedIngestionTestDB {
				t.Fatalf("expected %q, got %q", expectedIngestionTestDB, got)
			}
		})
	}
}

func TestPostgresIntegration_ValidMixedDuplicateConflictAndReplay(t *testing.T) {
	pool, repo, svc := setupIntegrationTestDB(t)
	ctx := context.Background()

	// 1. Valid upload persists transactions and batch counts.
	file1 := validCSVHeader +
		"TXN-IT-001,V001,Alpha Supplies,INV-101,5000.00,INR,2026-12-01T10:30:00Z\n" +
		"TXN-IT-002,V001,Alpha Supplies,INV-101,5000.00,INR,2026-12-01T10:30:00Z\n"

	res1, err := svc.ImportCSV(ctx, "batch1.csv", []byte(file1))
	if err != nil {
		t.Fatalf("batch1 import failed: %v", err)
	}
	if res1.Replayed || res1.AcceptedRows != 2 || res1.RejectedRows != 0 || res1.TotalRows != 2 {
		t.Fatalf("unexpected batch1 result: %+v", res1)
	}

	// Verify distinct IDs with identical financial attributes coexist in DB.
	var txnCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM transactions").Scan(&txnCount); err != nil {
		t.Fatalf("count transactions: %v", err)
	}
	if txnCount != 2 {
		t.Fatalf("expected 2 persisted transactions, got %d", txnCount)
	}

	// Verify GetBatchByID matches persisted counts.
	batch1, err := repo.GetBatchByID(ctx, res1.BatchID)
	if err != nil {
		t.Fatalf("GetBatchByID failed: %v", err)
	}
	if batch1.AcceptedRows != 2 || batch1.Status != BatchStatusCompleted || batch1.CompletedAt == nil {
		t.Errorf("unexpected persisted batch1 metadata: %+v", batch1)
	}

	// 2. Re-uploading identical file bytes replays existing batch without inserting rows.
	replayRes, err := svc.ImportCSV(ctx, "renamed_copy.csv", []byte(file1))
	if err != nil {
		t.Fatalf("replay import failed: %v", err)
	}
	if !replayRes.Replayed || replayRes.BatchID != res1.BatchID || replayRes.AcceptedRows != 2 {
		t.Fatalf("unexpected replay result: %+v", replayRes)
	}

	var batchCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingestion_batches").Scan(&batchCount); err != nil {
		t.Fatalf("count batches: %v", err)
	}
	if batchCount != 1 {
		t.Fatalf("expected 1 batch after replay, got %d", batchCount)
	}

	// 3. Cross-file repeated source record + conflicting identifier + new record.
	file2 := validCSVHeader +
		"TXN-IT-001,V001,Alpha Supplies Pvt Ltd,inv_101,5000.00,INR,2026-12-01T16:00:00+05:30\n" + // repeated source record
		"TXN-IT-002,V001,Alpha Supplies,INV-101,8500.00,INR,2026-12-01T10:30:00Z\n" + // conflicting amount
		"TXN-IT-003,V002,Beta Tech,INV-202,1250.75,INR,2026-12-02T09:00:00Z\n" // new valid record

	res2, err := svc.ImportCSV(ctx, "batch2.csv", []byte(file2))
	if err != nil {
		t.Fatalf("batch2 import failed: %v", err)
	}
	if res2.TotalRows != 3 || res2.AcceptedRows != 1 || res2.RejectedRows != 2 {
		t.Fatalf("unexpected batch2 counts: %+v", res2)
	}
	if res2.Errors == nil || len(*res2.Errors) != 2 {
		t.Fatalf("expected 2 row errors, got %+v", res2.Errors)
	}
	if (*res2.Errors)[0].Code != ErrCodeDuplicateSourceRecord || (*res2.Errors)[1].Code != ErrCodeTransactionIDConflict {
		t.Errorf("unexpected error codes: %+v", *res2.Errors)
	}

	// Ensure TXN-IT-002 was NOT overwritten by conflicting record.
	var storedAmount int64
	if err := pool.QueryRow(ctx, "SELECT amount_minor FROM transactions WHERE external_transaction_id = 'TXN-IT-002'").Scan(&storedAmount); err != nil {
		t.Fatalf("query TXN-IT-002: %v", err)
	}
	if storedAmount != 500000 {
		t.Fatalf("expected original amount_minor 500000 preserved, got %d", storedAmount)
	}

	// Verify unknown batch returns ErrBatchNotFound.
	if _, err := repo.GetBatchByID(ctx, 99999); !errors.Is(err, ErrBatchNotFound) {
		t.Fatalf("expected ErrBatchNotFound, got %v", err)
	}
}

func TestPostgresIntegration_ConcurrentSameFileUpload(t *testing.T) {
	pool, _, svc := setupIntegrationTestDB(t)
	ctx := context.Background()

	csvBytes := []byte(validCSVHeader +
		"TXN-CONC-1,V001,Alpha,INV-1,1000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-CONC-2,V002,Beta,INV-2,2000.00,INR,2026-12-01T11:00:00Z\n")

	const workers = 8
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	results := make([]ImportResult, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			results[idx], errs[idx] = svc.ImportCSV(ctx, fmt.Sprintf("concurrent_%d.csv", idx), csvBytes)
		}(i)
	}

	close(startGate)
	wg.Wait()

	freshCount := 0
	replayCount := 0
	var batchID int64
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if batchID == 0 {
			batchID = results[i].BatchID
		} else if results[i].BatchID != batchID {
			t.Errorf("worker %d got different batch_id %d vs %d", i, results[i].BatchID, batchID)
		}
		if results[i].Replayed {
			replayCount++
		} else {
			freshCount++
		}
	}

	if freshCount != 1 || replayCount != workers-1 {
		t.Fatalf("expected 1 fresh and %d replayed, got fresh=%d replay=%d", workers-1, freshCount, replayCount)
	}

	var batchRows, txnRows int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingestion_batches").Scan(&batchRows); err != nil {
		t.Fatalf("count batches: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM transactions").Scan(&txnRows); err != nil {
		t.Fatalf("count transactions: %v", err)
	}
	if batchRows != 1 || txnRows != 2 {
		t.Fatalf("expected 1 batch and 2 transactions, got batches=%d txns=%d", batchRows, txnRows)
	}
}

func TestPostgresIntegration_ConcurrentOverlappingFiles(t *testing.T) {
	pool, _, svc := setupIntegrationTestDB(t)
	ctx := context.Background()

	var b1, b2 strings.Builder
	b1.WriteString(validCSVHeader)
	b2.WriteString(validCSVHeader)

	for i := 1; i <= 10; i++ {
		b1.WriteString(fmt.Sprintf("TXN-OVL-%02d,V001,Alpha,INV-%02d,1000.00,INR,2026-12-01T10:00:00Z\n", i, i))
	}
	// Reverse order + 1 unique row (TXN-OVL-11) to test deadlock avoidance and overlapping conflict accuracy.
	for i := 10; i >= 1; i-- {
		b2.WriteString(fmt.Sprintf("TXN-OVL-%02d,V001,Alpha,INV-%02d,1000.00,INR,2026-12-01T10:00:00Z\n", i, i))
	}
	b2.WriteString("TXN-OVL-11,V001,Alpha,INV-11,1000.00,INR,2026-12-01T10:00:00Z\n")

	var wg sync.WaitGroup
	startGate := make(chan struct{})
	var res1, res2 ImportResult
	var err1, err2 error

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-startGate
		res1, err1 = svc.ImportCSV(ctx, "overlap1.csv", []byte(b1.String()))
	}()
	go func() {
		defer wg.Done()
		<-startGate
		res2, err2 = svc.ImportCSV(ctx, "overlap2.csv", []byte(b2.String()))
	}()

	close(startGate)
	wg.Wait()

	if err1 != nil || err2 != nil {
		t.Fatalf("concurrent overlapping imports failed: err1=%v err2=%v", err1, err2)
	}

	if res1.AcceptedRows+res2.AcceptedRows != 11 {
		t.Fatalf("expected exactly 11 unique transactions accepted across both batches, got %d + %d", res1.AcceptedRows, res2.AcceptedRows)
	}

	var txnRows int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM transactions").Scan(&txnRows); err != nil {
		t.Fatalf("count transactions: %v", err)
	}
	if txnRows != 11 {
		t.Fatalf("expected 11 transactions in database, got %d", txnRows)
	}
}

func TestPostgresIntegration_RollbackOnUnexpectedFailure(t *testing.T) {
	pool, repo, _ := setupIntegrationTestDB(t)
	ctx := context.Background()

	// Trigger a CHECK constraint failure at completeBatch (TotalRows = -1) AFTER a valid transaction insert
	// to verify PostgreSQL rolls back the entire transaction atomically.
	_, err := repo.PersistBatch(ctx, PersistBatchInput{
		OriginalFilename: "rollback_test.csv",
		FileHash:         strings.Repeat("b", 64),
		TotalRows:        -1,
		PreRejectedCount: 0,
		Candidates: []ValidatedTransaction{
			{
				RecordNumber:               2,
				ExternalTransactionID:      "TXN-RB-001",
				VendorID:                   "V001",
				VendorName:                 "Alpha",
				InvoiceReference:           "INV-1",
				NormalizedInvoiceReference: "INV1",
				AmountMinor:                10000,
				Currency:                   "INR",
				TransactionTimestamp:       time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
			},
		},
	})
	if err == nil {
		t.Fatal("expected error from invalid batch row count constraint, got nil")
	}

	var batchRows, txnRows int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingestion_batches").Scan(&batchRows); err != nil {
		t.Fatalf("count batches: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM transactions").Scan(&txnRows); err != nil {
		t.Fatalf("count transactions: %v", err)
	}
	if batchRows != 0 || txnRows != 0 {
		t.Fatalf("expected full rollback (0 batches, 0 txns), got batches=%d txns=%d", batchRows, txnRows)
	}
}

func TestPostgresIntegration_ListTransactionsAndBatches(t *testing.T) {
	_, repo, svc := setupIntegrationTestDB(t)
	ctx := context.Background()

	// Empty DB returns non-nil empty slices and zero totals.
	emptyTxns, err := svc.ListTransactions(ctx, TransactionListQuery{Limit: 20, Offset: 0})
	if err != nil {
		t.Fatalf("empty ListTransactions failed: %v", err)
	}
	if emptyTxns.Total != 0 || len(emptyTxns.Transactions) != 0 {
		t.Fatalf("expected empty transactions, got %+v", emptyTxns)
	}

	emptyBatches, err := svc.ListBatches(ctx, BatchListQuery{Limit: 20, Offset: 0})
	if err != nil {
		t.Fatalf("empty ListBatches failed: %v", err)
	}
	if emptyBatches.Total != 0 || len(emptyBatches.Batches) != 0 {
		t.Fatalf("expected empty batches, got %+v", emptyBatches)
	}

	// Import 2 batches, including an amount exceeding JS Number.MAX_SAFE_INTEGER (9007199254740991).
	csv1 := validCSVHeader +
		"TXN-LIST-001,V-ALPHA,Alpha 100% Corp,INV-001,5000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-LIST-002,V-BETA,Beta Logistics,INV-002,1250.75,INR,2026-12-02T10:00:00Z\n"
	if _, err := svc.ImportCSV(ctx, "first_batch.csv", []byte(csv1)); err != nil {
		t.Fatalf("import batch 1 failed: %v", err)
	}

	csv2 := validCSVHeader +
		"TXN-LIST-003,V-GAMMA,Gamma Enterprise,INV-003,90071992547409.99,INR,2026-12-03T10:00:00Z\n"
	if _, err := svc.ImportCSV(ctx, "second_batch.csv", []byte(csv2)); err != nil {
		t.Fatalf("import batch 2 failed: %v", err)
	}

	page1, err := svc.ListTransactions(ctx, TransactionListQuery{Limit: 2, Offset: 0})
	if err != nil {
		t.Fatalf("ListTransactions page 1 failed: %v", err)
	}
	if page1.Total != 3 || len(page1.Transactions) != 2 {
		t.Fatalf("expected total=3, len=2; got total=%d len=%d", page1.Total, len(page1.Transactions))
	}
	if page1.Transactions[0].ExternalTransactionID != "TXN-LIST-003" || page1.Transactions[0].AmountMinor != "9007199254740999" {
		t.Fatalf("expected newest transaction with exact 64-bit amount string, got %+v", page1.Transactions[0])
	}

	page2, err := svc.ListTransactions(ctx, TransactionListQuery{Limit: 2, Offset: 2})
	if err != nil {
		t.Fatalf("ListTransactions page 2 failed: %v", err)
	}
	if page2.Total != 3 || len(page2.Transactions) != 1 || page2.Transactions[0].ExternalTransactionID != "TXN-LIST-001" {
		t.Fatalf("unexpected page 2: %+v", page2)
	}

	// Literal '%' in search must not match unrelated vendors.
	searchPercent, err := svc.ListTransactions(ctx, TransactionListQuery{Limit: 20, Offset: 0, Search: "100%"})
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if searchPercent.Total != 1 || len(searchPercent.Transactions) != 1 || searchPercent.Transactions[0].ExternalTransactionID != "TXN-LIST-001" {
		t.Fatalf("expected only TXN-LIST-001 for '100%%', got %+v", searchPercent)
	}

	// Batch pagination.
	batchPage1, err := repo.ListBatches(ctx, BatchListQuery{Limit: 1, Offset: 0})
	if err != nil {
		t.Fatalf("ListBatches page 1 failed: %v", err)
	}
	if batchPage1.Total != 2 || len(batchPage1.Batches) != 1 || batchPage1.Batches[0].OriginalFilename != "second_batch.csv" {
		t.Fatalf("unexpected batch page 1: %+v", batchPage1)
	}
}

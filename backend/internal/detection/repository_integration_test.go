package detection

import (
	"context"
	"encoding/json"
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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/royalknight71/PayGaurd/backend/internal/database"
	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

const (
	testCSVHeader           = "external_transaction_id,vendor_id,vendor_name,invoice_reference,amount,currency,transaction_timestamp\n"
	detectionTestDBEnvVar   = "PAYGUARD_DETECTION_TEST_DATABASE_URL"
	expectedDetectionTestDB = "payguard_detection_test"
)

func verifyAllowedDetectionTestDBName(dbName string) error {
	if dbName == "" || dbName == "payguard" || dbName != expectedDetectionTestDB {
		return fmt.Errorf("refusing destructive test cleanup on database %q: %s must target exact allowlisted database %q", dbName, detectionTestDBEnvVar, expectedDetectionTestDB)
	}
	return nil
}

func validateIsolatedDetectionTestDSN(rawDSN string) (string, error) {
	trimmed := strings.TrimSpace(rawDSN)
	if trimmed == "" {
		return "", fmt.Errorf("%s is empty", detectionTestDBEnvVar)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid %s format", detectionTestDBEnvVar)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return "", fmt.Errorf("%s must use postgres or postgresql scheme (got %q)", detectionTestDBEnvVar, parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("%s must include a database host", detectionTestDBEnvVar)
	}
	dbName := strings.TrimPrefix(parsed.Path, "/")
	if err := verifyAllowedDetectionTestDBName(dbName); err != nil {
		return "", err
	}
	return dbName, nil
}

func resetIsolatedDetectionTestTables(ctx context.Context, pool *pgxpool.Pool) error {
	var actualDBName string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&actualDBName); err != nil {
		return fmt.Errorf("verify connected database name: %w", err)
	}
	if err := verifyAllowedDetectionTestDBName(actualDBName); err != nil {
		return err
	}

	var alertsRegClass *string
	if err := pool.QueryRow(ctx, "SELECT to_regclass('public.alerts')").Scan(&alertsRegClass); err != nil || alertsRegClass == nil {
		return fmt.Errorf("test database %q is missing required alerts table (apply migrations 000001 and 000002 first): %v", actualDBName, err)
	}

	if _, err := pool.Exec(ctx, "TRUNCATE TABLE alerts, audit_logs, transactions, ingestion_batches RESTART IDENTITY CASCADE"); err != nil {
		return fmt.Errorf("reset test database tables: %w", err)
	}
	return nil
}

func setupDetectionIntegrationDB(t *testing.T) (*pgxpool.Pool, *PostgresRepository, *Service, *ingestion.Service) {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv(detectionTestDBEnvVar))
	if dsn == "" {
		t.Skipf("%s is not set; skipping PostgreSQL integration test", detectionTestDBEnvVar)
	}

	if _, err := validateIsolatedDetectionTestDSN(dsn); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("failed to connect to isolated detection test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := resetIsolatedDetectionTestTables(ctx, pool); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := NewPostgresRepository(pool)
	svc := NewService(repo, logger)
	ingRepo := ingestion.NewPostgresRepository(pool)
	ingSvc := ingestion.NewService(ingRepo, logger)
	return pool, repo, svc, ingSvc
}

func TestValidateIsolatedDetectionTestDSN(t *testing.T) {
	tests := []struct {
		name    string
		dsn     string
		wantErr bool
	}{
		{name: "valid allowlisted detection test DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard_detection_test?sslmode=disable", wantErr: false},
		{name: "rejects empty dsn", dsn: "", wantErr: true},
		{name: "rejects persistent payguard DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard?sslmode=disable", wantErr: true},
		{name: "rejects ingestion test DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard_ingestion_test?sslmode=disable", wantErr: true},
		{name: "rejects generic test DB", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/payguard_test?sslmode=disable", wantErr: true},
		{name: "rejects missing db name", dsn: "postgres://payguard:secret_pw@127.0.0.1:5433/", wantErr: true},
		{name: "rejects wrong scheme", dsn: "mysql://payguard:secret_pw@127.0.0.1:5433/payguard_detection_test", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateIsolatedDetectionTestDSN(tc.dsn)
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
			if got != expectedDetectionTestDB {
				t.Fatalf("expected %q, got %q", expectedDetectionTestDB, got)
			}
		})
	}
}

func TestPostgresIntegration_ExactDuplicateDetectionIdempotencyAndListing(t *testing.T) {
	pool, _, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	// Batch 1: two duplicate groups (Group A: identical format, Group B: normalized format) + unrelated row.
	csvBatch1 := testCSVHeader +
		"TXN-DUP-001,VND-301,Horizon Security Services,INV-8801,25000.00,INR,2026-12-05T09:00:00Z\n" +
		"TXN-DUP-002,VND-301,Horizon Security Services,INV-8801,25000.00,INR,2026-12-05T09:05:00Z\n" +
		"TXN-DUP-003,VND-302,Kaveri Facility Care,INV-9902,14500.50,INR,2026-12-06T10:00:00Z\n" +
		"TXN-DUP-004,VND-302,Kaveri Facility Care,inv/9902,14500.50,INR,2026-12-06T11:30:00Z\n" +
		"TXN-UNQ-001,VND-303,Unique Vendor,INV-7777,900.00,INR,2026-12-06T12:00:00Z\n"

	if _, err := ingSvc.ImportCSV(ctx, "batch1.csv", []byte(csvBatch1)); err != nil {
		t.Fatalf("batch1 import failed: %v", err)
	}

	// 1. First detection run creates 2 pending exact_duplicate alerts.
	run1, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("first detection run failed: %v", err)
	}
	if run1.Status != DetectionStatusCompleted ||
		run1.TransactionsScanned != 5 ||
		run1.DuplicateGroups != 2 ||
		run1.CandidatePairs != 2 ||
		run1.AlertsCreated != 2 ||
		run1.AlertsAlreadyExisting != 0 {
		t.Fatalf("unexpected run1 summary: %+v", run1)
	}

	// Verify DB alert rows defaults (pending, risk_score=80, severity=high, rule_code IS NULL).
	var pendingCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM alerts
		WHERE alert_type = 'exact_duplicate'
		  AND status = 'pending'
		  AND risk_score = 80
		  AND severity = 'high'
		  AND rule_code IS NULL
	`).Scan(&pendingCount); err != nil {
		t.Fatalf("verify alerts in DB: %v", err)
	}
	if pendingCount != 2 {
		t.Fatalf("expected 2 pending exact_duplicate alerts, got %d", pendingCount)
	}

	// 2. Repeated run is idempotent: 0 created, 2 skipped.
	run2, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("second detection run failed: %v", err)
	}
	if run2.AlertsCreated != 0 || run2.AlertsAlreadyExisting != 2 || run2.CandidatePairs != 2 {
		t.Fatalf("unexpected run2 summary: %+v", run2)
	}

	// 3. Preserve reviewed statuses (confirmed and dismissed) on rerun.
	var firstAlertUpdatedAt, secondAlertUpdatedAt time.Time
	if err := pool.QueryRow(ctx, `
		UPDATE alerts
		SET status = 'confirmed', risk_score = 95, reason = 'Confirmed by AP analyst', updated_at = updated_at - INTERVAL '1 hour'
		WHERE id = 1
		RETURNING updated_at
	`).Scan(&firstAlertUpdatedAt); err != nil {
		t.Fatalf("confirm alert 1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		UPDATE alerts
		SET status = 'dismissed', updated_at = updated_at - INTERVAL '2 hours'
		WHERE id = 2
		RETURNING updated_at
	`).Scan(&secondAlertUpdatedAt); err != nil {
		t.Fatalf("dismiss alert 2: %v", err)
	}

	run3, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("third detection run failed: %v", err)
	}
	if run3.AlertsCreated != 0 || run3.AlertsAlreadyExisting != 2 {
		t.Fatalf("unexpected run3 summary: %+v", run3)
	}

	var status1, reason1, status2 string
	var score1 int16
	var gotUpdated1, gotUpdated2 time.Time
	if err := pool.QueryRow(ctx, "SELECT status, risk_score, reason, updated_at FROM alerts WHERE id = 1").Scan(&status1, &score1, &reason1, &gotUpdated1); err != nil {
		t.Fatalf("query alert 1: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT status, updated_at FROM alerts WHERE id = 2").Scan(&status2, &gotUpdated2); err != nil {
		t.Fatalf("query alert 2: %v", err)
	}
	if status1 != AlertStatusConfirmed || score1 != 95 || reason1 != "Confirmed by AP analyst" || !gotUpdated1.Equal(firstAlertUpdatedAt) {
		t.Fatalf("alert 1 review state was mutated: status=%s score=%d reason=%q", status1, score1, reason1)
	}
	if status2 != AlertStatusDismissed || !gotUpdated2.Equal(secondAlertUpdatedAt) {
		t.Fatalf("alert 2 review state was mutated: status=%s", status2)
	}

	// 4. Cross-batch + 3rd matching transaction for Group A -> generates 2 new pairs (total 3 for Group A).
	csvBatch2 := testCSVHeader +
		"TXN-DUP-005,VND-301,Horizon Security Services Ltd,inv_8801,25000.00,INR,2026-12-08T14:00:00Z\n"
	if _, err := ingSvc.ImportCSV(ctx, "batch2.csv", []byte(csvBatch2)); err != nil {
		t.Fatalf("batch2 import failed: %v", err)
	}

	run4, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("fourth detection run failed: %v", err)
	}
	// Group A now has 3 transactions (3 pairs, 1 already existing + 2 new); Group B has 2 transactions (1 already existing).
	if run4.TransactionsScanned != 6 || run4.DuplicateGroups != 2 || run4.CandidatePairs != 4 || run4.AlertsCreated != 2 || run4.AlertsAlreadyExisting != 2 {
		t.Fatalf("unexpected run4 summary: %+v", run4)
	}

	// 5. Reversed transaction pair protection via uq_alerts_pair_type:
	// Insert two matching transactions, manually pre-insert alert in reversed order (maxID, minID),
	// then run detection which proposes (minID, maxID). DB must prevent duplicate alert creation.
	csvBatch3 := testCSVHeader +
		"TXN-REV-001,VND-909,Reversed Pair Co,INV-REV1,5500.00,INR,2026-12-09T10:00:00Z\n" +
		"TXN-REV-002,VND-909,Reversed Pair Co,INV-REV1,5500.00,INR,2026-12-09T10:05:00Z\n"
	if _, err := ingSvc.ImportCSV(ctx, "batch3.csv", []byte(csvBatch3)); err != nil {
		t.Fatalf("batch3 import failed: %v", err)
	}

	var revID1, revID2 int64
	if err := pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-REV-001'").Scan(&revID1); err != nil {
		t.Fatalf("lookup revID1: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-REV-002'").Scan(&revID2); err != nil {
		t.Fatalf("lookup revID2: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO alerts (transaction_id, related_transaction_id, alert_type, risk_score, severity, reason, detection_details, status)
		VALUES ($1, $2, 'exact_duplicate', 80, 'high', 'Pre-existing reversed alert', '{}'::jsonb, 'confirmed')
	`, revID2, revID1); err != nil {
		t.Fatalf("seed reversed alert: %v", err)
	}

	run5, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("fifth detection run failed: %v", err)
	}
	if run5.CandidatePairs != 5 || run5.AlertsCreated != 0 || run5.AlertsAlreadyExisting != 5 {
		t.Fatalf("expected reversed pair to be skipped as existing, got %+v", run5)
	}

	// 6. Verify bounded pagination & JOINed external transaction IDs via ListAlerts.
	page1, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 3, Offset: 0, AlertType: AlertTypeExactDuplicate})
	if err != nil {
		t.Fatalf("ListAlerts page1 failed: %v", err)
	}
	page2, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 3, Offset: 3, AlertType: AlertTypeExactDuplicate})
	if err != nil {
		t.Fatalf("ListAlerts page2 failed: %v", err)
	}
	if len(page1.Alerts) != 3 || len(page2.Alerts) != 2 {
		t.Fatalf("expected 3 + 2 alerts across pages, got %d + %d", len(page1.Alerts), len(page2.Alerts))
	}
	if page1.Alerts[0].ID <= page1.Alerts[1].ID || page1.Alerts[2].ID <= page2.Alerts[0].ID {
		t.Fatalf("expected stable descending alert IDs across pages")
	}
	for _, a := range append(page1.Alerts, page2.Alerts...) {
		if a.ExternalTransactionID == "" || a.RelatedExternalTransactionID == nil || *a.RelatedExternalTransactionID == "" {
			t.Errorf("missing external transaction IDs in alert %+v", a)
		}
		if !json.Valid(a.DetectionDetails) {
			t.Errorf("invalid detection_details JSON in alert %d", a.ID)
		}
	}
}

func TestPostgresIntegration_ConcurrentDetection(t *testing.T) {
	pool, _, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	// 4 matching transactions -> 6 unique unordered candidate pairs.
	csvBytes := []byte(testCSVHeader +
		"TXN-CONC-1,VND-700,Concurrent Co,INV-700,1000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-CONC-2,VND-700,Concurrent Co,INV-700,1000.00,INR,2026-12-01T10:01:00Z\n" +
		"TXN-CONC-3,VND-700,Concurrent Co,inv/700,1000.00,INR,2026-12-01T10:02:00Z\n" +
		"TXN-CONC-4,VND-700,Concurrent Co,inv_700,1000.00,INR,2026-12-01T10:03:00Z\n" +
		"TXN-CONC-5,VND-701,Other Co,INV-701,2000.00,INR,2026-12-01T10:04:00Z\n")

	if _, err := ingSvc.ImportCSV(ctx, "concurrent_seed.csv", csvBytes); err != nil {
		t.Fatalf("seed import failed: %v", err)
	}

	const workers = 8
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	summaries := make([]DetectionSummary, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			summaries[idx], errs[idx] = svc.RunExactDuplicateDetection(ctx)
		}(i)
	}

	close(startGate)
	wg.Wait()

	totalCreated := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if summaries[i].CandidatePairs != 6 {
			t.Fatalf("worker %d expected 6 candidate pairs, got %+v", i, summaries[i])
		}
		if summaries[i].AlertsCreated+summaries[i].AlertsAlreadyExisting != 6 {
			t.Fatalf("worker %d count mismatch: %+v", i, summaries[i])
		}
		totalCreated += summaries[i].AlertsCreated
	}

	var alertCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&alertCount); err != nil {
		t.Fatalf("count alerts: %v", err)
	}
	if alertCount != 6 {
		t.Fatalf("expected exactly 6 persisted alerts, got %d", alertCount)
	}
	if totalCreated != 6 {
		t.Fatalf("expected sum of AlertsCreated across workers to be 6, got %d", totalCreated)
	}
}

func TestPostgresIntegration_RollbackOnPersistenceFailure(t *testing.T) {
	pool, repo, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	csvBytes := []byte(testCSVHeader +
		"TXN-RB-1,VND-800,Alpha,INV-800,1000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-RB-2,VND-800,Alpha,INV-800,1000.00,INR,2026-12-01T10:01:00Z\n" +
		"TXN-RB-3,VND-801,Beta,INV-801,2000.00,INR,2026-12-01T10:02:00Z\n" +
		"TXN-RB-4,VND-801,Beta,INV-801,2000.00,INR,2026-12-01T10:03:00Z\n")

	if _, err := ingSvc.ImportCSV(ctx, "rollback_seed.csv", csvBytes); err != nil {
		t.Fatalf("seed import failed: %v", err)
	}

	// Commit 1 existing alert manually on (TXN-RB-1, TXN-RB-2).
	var id1, id2, id3, id4 int64
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-RB-1'").Scan(&id1)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-RB-2'").Scan(&id2)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-RB-3'").Scan(&id3)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-RB-4'").Scan(&id4)

	validFirst, err := BuildExactDuplicateAlert(DuplicateCandidate{
		FirstTransactionID:  id1,
		SecondTransactionID: id2,
		Key:                 DuplicateKey{VendorID: "VND-800", NormalizedInvoiceReference: "INV800", Currency: "INR", AmountMinor: 100000},
	})
	if err != nil {
		t.Fatalf("build first alert: %v", err)
	}
	if _, err := repo.PersistExactDuplicateAlerts(ctx, []AlertToPersist{validFirst}); err != nil {
		t.Fatalf("seed committed alert failed: %v", err)
	}

	// Attempt transactional batch containing valid new alert (id3, id4) followed by invalid FK (id3, 999999999).
	validNew, err := BuildExactDuplicateAlert(DuplicateCandidate{
		FirstTransactionID:  id3,
		SecondTransactionID: id4,
		Key:                 DuplicateKey{VendorID: "VND-801", NormalizedInvoiceReference: "INV801", Currency: "INR", AmountMinor: 200000},
	})
	if err != nil {
		t.Fatalf("build second alert: %v", err)
	}
	invalidFK := AlertToPersist{
		TransactionID:        id3,
		RelatedTransactionID: 999999999, // Violates alerts_related_transaction_id_fkey.
		AlertType:            AlertTypeExactDuplicate,
		RiskScore:            ProvisionalExactDuplicateRiskScore,
		Severity:             ProvisionalExactDuplicateSeverity,
		Status:               AlertStatusPending,
		Reason:               ExactDuplicateAlertReason,
		DetectionDetails:     []byte(`{}`),
	}

	if _, err := repo.PersistExactDuplicateAlerts(ctx, []AlertToPersist{validNew, invalidFK}); err == nil {
		t.Fatal("expected FK constraint error during PersistExactDuplicateAlerts, got nil")
	}

	// Only the previously committed alert (id1, id2) must exist; (id3, id4) must be rolled back.
	var totalAlerts int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&totalAlerts); err != nil {
		t.Fatalf("count alerts: %v", err)
	}
	if totalAlerts != 1 {
		t.Fatalf("expected 1 alert after rollback (pre-existing preserved, new rolled back), got %d", totalAlerts)
	}

	// Running detection normally afterwards succeeds cleanly and creates the missing alert.
	summary, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("post-rollback detection failed: %v", err)
	}
	if summary.AlertsCreated != 1 || summary.AlertsAlreadyExisting != 1 {
		t.Fatalf("unexpected post-rollback summary: %+v", summary)
	}
}

func TestPostgresIntegration_LimitsRejectWithoutPartialAlerts(t *testing.T) {
	pool, _, svc, _ := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	seedTransactionsBulk := func(count int, sameKey bool) {
		var batchID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO ingestion_batches (original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, completed_at)
			VALUES ($1, $2, 'completed', $3, $3, 0, NOW())
			RETURNING id
		`, fmt.Sprintf("bulk_%d.csv", count), strings.Repeat(fmt.Sprintf("%x", count%16), 64), count).Scan(&batchID); err != nil {
			t.Fatalf("insert synthetic batch: %v", err)
		}

		now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		rows := make([][]any, count)
		for i := 0; i < count; i++ {
			vendor := fmt.Sprintf("VND-%05d", i)
			inv := fmt.Sprintf("INV%05d", i)
			if sameKey {
				vendor = "VND-EXPLODE"
				inv = "INVEXPLODE"
			}
			rows[i] = []any{
				batchID,
				fmt.Sprintf("TXN-LIM-%05d", i),
				vendor,
				"Limit Test Vendor",
				inv,
				inv,
				int64(10000),
				"INR",
				now,
			}
		}

		_, err := pool.CopyFrom(
			ctx,
			pgx.Identifier{"transactions"},
			[]string{
				"ingestion_batch_id",
				"external_transaction_id",
				"vendor_id",
				"vendor_name",
				"invoice_reference",
				"normalized_invoice_reference",
				"amount_minor",
				"currency",
				"transaction_timestamp",
			},
			pgx.CopyFromRows(rows),
		)
		if err != nil {
			t.Fatalf("bulk copy transactions: %v", err)
		}
	}

	// 1. Pair limit exceeded: 142 matching transactions -> 10,011 pairs > 10,000.
	seedTransactionsBulk(142, true)
	_, err := svc.RunExactDuplicateDetection(ctx)
	var pairLimitErr *LimitError
	if !errors.As(err, &pairLimitErr) || pairLimitErr.Code != ErrCodePairLimitExceeded {
		t.Fatalf("expected pair limit error, got %v", err)
	}
	var alertCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&alertCount); err != nil {
		t.Fatalf("count alerts: %v", err)
	}
	if alertCount != 0 {
		t.Fatalf("expected 0 partial alerts on pair limit error, got %d", alertCount)
	}

	// 2. Transaction limit exceeded: 10,001 transactions -> rejected by bounded scan (LIMIT 10001).
	if err := resetIsolatedDetectionTestTables(ctx, pool); err != nil {
		t.Fatalf("reset for txn limit test: %v", err)
	}
	seedTransactionsBulk(MaxTransactionsPerRun+1, false)
	_, err = svc.RunExactDuplicateDetection(ctx)
	var txnLimitErr *LimitError
	if !errors.As(err, &txnLimitErr) || txnLimitErr.Code != ErrCodeTransactionLimitExceeded {
		t.Fatalf("expected transaction limit error, got %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&alertCount); err != nil {
		t.Fatalf("count alerts: %v", err)
	}
	if alertCount != 0 {
		t.Fatalf("expected 0 alerts on transaction limit error, got %d", alertCount)
	}
}

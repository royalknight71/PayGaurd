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

	// Verify DB alert rows defaults (pending, Day 5 close-time risk_score=90, severity=critical, rule_code IS NULL).
	var pendingCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM alerts
		WHERE alert_type = 'exact_duplicate'
		  AND status = 'pending'
		  AND risk_score = 90
		  AND severity = 'critical'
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
	if _, err := repo.PersistDuplicateAlerts(ctx, []AlertToPersist{validFirst}); err != nil {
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

	if _, err := repo.PersistDuplicateAlerts(ctx, []AlertToPersist{validNew, invalidFK}); err == nil {
		t.Fatal("expected FK constraint error during PersistDuplicateAlerts, got nil")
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

func TestPostgresIntegration_FuzzyDuplicateDetectionIdempotencyAndListing(t *testing.T) {
	pool, repo, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	// Verify PersistDuplicateAlerts rejects unsupported rule_anomaly alert_type before DB insert.
	if _, err := repo.PersistDuplicateAlerts(ctx, []AlertToPersist{{
		TransactionID:        1,
		RelatedTransactionID: 2,
		AlertType:            AlertTypeRuleAnomaly,
		RiskScore:            50,
		Severity:             "medium",
		Reason:               "unsupported",
		DetectionDetails:     []byte(`{}`),
	}}); err == nil {
		t.Fatal("expected PersistDuplicateAlerts to reject rule_anomaly")
	}

	// Batch 1: 1 exact duplicate pair + 2 near-duplicate pairs + negative scenarios (different vendor, amount, >30d window, <80% similarity).
	csvBatch1 := testCSVHeader +
		"TXN-EX-1,VND-EX-1,Exact Co,INV-8801,25000.00,INR,2026-12-01T09:00:00Z\n" +
		"TXN-EX-2,VND-EX-1,Exact Co,inv/8801,25000.00,INR,2026-12-01T09:05:00Z\n" +
		"TXN-FZ-1,VND-FZ-1,Meridian Office,INV-1001,5000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-FZ-2,VND-FZ-1,Meridian Office,INV-1007,5000.00,INR,2026-12-02T10:00:00Z\n" +
		"TXN-FZ-3,VND-FZ-2,Sahyadri Tech,INV-2001,12500.00,INR,2026-11-15T09:00:00Z\n" +
		"TXN-FZ-4,VND-FZ-2,Sahyadri Tech,INV-20001,12500.00,INR,2026-12-05T09:00:00Z\n" +
		"TXN-NEG-V1,VND-FZ-3,Vendor Three,INV-3001,8000.00,INR,2026-12-03T11:00:00Z\n" +
		"TXN-NEG-V2,VND-FZ-4,Vendor Four,INV-3002,8000.00,INR,2026-12-03T11:15:00Z\n" +
		"TXN-NEG-A1,VND-FZ-5,Vendor Five,INV-4001,9500.00,INR,2026-12-04T08:00:00Z\n" +
		"TXN-NEG-A2,VND-FZ-5,Vendor Five,INV-4002,9600.00,INR,2026-12-04T08:30:00Z\n" +
		"TXN-NEG-T1,VND-FZ-6,Vendor Six,INV-5001,4200.00,INR,2026-10-01T10:00:00Z\n" +
		"TXN-NEG-T2,VND-FZ-6,Vendor Six,INV-5002,4200.00,INR,2026-11-15T10:00:00Z\n" +
		"TXN-NEG-S1,VND-FZ-7,Vendor Seven,INV-1001,6000.00,INR,2026-12-06T14:00:00Z\n" +
		"TXN-NEG-S2,VND-FZ-7,Vendor Seven,INV-1010,6000.00,INR,2026-12-06T15:00:00Z\n"

	if _, err := ingSvc.ImportCSV(ctx, "fuzzy_batch1.csv", []byte(csvBatch1)); err != nil {
		t.Fatalf("fuzzy batch1 import failed: %v", err)
	}

	// Run exact detection first -> 1 exact_duplicate alert.
	exactRun, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("exact detection failed: %v", err)
	}
	if exactRun.AlertsCreated != 1 {
		t.Fatalf("expected 1 exact alert created, got %+v", exactRun)
	}

	// 1. First fuzzy detection run creates 2 pending near_duplicate alerts and skips exact match.
	fuzzyRun1, err := svc.RunFuzzyDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("first fuzzy detection failed: %v", err)
	}
	if fuzzyRun1.Status != DetectionStatusCompleted ||
		fuzzyRun1.TransactionsScanned != 14 ||
		fuzzyRun1.CandidateGroups != 5 ||
		fuzzyRun1.CandidatePairsExamined != 4 ||
		fuzzyRun1.ExactMatchesSkipped != 1 ||
		fuzzyRun1.SimilarityComparisons != 3 ||
		fuzzyRun1.NearDuplicatePairs != 2 ||
		fuzzyRun1.AlertsCreated != 2 ||
		fuzzyRun1.AlertsAlreadyExisting != 0 {
		t.Fatalf("unexpected fuzzyRun1 summary: %+v", fuzzyRun1)
	}

	// Verify DB defaults on near_duplicate alerts (70/high for 24h close-time, 60/medium for 20d) and exact_duplicate alert (90/critical).
	var nearCount, exactCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM alerts
		WHERE alert_type = 'near_duplicate'
		  AND status = 'pending'
		  AND ((risk_score = 70 AND severity = 'high') OR (risk_score = 60 AND severity = 'medium'))
		  AND rule_code IS NULL
	`).Scan(&nearCount); err != nil {
		t.Fatalf("count near_duplicate alerts: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM alerts
		WHERE alert_type = 'exact_duplicate'
		  AND status = 'pending'
		  AND risk_score = 90
		  AND severity = 'critical'
	`).Scan(&exactCount); err != nil {
		t.Fatalf("count exact_duplicate alerts: %v", err)
	}
	if nearCount != 2 || exactCount != 1 {
		t.Fatalf("expected 2 near_duplicate and 1 exact_duplicate alerts, got near=%d exact=%d", nearCount, exactCount)
	}

	// 2. Repeated fuzzy run is idempotent: 0 created, 2 skipped.
	fuzzyRun2, err := svc.RunFuzzyDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("second fuzzy detection failed: %v", err)
	}
	if fuzzyRun2.AlertsCreated != 0 || fuzzyRun2.AlertsAlreadyExisting != 2 || fuzzyRun2.NearDuplicatePairs != 2 {
		t.Fatalf("unexpected fuzzyRun2 summary: %+v", fuzzyRun2)
	}

	// 3. Preserve reviewed statuses (confirmed and dismissed) on near_duplicate reruns, plus exact_duplicate state.
	var confirmedID, dismissedID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM alerts WHERE alert_type = 'near_duplicate' ORDER BY id ASC LIMIT 1").Scan(&confirmedID); err != nil {
		t.Fatalf("lookup first near_duplicate alert: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM alerts WHERE alert_type = 'near_duplicate' ORDER BY id DESC LIMIT 1").Scan(&dismissedID); err != nil {
		t.Fatalf("lookup second near_duplicate alert: %v", err)
	}

	var confirmedUpdatedAt, dismissedUpdatedAt time.Time
	if err := pool.QueryRow(ctx, `
		UPDATE alerts
		SET status = 'confirmed', risk_score = 90, reason = 'Confirmed near-duplicate invoice typo', updated_at = updated_at - INTERVAL '1 hour'
		WHERE id = $1
		RETURNING updated_at
	`, confirmedID).Scan(&confirmedUpdatedAt); err != nil {
		t.Fatalf("confirm near_duplicate alert: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		UPDATE alerts
		SET status = 'dismissed', updated_at = updated_at - INTERVAL '2 hours'
		WHERE id = $1
		RETURNING updated_at
	`, dismissedID).Scan(&dismissedUpdatedAt); err != nil {
		t.Fatalf("dismiss near_duplicate alert: %v", err)
	}

	fuzzyRun3, err := svc.RunFuzzyDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("third fuzzy detection failed: %v", err)
	}
	if fuzzyRun3.AlertsCreated != 0 || fuzzyRun3.AlertsAlreadyExisting != 2 {
		t.Fatalf("unexpected fuzzyRun3 summary: %+v", fuzzyRun3)
	}

	var gotStatus1, gotReason1, gotStatus2 string
	var gotScore1 int16
	var gotUpdated1, gotUpdated2 time.Time
	if err := pool.QueryRow(ctx, "SELECT status, risk_score, reason, updated_at FROM alerts WHERE id = $1", confirmedID).Scan(&gotStatus1, &gotScore1, &gotReason1, &gotUpdated1); err != nil {
		t.Fatalf("query confirmed alert: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT status, updated_at FROM alerts WHERE id = $1", dismissedID).Scan(&gotStatus2, &gotUpdated2); err != nil {
		t.Fatalf("query dismissed alert: %v", err)
	}
	if gotStatus1 != AlertStatusConfirmed || gotScore1 != 90 || gotReason1 != "Confirmed near-duplicate invoice typo" || !gotUpdated1.Equal(confirmedUpdatedAt) {
		t.Fatalf("confirmed near_duplicate alert mutated: status=%s score=%d reason=%q", gotStatus1, gotScore1, gotReason1)
	}
	if gotStatus2 != AlertStatusDismissed || !gotUpdated2.Equal(dismissedUpdatedAt) {
		t.Fatalf("dismissed near_duplicate alert mutated: status=%s", gotStatus2)
	}

	// 4. Cross-batch + newly imported matching transaction generates only new near_duplicate alerts.
	csvBatch2 := testCSVHeader +
		"TXN-FZ-5,VND-FZ-1,Meridian Office,INV-1002,5000.00,INR,2026-12-03T10:00:00Z\n"
	if _, err := ingSvc.ImportCSV(ctx, "fuzzy_batch2.csv", []byte(csvBatch2)); err != nil {
		t.Fatalf("fuzzy batch2 import failed: %v", err)
	}

	// VND-FZ-1 now has INV1001, INV1007, INV1002 -> INV1001-INV1002 (dist 1) & INV1007-INV1002 (dist 1) are 2 new pairs!
	fuzzyRun4, err := svc.RunFuzzyDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("fourth fuzzy detection failed: %v", err)
	}
	if fuzzyRun4.TransactionsScanned != 15 || fuzzyRun4.NearDuplicatePairs != 4 || fuzzyRun4.AlertsCreated != 2 || fuzzyRun4.AlertsAlreadyExisting != 2 {
		t.Fatalf("unexpected fuzzyRun4 summary: %+v", fuzzyRun4)
	}

	// 5. Reversed fuzzy pair protection via uq_alerts_pair_type.
	csvBatch3 := testCSVHeader +
		"TXN-FZ-REV1,VND-FZ-REV,Reversed Fuzzy Co,INV-8801,7500.00,INR,2026-12-09T10:00:00Z\n" +
		"TXN-FZ-REV2,VND-FZ-REV,Reversed Fuzzy Co,INV-8802,7500.00,INR,2026-12-09T11:00:00Z\n"
	if _, err := ingSvc.ImportCSV(ctx, "fuzzy_batch3.csv", []byte(csvBatch3)); err != nil {
		t.Fatalf("fuzzy batch3 import failed: %v", err)
	}
	var revID1, revID2 int64
	if err := pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-FZ-REV1'").Scan(&revID1); err != nil {
		t.Fatalf("lookup revID1: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-FZ-REV2'").Scan(&revID2); err != nil {
		t.Fatalf("lookup revID2: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO alerts (transaction_id, related_transaction_id, alert_type, risk_score, severity, reason, detection_details, status)
		VALUES ($1, $2, 'near_duplicate', 60, 'medium', 'Pre-existing reversed fuzzy alert', '{}'::jsonb, 'confirmed')
	`, revID2, revID1); err != nil {
		t.Fatalf("seed reversed near_duplicate alert: %v", err)
	}

	fuzzyRun5, err := svc.RunFuzzyDuplicateDetection(ctx)
	if err != nil {
		t.Fatalf("fifth fuzzy detection failed: %v", err)
	}
	if fuzzyRun5.NearDuplicatePairs != 5 || fuzzyRun5.AlertsCreated != 0 || fuzzyRun5.AlertsAlreadyExisting != 5 {
		t.Fatalf("expected reversed fuzzy pair to be skipped as existing, got %+v", fuzzyRun5)
	}

	// 6. Alert retrieval & filtering compatibility (near_duplicate, exact_duplicate, and combined).
	nearList, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 20, Offset: 0, AlertType: AlertTypeNearDuplicate})
	if err != nil {
		t.Fatalf("ListAlerts near_duplicate failed: %v", err)
	}
	exactList, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 20, Offset: 0, AlertType: AlertTypeExactDuplicate})
	if err != nil {
		t.Fatalf("ListAlerts exact_duplicate failed: %v", err)
	}
	allList, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 20, Offset: 0})
	if err != nil {
		t.Fatalf("ListAlerts combined failed: %v", err)
	}
	if len(nearList.Alerts) != 5 || len(exactList.Alerts) != 1 || len(allList.Alerts) != 6 {
		t.Fatalf("unexpected alert counts: near=%d exact=%d all=%d", len(nearList.Alerts), len(exactList.Alerts), len(allList.Alerts))
	}
	for _, a := range nearList.Alerts {
		if a.AlertType != AlertTypeNearDuplicate || !json.Valid(a.DetectionDetails) {
			t.Fatalf("invalid near_duplicate alert row: %+v", a)
		}
	}
}

func TestPostgresIntegration_ConcurrentFuzzyAndMixedDetection(t *testing.T) {
	pool, _, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	// 3 fuzzy-matching transactions (3 pairs) + 2 exact-matching transactions (1 pair).
	csvBytes := []byte(testCSVHeader +
		"TXN-CF-1,VND-CF-1,Conc Fuzzy Co,INV-1001,5000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-CF-2,VND-CF-1,Conc Fuzzy Co,INV-1002,5000.00,INR,2026-12-01T10:05:00Z\n" +
		"TXN-CF-3,VND-CF-1,Conc Fuzzy Co,INV-1003,5000.00,INR,2026-12-01T10:10:00Z\n" +
		"TXN-CE-1,VND-CE-1,Conc Exact Co,INV-9001,9000.00,INR,2026-12-01T11:00:00Z\n" +
		"TXN-CE-2,VND-CE-1,Conc Exact Co,inv/9001,9000.00,INR,2026-12-01T11:05:00Z\n")

	if _, err := ingSvc.ImportCSV(ctx, "concurrent_fuzzy.csv", csvBytes); err != nil {
		t.Fatalf("seed import failed: %v", err)
	}

	// Phase 1: 8 concurrent fuzzy detection workers.
	const workers = 8
	var wg sync.WaitGroup
	gate := make(chan struct{})
	fuzzySummaries := make([]FuzzyDetectionSummary, workers)
	fuzzyErrs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-gate
			fuzzySummaries[idx], fuzzyErrs[idx] = svc.RunFuzzyDuplicateDetection(ctx)
		}(i)
	}
	close(gate)
	wg.Wait()

	totalFuzzyCreated := 0
	for i := 0; i < workers; i++ {
		if fuzzyErrs[i] != nil {
			t.Fatalf("fuzzy worker %d failed: %v", i, fuzzyErrs[i])
		}
		if fuzzySummaries[i].NearDuplicatePairs != 3 ||
			fuzzySummaries[i].AlertsCreated+fuzzySummaries[i].AlertsAlreadyExisting != 3 {
			t.Fatalf("fuzzy worker %d unexpected summary: %+v", i, fuzzySummaries[i])
		}
		totalFuzzyCreated += fuzzySummaries[i].AlertsCreated
	}
	if totalFuzzyCreated != 3 {
		t.Fatalf("expected sum of AlertsCreated across 8 fuzzy workers to be 3, got %d", totalFuzzyCreated)
	}

	// Phase 2: concurrent exact + fuzzy workers after truncating alerts.
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE alerts RESTART IDENTITY"); err != nil {
		t.Fatalf("truncate alerts for mixed concurrency test: %v", err)
	}

	var mixedWG sync.WaitGroup
	mixedGate := make(chan struct{})
	exactErrs := make([]error, 4)
	mixedFuzzyErrs := make([]error, 4)
	exactCreatedSum := 0
	mixedFuzzyCreatedSum := 0
	var sumMu sync.Mutex

	for i := 0; i < 4; i++ {
		mixedWG.Add(2)
		go func(idx int) {
			defer mixedWG.Done()
			<-mixedGate
			s, err := svc.RunExactDuplicateDetection(ctx)
			exactErrs[idx] = err
			sumMu.Lock()
			exactCreatedSum += s.AlertsCreated
			sumMu.Unlock()
		}(i)
		go func(idx int) {
			defer mixedWG.Done()
			<-mixedGate
			s, err := svc.RunFuzzyDuplicateDetection(ctx)
			mixedFuzzyErrs[idx] = err
			sumMu.Lock()
			mixedFuzzyCreatedSum += s.AlertsCreated
			sumMu.Unlock()
		}(i)
	}
	close(mixedGate)
	mixedWG.Wait()

	for i := 0; i < 4; i++ {
		if exactErrs[i] != nil {
			t.Fatalf("mixed exact worker %d failed: %v", i, exactErrs[i])
		}
		if mixedFuzzyErrs[i] != nil {
			t.Fatalf("mixed fuzzy worker %d failed: %v", i, mixedFuzzyErrs[i])
		}
	}

	var finalExact, finalNear int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts WHERE alert_type = 'exact_duplicate'").Scan(&finalExact); err != nil {
		t.Fatalf("count exact alerts: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts WHERE alert_type = 'near_duplicate'").Scan(&finalNear); err != nil {
		t.Fatalf("count near alerts: %v", err)
	}
	if finalExact != 1 || exactCreatedSum != 1 || finalNear != 3 || mixedFuzzyCreatedSum != 3 {
		t.Fatalf("unexpected mixed concurrency totals: finalExact=%d sumExact=%d finalNear=%d sumNear=%d", finalExact, exactCreatedSum, finalNear, mixedFuzzyCreatedSum)
	}
}

func TestPostgresIntegration_FuzzyRollbackAndLimitsWithoutPartialAlerts(t *testing.T) {
	pool, repo, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	csvBytes := []byte(testCSVHeader +
		"TXN-FRB-1,VND-FRB-1,Alpha,INV-1001,1000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-FRB-2,VND-FRB-1,Alpha,INV-1002,1000.00,INR,2026-12-01T10:01:00Z\n" +
		"TXN-FRB-3,VND-FRB-2,Beta,INV-2001,2000.00,INR,2026-12-01T10:02:00Z\n" +
		"TXN-FRB-4,VND-FRB-2,Beta,INV-2002,2000.00,INR,2026-12-01T10:03:00Z\n")

	if _, err := ingSvc.ImportCSV(ctx, "fuzzy_rollback.csv", csvBytes); err != nil {
		t.Fatalf("seed import failed: %v", err)
	}

	var id1, id2, id3, id4 int64
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-FRB-1'").Scan(&id1)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-FRB-2'").Scan(&id2)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-FRB-3'").Scan(&id3)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-FRB-4'").Scan(&id4)

	validFirst, err := BuildNearDuplicateAlert(FuzzyDuplicateCandidate{
		FirstTransactionID:         id1,
		SecondTransactionID:        id2,
		FirstNormalizedInvoiceRef:  "INV1001",
		SecondNormalizedInvoiceRef: "INV1002",
		Key:                        FuzzyGroupKey{VendorID: "VND-FRB-1", Currency: "INR", AmountMinor: 100000},
		EditDistance:               1,
		SimilarityPercent:          85.71,
		TimeDifference:             time.Minute,
	})
	if err != nil {
		t.Fatalf("build first fuzzy alert: %v", err)
	}
	if _, err := repo.PersistDuplicateAlerts(ctx, []AlertToPersist{validFirst}); err != nil {
		t.Fatalf("seed first fuzzy alert: %v", err)
	}

	validSecond, err := BuildNearDuplicateAlert(FuzzyDuplicateCandidate{
		FirstTransactionID:         id3,
		SecondTransactionID:        id4,
		FirstNormalizedInvoiceRef:  "INV2001",
		SecondNormalizedInvoiceRef: "INV2002",
		Key:                        FuzzyGroupKey{VendorID: "VND-FRB-2", Currency: "INR", AmountMinor: 200000},
		EditDistance:               1,
		SimilarityPercent:          85.71,
		TimeDifference:             time.Minute,
	})
	if err != nil {
		t.Fatalf("build second fuzzy alert: %v", err)
	}
	invalidFK := AlertToPersist{
		TransactionID:        id3,
		RelatedTransactionID: 999999999,
		AlertType:            AlertTypeNearDuplicate,
		RiskScore:            ProvisionalNearDuplicateRiskScore,
		Severity:             ProvisionalNearDuplicateSeverity,
		Status:               AlertStatusPending,
		Reason:               NearDuplicateAlertReason,
		DetectionDetails:     []byte(`{}`),
	}

	if _, err := repo.PersistDuplicateAlerts(ctx, []AlertToPersist{validSecond, invalidFK}); err == nil {
		t.Fatal("expected FK constraint error during PersistDuplicateAlerts")
	}

	var totalAlerts int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&totalAlerts); err != nil {
		t.Fatalf("count alerts after rollback: %v", err)
	}
	if totalAlerts != 1 {
		t.Fatalf("expected 1 alert after rollback, got %d", totalAlerts)
	}

	// Now verify workload limit violation (comparison limit > 50,000) leaves zero partial alerts.
	if err := resetIsolatedDetectionTestTables(ctx, pool); err != nil {
		t.Fatalf("reset tables for fuzzy limit test: %v", err)
	}

	var batchID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO ingestion_batches (original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, completed_at)
		VALUES ('fuzzy_limit.csv', $1, 'completed', 320, 320, 0, NOW())
		RETURNING id
	`, strings.Repeat("a", 64)).Scan(&batchID); err != nil {
		t.Fatalf("insert synthetic batch: %v", err)
	}

	// 320 transactions in one group within 30 days -> 320*319/2 = 51,040 examined pairs > 50,000 limit.
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	rows := make([][]any, 320)
	for i := 0; i < 320; i++ {
		inv := fmt.Sprintf("INV%05d", i)
		rows[i] = []any{
			batchID,
			fmt.Sprintf("TXN-FLIM-%04d", i),
			"VND-FLIM",
			"Fuzzy Limit Vendor",
			inv,
			inv,
			int64(50000),
			"INR",
			now.Add(time.Duration(i) * time.Minute),
		}
	}
	if _, err := pool.CopyFrom(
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
	); err != nil {
		t.Fatalf("bulk copy transactions: %v", err)
	}

	_, err = svc.RunFuzzyDuplicateDetection(ctx)
	var limitErr *LimitError
	if !errors.As(err, &limitErr) || limitErr.Code != ErrCodeFuzzyComparisonLimitExceeded {
		t.Fatalf("expected %s, got %v", ErrCodeFuzzyComparisonLimitExceeded, err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&totalAlerts); err != nil {
		t.Fatalf("count alerts after limit error: %v", err)
	}
	if totalAlerts != 0 {
		t.Fatalf("expected 0 partial alerts on fuzzy limit error, got %d", totalAlerts)
	}
}

func TestPostgresIntegration_AnomalyDetectionIdempotencyAndScoring(t *testing.T) {
	pool, repo, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	// Verify PersistAnomalyAlerts rejects invalid payloads before DB write.
	if _, err := repo.PersistAnomalyAlerts(ctx, []AlertToPersist{{
		TransactionID: 1,
		AlertType:     AlertTypeExactDuplicate,
		RuleCode:      RuleHighPaymentFrequency,
	}}); err == nil {
		t.Fatal("expected PersistAnomalyAlerts to reject exact_duplicate")
	}
	if _, err := repo.PersistAnomalyAlerts(ctx, []AlertToPersist{{
		TransactionID:        1,
		RelatedTransactionID: 2,
		AlertType:            AlertTypeRuleAnomaly,
		RuleCode:             RuleHighPaymentFrequency,
	}}); err == nil {
		t.Fatal("expected PersistAnomalyAlerts to reject non-zero related_transaction_id")
	}

	// Batch 1:
	// - Legacy exact pair (seed pre-Day 5 style alert at 80/high to verify preservation!)
	// - Legacy fuzzy pair (seed pre-Day 5 style alert at 60/medium to verify preservation!)
	// - Vendor A: 3 payments in 24h -> HIGH_PAYMENT_FREQUENCY (45/medium)
	// - Vendor B: 5 historical payments (cross-batch: first 3 in batch1, remaining 2 + spike in batch2)
	csvBatch1 := testCSVHeader +
		"TXN-LEG-EX1,VND-LEG-1,Legacy Exact,INV-9001,25000.00,INR,2026-12-01T09:00:00Z\n" +
		"TXN-LEG-EX2,VND-LEG-1,Legacy Exact,inv/9001,25000.00,INR,2026-12-01T09:05:00Z\n" +
		"TXN-LEG-FZ1,VND-LEG-2,Legacy Fuzzy,INV-1001,5000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-LEG-FZ2,VND-LEG-2,Legacy Fuzzy,INV-1007,5000.00,INR,2026-12-02T10:00:00Z\n" +
		"TXN-A-1,VND-ANO-1,Surya Controls,INV-A1,5000.00,INR,2026-12-10T09:00:00Z\n" +
		"TXN-A-2,VND-ANO-1,Surya Controls,INV-A2,7000.00,INR,2026-12-10T14:00:00Z\n" +
		"TXN-A-3,VND-ANO-1,Surya Controls,INV-A3,9000.00,INR,2026-12-10T20:00:00Z\n" +
		"TXN-B-1,VND-ANO-2,Pragati Logistics,INV-B1,2000.00,INR,2026-11-01T10:00:00Z\n" +
		"TXN-B-2,VND-ANO-2,Pragati Logistics,INV-B2,2200.00,INR,2026-11-08T10:00:00Z\n" +
		"TXN-B-3,VND-ANO-2,Pragati Logistics,INV-B3,2400.00,INR,2026-11-15T10:00:00Z\n"

	if _, err := ingSvc.ImportCSV(ctx, "ano_batch1.csv", []byte(csvBatch1)); err != nil {
		t.Fatalf("ano_batch1 import failed: %v", err)
	}

	// Seed legacy pre-Day 5 exact (score 80/high) and fuzzy (score 60/medium) alerts.
	var legEx1, legEx2, legFz1, legFz2 int64
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-LEG-EX1'").Scan(&legEx1)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-LEG-EX2'").Scan(&legEx2)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-LEG-FZ1'").Scan(&legFz1)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-LEG-FZ2'").Scan(&legFz2)

	var legacyExUpdatedAt, legacyFzUpdatedAt time.Time
	if err := pool.QueryRow(ctx, `
		INSERT INTO alerts (transaction_id, related_transaction_id, alert_type, risk_score, severity, reason, detection_details, status, updated_at)
		VALUES ($1, $2, 'exact_duplicate', 80, 'high', 'Legacy Day 3 score', '{"algorithm":"hashmap_exact_match"}'::jsonb, 'pending', NOW() - INTERVAL '2 days')
		RETURNING updated_at
	`, legEx1, legEx2).Scan(&legacyExUpdatedAt); err != nil {
		t.Fatalf("seed legacy exact alert: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO alerts (transaction_id, related_transaction_id, alert_type, risk_score, severity, reason, detection_details, status, updated_at)
		VALUES ($1, $2, 'near_duplicate', 60, 'medium', 'Legacy Day 4 score', '{"algorithm":"levenshtein_fuzzy_match"}'::jsonb, 'confirmed', NOW() - INTERVAL '1 day')
		RETURNING updated_at
	`, legFz1, legFz2).Scan(&legacyFzUpdatedAt); err != nil {
		t.Fatalf("seed legacy fuzzy alert: %v", err)
	}

	// Batch 2 completes Vendor B history and adds the 12,000 spike (TXN-B-6 -> UNUSUAL_PAYMENT_AMOUNT, 70/high).
	csvBatch2 := testCSVHeader +
		"TXN-B-4,VND-ANO-2,Pragati Logistics,INV-B4,2600.00,INR,2026-11-22T10:00:00Z\n" +
		"TXN-B-5,VND-ANO-2,Pragati Logistics,INV-B5,2800.00,INR,2026-11-29T10:00:00Z\n" +
		"TXN-B-6,VND-ANO-2,Pragati Logistics,INV-B6,12000.00,INR,2026-12-06T10:00:00Z\n"

	if _, err := ingSvc.ImportCSV(ctx, "ano_batch2.csv", []byte(csvBatch2)); err != nil {
		t.Fatalf("ano_batch2 import failed: %v", err)
	}

	// 1. First anomaly run creates 2 rule_anomaly alerts (cross-batch history included).
	anoRun1, err := svc.RunAnomalyDetection(ctx)
	if err != nil {
		t.Fatalf("first anomaly run failed: %v", err)
	}
	if anoRun1.Status != DetectionStatusCompleted ||
		anoRun1.TransactionsScanned != 13 ||
		anoRun1.VendorGroups != 4 ||
		anoRun1.RulesEvaluated != 2 ||
		anoRun1.HighPaymentFrequencyCandidates != 1 ||
		anoRun1.UnusualPaymentAmountCandidates != 1 ||
		anoRun1.AnomalyCandidates != 2 ||
		anoRun1.AlertsCreated != 2 ||
		anoRun1.AlertsAlreadyExisting != 0 {
		t.Fatalf("unexpected anoRun1 summary: %+v", anoRun1)
	}

	// Verify DB columns: SQL NULL related_transaction_id, rule_code, scores, severities, pending status, and risk_assessment JSONB.
	var freqScore int16
	var freqSev, freqStatus string
	var freqRelated *int64
	var freqDetails []byte
	if err := pool.QueryRow(ctx, `
		SELECT a.related_transaction_id, a.risk_score, a.severity, a.status, a.detection_details
		FROM alerts a
		JOIN transactions t ON t.id = a.transaction_id
		WHERE a.alert_type = 'rule_anomaly' AND a.rule_code = $1 AND t.external_transaction_id = 'TXN-A-3'
	`, RuleHighPaymentFrequency).Scan(&freqRelated, &freqScore, &freqSev, &freqStatus, &freqDetails); err != nil {
		t.Fatalf("query frequency alert: %v", err)
	}
	if freqRelated != nil || freqScore != 45 || freqSev != SeverityMedium || freqStatus != AlertStatusPending {
		t.Fatalf("unexpected frequency alert row: related=%v score=%d sev=%s status=%s", freqRelated, freqScore, freqSev, freqStatus)
	}
	var decodedFreq HighPaymentFrequencyDetails
	if err := json.Unmarshal(freqDetails, &decodedFreq); err != nil || decodedFreq.RiskAssessment == nil || decodedFreq.RiskAssessment.FinalScore != 45 {
		t.Fatalf("invalid frequency detection_details: %s err=%v", string(freqDetails), err)
	}

	var amtScore int16
	var amtSev, amtStatus string
	var amtRelated *int64
	var amtDetails []byte
	if err := pool.QueryRow(ctx, `
		SELECT a.related_transaction_id, a.risk_score, a.severity, a.status, a.detection_details
		FROM alerts a
		JOIN transactions t ON t.id = a.transaction_id
		WHERE a.alert_type = 'rule_anomaly' AND a.rule_code = $1 AND t.external_transaction_id = 'TXN-B-6'
	`, RuleUnusualPaymentAmount).Scan(&amtRelated, &amtScore, &amtSev, &amtStatus, &amtDetails); err != nil {
		t.Fatalf("query amount alert: %v", err)
	}
	if amtRelated != nil || amtScore != 70 || amtSev != SeverityHigh || amtStatus != AlertStatusPending {
		t.Fatalf("unexpected amount alert row: related=%v score=%d sev=%s status=%s", amtRelated, amtScore, amtSev, amtStatus)
	}
	var decodedAmt UnusualPaymentAmountDetails
	if err := json.Unmarshal(amtDetails, &decodedAmt); err != nil || decodedAmt.RiskAssessment == nil || decodedAmt.RiskAssessment.FinalScore != 70 {
		t.Fatalf("invalid amount detection_details: %s err=%v", string(amtDetails), err)
	}

	// 2. Repeated anomaly detection is idempotent.
	anoRun2, err := svc.RunAnomalyDetection(ctx)
	if err != nil {
		t.Fatalf("second anomaly run failed: %v", err)
	}
	if anoRun2.AlertsCreated != 0 || anoRun2.AlertsAlreadyExisting != 2 {
		t.Fatalf("expected 0 created / 2 existing on rerun, got %+v", anoRun2)
	}

	// 3. Re-running exact & fuzzy preserves legacy Day 3/4 scores, statuses, and updated_at timestamps.
	exRerun, err := svc.RunExactDuplicateDetection(ctx)
	if err != nil || exRerun.AlertsCreated != 0 || exRerun.AlertsAlreadyExisting != 1 {
		t.Fatalf("unexpected legacy exact rerun: %+v err=%v", exRerun, err)
	}
	fzRerun, err := svc.RunFuzzyDuplicateDetection(ctx)
	if err != nil || fzRerun.AlertsCreated != 0 || fzRerun.AlertsAlreadyExisting != 1 {
		t.Fatalf("unexpected legacy fuzzy rerun: %+v err=%v", fzRerun, err)
	}

	var gotLegExScore, gotLegFzScore int16
	var gotLegExStatus, gotLegFzStatus string
	var gotLegExUpdated, gotLegFzUpdated time.Time
	_ = pool.QueryRow(ctx, "SELECT risk_score, status, updated_at FROM alerts WHERE transaction_id = $1 AND alert_type = 'exact_duplicate'", legEx1).Scan(&gotLegExScore, &gotLegExStatus, &gotLegExUpdated)
	_ = pool.QueryRow(ctx, "SELECT risk_score, status, updated_at FROM alerts WHERE transaction_id = $1 AND alert_type = 'near_duplicate'", legFz1).Scan(&gotLegFzScore, &gotLegFzStatus, &gotLegFzUpdated)
	if gotLegExScore != 80 || gotLegExStatus != AlertStatusPending || !gotLegExUpdated.Equal(legacyExUpdatedAt) ||
		gotLegFzScore != 60 || gotLegFzStatus != AlertStatusConfirmed || !gotLegFzUpdated.Equal(legacyFzUpdatedAt) {
		t.Fatalf("legacy alerts mutated: ex=(%d,%s,%v) fz=(%d,%s,%v)", gotLegExScore, gotLegExStatus, gotLegExUpdated, gotLegFzScore, gotLegFzStatus, gotLegFzUpdated)
	}

	// 4. Preserve confirmed and dismissed anomaly alerts on rerun.
	var freqAlertUpdatedAt, amtAlertUpdatedAt time.Time
	if err := pool.QueryRow(ctx, `
		UPDATE alerts
		SET status = 'confirmed', risk_score = 85, reason = 'Confirmed frequency burst', updated_at = updated_at - INTERVAL '3 hours'
		WHERE alert_type = 'rule_anomaly' AND rule_code = $1
		RETURNING updated_at
	`, RuleHighPaymentFrequency).Scan(&freqAlertUpdatedAt); err != nil {
		t.Fatalf("confirm frequency alert: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		UPDATE alerts
		SET status = 'dismissed', updated_at = updated_at - INTERVAL '4 hours'
		WHERE alert_type = 'rule_anomaly' AND rule_code = $1
		RETURNING updated_at
	`, RuleUnusualPaymentAmount).Scan(&amtAlertUpdatedAt); err != nil {
		t.Fatalf("dismiss amount alert: %v", err)
	}

	anoRun3, err := svc.RunAnomalyDetection(ctx)
	if err != nil || anoRun3.AlertsCreated != 0 || anoRun3.AlertsAlreadyExisting != 2 {
		t.Fatalf("unexpected anoRun3: %+v err=%v", anoRun3, err)
	}
	var gotFStatus, gotAStatus string
	var gotFScore int16
	var gotFUpdated, gotAUpdated time.Time
	_ = pool.QueryRow(ctx, "SELECT status, risk_score, updated_at FROM alerts WHERE alert_type = 'rule_anomaly' AND rule_code = $1", RuleHighPaymentFrequency).Scan(&gotFStatus, &gotFScore, &gotFUpdated)
	_ = pool.QueryRow(ctx, "SELECT status, updated_at FROM alerts WHERE alert_type = 'rule_anomaly' AND rule_code = $1", RuleUnusualPaymentAmount).Scan(&gotAStatus, &gotAUpdated)
	if gotFStatus != AlertStatusConfirmed || gotFScore != 85 || !gotFUpdated.Equal(freqAlertUpdatedAt) ||
		gotAStatus != AlertStatusDismissed || !gotAUpdated.Equal(amtAlertUpdatedAt) {
		t.Fatalf("reviewed anomaly alerts mutated")
	}

	// 5. Same transaction triggers BOTH rules (HIGH_PAYMENT_FREQUENCY + UNUSUAL_PAYMENT_AMOUNT) -> 2 distinct alerts.
	csvBatch3 := testCSVHeader +
		"TXN-B-7,VND-ANO-2,Pragati Logistics,INV-B7,2000.00,INR,2026-12-15T09:00:00Z\n" +
		"TXN-B-8,VND-ANO-2,Pragati Logistics,INV-B8,2000.00,INR,2026-12-15T10:00:00Z\n" +
		"TXN-B-9,VND-ANO-2,Pragati Logistics,INV-B9,15000.00,INR,2026-12-15T11:00:00Z\n"
	if _, err := ingSvc.ImportCSV(ctx, "ano_batch3.csv", []byte(csvBatch3)); err != nil {
		t.Fatalf("ano_batch3 import failed: %v", err)
	}

	anoRun4, err := svc.RunAnomalyDetection(ctx)
	if err != nil {
		t.Fatalf("fourth anomaly run failed: %v", err)
	}
	if anoRun4.AnomalyCandidates != 4 || anoRun4.AlertsCreated != 2 || anoRun4.AlertsAlreadyExisting != 2 {
		t.Fatalf("expected 2 new dual-rule alerts on TXN-B-9 + 2 existing, got %+v", anoRun4)
	}

	var b9RuleCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM alerts a
		JOIN transactions t ON t.id = a.transaction_id
		WHERE t.external_transaction_id = 'TXN-B-9' AND a.alert_type = 'rule_anomaly'
	`).Scan(&b9RuleCount); err != nil {
		t.Fatalf("count dual-rule alerts: %v", err)
	}
	if b9RuleCount != 2 {
		t.Fatalf("expected 2 distinct rule_anomaly alerts on TXN-B-9, got %d", b9RuleCount)
	}

	// 6. Verify rule_anomaly alert listing and combined alert retrieval.
	ruleList, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 20, Offset: 0, AlertType: AlertTypeRuleAnomaly})
	if err != nil {
		t.Fatalf("ListAlerts rule_anomaly failed: %v", err)
	}
	allList, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 20, Offset: 0})
	if err != nil {
		t.Fatalf("ListAlerts combined failed: %v", err)
	}
	if len(ruleList.Alerts) != 4 || len(allList.Alerts) != 6 {
		t.Fatalf("unexpected listing counts: rule_anomaly=%d combined=%d", len(ruleList.Alerts), len(allList.Alerts))
	}
	for _, a := range ruleList.Alerts {
		if a.RelatedTransactionID != nil || a.RelatedExternalTransactionID != nil || a.RuleCode == nil || *a.RuleCode == "" {
			t.Fatalf("invalid nullable/rule_code fields on rule_anomaly alert: %+v", a)
		}
	}
}

func TestPostgresIntegration_ConcurrentAnomalyAndMixedDetection(t *testing.T) {
	pool, _, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	// Seed dataset producing:
	// - 1 exact_duplicate pair (TXN-MIX-EX1, TXN-MIX-EX2)
	// - 1 near_duplicate pair (TXN-MIX-FZ1, TXN-MIX-FZ2)
	// - 2 rule_anomaly alerts: HIGH_PAYMENT_FREQUENCY (TXN-MIX-F3) + UNUSUAL_PAYMENT_AMOUNT (TXN-MIX-A6)
	csvBytes := []byte(testCSVHeader +
		"TXN-MIX-EX1,VND-MEX,Mixed Exact,INV-9001,9000.00,INR,2026-12-01T11:00:00Z\n" +
		"TXN-MIX-EX2,VND-MEX,Mixed Exact,inv/9001,9000.00,INR,2026-12-01T11:05:00Z\n" +
		"TXN-MIX-FZ1,VND-MFZ,Mixed Fuzzy,INV-1001,5000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-MIX-FZ2,VND-MFZ,Mixed Fuzzy,INV-1007,5000.00,INR,2026-12-02T10:00:00Z\n" +
		"TXN-MIX-F1,VND-MA1,Mixed Freq,INV-MF1,1000.00,INR,2026-12-10T09:00:00Z\n" +
		"TXN-MIX-F2,VND-MA1,Mixed Freq,INV-MF2,2000.00,INR,2026-12-10T10:00:00Z\n" +
		"TXN-MIX-F3,VND-MA1,Mixed Freq,INV-MF3,3000.00,INR,2026-12-10T11:00:00Z\n" +
		"TXN-MIX-A1,VND-MA2,Mixed Amt,INV-MA1,2000.00,INR,2026-11-01T10:00:00Z\n" +
		"TXN-MIX-A2,VND-MA2,Mixed Amt,INV-MA2,2200.00,INR,2026-11-08T10:00:00Z\n" +
		"TXN-MIX-A3,VND-MA2,Mixed Amt,INV-MA3,2400.00,INR,2026-11-15T10:00:00Z\n" +
		"TXN-MIX-A4,VND-MA2,Mixed Amt,INV-MA4,2600.00,INR,2026-11-22T10:00:00Z\n" +
		"TXN-MIX-A5,VND-MA2,Mixed Amt,INV-MA5,2800.00,INR,2026-11-29T10:00:00Z\n" +
		"TXN-MIX-A6,VND-MA2,Mixed Amt,INV-MA6,12000.00,INR,2026-12-06T10:00:00Z\n")

	if _, err := ingSvc.ImportCSV(ctx, "concurrent_anomaly.csv", csvBytes); err != nil {
		t.Fatalf("seed import failed: %v", err)
	}

	// Phase 1: 8 concurrent anomaly detection workers.
	const workers = 8
	var wg sync.WaitGroup
	gate := make(chan struct{})
	summaries := make([]AnomalyDetectionSummary, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-gate
			summaries[idx], errs[idx] = svc.RunAnomalyDetection(ctx)
		}(i)
	}
	close(gate)
	wg.Wait()

	createdSum := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("anomaly worker %d failed: %v", i, errs[i])
		}
		if summaries[i].AnomalyCandidates != 2 || summaries[i].AlertsCreated+summaries[i].AlertsAlreadyExisting != 2 {
			t.Fatalf("anomaly worker %d unexpected summary: %+v", i, summaries[i])
		}
		createdSum += summaries[i].AlertsCreated
	}
	if createdSum != 2 {
		t.Fatalf("expected sum of AlertsCreated across 8 anomaly workers to be 2, got %d", createdSum)
	}

	// Phase 2: Mixed concurrent exact + fuzzy + anomaly detection after truncating alerts.
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE alerts RESTART IDENTITY"); err != nil {
		t.Fatalf("truncate alerts: %v", err)
	}

	var mixedWG sync.WaitGroup
	mixedGate := make(chan struct{})
	var mu sync.Mutex
	exSum, fzSum, anoSum := 0, 0, 0
	mixedErrs := make([]error, 0)

	for i := 0; i < 4; i++ {
		mixedWG.Add(3)
		go func() {
			defer mixedWG.Done()
			<-mixedGate
			s, err := svc.RunExactDuplicateDetection(ctx)
			mu.Lock()
			if err != nil {
				mixedErrs = append(mixedErrs, err)
			}
			exSum += s.AlertsCreated
			mu.Unlock()
		}()
		go func() {
			defer mixedWG.Done()
			<-mixedGate
			s, err := svc.RunFuzzyDuplicateDetection(ctx)
			mu.Lock()
			if err != nil {
				mixedErrs = append(mixedErrs, err)
			}
			fzSum += s.AlertsCreated
			mu.Unlock()
		}()
		go func() {
			defer mixedWG.Done()
			<-mixedGate
			s, err := svc.RunAnomalyDetection(ctx)
			mu.Lock()
			if err != nil {
				mixedErrs = append(mixedErrs, err)
			}
			anoSum += s.AlertsCreated
			mu.Unlock()
		}()
	}
	close(mixedGate)
	mixedWG.Wait()

	if len(mixedErrs) > 0 {
		t.Fatalf("mixed concurrent workers failed: %v", mixedErrs)
	}

	var dbExact, dbNear, dbAnomaly int
	_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts WHERE alert_type = 'exact_duplicate'").Scan(&dbExact)
	_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts WHERE alert_type = 'near_duplicate'").Scan(&dbNear)
	_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts WHERE alert_type = 'rule_anomaly'").Scan(&dbAnomaly)
	if dbExact != 1 || exSum != 1 || dbNear != 1 || fzSum != 1 || dbAnomaly != 2 || anoSum != 2 {
		t.Fatalf("unexpected mixed concurrency totals: db=(%d,%d,%d) sums=(%d,%d,%d)", dbExact, dbNear, dbAnomaly, exSum, fzSum, anoSum)
	}
}

func TestPostgresIntegration_AnomalyRollbackAndLimitsWithoutPartialAlerts(t *testing.T) {
	pool, repo, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	csvBytes := []byte(testCSVHeader +
		"TXN-ARB-1,VND-ARB,Rollback Vendor,INV-1,1000.00,INR,2026-12-10T09:00:00Z\n" +
		"TXN-ARB-2,VND-ARB,Rollback Vendor,INV-2,2000.00,INR,2026-12-10T10:00:00Z\n" +
		"TXN-ARB-3,VND-ARB,Rollback Vendor,INV-3,3000.00,INR,2026-12-10T11:00:00Z\n" +
		"TXN-ARB-4,VND-ARB,Rollback Vendor,INV-4,4000.00,INR,2026-12-10T12:00:00Z\n")

	if _, err := ingSvc.ImportCSV(ctx, "anomaly_rollback.csv", csvBytes); err != nil {
		t.Fatalf("seed import failed: %v", err)
	}

	var id3, id4 int64
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-ARB-3'").Scan(&id3)
	_ = pool.QueryRow(ctx, "SELECT id FROM transactions WHERE external_transaction_id = 'TXN-ARB-4'").Scan(&id4)

	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	seedAlert, err := BuildAnomalyAlert(AnomalyCandidate{
		RuleCode:                    RuleHighPaymentFrequency,
		TransactionID:               id3,
		VendorID:                    "VND-ARB",
		Currency:                    "INR",
		WindowHours:                 24,
		PaymentCount:                3,
		MinimumPaymentCount:         3,
		WindowStart:                 now.Add(-24 * time.Hour),
		WindowEnd:                   now,
		EarliestQualifyingTimestamp: now.Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("build seed anomaly alert: %v", err)
	}
	if _, err := repo.PersistAnomalyAlerts(ctx, []AlertToPersist{seedAlert}); err != nil {
		t.Fatalf("persist seed anomaly alert: %v", err)
	}

	validNew, err := BuildAnomalyAlert(AnomalyCandidate{
		RuleCode:                    RuleHighPaymentFrequency,
		TransactionID:               id4,
		VendorID:                    "VND-ARB",
		Currency:                    "INR",
		WindowHours:                 24,
		PaymentCount:                4,
		MinimumPaymentCount:         3,
		WindowStart:                 now.Add(-23 * time.Hour),
		WindowEnd:                   now.Add(time.Hour),
		EarliestQualifyingTimestamp: now.Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("build second anomaly alert: %v", err)
	}
	invalidFK := AlertToPersist{
		TransactionID:    999999999, // Violates alerts_transaction_id_fkey.
		AlertType:        AlertTypeRuleAnomaly,
		RuleCode:         RuleHighPaymentFrequency,
		RiskScore:        45,
		Severity:         SeverityMedium,
		Status:           AlertStatusPending,
		Reason:           HighPaymentFrequencyAlertReason,
		DetectionDetails: []byte(`{}`),
	}

	if _, err := repo.PersistAnomalyAlerts(ctx, []AlertToPersist{validNew, invalidFK}); err == nil {
		t.Fatal("expected FK failure during PersistAnomalyAlerts")
	}

	var totalAlerts int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&totalAlerts); err != nil {
		t.Fatalf("count alerts after rollback: %v", err)
	}
	if totalAlerts != 1 {
		t.Fatalf("expected 1 pre-existing alert after rollback, got %d", totalAlerts)
	}

	// Verify transaction scan limit rejects 10,001 rows without partial alerts.
	if err := resetIsolatedDetectionTestTables(ctx, pool); err != nil {
		t.Fatalf("reset tables for anomaly limit test: %v", err)
	}
	var batchID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO ingestion_batches (original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, completed_at)
		VALUES ('anomaly_limit.csv', $1, 'completed', $2, $2, 0, NOW())
		RETURNING id
	`, strings.Repeat("b", 64), MaxTransactionsPerRun+1).Scan(&batchID); err != nil {
		t.Fatalf("insert synthetic batch: %v", err)
	}
	rows := make([][]any, MaxTransactionsPerRun+1)
	for i := 0; i < MaxTransactionsPerRun+1; i++ {
		rows[i] = []any{
			batchID,
			fmt.Sprintf("TXN-ALIM-%05d", i),
			fmt.Sprintf("VND-ALIM-%05d", i),
			"Anomaly Limit Vendor",
			fmt.Sprintf("INV%05d", i),
			fmt.Sprintf("INV%05d", i),
			int64(10000),
			"INR",
			now,
		}
	}
	if _, err := pool.CopyFrom(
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
	); err != nil {
		t.Fatalf("bulk copy transactions: %v", err)
	}

	_, err = svc.RunAnomalyDetection(ctx)
	var limitErr *LimitError
	if !errors.As(err, &limitErr) || limitErr.Code != ErrCodeTransactionLimitExceeded {
		t.Fatalf("expected %s, got %v", ErrCodeTransactionLimitExceeded, err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM alerts").Scan(&totalAlerts); err != nil {
		t.Fatalf("count alerts after limit error: %v", err)
	}
	if totalAlerts != 0 {
		t.Fatalf("expected 0 partial alerts on anomaly limit error, got %d", totalAlerts)
	}
}

func TestPostgresIntegration_DashboardSummaryAndAlertFilters(t *testing.T) {
	pool, repo, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	// Empty DB summary returns sensible zeros.
	emptySummary, err := svc.GetDashboardSummary(ctx)
	if err != nil {
		t.Fatalf("empty GetDashboardSummary failed: %v", err)
	}
	if emptySummary != (DashboardSummary{}) {
		t.Fatalf("expected zero DashboardSummary on empty DB, got %+v", emptySummary)
	}

	// Seed dataset covering exact_duplicate, near_duplicate, and rule_anomaly.
	csvData := testCSVHeader +
		"TXN-DASH-1,V-EXACT,Exact Vendor,INV-1001,5000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-DASH-2,V-EXACT,Exact Vendor,INV-1001,5000.00,INR,2026-12-01T12:00:00Z\n" +
		"TXN-DASH-3,V-FUZZY,Fuzzy Vendor,INV-2001,4000.00,INR,2026-12-01T10:00:00Z\n" +
		"TXN-DASH-4,V-FUZZY,Fuzzy Vendor,INV-2007,4000.00,INR,2026-12-02T10:00:00Z\n" +
		"TXN-DASH-5,V-FREQ,Freq Vendor,INV-3001,1000.00,INR,2026-12-05T10:00:00Z\n" +
		"TXN-DASH-6,V-FREQ,Freq Vendor,INV-3002,1200.00,INR,2026-12-05T11:00:00Z\n" +
		"TXN-DASH-7,V-FREQ,Freq Vendor,INV-3003,1400.00,INR,2026-12-05T12:00:00Z\n"

	if _, err := ingSvc.ImportCSV(ctx, "dashboard_seed.csv", []byte(csvData)); err != nil {
		t.Fatalf("seed CSV failed: %v", err)
	}

	if _, err := svc.RunExactDuplicateDetection(ctx); err != nil {
		t.Fatalf("exact detection failed: %v", err)
	}
	if _, err := svc.RunFuzzyDuplicateDetection(ctx); err != nil {
		t.Fatalf("fuzzy detection failed: %v", err)
	}
	if _, err := svc.RunAnomalyDetection(ctx); err != nil {
		t.Fatalf("anomaly detection failed: %v", err)
	}

	// Mark one alert confirmed in DB to test pending vs confirmed status filtering and counts.
	if _, err := pool.Exec(ctx, "UPDATE alerts SET status = 'confirmed' WHERE alert_type = 'near_duplicate'"); err != nil {
		t.Fatalf("update alert status failed: %v", err)
	}

	summary, err := svc.GetDashboardSummary(ctx)
	if err != nil {
		t.Fatalf("GetDashboardSummary failed: %v", err)
	}
	if summary.TotalTransactions != 7 || summary.TotalIngestionBatches != 1 || summary.TotalAlerts != 3 {
		t.Fatalf("unexpected top-level summary counts: %+v", summary)
	}
	if summary.PendingAlerts != 2 || summary.HighAndCriticalAlerts != 2 {
		t.Fatalf("expected PendingAlerts=2 and HighAndCriticalAlerts=2 (exact=90/critical, fuzzy=80/high), got %+v", summary)
	}
	if summary.AlertsByType.ExactDuplicate != 1 || summary.AlertsByType.NearDuplicate != 1 || summary.AlertsByType.RuleAnomaly != 1 {
		t.Fatalf("unexpected AlertsByType: %+v", summary.AlertsByType)
	}
	if summary.AlertsBySeverity.Critical != 1 || summary.AlertsBySeverity.High != 1 || summary.AlertsBySeverity.Medium != 1 {
		t.Fatalf("unexpected AlertsBySeverity: %+v", summary.AlertsBySeverity)
	}

	// Combined filters + Total + pagination.
	filtered, err := svc.ListAlerts(ctx, AlertListQuery{
		Limit:     10,
		Offset:    0,
		AlertType: AlertTypeRuleAnomaly,
		Severity:  SeverityMedium,
		Status:    AlertStatusPending,
		Search:    "TXN-DASH-7",
	})
	if err != nil {
		t.Fatalf("filtered ListAlerts failed: %v", err)
	}
	if filtered.Total != 1 || len(filtered.Alerts) != 1 || filtered.Alerts[0].ExternalTransactionID != "TXN-DASH-7" {
		t.Fatalf("unexpected filtered alerts: %+v", filtered)
	}

	// GetAlertByID works and returns ErrAlertNotFound for unknown IDs.
	fetched, err := repo.GetAlertByID(ctx, filtered.Alerts[0].ID)
	if err != nil || fetched.ID != filtered.Alerts[0].ID {
		t.Fatalf("GetAlertByID failed: %+v, err=%v", fetched, err)
	}
	if _, err := repo.GetAlertByID(ctx, 999999); !errors.Is(err, ErrAlertNotFound) {
		t.Fatalf("expected ErrAlertNotFound, got %v", err)
	}
}

func TestPostgresIntegration_AlertReviewAuditIdempotencyAndConcurrency(t *testing.T) {
	pool, _, svc, ingSvc := setupDetectionIntegrationDB(t)
	ctx := context.Background()

	csvData := testCSVHeader +
		"TXN-REV-1,V-REV-1,Alpha Services,INV-5001,15000.00,INR,2026-12-10T10:00:00Z\n" +
		"TXN-REV-2,V-REV-1,Alpha Services,INV-5001,15000.00,INR,2026-12-10T10:15:00Z\n" +
		"TXN-REV-3,V-REV-2,Beta Supplies,INV-6001,22000.00,INR,2026-12-11T09:00:00Z\n" +
		"TXN-REV-4,V-REV-2,Beta Supplies,INV-6007,22000.00,INR,2026-12-11T10:00:00Z\n" +
		"TXN-REV-5,V-REV-3,Gamma Logistics,INV-7001,9000.00,INR,2026-12-12T09:00:00Z\n" +
		"TXN-REV-6,V-REV-3,Gamma Logistics,INV-7001,9000.00,INR,2026-12-12T09:05:00Z\n"

	if _, err := ingSvc.ImportCSV(ctx, "review_seed.csv", []byte(csvData)); err != nil {
		t.Fatalf("seed CSV failed: %v", err)
	}
	if _, err := svc.RunExactDuplicateDetection(ctx); err != nil {
		t.Fatalf("exact detection failed: %v", err)
	}
	if _, err := svc.RunFuzzyDuplicateDetection(ctx); err != nil {
		t.Fatalf("fuzzy detection failed: %v", err)
	}

	listed, err := svc.ListAlerts(ctx, AlertListQuery{Limit: 10, Offset: 0})
	if err != nil {
		t.Fatalf("ListAlerts failed: %v", err)
	}
	if len(listed.Alerts) != 3 {
		t.Fatalf("expected 3 seeded alerts, got %d", len(listed.Alerts))
	}

	// Map alerts deterministically by type/transaction.
	var exactAlpha, exactGamma, fuzzyBeta Alert
	for _, a := range listed.Alerts {
		switch {
		case a.AlertType == AlertTypeExactDuplicate && a.ExternalTransactionID == "TXN-REV-1":
			exactAlpha = a
		case a.AlertType == AlertTypeExactDuplicate && a.ExternalTransactionID == "TXN-REV-5":
			exactGamma = a
		case a.AlertType == AlertTypeNearDuplicate:
			fuzzyBeta = a
		}
	}
	if exactAlpha.ID == 0 || exactGamma.ID == 0 || fuzzyBeta.ID == 0 {
		t.Fatalf("failed to locate seeded alerts: %+v", listed.Alerts)
	}

	// 1. Pending -> Confirmed preserves evidence, risk score, severity, created_at, and creates 1 audit log.
	confirmRes, err := svc.ReviewAlert(ctx, exactAlpha.ID, AlertStatusConfirmed, "Matched ERP voucher #402.")
	if err != nil {
		t.Fatalf("confirm review failed: %v", err)
	}
	if confirmRes.PreviousStatus != AlertStatusPending || confirmRes.Status != AlertStatusConfirmed || confirmRes.Replayed || confirmRes.Actor != LocalReviewerActor {
		t.Fatalf("unexpected confirm response: %+v", confirmRes)
	}

	afterConfirm, err := svc.GetAlert(ctx, exactAlpha.ID)
	if err != nil {
		t.Fatalf("GetAlert after confirm failed: %v", err)
	}
	if afterConfirm.Status != AlertStatusConfirmed ||
		afterConfirm.RiskScore != exactAlpha.RiskScore ||
		afterConfirm.Severity != exactAlpha.Severity ||
		string(afterConfirm.DetectionDetails) != string(exactAlpha.DetectionDetails) ||
		!afterConfirm.CreatedAt.Equal(exactAlpha.CreatedAt) {
		t.Fatalf("review altered immutable alert fields: before=%+v after=%+v", exactAlpha, afterConfirm)
	}

	// 2. Identical replay returns replayed=true, preserves timestamp, and does not insert a second audit log.
	replayRes, err := svc.ReviewAlert(ctx, exactAlpha.ID, AlertStatusConfirmed, "  Matched ERP voucher #402.  ")
	if err != nil {
		t.Fatalf("idempotent replay failed: %v", err)
	}
	if !replayRes.Replayed || !replayRes.ReviewedAt.Equal(confirmRes.ReviewedAt) || replayRes.Status != AlertStatusConfirmed {
		t.Fatalf("unexpected replay response: %+v (original %+v)", replayRes, confirmRes)
	}

	// 3. Conflicting decision or modified note returns ErrReviewConflict (409).
	if _, err := svc.ReviewAlert(ctx, exactAlpha.ID, AlertStatusDismissed, "Matched ERP voucher #402."); !errors.Is(err, ErrReviewConflict) {
		t.Fatalf("expected ErrReviewConflict for conflicting decision, got %v", err)
	}
	if _, err := svc.ReviewAlert(ctx, exactAlpha.ID, AlertStatusConfirmed, "Different note text."); !errors.Is(err, ErrReviewConflict) {
		t.Fatalf("expected ErrReviewConflict for modified note, got %v", err)
	}

	// 4. Pending -> Dismissed works and updates dashboard summary counts.
	dismissRes, err := svc.ReviewAlert(ctx, fuzzyBeta.ID, AlertStatusDismissed, "Vendor issued credit memo for typo invoice.")
	if err != nil {
		t.Fatalf("dismiss review failed: %v", err)
	}
	if dismissRes.PreviousStatus != AlertStatusPending || dismissRes.Status != AlertStatusDismissed || dismissRes.Replayed {
		t.Fatalf("unexpected dismiss response: %+v", dismissRes)
	}

	// 5. Audit log listing, filtering, pagination, and empty results.
	allAudits, err := svc.ListAuditLogs(ctx, AuditLogListQuery{Limit: 10, Offset: 0, EntityType: AuditEntityTypeAlert})
	if err != nil {
		t.Fatalf("ListAuditLogs failed: %v", err)
	}
	if allAudits.Total != 2 || len(allAudits.AuditLogs) != 2 {
		t.Fatalf("expected exactly 2 audit logs, got total=%d len=%d", allAudits.Total, len(allAudits.AuditLogs))
	}
	if allAudits.AuditLogs[0].EntityID != fuzzyBeta.ID || allAudits.AuditLogs[1].EntityID != exactAlpha.ID {
		t.Fatalf("expected newest-first audit ordering, got %+v", allAudits.AuditLogs)
	}

	alphaAudits, err := svc.ListAuditLogs(ctx, AuditLogListQuery{Limit: 10, Offset: 0, EntityType: AuditEntityTypeAlert, EntityID: &exactAlpha.ID})
	if err != nil {
		t.Fatalf("filtered ListAuditLogs failed: %v", err)
	}
	if alphaAudits.Total != 1 || alphaAudits.AuditLogs[0].Note != "Matched ERP voucher #402." || alphaAudits.AuditLogs[0].PreviousStatus != "pending" || alphaAudits.AuditLogs[0].NewStatus != "confirmed" {
		t.Fatalf("unexpected filtered audit log: %+v", alphaAudits)
	}

	missingID := int64(99999)
	emptyAudits, err := svc.ListAuditLogs(ctx, AuditLogListQuery{Limit: 10, Offset: 0, EntityType: AuditEntityTypeAlert, EntityID: &missingID})
	if err != nil || emptyAudits.Total != 0 || len(emptyAudits.AuditLogs) != 0 {
		t.Fatalf("expected empty audit log slice, got %+v err=%v", emptyAudits, err)
	}

	// 6. Terminal state without matching audit evidence must return ErrReviewConflict rather than fabricating a replay.
	if _, err := pool.Exec(ctx, "UPDATE alerts SET status = 'confirmed' WHERE id = $1", exactGamma.ID); err != nil {
		t.Fatalf("direct status update failed: %v", err)
	}
	if _, err := svc.ReviewAlert(ctx, exactGamma.ID, AlertStatusConfirmed, "Trying to fabricate replay."); !errors.Is(err, ErrReviewConflict) {
		t.Fatalf("expected ErrReviewConflict when audit evidence is missing, got %v", err)
	}

	// Reset exactGamma back to pending for concurrency & rollback tests.
	if _, err := pool.Exec(ctx, "UPDATE alerts SET status = 'pending' WHERE id = $1", exactGamma.ID); err != nil {
		t.Fatalf("reset alert status failed: %v", err)
	}

	// 7. Re-running detection preserves confirmed/dismissed statuses and audit history.
	if _, err := svc.RunExactDuplicateDetection(ctx); err != nil {
		t.Fatalf("re-run exact detection failed: %v", err)
	}
	if _, err := svc.RunFuzzyDuplicateDetection(ctx); err != nil {
		t.Fatalf("re-run fuzzy detection failed: %v", err)
	}
	summary, err := svc.GetDashboardSummary(ctx)
	if err != nil {
		t.Fatalf("GetDashboardSummary failed: %v", err)
	}
	if summary.TotalAlerts != 3 || summary.PendingAlerts != 1 || summary.ConfirmedAlerts != 1 || summary.DismissedAlerts != 1 {
		t.Fatalf("unexpected review dashboard counts: %+v", summary)
	}

	// 8. Audit insertion failure rolls back the alert status update inside the same transaction.
	if _, err := pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION fail_audit_insert_for_test() RETURNS trigger AS $$
		BEGIN
			RAISE EXCEPTION 'simulated audit_logs failure';
		END;
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER trg_fail_audit_insert_for_test
		BEFORE INSERT ON audit_logs
		FOR EACH ROW EXECUTE FUNCTION fail_audit_insert_for_test();
	`); err != nil {
		t.Fatalf("create test trigger failed: %v", err)
	}

	if _, err := svc.ReviewAlert(ctx, exactGamma.ID, AlertStatusConfirmed, "Should roll back."); err == nil {
		t.Fatal("expected ReviewAlert to fail when audit_logs insert trigger raises error")
	}

	if _, err := pool.Exec(ctx, `
		DROP TRIGGER IF EXISTS trg_fail_audit_insert_for_test ON audit_logs;
		DROP FUNCTION IF EXISTS fail_audit_insert_for_test();
	`); err != nil {
		t.Fatalf("drop test trigger failed: %v", err)
	}

	afterRollback, err := svc.GetAlert(ctx, exactGamma.ID)
	if err != nil {
		t.Fatalf("GetAlert after rollback failed: %v", err)
	}
	if afterRollback.Status != AlertStatusPending {
		t.Fatalf("expected alert status to remain pending after audit failure rollback, got %q", afterRollback.Status)
	}

	// 9. Concurrent opposing/identical review requests preserve single transition and single audit log.
	const workers = 6
	startGate := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]AlertReviewResult, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			decision := AlertStatusConfirmed
			note := "Concurrent confirm note"
			if idx%2 == 1 {
				decision = AlertStatusDismissed
				note = "Concurrent dismiss note"
			}
			results[idx], errs[idx] = svc.ReviewAlert(ctx, exactGamma.ID, decision, note)
		}(i)
	}
	close(startGate)
	wg.Wait()

	nonReplayedSuccess := 0
	replayedSuccess := 0
	conflicts := 0
	for i := 0; i < workers; i++ {
		if errs[i] == nil {
			if results[i].Replayed {
				replayedSuccess++
			} else {
				nonReplayedSuccess++
			}
		} else if errors.Is(errs[i], ErrReviewConflict) {
			conflicts++
		} else {
			t.Fatalf("unexpected concurrent review error[%d]: %v", i, errs[i])
		}
	}
	if nonReplayedSuccess != 1 {
		t.Fatalf("expected exactly 1 non-replayed transition, got %d (replayed=%d, conflicts=%d)", nonReplayedSuccess, replayedSuccess, conflicts)
	}

	gammaAudits, err := svc.ListAuditLogs(ctx, AuditLogListQuery{Limit: 10, Offset: 0, EntityType: AuditEntityTypeAlert, EntityID: &exactGamma.ID})
	if err != nil {
		t.Fatalf("query gamma audits failed: %v", err)
	}
	if gammaAudits.Total != 1 {
		t.Fatalf("expected exactly 1 audit entry after concurrent reviews, got %d", gammaAudits.Total)
	}

	gammaAlert, err := svc.GetAlert(ctx, exactGamma.ID)
	if err != nil {
		t.Fatalf("get gamma alert failed: %v", err)
	}
	expectedDismissedCount := 1
	if gammaAlert.Status == AlertStatusDismissed {
		expectedDismissedCount = 2
	}

	// 10. Filtered CSV export returns matching records.
	csvBytes, count, err := svc.ExportAlertsCSV(ctx, AlertListQuery{Status: AlertStatusDismissed})
	if err != nil {
		t.Fatalf("ExportAlertsCSV failed: %v", err)
	}
	if count != expectedDismissedCount || !strings.Contains(string(csvBytes), "TXN-REV-3") || strings.Contains(string(csvBytes), "TXN-REV-1") {
		t.Fatalf("unexpected filtered CSV export (count=%d, expected=%d): %s", count, expectedDismissedCount, string(csvBytes))
	}
}

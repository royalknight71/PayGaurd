package http_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/royalknight71/PayGaurd/backend/internal/database"
	"github.com/royalknight71/PayGaurd/backend/internal/detection"
	apphttp "github.com/royalknight71/PayGaurd/backend/internal/http"
	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

const (
	perfTestDBEnvVar        = "PAYGUARD_DETECTION_TEST_DATABASE_URL"
	expectedPerfTestDB      = "payguard_detection_test"
	perfSamplesPerReadRoute = 30
)

func verifyPerfDBName(dbName string) error {
	if dbName == "" || dbName == "payguard" || dbName != expectedPerfTestDB {
		return fmt.Errorf("refusing destructive perf test cleanup on database %q: %s must target %q", dbName, perfTestDBEnvVar, expectedPerfTestDB)
	}
	return nil
}

func setupIsolatedPerfRouter(t *testing.T) (*pgxpool.Pool, http.Handler) {
	t.Helper()

	if os.Getenv("PAYGUARD_RUN_PERF_BENCH") != "1" {
		t.Skip("set PAYGUARD_RUN_PERF_BENCH=1 to execute PostgreSQL end-to-end performance & EXPLAIN analysis")
	}

	dsn := strings.TrimSpace(os.Getenv(perfTestDBEnvVar))
	if dsn == "" {
		t.Skipf("%s is not set", perfTestDBEnvVar)
	}
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("invalid %s format", perfTestDBEnvVar)
	}
	if err := verifyPerfDBName(strings.TrimPrefix(parsed.Path, "/")); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated test DB failed: %v", err)
	}
	t.Cleanup(pool.Close)

	var actualDB string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&actualDB); err != nil {
		t.Fatalf("current_database check failed: %v", err)
	}
	if err := verifyPerfDBName(actualDB); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(ctx, "TRUNCATE TABLE alerts, audit_logs, transactions, ingestion_batches RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate isolated test DB failed: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ingSvc := ingestion.NewService(ingestion.NewPostgresRepository(pool), logger)
	detSvc := detection.NewService(detection.NewPostgresRepository(pool), logger)
	router := apphttp.NewRouter(logger, pool, ingSvc, detSvc)
	return pool, router
}

func buildPerfCSV(rowCount int) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"external_transaction_id", "vendor_id", "vendor_name", "invoice_reference", "amount", "currency", "transaction_timestamp"})

	baseTime := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	seq := 1
	nextID := func(p string) string {
		id := fmt.Sprintf("PRF-%s-%06d", p, seq)
		seq++
		return id
	}

	// Inject 20 exact pairs, 20 fuzzy pairs, 15 frequency bursts (3 txns each), 10 amount spikes (7 txns each), then unique filler.
	for g := 0; g < 20 && seq+1 <= rowCount; g++ {
		ts := baseTime.Add(time.Duration(g) * 3 * time.Hour).Format(time.RFC3339)
		inv := fmt.Sprintf("INV-PEX-%05d", 1000+g)
		amt := fmt.Sprintf("%d.00", 2500+g*10)
		_ = w.Write([]string{nextID("EX"), fmt.Sprintf("VND-PEX-%03d", g), "Perf Exact Vendor", inv, amt, "INR", ts})
		_ = w.Write([]string{nextID("EX"), fmt.Sprintf("VND-PEX-%03d", g), "Perf Exact Vendor", strings.ToLower(inv), amt, "INR", ts})
	}
	for p := 0; p < 20 && seq+1 <= rowCount; p++ {
		ts := baseTime.Add(time.Duration(p) * 4 * time.Hour).Format(time.RFC3339)
		amt := fmt.Sprintf("%d.00", 3100+p*10)
		_ = w.Write([]string{nextID("FZ"), fmt.Sprintf("VND-PFZ-%03d", p), "Perf Fuzzy Vendor", fmt.Sprintf("INV-PFZ%05d", 1000+p), amt, "INR", ts})
		_ = w.Write([]string{nextID("FZ"), fmt.Sprintf("VND-PFZ-%03d", p), "Perf Fuzzy Vendor", fmt.Sprintf("INV-PFZ%04dX", 100+p), amt, "INR", ts})
	}
	for b := 0; b < 15 && seq+2 <= rowCount; b++ {
		ts := baseTime.Add(time.Duration(b) * 24 * time.Hour)
		for k := 0; k < 3; k++ {
			_ = w.Write([]string{nextID("FQ"), fmt.Sprintf("VND-PFQ-%03d", b), "Perf Freq Vendor", fmt.Sprintf("INVPFQ%03d%d", b, k), fmt.Sprintf("%d.00", 1200+k*100), "INR", ts.Add(time.Duration(k) * time.Hour).Format(time.RFC3339)})
		}
	}
	for s := 0; s < 10 && seq+6 <= rowCount; s++ {
		for k := 0; k < 6; k++ {
			_ = w.Write([]string{nextID("AM"), fmt.Sprintf("VND-PAM-%03d", s), "Perf Amount Vendor", fmt.Sprintf("INVPAM%03d%d", s, k), fmt.Sprintf("%d.00", 2000+k*100), "INR", baseTime.Add(time.Duration(k*5) * 24 * time.Hour).Format(time.RFC3339)})
		}
		_ = w.Write([]string{nextID("AM"), fmt.Sprintf("VND-PAM-%03d", s), "Perf Amount Vendor", fmt.Sprintf("INVPAM%03d9", s), "15000.00", "INR", baseTime.Add(35 * 24 * time.Hour).Format(time.RFC3339)})
	}
	for seq <= rowCount {
		i := seq
		_ = w.Write([]string{nextID("OR"), fmt.Sprintf("VND-POR-%05d", i), "Perf Ordinary Vendor", fmt.Sprintf("INVPOR%06d", i), fmt.Sprintf("%d.00", 500+(i%7000)), "INR", baseTime.Add(time.Duration(i) * 5 * time.Minute).Format(time.RFC3339)})
	}

	w.Flush()
	return buf.Bytes()
}

func makeMultipartUpload(t *testing.T, filename string, csvBytes []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := part.Write(csvBytes); err != nil {
		t.Fatalf("write part failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer failed: %v", err)
	}
	return &body, writer.FormDataContentType()
}

func measureReadSamples(t *testing.T, router http.Handler, method, target string, samples int) (minD, p50D, p95D, maxD time.Duration) {
	t.Helper()
	durations := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		req := httptest.NewRequest(method, target, nil)
		rec := httptest.NewRecorder()
		start := time.Now()
		router.ServeHTTP(rec, req)
		elapsed := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s returned status %d: %s", method, target, rec.Code, rec.Body.String())
		}
		durations = append(durations, elapsed)
	}
	slices.Sort(durations)
	p50Idx := (len(durations) - 1) / 2
	p95Idx := int(float64(len(durations)-1) * 0.95)
	return durations[0], durations[p50Idx], durations[p95Idx], durations[len(durations)-1]
}

func TestPostgresIntegration_EndToEndPerfAndExplain(t *testing.T) {
	pool, router := setupIsolatedPerfRouter(t)
	ctx := context.Background()

	var pgVersion string
	if err := pool.QueryRow(ctx, "SELECT version()").Scan(&pgVersion); err != nil {
		t.Fatalf("SELECT version() failed: %v", err)
	}
	t.Logf("PostgreSQL version: %s", pgVersion)

	// 1. Fresh 5,000-row CSV ingestion + SHA-256 replay
	csv5k := buildPerfCSV(5000)
	body1, ct1 := makeMultipartUpload(t, "perf_5000.csv", csv5k)
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/transactions/import", body1)
	req1.Header.Set("Content-Type", ct1)
	rec1 := httptest.NewRecorder()
	startIngest := time.Now()
	router.ServeHTTP(rec1, req1)
	ingestDur := time.Since(startIngest)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("5k fresh import failed (%d): %s", rec1.Code, rec1.Body.String())
	}

	bodyReplay, ctReplay := makeMultipartUpload(t, "perf_5000.csv", csv5k)
	reqReplay := httptest.NewRequest(http.MethodPost, "/api/v1/transactions/import", bodyReplay)
	reqReplay.Header.Set("Content-Type", ctReplay)
	recReplay := httptest.NewRecorder()
	startReplay := time.Now()
	router.ServeHTTP(recReplay, reqReplay)
	replayDur := time.Since(startReplay)
	if recReplay.Code != http.StatusOK {
		t.Fatalf("5k replay import failed (%d): %s", recReplay.Code, recReplay.Body.String())
	}
	t.Logf("PERF_INGEST_5000: fresh=%s replay=%s", ingestDur, replayDur)

	// 2. Detection runs: first (creates alerts) vs repeated (existing alerts)
	for _, ep := range []struct {
		label string
		path  string
	}{
		{label: "EXACT_5000", path: "/api/v1/detection/exact"},
		{label: "FUZZY_5000", path: "/api/v1/detection/fuzzy"},
		{label: "ANOMALY_5000", path: "/api/v1/detection/anomalies"},
	} {
		recFirst := httptest.NewRecorder()
		t0 := time.Now()
		router.ServeHTTP(recFirst, httptest.NewRequest(http.MethodPost, ep.path, nil))
		dFirst := time.Since(t0)
		if recFirst.Code != http.StatusOK {
			t.Fatalf("%s first failed: %d %s", ep.label, recFirst.Code, recFirst.Body.String())
		}

		recRepeat := httptest.NewRecorder()
		t1 := time.Now()
		router.ServeHTTP(recRepeat, httptest.NewRequest(http.MethodPost, ep.path, nil))
		dRepeat := time.Since(t1)
		if recRepeat.Code != http.StatusOK {
			t.Fatalf("%s repeat failed: %d %s", ep.label, recRepeat.Code, recRepeat.Body.String())
		}
		t.Logf("PERF_%s: first=%s body=%s | repeat=%s body=%s", ep.label, dFirst, recFirst.Body.String(), dRepeat, recRepeat.Body.String())
	}

	// Review a few alerts so audit_logs has real rows for audit query & EXPLAIN
	for id := int64(1); id <= 5; id++ {
		reqRev := httptest.NewRequest(
			http.MethodPost,
			fmt.Sprintf("/api/v1/alerts/%d/review", id),
			strings.NewReader(`{"decision":"confirmed","note":"Verified during Day 8 benchmark"}`),
		)
		reqRev.Header.Set("Content-Type", "application/json")
		recRev := httptest.NewRecorder()
		router.ServeHTTP(recRev, reqRev)
		if recRev.Code != http.StatusOK {
			t.Fatalf("review alert %d failed: %d %s", id, recRev.Code, recRev.Body.String())
		}
	}

	// 3. Read & reporting endpoints (N=30 samples each)
	readRoutes := []struct {
		label string
		path  string
	}{
		{label: "DASHBOARD_SUMMARY", path: "/api/v1/dashboard/summary"},
		{label: "TRANSACTIONS_PAGE", path: "/api/v1/transactions?limit=20&offset=0"},
		{label: "TRANSACTIONS_SEARCH", path: "/api/v1/transactions?limit=20&offset=0&search=VND-PEX"},
		{label: "ALERTS_PAGE", path: "/api/v1/alerts?limit=20&offset=0"},
		{label: "ALERTS_FILTERED", path: "/api/v1/alerts?alert_type=exact_duplicate&severity=critical&status=pending&search=PRF&limit=20&offset=0"},
		{label: "AUDIT_LOGS", path: "/api/v1/audit-logs?entity_type=alert&limit=20&offset=0"},
		{label: "ALERTS_CSV_EXPORT", path: "/api/v1/reports/alerts.csv?status=pending"},
	}

	for _, rt := range readRoutes {
		minD, p50D, p95D, maxD := measureReadSamples(t, router, http.MethodGet, rt.path, perfSamplesPerReadRoute)
		t.Logf("PERF_READ_%s (n=%d): min=%s p50=%s p95=%s max=%s", rt.label, perfSamplesPerReadRoute, minD, p50D, p95D, maxD)
	}

	// 4. EXPLAIN (ANALYZE, BUFFERS) on read-only SELECT queries
	explainQueries := []struct {
		label string
		sql   string
	}{
		{
			label: "DASHBOARD_SUMMARY_SQL",
			sql: `EXPLAIN (ANALYZE, BUFFERS)
				SELECT
					(SELECT COUNT(*) FROM transactions) AS total_transactions,
					(SELECT COUNT(*) FROM ingestion_batches) AS total_ingestion_batches,
					COUNT(*) AS total_alerts,
					COUNT(*) FILTER (WHERE status = 'pending') AS pending_alerts,
					COUNT(*) FILTER (WHERE status = 'confirmed') AS confirmed_alerts,
					COUNT(*) FILTER (WHERE status = 'dismissed') AS dismissed_alerts
				FROM alerts`,
		},
		{
			label: "TRANSACTIONS_LIST_SQL",
			sql: `EXPLAIN (ANALYZE, BUFFERS)
				SELECT id, ingestion_batch_id, external_transaction_id, vendor_id, vendor_name, invoice_reference, normalized_invoice_reference, amount_minor, currency, transaction_timestamp, created_at
				FROM transactions
				ORDER BY transaction_timestamp DESC, id DESC
				LIMIT 20 OFFSET 0`,
		},
		{
			label: "TRANSACTIONS_SEARCH_SQL",
			sql: `EXPLAIN (ANALYZE, BUFFERS)
				SELECT id, external_transaction_id, vendor_id
				FROM transactions
				WHERE external_transaction_id ILIKE '%VND-PEX%' ESCAPE '\'
				   OR vendor_id ILIKE '%VND-PEX%' ESCAPE '\'
				   OR vendor_name ILIKE '%VND-PEX%' ESCAPE '\'
				   OR invoice_reference ILIKE '%VND-PEX%' ESCAPE '\'
				   OR normalized_invoice_reference ILIKE '%VND-PEX%' ESCAPE '\'
				ORDER BY transaction_timestamp DESC, id DESC
				LIMIT 20 OFFSET 0`,
		},
		{
			label: "ALERTS_FILTERED_SQL",
			sql: `EXPLAIN (ANALYZE, BUFFERS)
				SELECT a.id, a.alert_type, a.severity, a.status, t1.external_transaction_id, t2.external_transaction_id
				FROM alerts a
				INNER JOIN transactions t1 ON t1.id = a.transaction_id
				LEFT JOIN transactions t2 ON t2.id = a.related_transaction_id
				WHERE a.alert_type = 'exact_duplicate' AND a.severity = 'critical' AND a.status = 'pending'
				ORDER BY a.id DESC
				LIMIT 20 OFFSET 0`,
		},
		{
			label: "AUDIT_LOGS_SQL",
			sql: `EXPLAIN (ANALYZE, BUFFERS)
				SELECT id, entity_type, entity_id, action, actor, details, created_at
				FROM audit_logs
				WHERE entity_type = 'alert'
				ORDER BY created_at DESC, id DESC
				LIMIT 20 OFFSET 0`,
		},
		{
			label: "DETECTION_READ_SQL",
			sql: `EXPLAIN (ANALYZE, BUFFERS)
				SELECT id, ingestion_batch_id, external_transaction_id, vendor_id, normalized_invoice_reference, currency, amount_minor, transaction_timestamp
				FROM transactions
				ORDER BY id ASC
				LIMIT 10001`,
		},
	}

	for _, eq := range explainQueries {
		rows, err := pool.Query(ctx, eq.sql)
		if err != nil {
			t.Fatalf("EXPLAIN %s failed: %v", eq.label, err)
		}
		var planLines []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				rows.Close()
				t.Fatalf("scan plan %s failed: %v", eq.label, err)
			}
			planLines = append(planLines, line)
		}
		rows.Close()
		t.Logf("EXPLAIN_%s:\n%s", eq.label, strings.Join(planLines, "\n"))
	}
}

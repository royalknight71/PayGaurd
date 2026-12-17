package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/royalknight71/PayGaurd/backend/internal/detection"
	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

type mockPinger struct {
	err error
}

func (m mockPinger) Ping(_ context.Context) error {
	return m.err
}

type mockIngestionService struct {
	importResult ingestion.ImportResult
	importErr    error
	batch        ingestion.IngestionBatch
	batchErr     error
}

func (m mockIngestionService) ImportCSV(_ context.Context, _ string, _ []byte) (ingestion.ImportResult, error) {
	return m.importResult, m.importErr
}

func (m mockIngestionService) GetBatch(_ context.Context, _ int64) (ingestion.IngestionBatch, error) {
	return m.batch, m.batchErr
}

type mockDetectionService struct {
	summary        detection.DetectionSummary
	fuzzySummary   detection.FuzzyDetectionSummary
	anomalySummary detection.AnomalyDetectionSummary
	runErr         error
	alerts         detection.AlertListResult
	listErr        error
}

func (m mockDetectionService) RunExactDuplicateDetection(_ context.Context) (detection.DetectionSummary, error) {
	return m.summary, m.runErr
}

func (m mockDetectionService) RunFuzzyDuplicateDetection(_ context.Context) (detection.FuzzyDetectionSummary, error) {
	return m.fuzzySummary, m.runErr
}

func (m mockDetectionService) RunAnomalyDetection(_ context.Context) (detection.AnomalyDetectionSummary, error) {
	return m.anomalySummary, m.runErr
}

func (m mockDetectionService) ListAlerts(_ context.Context, _ detection.AlertListQuery) (detection.AlertListResult, error) {
	return m.alerts, m.listErr
}

func TestNewRouter_HealthAndReadyRoutes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("health returns 200 even when pinger fails", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{err: errors.New("db down")}, nil, nil)
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("ready returns 200 when pinger succeeds", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{}, nil, nil)
		req := httptest.NewRequest(http.MethodGet, "/ready", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("ready returns 503 when pinger fails", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{err: errors.New("db down")}, nil, nil)
		req := httptest.NewRequest(http.MethodGet, "/ready", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})

	t.Run("ingestion batch route is wired", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{}, mockIngestionService{batch: ingestion.IngestionBatch{ID: 42, Status: ingestion.BatchStatusCompleted}}, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ingestion/batches/42", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("detection exact, fuzzy, anomalies, and alerts routes are wired", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{}, nil, mockDetectionService{
			summary:        detection.DetectionSummary{Status: detection.DetectionStatusCompleted},
			fuzzySummary:   detection.FuzzyDetectionSummary{Status: detection.DetectionStatusCompleted},
			anomalySummary: detection.AnomalyDetectionSummary{Status: detection.DetectionStatusCompleted, RulesEvaluated: 2},
			alerts:         detection.AlertListResult{Alerts: []detection.Alert{}, Limit: 20, Offset: 0},
		})

		reqRun := httptest.NewRequest(http.MethodPost, "/api/v1/detection/exact", nil)
		recRun := httptest.NewRecorder()
		router.ServeHTTP(recRun, reqRun)
		if recRun.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/detection/exact: expected 200, got %d", recRun.Code)
		}

		reqFuzzy := httptest.NewRequest(http.MethodPost, "/api/v1/detection/fuzzy", nil)
		recFuzzy := httptest.NewRecorder()
		router.ServeHTTP(recFuzzy, reqFuzzy)
		if recFuzzy.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/detection/fuzzy: expected 200, got %d", recFuzzy.Code)
		}

		reqAnomalies := httptest.NewRequest(http.MethodPost, "/api/v1/detection/anomalies", nil)
		recAnomalies := httptest.NewRecorder()
		router.ServeHTTP(recAnomalies, reqAnomalies)
		if recAnomalies.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/detection/anomalies: expected 200, got %d", recAnomalies.Code)
		}

		reqList := httptest.NewRequest(http.MethodGet, "/api/v1/alerts", nil)
		recList := httptest.NewRecorder()
		router.ServeHTTP(recList, reqList)
		if recList.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/alerts: expected 200, got %d", recList.Code)
		}
	})
}

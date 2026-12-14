package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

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

func TestNewRouter_HealthAndReadyRoutes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("health returns 200 even when pinger fails", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{err: errors.New("db down")}, nil)
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("ready returns 200 when pinger succeeds", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{}, nil)
		req := httptest.NewRequest(http.MethodGet, "/ready", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("ready returns 503 when pinger fails", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{err: errors.New("db down")}, nil)
		req := httptest.NewRequest(http.MethodGet, "/ready", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})

	t.Run("ingestion batch route is wired", func(t *testing.T) {
		router := NewRouter(logger, mockPinger{}, mockIngestionService{batch: ingestion.IngestionBatch{ID: 42, Status: ingestion.BatchStatusCompleted}})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ingestion/batches/42", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})
}

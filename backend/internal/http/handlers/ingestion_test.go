package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

type fakeIngestionService struct {
	importFn   func(ctx context.Context, filename string, data []byte) (ingestion.ImportResult, error)
	batchFn    func(ctx context.Context, batchID int64) (ingestion.IngestionBatch, error)
	listTxnsFn func(ctx context.Context, query ingestion.TransactionListQuery) (ingestion.TransactionListResult, error)
	listBatFn  func(ctx context.Context, query ingestion.BatchListQuery) (ingestion.BatchListResult, error)
}

func (f *fakeIngestionService) ImportCSV(ctx context.Context, filename string, data []byte) (ingestion.ImportResult, error) {
	return f.importFn(ctx, filename, data)
}

func (f *fakeIngestionService) GetBatch(ctx context.Context, batchID int64) (ingestion.IngestionBatch, error) {
	return f.batchFn(ctx, batchID)
}

func (f *fakeIngestionService) ListTransactions(ctx context.Context, query ingestion.TransactionListQuery) (ingestion.TransactionListResult, error) {
	return f.listTxnsFn(ctx, query)
}

func (f *fakeIngestionService) ListBatches(ctx context.Context, query ingestion.BatchListQuery) (ingestion.BatchListResult, error) {
	return f.listBatFn(ctx, query)
}

func buildMultipartRequest(t *testing.T, fieldName, filename string, content []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if fieldName != "" {
		part, err := writer.CreateFormFile(fieldName, filename)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatalf("write part content: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/transactions/import", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestIngestionHandler_ImportTransactions(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("valid new upload returns 201", func(t *testing.T) {
		errs := []ingestion.RowError{}
		truncated := false
		svc := &fakeIngestionService{
			importFn: func(ctx context.Context, filename string, data []byte) (ingestion.ImportResult, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("expected bounded context deadline")
				}
				if filename != "valid.csv" {
					t.Errorf("expected filename valid.csv, got %q", filename)
				}
				return ingestion.ImportResult{
					BatchID:         1,
					Status:          ingestion.BatchStatusCompleted,
					Replayed:        false,
					TotalRows:       2,
					AcceptedRows:    2,
					RejectedRows:    0,
					Errors:          &errs,
					ErrorsTruncated: &truncated,
				}, nil
			},
		}

		h := NewIngestionHandler(svc, logger)
		req := buildMultipartRequest(t, "file", "valid.csv", []byte("csv-content"))
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
		}

		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if body["replayed"] != false || body["batch_id"] != float64(1) {
			t.Errorf("unexpected response body: %+v", body)
		}
	})

	t.Run("replayed upload returns 200", func(t *testing.T) {
		svc := &fakeIngestionService{
			importFn: func(_ context.Context, _ string, _ []byte) (ingestion.ImportResult, error) {
				return ingestion.ImportResult{
					BatchID:      1,
					Status:       ingestion.BatchStatusCompleted,
					Replayed:     true,
					TotalRows:    5,
					AcceptedRows: 3,
					RejectedRows: 2,
				}, nil
			},
		}

		h := NewIngestionHandler(svc, logger)
		req := buildMultipartRequest(t, "file", "valid.csv", []byte("csv-content"))
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), `"errors"`) {
			t.Errorf("replayed response should not include errors field: %s", rec.Body.String())
		}
	})

	t.Run("missing file field returns 400", func(t *testing.T) {
		h := NewIngestionHandler(&fakeIngestionService{}, logger)
		req := buildMultipartRequest(t, "other_field", "valid.csv", []byte("csv-content"))
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-multipart content type returns 415", func(t *testing.T) {
		h := NewIngestionHandler(&fakeIngestionService{}, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/transactions/import", strings.NewReader("raw"))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415, got %d", rec.Code)
		}
	})

	t.Run("invalid multipart payload returns 400", func(t *testing.T) {
		h := NewIngestionHandler(&fakeIngestionService{}, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/transactions/import", strings.NewReader("not-multipart"))
		req.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("oversized upload returns 413", func(t *testing.T) {
		h := NewIngestionHandler(&fakeIngestionService{}, logger)
		oversized := bytes.Repeat([]byte("a"), ingestion.MaxCSVFileBytes+1)
		req := buildMultipartRequest(t, "file", "huge.csv", oversized)
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected 413, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("file validation error maps to 400", func(t *testing.T) {
		svc := &fakeIngestionService{
			importFn: func(_ context.Context, _ string, _ []byte) (ingestion.ImportResult, error) {
				return ingestion.ImportResult{}, &ingestion.FileError{
					HTTPStatus: http.StatusBadRequest,
					Code:       ingestion.ErrCodeMalformedCSV,
					Message:    "CSV file is structurally malformed",
				}
			},
		}
		h := NewIngestionHandler(svc, logger)
		req := buildMultipartRequest(t, "file", "bad.csv", []byte("bad"))
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("unexpected service error returns sanitized 500", func(t *testing.T) {
		svc := &fakeIngestionService{
			importFn: func(_ context.Context, _ string, _ []byte) (ingestion.ImportResult, error) {
				return ingestion.ImportResult{}, errors.New("pq: password authentication failed for user payguard")
			},
		}
		h := NewIngestionHandler(svc, logger)
		req := buildMultipartRequest(t, "file", "valid.csv", []byte("data"))
		rec := httptest.NewRecorder()
		h.ImportTransactions(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "password authentication failed") {
			t.Fatalf("raw internal error leaked to client: %s", rec.Body.String())
		}
	})
}

func TestIngestionHandler_GetIngestionBatch(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	muxWithHandler := func(svc IngestionService) *http.ServeMux {
		mux := http.NewServeMux()
		h := NewIngestionHandler(svc, logger)
		mux.HandleFunc("GET /api/v1/ingestion/batches/{id}", h.GetIngestionBatch)
		return mux
	}

	t.Run("valid batch returns 200", func(t *testing.T) {
		now := time.Now().UTC()
		mux := muxWithHandler(&fakeIngestionService{
			batchFn: func(_ context.Context, batchID int64) (ingestion.IngestionBatch, error) {
				return ingestion.IngestionBatch{
					ID:               batchID,
					OriginalFilename: "valid.csv",
					FileHash:         strings.Repeat("a", 64),
					Status:           ingestion.BatchStatusCompleted,
					TotalRows:        5,
					AcceptedRows:     4,
					RejectedRows:     1,
					CreatedAt:        now,
					CompletedAt:      &now,
				}, nil
			},
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/ingestion/batches/12", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid batch id returns 400", func(t *testing.T) {
		mux := muxWithHandler(&fakeIngestionService{})
		for _, badID := range []string{"abc", "0", "-3"} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/ingestion/batches/"+badID, nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("id=%q: expected 400, got %d", badID, rec.Code)
			}
		}
	})

	t.Run("missing batch returns 404", func(t *testing.T) {
		mux := muxWithHandler(&fakeIngestionService{
			batchFn: func(_ context.Context, _ int64) (ingestion.IngestionBatch, error) {
				return ingestion.IngestionBatch{}, ingestion.ErrBatchNotFound
			},
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/ingestion/batches/999", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}
	})

	t.Run("unexpected error returns sanitized 500", func(t *testing.T) {
		mux := muxWithHandler(&fakeIngestionService{
			batchFn: func(_ context.Context, _ int64) (ingestion.IngestionBatch, error) {
				return ingestion.IngestionBatch{}, errors.New("dial tcp 127.0.0.1:5433: connection refused")
			},
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/ingestion/batches/1", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "connection refused") {
			t.Fatalf("raw DB error leaked to client: %s", rec.Body.String())
		}
	})
}

func TestIngestionHandler_ListTransactions(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("returns 200 with stringified amount_minor and total", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		svc := &fakeIngestionService{
			listTxnsFn: func(_ context.Context, q ingestion.TransactionListQuery) (ingestion.TransactionListResult, error) {
				if q.Limit != 10 || q.Offset != 5 || q.Search != "INV101" {
					t.Fatalf("unexpected query: %+v", q)
				}
				return ingestion.TransactionListResult{
					Transactions: []ingestion.TransactionRecord{
						{
							ID:                         1,
							IngestionBatchID:           2,
							ExternalTransactionID:      "TXN-1",
							VendorID:                   "V001",
							VendorName:                 "Alpha",
							InvoiceReference:           "INV-101",
							NormalizedInvoiceReference: "INV101",
							AmountMinor:                "9007199254740999",
							Currency:                   "INR",
							TransactionTimestamp:       now,
							CreatedAt:                  now,
						},
					},
					Limit:  q.Limit,
					Offset: q.Offset,
					Total:  42,
				}, nil
			},
		}

		h := NewIngestionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions?limit=10&offset=5&search=%20INV101%20", nil)
		rec := httptest.NewRecorder()
		h.ListTransactions(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"amount_minor":"9007199254740999"`) {
			t.Fatalf("expected precision-safe string amount_minor, got %s", rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"total":42`) {
			t.Fatalf("expected total=42, got %s", rec.Body.String())
		}
	})

	t.Run("rejects invalid limit, offset, and overly long search", func(t *testing.T) {
		h := NewIngestionHandler(&fakeIngestionService{}, logger)
		for _, target := range []string{
			"/api/v1/transactions?limit=0",
			"/api/v1/transactions?limit=101",
			"/api/v1/transactions?limit=abc",
			"/api/v1/transactions?offset=-1",
			"/api/v1/transactions?search=" + strings.Repeat("x", ingestion.MaxSearchQueryLen+1),
		} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			h.ListTransactions(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", target, rec.Code)
			}
		}
	})

	t.Run("sanitizes internal error and handles nil service", func(t *testing.T) {
		h := NewIngestionHandler(&fakeIngestionService{
			listTxnsFn: func(_ context.Context, _ ingestion.TransactionListQuery) (ingestion.TransactionListResult, error) {
				return ingestion.TransactionListResult{}, errors.New("SQLSTATE 42P01 missing table")
			},
		}, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions", nil)
		rec := httptest.NewRecorder()
		h.ListTransactions(rec, req)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "SQLSTATE") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec.Code, rec.Body.String())
		}

		hNil := NewIngestionHandler(nil, logger)
		reqNil := httptest.NewRequest(http.MethodGet, "/api/v1/transactions", nil)
		recNil := httptest.NewRecorder()
		hNil.ListTransactions(recNil, reqNil)
		if recNil.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", recNil.Code)
		}
	})
}

func TestIngestionHandler_ListIngestionBatches(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("returns 200 with batches and pagination", func(t *testing.T) {
		svc := &fakeIngestionService{
			listBatFn: func(_ context.Context, q ingestion.BatchListQuery) (ingestion.BatchListResult, error) {
				if q.Limit != 5 || q.Offset != 10 {
					t.Fatalf("unexpected query: %+v", q)
				}
				return ingestion.BatchListResult{
					Batches: []ingestion.IngestionBatch{{ID: 3, OriginalFilename: "a.csv", Status: "completed"}},
					Limit:   q.Limit,
					Offset:  q.Offset,
					Total:   12,
				}, nil
			},
		}
		h := NewIngestionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ingestion/batches?limit=5&offset=10", nil)
		rec := httptest.NewRecorder()
		h.ListIngestionBatches(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total":12`) {
			t.Fatalf("expected 200 with total=12, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects invalid limit or offset", func(t *testing.T) {
		h := NewIngestionHandler(&fakeIngestionService{}, logger)
		for _, target := range []string{"/api/v1/ingestion/batches?limit=0", "/api/v1/ingestion/batches?offset=-2"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			h.ListIngestionBatches(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", target, rec.Code)
			}
		}
	})
}

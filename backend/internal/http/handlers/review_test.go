package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/royalknight71/PayGaurd/backend/internal/detection"
)

func TestDetectionHandler_ReviewAlert(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	newMux := func(svc DetectionService) *http.ServeMux {
		mux := http.NewServeMux()
		h := NewDetectionHandler(svc, logger)
		mux.HandleFunc("POST /api/v1/alerts/{id}/review", h.ReviewAlert)
		return mux
	}

	t.Run("valid confirmed review returns 200", func(t *testing.T) {
		mux := newMux(&fakeDetectionService{
			reviewFn: func(_ context.Context, alertID int64, decision, note string) (detection.AlertReviewResult, error) {
				if alertID != 12 || decision != "confirmed" || note != "Verified invoice." {
					t.Fatalf("unexpected args: id=%d decision=%q note=%q", alertID, decision, note)
				}
				return detection.AlertReviewResult{
					AlertID:        12,
					PreviousStatus: detection.AlertStatusPending,
					Status:         detection.AlertStatusConfirmed,
					Actor:          detection.LocalReviewerActor,
					Note:           note,
					ReviewedAt:     now,
					Replayed:       false,
				}, nil
			},
		})

		req := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/alerts/12/review",
			strings.NewReader(`{"decision":"confirmed","note":"Verified invoice."}`),
		)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}

		var got detection.AlertReviewResult
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("invalid json response: %v", err)
		}
		if got.AlertID != 12 || got.PreviousStatus != "pending" || got.Status != "confirmed" || got.Replayed {
			t.Fatalf("unexpected response payload: %+v", got)
		}
	})

	t.Run("replayed review returns 200 with replayed=true", func(t *testing.T) {
		mux := newMux(&fakeDetectionService{
			reviewFn: func(_ context.Context, alertID int64, decision, note string) (detection.AlertReviewResult, error) {
				return detection.AlertReviewResult{
					AlertID:        alertID,
					PreviousStatus: detection.AlertStatusPending,
					Status:         decision,
					Actor:          detection.LocalReviewerActor,
					Note:           note,
					ReviewedAt:     now,
					Replayed:       true,
				}, nil
			},
		})

		req := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/alerts/12/review",
			strings.NewReader(`{"decision":"dismissed","note":"Duplicate already reversed."}`),
		)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"replayed":true`) {
			t.Fatalf("expected 200 with replayed=true, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects invalid alert ID, malformed JSON, unknown fields, and trailing JSON", func(t *testing.T) {
		mux := newMux(&fakeDetectionService{})

		cases := []struct {
			name string
			path string
			body string
			code string
		}{
			{name: "non-numeric id", path: "/api/v1/alerts/abc/review", body: `{"decision":"confirmed","note":"ok"}`, code: detection.ErrCodeInvalidAlertID},
			{name: "zero id", path: "/api/v1/alerts/0/review", body: `{"decision":"confirmed","note":"ok"}`, code: detection.ErrCodeInvalidAlertID},
			{name: "malformed json", path: "/api/v1/alerts/5/review", body: `{"decision":"confirmed"`, code: detection.ErrCodeInvalidJSON},
			{name: "empty body", path: "/api/v1/alerts/5/review", body: ``, code: detection.ErrCodeInvalidJSON},
			{name: "unknown actor field", path: "/api/v1/alerts/5/review", body: `{"decision":"confirmed","note":"ok","actor":"admin"}`, code: detection.ErrCodeInvalidJSON},
			{name: "trailing json object", path: "/api/v1/alerts/5/review", body: `{"decision":"confirmed","note":"ok"}{"extra":1}`, code: detection.ErrCodeInvalidJSON},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)

				if rec.Code != http.StatusBadRequest {
					t.Fatalf("expected 400, got %d (%s)", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), tc.code) {
					t.Fatalf("expected code %s, got %s", tc.code, rec.Body.String())
				}
			})
		}
	})

	t.Run("maps domain errors to 400, 404, 409, 413, 415, and sanitized 500", func(t *testing.T) {
		mux := newMux(&fakeDetectionService{
			reviewFn: func(_ context.Context, alertID int64, decision, note string) (detection.AlertReviewResult, error) {
				switch alertID {
				case 404:
					return detection.AlertReviewResult{}, detection.ErrAlertNotFound
				case 409:
					return detection.AlertReviewResult{}, detection.ErrReviewConflict
				case 500:
					return detection.AlertReviewResult{}, errors.New("ERROR: deadlock detected (SQLSTATE 40P01)")
				default:
					if decision == "invalid" {
						return detection.AlertReviewResult{}, detection.ErrInvalidReviewDecision
					}
					if strings.TrimSpace(note) == "" {
						return detection.AlertReviewResult{}, detection.ErrInvalidReviewNote
					}
					return detection.AlertReviewResult{}, nil
				}
			},
		})

		// 400 invalid decision
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/1/review", strings.NewReader(`{"decision":"invalid","note":"ok"}`)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), detection.ErrCodeInvalidReviewDecision) {
			t.Fatalf("expected 400 INVALID_REVIEW_DECISION, got %d (%s)", rec.Code, rec.Body.String())
		}

		// 400 empty note
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/1/review", strings.NewReader(`{"decision":"confirmed","note":"   "}`)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), detection.ErrCodeInvalidReviewNote) {
			t.Fatalf("expected 400 INVALID_REVIEW_NOTE, got %d (%s)", rec.Code, rec.Body.String())
		}

		// 404 alert not found
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/404/review", strings.NewReader(`{"decision":"confirmed","note":"ok"}`)))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), detection.ErrCodeAlertNotFound) {
			t.Fatalf("expected 404 ALERT_NOT_FOUND, got %d (%s)", rec.Code, rec.Body.String())
		}

		// 409 conflict
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/409/review", strings.NewReader(`{"decision":"confirmed","note":"ok"}`)))
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), detection.ErrCodeReviewConflict) {
			t.Fatalf("expected 409 REVIEW_CONFLICT, got %d (%s)", rec.Code, rec.Body.String())
		}

		// 413 oversized payload
		oversizedBody := `{"decision":"confirmed","note":"` + strings.Repeat("a", maxReviewRequestBodyBytes+100) + `"}`
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/1/review", strings.NewReader(oversizedBody)))
		if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), detection.ErrCodeRequestTooLarge) {
			t.Fatalf("expected 413 REQUEST_TOO_LARGE, got %d (%s)", rec.Code, rec.Body.String())
		}

		// 415 non-json content type
		req415 := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/1/review", strings.NewReader(`{"decision":"confirmed","note":"ok"}`))
		req415.Header.Set("Content-Type", "text/plain")
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, req415)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415, got %d (%s)", rec.Code, rec.Body.String())
		}

		// 500 sanitized internal error
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/500/review", strings.NewReader(`{"decision":"confirmed","note":"ok"}`)))
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "SQLSTATE") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec.Code, rec.Body.String())
		}
	})
}

func TestDetectionHandler_ListAuditLogs(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	t.Run("parses entity_type, entity_id, limit, offset and returns 200", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{
			auditLogsFn: func(_ context.Context, q detection.AuditLogListQuery) (detection.AuditLogListResult, error) {
				if q.EntityType != "alert" || q.EntityID == nil || *q.EntityID != 12 || q.Limit != 10 || q.Offset != 5 {
					t.Fatalf("unexpected query: %+v", q)
				}
				return detection.AuditLogListResult{
					AuditLogs: []detection.AuditLogEntry{
						{
							ID:             1,
							EntityType:     "alert",
							EntityID:       12,
							Action:         detection.AuditActionAlertReview,
							Actor:          detection.LocalReviewerActor,
							PreviousStatus: "pending",
							NewStatus:      "confirmed",
							Note:           "Matched invoice.",
							Details:        `{"previous_status":"pending","new_status":"confirmed","note":"Matched invoice."}`,
							CreatedAt:      now,
						},
					},
					Limit:  10,
					Offset: 5,
					Total:  1,
				}, nil
			},
		}, logger)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/audit-logs?entity_type=alert&entity_id=12&limit=10&offset=5", nil)
		rec := httptest.NewRecorder()
		h.ListAuditLogs(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local-reviewer"`) {
			t.Fatalf("expected 200 with audit log entry, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects invalid limit, offset, entity_type, and entity_id", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{}, logger)

		for _, target := range []string{
			"/api/v1/audit-logs?limit=0",
			"/api/v1/audit-logs?limit=101",
			"/api/v1/audit-logs?offset=-1",
			"/api/v1/audit-logs?entity_type=user",
			"/api/v1/audit-logs?entity_id=abc",
			"/api/v1/audit-logs?entity_id=0",
		} {
			rec := httptest.NewRecorder()
			h.ListAuditLogs(rec, httptest.NewRequest(http.MethodGet, target, nil))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d (%s)", target, rec.Code, rec.Body.String())
			}
		}
	})
}

func TestDetectionHandler_ExportAlertsCSV(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("exports CSV with attachment headers and combined filters", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{
			exportFn: func(_ context.Context, q detection.AlertListQuery) ([]byte, int, error) {
				if q.AlertType != "exact_duplicate" || q.Severity != "critical" || q.Status != "confirmed" || q.Search != "TXN-1" {
					t.Fatalf("unexpected export filters: %+v", q)
				}
				return []byte("Alert ID,Alert Type\n12,exact_duplicate\n"), 1, nil
			},
		}, logger)

		req := httptest.NewRequest(
			http.MethodGet,
			"/api/v1/reports/alerts.csv?alert_type=exact_duplicate&severity=critical&status=confirmed&search=TXN-1",
			nil,
		)
		rec := httptest.NewRecorder()
		h.ExportAlertsCSV(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
			t.Fatalf("expected text/csv Content-Type, got %q", ct)
		}
		if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "payguard-alerts-report.csv") {
			t.Fatalf("unexpected Content-Disposition: %q", cd)
		}
		if rec.Header().Get("X-Export-Row-Count") != "1" {
			t.Fatalf("expected X-Export-Row-Count=1, got %q", rec.Header().Get("X-Export-Row-Count"))
		}
		if !strings.Contains(rec.Body.String(), "Alert ID,Alert Type") {
			t.Fatalf("unexpected CSV body: %q", rec.Body.String())
		}
	})

	t.Run("rejects invalid filters with 400 and export limit exceeded with 422 before sending CSV", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{
			exportFn: func(_ context.Context, _ detection.AlertListQuery) ([]byte, int, error) {
				return nil, 0, detection.ErrExportLimitExceeded
			},
		}, logger)

		recBad := httptest.NewRecorder()
		h.ExportAlertsCSV(recBad, httptest.NewRequest(http.MethodGet, "/api/v1/reports/alerts.csv?status=bogus", nil))
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid status filter, got %d", recBad.Code)
		}

		recLimit := httptest.NewRecorder()
		h.ExportAlertsCSV(recLimit, httptest.NewRequest(http.MethodGet, "/api/v1/reports/alerts.csv", nil))
		if recLimit.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for export limit exceeded, got %d (%s)", recLimit.Code, recLimit.Body.String())
		}
		if strings.Contains(recLimit.Header().Get("Content-Type"), "text/csv") {
			t.Fatal("must not send text/csv header on limit error")
		}
		if !strings.Contains(recLimit.Body.String(), detection.ErrCodeExportLimitExceeded) {
			t.Fatalf("expected EXPORT_ROW_LIMIT_EXCEEDED in body, got %s", recLimit.Body.String())
		}
	})
}

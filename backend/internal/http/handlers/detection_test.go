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

type fakeDetectionService struct {
	runFn        func(ctx context.Context) (detection.DetectionSummary, error)
	runFuzzyFn   func(ctx context.Context) (detection.FuzzyDetectionSummary, error)
	runAnomalyFn func(ctx context.Context) (detection.AnomalyDetectionSummary, error)
	listFn       func(ctx context.Context, query detection.AlertListQuery) (detection.AlertListResult, error)
	exportFn     func(ctx context.Context, query detection.AlertListQuery) ([]byte, int, error)
	getAlertFn   func(ctx context.Context, alertID int64) (detection.Alert, error)
	dashboardFn  func(ctx context.Context) (detection.DashboardSummary, error)
	reviewFn     func(ctx context.Context, alertID int64, decision, note string) (detection.AlertReviewResult, error)
	auditLogsFn  func(ctx context.Context, query detection.AuditLogListQuery) (detection.AuditLogListResult, error)
}

func (f *fakeDetectionService) RunExactDuplicateDetection(ctx context.Context) (detection.DetectionSummary, error) {
	return f.runFn(ctx)
}

func (f *fakeDetectionService) RunFuzzyDuplicateDetection(ctx context.Context) (detection.FuzzyDetectionSummary, error) {
	if f.runFuzzyFn == nil {
		return detection.FuzzyDetectionSummary{}, nil
	}
	return f.runFuzzyFn(ctx)
}

func (f *fakeDetectionService) RunAnomalyDetection(ctx context.Context) (detection.AnomalyDetectionSummary, error) {
	if f.runAnomalyFn == nil {
		return detection.AnomalyDetectionSummary{}, nil
	}
	return f.runAnomalyFn(ctx)
}

func (f *fakeDetectionService) ListAlerts(ctx context.Context, query detection.AlertListQuery) (detection.AlertListResult, error) {
	return f.listFn(ctx, query)
}

func (f *fakeDetectionService) GetAlert(ctx context.Context, alertID int64) (detection.Alert, error) {
	return f.getAlertFn(ctx, alertID)
}

func (f *fakeDetectionService) GetDashboardSummary(ctx context.Context) (detection.DashboardSummary, error) {
	return f.dashboardFn(ctx)
}

func (f *fakeDetectionService) ExportAlertsCSV(ctx context.Context, query detection.AlertListQuery) ([]byte, int, error) {
	if f.exportFn == nil {
		return nil, 0, nil
	}
	return f.exportFn(ctx, query)
}

func (f *fakeDetectionService) ReviewAlert(ctx context.Context, alertID int64, decision, note string) (detection.AlertReviewResult, error) {
	if f.reviewFn == nil {
		return detection.AlertReviewResult{}, nil
	}
	return f.reviewFn(ctx, alertID, decision, note)
}

func (f *fakeDetectionService) ListAuditLogs(ctx context.Context, query detection.AuditLogListQuery) (detection.AuditLogListResult, error) {
	if f.auditLogsFn == nil {
		return detection.AuditLogListResult{AuditLogs: []detection.AuditLogEntry{}, Limit: query.Limit, Offset: query.Offset}, nil
	}
	return f.auditLogsFn(ctx, query)
}

func TestDetectionHandler_RunExactDetection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("success returns 200 with detection summary", func(t *testing.T) {
		svc := &fakeDetectionService{
			runFn: func(ctx context.Context) (detection.DetectionSummary, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("expected bounded context deadline")
				}
				return detection.DetectionSummary{
					Status:                detection.DetectionStatusCompleted,
					TransactionsScanned:   11,
					DuplicateGroups:       2,
					CandidatePairs:        2,
					AlertsCreated:         2,
					AlertsAlreadyExisting: 0,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/exact", nil)
		rec := httptest.NewRecorder()
		h.RunExactDetection(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}

		var got detection.DetectionSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if got.TransactionsScanned != 11 || got.AlertsCreated != 2 || got.Status != "completed" {
			t.Fatalf("unexpected summary: %+v", got)
		}
	})

	t.Run("zero-result detection returns 200", func(t *testing.T) {
		svc := &fakeDetectionService{
			runFn: func(_ context.Context) (detection.DetectionSummary, error) {
				return detection.DetectionSummary{
					Status: detection.DetectionStatusCompleted,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/exact", nil)
		rec := httptest.NewRecorder()
		h.RunExactDetection(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("detection limit error maps to 422", func(t *testing.T) {
		svc := &fakeDetectionService{
			runFn: func(_ context.Context) (detection.DetectionSummary, error) {
				return detection.DetectionSummary{}, &detection.LimitError{
					HTTPStatus: http.StatusUnprocessableEntity,
					Code:       detection.ErrCodePairLimitExceeded,
					Message:    "Generated exact duplicate candidate pairs exceed maximum supported limit of 10000 pairs per run",
				}
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/exact", nil)
		rec := httptest.NewRecorder()
		h.RunExactDetection(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d (%s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), detection.ErrCodePairLimitExceeded) {
			t.Fatalf("expected error code in body, got %s", rec.Body.String())
		}
	})

	t.Run("unexpected error returns sanitized 500", func(t *testing.T) {
		svc := &fakeDetectionService{
			runFn: func(_ context.Context) (detection.DetectionSummary, error) {
				return detection.DetectionSummary{}, errors.New("ERROR: relation \"alerts\" does not exist (SQLSTATE 42P01)")
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/exact", nil)
		rec := httptest.NewRecorder()
		h.RunExactDetection(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "SQLSTATE") || strings.Contains(rec.Body.String(), "42P01") {
			t.Fatalf("raw SQL error leaked to client: %s", rec.Body.String())
		}
	})

	t.Run("nil service returns 503", func(t *testing.T) {
		h := NewDetectionHandler(nil, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/exact", nil)
		rec := httptest.NewRecorder()
		h.RunExactDetection(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})
}

func TestDetectionHandler_ListAlerts(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("returns 200 with populated alerts", func(t *testing.T) {
		relID := int64(9)
		relExt := "TXN-DUP-002"
		now := time.Date(2026, 12, 15, 5, 0, 0, 0, time.UTC)

		svc := &fakeDetectionService{
			listFn: func(_ context.Context, q detection.AlertListQuery) (detection.AlertListResult, error) {
				if q.Limit != 20 || q.Offset != 0 || q.AlertType != "" {
					t.Errorf("unexpected default query: %+v", q)
				}
				return detection.AlertListResult{
					Alerts: []detection.Alert{
						{
							ID:                           1,
							AlertType:                    detection.AlertTypeExactDuplicate,
							TransactionID:                8,
							RelatedTransactionID:         &relID,
							ExternalTransactionID:        "TXN-DUP-001",
							RelatedExternalTransactionID: &relExt,
							RiskScore:                    80,
							Severity:                     "high",
							Status:                       "pending",
							Reason:                       detection.ExactDuplicateAlertReason,
							DetectionDetails:             json.RawMessage(`{"algorithm":"hashmap_exact_match"}`),
							CreatedAt:                    now,
							UpdatedAt:                    now,
						},
					},
					Limit:  q.Limit,
					Offset: q.Offset,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts", nil)
		rec := httptest.NewRecorder()
		h.ListAlerts(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"TXN-DUP-001"`) {
			t.Fatalf("expected external transaction id in body: %s", rec.Body.String())
		}
	})

	t.Run("empty alert list serializes empty array not null", func(t *testing.T) {
		svc := &fakeDetectionService{
			listFn: func(_ context.Context, q detection.AlertListQuery) (detection.AlertListResult, error) {
				return detection.AlertListResult{
					Alerts: []detection.Alert{},
					Limit:  q.Limit,
					Offset: q.Offset,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts", nil)
		rec := httptest.NewRecorder()
		h.ListAlerts(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"alerts":[]`) {
			t.Fatalf("expected empty alerts JSON array, got %s", rec.Body.String())
		}
	})

	t.Run("accepts valid pagination and alert_type filter", func(t *testing.T) {
		svc := &fakeDetectionService{
			listFn: func(_ context.Context, q detection.AlertListQuery) (detection.AlertListResult, error) {
				if q.Limit != 50 || q.Offset != 10 || q.AlertType != detection.AlertTypeExactDuplicate {
					t.Errorf("unexpected parsed query: %+v", q)
				}
				return detection.AlertListResult{Alerts: []detection.Alert{}, Limit: q.Limit, Offset: q.Offset}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts?limit=50&offset=10&alert_type=exact_duplicate", nil)
		rec := httptest.NewRecorder()
		h.ListAlerts(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects invalid pagination parameters with 400", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{}, logger)
		invalidURLs := []string{
			"/api/v1/alerts?limit=-1",
			"/api/v1/alerts?limit=0",
			"/api/v1/alerts?limit=101",
			"/api/v1/alerts?limit=abc",
			"/api/v1/alerts?offset=-1",
			"/api/v1/alerts?offset=xyz",
		}
		for _, target := range invalidURLs {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			h.ListAlerts(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d (%s)", target, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("rejects unsupported alert_type filter with 400", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{}, logger)
		for _, target := range []string{"/api/v1/alerts?alert_type=fraud", "/api/v1/alerts?alert_type="} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			h.ListAlerts(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", target, rec.Code)
			}
			if !strings.Contains(rec.Body.String(), detection.ErrCodeInvalidAlertType) {
				t.Errorf("%s: expected error code %s, got %s", target, detection.ErrCodeInvalidAlertType, rec.Body.String())
			}
		}
	})

	t.Run("unexpected error returns sanitized 500", func(t *testing.T) {
		svc := &fakeDetectionService{
			listFn: func(_ context.Context, _ detection.AlertListQuery) (detection.AlertListResult, error) {
				return detection.AlertListResult{}, errors.New("dial tcp 127.0.0.1:5433: i/o timeout")
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts", nil)
		rec := httptest.NewRecorder()
		h.ListAlerts(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "5433") {
			t.Fatalf("raw DB error leaked to client: %s", rec.Body.String())
		}
	})

	t.Run("accepts near_duplicate alert_type filter and combined retrieval", func(t *testing.T) {
		relID := int64(13)
		relExt := "TXN-FUZ-002"
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

		svc := &fakeDetectionService{
			listFn: func(_ context.Context, q detection.AlertListQuery) (detection.AlertListResult, error) {
				if q.AlertType == detection.AlertTypeNearDuplicate {
					return detection.AlertListResult{
						Alerts: []detection.Alert{
							{
								ID:                           3,
								AlertType:                    detection.AlertTypeNearDuplicate,
								TransactionID:                12,
								RelatedTransactionID:         &relID,
								ExternalTransactionID:        "TXN-FUZ-001",
								RelatedExternalTransactionID: &relExt,
								RiskScore:                    detection.ProvisionalNearDuplicateRiskScore,
								Severity:                     detection.ProvisionalNearDuplicateSeverity,
								Status:                       detection.AlertStatusPending,
								Reason:                       detection.NearDuplicateAlertReason,
								DetectionDetails:             json.RawMessage(`{"algorithm":"levenshtein_fuzzy_match","edit_distance":1,"similarity_percent":85.71}`),
								CreatedAt:                    now,
								UpdatedAt:                    now,
							},
						},
						Limit:  q.Limit,
						Offset: q.Offset,
					}, nil
				}
				return detection.AlertListResult{
					Alerts: []detection.Alert{
						{ID: 3, AlertType: detection.AlertTypeNearDuplicate, DetectionDetails: json.RawMessage(`{}`)},
						{ID: 1, AlertType: detection.AlertTypeExactDuplicate, DetectionDetails: json.RawMessage(`{}`)},
					},
					Limit:  q.Limit,
					Offset: q.Offset,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		reqFuzzy := httptest.NewRequest(http.MethodGet, "/api/v1/alerts?alert_type=near_duplicate", nil)
		recFuzzy := httptest.NewRecorder()
		h.ListAlerts(recFuzzy, reqFuzzy)
		if recFuzzy.Code != http.StatusOK || !strings.Contains(recFuzzy.Body.String(), `"near_duplicate"`) {
			t.Fatalf("unexpected near_duplicate response: %d %s", recFuzzy.Code, recFuzzy.Body.String())
		}

		reqCombined := httptest.NewRequest(http.MethodGet, "/api/v1/alerts?limit=20&offset=0", nil)
		recCombined := httptest.NewRecorder()
		h.ListAlerts(recCombined, reqCombined)
		if recCombined.Code != http.StatusOK ||
			!strings.Contains(recCombined.Body.String(), `"near_duplicate"`) ||
			!strings.Contains(recCombined.Body.String(), `"exact_duplicate"`) {
			t.Fatalf("unexpected combined response: %d %s", recCombined.Code, recCombined.Body.String())
		}
	})
}

func TestDetectionHandler_RunFuzzyDetection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("success returns 200 with fuzzy detection summary", func(t *testing.T) {
		svc := &fakeDetectionService{
			runFuzzyFn: func(ctx context.Context) (detection.FuzzyDetectionSummary, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("expected bounded context deadline")
				}
				return detection.FuzzyDetectionSummary{
					Status:                 detection.DetectionStatusCompleted,
					TransactionsScanned:    23,
					CandidateGroups:        6,
					CandidatePairsExamined: 5,
					ExactMatchesSkipped:    2,
					SimilarityComparisons:  3,
					NearDuplicatePairs:     2,
					AlertsCreated:          2,
					AlertsAlreadyExisting:  0,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/fuzzy", nil)
		rec := httptest.NewRecorder()
		h.RunFuzzyDetection(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		var got detection.FuzzyDetectionSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if got.TransactionsScanned != 23 || got.NearDuplicatePairs != 2 || got.AlertsCreated != 2 || got.Status != "completed" {
			t.Fatalf("unexpected fuzzy summary: %+v", got)
		}
	})

	t.Run("zero-result fuzzy detection returns 200", func(t *testing.T) {
		svc := &fakeDetectionService{
			runFuzzyFn: func(_ context.Context) (detection.FuzzyDetectionSummary, error) {
				return detection.FuzzyDetectionSummary{Status: detection.DetectionStatusCompleted}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/fuzzy", nil)
		rec := httptest.NewRecorder()
		h.RunFuzzyDetection(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("fuzzy limit errors map to 422", func(t *testing.T) {
		codes := []string{
			detection.ErrCodeTransactionLimitExceeded,
			detection.ErrCodeFuzzyComparisonLimitExceeded,
			detection.ErrCodeFuzzyComputationLimitExceeded,
			detection.ErrCodePairLimitExceeded,
		}
		for _, code := range codes {
			svc := &fakeDetectionService{
				runFuzzyFn: func(_ context.Context) (detection.FuzzyDetectionSummary, error) {
					return detection.FuzzyDetectionSummary{}, &detection.LimitError{
						HTTPStatus: http.StatusUnprocessableEntity,
						Code:       code,
						Message:    "workload limit exceeded",
					}
				},
			}
			h := NewDetectionHandler(svc, logger)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/fuzzy", nil)
			rec := httptest.NewRecorder()
			h.RunFuzzyDetection(rec, req)

			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), code) {
				t.Fatalf("expected 422 with code %s, got %d (%s)", code, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("unexpected error returns sanitized 500", func(t *testing.T) {
		svc := &fakeDetectionService{
			runFuzzyFn: func(_ context.Context) (detection.FuzzyDetectionSummary, error) {
				return detection.FuzzyDetectionSummary{}, errors.New("FATAL: password authentication failed (SQLSTATE 28P01)")
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/fuzzy", nil)
		rec := httptest.NewRecorder()
		h.RunFuzzyDetection(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "SQLSTATE") || strings.Contains(rec.Body.String(), "password") {
			t.Fatalf("raw DB error leaked to client: %s", rec.Body.String())
		}
	})

	t.Run("nil service returns 503", func(t *testing.T) {
		h := NewDetectionHandler(nil, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/fuzzy", nil)
		rec := httptest.NewRecorder()
		h.RunFuzzyDetection(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})
}

func TestDetectionHandler_RunAnomalyDetection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("success returns 200 with anomaly detection summary", func(t *testing.T) {
		svc := &fakeDetectionService{
			runAnomalyFn: func(ctx context.Context) (detection.AnomalyDetectionSummary, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("expected bounded context deadline")
				}
				return detection.AnomalyDetectionSummary{
					Status:                         detection.DetectionStatusCompleted,
					TransactionsScanned:            35,
					VendorGroups:                   20,
					RulesEvaluated:                 2,
					HighPaymentFrequencyCandidates: 1,
					UnusualPaymentAmountCandidates: 1,
					AnomalyCandidates:              2,
					AlertsCreated:                  2,
					AlertsAlreadyExisting:          0,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/anomalies", nil)
		rec := httptest.NewRecorder()
		h.RunAnomalyDetection(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		var got detection.AnomalyDetectionSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if got.TransactionsScanned != 35 || got.AnomalyCandidates != 2 || got.AlertsCreated != 2 || got.RulesEvaluated != 2 {
			t.Fatalf("unexpected anomaly summary: %+v", got)
		}
	})

	t.Run("zero-result anomaly detection returns 200", func(t *testing.T) {
		svc := &fakeDetectionService{
			runAnomalyFn: func(_ context.Context) (detection.AnomalyDetectionSummary, error) {
				return detection.AnomalyDetectionSummary{Status: detection.DetectionStatusCompleted, RulesEvaluated: 2}, nil
			},
		}
		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/anomalies", nil)
		rec := httptest.NewRecorder()
		h.RunAnomalyDetection(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("anomaly limit errors map to 422", func(t *testing.T) {
		for _, code := range []string{detection.ErrCodeTransactionLimitExceeded, detection.ErrCodeAnomalyLimitExceeded} {
			svc := &fakeDetectionService{
				runAnomalyFn: func(_ context.Context) (detection.AnomalyDetectionSummary, error) {
					return detection.AnomalyDetectionSummary{}, &detection.LimitError{
						HTTPStatus: http.StatusUnprocessableEntity,
						Code:       code,
						Message:    "workload limit exceeded",
					}
				},
			}
			h := NewDetectionHandler(svc, logger)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/anomalies", nil)
			rec := httptest.NewRecorder()
			h.RunAnomalyDetection(rec, req)

			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), code) {
				t.Fatalf("expected 422 with code %s, got %d (%s)", code, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("unexpected error returns sanitized 500 and nil service returns 503", func(t *testing.T) {
		svc := &fakeDetectionService{
			runAnomalyFn: func(_ context.Context) (detection.AnomalyDetectionSummary, error) {
				return detection.AnomalyDetectionSummary{}, errors.New("ERROR: permission denied (SQLSTATE 42501)")
			},
		}
		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/detection/anomalies", nil)
		rec := httptest.NewRecorder()
		h.RunAnomalyDetection(rec, req)

		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "SQLSTATE") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec.Code, rec.Body.String())
		}

		hNil := NewDetectionHandler(nil, logger)
		reqNil := httptest.NewRequest(http.MethodPost, "/api/v1/detection/anomalies", nil)
		recNil := httptest.NewRecorder()
		hNil.RunAnomalyDetection(recNil, reqNil)
		if recNil.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", recNil.Code)
		}
	})

	t.Run("rule_anomaly alert listing omits nil related transaction fields", func(t *testing.T) {
		ruleCode := detection.RuleHighPaymentFrequency
		now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
		svc := &fakeDetectionService{
			listFn: func(_ context.Context, q detection.AlertListQuery) (detection.AlertListResult, error) {
				if q.AlertType != detection.AlertTypeRuleAnomaly {
					t.Fatalf("expected alert_type=rule_anomaly, got %q", q.AlertType)
				}
				return detection.AlertListResult{
					Alerts: []detection.Alert{
						{
							ID:                    7,
							AlertType:             detection.AlertTypeRuleAnomaly,
							TransactionID:         26,
							RelatedTransactionID:  nil,
							ExternalTransactionID: "TXN-ANO-003",
							RuleCode:              &ruleCode,
							RiskScore:             45,
							Severity:              detection.SeverityMedium,
							Status:                detection.AlertStatusPending,
							Reason:                detection.HighPaymentFrequencyAlertReason,
							DetectionDetails:      json.RawMessage(`{"rule_code":"HIGH_PAYMENT_FREQUENCY"}`),
							CreatedAt:             now,
							UpdatedAt:             now,
						},
					},
					Limit:  q.Limit,
					Offset: q.Offset,
				}, nil
			},
		}

		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts?alert_type=rule_anomaly", nil)
		rec := httptest.NewRecorder()
		h.ListAlerts(rec, req)

		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (%s)", rec.Code, body)
		}
		if !strings.Contains(body, `"HIGH_PAYMENT_FREQUENCY"`) ||
			strings.Contains(body, `"related_transaction_id"`) ||
			strings.Contains(body, `"related_external_transaction_id"`) {
			t.Fatalf("unexpected nullable serialization in rule_anomaly response: %s", body)
		}
	})
}

func TestDetectionHandler_ExtendedAlertsAndDashboard(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("ListAlerts parses severity, status, and search filters", func(t *testing.T) {
		svc := &fakeDetectionService{
			listFn: func(_ context.Context, q detection.AlertListQuery) (detection.AlertListResult, error) {
				if q.AlertType != detection.AlertTypeExactDuplicate ||
					q.Severity != detection.SeverityHigh ||
					q.Status != detection.AlertStatusPending ||
					q.Search != "TXN-101" {
					t.Fatalf("unexpected filters: %+v", q)
				}
				return detection.AlertListResult{Alerts: []detection.Alert{}, Limit: q.Limit, Offset: q.Offset, Total: 3}, nil
			},
		}
		h := NewDetectionHandler(svc, logger)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts?alert_type=exact_duplicate&severity=high&status=pending&search=TXN-101", nil)
		rec := httptest.NewRecorder()
		h.ListAlerts(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total":3`) {
			t.Fatalf("expected 200 with total=3, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("ListAlerts rejects invalid severity, status, and search length", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{}, logger)
		for _, target := range []string{
			"/api/v1/alerts?severity=extreme",
			"/api/v1/alerts?status=archived",
			"/api/v1/alerts?search=" + strings.Repeat("s", detection.MaxAlertSearchQueryLen+1),
		} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			h.ListAlerts(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", target, rec.Code)
			}
		}
	})

	t.Run("GetAlert handles 200, 400, 404, and 500", func(t *testing.T) {
		mux := http.NewServeMux()
		h := NewDetectionHandler(&fakeDetectionService{
			getAlertFn: func(_ context.Context, alertID int64) (detection.Alert, error) {
				if alertID == 999 {
					return detection.Alert{}, detection.ErrAlertNotFound
				}
				if alertID == 500 {
					return detection.Alert{}, errors.New("SQLSTATE 42000")
				}
				return detection.Alert{ID: alertID, AlertType: detection.AlertTypeExactDuplicate}, nil
			},
		}, logger)
		mux.HandleFunc("GET /api/v1/alerts/{id}", h.GetAlert)

		rec200 := httptest.NewRecorder()
		mux.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v1/alerts/5", nil))
		if rec200.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec200.Code)
		}

		rec400 := httptest.NewRecorder()
		mux.ServeHTTP(rec400, httptest.NewRequest(http.MethodGet, "/api/v1/alerts/abc", nil))
		if rec400.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec400.Code)
		}

		rec404 := httptest.NewRecorder()
		mux.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v1/alerts/999", nil))
		if rec404.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec404.Code)
		}

		rec500 := httptest.NewRecorder()
		mux.ServeHTTP(rec500, httptest.NewRequest(http.MethodGet, "/api/v1/alerts/500", nil))
		if rec500.Code != http.StatusInternalServerError || strings.Contains(rec500.Body.String(), "SQLSTATE") {
			t.Fatalf("expected sanitized 500, got %d (%s)", rec500.Code, rec500.Body.String())
		}
	})

	t.Run("GetDashboardSummary handles 200, 500, and nil service", func(t *testing.T) {
		h := NewDetectionHandler(&fakeDetectionService{
			dashboardFn: func(_ context.Context) (detection.DashboardSummary, error) {
				return detection.DashboardSummary{
					TotalTransactions:     15,
					TotalIngestionBatches: 3,
					TotalAlerts:           4,
					PendingAlerts:         4,
					HighAndCriticalAlerts: 2,
					AlertsByType:          detection.AlertTypeCounts{ExactDuplicate: 1, NearDuplicate: 1, RuleAnomaly: 2},
					AlertsBySeverity:      detection.AlertSeverityCounts{Medium: 2, High: 1, Critical: 1},
				}, nil
			},
		}, logger)
		rec := httptest.NewRecorder()
		h.GetDashboardSummary(rec, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/summary", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total_transactions":15`) {
			t.Fatalf("expected 200 with summary, got %d (%s)", rec.Code, rec.Body.String())
		}

		hErr := NewDetectionHandler(&fakeDetectionService{
			dashboardFn: func(_ context.Context) (detection.DashboardSummary, error) {
				return detection.DashboardSummary{}, errors.New("SQLSTATE 08006")
			},
		}, logger)
		recErr := httptest.NewRecorder()
		hErr.GetDashboardSummary(recErr, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/summary", nil))
		if recErr.Code != http.StatusInternalServerError || strings.Contains(recErr.Body.String(), "SQLSTATE") {
			t.Fatalf("expected sanitized 500, got %d", recErr.Code)
		}

		hNil := NewDetectionHandler(nil, logger)
		recNil := httptest.NewRecorder()
		hNil.GetDashboardSummary(recNil, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/summary", nil))
		if recNil.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", recNil.Code)
		}
	})
}

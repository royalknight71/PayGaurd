package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/royalknight71/PayGaurd/backend/internal/detection"
	"github.com/royalknight71/PayGaurd/backend/internal/http/response"
)

const (
	defaultDetectionTimeout  = 25 * time.Second
	defaultAlertQueryTimeout = 5 * time.Second
)

// DetectionService defines the application service contract required by the detection HTTP handlers.
type DetectionService interface {
	RunExactDuplicateDetection(ctx context.Context) (detection.DetectionSummary, error)
	RunFuzzyDuplicateDetection(ctx context.Context) (detection.FuzzyDetectionSummary, error)
	RunAnomalyDetection(ctx context.Context) (detection.AnomalyDetectionSummary, error)
	ListAlerts(ctx context.Context, query detection.AlertListQuery) (detection.AlertListResult, error)
	GetAlert(ctx context.Context, alertID int64) (detection.Alert, error)
	GetDashboardSummary(ctx context.Context) (detection.DashboardSummary, error)
}

// DetectionHandler handles duplicate detection execution and bounded alert retrieval endpoints.
type DetectionHandler struct {
	service DetectionService
	logger  *slog.Logger
}

// NewDetectionHandler creates a DetectionHandler.
func NewDetectionHandler(service DetectionService, logger *slog.Logger) *DetectionHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &DetectionHandler{
		service: service,
		logger:  logger,
	}
}

// RunExactDetection handles POST /api/v1/detection/exact.
func (h *DetectionHandler) RunExactDetection(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultDetectionTimeout)
	defer cancel()

	summary, err := h.service.RunExactDuplicateDetection(ctx)
	if err != nil {
		h.writeDetectionError(w, r, err, "exact duplicate detection")
		return
	}

	response.JSON(w, http.StatusOK, summary)
}

// RunFuzzyDetection handles POST /api/v1/detection/fuzzy.
func (h *DetectionHandler) RunFuzzyDetection(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultDetectionTimeout)
	defer cancel()

	summary, err := h.service.RunFuzzyDuplicateDetection(ctx)
	if err != nil {
		h.writeDetectionError(w, r, err, "fuzzy duplicate detection")
		return
	}

	response.JSON(w, http.StatusOK, summary)
}

// RunAnomalyDetection handles POST /api/v1/detection/anomalies.
func (h *DetectionHandler) RunAnomalyDetection(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultDetectionTimeout)
	defer cancel()

	summary, err := h.service.RunAnomalyDetection(ctx)
	if err != nil {
		h.writeDetectionError(w, r, err, "rule-based anomaly detection")
		return
	}

	response.JSON(w, http.StatusOK, summary)
}

func (h *DetectionHandler) writeDetectionError(w http.ResponseWriter, r *http.Request, err error, detectionLabel string) {
	var limitErr *detection.LimitError
	if errors.As(err, &limitErr) {
		response.Error(w, limitErr.HTTPStatus, limitErr.Code, limitErr.Message)
		return
	}

	h.logger.ErrorContext(r.Context(), detectionLabel+" failed unexpectedly",
		slog.String("error_category", "internal_error"),
		slog.String("error", err.Error()),
	)
	response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred while running "+detectionLabel)
}

// ListAlerts handles GET /api/v1/alerts.
func (h *DetectionHandler) ListAlerts(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	q := r.URL.Query()
	query := detection.AlertListQuery{
		Limit:  detection.DefaultAlertListLimit,
		Offset: 0,
	}

	if q.Has("limit") {
		rawLimit := strings.TrimSpace(q.Get("limit"))
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil || parsedLimit < 1 || parsedLimit > detection.MaxAlertListLimit {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
			return
		}
		query.Limit = parsedLimit
	}

	if q.Has("offset") {
		rawOffset := strings.TrimSpace(q.Get("offset"))
		parsedOffset, err := strconv.Atoi(rawOffset)
		if err != nil || parsedOffset < 0 {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
			return
		}
		query.Offset = parsedOffset
	}

	if q.Has("alert_type") {
		rawType := strings.TrimSpace(q.Get("alert_type"))
		if !detection.IsValidAlertType(rawType) {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertType, "Query parameter 'alert_type' must be one of: exact_duplicate, near_duplicate, rule_anomaly")
			return
		}
		query.AlertType = rawType
	}

	if q.Has("severity") {
		rawSeverity := strings.TrimSpace(q.Get("severity"))
		if !detection.IsValidSeverity(rawSeverity) {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSeverity, "Query parameter 'severity' must be one of: low, medium, high, critical")
			return
		}
		query.Severity = rawSeverity
	}

	if q.Has("status") {
		rawStatus := strings.TrimSpace(q.Get("status"))
		if !detection.IsValidAlertStatus(rawStatus) {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertStatus, "Query parameter 'status' must be one of: pending, confirmed, dismissed")
			return
		}
		query.Status = rawStatus
	}

	if q.Has("search") {
		search := strings.TrimSpace(q.Get("search"))
		if utf8.RuneCountInString(search) > detection.MaxAlertSearchQueryLen {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSearch, "Query parameter 'search' must not exceed 128 characters")
			return
		}
		query.Search = search
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultAlertQueryTimeout)
	defer cancel()

	result, err := h.service.ListAlerts(ctx, query)
	if err != nil {
		switch {
		case errors.Is(err, detection.ErrInvalidLimit):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
		case errors.Is(err, detection.ErrInvalidOffset):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
		case errors.Is(err, detection.ErrInvalidAlertType):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertType, "Query parameter 'alert_type' must be one of: exact_duplicate, near_duplicate, rule_anomaly")
		case errors.Is(err, detection.ErrInvalidSeverity):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSeverity, "Query parameter 'severity' must be one of: low, medium, high, critical")
		case errors.Is(err, detection.ErrInvalidAlertStatus):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertStatus, "Query parameter 'status' must be one of: pending, confirmed, dismissed")
		case errors.Is(err, detection.ErrInvalidSearch):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSearch, "Query parameter 'search' must not exceed 128 characters")
		default:
			h.logger.ErrorContext(r.Context(), "failed to list detection alerts",
				slog.String("error_category", "internal_error"),
				slog.String("error", err.Error()),
			)
			response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve alerts")
		}
		return
	}

	response.JSON(w, http.StatusOK, result)
}

// GetAlert handles GET /api/v1/alerts/{id}.
func (h *DetectionHandler) GetAlert(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	rawID := r.PathValue("id")
	alertID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || alertID <= 0 {
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertID, "Alert ID must be a positive integer")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultAlertQueryTimeout)
	defer cancel()

	alert, err := h.service.GetAlert(ctx, alertID)
	if err != nil {
		if errors.Is(err, detection.ErrAlertNotFound) {
			response.Error(w, http.StatusNotFound, detection.ErrCodeAlertNotFound, "Alert was not found")
			return
		}
		h.logger.ErrorContext(r.Context(), "failed to retrieve alert",
			slog.Int64("alert_id", alertID),
			slog.String("error_category", "internal_error"),
			slog.String("error", err.Error()),
		)
		response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve alert")
		return
	}

	response.JSON(w, http.StatusOK, alert)
}

// GetDashboardSummary handles GET /api/v1/dashboard/summary.
func (h *DetectionHandler) GetDashboardSummary(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultAlertQueryTimeout)
	defer cancel()

	summary, err := h.service.GetDashboardSummary(ctx)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "failed to load dashboard summary",
			slog.String("error_category", "internal_error"),
			slog.String("error", err.Error()),
		)
		response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve dashboard summary")
		return
	}

	response.JSON(w, http.StatusOK, summary)
}

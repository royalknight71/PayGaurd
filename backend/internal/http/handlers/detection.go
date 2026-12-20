package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/royalknight71/PayGaurd/backend/internal/detection"
	"github.com/royalknight71/PayGaurd/backend/internal/http/response"
)

const (
	defaultDetectionTimeout   = 25 * time.Second
	defaultAlertQueryTimeout  = 5 * time.Second
	defaultAlertExportTimeout = 15 * time.Second
	maxReviewRequestBodyBytes = 16 * 1024
)

// DetectionService defines the application service contract required by the detection HTTP handlers.
type DetectionService interface {
	RunExactDuplicateDetection(ctx context.Context) (detection.DetectionSummary, error)
	RunFuzzyDuplicateDetection(ctx context.Context) (detection.FuzzyDetectionSummary, error)
	RunAnomalyDetection(ctx context.Context) (detection.AnomalyDetectionSummary, error)
	ListAlerts(ctx context.Context, query detection.AlertListQuery) (detection.AlertListResult, error)
	ExportAlertsCSV(ctx context.Context, query detection.AlertListQuery) ([]byte, int, error)
	GetAlert(ctx context.Context, alertID int64) (detection.Alert, error)
	GetDashboardSummary(ctx context.Context) (detection.DashboardSummary, error)
	ReviewAlert(ctx context.Context, alertID int64, decision, note string) (detection.AlertReviewResult, error)
	ListAuditLogs(ctx context.Context, query detection.AuditLogListQuery) (detection.AuditLogListResult, error)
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

func parseLimitAndOffset(w http.ResponseWriter, r *http.Request, defaultLimit, maxLimit int) (int, int, bool) {
	q := r.URL.Query()
	limit := defaultLimit
	offset := 0

	if q.Has("limit") {
		rawLimit := strings.TrimSpace(q.Get("limit"))
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil || parsedLimit < 1 || parsedLimit > maxLimit {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
			return 0, 0, false
		}
		limit = parsedLimit
	}

	if q.Has("offset") {
		rawOffset := strings.TrimSpace(q.Get("offset"))
		parsedOffset, err := strconv.Atoi(rawOffset)
		if err != nil || parsedOffset < 0 {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
			return 0, 0, false
		}
		offset = parsedOffset
	}

	return limit, offset, true
}

func parseAlertFilters(w http.ResponseWriter, r *http.Request) (detection.AlertListQuery, bool) {
	q := r.URL.Query()
	var query detection.AlertListQuery

	if q.Has("alert_type") {
		rawType := strings.TrimSpace(q.Get("alert_type"))
		if !detection.IsValidAlertType(rawType) {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertType, "Query parameter 'alert_type' must be one of: exact_duplicate, near_duplicate, rule_anomaly")
			return detection.AlertListQuery{}, false
		}
		query.AlertType = rawType
	}

	if q.Has("severity") {
		rawSeverity := strings.TrimSpace(q.Get("severity"))
		if !detection.IsValidSeverity(rawSeverity) {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSeverity, "Query parameter 'severity' must be one of: low, medium, high, critical")
			return detection.AlertListQuery{}, false
		}
		query.Severity = rawSeverity
	}

	if q.Has("status") {
		rawStatus := strings.TrimSpace(q.Get("status"))
		if !detection.IsValidAlertStatus(rawStatus) {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertStatus, "Query parameter 'status' must be one of: pending, confirmed, dismissed")
			return detection.AlertListQuery{}, false
		}
		query.Status = rawStatus
	}

	if q.Has("search") {
		search := strings.TrimSpace(q.Get("search"))
		if utf8.RuneCountInString(search) > detection.MaxAlertSearchQueryLen {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSearch, "Query parameter 'search' must not exceed 128 characters")
			return detection.AlertListQuery{}, false
		}
		query.Search = search
	}

	return query, true
}

func writeAlertQueryError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, detection.ErrInvalidLimit):
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
		return true
	case errors.Is(err, detection.ErrInvalidOffset):
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
		return true
	case errors.Is(err, detection.ErrInvalidAlertType):
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertType, "Query parameter 'alert_type' must be one of: exact_duplicate, near_duplicate, rule_anomaly")
		return true
	case errors.Is(err, detection.ErrInvalidSeverity):
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSeverity, "Query parameter 'severity' must be one of: low, medium, high, critical")
		return true
	case errors.Is(err, detection.ErrInvalidAlertStatus):
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertStatus, "Query parameter 'status' must be one of: pending, confirmed, dismissed")
		return true
	case errors.Is(err, detection.ErrInvalidSearch):
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidSearch, "Query parameter 'search' must not exceed 128 characters")
		return true
	default:
		return false
	}
}

// ListAlerts handles GET /api/v1/alerts.
func (h *DetectionHandler) ListAlerts(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	limit, offset, ok := parseLimitAndOffset(w, r, detection.DefaultAlertListLimit, detection.MaxAlertListLimit)
	if !ok {
		return
	}
	query, ok := parseAlertFilters(w, r)
	if !ok {
		return
	}
	query.Limit = limit
	query.Offset = offset

	ctx, cancel := context.WithTimeout(r.Context(), defaultAlertQueryTimeout)
	defer cancel()

	result, err := h.service.ListAlerts(ctx, query)
	if err != nil {
		if writeAlertQueryError(w, err) {
			return
		}
		h.logger.ErrorContext(r.Context(), "failed to list detection alerts",
			slog.String("error_category", "internal_error"),
			slog.String("error", err.Error()),
		)
		response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve alerts")
		return
	}

	response.JSON(w, http.StatusOK, result)
}

// ExportAlertsCSV handles GET /api/v1/reports/alerts.csv.
func (h *DetectionHandler) ExportAlertsCSV(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	query, ok := parseAlertFilters(w, r)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultAlertExportTimeout)
	defer cancel()

	csvBytes, count, err := h.service.ExportAlertsCSV(ctx, query)
	if err != nil {
		if writeAlertQueryError(w, err) {
			return
		}
		if errors.Is(err, detection.ErrExportLimitExceeded) {
			response.Error(
				w,
				http.StatusUnprocessableEntity,
				detection.ErrCodeExportLimitExceeded,
				"Matching alerts exceed the maximum CSV export limit of 10000 records. Narrow your filters and retry.",
			)
			return
		}
		h.logger.ErrorContext(r.Context(), "failed to export alerts csv",
			slog.String("error_category", "internal_error"),
			slog.String("error", err.Error()),
		)
		response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to generate CSV alert report")
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="payguard-alerts-report.csv"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Export-Row-Count", strconv.Itoa(count))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(csvBytes)
}

// ReviewAlert handles POST /api/v1/alerts/{id}/review.
func (h *DetectionHandler) ReviewAlert(w http.ResponseWriter, r *http.Request) {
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

	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || mediaType != "application/json" {
			response.Error(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json")
			return
		}
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxReviewRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req detection.AlertReviewRequest
	if err := dec.Decode(&req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			response.Error(w, http.StatusRequestEntityTooLarge, detection.ErrCodeRequestTooLarge, "Request body exceeds maximum allowed size")
			return
		}
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidJSON, "Request body must be valid JSON containing only 'decision' and 'note'")
		return
	}

	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidJSON, "Request body must contain a single JSON object")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultAlertQueryTimeout)
	defer cancel()

	result, err := h.service.ReviewAlert(ctx, alertID, req.Decision, req.Note)
	if err != nil {
		switch {
		case errors.Is(err, detection.ErrInvalidAlertID):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidAlertID, "Alert ID must be a positive integer")
		case errors.Is(err, detection.ErrInvalidReviewDecision):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidReviewDecision, "Review decision must be 'confirmed' or 'dismissed'")
		case errors.Is(err, detection.ErrInvalidReviewNote):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidReviewNote, "Review note is required, cannot contain unsupported control characters, and must not exceed 500 characters")
		case errors.Is(err, detection.ErrAlertNotFound):
			response.Error(w, http.StatusNotFound, detection.ErrCodeAlertNotFound, "Alert was not found")
		case errors.Is(err, detection.ErrReviewConflict):
			response.Error(w, http.StatusConflict, detection.ErrCodeReviewConflict, "Alert has already been finalized with a different decision or review note")
		default:
			h.logger.ErrorContext(r.Context(), "failed to review alert",
				slog.Int64("alert_id", alertID),
				slog.String("error_category", "internal_error"),
				slog.String("error", err.Error()),
			)
			response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to review alert")
		}
		return
	}

	response.JSON(w, http.StatusOK, result)
}

// ListAuditLogs handles GET /api/v1/audit-logs.
func (h *DetectionHandler) ListAuditLogs(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Detection service is unavailable")
		return
	}

	limit, offset, ok := parseLimitAndOffset(w, r, detection.DefaultAuditLogListLimit, detection.MaxAuditLogListLimit)
	if !ok {
		return
	}

	q := r.URL.Query()
	query := detection.AuditLogListQuery{
		Limit:  limit,
		Offset: offset,
	}

	if q.Has("entity_type") {
		rawType := strings.TrimSpace(q.Get("entity_type"))
		if !detection.IsValidAuditEntityType(rawType) {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidEntityType, "Query parameter 'entity_type' must be one of: alert, ingestion_batch")
			return
		}
		query.EntityType = rawType
	}

	if q.Has("entity_id") {
		rawID := strings.TrimSpace(q.Get("entity_id"))
		parsedID, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || parsedID <= 0 {
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidEntityID, "Query parameter 'entity_id' must be a positive integer")
			return
		}
		query.EntityID = &parsedID
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultAlertQueryTimeout)
	defer cancel()

	result, err := h.service.ListAuditLogs(ctx, query)
	if err != nil {
		switch {
		case errors.Is(err, detection.ErrInvalidLimit):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
		case errors.Is(err, detection.ErrInvalidOffset):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
		case errors.Is(err, detection.ErrInvalidEntityType):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidEntityType, "Query parameter 'entity_type' must be one of: alert, ingestion_batch")
		case errors.Is(err, detection.ErrInvalidEntityID):
			response.Error(w, http.StatusBadRequest, detection.ErrCodeInvalidEntityID, "Query parameter 'entity_id' must be a positive integer")
		default:
			h.logger.ErrorContext(r.Context(), "failed to list audit logs",
				slog.String("error_category", "internal_error"),
				slog.String("error", err.Error()),
			)
			response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve audit logs")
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

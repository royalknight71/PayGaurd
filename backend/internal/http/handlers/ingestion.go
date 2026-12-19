package handlers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/royalknight71/PayGaurd/backend/internal/http/response"
	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

const (
	defaultIngestionTimeout  = 25 * time.Second
	defaultBatchQueryTimeout = 5 * time.Second
)

// IngestionService defines the application service contract required by the HTTP handlers.
type IngestionService interface {
	ImportCSV(ctx context.Context, filename string, data []byte) (ingestion.ImportResult, error)
	GetBatch(ctx context.Context, batchID int64) (ingestion.IngestionBatch, error)
	ListTransactions(ctx context.Context, query ingestion.TransactionListQuery) (ingestion.TransactionListResult, error)
	ListBatches(ctx context.Context, query ingestion.BatchListQuery) (ingestion.BatchListResult, error)
}

// IngestionHandler handles CSV transaction upload and ingestion batch retrieval endpoints.
type IngestionHandler struct {
	service IngestionService
	logger  *slog.Logger
}

// NewIngestionHandler creates an IngestionHandler.
func NewIngestionHandler(service IngestionService, logger *slog.Logger) *IngestionHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &IngestionHandler{
		service: service,
		logger:  logger,
	}
}

// ImportTransactions handles POST /api/v1/transactions/import.
func (h *IngestionHandler) ImportTransactions(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Ingestion service is unavailable")
		return
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		response.Error(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be multipart/form-data")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, ingestion.MaxRequestBodyBytes)
	if err := r.ParseMultipartForm(ingestion.MaxCSVFileBytes + 128*1024); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			response.Error(w, http.StatusRequestEntityTooLarge, ingestion.ErrCodeFileTooLarge, "Uploaded request exceeds maximum allowed size")
			return
		}
		response.Error(w, http.StatusBadRequest, "INVALID_MULTIPART_REQUEST", "Invalid multipart form-data payload")
		return
	}
	if r.MultipartForm != nil {
		defer func() {
			_ = r.MultipartForm.RemoveAll()
		}()
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			response.Error(w, http.StatusBadRequest, "MISSING_FILE", "Multipart form field 'file' is required")
			return
		}
		response.Error(w, http.StatusBadRequest, "INVALID_FILE_UPLOAD", "Unable to read uploaded file")
		return
	}
	defer func() {
		_ = file.Close()
	}()

	if header != nil && header.Size > ingestion.MaxCSVFileBytes {
		response.Error(w, http.StatusRequestEntityTooLarge, ingestion.ErrCodeFileTooLarge, "CSV file exceeds maximum allowed size of 5 MiB")
		return
	}

	data, err := io.ReadAll(io.LimitReader(file, ingestion.MaxCSVFileBytes+1))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			response.Error(w, http.StatusRequestEntityTooLarge, ingestion.ErrCodeFileTooLarge, "Uploaded request exceeds maximum allowed size")
			return
		}
		response.Error(w, http.StatusBadRequest, "INVALID_FILE_UPLOAD", "Failed to read uploaded file")
		return
	}
	if len(data) > ingestion.MaxCSVFileBytes {
		response.Error(w, http.StatusRequestEntityTooLarge, ingestion.ErrCodeFileTooLarge, "CSV file exceeds maximum allowed size of 5 MiB")
		return
	}

	filename := ""
	if header != nil {
		filename = header.Filename
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultIngestionTimeout)
	defer cancel()

	result, err := h.service.ImportCSV(ctx, filename, data)
	if err != nil {
		var fileErr *ingestion.FileError
		if errors.As(err, &fileErr) {
			h.logger.WarnContext(r.Context(), "csv import rejected at file validation",
				slog.String("error_category", "file_validation"),
				slog.String("code", fileErr.Code),
				slog.Int("status", fileErr.HTTPStatus),
			)
			response.Error(w, fileErr.HTTPStatus, fileErr.Code, fileErr.Message)
			return
		}

		h.logger.ErrorContext(r.Context(), "csv import failed unexpectedly",
			slog.String("error_category", "internal_error"),
			slog.String("error", err.Error()),
		)
		response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred while processing the transaction import")
		return
	}

	if result.Replayed {
		response.JSON(w, http.StatusOK, result)
		return
	}
	response.JSON(w, http.StatusCreated, result)
}

// GetIngestionBatch handles GET /api/v1/ingestion/batches/{id}.
func (h *IngestionHandler) GetIngestionBatch(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Ingestion service is unavailable")
		return
	}

	rawID := r.PathValue("id")
	batchID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || batchID <= 0 {
		response.Error(w, http.StatusBadRequest, "INVALID_BATCH_ID", "Batch ID must be a positive integer")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultBatchQueryTimeout)
	defer cancel()

	batch, err := h.service.GetBatch(ctx, batchID)
	if err != nil {
		if errors.Is(err, ingestion.ErrBatchNotFound) {
			response.Error(w, http.StatusNotFound, "BATCH_NOT_FOUND", "Ingestion batch was not found")
			return
		}
		h.logger.ErrorContext(r.Context(), "failed to retrieve ingestion batch",
			slog.Int64("batch_id", batchID),
			slog.String("error_category", "internal_error"),
			slog.String("error", err.Error()),
		)
		response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve ingestion batch")
		return
	}

	response.JSON(w, http.StatusOK, batch)
}

// ListTransactions handles GET /api/v1/transactions.
func (h *IngestionHandler) ListTransactions(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Ingestion service is unavailable")
		return
	}

	limit, offset, ok := parsePaginationParams(w, r, ingestion.DefaultTransactionListLimit, ingestion.MaxTransactionListLimit)
	if !ok {
		return
	}

	search := strings.TrimSpace(r.URL.Query().Get("search"))
	if utf8.RuneCountInString(search) > ingestion.MaxSearchQueryLen {
		response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidSearch, "Query parameter 'search' must not exceed 128 characters")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultBatchQueryTimeout)
	defer cancel()

	result, err := h.service.ListTransactions(ctx, ingestion.TransactionListQuery{
		Limit:  limit,
		Offset: offset,
		Search: search,
	})
	if err != nil {
		switch {
		case errors.Is(err, ingestion.ErrInvalidLimit):
			response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
		case errors.Is(err, ingestion.ErrInvalidOffset):
			response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
		case errors.Is(err, ingestion.ErrInvalidSearch):
			response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidSearch, "Query parameter 'search' must not exceed 128 characters")
		default:
			h.logger.ErrorContext(r.Context(), "failed to list transactions",
				slog.String("error_category", "internal_error"),
				slog.String("error", err.Error()),
			)
			response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve transactions")
		}
		return
	}

	response.JSON(w, http.StatusOK, result)
}

// ListIngestionBatches handles GET /api/v1/ingestion/batches.
func (h *IngestionHandler) ListIngestionBatches(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		response.Error(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Ingestion service is unavailable")
		return
	}

	limit, offset, ok := parsePaginationParams(w, r, ingestion.DefaultBatchListLimit, ingestion.MaxBatchListLimit)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultBatchQueryTimeout)
	defer cancel()

	result, err := h.service.ListBatches(ctx, ingestion.BatchListQuery{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		switch {
		case errors.Is(err, ingestion.ErrInvalidLimit):
			response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
		case errors.Is(err, ingestion.ErrInvalidOffset):
			response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
		default:
			h.logger.ErrorContext(r.Context(), "failed to list ingestion batches",
				slog.String("error_category", "internal_error"),
				slog.String("error", err.Error()),
			)
			response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to retrieve ingestion batches")
		}
		return
	}

	response.JSON(w, http.StatusOK, result)
}

func parsePaginationParams(w http.ResponseWriter, r *http.Request, defaultLimit, maxLimit int) (int, int, bool) {
	q := r.URL.Query()
	limit := defaultLimit
	offset := 0

	if q.Has("limit") {
		rawLimit := strings.TrimSpace(q.Get("limit"))
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil || parsedLimit < 1 || parsedLimit > maxLimit {
			response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidLimit, "Query parameter 'limit' must be an integer between 1 and 100")
			return 0, 0, false
		}
		limit = parsedLimit
	}

	if q.Has("offset") {
		rawOffset := strings.TrimSpace(q.Get("offset"))
		parsedOffset, err := strconv.Atoi(rawOffset)
		if err != nil || parsedOffset < 0 {
			response.Error(w, http.StatusBadRequest, ingestion.ErrCodeInvalidOffset, "Query parameter 'offset' must be a non-negative integer")
			return 0, 0, false
		}
		offset = parsedOffset
	}

	return limit, offset, true
}

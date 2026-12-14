package ingestion

import (
	"context"
	"log/slog"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// BatchStore defines the minimal persistence contract needed by the ingestion service.
type BatchStore interface {
	PersistBatch(ctx context.Context, input PersistBatchInput) (PersistBatchOutcome, error)
	GetBatchByID(ctx context.Context, batchID int64) (IngestionBatch, error)
}

// Service orchestrates CSV parsing, validation, normalization, idempotency, and batch persistence.
type Service struct {
	store  BatchStore
	logger *slog.Logger
}

// NewService creates a new ingestion Service.
func NewService(store BatchStore, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:  store,
		logger: logger,
	}
}

// ImportCSV validates, normalizes, and persists an uploaded CSV transaction dataset.
func (s *Service) ImportCSV(ctx context.Context, rawFilename string, data []byte) (ImportResult, error) {
	start := time.Now()

	parsedRows, err := ParseCSV(data)
	if err != nil {
		return ImportResult{}, err
	}

	fileHash := ComputeSHA256Hex(data)
	filename := sanitizeFilename(rawFilename)

	totalRows := len(parsedRows)
	rowErrors := make([]RowError, 0)
	preRejectedCount := 0
	seenByExternalID := make(map[string]ValidatedTransaction, totalRows)

	for _, row := range parsedRows {
		validated, rowErr := ValidateAndNormalizeRow(row)
		if rowErr != nil {
			preRejectedCount++
			rowErrors = append(rowErrors, *rowErr)
			continue
		}

		// Preserve a deterministic first-valid-record policy within the same CSV file.
		if firstValid, exists := seenByExternalID[validated.ExternalTransactionID]; exists {
			preRejectedCount++
			if SameFinancialIdentity(validated, firstValid) {
				rowErrors = append(rowErrors, RowError{
					RecordNumber: validated.RecordNumber,
					Field:        "external_transaction_id",
					Code:         ErrCodeDuplicateSourceRecord,
					Message:      "Transaction identifier is duplicated within the uploaded file",
				})
			} else {
				rowErrors = append(rowErrors, RowError{
					RecordNumber: validated.RecordNumber,
					Field:        "external_transaction_id",
					Code:         ErrCodeTransactionIDConflict,
					Message:      "Transaction identifier conflicts with an earlier record in the uploaded file",
				})
			}
			continue
		}

		seenByExternalID[validated.ExternalTransactionID] = validated
	}

	// Sort candidates deterministically by external_transaction_id so concurrent overlapping imports
	// acquire unique-index locks in the same global order, reducing deadlock risk.
	candidates := make([]ValidatedTransaction, 0, len(seenByExternalID))
	for _, txn := range seenByExternalID {
		candidates = append(candidates, txn)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].ExternalTransactionID < candidates[j].ExternalTransactionID
	})

	outcome, err := s.store.PersistBatch(ctx, PersistBatchInput{
		OriginalFilename: filename,
		FileHash:         fileHash,
		TotalRows:        totalRows,
		PreRejectedCount: preRejectedCount,
		Candidates:       candidates,
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "csv ingestion persistence failed",
			slog.Duration("duration", time.Since(start)),
			slog.Int("total_rows", totalRows),
			slog.String("error_category", "persistence_error"),
			slog.String("error", err.Error()),
		)
		return ImportResult{}, err
	}

	if outcome.Replayed {
		s.logger.InfoContext(ctx, "csv ingestion replayed existing batch",
			slog.Int64("batch_id", outcome.Batch.ID),
			slog.Duration("duration", time.Since(start)),
			slog.Int("total_rows", outcome.Batch.TotalRows),
			slog.Int("accepted_rows", outcome.Batch.AcceptedRows),
			slog.Int("rejected_rows", outcome.Batch.RejectedRows),
			slog.Bool("replayed", true),
		)
		return ImportResult{
			BatchID:      outcome.Batch.ID,
			Status:       outcome.Batch.Status,
			Replayed:     true,
			TotalRows:    outcome.Batch.TotalRows,
			AcceptedRows: outcome.Batch.AcceptedRows,
			RejectedRows: outcome.Batch.RejectedRows,
		}, nil
	}

	allErrors := append(rowErrors, outcome.ConflictErrors...)
	sort.Slice(allErrors, func(i, j int) bool {
		return allErrors[i].RecordNumber < allErrors[j].RecordNumber
	})

	truncated := false
	if len(allErrors) > MaxReturnedErrors {
		truncated = true
		allErrors = allErrors[:MaxReturnedErrors]
	}

	s.logger.InfoContext(ctx, "csv ingestion completed",
		slog.Int64("batch_id", outcome.Batch.ID),
		slog.Duration("duration", time.Since(start)),
		slog.Int("total_rows", outcome.Batch.TotalRows),
		slog.Int("accepted_rows", outcome.Batch.AcceptedRows),
		slog.Int("rejected_rows", outcome.Batch.RejectedRows),
		slog.Bool("replayed", false),
	)

	return ImportResult{
		BatchID:         outcome.Batch.ID,
		Status:          outcome.Batch.Status,
		Replayed:        false,
		TotalRows:       outcome.Batch.TotalRows,
		AcceptedRows:    outcome.Batch.AcceptedRows,
		RejectedRows:    outcome.Batch.RejectedRows,
		Errors:          &allErrors,
		ErrorsTruncated: &truncated,
	}, nil
}

// GetBatch retrieves metadata and ingestion counts for an existing batch.
func (s *Service) GetBatch(ctx context.Context, batchID int64) (IngestionBatch, error) {
	return s.store.GetBatchByID(ctx, batchID)
}

// sanitizeFilename strips path segments and control characters from untrusted client filenames.
func sanitizeFilename(raw string) string {
	replaced := strings.ReplaceAll(raw, "\\", "/")
	base := path.Base(replaced)
	if base == "." || base == "/" {
		base = ""
	}

	var b strings.Builder
	b.Grow(len(base))
	for _, r := range base {
		if r < 0x20 || r == 0x7F {
			continue
		}
		b.WriteRune(r)
	}

	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return "upload.csv"
	}

	if utf8.RuneCountInString(cleaned) > MaxFilenameLen {
		runes := []rune(cleaned)
		cleaned = string(runes[:MaxFilenameLen])
	}
	return cleaned
}

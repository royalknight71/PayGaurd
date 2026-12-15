package detection

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Store defines the minimal persistence contract needed by the detection service.
type Store interface {
	LoadTransactionsForDetection(ctx context.Context, limit int) ([]TransactionSnapshot, error)
	PersistExactDuplicateAlerts(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error)
	ListAlerts(ctx context.Context, query AlertListQuery) (AlertListResult, error)
}

var (
	// ErrInvalidLimit indicates a pagination limit outside the supported bounds [1, MaxAlertListLimit].
	ErrInvalidLimit = errors.New("limit must be between 1 and 100")

	// ErrInvalidOffset indicates a negative pagination offset.
	ErrInvalidOffset = errors.New("offset must be non-negative")

	// ErrInvalidAlertType indicates an unsupported alert_type filter value.
	ErrInvalidAlertType = errors.New("unsupported alert_type filter")
)

// Service orchestrates transaction loading, exact duplicate detection, alert generation, and persistence.
type Service struct {
	store  Store
	logger *slog.Logger
}

// NewService creates a new detection Service.
func NewService(store Store, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:  store,
		logger: logger,
	}
}

// RunExactDuplicateDetection scans committed transactions, detects exact duplicate candidates,
// persists previously unseen pending alerts atomically, and returns execution statistics.
func (s *Service) RunExactDuplicateDetection(ctx context.Context) (DetectionSummary, error) {
	start := time.Now()

	snapshots, err := s.store.LoadTransactionsForDetection(ctx, MaxTransactionsPerRun+1)
	if err != nil {
		s.logger.ErrorContext(ctx, "exact duplicate detection failed to load transactions",
			slog.String("detection_type", AlertTypeExactDuplicate),
			slog.Duration("duration", time.Since(start)),
			slog.String("error_category", "load_error"),
			slog.String("error", err.Error()),
		)
		return DetectionSummary{}, err
	}

	analysis, err := DetectExactDuplicates(snapshots)
	if err != nil {
		var limitErr *LimitError
		if errors.As(err, &limitErr) {
			s.logger.WarnContext(ctx, "exact duplicate detection rejected due to dataset or pair limit",
				slog.String("detection_type", AlertTypeExactDuplicate),
				slog.Duration("duration", time.Since(start)),
				slog.Int("loaded_rows", len(snapshots)),
				slog.String("error_category", "limit_exceeded"),
				slog.String("code", limitErr.Code),
			)
			return DetectionSummary{}, err
		}

		s.logger.ErrorContext(ctx, "exact duplicate detection algorithm failed",
			slog.String("detection_type", AlertTypeExactDuplicate),
			slog.Duration("duration", time.Since(start)),
			slog.String("error_category", "algorithm_error"),
			slog.String("error", err.Error()),
		)
		return DetectionSummary{}, err
	}

	if analysis.CandidatePairs == 0 {
		s.logger.InfoContext(ctx, "exact duplicate detection completed",
			slog.String("detection_type", AlertTypeExactDuplicate),
			slog.Duration("duration", time.Since(start)),
			slog.Int("transactions_scanned", analysis.TransactionsScanned),
			slog.Int("duplicate_groups", analysis.DuplicateGroups),
			slog.Int("candidate_pairs", 0),
			slog.Int("alerts_created", 0),
			slog.Int("alerts_already_existing", 0),
		)
		return DetectionSummary{
			Status:                DetectionStatusCompleted,
			TransactionsScanned:   analysis.TransactionsScanned,
			DuplicateGroups:       analysis.DuplicateGroups,
			CandidatePairs:        0,
			AlertsCreated:         0,
			AlertsAlreadyExisting: 0,
		}, nil
	}

	alertsToPersist := make([]AlertToPersist, 0, len(analysis.Candidates))
	for _, candidate := range analysis.Candidates {
		alert, err := BuildExactDuplicateAlert(candidate)
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to construct exact duplicate alert payload",
				slog.String("detection_type", AlertTypeExactDuplicate),
				slog.Duration("duration", time.Since(start)),
				slog.String("error_category", "alert_build_error"),
				slog.String("error", err.Error()),
			)
			return DetectionSummary{}, fmt.Errorf("build exact duplicate alert: %w", err)
		}
		alertsToPersist = append(alertsToPersist, alert)
	}

	outcome, err := s.store.PersistExactDuplicateAlerts(ctx, alertsToPersist)
	if err != nil {
		s.logger.ErrorContext(ctx, "exact duplicate alert persistence failed",
			slog.String("detection_type", AlertTypeExactDuplicate),
			slog.Duration("duration", time.Since(start)),
			slog.Int("transactions_scanned", analysis.TransactionsScanned),
			slog.Int("duplicate_groups", analysis.DuplicateGroups),
			slog.Int("candidate_pairs", analysis.CandidatePairs),
			slog.String("error_category", "persistence_error"),
			slog.String("error", err.Error()),
		)
		return DetectionSummary{}, err
	}

	s.logger.InfoContext(ctx, "exact duplicate detection completed",
		slog.String("detection_type", AlertTypeExactDuplicate),
		slog.Duration("duration", time.Since(start)),
		slog.Int("transactions_scanned", analysis.TransactionsScanned),
		slog.Int("duplicate_groups", analysis.DuplicateGroups),
		slog.Int("candidate_pairs", analysis.CandidatePairs),
		slog.Int("alerts_created", outcome.AlertsCreated),
		slog.Int("alerts_already_existing", outcome.AlertsAlreadyExisting),
	)

	return DetectionSummary{
		Status:                DetectionStatusCompleted,
		TransactionsScanned:   analysis.TransactionsScanned,
		DuplicateGroups:       analysis.DuplicateGroups,
		CandidatePairs:        analysis.CandidatePairs,
		AlertsCreated:         outcome.AlertsCreated,
		AlertsAlreadyExisting: outcome.AlertsAlreadyExisting,
	}, nil
}

// ListAlerts validates pagination/filter parameters and fetches bounded persisted alerts.
func (s *Service) ListAlerts(ctx context.Context, query AlertListQuery) (AlertListResult, error) {
	if query.Limit == 0 {
		query.Limit = DefaultAlertListLimit
	}
	if query.Limit < 1 || query.Limit > MaxAlertListLimit {
		return AlertListResult{}, ErrInvalidLimit
	}
	if query.Offset < 0 {
		return AlertListResult{}, ErrInvalidOffset
	}
	if query.AlertType != "" && !IsValidAlertType(query.AlertType) {
		return AlertListResult{}, ErrInvalidAlertType
	}

	result, err := s.store.ListAlerts(ctx, query)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to list detection alerts",
			slog.String("error_category", "query_error"),
			slog.String("error", err.Error()),
		)
		return AlertListResult{}, err
	}
	if result.Alerts == nil {
		result.Alerts = []Alert{}
	}
	return result, nil
}

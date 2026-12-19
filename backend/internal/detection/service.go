package detection

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

// Store defines the minimal persistence contract needed by the detection service.
type Store interface {
	LoadTransactionsForDetection(ctx context.Context, limit int) ([]TransactionSnapshot, error)
	PersistDuplicateAlerts(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error)
	PersistAnomalyAlerts(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error)
	ListAlerts(ctx context.Context, query AlertListQuery) (AlertListResult, error)
	GetAlertByID(ctx context.Context, alertID int64) (Alert, error)
	GetDashboardSummary(ctx context.Context) (DashboardSummary, error)
}

var (
	// ErrInvalidLimit indicates a pagination limit outside the supported bounds [1, MaxAlertListLimit].
	ErrInvalidLimit = errors.New("limit must be between 1 and 100")

	// ErrInvalidOffset indicates a negative pagination offset.
	ErrInvalidOffset = errors.New("offset must be non-negative")

	// ErrInvalidAlertType indicates an unsupported alert_type filter value.
	ErrInvalidAlertType = errors.New("unsupported alert_type filter")

	// ErrInvalidSeverity indicates an unsupported severity filter value.
	ErrInvalidSeverity = errors.New("unsupported severity filter")

	// ErrInvalidAlertStatus indicates an unsupported status filter value.
	ErrInvalidAlertStatus = errors.New("unsupported alert status filter")

	// ErrInvalidSearch indicates a search query exceeding MaxAlertSearchQueryLen.
	ErrInvalidSearch = errors.New("search query exceeds maximum allowed length")

	// ErrAlertNotFound is returned when an alert ID does not exist.
	ErrAlertNotFound = errors.New("alert not found")
)

// Service orchestrates transaction loading, exact/fuzzy/anomaly detection, risk scoring, and persistence.
type Service struct {
	store      Store
	riskPolicy RiskPolicy
	logger     *slog.Logger
}

// NewService creates a new detection Service configured with the default Day 5 RiskPolicy.
func NewService(store Store, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:      store,
		riskPolicy: DefaultRiskPolicy(),
		logger:     logger,
	}
}

// NewServiceWithPolicy creates a new detection Service after validating the supplied RiskPolicy.
func NewServiceWithPolicy(store Store, policy RiskPolicy, logger *slog.Logger) (*Service, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:      store,
		riskPolicy: policy,
		logger:     logger,
	}, nil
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
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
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
		alert, err := BuildExactDuplicateAlertWithPolicy(candidate, s.riskPolicy)
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to construct exact duplicate alert payload",
				slog.String("detection_type", AlertTypeExactDuplicate),
				slog.String("policy_version", s.riskPolicy.PolicyVersion),
				slog.Duration("duration", time.Since(start)),
				slog.String("error_category", "alert_build_error"),
				slog.String("error", err.Error()),
			)
			return DetectionSummary{}, fmt.Errorf("build exact duplicate alert: %w", err)
		}
		alertsToPersist = append(alertsToPersist, alert)
	}

	outcome, err := s.store.PersistDuplicateAlerts(ctx, alertsToPersist)
	if err != nil {
		s.logger.ErrorContext(ctx, "exact duplicate alert persistence failed",
			slog.String("detection_type", AlertTypeExactDuplicate),
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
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
		slog.String("policy_version", s.riskPolicy.PolicyVersion),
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

// RunFuzzyDuplicateDetection scans committed transactions, detects Levenshtein near-duplicate candidates
// within financially comparable groups and the configured 30-day window, persists previously unseen
// pending alerts atomically, and returns execution statistics.
func (s *Service) RunFuzzyDuplicateDetection(ctx context.Context) (FuzzyDetectionSummary, error) {
	start := time.Now()

	snapshots, err := s.store.LoadTransactionsForDetection(ctx, MaxTransactionsPerRun+1)
	if err != nil {
		s.logger.ErrorContext(ctx, "fuzzy duplicate detection failed to load transactions",
			slog.String("detection_type", AlertTypeNearDuplicate),
			slog.Duration("duration", time.Since(start)),
			slog.String("error_category", "load_error"),
			slog.String("error", err.Error()),
		)
		return FuzzyDetectionSummary{}, err
	}

	analysis, err := DetectFuzzyDuplicates(ctx, snapshots)
	if err != nil {
		var limitErr *LimitError
		if errors.As(err, &limitErr) {
			s.logger.WarnContext(ctx, "fuzzy duplicate detection rejected due to workload limit",
				slog.String("detection_type", AlertTypeNearDuplicate),
				slog.Duration("duration", time.Since(start)),
				slog.Int("loaded_rows", len(snapshots)),
				slog.String("error_category", "limit_exceeded"),
				slog.String("code", limitErr.Code),
			)
			return FuzzyDetectionSummary{}, err
		}

		errCategory := "algorithm_error"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			errCategory = "context_canceled"
		}
		s.logger.ErrorContext(ctx, "fuzzy duplicate detection algorithm failed",
			slog.String("detection_type", AlertTypeNearDuplicate),
			slog.Duration("duration", time.Since(start)),
			slog.String("error_category", errCategory),
			slog.String("error", err.Error()),
		)
		return FuzzyDetectionSummary{}, err
	}

	if analysis.NearDuplicatePairs == 0 {
		s.logger.InfoContext(ctx, "fuzzy duplicate detection completed",
			slog.String("detection_type", AlertTypeNearDuplicate),
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
			slog.Duration("duration", time.Since(start)),
			slog.Int("transactions_scanned", analysis.TransactionsScanned),
			slog.Int("candidate_groups", analysis.CandidateGroups),
			slog.Int("candidate_pairs_examined", analysis.CandidatePairsExamined),
			slog.Int("exact_matches_skipped", analysis.ExactMatchesSkipped),
			slog.Int("similarity_comparisons", analysis.SimilarityComparisons),
			slog.Int("near_duplicate_pairs", 0),
			slog.Int("alerts_created", 0),
			slog.Int("alerts_already_existing", 0),
		)
		return FuzzyDetectionSummary{
			Status:                 DetectionStatusCompleted,
			TransactionsScanned:    analysis.TransactionsScanned,
			CandidateGroups:        analysis.CandidateGroups,
			CandidatePairsExamined: analysis.CandidatePairsExamined,
			ExactMatchesSkipped:    analysis.ExactMatchesSkipped,
			SimilarityComparisons:  analysis.SimilarityComparisons,
			NearDuplicatePairs:     0,
			AlertsCreated:          0,
			AlertsAlreadyExisting:  0,
		}, nil
	}

	alertsToPersist := make([]AlertToPersist, 0, len(analysis.Candidates))
	for _, candidate := range analysis.Candidates {
		alert, err := BuildNearDuplicateAlertWithPolicy(candidate, s.riskPolicy)
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to construct near-duplicate alert payload",
				slog.String("detection_type", AlertTypeNearDuplicate),
				slog.String("policy_version", s.riskPolicy.PolicyVersion),
				slog.Duration("duration", time.Since(start)),
				slog.String("error_category", "alert_build_error"),
				slog.String("error", err.Error()),
			)
			return FuzzyDetectionSummary{}, fmt.Errorf("build near-duplicate alert: %w", err)
		}
		alertsToPersist = append(alertsToPersist, alert)
	}

	outcome, err := s.store.PersistDuplicateAlerts(ctx, alertsToPersist)
	if err != nil {
		s.logger.ErrorContext(ctx, "near-duplicate alert persistence failed",
			slog.String("detection_type", AlertTypeNearDuplicate),
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
			slog.Duration("duration", time.Since(start)),
			slog.Int("transactions_scanned", analysis.TransactionsScanned),
			slog.Int("candidate_groups", analysis.CandidateGroups),
			slog.Int("candidate_pairs_examined", analysis.CandidatePairsExamined),
			slog.Int("exact_matches_skipped", analysis.ExactMatchesSkipped),
			slog.Int("similarity_comparisons", analysis.SimilarityComparisons),
			slog.Int("near_duplicate_pairs", analysis.NearDuplicatePairs),
			slog.String("error_category", "persistence_error"),
			slog.String("error", err.Error()),
		)
		return FuzzyDetectionSummary{}, err
	}

	s.logger.InfoContext(ctx, "fuzzy duplicate detection completed",
		slog.String("detection_type", AlertTypeNearDuplicate),
		slog.String("policy_version", s.riskPolicy.PolicyVersion),
		slog.Duration("duration", time.Since(start)),
		slog.Int("transactions_scanned", analysis.TransactionsScanned),
		slog.Int("candidate_groups", analysis.CandidateGroups),
		slog.Int("candidate_pairs_examined", analysis.CandidatePairsExamined),
		slog.Int("exact_matches_skipped", analysis.ExactMatchesSkipped),
		slog.Int("similarity_comparisons", analysis.SimilarityComparisons),
		slog.Int("near_duplicate_pairs", analysis.NearDuplicatePairs),
		slog.Int("alerts_created", outcome.AlertsCreated),
		slog.Int("alerts_already_existing", outcome.AlertsAlreadyExisting),
	)

	return FuzzyDetectionSummary{
		Status:                 DetectionStatusCompleted,
		TransactionsScanned:    analysis.TransactionsScanned,
		CandidateGroups:        analysis.CandidateGroups,
		CandidatePairsExamined: analysis.CandidatePairsExamined,
		ExactMatchesSkipped:    analysis.ExactMatchesSkipped,
		SimilarityComparisons:  analysis.SimilarityComparisons,
		NearDuplicatePairs:     analysis.NearDuplicatePairs,
		AlertsCreated:          outcome.AlertsCreated,
		AlertsAlreadyExisting:  outcome.AlertsAlreadyExisting,
	}, nil
}

// RunAnomalyDetection scans committed transactions, evaluates rule-based vendor anomalies
// (HIGH_PAYMENT_FREQUENCY and UNUSUAL_PAYMENT_AMOUNT), scores each candidate via RiskPolicy,
// persists previously unseen pending alerts atomically, and returns execution statistics.
func (s *Service) RunAnomalyDetection(ctx context.Context) (AnomalyDetectionSummary, error) {
	start := time.Now()

	snapshots, err := s.store.LoadTransactionsForDetection(ctx, MaxTransactionsPerRun+1)
	if err != nil {
		s.logger.ErrorContext(ctx, "anomaly detection failed to load transactions",
			slog.String("detection_type", AlertTypeRuleAnomaly),
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
			slog.Duration("duration", time.Since(start)),
			slog.String("error_category", "load_error"),
			slog.String("error", err.Error()),
		)
		return AnomalyDetectionSummary{}, err
	}

	analysis, err := DetectAnomalies(ctx, snapshots)
	if err != nil {
		var limitErr *LimitError
		if errors.As(err, &limitErr) {
			s.logger.WarnContext(ctx, "anomaly detection rejected due to workload limit",
				slog.String("detection_type", AlertTypeRuleAnomaly),
				slog.String("policy_version", s.riskPolicy.PolicyVersion),
				slog.Duration("duration", time.Since(start)),
				slog.Int("loaded_rows", len(snapshots)),
				slog.String("error_category", "limit_exceeded"),
				slog.String("code", limitErr.Code),
			)
			return AnomalyDetectionSummary{}, err
		}

		errCategory := "algorithm_error"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			errCategory = "context_canceled"
		}
		s.logger.ErrorContext(ctx, "anomaly detection algorithm failed",
			slog.String("detection_type", AlertTypeRuleAnomaly),
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
			slog.Duration("duration", time.Since(start)),
			slog.String("error_category", errCategory),
			slog.String("error", err.Error()),
		)
		return AnomalyDetectionSummary{}, err
	}

	if analysis.AnomalyCandidates == 0 {
		s.logger.InfoContext(ctx, "anomaly detection completed",
			slog.String("detection_type", AlertTypeRuleAnomaly),
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
			slog.Duration("duration", time.Since(start)),
			slog.Int("transactions_scanned", analysis.TransactionsScanned),
			slog.Int("vendor_groups", analysis.VendorGroups),
			slog.Int("rules_evaluated", analysis.RulesEvaluated),
			slog.Int("high_payment_frequency_candidates", 0),
			slog.Int("unusual_payment_amount_candidates", 0),
			slog.Int("anomaly_candidates", 0),
			slog.Int("alerts_created", 0),
			slog.Int("alerts_already_existing", 0),
		)
		return AnomalyDetectionSummary{
			Status:                         DetectionStatusCompleted,
			TransactionsScanned:            analysis.TransactionsScanned,
			VendorGroups:                   analysis.VendorGroups,
			RulesEvaluated:                 analysis.RulesEvaluated,
			HighPaymentFrequencyCandidates: 0,
			UnusualPaymentAmountCandidates: 0,
			AnomalyCandidates:              0,
			AlertsCreated:                  0,
			AlertsAlreadyExisting:          0,
		}, nil
	}

	alertsToPersist := make([]AlertToPersist, 0, len(analysis.Candidates))
	for _, candidate := range analysis.Candidates {
		alert, err := BuildAnomalyAlertWithPolicy(candidate, s.riskPolicy)
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to construct anomaly alert payload",
				slog.String("detection_type", AlertTypeRuleAnomaly),
				slog.String("policy_version", s.riskPolicy.PolicyVersion),
				slog.Duration("duration", time.Since(start)),
				slog.String("error_category", "alert_build_error"),
				slog.String("error", err.Error()),
			)
			return AnomalyDetectionSummary{}, fmt.Errorf("build anomaly alert: %w", err)
		}
		alertsToPersist = append(alertsToPersist, alert)
	}

	outcome, err := s.store.PersistAnomalyAlerts(ctx, alertsToPersist)
	if err != nil {
		s.logger.ErrorContext(ctx, "anomaly alert persistence failed",
			slog.String("detection_type", AlertTypeRuleAnomaly),
			slog.String("policy_version", s.riskPolicy.PolicyVersion),
			slog.Duration("duration", time.Since(start)),
			slog.Int("transactions_scanned", analysis.TransactionsScanned),
			slog.Int("vendor_groups", analysis.VendorGroups),
			slog.Int("high_payment_frequency_candidates", analysis.HighPaymentFrequencyCandidates),
			slog.Int("unusual_payment_amount_candidates", analysis.UnusualPaymentAmountCandidates),
			slog.Int("anomaly_candidates", analysis.AnomalyCandidates),
			slog.String("error_category", "persistence_error"),
			slog.String("error", err.Error()),
		)
		return AnomalyDetectionSummary{}, err
	}

	s.logger.InfoContext(ctx, "anomaly detection completed",
		slog.String("detection_type", AlertTypeRuleAnomaly),
		slog.String("policy_version", s.riskPolicy.PolicyVersion),
		slog.Duration("duration", time.Since(start)),
		slog.Int("transactions_scanned", analysis.TransactionsScanned),
		slog.Int("vendor_groups", analysis.VendorGroups),
		slog.Int("rules_evaluated", analysis.RulesEvaluated),
		slog.Int("high_payment_frequency_candidates", analysis.HighPaymentFrequencyCandidates),
		slog.Int("unusual_payment_amount_candidates", analysis.UnusualPaymentAmountCandidates),
		slog.Int("anomaly_candidates", analysis.AnomalyCandidates),
		slog.Int("alerts_created", outcome.AlertsCreated),
		slog.Int("alerts_already_existing", outcome.AlertsAlreadyExisting),
	)

	return AnomalyDetectionSummary{
		Status:                         DetectionStatusCompleted,
		TransactionsScanned:            analysis.TransactionsScanned,
		VendorGroups:                   analysis.VendorGroups,
		RulesEvaluated:                 analysis.RulesEvaluated,
		HighPaymentFrequencyCandidates: analysis.HighPaymentFrequencyCandidates,
		UnusualPaymentAmountCandidates: analysis.UnusualPaymentAmountCandidates,
		AnomalyCandidates:              analysis.AnomalyCandidates,
		AlertsCreated:                  outcome.AlertsCreated,
		AlertsAlreadyExisting:          outcome.AlertsAlreadyExisting,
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
	if query.Severity != "" && !IsValidSeverity(query.Severity) {
		return AlertListResult{}, ErrInvalidSeverity
	}
	if query.Status != "" && !IsValidAlertStatus(query.Status) {
		return AlertListResult{}, ErrInvalidAlertStatus
	}
	query.Search = strings.TrimSpace(query.Search)
	if utf8.RuneCountInString(query.Search) > MaxAlertSearchQueryLen {
		return AlertListResult{}, ErrInvalidSearch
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

// GetAlert retrieves a single persisted alert by ID.
func (s *Service) GetAlert(ctx context.Context, alertID int64) (Alert, error) {
	alert, err := s.store.GetAlertByID(ctx, alertID)
	if err != nil {
		if !errors.Is(err, ErrAlertNotFound) {
			s.logger.ErrorContext(ctx, "failed to retrieve detection alert",
				slog.Int64("alert_id", alertID),
				slog.String("error_category", "query_error"),
				slog.String("error", err.Error()),
			)
		}
		return Alert{}, err
	}
	return alert, nil
}

// GetDashboardSummary retrieves aggregated transaction, ingestion batch, and alert statistics.
func (s *Service) GetDashboardSummary(ctx context.Context) (DashboardSummary, error) {
	summary, err := s.store.GetDashboardSummary(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to load dashboard summary",
			slog.String("error_category", "query_error"),
			slog.String("error", err.Error()),
		)
		return DashboardSummary{}, err
	}
	return summary, nil
}

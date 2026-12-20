package detection

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	// MaxTransactionsPerRun bounds the number of persisted transactions scanned in a single synchronous detection run.
	MaxTransactionsPerRun = 10000

	// MaxCandidatePairsPerRun bounds the number of unordered duplicate pairs generated in a single detection run.
	MaxCandidatePairsPerRun = 10000

	// MaxFuzzyComparisonsPerRun bounds the number of in-window pairs examined in a single fuzzy detection run.
	MaxFuzzyComparisonsPerRun = 50000

	// MaxFuzzyDPCellsPerRun bounds the cumulative Levenshtein DP cell count (lenA * lenB) in a single fuzzy detection run.
	MaxFuzzyDPCellsPerRun int64 = 20000000

	// MaxFuzzyTimeWindowDays defines the inclusive elapsed transaction timestamp window for near-duplicate matching.
	MaxFuzzyTimeWindowDays = 30

	// FuzzyTimeWindow is the exact elapsed duration (30 * 24 hours) used for timestamp window filtering.
	FuzzyTimeWindow = MaxFuzzyTimeWindowDays * 24 * time.Hour

	// MinFuzzyInvoiceLength is the minimum Unicode code-point length required on both normalized invoice references.
	MinFuzzyInvoiceLength = 5

	// MaxFuzzyEditDistance is the maximum Levenshtein edit distance allowed for a near-duplicate candidate.
	MaxFuzzyEditDistance = 2

	// MinFuzzySimilarityPercent is the minimum normalized similarity percentage required for a near-duplicate candidate.
	MinFuzzySimilarityPercent = 80

	// DefaultAlertListLimit is the default page size for GET /api/v1/alerts.
	DefaultAlertListLimit = 20

	// MaxAlertListLimit is the maximum allowed page size for GET /api/v1/alerts.
	MaxAlertListLimit = 100

	// MaxAlertSearchQueryLen bounds the optional search parameter on GET /api/v1/alerts.
	MaxAlertSearchQueryLen = 128

	// DefaultAuditLogListLimit is the default page size for GET /api/v1/audit-logs.
	DefaultAuditLogListLimit = 20

	// MaxAuditLogListLimit is the maximum allowed page size for GET /api/v1/audit-logs.
	MaxAuditLogListLimit = 100

	// MaxReviewNoteLength bounds the manual alert review justification note in Unicode code points.
	MaxReviewNoteLength = 500

	// MaxAlertExportRows bounds the maximum number of alerts returned in a single CSV export.
	MaxAlertExportRows = 10000

	// MaxAnomalyCandidatesPerRun bounds the number of single-transaction anomaly alerts generated per run.
	MaxAnomalyCandidatesPerRun = 10000

	// AnomalyRulesEvaluated is the fixed number of supported Day 5 anomaly rules.
	AnomalyRulesEvaluated = 2

	// FrequencyWindowHours is the inclusive rolling elapsed window (in hours) for Rule 1.
	FrequencyWindowHours = 24

	// FrequencyWindow is the exact elapsed duration (24 hours) used by Rule 1.
	FrequencyWindow = FrequencyWindowHours * time.Hour

	// MinFrequencyPaymentCount is the minimum distinct payments in 24h required to trigger Rule 1.
	MinFrequencyPaymentCount = 3

	// HighFrequencyBonusCount is the 24h payment count threshold for the frequency high-count risk bonus.
	HighFrequencyBonusCount = 5

	// AmountLookbackDays is the inclusive rolling historical lookback window (in days) for Rule 2.
	AmountLookbackDays = 90

	// AmountLookbackWindow is the exact elapsed duration (90 * 24 hours) used by Rule 2.
	AmountLookbackWindow = AmountLookbackDays * 24 * time.Hour

	// MinAmountHistoryObservations is the minimum preceding in-window payments required to compute a median baseline.
	MinAmountHistoryObservations = 5

	// MaxAmountHistoryObservations caps the number of most recent preceding payments used in the median baseline.
	MaxAmountHistoryObservations = 20

	// MinUnusualAmountMinor is the minimum payment amount (1,000,000 paise = INR 10,000) eligible for Rule 2.
	MinUnusualAmountMinor int64 = 1000000

	// MinUnusualAmountMultiplier is the minimum integer quotient (current / median) required to trigger Rule 2.
	MinUnusualAmountMultiplier int64 = 3

	// HighUnusualAmountMultiplier is the integer quotient threshold for the unusual-amount high-ratio risk bonus.
	HighUnusualAmountMultiplier int64 = 5

	// ExactCloseTimeWindow is the elapsed timestamp threshold (24 hours) for the exact-duplicate close-time bonus.
	ExactCloseTimeWindow = 24 * time.Hour

	// FuzzyCloseTimeWindow is the elapsed timestamp threshold (7 days) for the near-duplicate close-time bonus.
	FuzzyCloseTimeWindow = 7 * 24 * time.Hour

	// FuzzyHighSimilarityThresholdPercent is the minimum exact similarity percentage for the fuzzy high-similarity bonus.
	FuzzyHighSimilarityThresholdPercent = 90
)

const (
	AlertTypeExactDuplicate = "exact_duplicate"
	AlertTypeNearDuplicate  = "near_duplicate"
	AlertTypeRuleAnomaly    = "rule_anomaly"

	AlertStatusPending   = "pending"
	AlertStatusConfirmed = "confirmed"
	AlertStatusDismissed = "dismissed"

	// LocalReviewerActor is the fixed simulated actor recorded for Day 7 MVP reviews (no authentication).
	LocalReviewerActor            = "local-reviewer"
	AuditEntityTypeAlert          = "alert"
	AuditEntityTypeIngestionBatch = "ingestion_batch"
	AuditActionAlertReview        = "alert_review"

	DetectionStatusCompleted      = "completed"
	ExactMatchAlgorithmName       = "hashmap_exact_match"
	FuzzyMatchAlgorithmName       = "levenshtein_fuzzy_match"
	AnomalyFrequencyAlgorithmName = "vendor_payment_sliding_window"
	AnomalyAmountAlgorithmName    = "vendor_historical_median"
	MedianPolicyLower             = "lower_median"

	RuleHighPaymentFrequency = "HIGH_PAYMENT_FREQUENCY"
	RuleUnusualPaymentAmount = "UNUSUAL_PAYMENT_AMOUNT"

	RiskPolicyVersionV1 = "risk_policy_v1"

	SeverityLow      = "low"
	SeverityMedium   = "medium"
	SeverityHigh     = "high"
	SeverityCritical = "critical"

	// ProvisionalExactDuplicateRiskScore and ProvisionalExactDuplicateSeverity are Day 3 baseline constants
	// preserved for documentation and legacy comparisons. Newly generated Day 5 alerts use RiskPolicy.
	ProvisionalExactDuplicateRiskScore int16 = 80
	ProvisionalExactDuplicateSeverity        = "high"

	// ProvisionalNearDuplicateRiskScore and ProvisionalNearDuplicateSeverity are Day 4 baseline constants
	// preserved for documentation and legacy comparisons. Newly generated Day 5 alerts use RiskPolicy.
	ProvisionalNearDuplicateRiskScore int16 = 60
	ProvisionalNearDuplicateSeverity        = "medium"

	ExactDuplicateAlertReason       = "Potential duplicate payment: both transactions share the same vendor, normalized invoice reference, currency, and payment amount."
	NearDuplicateAlertReason        = "Potential near-duplicate payment: matching vendor, currency, and amount with similar invoice references within the configured transaction time window."
	HighPaymentFrequencyAlertReason = "Potential payment frequency anomaly: three or more payments were recorded for the same vendor within a rolling 24-hour period."
	UnusualPaymentAmountAlertReason = "Potential unusual payment amount: the payment exceeds the configured multiplier of the vendor's recent historical median."
)

const (
	ErrCodeTransactionLimitExceeded      = "DETECTION_TRANSACTION_LIMIT_EXCEEDED"
	ErrCodePairLimitExceeded             = "DETECTION_PAIR_LIMIT_EXCEEDED"
	ErrCodeFuzzyComparisonLimitExceeded  = "FUZZY_COMPARISON_LIMIT_EXCEEDED"
	ErrCodeFuzzyComputationLimitExceeded = "FUZZY_COMPUTATION_LIMIT_EXCEEDED"
	ErrCodeAnomalyLimitExceeded          = "ANOMALY_CANDIDATE_LIMIT_EXCEEDED"
	ErrCodeInvalidAlertType              = "INVALID_ALERT_TYPE"
	ErrCodeInvalidSeverity               = "INVALID_SEVERITY"
	ErrCodeInvalidAlertStatus            = "INVALID_ALERT_STATUS"
	ErrCodeInvalidSearch                 = "INVALID_SEARCH"
	ErrCodeInvalidAlertID                = "INVALID_ALERT_ID"
	ErrCodeAlertNotFound                 = "ALERT_NOT_FOUND"
	ErrCodeInvalidLimit                  = "INVALID_LIMIT"
	ErrCodeInvalidOffset                 = "INVALID_OFFSET"
	ErrCodeInvalidReviewDecision         = "INVALID_REVIEW_DECISION"
	ErrCodeInvalidReviewNote             = "INVALID_REVIEW_NOTE"
	ErrCodeReviewConflict                = "REVIEW_CONFLICT"
	ErrCodeInvalidEntityType             = "INVALID_ENTITY_TYPE"
	ErrCodeInvalidEntityID               = "INVALID_ENTITY_ID"
	ErrCodeExportLimitExceeded           = "EXPORT_ROW_LIMIT_EXCEEDED"
	ErrCodeInvalidJSON                   = "INVALID_JSON"
	ErrCodeRequestTooLarge               = "REQUEST_TOO_LARGE"
)

// LimitError represents a rejection caused by exceeding Day 3 bounded detection safety limits.
type LimitError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func newTransactionLimitError(limit int) *LimitError {
	return &LimitError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       ErrCodeTransactionLimitExceeded,
		Message:    fmt.Sprintf("Transaction dataset exceeds maximum supported detection limit of %d records per run", limit),
	}
}

func newPairLimitError(limit int) *LimitError {
	return &LimitError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       ErrCodePairLimitExceeded,
		Message:    fmt.Sprintf("Generated exact duplicate candidate pairs exceed maximum supported limit of %d pairs per run", limit),
	}
}

func newFuzzyPairLimitError(limit int) *LimitError {
	return &LimitError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       ErrCodePairLimitExceeded,
		Message:    fmt.Sprintf("Generated near-duplicate candidate pairs exceed maximum supported limit of %d pairs per run", limit),
	}
}

func newFuzzyComparisonLimitError(limit int) *LimitError {
	return &LimitError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       ErrCodeFuzzyComparisonLimitExceeded,
		Message:    fmt.Sprintf("Examined fuzzy candidate comparisons exceed maximum supported limit of %d pairs per run", limit),
	}
}

func newFuzzyComputationLimitError(limit int64) *LimitError {
	return &LimitError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       ErrCodeFuzzyComputationLimitExceeded,
		Message:    fmt.Sprintf("Cumulative Levenshtein DP cell computations exceed maximum supported budget of %d cells per run", limit),
	}
}

func newAnomalyLimitError(limit int) *LimitError {
	return &LimitError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       ErrCodeAnomalyLimitExceeded,
		Message:    fmt.Sprintf("Generated anomaly candidates exceed maximum supported limit of %d alerts per run", limit),
	}
}

// TransactionSnapshot is the lightweight read model required by the exact duplicate detector.
// It excludes unrelated display metadata such as vendor_name and raw invoice formatting.
type TransactionSnapshot struct {
	ID                         int64
	IngestionBatchID           int64
	ExternalTransactionID      string
	VendorID                   string
	NormalizedInvoiceReference string
	Currency                   string
	AmountMinor                int64
	TransactionTimestamp       time.Time
}

// DuplicateKey is the comparable composite key used to group transactions in a Go map.
// It intentionally excludes internal database IDs, external_transaction_id, ingestion_batch_id,
// vendor display name, raw invoice formatting, and transaction_timestamp.
type DuplicateKey struct {
	VendorID                   string
	NormalizedInvoiceReference string
	Currency                   string
	AmountMinor                int64
}

// DuplicateCandidate represents a canonical unordered pair of distinct transactions sharing a DuplicateKey.
type DuplicateCandidate struct {
	FirstTransactionID          int64
	SecondTransactionID         int64
	FirstExternalTransactionID  string
	SecondExternalTransactionID string
	Key                         DuplicateKey
	TimeDifference              time.Duration
}

// ExactDetectionAnalysis captures the pure in-memory output of DetectExactDuplicates.
type ExactDetectionAnalysis struct {
	TransactionsScanned int
	DuplicateGroups     int
	CandidatePairs      int
	Candidates          []DuplicateCandidate
}

// DetectionSummary represents the API response returned by POST /api/v1/detection/exact.
type DetectionSummary struct {
	Status                string `json:"status"`
	TransactionsScanned   int    `json:"transactions_scanned"`
	DuplicateGroups       int    `json:"duplicate_groups"`
	CandidatePairs        int    `json:"candidate_pairs"`
	AlertsCreated         int    `json:"alerts_created"`
	AlertsAlreadyExisting int    `json:"alerts_already_existing"`
}

// ExactDuplicateDetails is stored as JSONB in alerts.detection_details to explain why an alert was raised.
type ExactDuplicateDetails struct {
	MatchedFields              []string        `json:"matched_fields"`
	VendorID                   string          `json:"vendor_id"`
	NormalizedInvoiceReference string          `json:"normalized_invoice_reference"`
	Currency                   string          `json:"currency"`
	AmountMinor                int64           `json:"amount_minor"`
	TimeDifferenceSeconds      int64           `json:"time_difference_seconds"`
	Algorithm                  string          `json:"algorithm"`
	RiskAssessment             *RiskAssessment `json:"risk_assessment,omitempty"`
}

// FuzzyLimits configures bounded execution thresholds for fuzzy duplicate detection.
type FuzzyLimits struct {
	MaxTransactions int
	MaxComparisons  int
	MaxDPCells      int64
	MaxPairs        int
}

// FuzzyGroupKey is the comparable composite key used to group financially comparable transactions
// before time-window filtering and Levenshtein invoice similarity evaluation.
type FuzzyGroupKey struct {
	VendorID    string
	Currency    string
	AmountMinor int64
}

// FuzzyDuplicateCandidate represents a canonical unordered pair of distinct transactions satisfying
// the Day 4 fuzzy duplicate matching policy.
type FuzzyDuplicateCandidate struct {
	FirstTransactionID          int64
	SecondTransactionID         int64
	FirstExternalTransactionID  string
	SecondExternalTransactionID string
	FirstNormalizedInvoiceRef   string
	SecondNormalizedInvoiceRef  string
	Key                         FuzzyGroupKey
	EditDistance                int
	SimilarityPercent           float64
	TimeDifference              time.Duration
}

// FuzzyDetectionAnalysis captures the pure in-memory output of DetectFuzzyDuplicates.
type FuzzyDetectionAnalysis struct {
	TransactionsScanned    int
	CandidateGroups        int
	CandidatePairsExamined int
	ExactMatchesSkipped    int
	SimilarityComparisons  int
	NearDuplicatePairs     int
	Candidates             []FuzzyDuplicateCandidate
}

// FuzzyDetectionSummary represents the API response returned by POST /api/v1/detection/fuzzy.
type FuzzyDetectionSummary struct {
	Status                 string `json:"status"`
	TransactionsScanned    int    `json:"transactions_scanned"`
	CandidateGroups        int    `json:"candidate_groups"`
	CandidatePairsExamined int    `json:"candidate_pairs_examined"`
	ExactMatchesSkipped    int    `json:"exact_matches_skipped"`
	SimilarityComparisons  int    `json:"similarity_comparisons"`
	NearDuplicatePairs     int    `json:"near_duplicate_pairs"`
	AlertsCreated          int    `json:"alerts_created"`
	AlertsAlreadyExisting  int    `json:"alerts_already_existing"`
}

// NearDuplicateDetails is stored as JSONB in alerts.detection_details to explain why a fuzzy alert was raised.
type NearDuplicateDetails struct {
	Algorithm                  string          `json:"algorithm"`
	VendorID                   string          `json:"vendor_id"`
	Currency                   string          `json:"currency"`
	AmountMinor                int64           `json:"amount_minor"`
	NormalizedInvoiceRefA      string          `json:"normalized_invoice_reference_a"`
	NormalizedInvoiceRefB      string          `json:"normalized_invoice_reference_b"`
	EditDistance               int             `json:"edit_distance"`
	SimilarityPercent          float64         `json:"similarity_percent"`
	SimilarityThresholdPercent int             `json:"similarity_threshold_percent"`
	MaxEditDistance            int             `json:"max_edit_distance"`
	TimeDifferenceSeconds      int64           `json:"time_difference_seconds"`
	MaxTimeWindowDays          int             `json:"max_time_window_days"`
	MinimumInvoiceLength       int             `json:"minimum_invoice_length"`
	RiskAssessment             *RiskAssessment `json:"risk_assessment,omitempty"`
}

// VendorHistoryKey groups transactions for historical vendor anomaly detection across amounts and invoice references.
type VendorHistoryKey struct {
	VendorID string
	Currency string
}

// AnomalyLimits configures bounded execution thresholds for rule-based anomaly detection.
type AnomalyLimits struct {
	MaxTransactions int
	MaxCandidates   int
}

// AnomalyCandidate captures a deterministic single-transaction rule finding prior to risk scoring and persistence.
type AnomalyCandidate struct {
	RuleCode                    string
	TransactionID               int64
	ExternalTransactionID       string
	VendorID                    string
	Currency                    string
	WindowHours                 int
	PaymentCount                int
	MinimumPaymentCount         int
	WindowStart                 time.Time
	WindowEnd                   time.Time
	EarliestQualifyingTimestamp time.Time
	CurrentAmountMinor          int64
	HistoricalMedianMinor       int64
	HistoricalPaymentCount      int
	MinimumHistoricalPayments   int
	MaximumHistoricalPayments   int
	LookbackDays                int
	AmountMultiplier            int64
	DisplayAmountRatio          float64
	MinimumAmountMultiplier     int64
	MinimumAmountMinor          int64
}

// AnomalyDetectionAnalysis captures the pure in-memory output of DetectAnomalies.
type AnomalyDetectionAnalysis struct {
	TransactionsScanned            int
	VendorGroups                   int
	RulesEvaluated                 int
	HighPaymentFrequencyCandidates int
	UnusualPaymentAmountCandidates int
	AnomalyCandidates              int
	Candidates                     []AnomalyCandidate
}

// AnomalyDetectionSummary represents the API response returned by POST /api/v1/detection/anomalies.
type AnomalyDetectionSummary struct {
	Status                         string `json:"status"`
	TransactionsScanned            int    `json:"transactions_scanned"`
	VendorGroups                   int    `json:"vendor_groups"`
	RulesEvaluated                 int    `json:"rules_evaluated"`
	HighPaymentFrequencyCandidates int    `json:"high_payment_frequency_candidates"`
	UnusualPaymentAmountCandidates int    `json:"unusual_payment_amount_candidates"`
	AnomalyCandidates              int    `json:"anomaly_candidates"`
	AlertsCreated                  int    `json:"alerts_created"`
	AlertsAlreadyExisting          int    `json:"alerts_already_existing"`
}

// HighPaymentFrequencyDetails is stored as JSONB in alerts.detection_details for HIGH_PAYMENT_FREQUENCY alerts.
type HighPaymentFrequencyDetails struct {
	Algorithm                   string          `json:"algorithm"`
	RuleCode                    string          `json:"rule_code"`
	VendorID                    string          `json:"vendor_id"`
	Currency                    string          `json:"currency"`
	WindowHours                 int             `json:"window_hours"`
	PaymentCount                int             `json:"payment_count"`
	MinimumPaymentCount         int             `json:"minimum_payment_count"`
	WindowStart                 time.Time       `json:"window_start"`
	WindowEnd                   time.Time       `json:"window_end"`
	EarliestQualifyingTimestamp time.Time       `json:"earliest_qualifying_timestamp"`
	RiskAssessment              *RiskAssessment `json:"risk_assessment,omitempty"`
}

// UnusualPaymentAmountDetails is stored as JSONB in alerts.detection_details for UNUSUAL_PAYMENT_AMOUNT alerts.
type UnusualPaymentAmountDetails struct {
	Algorithm                 string          `json:"algorithm"`
	RuleCode                  string          `json:"rule_code"`
	VendorID                  string          `json:"vendor_id"`
	Currency                  string          `json:"currency"`
	CurrentAmountMinor        int64           `json:"current_amount_minor"`
	HistoricalMedianMinor     int64           `json:"historical_median_minor"`
	HistoricalPaymentCount    int             `json:"historical_payment_count"`
	MinimumHistoricalPayments int             `json:"minimum_historical_payments"`
	MaximumHistoricalPayments int             `json:"maximum_historical_payments"`
	LookbackDays              int             `json:"lookback_days"`
	AmountMultiplier          int64           `json:"amount_multiplier"`
	DisplayAmountRatio        float64         `json:"display_amount_ratio"`
	MinimumAmountMultiplier   int64           `json:"minimum_amount_multiplier"`
	MinimumAmountMinor        int64           `json:"minimum_amount_minor"`
	MedianPolicy              string          `json:"median_policy"`
	RiskAssessment            *RiskAssessment `json:"risk_assessment,omitempty"`
}

// RiskPolicy defines immutable configured integer weights (0..100) for centralized risk scoring.
type RiskPolicy struct {
	PolicyVersion            string
	ExactBase                int
	ExactCloseTimeBonus      int
	FuzzyBase                int
	FuzzySingleEditBonus     int
	FuzzyHighSimilarityBonus int
	FuzzyCloseTimeBonus      int
	FrequencyBase            int
	FrequencyHighCountBonus  int
	AmountBase               int
	AmountHighRatioBonus     int
}

// RiskFactor explains one configured scoring factor and the points awarded for an alert.
type RiskFactor struct {
	Code             string `json:"code"`
	Description      string `json:"description"`
	ConfiguredWeight int    `json:"configured_weight"`
	AwardedPoints    int    `json:"awarded_points"`
}

// RiskAssessment captures the complete explainable risk score calculation for an alert.
type RiskAssessment struct {
	PolicyVersion string       `json:"policy_version"`
	Factors       []RiskFactor `json:"factors"`
	RawScore      int          `json:"raw_score"`
	FinalScore    int16        `json:"final_score"`
	Clamped       bool         `json:"clamped"`
	Severity      string       `json:"severity"`
}

// AlertToPersist holds the normalized fields written to PostgreSQL for a newly discovered duplicate or anomaly alert.
type AlertToPersist struct {
	TransactionID        int64
	RelatedTransactionID int64
	AlertType            string
	RuleCode             string
	RiskScore            int16
	Severity             string
	Status               string
	Reason               string
	DetectionDetails     []byte
}

// PersistAlertsOutcome reports how many candidate alerts were newly created vs. skipped by DB idempotency.
type PersistAlertsOutcome struct {
	AlertsCreated         int
	AlertsAlreadyExisting int
}

// Alert mirrors a persisted alert record returned by GET /api/v1/alerts.
type Alert struct {
	ID                           int64           `json:"id"`
	AlertType                    string          `json:"alert_type"`
	TransactionID                int64           `json:"transaction_id"`
	RelatedTransactionID         *int64          `json:"related_transaction_id,omitempty"`
	ExternalTransactionID        string          `json:"external_transaction_id"`
	RelatedExternalTransactionID *string         `json:"related_external_transaction_id,omitempty"`
	RuleCode                     *string         `json:"rule_code,omitempty"`
	RiskScore                    int16           `json:"risk_score"`
	Severity                     string          `json:"severity"`
	Status                       string          `json:"status"`
	Reason                       string          `json:"reason"`
	DetectionDetails             json.RawMessage `json:"detection_details"`
	CreatedAt                    time.Time       `json:"created_at"`
	UpdatedAt                    time.Time       `json:"updated_at"`
}

// AlertListQuery defines validated pagination and filter parameters for listing alerts.
type AlertListQuery struct {
	Limit     int
	Offset    int
	AlertType string
	Severity  string
	Status    string
	Search    string
}

// AlertListResult is the bounded response payload for GET /api/v1/alerts.
type AlertListResult struct {
	Alerts []Alert `json:"alerts"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
	Total  int64   `json:"total"`
}

// AlertTypeCounts holds alert totals grouped by persisted alert_type.
type AlertTypeCounts struct {
	ExactDuplicate int64 `json:"exact_duplicate"`
	NearDuplicate  int64 `json:"near_duplicate"`
	RuleAnomaly    int64 `json:"rule_anomaly"`
}

// AlertSeverityCounts holds alert totals grouped by persisted severity tier.
type AlertSeverityCounts struct {
	Low      int64 `json:"low"`
	Medium   int64 `json:"medium"`
	High     int64 `json:"high"`
	Critical int64 `json:"critical"`
}

// DashboardSummary holds real database aggregates for the Overview dashboard.
type DashboardSummary struct {
	TotalTransactions     int64               `json:"total_transactions"`
	TotalIngestionBatches int64               `json:"total_ingestion_batches"`
	TotalAlerts           int64               `json:"total_alerts"`
	PendingAlerts         int64               `json:"pending_alerts"`
	ConfirmedAlerts       int64               `json:"confirmed_alerts"`
	DismissedAlerts       int64               `json:"dismissed_alerts"`
	HighAndCriticalAlerts int64               `json:"high_and_critical_alerts"`
	AlertsByType          AlertTypeCounts     `json:"alerts_by_type"`
	AlertsBySeverity      AlertSeverityCounts `json:"alerts_by_severity"`
}

// AlertReviewRequest captures the JSON payload accepted by POST /api/v1/alerts/{id}/review.
type AlertReviewRequest struct {
	Decision string `json:"decision"`
	Note     string `json:"note"`
}

// ReviewAuditDetails holds structured JSON metadata stored inside audit_logs.details for alert reviews.
type ReviewAuditDetails struct {
	PreviousStatus string `json:"previous_status"`
	NewStatus      string `json:"new_status"`
	Note           string `json:"note"`
}

// AlertReviewResult is returned by POST /api/v1/alerts/{id}/review on completion or idempotent replay.
type AlertReviewResult struct {
	AlertID        int64     `json:"alert_id"`
	PreviousStatus string    `json:"previous_status"`
	Status         string    `json:"status"`
	Actor          string    `json:"actor"`
	Note           string    `json:"note"`
	ReviewedAt     time.Time `json:"reviewed_at"`
	Replayed       bool      `json:"replayed"`
}

// AuditLogEntry represents a read-only audit trail row returned by GET /api/v1/audit-logs.
type AuditLogEntry struct {
	ID             int64     `json:"id"`
	EntityType     string    `json:"entity_type"`
	EntityID       int64     `json:"entity_id"`
	Action         string    `json:"action"`
	Actor          string    `json:"actor"`
	PreviousStatus string    `json:"previous_status,omitempty"`
	NewStatus      string    `json:"new_status,omitempty"`
	Note           string    `json:"note,omitempty"`
	Details        string    `json:"details"`
	CreatedAt      time.Time `json:"created_at"`
}

// AuditLogListQuery defines validated pagination and filter parameters for GET /api/v1/audit-logs.
type AuditLogListQuery struct {
	Limit      int
	Offset     int
	EntityType string
	EntityID   *int64
}

// AuditLogListResult is the bounded response payload for GET /api/v1/audit-logs.
type AuditLogListResult struct {
	AuditLogs []AuditLogEntry `json:"audit_logs"`
	Limit     int             `json:"limit"`
	Offset    int             `json:"offset"`
	Total     int64           `json:"total"`
}

// IsValidAuditEntityType checks whether t is a supported audit_logs entity_type filter value.
func IsValidAuditEntityType(t string) bool {
	switch t {
	case AuditEntityTypeAlert, AuditEntityTypeIngestionBatch:
		return true
	default:
		return false
	}
}

// IsValidAlertType checks whether t is one of the allowed PostgreSQL alert_type enum values.
func IsValidAlertType(t string) bool {
	switch t {
	case AlertTypeExactDuplicate, AlertTypeNearDuplicate, AlertTypeRuleAnomaly:
		return true
	default:
		return false
	}
}

// IsValidSeverity checks whether s is one of the allowed PostgreSQL severity values.
func IsValidSeverity(s string) bool {
	switch s {
	case SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		return true
	default:
		return false
	}
}

// IsValidAlertStatus checks whether s is one of the allowed PostgreSQL alert status values.
func IsValidAlertStatus(s string) bool {
	switch s {
	case AlertStatusPending, AlertStatusConfirmed, AlertStatusDismissed:
		return true
	default:
		return false
	}
}

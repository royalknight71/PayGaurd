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
)

const (
	AlertTypeExactDuplicate = "exact_duplicate"
	AlertTypeNearDuplicate  = "near_duplicate"
	AlertTypeRuleAnomaly    = "rule_anomaly"

	AlertStatusPending   = "pending"
	AlertStatusConfirmed = "confirmed"
	AlertStatusDismissed = "dismissed"

	DetectionStatusCompleted = "completed"
	ExactMatchAlgorithmName  = "hashmap_exact_match"
	FuzzyMatchAlgorithmName  = "levenshtein_fuzzy_match"

	// ProvisionalExactDuplicateRiskScore and ProvisionalExactDuplicateSeverity are Day 3 baseline placeholders
	// before Day 5 introduces configurable weighted risk scoring. They are not empirically calibrated fraud scores.
	ProvisionalExactDuplicateRiskScore int16 = 80
	ProvisionalExactDuplicateSeverity        = "high"

	// ProvisionalNearDuplicateRiskScore and ProvisionalNearDuplicateSeverity are Day 4 baseline placeholders
	// before Day 5 introduces configurable weighted risk scoring. They are not empirically calibrated fraud scores.
	ProvisionalNearDuplicateRiskScore int16 = 60
	ProvisionalNearDuplicateSeverity        = "medium"

	ExactDuplicateAlertReason = "Potential duplicate payment: both transactions share the same vendor, normalized invoice reference, currency, and payment amount."
	NearDuplicateAlertReason  = "Potential near-duplicate payment: matching vendor, currency, and amount with similar invoice references within the configured transaction time window."
)

const (
	ErrCodeTransactionLimitExceeded      = "DETECTION_TRANSACTION_LIMIT_EXCEEDED"
	ErrCodePairLimitExceeded             = "DETECTION_PAIR_LIMIT_EXCEEDED"
	ErrCodeFuzzyComparisonLimitExceeded  = "FUZZY_COMPARISON_LIMIT_EXCEEDED"
	ErrCodeFuzzyComputationLimitExceeded = "FUZZY_COMPUTATION_LIMIT_EXCEEDED"
	ErrCodeInvalidAlertType              = "INVALID_ALERT_TYPE"
	ErrCodeInvalidLimit                  = "INVALID_LIMIT"
	ErrCodeInvalidOffset                 = "INVALID_OFFSET"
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
	MatchedFields              []string `json:"matched_fields"`
	VendorID                   string   `json:"vendor_id"`
	NormalizedInvoiceReference string   `json:"normalized_invoice_reference"`
	Currency                   string   `json:"currency"`
	AmountMinor                int64    `json:"amount_minor"`
	Algorithm                  string   `json:"algorithm"`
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
	Algorithm                  string  `json:"algorithm"`
	VendorID                   string  `json:"vendor_id"`
	Currency                   string  `json:"currency"`
	AmountMinor                int64   `json:"amount_minor"`
	NormalizedInvoiceRefA      string  `json:"normalized_invoice_reference_a"`
	NormalizedInvoiceRefB      string  `json:"normalized_invoice_reference_b"`
	EditDistance               int     `json:"edit_distance"`
	SimilarityPercent          float64 `json:"similarity_percent"`
	SimilarityThresholdPercent int     `json:"similarity_threshold_percent"`
	MaxEditDistance            int     `json:"max_edit_distance"`
	TimeDifferenceSeconds      int64   `json:"time_difference_seconds"`
	MaxTimeWindowDays          int     `json:"max_time_window_days"`
	MinimumInvoiceLength       int     `json:"minimum_invoice_length"`
}

// AlertToPersist holds the normalized fields written to PostgreSQL for a newly discovered duplicate candidate.
type AlertToPersist struct {
	TransactionID        int64
	RelatedTransactionID int64
	AlertType            string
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
}

// AlertListResult is the bounded response payload for GET /api/v1/alerts.
type AlertListResult struct {
	Alerts []Alert `json:"alerts"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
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

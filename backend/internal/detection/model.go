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

	// ProvisionalExactDuplicateRiskScore and ProvisionalExactDuplicateSeverity are Day 3 baseline placeholders
	// before Day 5 introduces configurable weighted risk scoring. They are not empirically calibrated fraud scores.
	ProvisionalExactDuplicateRiskScore int16 = 80
	ProvisionalExactDuplicateSeverity        = "high"

	ExactDuplicateAlertReason = "Potential duplicate payment: both transactions share the same vendor, normalized invoice reference, currency, and payment amount."
)

const (
	ErrCodeTransactionLimitExceeded = "DETECTION_TRANSACTION_LIMIT_EXCEEDED"
	ErrCodePairLimitExceeded        = "DETECTION_PAIR_LIMIT_EXCEEDED"
	ErrCodeInvalidAlertType         = "INVALID_ALERT_TYPE"
	ErrCodeInvalidLimit             = "INVALID_LIMIT"
	ErrCodeInvalidOffset            = "INVALID_OFFSET"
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

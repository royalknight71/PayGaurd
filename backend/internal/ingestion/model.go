package ingestion

import (
	"fmt"
	"net/http"
	"time"
)

const (
	// MaxCSVFileBytes is the maximum allowed raw CSV payload size (5 MiB).
	MaxCSVFileBytes = 5 * 1024 * 1024

	// MaxMultipartOverheadBytes reserves space for multipart form boundaries and headers.
	MaxMultipartOverheadBytes = 256 * 1024

	// MaxRequestBodyBytes is the total HTTP request body cap for multipart uploads.
	MaxRequestBodyBytes = MaxCSVFileBytes + MaxMultipartOverheadBytes

	// MaxRecordsPerUpload is the maximum number of data records allowed in a single CSV upload.
	MaxRecordsPerUpload = 10000

	// MaxReturnedErrors caps row-level error items returned in an import response.
	MaxReturnedErrors = 100

	// SupportedCurrency is the only currency accepted in the PayGuard MVP.
	SupportedCurrency = "INR"

	BatchStatusProcessing = "processing"
	BatchStatusCompleted  = "completed"
	BatchStatusFailed     = "failed"

	DefaultTransactionListLimit = 20
	MaxTransactionListLimit     = 100
	DefaultBatchListLimit       = 20
	MaxBatchListLimit           = 100
	MaxSearchQueryLen           = 128

	ErrCodeInvalidLimit  = "INVALID_LIMIT"
	ErrCodeInvalidOffset = "INVALID_OFFSET"
	ErrCodeInvalidSearch = "INVALID_SEARCH"
)

// Column length limits aligned with PostgreSQL VARCHAR column definitions.
const (
	MaxExternalTransactionIDLen = 128
	MaxVendorIDLen              = 64
	MaxVendorNameLen            = 255
	MaxInvoiceReferenceLen      = 128
	MaxFilenameLen              = 255
)

// File-level and row-level error codes.
const (
	ErrCodeEmptyFile           = "EMPTY_FILE"
	ErrCodeHeaderOnly          = "HEADER_ONLY_FILE"
	ErrCodeInvalidHeader       = "INVALID_CSV_HEADER"
	ErrCodeMalformedCSV        = "MALFORMED_CSV"
	ErrCodeInvalidEncoding     = "INVALID_UTF8"
	ErrCodeFileTooLarge        = "FILE_TOO_LARGE"
	ErrCodeRecordLimitExceeded = "RECORD_LIMIT_EXCEEDED"

	ErrCodeInvalidExternalTransactionID = "INVALID_EXTERNAL_TRANSACTION_ID"
	ErrCodeInvalidVendorID              = "INVALID_VENDOR_ID"
	ErrCodeInvalidVendorName            = "INVALID_VENDOR_NAME"
	ErrCodeInvalidInvoiceReference      = "INVALID_INVOICE_REFERENCE"
	ErrCodeInvalidAmount                = "INVALID_AMOUNT"
	ErrCodeUnsupportedCurrency          = "UNSUPPORTED_CURRENCY"
	ErrCodeInvalidTimestamp             = "INVALID_TIMESTAMP"
	ErrCodeDuplicateSourceRecord        = "DUPLICATE_SOURCE_RECORD"
	ErrCodeTransactionIDConflict        = "TRANSACTION_ID_CONFLICT"
)

// ExpectedCSVHeader defines the required column names and exact order for transaction CSV imports.
var ExpectedCSVHeader = []string{
	"external_transaction_id",
	"vendor_id",
	"vendor_name",
	"invoice_reference",
	"amount",
	"currency",
	"transaction_timestamp",
}

// FileError represents a file-level ingestion validation failure (before row persistence).
type FileError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *FileError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func newFileError(status int, code, message string) *FileError {
	return &FileError{
		HTTPStatus: status,
		Code:       code,
		Message:    message,
	}
}

func newBadRequestFileError(code, message string) *FileError {
	return newFileError(http.StatusBadRequest, code, message)
}

// Transaction mirrors a persisted record in the PostgreSQL transactions table.
type Transaction struct {
	ID                         int64     `json:"id"`
	IngestionBatchID           int64     `json:"ingestion_batch_id"`
	ExternalTransactionID      string    `json:"external_transaction_id"`
	VendorID                   string    `json:"vendor_id"`
	VendorName                 string    `json:"vendor_name"`
	InvoiceReference           string    `json:"invoice_reference"`
	NormalizedInvoiceReference string    `json:"normalized_invoice_reference"`
	AmountMinor                int64     `json:"amount_minor"`
	Currency                   string    `json:"currency"`
	TransactionTimestamp       time.Time `json:"transaction_timestamp"`
	CreatedAt                  time.Time `json:"created_at"`
}

// IngestionBatch mirrors a row in the PostgreSQL ingestion_batches table.
type IngestionBatch struct {
	ID               int64      `json:"batch_id"`
	OriginalFilename string     `json:"original_filename"`
	FileHash         string     `json:"file_hash"`
	Status           string     `json:"status"`
	TotalRows        int        `json:"total_rows"`
	AcceptedRows     int        `json:"accepted_rows"`
	RejectedRows     int        `json:"rejected_rows"`
	CreatedAt        time.Time  `json:"created_at"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

// ParsedCSVRow represents a raw parsed CSV record prior to domain validation.
// RecordNumber is the 1-based logical CSV record number (header = 1, first data row = 2).
type ParsedCSVRow struct {
	RecordNumber          int
	ExternalTransactionID string
	VendorID              string
	VendorName            string
	InvoiceReference      string
	Amount                string
	Currency              string
	TransactionTimestamp  string
}

// ValidatedTransaction represents a validated and normalized transaction ready for persistence.
type ValidatedTransaction struct {
	RecordNumber               int
	ExternalTransactionID      string
	VendorID                   string
	VendorName                 string
	InvoiceReference           string
	NormalizedInvoiceReference string
	AmountMinor                int64
	Currency                   string
	TransactionTimestamp       time.Time
}

// RowError describes why an individual CSV data record was rejected.
type RowError struct {
	RecordNumber int    `json:"record_number"`
	Field        string `json:"field"`
	Code         string `json:"code"`
	Message      string `json:"message"`
}

// ImportResult is the API-level summary returned by an ingestion operation.
type ImportResult struct {
	BatchID         int64       `json:"batch_id"`
	Status          string      `json:"status"`
	Replayed        bool        `json:"replayed"`
	TotalRows       int         `json:"total_rows"`
	AcceptedRows    int         `json:"accepted_rows"`
	RejectedRows    int         `json:"rejected_rows"`
	Errors          *[]RowError `json:"errors,omitempty"`
	ErrorsTruncated *bool       `json:"errors_truncated,omitempty"`
}

// TransactionRecord represents a persisted transaction returned by GET /api/v1/transactions.
// AmountMinor is serialized as a decimal string to preserve full 64-bit integer precision in JavaScript clients.
type TransactionRecord struct {
	ID                         int64     `json:"id"`
	IngestionBatchID           int64     `json:"ingestion_batch_id"`
	ExternalTransactionID      string    `json:"external_transaction_id"`
	VendorID                   string    `json:"vendor_id"`
	VendorName                 string    `json:"vendor_name"`
	InvoiceReference           string    `json:"invoice_reference"`
	NormalizedInvoiceReference string    `json:"normalized_invoice_reference"`
	AmountMinor                string    `json:"amount_minor"`
	Currency                   string    `json:"currency"`
	TransactionTimestamp       time.Time `json:"transaction_timestamp"`
	CreatedAt                  time.Time `json:"created_at"`
}

// TransactionListQuery defines validated pagination and search parameters for listing transactions.
type TransactionListQuery struct {
	Limit  int
	Offset int
	Search string
}

// TransactionListResult is the bounded response payload for GET /api/v1/transactions.
type TransactionListResult struct {
	Transactions []TransactionRecord `json:"transactions"`
	Limit        int                 `json:"limit"`
	Offset       int                 `json:"offset"`
	Total        int64               `json:"total"`
}

// BatchListQuery defines validated pagination parameters for listing ingestion batches.
type BatchListQuery struct {
	Limit  int
	Offset int
}

// BatchListResult is the bounded response payload for GET /api/v1/ingestion/batches.
type BatchListResult struct {
	Batches []IngestionBatch `json:"batches"`
	Limit   int              `json:"limit"`
	Offset  int              `json:"offset"`
	Total   int64            `json:"total"`
}

// SameFinancialIdentity compares two normalized transactions sharing the same external_transaction_id.
// Per PayGuard MVP policy, vendor display names and raw invoice formatting differences are treated
// as non-financial display metadata, while external_transaction_id, vendor_id,
// normalized_invoice_reference, amount_minor, currency, and UTC timestamp must match exactly.
func SameFinancialIdentity(a, b ValidatedTransaction) bool {
	return a.ExternalTransactionID == b.ExternalTransactionID &&
		a.VendorID == b.VendorID &&
		a.NormalizedInvoiceReference == b.NormalizedInvoiceReference &&
		a.AmountMinor == b.AmountMinor &&
		a.Currency == b.Currency &&
		a.TransactionTimestamp.UTC().Equal(b.TransactionTimestamp.UTC())
}

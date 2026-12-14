package ingestion

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// ValidateAndNormalizeRow validates a single parsed CSV record and produces a normalized transaction.
// Only the first failing field error is returned for the row so rejection accounting remains 1:1.
func ValidateAndNormalizeRow(row ParsedCSVRow) (ValidatedTransaction, *RowError) {
	extID, err := validateTextField(row.ExternalTransactionID, "external_transaction_id", MaxExternalTransactionIDLen)
	if err != nil {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "external_transaction_id",
			Code:         ErrCodeInvalidExternalTransactionID,
			Message:      err.Error(),
		}
	}

	vendorID, err := validateTextField(row.VendorID, "vendor_id", MaxVendorIDLen)
	if err != nil {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "vendor_id",
			Code:         ErrCodeInvalidVendorID,
			Message:      err.Error(),
		}
	}

	vendorName, err := validateVendorName(row.VendorName, MaxVendorNameLen)
	if err != nil {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "vendor_name",
			Code:         ErrCodeInvalidVendorName,
			Message:      err.Error(),
		}
	}

	invoiceRef, err := validateTextField(row.InvoiceReference, "invoice_reference", MaxInvoiceReferenceLen)
	if err != nil {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "invoice_reference",
			Code:         ErrCodeInvalidInvoiceReference,
			Message:      err.Error(),
		}
	}

	normalizedInvoiceRef, err := NormalizeInvoiceReference(invoiceRef)
	if err != nil {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "invoice_reference",
			Code:         ErrCodeInvalidInvoiceReference,
			Message:      "invoice_reference must contain at least one alphanumeric or non-separator character",
		}
	}
	if utf8.RuneCountInString(normalizedInvoiceRef) > MaxInvoiceReferenceLen {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "invoice_reference",
			Code:         ErrCodeInvalidInvoiceReference,
			Message:      fmt.Sprintf("normalized invoice_reference exceeds maximum length of %d characters", MaxInvoiceReferenceLen),
		}
	}

	amountMinor, err := ParseAmountMinor(row.Amount)
	if err != nil {
		msg := "Invalid payment amount format"
		switch {
		case errors.Is(err, ErrEmptyAmount):
			msg = "Payment amount is required"
		case errors.Is(err, ErrAmountNotPositive):
			msg = "Payment amount must be positive"
		case errors.Is(err, ErrAmountOverflow):
			msg = "Payment amount exceeds supported int64 paise limit"
		case errors.Is(err, ErrInvalidAmountFormat):
			msg = "Payment amount must be a positive decimal with at most two decimal places"
		}
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "amount",
			Code:         ErrCodeInvalidAmount,
			Message:      msg,
		}
	}

	currency := strings.ToUpper(strings.TrimSpace(row.Currency))
	if hasUnsupportedControlChars(currency) || currency != SupportedCurrency {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "currency",
			Code:         ErrCodeUnsupportedCurrency,
			Message:      "Only INR currency is supported",
		}
	}

	tsRaw := strings.TrimSpace(row.TransactionTimestamp)
	if tsRaw == "" || hasUnsupportedControlChars(tsRaw) {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "transaction_timestamp",
			Code:         ErrCodeInvalidTimestamp,
			Message:      "transaction_timestamp is required in RFC3339 format with timezone",
		}
	}

	ts, err := time.Parse(time.RFC3339Nano, tsRaw)
	if err != nil {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "transaction_timestamp",
			Code:         ErrCodeInvalidTimestamp,
			Message:      "transaction_timestamp must be a valid RFC3339 timestamp with timezone",
		}
	}
	// PostgreSQL TIMESTAMPTZ stores microsecond precision. Reject sub-microsecond precision
	// so persisted timestamps always match in-memory identity comparisons without silent truncation.
	if ts.Nanosecond()%1000 != 0 {
		return ValidatedTransaction{}, &RowError{
			RecordNumber: row.RecordNumber,
			Field:        "transaction_timestamp",
			Code:         ErrCodeInvalidTimestamp,
			Message:      "transaction_timestamp must not exceed microsecond precision",
		}
	}

	return ValidatedTransaction{
		RecordNumber:               row.RecordNumber,
		ExternalTransactionID:      extID,
		VendorID:                   vendorID,
		VendorName:                 vendorName,
		InvoiceReference:           invoiceRef,
		NormalizedInvoiceReference: normalizedInvoiceRef,
		AmountMinor:                amountMinor,
		Currency:                   currency,
		TransactionTimestamp:       ts.UTC(),
	}, nil
}

func validateVendorName(raw string, maxRunes int) (string, error) {
	for _, r := range raw {
		if (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7F {
			return "", fmt.Errorf("vendor_name contains unsupported control characters")
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("vendor_name is required")
	}
	if utf8.RuneCountInString(trimmed) > maxRunes {
		return "", fmt.Errorf("vendor_name exceeds maximum length of %d characters", maxRunes)
	}
	return trimmed, nil
}

func validateTextField(raw, fieldName string, maxRunes int) (string, error) {
	if hasUnsupportedControlChars(raw) {
		return "", fmt.Errorf("%s contains unsupported control characters", fieldName)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%s is required", fieldName)
	}
	if utf8.RuneCountInString(trimmed) > maxRunes {
		return "", fmt.Errorf("%s exceeds maximum length of %d characters", fieldName, maxRunes)
	}
	return trimmed, nil
}

// hasUnsupportedControlChars rejects NUL bytes and ASCII control characters (< 0x20 or 0x7F).
func hasUnsupportedControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7F {
			return true
		}
	}
	return false
}

package ingestion

import (
	"strings"
	"testing"
	"time"
)

func validParsedRow() ParsedCSVRow {
	return ParsedCSVRow{
		RecordNumber:          2,
		ExternalTransactionID: " TXN-001 ",
		VendorID:              " VND-001 ",
		VendorName:            " Alpha Supplies ",
		InvoiceReference:      " inv-0042 ",
		Amount:                "1250.50",
		Currency:              " inr ",
		TransactionTimestamp:  "2026-12-01T16:00:00+05:30",
	}
}

func TestValidateAndNormalizeRow_Valid(t *testing.T) {
	got, rowErr := ValidateAndNormalizeRow(validParsedRow())
	if rowErr != nil {
		t.Fatalf("unexpected row error: %+v", rowErr)
	}

	if got.ExternalTransactionID != "TXN-001" {
		t.Errorf("expected trimmed ExternalTransactionID, got %q", got.ExternalTransactionID)
	}
	if got.VendorID != "VND-001" {
		t.Errorf("expected trimmed VendorID, got %q", got.VendorID)
	}
	if got.VendorName != "Alpha Supplies" {
		t.Errorf("expected trimmed VendorName, got %q", got.VendorName)
	}
	if got.InvoiceReference != "inv-0042" {
		t.Errorf("expected original trimmed InvoiceReference, got %q", got.InvoiceReference)
	}
	if got.NormalizedInvoiceReference != "INV0042" {
		t.Errorf("expected NormalizedInvoiceReference INV0042, got %q", got.NormalizedInvoiceReference)
	}
	if got.AmountMinor != 125050 {
		t.Errorf("expected AmountMinor 125050, got %d", got.AmountMinor)
	}
	if got.Currency != "INR" {
		t.Errorf("expected Currency INR, got %q", got.Currency)
	}
	wantUTC := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	if !got.TransactionTimestamp.Equal(wantUTC) || got.TransactionTimestamp.Location() != time.UTC {
		t.Errorf("expected UTC timestamp %v, got %v (%v)", wantUTC, got.TransactionTimestamp, got.TransactionTimestamp.Location())
	}
}

func TestValidateAndNormalizeRow_InvalidCases(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*ParsedCSVRow)
		wantField string
		wantCode  string
	}{
		{
			name:      "missing external_transaction_id",
			mutate:    func(r *ParsedCSVRow) { r.ExternalTransactionID = "   " },
			wantField: "external_transaction_id",
			wantCode:  ErrCodeInvalidExternalTransactionID,
		},
		{
			name:      "missing vendor_id",
			mutate:    func(r *ParsedCSVRow) { r.VendorID = "" },
			wantField: "vendor_id",
			wantCode:  ErrCodeInvalidVendorID,
		},
		{
			name:      "missing vendor_name",
			mutate:    func(r *ParsedCSVRow) { r.VendorName = "  " },
			wantField: "vendor_name",
			wantCode:  ErrCodeInvalidVendorName,
		},
		{
			name:      "missing invoice_reference",
			mutate:    func(r *ParsedCSVRow) { r.InvoiceReference = "" },
			wantField: "invoice_reference",
			wantCode:  ErrCodeInvalidInvoiceReference,
		},
		{
			name:      "invoice_reference empty after normalization",
			mutate:    func(r *ParsedCSVRow) { r.InvoiceReference = "---///" },
			wantField: "invoice_reference",
			wantCode:  ErrCodeInvalidInvoiceReference,
		},
		{
			name:      "invalid amount",
			mutate:    func(r *ParsedCSVRow) { r.Amount = "-10.00" },
			wantField: "amount",
			wantCode:  ErrCodeInvalidAmount,
		},
		{
			name:      "unsupported currency",
			mutate:    func(r *ParsedCSVRow) { r.Currency = "USD" },
			wantField: "currency",
			wantCode:  ErrCodeUnsupportedCurrency,
		},
		{
			name:      "invalid timestamp format",
			mutate:    func(r *ParsedCSVRow) { r.TransactionTimestamp = "01-12-2026" },
			wantField: "transaction_timestamp",
			wantCode:  ErrCodeInvalidTimestamp,
		},
		{
			name:      "timestamp missing timezone",
			mutate:    func(r *ParsedCSVRow) { r.TransactionTimestamp = "2026-12-01T10:30:00" },
			wantField: "transaction_timestamp",
			wantCode:  ErrCodeInvalidTimestamp,
		},
		{
			name:      "sub-microsecond timestamp rejected",
			mutate:    func(r *ParsedCSVRow) { r.TransactionTimestamp = "2026-12-01T10:30:00.123456789Z" },
			wantField: "transaction_timestamp",
			wantCode:  ErrCodeInvalidTimestamp,
		},
		{
			name:      "microsecond timestamp accepted",
			mutate:    func(r *ParsedCSVRow) { r.TransactionTimestamp = "2026-12-01T10:30:00.123456Z" },
			wantField: "",
			wantCode:  "",
		},
		{
			name:      "NUL byte in external_transaction_id",
			mutate:    func(r *ParsedCSVRow) { r.ExternalTransactionID = "TXN\x001" },
			wantField: "external_transaction_id",
			wantCode:  ErrCodeInvalidExternalTransactionID,
		},
		{
			name:      "control char in vendor_name",
			mutate:    func(r *ParsedCSVRow) { r.VendorName = "Alpha\x07Corp" },
			wantField: "vendor_name",
			wantCode:  ErrCodeInvalidVendorName,
		},
		{
			name:      "external_transaction_id exceeds max length",
			mutate:    func(r *ParsedCSVRow) { r.ExternalTransactionID = strings.Repeat("A", MaxExternalTransactionIDLen+1) },
			wantField: "external_transaction_id",
			wantCode:  ErrCodeInvalidExternalTransactionID,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			row := validParsedRow()
			tc.mutate(&row)

			_, rowErr := ValidateAndNormalizeRow(row)
			if tc.wantCode == "" {
				if rowErr != nil {
					t.Fatalf("expected valid row, got error: %+v", rowErr)
				}
				return
			}
			if rowErr == nil {
				t.Fatalf("expected error %s on field %s, got nil", tc.wantCode, tc.wantField)
			}
			if rowErr.Field != tc.wantField || rowErr.Code != tc.wantCode {
				t.Errorf("expected field=%q code=%q, got field=%q code=%q", tc.wantField, tc.wantCode, rowErr.Field, rowErr.Code)
			}
			if rowErr.RecordNumber != row.RecordNumber {
				t.Errorf("expected record_number=%d, got %d", row.RecordNumber, rowErr.RecordNumber)
			}
		})
	}
}

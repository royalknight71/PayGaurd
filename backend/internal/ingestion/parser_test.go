package ingestion

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const validCSVHeader = "external_transaction_id,vendor_id,vendor_name,invoice_reference,amount,currency,transaction_timestamp\n"

func TestParseCSV_ValidAndQuotedCases(t *testing.T) {
	t.Run("valid CSV with quoted comma and multiline vendor name", func(t *testing.T) {
		csvData := validCSVHeader +
			"TXN001,V001,\"Alpha Supplies, Pvt. Ltd.\",INV101,5000.00,INR,2026-12-01T10:30:00Z\n" +
			"TXN002,V002,\"Beta\nTechnologies\",INV202,1250.75,INR,2026-12-01T11:00:00Z\n"

		rows, err := ParseCSV([]byte(csvData))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("expected 2 rows, got %d", len(rows))
		}
		if rows[0].RecordNumber != 2 || rows[0].VendorName != "Alpha Supplies, Pvt. Ltd." {
			t.Errorf("unexpected first row: %+v", rows[0])
		}
		if rows[1].RecordNumber != 3 || rows[1].VendorName != "Beta\nTechnologies" {
			t.Errorf("unexpected second row logical record number or vendor name: %+v", rows[1])
		}
	})

	t.Run("supports optional UTF-8 BOM", func(t *testing.T) {
		payload := append([]byte{0xEF, 0xBB, 0xBF}, []byte(validCSVHeader+"TXN001,V001,Alpha,INV101,100.00,INR,2026-12-01T10:30:00Z\n")...)
		rows, err := ParseCSV(payload)
		if err != nil {
			t.Fatalf("unexpected error with UTF-8 BOM: %v", err)
		}
		if len(rows) != 1 || rows[0].ExternalTransactionID != "TXN001" {
			t.Fatalf("unexpected rows: %+v", rows)
		}
	})
}

func TestParseCSV_FileLevelErrors(t *testing.T) {
	tests := []struct {
		name       string
		data       []byte
		wantCode   string
		wantStatus int
	}{
		{
			name:       "empty file",
			data:       []byte(""),
			wantCode:   ErrCodeEmptyFile,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "whitespace only file",
			data:       []byte("   \r\n  "),
			wantCode:   ErrCodeEmptyFile,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "header only file",
			data:       []byte(validCSVHeader),
			wantCode:   ErrCodeHeaderOnly,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "incorrect header order",
			data:       []byte("vendor_id,external_transaction_id,vendor_name,invoice_reference,amount,currency,transaction_timestamp\nTXN1,V1,A,INV1,10,INR,2026-12-01T10:00:00Z\n"),
			wantCode:   ErrCodeInvalidHeader,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing header column",
			data:       []byte("external_transaction_id,vendor_id,vendor_name,invoice_reference,amount,currency\nTXN1,V1,A,INV1,10,INR\n"),
			wantCode:   ErrCodeInvalidHeader,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "extra header column",
			data:       []byte("external_transaction_id,vendor_id,vendor_name,invoice_reference,amount,currency,transaction_timestamp,extra\nTXN1,V1,A,INV1,10,INR,2026-12-01T10:00:00Z,x\n"),
			wantCode:   ErrCodeInvalidHeader,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "row missing column",
			data:       []byte(validCSVHeader + "TXN1,V1,Alpha,INV1,100.00,INR\n"),
			wantCode:   ErrCodeMalformedCSV,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "row extra column",
			data:       []byte(validCSVHeader + "TXN1,V1,Alpha,INV1,100.00,INR,2026-12-01T10:00:00Z,extra\n"),
			wantCode:   ErrCodeMalformedCSV,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed unclosed quote",
			data:       []byte(validCSVHeader + "TXN1,V1,\"Alpha,INV1,100.00,INR,2026-12-01T10:00:00Z\n"),
			wantCode:   ErrCodeMalformedCSV,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid UTF-8 bytes",
			data:       []byte{0xff, 0xfe, 0xfd},
			wantCode:   ErrCodeInvalidEncoding,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "exceeds max CSV file bytes",
			data:       bytes.Repeat([]byte("a"), MaxCSVFileBytes+1),
			wantCode:   ErrCodeFileTooLarge,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseCSV(tc.data)
			var fileErr *FileError
			if !errors.As(err, &fileErr) {
				t.Fatalf("expected *FileError, got %v", err)
			}
			if fileErr.Code != tc.wantCode {
				t.Errorf("expected code %q, got %q", tc.wantCode, fileErr.Code)
			}
			if fileErr.HTTPStatus != tc.wantStatus {
				t.Errorf("expected HTTP status %d, got %d", tc.wantStatus, fileErr.HTTPStatus)
			}
		})
	}
}

func TestParseCSV_ExceedsMaxRecordsLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(validCSVHeader)
	line := "T,V,N,I,1,INR,2026-12-01T00:00:00Z\n"
	for i := 0; i <= MaxRecordsPerUpload; i++ {
		b.WriteString(line)
	}

	_, err := ParseCSV([]byte(b.String()))
	var fileErr *FileError
	if !errors.As(err, &fileErr) {
		t.Fatalf("expected *FileError, got %v", err)
	}
	if fileErr.Code != ErrCodeRecordLimitExceeded || fileErr.HTTPStatus != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 RECORD_LIMIT_EXCEEDED, got status=%d code=%s", fileErr.HTTPStatus, fileErr.Code)
	}
}

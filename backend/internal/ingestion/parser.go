package ingestion

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ParseCSV validates file-level structure and parses CSV bytes into logical transaction records.
// It supports an optional UTF-8 BOM at offset 0 and requires the exact MVP header columns and order.
// Record numbers are 1-based logical CSV records (header = 1, first data row = 2).
func ParseCSV(data []byte) ([]ParsedCSVRow, error) {
	if len(data) > MaxCSVFileBytes {
		return nil, newFileError(
			http.StatusRequestEntityTooLarge,
			ErrCodeFileTooLarge,
			fmt.Sprintf("CSV file exceeds maximum allowed size of %d bytes", MaxCSVFileBytes),
		)
	}

	content := bytes.TrimPrefix(data, utf8BOM)

	if !utf8.Valid(content) {
		return nil, newBadRequestFileError(ErrCodeInvalidEncoding, "CSV file must be valid UTF-8 encoded text")
	}

	if len(bytes.TrimSpace(content)) == 0 {
		return nil, newBadRequestFileError(ErrCodeEmptyFile, "CSV file is empty")
	}

	reader := csv.NewReader(bytes.NewReader(content))
	reader.FieldsPerRecord = len(ExpectedCSVHeader)
	reader.ReuseRecord = false

	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, newBadRequestFileError(ErrCodeEmptyFile, "CSV file is empty")
		}
		if errors.Is(err, csv.ErrFieldCount) {
			return nil, newBadRequestFileError(
				ErrCodeInvalidHeader,
				fmt.Sprintf("CSV header must contain exactly %d columns: %s", len(ExpectedCSVHeader), strings.Join(ExpectedCSVHeader, ",")),
			)
		}
		return nil, newBadRequestFileError(ErrCodeMalformedCSV, "CSV header is structurally malformed")
	}

	if !headersMatch(header, ExpectedCSVHeader) {
		return nil, newBadRequestFileError(
			ErrCodeInvalidHeader,
			fmt.Sprintf("CSV header must match expected columns in exact order: %s", strings.Join(ExpectedCSVHeader, ",")),
		)
	}

	rows := make([]ParsedCSVRow, 0)
	recordNumber := 1 // Header occupies logical record number 1.

	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		recordNumber++
		if err != nil {
			if errors.Is(err, csv.ErrFieldCount) {
				return nil, newBadRequestFileError(
					ErrCodeMalformedCSV,
					fmt.Sprintf("CSV record %d has an unexpected number of columns (expected %d)", recordNumber, len(ExpectedCSVHeader)),
				)
			}
			return nil, newBadRequestFileError(
				ErrCodeMalformedCSV,
				fmt.Sprintf("CSV file is structurally malformed at record %d", recordNumber),
			)
		}

		if len(rows) >= MaxRecordsPerUpload {
			return nil, newFileError(
				http.StatusRequestEntityTooLarge,
				ErrCodeRecordLimitExceeded,
				fmt.Sprintf("CSV file exceeds maximum allowed limit of %d data records", MaxRecordsPerUpload),
			)
		}

		rows = append(rows, ParsedCSVRow{
			RecordNumber:          recordNumber,
			ExternalTransactionID: record[0],
			VendorID:              record[1],
			VendorName:            record[2],
			InvoiceReference:      record[3],
			Amount:                record[4],
			Currency:              record[5],
			TransactionTimestamp:  record[6],
		})
	}

	if len(rows) == 0 {
		return nil, newBadRequestFileError(ErrCodeHeaderOnly, "CSV file contains a header but no data records")
	}

	return rows, nil
}

func headersMatch(actual, expected []string) bool {
	if len(actual) != len(expected) {
		return false
	}
	for i := range expected {
		if actual[i] != expected[i] {
			return false
		}
	}
	return true
}

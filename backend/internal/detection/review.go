package detection

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// NormalizeReviewDecision validates and normalizes an alert review decision.
// Only "confirmed" and "dismissed" are allowed terminal review decisions.
func NormalizeReviewDecision(raw string) (string, error) {
	decision := strings.TrimSpace(raw)
	switch decision {
	case AlertStatusConfirmed, AlertStatusDismissed:
		return decision, nil
	default:
		return "", ErrInvalidReviewDecision
	}
}

// NormalizeReviewNote trims surrounding whitespace, normalizes line endings, rejects
// unsafe control characters, and enforces a 1..MaxReviewNoteLength Unicode rune limit.
func NormalizeReviewNote(raw string) (string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = strings.TrimSpace(normalized)
	if normalized == "" {
		return "", ErrInvalidReviewNote
	}

	for _, r := range normalized {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) {
			return "", ErrInvalidReviewNote
		}
	}

	if utf8.RuneCountInString(normalized) > MaxReviewNoteLength {
		return "", ErrInvalidReviewNote
	}

	return normalized, nil
}

// SanitizeCSVCell neutralizes spreadsheet formula-injection payloads without modifying persisted data.
// Any cell starting with =, +, -, @, tab/CR/LF, or other control characters, as well as cells whose
// first non-whitespace/non-control rune is =, +, -, or @, is prefixed with a single quote (').
func SanitizeCSVCell(value string) string {
	if value == "" {
		return ""
	}

	firstRune, _ := utf8.DecodeRuneInString(value)
	if isFormulaTriggerRune(firstRune) || firstRune == '\t' || firstRune == '\r' || firstRune == '\n' || unicode.IsControl(firstRune) {
		return "'" + value
	}

	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			continue
		}
		if isFormulaTriggerRune(r) {
			return "'" + value
		}
		break
	}

	return value
}

func isFormulaTriggerRune(r rune) bool {
	return r == '=' || r == '+' || r == '-' || r == '@'
}

// EncodeAlertsCSV serializes persisted alerts using Go's standard encoding/csv encoder
// with formula-injection protection applied to textual cells.
func EncodeAlertsCSV(alerts []Alert) ([]byte, error) {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)

	header := []string{
		"Alert ID",
		"Alert Type",
		"Primary Transaction ID",
		"Related Transaction ID",
		"Rule Code",
		"Risk Score",
		"Severity",
		"Review Status",
		"Detection Reason",
		"Created At",
		"Updated At",
	}
	if err := writer.Write(header); err != nil {
		return nil, err
	}

	for _, alert := range alerts {
		relatedExternalID := ""
		if alert.RelatedExternalTransactionID != nil {
			relatedExternalID = *alert.RelatedExternalTransactionID
		}
		ruleCode := ""
		if alert.RuleCode != nil {
			ruleCode = *alert.RuleCode
		}

		row := []string{
			strconv.FormatInt(alert.ID, 10),
			SanitizeCSVCell(alert.AlertType),
			SanitizeCSVCell(alert.ExternalTransactionID),
			SanitizeCSVCell(relatedExternalID),
			SanitizeCSVCell(ruleCode),
			strconv.FormatInt(int64(alert.RiskScore), 10),
			SanitizeCSVCell(alert.Severity),
			SanitizeCSVCell(alert.Status),
			SanitizeCSVCell(alert.Reason),
			alert.CreatedAt.UTC().Format(time.RFC3339),
			alert.UpdatedAt.UTC().Format(time.RFC3339),
		}
		if err := writer.Write(row); err != nil {
			return nil, err
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

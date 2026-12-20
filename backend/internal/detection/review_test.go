package detection

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestNormalizeReviewDecision(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "confirmed", input: "confirmed", want: AlertStatusConfirmed},
		{name: "dismissed with spaces", input: "  dismissed ", want: AlertStatusDismissed},
		{name: "pending rejected", input: "pending", wantErr: true},
		{name: "uppercase rejected", input: "CONFIRMED", wantErr: true},
		{name: "empty rejected", input: "", wantErr: true},
		{name: "unknown rejected", input: "escalated", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeReviewDecision(tc.input)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidReviewDecision) {
					t.Fatalf("expected ErrInvalidReviewDecision, got err=%v val=%q", err, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestNormalizeReviewNote(t *testing.T) {
	t.Run("trims whitespace and normalizes CRLF", func(t *testing.T) {
		got, err := NormalizeReviewNote("  Line 1\r\nLine 2  ")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "Line 1\nLine 2" {
			t.Fatalf("unexpected normalized note: %q", got)
		}
	})

	t.Run("allows exactly 500 Unicode runes", func(t *testing.T) {
		note500 := strings.Repeat("₹", MaxReviewNoteLength)
		got, err := NormalizeReviewNote(note500)
		if err != nil {
			t.Fatalf("expected 500 runes to succeed, got %v", err)
		}
		if got != note500 {
			t.Fatal("expected exact 500-rune note preserved")
		}
	})

	t.Run("rejects empty, whitespace-only, >500 runes, and unsafe control chars", func(t *testing.T) {
		cases := []string{
			"",
			"   \t\r\n  ",
			strings.Repeat("a", MaxReviewNoteLength+1),
			strings.Repeat("₹", MaxReviewNoteLength+1),
			"bad\x00note",
			"bad\x07bell",
		}
		for _, c := range cases {
			if _, err := NormalizeReviewNote(c); !errors.Is(err, ErrInvalidReviewNote) {
				t.Errorf("expected ErrInvalidReviewNote for %q, got %v", c, err)
			}
		}
	})
}

func TestSanitizeCSVCell_FormulaInjectionProtection(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty", input: "", want: ""},
		{name: "safe transaction ref with hyphen inside", input: "TXN-DUP-001", want: "TXN-DUP-001"},
		{name: "safe unicode text", input: "₹25,000 duplicate invoice — Alpha Ltd.", want: "₹25,000 duplicate invoice — Alpha Ltd."},
		{name: "leading equals", input: "=SUM(A1:A2)", want: "'=SUM(A1:A2)"},
		{name: "leading plus", input: "+cmd|'/C calc'!A0", want: "'+cmd|'/C calc'!A0"},
		{name: "leading minus", input: "-10+20", want: "'-10+20"},
		{name: "leading at", input: "@SUM(1+1)", want: "'@SUM(1+1)"},
		{name: "leading tab", input: "\t=1+1", want: "'\t=1+1"},
		{name: "leading CR", input: "\r=1+1", want: "'\r=1+1"},
		{name: "leading LF", input: "\n=1+1", want: "'\n=1+1"},
		{name: "leading spaces concealing equals", input: "   =HYPERLINK(\"http://evil\")", want: "'   =HYPERLINK(\"http://evil\")"},
		{name: "leading space and tab concealing plus", input: " \t+1+1", want: "' \t+1+1"},
		{name: "leading NUL control char", input: "\x00safe", want: "'\x00safe"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeCSVCell(tc.input)
			if got != tc.want {
				t.Fatalf("SanitizeCSVCell(%q): expected %q, got %q", tc.input, tc.want, got)
			}
		})
	}
}

func TestEncodeAlertsCSV(t *testing.T) {
	created := time.Date(2026, 12, 20, 9, 15, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 20, 10, 30, 0, 0, time.UTC)
	related := "TXN-DUP-002"
	ruleCode := RuleHighPaymentFrequency

	t.Run("encodes header, escaping, Unicode, line breaks, and formula neutralization", func(t *testing.T) {
		alerts := []Alert{
			{
				ID:                           12,
				AlertType:                    AlertTypeExactDuplicate,
				TransactionID:                101,
				RelatedTransactionID:         int64Ptr(102),
				ExternalTransactionID:        "=CMD|'calc'!A0",
				RelatedExternalTransactionID: &related,
				RiskScore:                    90,
				Severity:                     SeverityCritical,
				Status:                       AlertStatusConfirmed,
				Reason:                       "Quoted \"invoice\", comma, Unicode ₹5,000,\nand newline",
				CreatedAt:                    created,
				UpdatedAt:                    updated,
			},
			{
				ID:                    13,
				AlertType:             AlertTypeRuleAnomaly,
				TransactionID:         103,
				ExternalTransactionID: "TXN-ANO-003",
				RuleCode:              &ruleCode,
				RiskScore:             45,
				Severity:              SeverityMedium,
				Status:                AlertStatusPending,
				Reason:                "  @SUM(1+1) concealed formula",
				CreatedAt:             created,
				UpdatedAt:             created,
			},
		}

		raw, err := EncodeAlertsCSV(alerts)
		if err != nil {
			t.Fatalf("EncodeAlertsCSV failed: %v", err)
		}

		records, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
		if err != nil {
			t.Fatalf("csv.NewReader failed: %v", err)
		}
		if len(records) != 3 {
			t.Fatalf("expected 3 CSV rows (header + 2 alerts), got %d", len(records))
		}

		wantHeader := []string{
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
		for i, col := range wantHeader {
			if records[0][i] != col {
				t.Fatalf("header[%d]: expected %q, got %q", i, col, records[0][i])
			}
		}

		if records[1][0] != "12" || records[1][2] != "'=CMD|'calc'!A0" || records[1][3] != "TXN-DUP-002" {
			t.Fatalf("unexpected row 1: %#v", records[1])
		}
		if records[1][8] != "Quoted \"invoice\", comma, Unicode ₹5,000,\nand newline" {
			t.Fatalf("unexpected escaped reason in row 1: %q", records[1][8])
		}
		if records[1][9] != "2026-12-20T09:15:00Z" || records[1][10] != "2026-12-20T10:30:00Z" {
			t.Fatalf("unexpected timestamps in row 1: %#v", records[1][9:11])
		}
		if records[2][4] != RuleHighPaymentFrequency || records[2][8] != "'  @SUM(1+1) concealed formula" {
			t.Fatalf("unexpected row 2: %#v", records[2])
		}
	})

	t.Run("empty alert slice still emits valid header-only CSV", func(t *testing.T) {
		raw, err := EncodeAlertsCSV(nil)
		if err != nil {
			t.Fatalf("EncodeAlertsCSV(nil) failed: %v", err)
		}
		records, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
		if err != nil {
			t.Fatalf("csv.NewReader failed: %v", err)
		}
		if len(records) != 1 || records[0][0] != "Alert ID" {
			t.Fatalf("expected 1 header row, got %#v", records)
		}
	})
}

func TestService_ReviewAuditAndExport(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("ReviewAlert uses fixed LocalReviewerActor and normalized values", func(t *testing.T) {
		var gotActor, gotDecision, gotNote string
		var gotAlertID int64
		now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

		svc := NewService(&fakeDetectionStore{
			reviewFn: func(_ context.Context, alertID int64, actor, decision, note string) (AlertReviewResult, error) {
				gotAlertID = alertID
				gotActor = actor
				gotDecision = decision
				gotNote = note
				return AlertReviewResult{
					AlertID:        alertID,
					PreviousStatus: AlertStatusPending,
					Status:         decision,
					Actor:          actor,
					Note:           note,
					ReviewedAt:     now,
					Replayed:       false,
				}, nil
			},
		}, logger)

		res, err := svc.ReviewAlert(context.Background(), 12, " confirmed ", "  Verified invoice.\r\nApproved. ")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotAlertID != 12 || gotActor != LocalReviewerActor || gotDecision != AlertStatusConfirmed || gotNote != "Verified invoice.\nApproved." {
			t.Fatalf("unexpected store args: id=%d actor=%q decision=%q note=%q", gotAlertID, gotActor, gotDecision, gotNote)
		}
		if res.Replayed || res.Status != AlertStatusConfirmed {
			t.Fatalf("unexpected review result: %+v", res)
		}
	})

	t.Run("ReviewAlert rejects invalid alert ID, decision, and note without calling store", func(t *testing.T) {
		called := false
		svc := NewService(&fakeDetectionStore{
			reviewFn: func(_ context.Context, _ int64, _, _, _ string) (AlertReviewResult, error) {
				called = true
				return AlertReviewResult{}, nil
			},
		}, logger)

		if _, err := svc.ReviewAlert(context.Background(), 0, "confirmed", "valid note"); !errors.Is(err, ErrInvalidAlertID) {
			t.Fatalf("expected ErrInvalidAlertID, got %v", err)
		}
		if _, err := svc.ReviewAlert(context.Background(), 1, "pending", "valid note"); !errors.Is(err, ErrInvalidReviewDecision) {
			t.Fatalf("expected ErrInvalidReviewDecision, got %v", err)
		}
		if _, err := svc.ReviewAlert(context.Background(), 1, "confirmed", "   "); !errors.Is(err, ErrInvalidReviewNote) {
			t.Fatalf("expected ErrInvalidReviewNote, got %v", err)
		}
		if called {
			t.Fatal("expected store.ReviewAlert not to be called on validation errors")
		}
	})

	t.Run("ListAuditLogs defaults limit and validates filters", func(t *testing.T) {
		svc := NewService(&fakeDetectionStore{
			auditLogsFn: func(_ context.Context, q AuditLogListQuery) (AuditLogListResult, error) {
				if q.Limit != DefaultAuditLogListLimit || q.Offset != 0 || q.EntityType != AuditEntityTypeAlert {
					t.Fatalf("unexpected query: %+v", q)
				}
				return AuditLogListResult{AuditLogs: nil, Limit: q.Limit, Offset: q.Offset, Total: 0}, nil
			},
		}, logger)

		res, err := svc.ListAuditLogs(context.Background(), AuditLogListQuery{EntityType: " alert "})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.AuditLogs == nil || len(res.AuditLogs) != 0 {
			t.Fatalf("expected non-nil empty AuditLogs slice, got %+v", res.AuditLogs)
		}

		badID := int64(0)
		if _, err := svc.ListAuditLogs(context.Background(), AuditLogListQuery{EntityID: &badID}); !errors.Is(err, ErrInvalidEntityID) {
			t.Fatalf("expected ErrInvalidEntityID, got %v", err)
		}
		if _, err := svc.ListAuditLogs(context.Background(), AuditLogListQuery{EntityType: "unknown"}); !errors.Is(err, ErrInvalidEntityType) {
			t.Fatalf("expected ErrInvalidEntityType, got %v", err)
		}
	})

	t.Run("ExportAlertsCSV enforces MaxAlertExportRows limit", func(t *testing.T) {
		oversized := make([]Alert, MaxAlertExportRows+1)
		svc := NewService(&fakeDetectionStore{
			exportFn: func(_ context.Context, _ AlertListQuery, maxRows int) ([]Alert, error) {
				if maxRows != MaxAlertExportRows {
					t.Fatalf("expected maxRows=%d, got %d", MaxAlertExportRows, maxRows)
				}
				return oversized, nil
			},
		}, logger)

		if _, _, err := svc.ExportAlertsCSV(context.Background(), AlertListQuery{}); !errors.Is(err, ErrExportLimitExceeded) {
			t.Fatalf("expected ErrExportLimitExceeded, got %v", err)
		}
	})
}

func int64Ptr(v int64) *int64 {
	return &v
}

package ingestion

import (
	"errors"
	"math"
	"testing"
)

func TestParseAmountMinor(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    int64
		wantErr error
	}{
		{name: "integer rupees", input: "100", want: 10000},
		{name: "one decimal place", input: "100.5", want: 10050},
		{name: "two decimal places", input: "100.50", want: 10050},
		{name: "fractional rupees", input: "1250.75", want: 125075},
		{name: "smallest positive paise", input: "0.01", want: 1},
		{name: "trimmed whitespace", input: "  5000.00  ", want: 500000},
		{name: "max int64 paise boundary", input: "92233720368547758.07", want: math.MaxInt64},
		{name: "overflow by 1 paisa", input: "92233720368547758.08", wantErr: ErrAmountOverflow},
		{name: "rupees overflow", input: "99999999999999999999", wantErr: ErrAmountOverflow},
		{name: "empty string", input: "", wantErr: ErrEmptyAmount},
		{name: "whitespace only", input: "   ", wantErr: ErrEmptyAmount},
		{name: "zero integer", input: "0", wantErr: ErrAmountNotPositive},
		{name: "zero decimal", input: "0.00", wantErr: ErrAmountNotPositive},
		{name: "negative amount", input: "-100.00", wantErr: ErrInvalidAmountFormat},
		{name: "explicit plus sign", input: "+100.00", wantErr: ErrInvalidAmountFormat},
		{name: "three decimal places", input: "12.345", wantErr: ErrInvalidAmountFormat},
		{name: "trailing dot", input: "100.", wantErr: ErrInvalidAmountFormat},
		{name: "leading dot", input: ".50", wantErr: ErrInvalidAmountFormat},
		{name: "multiple dots", input: "10.20.30", wantErr: ErrInvalidAmountFormat},
		{name: "thousands separator", input: "1,000.00", wantErr: ErrInvalidAmountFormat},
		{name: "scientific notation", input: "1e5", wantErr: ErrInvalidAmountFormat},
		{name: "NaN", input: "NaN", wantErr: ErrInvalidAmountFormat},
		{name: "Infinity", input: "Inf", wantErr: ErrInvalidAmountFormat},
		{name: "non-numeric text", input: "abc", wantErr: ErrInvalidAmountFormat},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseAmountMinor(tc.input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v (value=%d)", tc.wantErr, err, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("expected %d, got %d", tc.want, got)
			}
		})
	}
}

func TestNormalizeInvoiceReference(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "already normalized", input: "INV101", want: "INV101"},
		{name: "hyphens", input: "INV-101", want: "INV101"},
		{name: "lowercase and underscores", input: "inv_101", want: "INV101"},
		{name: "internal whitespace", input: "INV 101", want: "INV101"},
		{name: "slashes and surrounding spaces", input: "  inv/2026/0042  ", want: "INV20260042"},
		{name: "preserves leading zeros", input: "INV-0007", want: "INV0007"},
		{name: "empty string", input: "", wantErr: true},
		{name: "only separators", input: " - _ / ", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeInvoiceReference(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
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

func TestComputeSHA256Hex(t *testing.T) {
	a := ComputeSHA256Hex([]byte("TXN001,5000.00"))
	b := ComputeSHA256Hex([]byte("TXN001,5000.00"))
	c := ComputeSHA256Hex([]byte("TXN001,5000.01"))

	if len(a) != 64 {
		t.Fatalf("expected 64-char hex digest, got len=%d (%q)", len(a), a)
	}
	if a != b {
		t.Fatalf("expected identical content to yield identical hash: %q vs %q", a, b)
	}
	if a == c {
		t.Fatalf("expected different content to yield different hash")
	}
}

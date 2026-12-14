package ingestion

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"unicode"
)

var (
	ErrEmptyAmount         = errors.New("payment amount is required")
	ErrInvalidAmountFormat = errors.New("payment amount must be a positive decimal with at most 2 decimal places")
	ErrAmountNotPositive   = errors.New("payment amount must be positive")
	ErrAmountOverflow      = errors.New("payment amount exceeds maximum supported int64 paise value")
	ErrEmptyNormalizedInv  = errors.New("invoice reference is empty after normalization")
)

// ComputeSHA256Hex returns the lowercase hexadecimal SHA-256 digest of data.
func ComputeSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ParseAmountMinor parses a decimal rupee string (e.g. "1250.75", "100", "100.5")
// into exact integer paise (1 INR = 100 paise) without floating-point arithmetic.
func ParseAmountMinor(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, ErrEmptyAmount
	}

	// Reject signs, scientific notation, commas, NaN/Inf, or multiple decimal points.
	dotIdx := -1
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '.' {
			if dotIdx != -1 {
				return 0, ErrInvalidAmountFormat
			}
			dotIdx = i
			continue
		}
		if ch < '0' || ch > '9' {
			return 0, ErrInvalidAmountFormat
		}
	}

	intPart := s
	fracPart := ""
	if dotIdx != -1 {
		intPart = s[:dotIdx]
		fracPart = s[dotIdx+1:]
		if intPart == "" || fracPart == "" || len(fracPart) > 2 {
			return 0, ErrInvalidAmountFormat
		}
	}

	var rupees int64
	for i := 0; i < len(intPart); i++ {
		digit := int64(intPart[i] - '0')
		if rupees > (math.MaxInt64-digit)/10 {
			return 0, ErrAmountOverflow
		}
		rupees = rupees*10 + digit
	}

	var paise int64
	switch len(fracPart) {
	case 0:
		paise = 0
	case 1:
		paise = int64(fracPart[0]-'0') * 10
	case 2:
		paise = int64(fracPart[0]-'0')*10 + int64(fracPart[1]-'0')
	}

	if rupees > (math.MaxInt64-paise)/100 {
		return 0, ErrAmountOverflow
	}
	total := rupees*100 + paise
	if total <= 0 {
		return 0, ErrAmountNotPositive
	}

	return total, nil
}

// NormalizeInvoiceReference trims surrounding whitespace, converts to uppercase,
// and strips whitespace and common separators ('-', '_', '/').
// Leading zeros and digits are preserved.
func NormalizeInvoiceReference(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrEmptyNormalizedInv
	}

	upper := strings.ToUpper(trimmed)
	var b strings.Builder
	b.Grow(len(upper))

	for _, r := range upper {
		if unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' {
			continue
		}
		b.WriteRune(r)
	}

	normalized := b.String()
	if normalized == "" {
		return "", ErrEmptyNormalizedInv
	}
	return normalized, nil
}

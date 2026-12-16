package detection

import (
	"math"
	"strings"
	"testing"
)

func TestLevenshteinDistance(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want int
	}{
		{name: "two empty strings", a: "", b: "", want: 0},
		{name: "first string empty", a: "", b: "INV1001", want: 7},
		{name: "second string empty", a: "INV1001", b: "", want: 7},
		{name: "identical strings", a: "INV1001", b: "INV1001", want: 0},
		{name: "single substitution", a: "INV1001", b: "INV1007", want: 1},
		{name: "single insertion", a: "INV2001", b: "INV20001", want: 1},
		{name: "single deletion", a: "INV20001", b: "INV2001", want: 1},
		{name: "multiple edits kitten sitting", a: "kitten", b: "sitting", want: 3},
		{name: "multiple edits flaw lawn", a: "flaw", b: "lawn", want: 2},
		{name: "multiple edits INV1001 INV1010", a: "INV1001", b: "INV1010", want: 2},
		{name: "adjacent transposition is distance 2", a: "AB", b: "BA", want: 2},
		{name: "different lengths", a: "ABC", b: "ABCDEFG", want: 4},
		{name: "leading zeros preserved", a: "INV0042", b: "INV42", want: 2},
		{name: "leading zero single substitution", a: "INV0042", b: "INV0043", want: 1},
		{name: "unicode rupee symbol counts as 1 code point", a: "INV₹101", b: "INV₹102", want: 1},
		{name: "unicode accented character counts as 1 code point", a: "café", b: "cafe", want: 1},
		{name: "long 128-char strings with 2 edits", a: strings.Repeat("A", 128), b: strings.Repeat("A", 126) + "BC", want: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := LevenshteinDistance(tc.a, tc.b)
			if got != tc.want {
				t.Fatalf("LevenshteinDistance(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
			// Verify symmetry: d(a, b) == d(b, a).
			rev := LevenshteinDistance(tc.b, tc.a)
			if rev != got {
				t.Fatalf("symmetry violated: LevenshteinDistance(%q, %q) = %d != %d", tc.b, tc.a, rev, got)
			}
		})
	}
}

func TestLevenshteinDPUsesShorterStringForRowDimension(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
	}{
		{name: "first longer", a: "INVOICE000001", b: "INV01"},
		{name: "second longer", a: "INV01", b: "INVOICE000001"},
		{name: "empty vs non-empty", a: "INV1001", b: ""},
		{name: "unicode shorter vs longer", a: "₹₹₹", b: "₹₹₹₹₹₹₹"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ra := []rune(tc.a)
			rb := []rune(tc.b)
			_, rowWidth := levenshteinDistanceRunes(ra, rb)
			expectedWidth := min(len(ra), len(rb)) + 1
			if rowWidth != expectedWidth {
				t.Fatalf("expected DP row width min(%d, %d)+1 = %d, got %d", len(ra), len(rb), expectedWidth, rowWidth)
			}
		})
	}
}

func TestNormalizedSimilarityAndThreshold(t *testing.T) {
	t.Run("similarity ratios and percentages match canonical examples", func(t *testing.T) {
		cases := []struct {
			a       string
			b       string
			wantPct float64
		}{
			{a: "", b: "", wantPct: 100.0},
			{a: "INV1001", b: "INV1001", wantPct: 100.0},
			{a: "INV1001", b: "INV1007", wantPct: 85.71},
			{a: "INV1001", b: "INV10001", wantPct: 87.5},
			{a: "INV1001", b: "INV1010", wantPct: 71.43},
			{a: "ABCD1", b: "ABCD2", wantPct: 80.0},
		}

		for _, tc := range cases {
			ra, rb := []rune(tc.a), []rune(tc.b)
			dist := LevenshteinDistance(tc.a, tc.b)
			gotPct := SimilarityPercent(dist, len(ra), len(rb))
			if math.Abs(gotPct-tc.wantPct) > 1e-9 {
				t.Errorf("%q vs %q: SimilarityPercent = %.2f, want %.2f", tc.a, tc.b, gotPct, tc.wantPct)
			}
		}
	})

	t.Run("exact integer threshold check handles 80 percent boundary without float rounding", func(t *testing.T) {
		// 4/5 = 80% -> passes
		if !MeetsSimilarityThreshold(1, 5, MinFuzzySimilarityPercent) {
			t.Fatal("expected distance 1 over length 5 (80%) to pass")
		}
		// 8/10 = 80% -> passes
		if !MeetsSimilarityThreshold(2, 10, MinFuzzySimilarityPercent) {
			t.Fatal("expected distance 2 over length 10 (80%) to pass")
		}
		// 7/9 = 77.78% -> fails
		if MeetsSimilarityThreshold(2, 9, MinFuzzySimilarityPercent) {
			t.Fatal("expected distance 2 over length 9 (77.78%) to fail")
		}
		// 5/7 = 71.43% -> fails
		if MeetsSimilarityThreshold(2, 7, MinFuzzySimilarityPercent) {
			t.Fatal("expected distance 2 over length 7 (71.43%) to fail")
		}
		// 3/4 = 75% -> fails
		if MeetsSimilarityThreshold(1, 4, MinFuzzySimilarityPercent) {
			t.Fatal("expected distance 1 over length 4 (75%) to fail")
		}
		// Empty edge cases
		if !MeetsSimilarityThreshold(0, 0, MinFuzzySimilarityPercent) {
			t.Fatal("expected distance 0 over length 0 to pass")
		}
		if MeetsSimilarityThreshold(1, 0, MinFuzzySimilarityPercent) {
			t.Fatal("expected distance 1 over length 0 to fail")
		}
	})
}

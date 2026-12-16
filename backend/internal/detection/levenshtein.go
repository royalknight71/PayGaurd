package detection

import "math"

// LevenshteinDistance computes the standard Levenshtein edit distance between strings a and b
// over Unicode code points ([]rune), supporting insertions, deletions, and substitutions (each cost 1).
//
// Time complexity: O(m * n) where m and n are the rune lengths of a and b.
// Space complexity: O(min(m, n)) for the rolling-row DP buffers, plus O(m + n) for rune conversion.
func LevenshteinDistance(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	dist, _ := levenshteinDistanceRunes(ra, rb)
	return dist
}

// levenshteinDistanceRunes computes Levenshtein distance on pre-decoded rune slices and also
// returns the DP working-row width (min(m, n) + 1) so tests can verify space optimization directly.
func levenshteinDistanceRunes(ra, rb []rune) (int, int) {
	// Ensure rb is always the shorter slice so the rolling-row buffers allocate O(min(m, n)) ints.
	if len(ra) < len(rb) {
		ra, rb = rb, ra
	}

	m := len(ra)
	n := len(rb)
	rowWidth := n + 1

	if n == 0 {
		return m, rowWidth
	}

	prev := make([]int, rowWidth)
	curr := make([]int, rowWidth)

	// Base case: dp[0][j] = j (cost of inserting j characters into an empty prefix).
	for j := 0; j <= n; j++ {
		prev[j] = j
	}

	for i := 1; i <= m; i++ {
		// Base case: dp[i][0] = i (cost of deleting i characters to reach an empty prefix).
		curr[0] = i
		for j := 1; j <= n; j++ {
			substitutionCost := 1
			if ra[i-1] == rb[j-1] {
				substitutionCost = 0
			}
			deletion := prev[j] + 1
			insertion := curr[j-1] + 1
			substitution := prev[j-1] + substitutionCost
			curr[j] = min(deletion, insertion, substitution)
		}
		prev, curr = curr, prev
	}

	return prev[n], rowWidth
}

// NormalizedSimilarity returns 1 - distance / max(lenA, lenB) in [0.0, 1.0].
// For two empty strings (maxLen == 0) with distance 0, similarity is 1.0 by definition.
func NormalizedSimilarity(distance, lenA, lenB int) float64 {
	maxLen := max(lenA, lenB)
	if maxLen <= 0 {
		if distance <= 0 {
			return 1.0
		}
		return 0.0
	}
	if distance <= 0 {
		return 1.0
	}
	if distance >= maxLen {
		return 0.0
	}
	return 1.0 - float64(distance)/float64(maxLen)
}

// SimilarityPercent returns the normalized similarity expressed as a percentage rounded to two
// decimal places for structured alert evidence and reporting (not used for threshold comparisons).
func SimilarityPercent(distance, lenA, lenB int) float64 {
	pct := NormalizedSimilarity(distance, lenA, lenB) * 100.0
	return math.Round(pct*100.0) / 100.0
}

// MeetsSimilarityThreshold checks whether (maxLen - distance) / maxLen >= minPercent / 100
// using exact int64 cross-multiplication to avoid floating-point rounding drift at boundaries.
func MeetsSimilarityThreshold(distance, maxLen, minPercent int) bool {
	if maxLen <= 0 {
		return distance == 0 && minPercent <= 100
	}
	if distance < 0 || distance > maxLen {
		return false
	}
	return int64(100)*int64(maxLen-distance) >= int64(minPercent)*int64(maxLen)
}

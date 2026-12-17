package detection

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestRiskPolicy_Validate(t *testing.T) {
	p := DefaultRiskPolicy()
	if err := p.Validate(); err != nil {
		t.Fatalf("expected default policy to validate, got: %v", err)
	}

	// Explicit zero weights are valid.
	zeroPolicy := RiskPolicy{PolicyVersion: RiskPolicyVersionV1}
	if err := zeroPolicy.Validate(); err != nil {
		t.Fatalf("expected explicit zero policy to validate, got: %v", err)
	}

	// Empty policy version rejected.
	noVer := p
	noVer.PolicyVersion = ""
	if err := noVer.Validate(); !errors.Is(err, ErrInvalidRiskPolicy) {
		t.Fatalf("expected ErrInvalidRiskPolicy for empty version, got %v", err)
	}

	// Negative and > 100 weights rejected.
	for _, bad := range []int{-1, 101} {
		invalid := p
		invalid.FuzzyBase = bad
		if err := invalid.Validate(); !errors.Is(err, ErrInvalidRiskPolicy) {
			t.Fatalf("expected ErrInvalidRiskPolicy for weight %d, got %v", bad, err)
		}
	}
}

func TestClassifySeverity_Boundaries(t *testing.T) {
	tests := []struct {
		score   int16
		want    string
		wantErr bool
	}{
		{score: -1, wantErr: true},
		{score: 0, want: SeverityLow},
		{score: 39, want: SeverityLow},
		{score: 40, want: SeverityMedium},
		{score: 69, want: SeverityMedium},
		{score: 70, want: SeverityHigh},
		{score: 89, want: SeverityHigh},
		{score: 90, want: SeverityCritical},
		{score: 100, want: SeverityCritical},
		{score: 101, wantErr: true},
	}

	for _, tc := range tests {
		got, err := ClassifySeverity(tc.score)
		if tc.wantErr {
			if !errors.Is(err, ErrInvalidRiskInput) {
				t.Errorf("score %d: expected ErrInvalidRiskInput, got err=%v", tc.score, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("score %d: unexpected error: %v", tc.score, err)
		}
		if got != tc.want {
			t.Errorf("score %d: got severity %q, want %q", tc.score, got, tc.want)
		}
	}
}

func TestAssessExactDuplicate(t *testing.T) {
	policy := DefaultRiskPolicy()

	t.Run("beyond 24h receives base score 80 high", func(t *testing.T) {
		a, err := AssessExactDuplicate(policy, DuplicateCandidate{
			FirstTransactionID:  1,
			SecondTransactionID: 2,
			TimeDifference:      24*time.Hour + time.Second,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a.RawScore != 80 || a.FinalScore != 80 || a.Clamped || a.Severity != SeverityHigh {
			t.Fatalf("unexpected assessment: %+v", a)
		}
		if len(a.Factors) != 2 || a.Factors[0].AwardedPoints != 80 || a.Factors[1].AwardedPoints != 0 || a.Factors[1].ConfiguredWeight != 10 {
			t.Fatalf("unexpected factors: %+v", a.Factors)
		}
	})

	t.Run("at exact 24h boundary receives close-time bonus 90 critical", func(t *testing.T) {
		a, err := AssessExactDuplicate(policy, DuplicateCandidate{
			FirstTransactionID:  1,
			SecondTransactionID: 2,
			TimeDifference:      24 * time.Hour,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a.RawScore != 90 || a.FinalScore != 90 || a.Clamped || a.Severity != SeverityCritical {
			t.Fatalf("unexpected assessment: %+v", a)
		}
		if a.Factors[1].AwardedPoints != 10 {
			t.Fatalf("expected close-time bonus 10, got %+v", a.Factors)
		}
	})

	t.Run("clamps raw score exceeding 100", func(t *testing.T) {
		highPolicy := policy
		highPolicy.ExactBase = 85
		highPolicy.ExactCloseTimeBonus = 30
		a, err := AssessExactDuplicate(highPolicy, DuplicateCandidate{
			FirstTransactionID:  1,
			SecondTransactionID: 2,
			TimeDifference:      time.Minute,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a.RawScore != 115 || a.FinalScore != 100 || !a.Clamped || a.Severity != SeverityCritical {
			t.Fatalf("expected clamped score 100, got %+v", a)
		}
	})

	t.Run("rejects invalid exact duplicate input", func(t *testing.T) {
		if _, err := AssessExactDuplicate(policy, DuplicateCandidate{
			FirstTransactionID:  1,
			SecondTransactionID: 1,
		}); !errors.Is(err, ErrInvalidRiskInput) {
			t.Fatalf("expected ErrInvalidRiskInput for self-pair, got %v", err)
		}
		if _, err := AssessExactDuplicate(policy, DuplicateCandidate{
			FirstTransactionID:  1,
			SecondTransactionID: 2,
			TimeDifference:      -time.Second,
		}); !errors.Is(err, ErrInvalidRiskInput) {
			t.Fatalf("expected ErrInvalidRiskInput for negative duration, got %v", err)
		}
	})
}

func TestAssessNearDuplicate(t *testing.T) {
	policy := DefaultRiskPolicy()

	t.Run("default fuzzy with single edit and close time scores 70 high", func(t *testing.T) {
		// 7-char string, distance 1 -> 6/7 = 85.71% (< 90%).
		a, err := AssessNearDuplicate(policy, FuzzyDuplicateCandidate{
			FirstTransactionID:         1,
			SecondTransactionID:        2,
			FirstNormalizedInvoiceRef:  "INV1001",
			SecondNormalizedInvoiceRef: "INV1007",
			EditDistance:               1,
			SimilarityPercent:          85.71,
			TimeDifference:             7 * 24 * time.Hour,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a.FinalScore != 70 || a.Severity != SeverityHigh {
			t.Fatalf("expected 70 high, got %+v", a)
		}
		if len(a.Factors) != 4 ||
			a.Factors[0].AwardedPoints != 50 ||
			a.Factors[1].AwardedPoints != 10 ||
			a.Factors[2].AwardedPoints != 0 ||
			a.Factors[3].AwardedPoints != 10 {
			t.Fatalf("unexpected fuzzy factors: %+v", a.Factors)
		}
	})

	t.Run("exact 90 percent similarity boundary uses unrounded integer math", func(t *testing.T) {
		// 10-char invoice, edit distance 1 -> exact 90.00% (awards +10 high similarity bonus).
		// Even if SimilarityPercent field were rounded/stale, exact math uses rune lengths and EditDistance.
		a10, err := AssessNearDuplicate(policy, FuzzyDuplicateCandidate{
			FirstTransactionID:         1,
			SecondTransactionID:        2,
			FirstNormalizedInvoiceRef:  "INV1000001",
			SecondNormalizedInvoiceRef: "INV1000002",
			EditDistance:               1,
			SimilarityPercent:          89.99, // intentionally stale rounded value
			TimeDifference:             8 * 24 * time.Hour,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a10.FinalScore != 70 || a10.Factors[2].AwardedPoints != 10 {
			t.Fatalf("expected 90%% exact match to award HIGH_SIMILARITY (70), got %+v", a10)
		}

		// 9-char invoice, edit distance 1 -> 8/9 = 88.888...% (< 90%).
		a9, err := AssessNearDuplicate(policy, FuzzyDuplicateCandidate{
			FirstTransactionID:         1,
			SecondTransactionID:        2,
			FirstNormalizedInvoiceRef:  "INV100001",
			SecondNormalizedInvoiceRef: "INV100002",
			EditDistance:               1,
			SimilarityPercent:          90.0, // intentionally wrong rounded value
			TimeDifference:             8 * 24 * time.Hour,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a9.FinalScore != 60 || a9.Factors[2].AwardedPoints != 0 {
			t.Fatalf("expected 8/9 not to award HIGH_SIMILARITY (60), got %+v", a9)
		}
	})

	t.Run("all bonuses yields 80 high and rejects invalid fuzzy inputs", func(t *testing.T) {
		a, err := AssessNearDuplicate(policy, FuzzyDuplicateCandidate{
			FirstTransactionID:         1,
			SecondTransactionID:        2,
			FirstNormalizedInvoiceRef:  "INV1000001",
			SecondNormalizedInvoiceRef: "INV1000002",
			EditDistance:               1,
			TimeDifference:             24 * time.Hour,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a.FinalScore != 80 || a.Severity != SeverityHigh {
			t.Fatalf("expected 80 high, got %+v", a)
		}

		if _, err := AssessNearDuplicate(policy, FuzzyDuplicateCandidate{
			FirstTransactionID:         1,
			SecondTransactionID:        2,
			FirstNormalizedInvoiceRef:  "INV1",
			SecondNormalizedInvoiceRef: "INV2",
			EditDistance:               1,
			TimeDifference:             time.Hour,
		}); !errors.Is(err, ErrInvalidRiskInput) {
			t.Fatalf("expected ErrInvalidRiskInput for short refs, got %v", err)
		}
	})
}

func TestAssessAnomalyCandidate(t *testing.T) {
	policy := DefaultRiskPolicy()

	t.Run("frequency base and high count bonus", func(t *testing.T) {
		base, err := AssessAnomalyCandidate(policy, AnomalyCandidate{
			RuleCode:      RuleHighPaymentFrequency,
			TransactionID: 10,
			PaymentCount:  3,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if base.FinalScore != 45 || base.Severity != SeverityMedium || base.Factors[1].AwardedPoints != 0 {
			t.Fatalf("unexpected frequency base assessment: %+v", base)
		}

		high, err := AssessAnomalyCandidate(policy, AnomalyCandidate{
			RuleCode:      RuleHighPaymentFrequency,
			TransactionID: 10,
			PaymentCount:  5,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if high.FinalScore != 60 || high.Severity != SeverityMedium || high.Factors[1].AwardedPoints != 15 {
			t.Fatalf("unexpected frequency high-count assessment: %+v", high)
		}
	})

	t.Run("amount base and high ratio bonus", func(t *testing.T) {
		base, err := AssessAnomalyCandidate(policy, AnomalyCandidate{
			RuleCode:               RuleUnusualPaymentAmount,
			TransactionID:          11,
			CurrentAmountMinor:     1200000,
			HistoricalMedianMinor:  400000, // 3x
			HistoricalPaymentCount: 5,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if base.FinalScore != 55 || base.Severity != SeverityMedium || base.Factors[1].AwardedPoints != 0 {
			t.Fatalf("unexpected amount base assessment: %+v", base)
		}

		high, err := AssessAnomalyCandidate(policy, AnomalyCandidate{
			RuleCode:               RuleUnusualPaymentAmount,
			TransactionID:          11,
			CurrentAmountMinor:     1200000,
			HistoricalMedianMinor:  240000, // 5x
			HistoricalPaymentCount: 5,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if high.FinalScore != 70 || high.Severity != SeverityHigh || high.Factors[1].AwardedPoints != 15 {
			t.Fatalf("unexpected amount high-ratio assessment: %+v", high)
		}
	})

	t.Run("custom weights, explicit zero weights, and invalid inputs", func(t *testing.T) {
		custom := RiskPolicy{
			PolicyVersion:           RiskPolicyVersionV1,
			FrequencyBase:           0,
			FrequencyHighCountBonus: 25,
			AmountBase:              80,
			AmountHighRatioBonus:    30,
		}
		freqZeroBase, err := AssessAnomalyCandidate(custom, AnomalyCandidate{
			RuleCode:      RuleHighPaymentFrequency,
			TransactionID: 1,
			PaymentCount:  3,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if freqZeroBase.FinalScore != 0 || freqZeroBase.Severity != SeverityLow {
			t.Fatalf("expected 0 low with zero weight, got %+v", freqZeroBase)
		}

		amtClamped, err := AssessAnomalyCandidate(custom, AnomalyCandidate{
			RuleCode:               RuleUnusualPaymentAmount,
			TransactionID:          2,
			CurrentAmountMinor:     1500000,
			HistoricalMedianMinor:  300000,
			HistoricalPaymentCount: 5,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if amtClamped.RawScore != 110 || amtClamped.FinalScore != 100 || !amtClamped.Clamped || amtClamped.Severity != SeverityCritical {
			t.Fatalf("expected clamped 100 critical, got %+v", amtClamped)
		}

		if _, err := AssessAnomalyCandidate(policy, AnomalyCandidate{
			RuleCode:      "UNKNOWN_RULE",
			TransactionID: 1,
		}); !errors.Is(err, ErrInvalidRiskInput) {
			t.Fatalf("expected ErrInvalidRiskInput for unknown rule, got %v", err)
		}

		if _, err := AssessAnomalyCandidate(policy, AnomalyCandidate{
			RuleCode:      RuleHighPaymentFrequency,
			TransactionID: 1,
			PaymentCount:  2,
		}); !errors.Is(err, ErrInvalidRiskInput) {
			t.Fatalf("expected ErrInvalidRiskInput for payment_count=2, got %v", err)
		}

		if _, err := AssessAnomalyCandidate(policy, AnomalyCandidate{
			RuleCode:               RuleUnusualPaymentAmount,
			TransactionID:          1,
			CurrentAmountMinor:     1000000,
			HistoricalMedianMinor:  500000, // 2x < 3x
			HistoricalPaymentCount: 5,
		}); !errors.Is(err, ErrInvalidRiskInput) {
			t.Fatalf("expected ErrInvalidRiskInput for ratio < 3x, got %v", err)
		}
	})

	t.Run("deterministic breakdown across repeated assessments", func(t *testing.T) {
		cand := FuzzyDuplicateCandidate{
			FirstTransactionID:         1,
			SecondTransactionID:        2,
			FirstNormalizedInvoiceRef:  "INV1000001",
			SecondNormalizedInvoiceRef: "INV1000002",
			EditDistance:               1,
			TimeDifference:             2 * time.Hour,
		}
		first, err := AssessNearDuplicate(policy, cand)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for i := 0; i < 20; i++ {
			got, err := AssessNearDuplicate(policy, cand)
			if err != nil {
				t.Fatalf("iter %d failed: %v", i, err)
			}
			if !reflect.DeepEqual(first, got) {
				t.Fatalf("iter %d non-deterministic assessment: %+v vs %+v", i, got, first)
			}
		}

		// Verify JSON serialization preserves risk_assessment alongside algorithm evidence.
		alert, err := BuildNearDuplicateAlertWithPolicy(cand, policy)
		if err != nil {
			t.Fatalf("BuildNearDuplicateAlertWithPolicy failed: %v", err)
		}
		var decoded NearDuplicateDetails
		if err := json.Unmarshal(alert.DetectionDetails, &decoded); err != nil {
			t.Fatalf("unmarshal details: %v", err)
		}
		if decoded.Algorithm != FuzzyMatchAlgorithmName || decoded.RiskAssessment == nil || decoded.RiskAssessment.FinalScore != 80 {
			t.Fatalf("expected preserved algorithm evidence + risk_assessment, got %+v", decoded)
		}
	})
}

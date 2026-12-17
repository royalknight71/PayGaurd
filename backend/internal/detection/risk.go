package detection

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

var (
	// ErrInvalidRiskPolicy is returned when a RiskPolicy contains empty version or out-of-range weights.
	ErrInvalidRiskPolicy = errors.New("invalid risk scoring policy")

	// ErrInvalidRiskInput is returned when risk assessment is invoked with missing, negative, or inconsistent evidence.
	ErrInvalidRiskInput = errors.New("invalid risk scoring input")
)

// DefaultRiskPolicy returns the immutable Day 5 default risk scoring policy (risk_policy_v1).
// These weights are educational heuristics for alert prioritization, not calibrated fraud probabilities.
func DefaultRiskPolicy() RiskPolicy {
	return RiskPolicy{
		PolicyVersion:            RiskPolicyVersionV1,
		ExactBase:                80,
		ExactCloseTimeBonus:      10,
		FuzzyBase:                50,
		FuzzySingleEditBonus:     10,
		FuzzyHighSimilarityBonus: 10,
		FuzzyCloseTimeBonus:      10,
		FrequencyBase:            45,
		FrequencyHighCountBonus:  15,
		AmountBase:               55,
		AmountHighRatioBonus:     15,
	}
}

// Validate checks that policy version is non-empty and all configured integer weights are within [0, 100].
func (p RiskPolicy) Validate() error {
	if p.PolicyVersion == "" {
		return fmt.Errorf("%w: policy version must be non-empty", ErrInvalidRiskPolicy)
	}
	weights := []struct {
		name string
		val  int
	}{
		{"ExactBase", p.ExactBase},
		{"ExactCloseTimeBonus", p.ExactCloseTimeBonus},
		{"FuzzyBase", p.FuzzyBase},
		{"FuzzySingleEditBonus", p.FuzzySingleEditBonus},
		{"FuzzyHighSimilarityBonus", p.FuzzyHighSimilarityBonus},
		{"FuzzyCloseTimeBonus", p.FuzzyCloseTimeBonus},
		{"FrequencyBase", p.FrequencyBase},
		{"FrequencyHighCountBonus", p.FrequencyHighCountBonus},
		{"AmountBase", p.AmountBase},
		{"AmountHighRatioBonus", p.AmountHighRatioBonus},
	}
	for _, w := range weights {
		if w.val < 0 || w.val > 100 {
			return fmt.Errorf("%w: %s must be between 0 and 100 (got %d)", ErrInvalidRiskPolicy, w.name, w.val)
		}
	}
	return nil
}

// ClassifySeverity maps a bounded 0..100 risk score into one of the four PostgreSQL-supported severity tiers.
func ClassifySeverity(score int16) (string, error) {
	if score < 0 || score > 100 {
		return "", fmt.Errorf("%w: risk score %d must be between 0 and 100", ErrInvalidRiskInput, score)
	}
	switch {
	case score <= 39:
		return SeverityLow, nil
	case score <= 69:
		return SeverityMedium, nil
	case score <= 89:
		return SeverityHigh, nil
	default:
		return SeverityCritical, nil
	}
}

func finalizeRiskAssessment(policy RiskPolicy, factors []RiskFactor) (RiskAssessment, error) {
	rawScore := 0
	for _, f := range factors {
		rawScore += f.AwardedPoints
	}
	clamped := false
	finalInt := rawScore
	if finalInt > 100 {
		finalInt = 100
		clamped = true
	}
	if finalInt < 0 {
		finalInt = 0
		clamped = true
	}
	finalScore := int16(finalInt)
	severity, err := ClassifySeverity(finalScore)
	if err != nil {
		return RiskAssessment{}, err
	}
	return RiskAssessment{
		PolicyVersion: policy.PolicyVersion,
		Factors:       factors,
		RawScore:      rawScore,
		FinalScore:    finalScore,
		Clamped:       clamped,
		Severity:      severity,
	}, nil
}

func awardedIf(condition bool, weight int) int {
	if condition {
		return weight
	}
	return 0
}

// AssessExactDuplicate computes the explainable risk score and severity for an exact duplicate pair.
func AssessExactDuplicate(policy RiskPolicy, candidate DuplicateCandidate) (RiskAssessment, error) {
	if err := policy.Validate(); err != nil {
		return RiskAssessment{}, err
	}
	if candidate.FirstTransactionID <= 0 || candidate.SecondTransactionID <= 0 || candidate.FirstTransactionID == candidate.SecondTransactionID {
		return RiskAssessment{}, fmt.Errorf("%w: duplicate pair must have distinct positive transaction IDs", ErrInvalidRiskInput)
	}
	if candidate.TimeDifference < 0 {
		return RiskAssessment{}, fmt.Errorf("%w: time difference must be non-negative", ErrInvalidRiskInput)
	}

	closeTime := candidate.TimeDifference <= ExactCloseTimeWindow
	factors := []RiskFactor{
		{
			Code:             "EXACT_BASE",
			Description:      "Exact match on vendor, normalized invoice reference, currency, and amount",
			ConfiguredWeight: policy.ExactBase,
			AwardedPoints:    policy.ExactBase,
		},
		{
			Code:             "CLOSE_PAYMENT_TIME",
			Description:      "Payments occurred within 24 hours",
			ConfiguredWeight: policy.ExactCloseTimeBonus,
			AwardedPoints:    awardedIf(closeTime, policy.ExactCloseTimeBonus),
		},
	}

	return finalizeRiskAssessment(policy, factors)
}

// AssessNearDuplicate computes the explainable risk score and severity for a fuzzy near-duplicate pair,
// using exact integer similarity evaluation rather than rounded display percentages.
func AssessNearDuplicate(policy RiskPolicy, candidate FuzzyDuplicateCandidate) (RiskAssessment, error) {
	if err := policy.Validate(); err != nil {
		return RiskAssessment{}, err
	}
	if candidate.FirstTransactionID <= 0 || candidate.SecondTransactionID <= 0 || candidate.FirstTransactionID == candidate.SecondTransactionID {
		return RiskAssessment{}, fmt.Errorf("%w: near-duplicate pair must have distinct positive transaction IDs", ErrInvalidRiskInput)
	}
	lenA := utf8.RuneCountInString(candidate.FirstNormalizedInvoiceRef)
	lenB := utf8.RuneCountInString(candidate.SecondNormalizedInvoiceRef)
	if lenA < MinFuzzyInvoiceLength || lenB < MinFuzzyInvoiceLength {
		return RiskAssessment{}, fmt.Errorf("%w: normalized invoice references must be at least %d code points", ErrInvalidRiskInput, MinFuzzyInvoiceLength)
	}
	maxLen := max(lenA, lenB)
	if candidate.EditDistance < 1 || candidate.EditDistance > MaxFuzzyEditDistance {
		return RiskAssessment{}, fmt.Errorf("%w: edit distance %d out of supported bounds [1, %d]", ErrInvalidRiskInput, candidate.EditDistance, MaxFuzzyEditDistance)
	}
	if !MeetsSimilarityThreshold(candidate.EditDistance, maxLen, MinFuzzySimilarityPercent) {
		return RiskAssessment{}, fmt.Errorf("%w: pair does not meet minimum %d%% similarity threshold", ErrInvalidRiskInput, MinFuzzySimilarityPercent)
	}
	if candidate.TimeDifference < 0 || candidate.TimeDifference > FuzzyTimeWindow {
		return RiskAssessment{}, fmt.Errorf("%w: time difference must be within [0, %d days]", ErrInvalidRiskInput, MaxFuzzyTimeWindowDays)
	}

	singleEdit := candidate.EditDistance == 1
	highSimilarity := MeetsSimilarityThreshold(candidate.EditDistance, maxLen, FuzzyHighSimilarityThresholdPercent)
	closeTime := candidate.TimeDifference <= FuzzyCloseTimeWindow

	factors := []RiskFactor{
		{
			Code:             "FUZZY_BASE",
			Description:      "Near-duplicate invoice reference with matching vendor, currency, and amount",
			ConfiguredWeight: policy.FuzzyBase,
			AwardedPoints:    policy.FuzzyBase,
		},
		{
			Code:             "SINGLE_EDIT",
			Description:      "Invoice edit distance equals one",
			ConfiguredWeight: policy.FuzzySingleEditBonus,
			AwardedPoints:    awardedIf(singleEdit, policy.FuzzySingleEditBonus),
		},
		{
			Code:             "HIGH_SIMILARITY",
			Description:      "Exact normalized invoice similarity is at least 90%",
			ConfiguredWeight: policy.FuzzyHighSimilarityBonus,
			AwardedPoints:    awardedIf(highSimilarity, policy.FuzzyHighSimilarityBonus),
		},
		{
			Code:             "CLOSE_PAYMENT_TIME",
			Description:      "Payments occurred within seven days",
			ConfiguredWeight: policy.FuzzyCloseTimeBonus,
			AwardedPoints:    awardedIf(closeTime, policy.FuzzyCloseTimeBonus),
		},
	}

	return finalizeRiskAssessment(policy, factors)
}

// AssessAnomalyCandidate dispatches centralized risk scoring for supported Day 5 rule_anomaly candidates.
func AssessAnomalyCandidate(policy RiskPolicy, candidate AnomalyCandidate) (RiskAssessment, error) {
	if err := policy.Validate(); err != nil {
		return RiskAssessment{}, err
	}
	if candidate.TransactionID <= 0 {
		return RiskAssessment{}, fmt.Errorf("%w: transaction ID must be positive", ErrInvalidRiskInput)
	}

	switch candidate.RuleCode {
	case RuleHighPaymentFrequency:
		if candidate.PaymentCount < MinFrequencyPaymentCount {
			return RiskAssessment{}, fmt.Errorf("%w: payment count %d is below minimum %d", ErrInvalidRiskInput, candidate.PaymentCount, MinFrequencyPaymentCount)
		}
		highCount := candidate.PaymentCount >= HighFrequencyBonusCount
		factors := []RiskFactor{
			{
				Code:             "FREQUENCY_BASE",
				Description:      "Three or more distinct payments to the same vendor within a rolling 24-hour window",
				ConfiguredWeight: policy.FrequencyBase,
				AwardedPoints:    policy.FrequencyBase,
			},
			{
				Code:             "HIGH_PAYMENT_COUNT",
				Description:      "Five or more distinct payments occurred within the qualifying 24-hour window",
				ConfiguredWeight: policy.FrequencyHighCountBonus,
				AwardedPoints:    awardedIf(highCount, policy.FrequencyHighCountBonus),
			},
		}
		return finalizeRiskAssessment(policy, factors)

	case RuleUnusualPaymentAmount:
		if candidate.HistoricalPaymentCount < MinAmountHistoryObservations ||
			candidate.HistoricalMedianMinor <= 0 ||
			candidate.CurrentAmountMinor < MinUnusualAmountMinor {
			return RiskAssessment{}, fmt.Errorf("%w: insufficient or invalid amount anomaly evidence", ErrInvalidRiskInput)
		}
		quotient := candidate.CurrentAmountMinor / candidate.HistoricalMedianMinor
		if quotient < MinUnusualAmountMultiplier {
			return RiskAssessment{}, fmt.Errorf("%w: amount multiplier %d is below minimum %d", ErrInvalidRiskInput, quotient, MinUnusualAmountMultiplier)
		}
		highRatio := quotient >= HighUnusualAmountMultiplier
		factors := []RiskFactor{
			{
				Code:             "AMOUNT_BASE",
				Description:      "Payment amount is at least 3x the vendor's recent historical median",
				ConfiguredWeight: policy.AmountBase,
				AwardedPoints:    policy.AmountBase,
			},
			{
				Code:             "HIGH_AMOUNT_RATIO",
				Description:      "Payment amount is at least 5x the vendor's recent historical median",
				ConfiguredWeight: policy.AmountHighRatioBonus,
				AwardedPoints:    awardedIf(highRatio, policy.AmountHighRatioBonus),
			},
		}
		return finalizeRiskAssessment(policy, factors)

	default:
		return RiskAssessment{}, fmt.Errorf("%w: unsupported anomaly rule code %q", ErrInvalidRiskInput, candidate.RuleCode)
	}
}

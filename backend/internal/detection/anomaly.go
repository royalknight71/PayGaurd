package detection

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
)

// ErrInvalidTransactionAmount is returned when a transaction snapshot has a non-positive amount.
var ErrInvalidTransactionAmount = errors.New("transaction snapshot amount_minor must be positive")

func defaultAnomalyLimits() AnomalyLimits {
	return AnomalyLimits{
		MaxTransactions: MaxTransactionsPerRun,
		MaxCandidates:   MaxAnomalyCandidatesPerRun,
	}
}

func normalizeAnomalyLimits(limits AnomalyLimits) AnomalyLimits {
	defaults := defaultAnomalyLimits()
	if limits.MaxTransactions <= 0 {
		limits.MaxTransactions = defaults.MaxTransactions
	}
	if limits.MaxCandidates <= 0 {
		limits.MaxCandidates = defaults.MaxCandidates
	}
	return limits
}

// DetectAnomalies evaluates Rule 1 (HIGH_PAYMENT_FREQUENCY) and Rule 2 (UNUSUAL_PAYMENT_AMOUNT)
// over committed transactions grouped by (VendorID, Currency) using default bounded workload limits.
func DetectAnomalies(ctx context.Context, transactions []TransactionSnapshot) (AnomalyDetectionAnalysis, error) {
	return DetectAnomaliesWithLimits(ctx, transactions, defaultAnomalyLimits())
}

// DetectAnomaliesWithLimits executes deterministic, bounded rule-based anomaly detection.
func DetectAnomaliesWithLimits(ctx context.Context, transactions []TransactionSnapshot, limits AnomalyLimits) (AnomalyDetectionAnalysis, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return AnomalyDetectionAnalysis{}, err
	}

	limits = normalizeAnomalyLimits(limits)
	if len(transactions) > limits.MaxTransactions {
		return AnomalyDetectionAnalysis{}, newTransactionLimitError(limits.MaxTransactions)
	}

	seenIDs := make(map[int64]struct{}, len(transactions))
	groups := make(map[VendorHistoryKey][]TransactionSnapshot)
	scannedCount := 0

	for _, txn := range transactions {
		if txn.ID <= 0 {
			return AnomalyDetectionAnalysis{}, ErrInvalidTransactionID
		}
		if txn.AmountMinor <= 0 {
			return AnomalyDetectionAnalysis{}, ErrInvalidTransactionAmount
		}
		// Defensively deduplicate repeated snapshots of the same internal transaction ID.
		if _, duplicateRow := seenIDs[txn.ID]; duplicateRow {
			continue
		}
		seenIDs[txn.ID] = struct{}{}
		scannedCount++

		key := VendorHistoryKey{
			VendorID: txn.VendorID,
			Currency: txn.Currency,
		}
		groups[key] = append(groups[key], txn)
	}

	if len(groups) == 0 {
		return AnomalyDetectionAnalysis{
			TransactionsScanned: 0,
			VendorGroups:        0,
			RulesEvaluated:      AnomalyRulesEvaluated,
			Candidates:          []AnomalyCandidate{},
		}, nil
	}

	type vendorBucket struct {
		key   VendorHistoryKey
		items []TransactionSnapshot
	}

	buckets := make([]vendorBucket, 0, len(groups))
	for key, items := range groups {
		buckets = append(buckets, vendorBucket{key: key, items: items})
	}
	slices.SortFunc(buckets, func(a, b vendorBucket) int {
		if c := cmp.Compare(a.key.VendorID, b.key.VendorID); c != 0 {
			return c
		}
		return cmp.Compare(a.key.Currency, b.key.Currency)
	})

	candidates := make([]AnomalyCandidate, 0)
	freqCountTotal := 0
	amountCountTotal := 0
	amountsBuf := make([]int64, 0, MaxAmountHistoryObservations)

	for _, bucket := range buckets {
		if err := ctx.Err(); err != nil {
			return AnomalyDetectionAnalysis{}, err
		}

		group := bucket.items
		// Deterministic chronological ordering; identical timestamps break ties by internal ID ascending.
		slices.SortFunc(group, func(a, b TransactionSnapshot) int {
			if c := a.TransactionTimestamp.Compare(b.TransactionTimestamp); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})

		freqLeft := 0
		lookbackLeft := 0

		for right := 0; right < len(group); right++ {
			if err := ctx.Err(); err != nil {
				return AnomalyDetectionAnalysis{}, err
			}

			current := group[right]

			// Rule 1: High Payment Frequency (inclusive rolling 24-hour sliding window).
			freqCutoff := current.TransactionTimestamp.Add(-FrequencyWindow)
			for freqLeft < right && group[freqLeft].TransactionTimestamp.Before(freqCutoff) {
				freqLeft++
			}
			freqCount := right - freqLeft + 1
			if freqCount >= MinFrequencyPaymentCount {
				if len(candidates) >= limits.MaxCandidates {
					return AnomalyDetectionAnalysis{}, newAnomalyLimitError(limits.MaxCandidates)
				}
				freqCountTotal++
				candidates = append(candidates, AnomalyCandidate{
					RuleCode:                    RuleHighPaymentFrequency,
					TransactionID:               current.ID,
					ExternalTransactionID:       current.ExternalTransactionID,
					VendorID:                    bucket.key.VendorID,
					Currency:                    bucket.key.Currency,
					WindowHours:                 FrequencyWindowHours,
					PaymentCount:                freqCount,
					MinimumPaymentCount:         MinFrequencyPaymentCount,
					WindowStart:                 freqCutoff.UTC(),
					WindowEnd:                   current.TransactionTimestamp.UTC(),
					EarliestQualifyingTimestamp: group[freqLeft].TransactionTimestamp.UTC(),
				})
			}

			// Rule 2: Unusual Payment Amount (inclusive 90-day lookback, 5..20 most recent preceding payments).
			lookbackCutoff := current.TransactionTimestamp.Add(-AmountLookbackWindow)
			for lookbackLeft < right && group[lookbackLeft].TransactionTimestamp.Before(lookbackCutoff) {
				lookbackLeft++
			}
			eligibleCount := right - lookbackLeft
			if current.AmountMinor >= MinUnusualAmountMinor && eligibleCount >= MinAmountHistoryObservations {
				obsCount := min(eligibleCount, MaxAmountHistoryObservations)
				startIdx := right - obsCount

				amountsBuf = amountsBuf[:0]
				for k := startIdx; k < right; k++ {
					amountsBuf = append(amountsBuf, group[k].AmountMinor)
				}
				slices.Sort(amountsBuf)

				// Lower median preserves exact int64 semantics for even observation counts.
				median := amountsBuf[(len(amountsBuf)-1)/2]
				if median > 0 {
					quotient := current.AmountMinor / median
					if quotient >= MinUnusualAmountMultiplier {
						if len(candidates) >= limits.MaxCandidates {
							return AnomalyDetectionAnalysis{}, newAnomalyLimitError(limits.MaxCandidates)
						}
						amountCountTotal++
						displayRatio := math.Round((float64(current.AmountMinor)/float64(median))*100.0) / 100.0
						candidates = append(candidates, AnomalyCandidate{
							RuleCode:                  RuleUnusualPaymentAmount,
							TransactionID:             current.ID,
							ExternalTransactionID:     current.ExternalTransactionID,
							VendorID:                  bucket.key.VendorID,
							Currency:                  bucket.key.Currency,
							CurrentAmountMinor:        current.AmountMinor,
							HistoricalMedianMinor:     median,
							HistoricalPaymentCount:    obsCount,
							MinimumHistoricalPayments: MinAmountHistoryObservations,
							MaximumHistoricalPayments: MaxAmountHistoryObservations,
							LookbackDays:              AmountLookbackDays,
							AmountMultiplier:          quotient,
							DisplayAmountRatio:        displayRatio,
							MinimumAmountMultiplier:   MinUnusualAmountMultiplier,
							MinimumAmountMinor:        MinUnusualAmountMinor,
						})
					}
				}
			}
		}
	}

	// Deterministic insert order by transaction ID and rule code ascending.
	slices.SortFunc(candidates, func(a, b AnomalyCandidate) int {
		if c := cmp.Compare(a.TransactionID, b.TransactionID); c != 0 {
			return c
		}
		return cmp.Compare(a.RuleCode, b.RuleCode)
	})

	return AnomalyDetectionAnalysis{
		TransactionsScanned:            scannedCount,
		VendorGroups:                   len(buckets),
		RulesEvaluated:                 AnomalyRulesEvaluated,
		HighPaymentFrequencyCandidates: freqCountTotal,
		UnusualPaymentAmountCandidates: amountCountTotal,
		AnomalyCandidates:              len(candidates),
		Candidates:                     candidates,
	}, nil
}

// BuildAnomalyAlert constructs an explainable pending rule_anomaly alert payload using the default risk policy.
func BuildAnomalyAlert(candidate AnomalyCandidate) (AlertToPersist, error) {
	return BuildAnomalyAlertWithPolicy(candidate, DefaultRiskPolicy())
}

// BuildAnomalyAlertWithPolicy constructs an explainable pending rule_anomaly alert payload
// using the supplied RiskPolicy for deterministic risk scoring and severity classification.
func BuildAnomalyAlertWithPolicy(candidate AnomalyCandidate, policy RiskPolicy) (AlertToPersist, error) {
	if candidate.TransactionID <= 0 {
		return AlertToPersist{}, ErrInvalidTransactionID
	}

	assessment, err := AssessAnomalyCandidate(policy, candidate)
	if err != nil {
		return AlertToPersist{}, err
	}

	var (
		reason      string
		detailsJSON []byte
	)

	switch candidate.RuleCode {
	case RuleHighPaymentFrequency:
		reason = HighPaymentFrequencyAlertReason
		details := HighPaymentFrequencyDetails{
			Algorithm:                   AnomalyFrequencyAlgorithmName,
			RuleCode:                    RuleHighPaymentFrequency,
			VendorID:                    candidate.VendorID,
			Currency:                    candidate.Currency,
			WindowHours:                 candidate.WindowHours,
			PaymentCount:                candidate.PaymentCount,
			MinimumPaymentCount:         candidate.MinimumPaymentCount,
			WindowStart:                 candidate.WindowStart.UTC(),
			WindowEnd:                   candidate.WindowEnd.UTC(),
			EarliestQualifyingTimestamp: candidate.EarliestQualifyingTimestamp.UTC(),
			RiskAssessment:              &assessment,
		}
		detailsJSON, err = json.Marshal(details)
		if err != nil {
			return AlertToPersist{}, err
		}

	case RuleUnusualPaymentAmount:
		reason = UnusualPaymentAmountAlertReason
		details := UnusualPaymentAmountDetails{
			Algorithm:                 AnomalyAmountAlgorithmName,
			RuleCode:                  RuleUnusualPaymentAmount,
			VendorID:                  candidate.VendorID,
			Currency:                  candidate.Currency,
			CurrentAmountMinor:        candidate.CurrentAmountMinor,
			HistoricalMedianMinor:     candidate.HistoricalMedianMinor,
			HistoricalPaymentCount:    candidate.HistoricalPaymentCount,
			MinimumHistoricalPayments: candidate.MinimumHistoricalPayments,
			MaximumHistoricalPayments: candidate.MaximumHistoricalPayments,
			LookbackDays:              candidate.LookbackDays,
			AmountMultiplier:          candidate.AmountMultiplier,
			DisplayAmountRatio:        candidate.DisplayAmountRatio,
			MinimumAmountMultiplier:   candidate.MinimumAmountMultiplier,
			MinimumAmountMinor:        candidate.MinimumAmountMinor,
			MedianPolicy:              MedianPolicyLower,
			RiskAssessment:            &assessment,
		}
		detailsJSON, err = json.Marshal(details)
		if err != nil {
			return AlertToPersist{}, err
		}

	default:
		return AlertToPersist{}, fmt.Errorf("%w: unsupported rule code %q", ErrInvalidRiskInput, candidate.RuleCode)
	}

	return AlertToPersist{
		TransactionID:        candidate.TransactionID,
		RelatedTransactionID: 0,
		AlertType:            AlertTypeRuleAnomaly,
		RuleCode:             candidate.RuleCode,
		RiskScore:            assessment.FinalScore,
		Severity:             assessment.Severity,
		Status:               AlertStatusPending,
		Reason:               reason,
		DetectionDetails:     detailsJSON,
	}, nil
}

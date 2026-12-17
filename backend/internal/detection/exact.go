package detection

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"time"
)

// ErrInvalidTransactionID is returned when a transaction snapshot has a non-positive internal ID.
var ErrInvalidTransactionID = errors.New("transaction snapshot id must be positive")

// DetectExactDuplicates groups persisted transactions by composite DuplicateKey using a Go map,
// filters groups with at least two distinct transactions, enforces safety limits, and emits
// deterministically ordered unordered duplicate candidate pairs.
func DetectExactDuplicates(transactions []TransactionSnapshot) (ExactDetectionAnalysis, error) {
	return DetectExactDuplicatesWithLimits(transactions, MaxTransactionsPerRun, MaxCandidatePairsPerRun)
}

// DetectExactDuplicatesWithLimits executes exact duplicate detection against explicit transaction and pair limits.
func DetectExactDuplicatesWithLimits(transactions []TransactionSnapshot, maxTransactions, maxPairs int) (ExactDetectionAnalysis, error) {
	if maxTransactions <= 0 {
		maxTransactions = MaxTransactionsPerRun
	}
	if maxPairs <= 0 {
		maxPairs = MaxCandidatePairsPerRun
	}
	if len(transactions) > maxTransactions {
		return ExactDetectionAnalysis{}, newTransactionLimitError(maxTransactions)
	}

	seenIDs := make(map[int64]struct{}, len(transactions))
	groups := make(map[DuplicateKey][]TransactionSnapshot)
	scannedCount := 0

	for _, txn := range transactions {
		if txn.ID <= 0 {
			return ExactDetectionAnalysis{}, ErrInvalidTransactionID
		}
		// Defensively skip repeated copies of the same internal transaction ID so self-pairs
		// and duplicate candidate pairs cannot be emitted even on unvalidated caller inputs.
		if _, duplicateRow := seenIDs[txn.ID]; duplicateRow {
			continue
		}
		seenIDs[txn.ID] = struct{}{}
		scannedCount++

		key := DuplicateKey{
			VendorID:                   txn.VendorID,
			NormalizedInvoiceReference: txn.NormalizedInvoiceReference,
			Currency:                   txn.Currency,
			AmountMinor:                txn.AmountMinor,
		}
		groups[key] = append(groups[key], txn)
	}

	// First pass over multi-transaction groups: count total unordered pairs safely before allocating.
	duplicateGroups := 0
	totalPairs := 0
	matchingGroups := make([][]TransactionSnapshot, 0)

	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		pairCount, ok := CountGroupPairs(len(group))
		if !ok || pairCount > maxPairs-totalPairs {
			return ExactDetectionAnalysis{}, newPairLimitError(maxPairs)
		}
		duplicateGroups++
		totalPairs += pairCount
		matchingGroups = append(matchingGroups, group)
	}

	if totalPairs == 0 {
		return ExactDetectionAnalysis{
			TransactionsScanned: scannedCount,
			DuplicateGroups:     0,
			CandidatePairs:      0,
			Candidates:          []DuplicateCandidate{},
		}, nil
	}

	candidates := make([]DuplicateCandidate, 0, totalPairs)
	for _, group := range matchingGroups {
		// Sort within each group by internal ID ascending so canonical pair generation is deterministic.
		slices.SortFunc(group, func(a, b TransactionSnapshot) int {
			return cmp.Compare(a.ID, b.ID)
		})

		for i := 0; i < len(group); i++ {
			for j := i + 1; j < len(group); j++ {
				a := group[i]
				b := group[j]
				if a.ID == b.ID {
					continue
				}

				first, second := a, b
				if b.ID < a.ID {
					first, second = b, a
				}
				var timeDiff time.Duration
				if second.TransactionTimestamp.Before(first.TransactionTimestamp) {
					timeDiff = first.TransactionTimestamp.Sub(second.TransactionTimestamp)
				} else {
					timeDiff = second.TransactionTimestamp.Sub(first.TransactionTimestamp)
				}

				candidates = append(candidates, DuplicateCandidate{
					FirstTransactionID:          first.ID,
					SecondTransactionID:         second.ID,
					FirstExternalTransactionID:  first.ExternalTransactionID,
					SecondExternalTransactionID: second.ExternalTransactionID,
					Key: DuplicateKey{
						VendorID:                   first.VendorID,
						NormalizedInvoiceReference: first.NormalizedInvoiceReference,
						Currency:                   first.Currency,
						AmountMinor:                first.AmountMinor,
					},
					TimeDifference: timeDiff,
				})
			}
		}
	}

	// Sort all candidate pairs globally by canonical (FirstTransactionID, SecondTransactionID) so
	// output order and PostgreSQL lock acquisition order are independent of Go map iteration order.
	slices.SortFunc(candidates, func(a, b DuplicateCandidate) int {
		if c := cmp.Compare(a.FirstTransactionID, b.FirstTransactionID); c != 0 {
			return c
		}
		return cmp.Compare(a.SecondTransactionID, b.SecondTransactionID)
	})

	return ExactDetectionAnalysis{
		TransactionsScanned: scannedCount,
		DuplicateGroups:     duplicateGroups,
		CandidatePairs:      len(candidates),
		Candidates:          candidates,
	}, nil
}

// CountGroupPairs computes k*(k-1)/2 using overflow-safe integer arithmetic.
// Returns (0, true) when groupSize < 2, and (0, false) if the product would overflow int.
func CountGroupPairs(groupSize int) (int, bool) {
	if groupSize < 2 {
		return 0, true
	}

	var half, factor int
	if groupSize%2 == 0 {
		half = groupSize / 2
		factor = groupSize - 1
	} else {
		half = (groupSize - 1) / 2
		factor = groupSize
	}

	if half > math.MaxInt/factor {
		return 0, false
	}
	return half * factor, true
}

// BuildExactDuplicateAlert constructs an explainable pending exact_duplicate alert payload
// using the default Day 5 risk scoring policy.
func BuildExactDuplicateAlert(candidate DuplicateCandidate) (AlertToPersist, error) {
	return BuildExactDuplicateAlertWithPolicy(candidate, DefaultRiskPolicy())
}

// BuildExactDuplicateAlertWithPolicy constructs an explainable pending exact_duplicate alert payload
// using the supplied RiskPolicy for deterministic risk scoring and severity classification.
func BuildExactDuplicateAlertWithPolicy(candidate DuplicateCandidate, policy RiskPolicy) (AlertToPersist, error) {
	firstID := min(candidate.FirstTransactionID, candidate.SecondTransactionID)
	secondID := max(candidate.FirstTransactionID, candidate.SecondTransactionID)
	if firstID <= 0 || secondID <= 0 || firstID == secondID {
		return AlertToPersist{}, ErrInvalidTransactionID
	}

	normalized := candidate
	normalized.FirstTransactionID = firstID
	normalized.SecondTransactionID = secondID

	assessment, err := AssessExactDuplicate(policy, normalized)
	if err != nil {
		return AlertToPersist{}, err
	}

	details := ExactDuplicateDetails{
		MatchedFields: []string{
			"vendor_id",
			"normalized_invoice_reference",
			"currency",
			"amount_minor",
		},
		VendorID:                   candidate.Key.VendorID,
		NormalizedInvoiceReference: candidate.Key.NormalizedInvoiceReference,
		Currency:                   candidate.Key.Currency,
		AmountMinor:                candidate.Key.AmountMinor,
		TimeDifferenceSeconds:      int64(normalized.TimeDifference / time.Second),
		Algorithm:                  ExactMatchAlgorithmName,
		RiskAssessment:             &assessment,
	}
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return AlertToPersist{}, err
	}

	return AlertToPersist{
		TransactionID:        firstID,
		RelatedTransactionID: secondID,
		AlertType:            AlertTypeExactDuplicate,
		RiskScore:            assessment.FinalScore,
		Severity:             assessment.Severity,
		Status:               AlertStatusPending,
		Reason:               ExactDuplicateAlertReason,
		DetectionDetails:     detailsJSON,
	}, nil
}

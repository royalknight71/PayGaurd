package detection

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"
	"unicode/utf8"
)

func defaultFuzzyLimits() FuzzyLimits {
	return FuzzyLimits{
		MaxTransactions: MaxTransactionsPerRun,
		MaxComparisons:  MaxFuzzyComparisonsPerRun,
		MaxDPCells:      MaxFuzzyDPCellsPerRun,
		MaxPairs:        MaxCandidatePairsPerRun,
	}
}

func normalizeFuzzyLimits(limits FuzzyLimits) FuzzyLimits {
	defaults := defaultFuzzyLimits()
	if limits.MaxTransactions <= 0 {
		limits.MaxTransactions = defaults.MaxTransactions
	}
	if limits.MaxComparisons <= 0 {
		limits.MaxComparisons = defaults.MaxComparisons
	}
	if limits.MaxDPCells <= 0 {
		limits.MaxDPCells = defaults.MaxDPCells
	}
	if limits.MaxPairs <= 0 {
		limits.MaxPairs = defaults.MaxPairs
	}
	return limits
}

// DetectFuzzyDuplicates groups financially comparable transactions, filters pairs within the 30-day
// elapsed timestamp window, excludes exact normalized invoice matches, applies safe length pre-filters,
// and identifies bounded Levenshtein near-duplicate candidates.
func DetectFuzzyDuplicates(ctx context.Context, transactions []TransactionSnapshot) (FuzzyDetectionAnalysis, error) {
	return DetectFuzzyDuplicatesWithLimits(ctx, transactions, defaultFuzzyLimits())
}

// DetectFuzzyDuplicatesWithLimits executes fuzzy duplicate detection against explicit workload budgets.
func DetectFuzzyDuplicatesWithLimits(ctx context.Context, transactions []TransactionSnapshot, limits FuzzyLimits) (FuzzyDetectionAnalysis, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return FuzzyDetectionAnalysis{}, err
	}

	limits = normalizeFuzzyLimits(limits)
	if len(transactions) > limits.MaxTransactions {
		return FuzzyDetectionAnalysis{}, newTransactionLimitError(limits.MaxTransactions)
	}

	seenIDs := make(map[int64]struct{}, len(transactions))
	groups := make(map[FuzzyGroupKey][]TransactionSnapshot)
	scannedCount := 0

	for _, txn := range transactions {
		if txn.ID <= 0 {
			return FuzzyDetectionAnalysis{}, ErrInvalidTransactionID
		}
		if _, duplicateRow := seenIDs[txn.ID]; duplicateRow {
			continue
		}
		seenIDs[txn.ID] = struct{}{}
		scannedCount++

		key := FuzzyGroupKey{
			VendorID:    txn.VendorID,
			Currency:    txn.Currency,
			AmountMinor: txn.AmountMinor,
		}
		groups[key] = append(groups[key], txn)
	}

	type groupedBucket struct {
		key   FuzzyGroupKey
		items []TransactionSnapshot
	}

	matchingGroups := make([]groupedBucket, 0)
	for key, group := range groups {
		if len(group) < 2 {
			continue
		}
		matchingGroups = append(matchingGroups, groupedBucket{key: key, items: group})
	}

	if len(matchingGroups) == 0 {
		return FuzzyDetectionAnalysis{
			TransactionsScanned: scannedCount,
			Candidates:          []FuzzyDuplicateCandidate{},
		}, nil
	}

	// Sort groups deterministically so comparison/computation budget errors and counts do not depend on map iteration order.
	slices.SortFunc(matchingGroups, func(a, b groupedBucket) int {
		if c := cmp.Compare(a.key.VendorID, b.key.VendorID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.key.Currency, b.key.Currency); c != 0 {
			return c
		}
		return cmp.Compare(a.key.AmountMinor, b.key.AmountMinor)
	})

	candidates := make([]FuzzyDuplicateCandidate, 0)
	pairsExamined := 0
	exactMatchesSkipped := 0
	similarityComparisons := 0
	var totalDPCells int64
	var prevDP, currDP []int

	for _, bucket := range matchingGroups {
		if err := ctx.Err(); err != nil {
			return FuzzyDetectionAnalysis{}, err
		}

		group := bucket.items
		slices.SortFunc(group, func(a, b TransactionSnapshot) int {
			if c := a.TransactionTimestamp.Compare(b.TransactionTimestamp); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})

		runeLengths := make([]int, len(group))
		var runeSlices [][]rune
		for idx, item := range group {
			runeLengths[idx] = utf8.RuneCountInString(item.NormalizedInvoiceReference)
		}

		for i := 0; i < len(group); i++ {
			if err := ctx.Err(); err != nil {
				return FuzzyDetectionAnalysis{}, err
			}

			a := group[i]
			lenA := runeLengths[i]
			windowEnd := a.TransactionTimestamp.Add(FuzzyTimeWindow)

			for j := i + 1; j < len(group); j++ {
				if err := ctx.Err(); err != nil {
					return FuzzyDetectionAnalysis{}, err
				}

				b := group[j]
				// Group is sorted by timestamp ascending; once b exceeds a + 30 days, all later entries do too.
				if b.TransactionTimestamp.After(windowEnd) {
					break
				}
				if a.ID == b.ID || (a.ExternalTransactionID != "" && a.ExternalTransactionID == b.ExternalTransactionID) {
					continue
				}

				pairsExamined++
				if pairsExamined > limits.MaxComparisons {
					return FuzzyDetectionAnalysis{}, newFuzzyComparisonLimitError(limits.MaxComparisons)
				}

				// Exclude exact matches regardless of whether Day 3 exact_duplicate alerts have already been persisted.
				if a.NormalizedInvoiceReference == b.NormalizedInvoiceReference {
					exactMatchesSkipped++
					continue
				}

				lenB := runeLengths[j]
				if lenA < MinFuzzyInvoiceLength || lenB < MinFuzzyInvoiceLength {
					continue
				}

				lenDiff := lenA - lenB
				if lenDiff < 0 {
					lenDiff = -lenDiff
				}
				if lenDiff > MaxFuzzyEditDistance {
					continue
				}

				maxLen := max(lenA, lenB)
				// Because Levenshtein distance >= |lenA - lenB|, pairs whose theoretical minimum distance
				// cannot satisfy the 80% threshold can be safely excluded without running DP.
				if !MeetsSimilarityThreshold(lenDiff, maxLen, MinFuzzySimilarityPercent) {
					continue
				}

				if lenA > 0 && int64(lenB) > (limits.MaxDPCells-totalDPCells)/int64(lenA) {
					return FuzzyDetectionAnalysis{}, newFuzzyComputationLimitError(limits.MaxDPCells)
				}
				totalDPCells += int64(lenA) * int64(lenB)
				similarityComparisons++

				var dist int
				if len(a.NormalizedInvoiceReference) == lenA && len(b.NormalizedInvoiceReference) == lenB {
					dist, prevDP, currDP = levenshteinDistanceBytesWithScratch(
						a.NormalizedInvoiceReference,
						b.NormalizedInvoiceReference,
						prevDP,
						currDP,
					)
				} else {
					if runeSlices == nil {
						runeSlices = make([][]rune, len(group))
					}
					if runeSlices[i] == nil {
						runeSlices[i] = []rune(a.NormalizedInvoiceReference)
					}
					if runeSlices[j] == nil {
						runeSlices[j] = []rune(b.NormalizedInvoiceReference)
					}
					dist, _, prevDP, currDP = levenshteinDistanceRunesWithScratch(runeSlices[i], runeSlices[j], prevDP, currDP)
				}
				if dist < 1 || dist > MaxFuzzyEditDistance {
					continue
				}
				if !MeetsSimilarityThreshold(dist, maxLen, MinFuzzySimilarityPercent) {
					continue
				}

				if len(candidates) >= limits.MaxPairs {
					return FuzzyDetectionAnalysis{}, newFuzzyPairLimitError(limits.MaxPairs)
				}

				first, second := a, b
				if b.ID < a.ID {
					first, second = b, a
				}
				timeDiff := b.TransactionTimestamp.Sub(a.TransactionTimestamp)

				candidates = append(candidates, FuzzyDuplicateCandidate{
					FirstTransactionID:          first.ID,
					SecondTransactionID:         second.ID,
					FirstExternalTransactionID:  first.ExternalTransactionID,
					SecondExternalTransactionID: second.ExternalTransactionID,
					FirstNormalizedInvoiceRef:   first.NormalizedInvoiceReference,
					SecondNormalizedInvoiceRef:  second.NormalizedInvoiceReference,
					Key:                         bucket.key,
					EditDistance:                dist,
					SimilarityPercent:           SimilarityPercent(dist, lenA, lenB),
					TimeDifference:              timeDiff,
				})
			}
		}
	}

	slices.SortFunc(candidates, func(a, b FuzzyDuplicateCandidate) int {
		if c := cmp.Compare(a.FirstTransactionID, b.FirstTransactionID); c != 0 {
			return c
		}
		return cmp.Compare(a.SecondTransactionID, b.SecondTransactionID)
	})

	return FuzzyDetectionAnalysis{
		TransactionsScanned:    scannedCount,
		CandidateGroups:        len(matchingGroups),
		CandidatePairsExamined: pairsExamined,
		ExactMatchesSkipped:    exactMatchesSkipped,
		SimilarityComparisons:  similarityComparisons,
		NearDuplicatePairs:     len(candidates),
		Candidates:             candidates,
	}, nil
}

// BuildNearDuplicateAlert constructs an explainable pending near_duplicate alert payload
// using the default Day 5 risk scoring policy.
func BuildNearDuplicateAlert(candidate FuzzyDuplicateCandidate) (AlertToPersist, error) {
	return BuildNearDuplicateAlertWithPolicy(candidate, DefaultRiskPolicy())
}

// BuildNearDuplicateAlertWithPolicy constructs an explainable pending near_duplicate alert payload
// with canonical ID ordering, aligned invoice evidence, and centralized risk scoring.
func BuildNearDuplicateAlertWithPolicy(candidate FuzzyDuplicateCandidate, policy RiskPolicy) (AlertToPersist, error) {
	firstID := candidate.FirstTransactionID
	secondID := candidate.SecondTransactionID
	invoiceA := candidate.FirstNormalizedInvoiceRef
	invoiceB := candidate.SecondNormalizedInvoiceRef

	if secondID < firstID {
		firstID, secondID = secondID, firstID
		invoiceA, invoiceB = invoiceB, invoiceA
	}
	if firstID <= 0 || secondID <= 0 || firstID == secondID {
		return AlertToPersist{}, ErrInvalidTransactionID
	}

	normalized := candidate
	normalized.FirstTransactionID = firstID
	normalized.SecondTransactionID = secondID
	normalized.FirstNormalizedInvoiceRef = invoiceA
	normalized.SecondNormalizedInvoiceRef = invoiceB

	assessment, err := AssessNearDuplicate(policy, normalized)
	if err != nil {
		return AlertToPersist{}, err
	}

	details := NearDuplicateDetails{
		Algorithm:                  FuzzyMatchAlgorithmName,
		VendorID:                   candidate.Key.VendorID,
		Currency:                   candidate.Key.Currency,
		AmountMinor:                candidate.Key.AmountMinor,
		NormalizedInvoiceRefA:      invoiceA,
		NormalizedInvoiceRefB:      invoiceB,
		EditDistance:               candidate.EditDistance,
		SimilarityPercent:          candidate.SimilarityPercent,
		SimilarityThresholdPercent: MinFuzzySimilarityPercent,
		MaxEditDistance:            MaxFuzzyEditDistance,
		TimeDifferenceSeconds:      int64(normalized.TimeDifference / time.Second),
		MaxTimeWindowDays:          MaxFuzzyTimeWindowDays,
		MinimumInvoiceLength:       MinFuzzyInvoiceLength,
		RiskAssessment:             &assessment,
	}
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return AlertToPersist{}, err
	}

	return AlertToPersist{
		TransactionID:        firstID,
		RelatedTransactionID: secondID,
		AlertType:            AlertTypeNearDuplicate,
		RiskScore:            assessment.FinalScore,
		Severity:             assessment.Severity,
		Status:               AlertStatusPending,
		Reason:               NearDuplicateAlertReason,
		DetectionDetails:     detailsJSON,
	}, nil
}

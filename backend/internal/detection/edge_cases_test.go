package detection

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestDetectionEdgeCases_Day8Completeness(t *testing.T) {
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("maximum supported dataset size 10000 succeeds while 10001 fails across all engines", func(t *testing.T) {
		snaps := make([]TransactionSnapshot, MaxTransactionsPerRun+1)
		for i := 0; i < len(snaps); i++ {
			snaps[i] = TransactionSnapshot{
				ID:                         int64(i + 1),
				IngestionBatchID:           1,
				ExternalTransactionID:      fmt.Sprintf("MAX-%05d", i+1),
				VendorID:                   fmt.Sprintf("VND-MAX-%05d", i+1),
				NormalizedInvoiceReference: fmt.Sprintf("INVMAX%06d", i+1),
				Currency:                   "INR",
				AmountMinor:                10000 + int64(i),
				TransactionTimestamp:       baseTime.Add(time.Duration(i) * time.Minute),
			}
		}

		// 10,000 succeeds across all 3 engines
		exactOK, err := DetectExactDuplicates(snaps[:MaxTransactionsPerRun])
		if err != nil || exactOK.TransactionsScanned != MaxTransactionsPerRun {
			t.Fatalf("expected 10,000 exact scan to succeed, got %+v err=%v", exactOK, err)
		}
		fuzzyOK, err := DetectFuzzyDuplicates(context.Background(), snaps[:MaxTransactionsPerRun])
		if err != nil || fuzzyOK.TransactionsScanned != MaxTransactionsPerRun {
			t.Fatalf("expected 10,000 fuzzy scan to succeed, got %+v err=%v", fuzzyOK, err)
		}
		anomOK, err := DetectAnomalies(context.Background(), snaps[:MaxTransactionsPerRun])
		if err != nil || anomOK.TransactionsScanned != MaxTransactionsPerRun {
			t.Fatalf("expected 10,000 anomaly scan to succeed, got %+v err=%v", anomOK, err)
		}

		// 10,001 rejects cleanly with LimitError
		for _, fn := range []func() error{
			func() error { _, err := DetectExactDuplicates(snaps); return err },
			func() error { _, err := DetectFuzzyDuplicates(context.Background(), snaps); return err },
			func() error { _, err := DetectAnomalies(context.Background(), snaps); return err },
		} {
			err := fn()
			var limitErr *LimitError
			if !errors.As(err, &limitErr) || limitErr.Code != ErrCodeTransactionLimitExceeded {
				t.Fatalf("expected %s, got %v", ErrCodeTransactionLimitExceeded, err)
			}
		}
	})

	t.Run("exact duplicate group k=5 generates 10 canonical pairs", func(t *testing.T) {
		group := make([]TransactionSnapshot, 5)
		for i := 0; i < 5; i++ {
			group[i] = TransactionSnapshot{
				ID:                         int64(50 - i), // reverse input order to verify canonical ID sorting
				IngestionBatchID:           1,
				ExternalTransactionID:      fmt.Sprintf("GRP5-%d", i),
				VendorID:                   "VND-GRP5",
				NormalizedInvoiceReference: "INVGRP5",
				Currency:                   "INR",
				AmountMinor:                75000,
				TransactionTimestamp:       baseTime.Add(time.Duration(i) * time.Minute),
			}
		}

		res, err := DetectExactDuplicates(group)
		if err != nil {
			t.Fatalf("DetectExactDuplicates failed: %v", err)
		}
		if res.DuplicateGroups != 1 || res.CandidatePairs != 10 {
			t.Fatalf("expected 1 group and 10 pairs, got %+v", res)
		}
		for _, c := range res.Candidates {
			if c.FirstTransactionID >= c.SecondTransactionID {
				t.Fatalf("pair not canonical: %+v", c)
			}
		}
	})

	t.Run("fuzzy threshold boundaries, long 128-rune Unicode invoices, and 30d boundary", func(t *testing.T) {
		// Exact 80% boundary at length 5 (edit distance 1 -> 4/5 = 80%) and 30d exact inclusive boundary.
		boundaryPass := []TransactionSnapshot{
			{ID: 1, ExternalTransactionID: "FZ-B1", VendorID: "V1", NormalizedInvoiceReference: "ABCDE", Currency: "INR", AmountMinor: 10000, TransactionTimestamp: baseTime},
			{ID: 2, ExternalTransactionID: "FZ-B2", VendorID: "V1", NormalizedInvoiceReference: "ABCDF", Currency: "INR", AmountMinor: 10000, TransactionTimestamp: baseTime.Add(FuzzyTimeWindow)},
		}
		resPass, err := DetectFuzzyDuplicates(context.Background(), boundaryPass)
		if err != nil || resPass.NearDuplicatePairs != 1 {
			t.Fatalf("expected exact 80%% and 30d boundary to pass, got %+v err=%v", resPass, err)
		}

		// 30d + 1s excluded; 77.78% similarity (edit=2, len=9 -> 7/9) excluded.
		boundaryFail := []TransactionSnapshot{
			{ID: 3, ExternalTransactionID: "FZ-B3", VendorID: "V2", NormalizedInvoiceReference: "ABCDE", Currency: "INR", AmountMinor: 10000, TransactionTimestamp: baseTime},
			{ID: 4, ExternalTransactionID: "FZ-B4", VendorID: "V2", NormalizedInvoiceReference: "ABCDF", Currency: "INR", AmountMinor: 10000, TransactionTimestamp: baseTime.Add(FuzzyTimeWindow + time.Second)},
			{ID: 5, ExternalTransactionID: "FZ-B5", VendorID: "V3", NormalizedInvoiceReference: "INV123456", Currency: "INR", AmountMinor: 20000, TransactionTimestamp: baseTime},
			{ID: 6, ExternalTransactionID: "FZ-B6", VendorID: "V3", NormalizedInvoiceReference: "INV123499", Currency: "INR", AmountMinor: 20000, TransactionTimestamp: baseTime.Add(time.Hour)},
		}
		resFail, err := DetectFuzzyDuplicates(context.Background(), boundaryFail)
		if err != nil || resFail.NearDuplicatePairs != 0 {
			t.Fatalf("expected >30d and 77.78%% pairs excluded, got %+v err=%v", resFail, err)
		}

		// 128-rune Unicode invoice references within supported limit
		longBase := strings.Repeat("बी", 63) + "01"
		longNear := strings.Repeat("बी", 63) + "02"
		unicodePair := []TransactionSnapshot{
			{ID: 7, ExternalTransactionID: "FZ-U1", VendorID: "V4", NormalizedInvoiceReference: longBase, Currency: "INR", AmountMinor: 30000, TransactionTimestamp: baseTime},
			{ID: 8, ExternalTransactionID: "FZ-U2", VendorID: "V4", NormalizedInvoiceReference: longNear, Currency: "INR", AmountMinor: 30000, TransactionTimestamp: baseTime.Add(time.Minute)},
		}
		resUni, err := DetectFuzzyDuplicates(context.Background(), unicodePair)
		if err != nil || resUni.NearDuplicatePairs != 1 || resUni.Candidates[0].EditDistance != 1 {
			t.Fatalf("expected 128-rune Unicode pair with edit=1, got %+v err=%v", resUni, err)
		}
	})

	t.Run("risk score clamping and int64 overflow-safe quotient in unusual amount", func(t *testing.T) {
		policy := RiskPolicy{
			PolicyVersion:            RiskPolicyVersionV1,
			ExactBase:                85,
			ExactCloseTimeBonus:      30,
			FuzzyBase:                50,
			FuzzySingleEditBonus:     10,
			FuzzyHighSimilarityBonus: 10,
			FuzzyCloseTimeBonus:      10,
			FrequencyBase:            45,
			FrequencyHighCountBonus:  15,
			AmountBase:               55,
			AmountHighRatioBonus:     15,
		}
		assessment, err := AssessExactDuplicate(policy, DuplicateCandidate{
			FirstTransactionID:  1,
			SecondTransactionID: 2,
			TimeDifference:      time.Hour,
		})
		if err != nil {
			t.Fatalf("AssessExactDuplicate failed: %v", err)
		}
		if assessment.RawScore != 115 || assessment.FinalScore != 100 || !assessment.Clamped || assessment.Severity != SeverityCritical {
			t.Fatalf("expected clamped score 100/critical from raw 115, got %+v", assessment)
		}

		// Huge int64 amounts without overflow in unusual amount rule
		snaps := make([]TransactionSnapshot, 0, 6)
		for i := 0; i < 5; i++ {
			snaps = append(snaps, TransactionSnapshot{
				ID:                         int64(i + 1),
				ExternalTransactionID:      fmt.Sprintf("OVF-%d", i+1),
				VendorID:                   "VND-OVF",
				NormalizedInvoiceReference: fmt.Sprintf("INVOVF%d", i+1),
				Currency:                   "INR",
				AmountMinor:                1_000_000_000_000, // 10 billion INR in paise
				TransactionTimestamp:       baseTime.Add(time.Duration(i*3) * 24 * time.Hour),
			})
		}
		snaps = append(snaps, TransactionSnapshot{
			ID:                         6,
			ExternalTransactionID:      "OVF-6",
			VendorID:                   "VND-OVF",
			NormalizedInvoiceReference: "INVOVF6",
			Currency:                   "INR",
			AmountMinor:                math.MaxInt64 / 2,
			TransactionTimestamp:       baseTime.Add(20 * 24 * time.Hour),
		})
		res, err := DetectAnomalies(context.Background(), snaps)
		if err != nil || res.UnusualPaymentAmountCandidates != 1 {
			t.Fatalf("expected overflow-safe unusual amount detection, got %+v err=%v", res, err)
		}
	})

	t.Run("ASCII byte Levenshtein scratch helper matches rune-level DP", func(t *testing.T) {
		pairs := [][2]string{
			{"INV1001", "INV1007"},
			{"INV2001", "INV20001"},
			{"ABCDE", "VWXYZ"},
			{"", "ABCDE"},
			{"SAMEINV", "SAMEINV"},
		}
		var prev, curr []int
		for _, p := range pairs {
			var dBytes int
			dBytes, prev, curr = levenshteinDistanceBytesWithScratch(p[0], p[1], prev, curr)
			dRunes := LevenshteinDistance(p[0], p[1])
			if dBytes != dRunes {
				t.Fatalf("pair %q vs %q: byte dist=%d != rune dist=%d", p[0], p[1], dBytes, dRunes)
			}
		}
	})
}

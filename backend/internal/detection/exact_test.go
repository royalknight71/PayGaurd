package detection

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func makeSnapshot(id int64, batchID int64, extID, vendorID, normInv, currency string, amountMinor int64, ts time.Time) TransactionSnapshot {
	return TransactionSnapshot{
		ID:                         id,
		IngestionBatchID:           batchID,
		ExternalTransactionID:      extID,
		VendorID:                   vendorID,
		NormalizedInvoiceReference: normInv,
		Currency:                   currency,
		AmountMinor:                amountMinor,
		TransactionTimestamp:       ts,
	}
}

func TestDetectExactDuplicates(t *testing.T) {
	baseTime := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

	t.Run("empty input returns zero summary", func(t *testing.T) {
		res, err := DetectExactDuplicates(nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 0 || res.DuplicateGroups != 0 || res.CandidatePairs != 0 || len(res.Candidates) != 0 {
			t.Fatalf("expected empty analysis, got %+v", res)
		}
	})

	t.Run("single transaction produces no pairs", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V001", "INV100", "INR", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 1 || res.DuplicateGroups != 0 || res.CandidatePairs != 0 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("no matching groups produces zero candidates", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V001", "INV100", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V002", "INV200", "INR", 20000, baseTime),
			makeSnapshot(3, 2, "TXN-3", "V003", "INV300", "INR", 30000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 3 || res.DuplicateGroups != 0 || res.CandidatePairs != 0 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("one exact duplicate pair canonicalizes IDs", func(t *testing.T) {
		// Deliberately pass higher internal ID first to verify canonicalization.
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(25, 1, "TXN-DUP-002", "VND-301", "INV8801", "INR", 2500000, baseTime.Add(5*time.Minute)),
			makeSnapshot(12, 1, "TXN-DUP-001", "VND-301", "INV8801", "INR", 2500000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 2 || res.DuplicateGroups != 1 || res.CandidatePairs != 1 {
			t.Fatalf("unexpected counts: %+v", res)
		}
		c := res.Candidates[0]
		if c.FirstTransactionID != 12 || c.SecondTransactionID != 25 {
			t.Fatalf("expected canonical pair (12, 25), got (%d, %d)", c.FirstTransactionID, c.SecondTransactionID)
		}
		if c.FirstExternalTransactionID != "TXN-DUP-001" || c.SecondExternalTransactionID != "TXN-DUP-002" {
			t.Fatalf("unexpected external IDs: %+v", c)
		}
	})

	t.Run("multiple independent duplicate groups", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-301", "INV8801", "INR", 2500000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-301", "INV8801", "INR", 2500000, baseTime.Add(time.Minute)),
			makeSnapshot(3, 1, "TXN-3", "VND-302", "INV9902", "INR", 1450050, baseTime),
			makeSnapshot(4, 1, "TXN-4", "VND-302", "INV9902", "INR", 1450050, baseTime.Add(2*time.Hour)),
			makeSnapshot(5, 1, "TXN-5", "VND-999", "INV1111", "INR", 99900, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 5 || res.DuplicateGroups != 2 || res.CandidatePairs != 2 {
			t.Fatalf("unexpected counts: %+v", res)
		}
	})

	t.Run("same vendor and invoice with different amounts do not match", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV100", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV100", "INR", 10001, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.DuplicateGroups != 0 || res.CandidatePairs != 0 {
			t.Fatalf("expected 0 pairs when amounts differ, got %+v", res)
		}
	})

	t.Run("same invoice and amount with different vendors do not match", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-A", "INV100", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-B", "INV100", "INR", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.DuplicateGroups != 0 || res.CandidatePairs != 0 {
			t.Fatalf("expected 0 pairs when vendors differ, got %+v", res)
		}
	})

	t.Run("different currencies remain separate at pure algorithm level", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV100", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV100", "USD", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.DuplicateGroups != 0 || res.CandidatePairs != 0 {
			t.Fatalf("expected 0 pairs when currencies differ, got %+v", res)
		}
	})

	t.Run("leading zeros are preserved and distinct from stripped zeros", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV0042", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV42", "INR", 10000, baseTime),
			makeSnapshot(3, 1, "TXN-3", "VND-1", "INV0042", "INR", 10000, baseTime.Add(time.Minute)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.DuplicateGroups != 1 || res.CandidatePairs != 1 {
			t.Fatalf("expected 1 pair for INV0042 only, got %+v", res)
		}
		if res.Candidates[0].FirstTransactionID != 1 || res.Candidates[0].SecondTransactionID != 3 {
			t.Fatalf("unexpected pair: %+v", res.Candidates[0])
		}
	})

	t.Run("different timestamps and different ingestion batches still match", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(10, 1, "TXN-B1", "VND-500", "INV500", "INR", 75000, baseTime),
			makeSnapshot(20, 4, "TXN-B4", "VND-500", "INV500", "INR", 75000, baseTime.Add(720*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.DuplicateGroups != 1 || res.CandidatePairs != 1 {
			t.Fatalf("expected cross-batch match, got %+v", res)
		}
	})

	t.Run("three matching transactions produce three unique pairs", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(30, 2, "TXN-3", "VND-1", "INV1", "INR", 50000, baseTime),
			makeSnapshot(10, 1, "TXN-1", "VND-1", "INV1", "INR", 50000, baseTime),
			makeSnapshot(20, 1, "TXN-2", "VND-1", "INV1", "INR", 50000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.DuplicateGroups != 1 || res.CandidatePairs != 3 {
			t.Fatalf("expected 1 group and 3 pairs, got %+v", res)
		}
		expected := [][2]int64{{10, 20}, {10, 30}, {20, 30}}
		for i, exp := range expected {
			got := [2]int64{res.Candidates[i].FirstTransactionID, res.Candidates[i].SecondTransactionID}
			if got != exp {
				t.Errorf("pair %d: expected %v, got %v", i, exp, got)
			}
		}
	})

	t.Run("four matching transactions produce six unique pairs", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1", "INR", 50000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1", "INR", 50000, baseTime),
			makeSnapshot(3, 1, "TXN-3", "VND-1", "INV1", "INR", 50000, baseTime),
			makeSnapshot(4, 1, "TXN-4", "VND-1", "INV1", "INR", 50000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.DuplicateGroups != 1 || res.CandidatePairs != 6 {
			t.Fatalf("expected 1 group and 6 pairs, got %+v", res)
		}
	})

	t.Run("defensively prevents self-pairs and repeated copies of same internal ID", func(t *testing.T) {
		res, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1", "INR", 50000, baseTime),
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1", "INR", 50000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1", "INR", 50000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 2 || res.CandidatePairs != 1 {
			t.Fatalf("expected 2 unique transactions and 1 pair, got %+v", res)
		}
		if res.Candidates[0].FirstTransactionID == res.Candidates[0].SecondTransactionID {
			t.Fatalf("self-pair emitted: %+v", res.Candidates[0])
		}
	})

	t.Run("rejects non-positive internal transaction ID", func(t *testing.T) {
		_, err := DetectExactDuplicates([]TransactionSnapshot{
			makeSnapshot(0, 1, "TXN-0", "VND-1", "INV1", "INR", 50000, baseTime),
		})
		if !errors.Is(err, ErrInvalidTransactionID) {
			t.Fatalf("expected ErrInvalidTransactionID, got %v", err)
		}
	})

	t.Run("deterministic candidate ordering across repeated executions", func(t *testing.T) {
		input := []TransactionSnapshot{
			makeSnapshot(9, 1, "TXN-9", "V-C", "INV3", "INR", 3000, baseTime),
			makeSnapshot(4, 1, "TXN-4", "V-B", "INV2", "INR", 2000, baseTime),
			makeSnapshot(1, 1, "TXN-1", "V-A", "INV1", "INR", 1000, baseTime),
			makeSnapshot(8, 1, "TXN-8", "V-C", "INV3", "INR", 3000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V-A", "INV1", "INR", 1000, baseTime),
			makeSnapshot(3, 1, "TXN-3", "V-A", "INV1", "INR", 1000, baseTime),
			makeSnapshot(5, 1, "TXN-5", "V-B", "INV2", "INR", 2000, baseTime),
		}

		baseline, err := DetectExactDuplicates(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for iter := 0; iter < 25; iter++ {
			got, err := DetectExactDuplicates(input)
			if err != nil {
				t.Fatalf("iter %d failed: %v", iter, err)
			}
			if !reflect.DeepEqual(baseline.Candidates, got.Candidates) {
				t.Fatalf("iter %d produced non-deterministic order: %+v vs %+v", iter, got.Candidates, baseline.Candidates)
			}
		}
	})

	t.Run("enforces MaxTransactionsPerRun boundary", func(t *testing.T) {
		atLimit := make([]TransactionSnapshot, MaxTransactionsPerRun)
		for i := 0; i < MaxTransactionsPerRun; i++ {
			atLimit[i] = makeSnapshot(int64(i+1), 1, fmt.Sprintf("TXN-%d", i+1), fmt.Sprintf("VND-%d", i+1), "INV1", "INR", 10000, baseTime)
		}
		res, err := DetectExactDuplicates(atLimit)
		if err != nil {
			t.Fatalf("expected exactly %d transactions to succeed, got %v", MaxTransactionsPerRun, err)
		}
		if res.TransactionsScanned != MaxTransactionsPerRun {
			t.Fatalf("expected %d scanned, got %d", MaxTransactionsPerRun, res.TransactionsScanned)
		}

		overLimit := append(atLimit, makeSnapshot(MaxTransactionsPerRun+1, 1, "TXN-OVER", "VND-OVER", "INV1", "INR", 10000, baseTime))
		_, err = DetectExactDuplicates(overLimit)
		var limitErr *LimitError
		if !errors.As(err, &limitErr) {
			t.Fatalf("expected LimitError, got %v", err)
		}
		if limitErr.Code != ErrCodeTransactionLimitExceeded || limitErr.HTTPStatus != http.StatusUnprocessableEntity {
			t.Fatalf("unexpected LimitError: %+v", limitErr)
		}
	})

	t.Run("enforces MaxCandidatePairsPerRun boundary", func(t *testing.T) {
		// 141 matching transactions -> 141*140/2 = 9870 <= 10000 pairs (passes).
		atLimit := make([]TransactionSnapshot, 141)
		for i := 0; i < 141; i++ {
			atLimit[i] = makeSnapshot(int64(i+1), 1, fmt.Sprintf("TXN-%d", i+1), "VND-SAME", "INVSAME", "INR", 10000, baseTime)
		}
		res, err := DetectExactDuplicates(atLimit)
		if err != nil {
			t.Fatalf("expected 141 matching transactions (9870 pairs) to pass, got %v", err)
		}
		if res.CandidatePairs != 9870 {
			t.Fatalf("expected 9870 pairs, got %d", res.CandidatePairs)
		}

		// 142 matching transactions -> 142*141/2 = 10011 > 10000 pairs (rejected).
		overLimit := append(atLimit, makeSnapshot(142, 1, "TXN-142", "VND-SAME", "INVSAME", "INR", 10000, baseTime))
		_, err = DetectExactDuplicates(overLimit)
		var limitErr *LimitError
		if !errors.As(err, &limitErr) {
			t.Fatalf("expected LimitError, got %v", err)
		}
		if limitErr.Code != ErrCodePairLimitExceeded || limitErr.HTTPStatus != http.StatusUnprocessableEntity {
			t.Fatalf("unexpected LimitError: %+v", limitErr)
		}
	})
}

func TestCountGroupPairs(t *testing.T) {
	tests := []struct {
		size   int
		want   int
		wantOK bool
	}{
		{size: -1, want: 0, wantOK: true},
		{size: 0, want: 0, wantOK: true},
		{size: 1, want: 0, wantOK: true},
		{size: 2, want: 1, wantOK: true},
		{size: 3, want: 3, wantOK: true},
		{size: 4, want: 6, wantOK: true},
		{size: 141, want: 9870, wantOK: true},
		{size: 142, want: 10011, wantOK: true},
		{size: math.MaxInt, want: 0, wantOK: false},
	}

	for _, tc := range tests {
		got, ok := CountGroupPairs(tc.size)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("CountGroupPairs(%d) = (%d, %v), want (%d, %v)", tc.size, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestBuildExactDuplicateAlert(t *testing.T) {
	t.Run("within 24h scores 90 critical with risk_assessment", func(t *testing.T) {
		alert, err := BuildExactDuplicateAlert(DuplicateCandidate{
			FirstTransactionID:          15,
			SecondTransactionID:         8,
			FirstExternalTransactionID:  "TXN-DUP-002",
			SecondExternalTransactionID: "TXN-DUP-001",
			Key: DuplicateKey{
				VendorID:                   "VND-301",
				NormalizedInvoiceReference: "INV8801",
				Currency:                   "INR",
				AmountMinor:                2500000,
			},
			TimeDifference: 5 * time.Minute,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if alert.TransactionID != 8 || alert.RelatedTransactionID != 15 {
			t.Fatalf("expected canonical IDs (8, 15), got (%d, %d)", alert.TransactionID, alert.RelatedTransactionID)
		}
		if alert.AlertType != AlertTypeExactDuplicate || alert.Status != AlertStatusPending {
			t.Fatalf("unexpected alert metadata: %+v", alert)
		}
		if alert.RiskScore != 90 || alert.Severity != SeverityCritical {
			t.Fatalf("expected 90/critical, got %+v", alert)
		}

		var details ExactDuplicateDetails
		if err := json.Unmarshal(alert.DetectionDetails, &details); err != nil {
			t.Fatalf("invalid detection_details json: %v", err)
		}
		if details.Algorithm != ExactMatchAlgorithmName || details.VendorID != "VND-301" || details.AmountMinor != 2500000 || details.TimeDifferenceSeconds != 300 {
			t.Fatalf("unexpected details: %+v", details)
		}
		if details.RiskAssessment == nil || details.RiskAssessment.PolicyVersion != RiskPolicyVersionV1 || details.RiskAssessment.FinalScore != 90 {
			t.Fatalf("expected risk_assessment in details, got %+v", details.RiskAssessment)
		}
		if len(details.MatchedFields) != 4 {
			t.Fatalf("expected 4 matched_fields, got %v", details.MatchedFields)
		}
	})

	t.Run("beyond 24h scores 80 high", func(t *testing.T) {
		alert, err := BuildExactDuplicateAlert(DuplicateCandidate{
			FirstTransactionID:  8,
			SecondTransactionID: 15,
			Key: DuplicateKey{
				VendorID:                   "VND-301",
				NormalizedInvoiceReference: "INV8801",
				Currency:                   "INR",
				AmountMinor:                2500000,
			},
			TimeDifference: 48 * time.Hour,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if alert.RiskScore != 80 || alert.Severity != SeverityHigh {
			t.Fatalf("expected 80/high, got %+v", alert)
		}
	})
}

package detection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

func TestDetectFuzzyDuplicates(t *testing.T) {
	ctx := context.Background()
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("empty input returns zero summary", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 0 || res.CandidateGroups != 0 || res.NearDuplicatePairs != 0 || len(res.Candidates) != 0 {
			t.Fatalf("expected empty analysis, got %+v", res)
		}
	})

	t.Run("single transaction produces no groups or candidates", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 500000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 1 || res.CandidateGroups != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("no financially comparable groups produces zero candidates", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-2", "INV1002", "INR", 10000, baseTime),
			makeSnapshot(3, 1, "TXN-3", "VND-1", "INV1003", "INR", 20000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 3 || res.CandidateGroups != 0 || res.CandidatePairsExamined != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("qualifying substitution matches", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(10, 1, "TXN-10", "VND-1", "INV1001", "INR", 500000, baseTime),
			makeSnapshot(20, 1, "TXN-20", "VND-1", "INV1007", "INR", 500000, baseTime.Add(24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 1 || res.SimilarityComparisons != 1 {
			t.Fatalf("expected 1 match and 1 comparison, got %+v", res)
		}
		c := res.Candidates[0]
		if c.EditDistance != 1 || c.SimilarityPercent != 85.71 || c.TimeDifference != 24*time.Hour {
			t.Fatalf("unexpected candidate details: %+v", c)
		}
	})

	t.Run("qualifying insertion matches", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV2001", "INR", 1250000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV20001", "INR", 1250000, baseTime.Add(10*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 1 {
			t.Fatalf("expected 1 near-duplicate pair, got %+v", res)
		}
		if res.Candidates[0].EditDistance != 1 || res.Candidates[0].SimilarityPercent != 87.5 {
			t.Fatalf("unexpected candidate metrics: %+v", res.Candidates[0])
		}
	})

	t.Run("qualifying deletion matches", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV20001", "INR", 1250000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV2001", "INR", 1250000, baseTime.Add(2*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 1 || res.Candidates[0].EditDistance != 1 {
			t.Fatalf("expected 1 deletion match, got %+v", res)
		}
	})

	t.Run("different vendor IDs do not match", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-A", "INV1001", "INR", 500000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-B", "INV1007", "INR", 500000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.CandidateGroups != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected 0 matches across vendors, got %+v", res)
		}
	})

	t.Run("different currencies remain separate at pure algorithm level", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 500000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1007", "USD", 500000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.CandidateGroups != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected 0 matches across currencies, got %+v", res)
		}
	})

	t.Run("different payment amounts do not match", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 500000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1007", "INR", 500100, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.CandidateGroups != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected 0 matches across amounts, got %+v", res)
		}
	})

	t.Run("identical normalized invoices are excluded as exact matches", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 500000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1001", "INR", 500000, baseTime.Add(time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.CandidateGroups != 1 || res.CandidatePairsExamined != 1 || res.ExactMatchesSkipped != 1 || res.SimilarityComparisons != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected exact match skip without DP, got %+v", res)
		}
	})

	t.Run("invoice references shorter than five code points are excluded", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1", "INR", 500000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV2", "INR", 500000, baseTime.Add(time.Hour)),
			makeSnapshot(3, 1, "TXN-3", "VND-2", "₹101", "INR", 500000, baseTime),
			makeSnapshot(4, 1, "TXN-4", "VND-2", "₹102", "INR", 500000, baseTime.Add(time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.CandidatePairsExamined != 2 || res.SimilarityComparisons != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected short references to be filtered before DP, got %+v", res)
		}
	})

	t.Run("similarity exactly 80 percent matches", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "ABCD1", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "ABCD2", "INR", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 1 || res.Candidates[0].SimilarityPercent != 80.0 {
			t.Fatalf("expected exact 80%% match, got %+v", res)
		}
	})

	t.Run("similarity below 80 percent is rejected", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1010", "INR", 10000, baseTime),
			makeSnapshot(3, 1, "TXN-3", "VND-2", "INV000001", "INR", 10000, baseTime),
			makeSnapshot(4, 1, "TXN-4", "VND-2", "INV000012", "INR", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.SimilarityComparisons != 2 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected 2 comparisons and 0 matches below 80%%, got %+v", res)
		}
	})

	t.Run("distance greater than 2 is rejected even when similarity exceeds 80 percent", func(t *testing.T) {
		// Length 20, distance 3 -> similarity 85% >= 80%, but distance 3 > MaxFuzzyEditDistance (2).
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV00000000000000123", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV00000000000000456", "INR", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.SimilarityComparisons != 1 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected distance 3 pair to be rejected, got %+v", res)
		}
	})

	t.Run("distance 2 with sufficient similarity matches", func(t *testing.T) {
		// Length 10, distance 2 -> similarity 80% >= 80%, distance 2 <= 2.
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV0000001", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV0000012", "INR", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 1 || res.Candidates[0].EditDistance != 2 || res.Candidates[0].SimilarityPercent != 80.0 {
			t.Fatalf("expected distance 2 80%% match, got %+v", res)
		}
	})

	t.Run("length difference greater than 2 is skipped before DP", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1001999", "INR", 10000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.CandidatePairsExamined != 1 || res.SimilarityComparisons != 0 || res.NearDuplicatePairs != 0 {
			t.Fatalf("expected length-diff pre-filter to skip DP, got %+v", res)
		}
	})

	t.Run("matches records across ingestion batches", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-B1", "VND-1", "INV1001", "INR", 10000, baseTime),
			makeSnapshot(2, 4, "TXN-B4", "VND-1", "INV1007", "INR", 10000, baseTime.Add(48*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 1 {
			t.Fatalf("expected cross-batch fuzzy match, got %+v", res)
		}
	})

	t.Run("time window boundaries and timezone equivalence", func(t *testing.T) {
		ist := time.FixedZone("IST", 5*3600+30*60)
		// Same instant in IST (+05:30) and UTC -> diff 0s.
		tUTC := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		tIST := tUTC.In(ist)

		resSameInstant, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 10000, tUTC),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1007", "INR", 10000, tIST),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resSameInstant.NearDuplicatePairs != 1 || resSameInstant.Candidates[0].TimeDifference != 0 {
			t.Fatalf("expected 0s diff for equivalent instants, got %+v", resSameInstant)
		}

		// Exactly 30 days apart -> inclusive match.
		resExact30d, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1007", "INR", 10000, baseTime.Add(30*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resExact30d.NearDuplicatePairs != 1 || resExact30d.Candidates[0].TimeDifference != 30*24*time.Hour {
			t.Fatalf("expected exact 30-day pair to match, got %+v", resExact30d)
		}

		// 30 days + 1 microsecond apart -> excluded.
		resOver30d, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1007", "INR", 10000, baseTime.Add(30*24*time.Hour+time.Microsecond)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resOver30d.CandidatePairsExamined != 0 || resOver30d.NearDuplicatePairs != 0 {
			t.Fatalf("expected 30d + 1us pair to be excluded, got %+v", resOver30d)
		}

		// Huge timestamp difference (> 292 years, exceeds time.Duration max) must not overflow into matching.
		resHugeGap, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "VND-1", "INV1001", "INR", 10000, time.Date(1700, 1, 1, 0, 0, 0, 0, time.UTC)),
			makeSnapshot(2, 1, "TXN-2", "VND-1", "INV1007", "INR", 10000, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resHugeGap.NearDuplicatePairs != 0 || resHugeGap.CandidatePairsExamined != 0 {
			t.Fatalf("expected 326-year gap to be excluded without overflow, got %+v", resHugeGap)
		}
	})

	t.Run("reverse timestamp input order, self-pair, and repeated ID deduplication", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(20, 1, "TXN-20", "VND-1", "INV1007", "INR", 500000, baseTime.Add(2*time.Hour)),
			makeSnapshot(20, 1, "TXN-20", "VND-1", "INV1007", "INR", 500000, baseTime.Add(2*time.Hour)),
			makeSnapshot(10, 1, "TXN-10", "VND-1", "INV1001", "INR", 500000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 2 || res.NearDuplicatePairs != 1 {
			t.Fatalf("expected 2 unique internal IDs and 1 valid pair, got %+v", res)
		}
		c := res.Candidates[0]
		if c.FirstTransactionID != 10 || c.SecondTransactionID != 20 {
			t.Fatalf("expected canonical (10, 20), got (%d, %d)", c.FirstTransactionID, c.SecondTransactionID)
		}
	})

	t.Run("identical external transaction IDs cannot form a near-duplicate pair", func(t *testing.T) {
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(10, 1, "TXN-10", "VND-1", "INV1001", "INR", 500000, baseTime),
			makeSnapshot(30, 1, "TXN-10", "VND-1", "INV1008", "INR", 500000, baseTime.Add(time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 0 {
			t.Fatalf("expected 0 pairs when external_transaction_id matches, got %+v", res)
		}
	})

	t.Run("evidence alignment after canonical ID ordering", func(t *testing.T) {
		// Earlier timestamp has higher ID (200); later timestamp has lower ID (100).
		// Canonical ordering must place ID 100 first with INV9009, and ID 200 second with INV9001.
		res, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(200, 1, "TXN-200", "VND-1", "INV9001", "INR", 500000, baseTime),
			makeSnapshot(100, 1, "TXN-100", "VND-1", "INV9009", "INR", 500000, baseTime.Add(3600*time.Second)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.NearDuplicatePairs != 1 {
			t.Fatalf("expected 1 pair, got %+v", res)
		}
		c := res.Candidates[0]
		if c.FirstTransactionID != 100 || c.SecondTransactionID != 200 {
			t.Fatalf("expected canonical IDs (100, 200), got (%d, %d)", c.FirstTransactionID, c.SecondTransactionID)
		}
		if c.FirstNormalizedInvoiceRef != "INV9009" || c.SecondNormalizedInvoiceRef != "INV9001" {
			t.Fatalf("invoice references misaligned with canonical IDs: %+v", c)
		}

		alert, err := BuildNearDuplicateAlert(c)
		if err != nil {
			t.Fatalf("BuildNearDuplicateAlert failed: %v", err)
		}
		var details NearDuplicateDetails
		if err := json.Unmarshal(alert.DetectionDetails, &details); err != nil {
			t.Fatalf("unmarshal details: %v", err)
		}
		if details.NormalizedInvoiceRefA != "INV9009" || details.NormalizedInvoiceRefB != "INV9001" || details.TimeDifferenceSeconds != 3600 {
			t.Fatalf("unexpected alert details alignment: %+v", details)
		}
	})

	t.Run("deterministic candidate ordering across repeated runs", func(t *testing.T) {
		input := []TransactionSnapshot{
			makeSnapshot(9, 1, "TXN-9", "V-C", "INV3001", "INR", 3000, baseTime),
			makeSnapshot(4, 1, "TXN-4", "V-B", "INV2001", "INR", 2000, baseTime),
			makeSnapshot(1, 1, "TXN-1", "V-A", "INV1001", "INR", 1000, baseTime),
			makeSnapshot(8, 1, "TXN-8", "V-C", "INV3007", "INR", 3000, baseTime.Add(time.Hour)),
			makeSnapshot(2, 1, "TXN-2", "V-A", "INV1007", "INR", 1000, baseTime.Add(time.Hour)),
			makeSnapshot(3, 1, "TXN-3", "V-A", "INV1008", "INR", 1000, baseTime.Add(2*time.Hour)),
			makeSnapshot(5, 1, "TXN-5", "V-B", "INV2007", "INR", 2000, baseTime.Add(time.Hour)),
		}

		baseline, err := DetectFuzzyDuplicates(ctx, input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for iter := 0; iter < 25; iter++ {
			got, err := DetectFuzzyDuplicates(ctx, input)
			if err != nil {
				t.Fatalf("iter %d failed: %v", iter, err)
			}
			if !reflect.DeepEqual(baseline.Candidates, got.Candidates) {
				t.Fatalf("iter %d produced non-deterministic order", iter)
			}
		}
	})

	t.Run("enforces workload limits using injected bounds", func(t *testing.T) {
		// 1. Transaction limit
		_, err := DetectFuzzyDuplicatesWithLimits(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1001", "INR", 1000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV1002", "INR", 1000, baseTime),
			makeSnapshot(3, 1, "TXN-3", "V1", "INV1003", "INR", 1000, baseTime),
		}, FuzzyLimits{MaxTransactions: 2, MaxComparisons: 100, MaxDPCells: 100000, MaxPairs: 100})
		assertLimitErrorCode(t, err, ErrCodeTransactionLimitExceeded)

		// 2. Comparison limit (must count exact/short pairs rejected by cheap pre-filters too)
		_, err = DetectFuzzyDuplicatesWithLimits(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 1000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV1", "INR", 1000, baseTime.Add(time.Minute)),
			makeSnapshot(3, 1, "TXN-3", "V1", "INV2", "INR", 1000, baseTime.Add(2*time.Minute)),
		}, FuzzyLimits{MaxTransactions: 10, MaxComparisons: 2, MaxDPCells: 100000, MaxPairs: 100})
		assertLimitErrorCode(t, err, ErrCodeFuzzyComparisonLimitExceeded)

		// 3. DP cell budget limit
		_, err = DetectFuzzyDuplicatesWithLimits(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1001", "INR", 1000, baseTime), // 7*7 = 49 cells
			makeSnapshot(2, 1, "TXN-2", "V1", "INV1007", "INR", 1000, baseTime.Add(time.Minute)),
		}, FuzzyLimits{MaxTransactions: 10, MaxComparisons: 100, MaxDPCells: 48, MaxPairs: 100})
		assertLimitErrorCode(t, err, ErrCodeFuzzyComputationLimitExceeded)

		// 4. Generated candidate pair limit
		_, err = DetectFuzzyDuplicatesWithLimits(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1001", "INR", 1000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV1002", "INR", 1000, baseTime.Add(time.Minute)),
			makeSnapshot(3, 1, "TXN-3", "V1", "INV1003", "INR", 1000, baseTime.Add(2*time.Minute)),
		}, FuzzyLimits{MaxTransactions: 10, MaxComparisons: 100, MaxDPCells: 100000, MaxPairs: 2})
		assertLimitErrorCode(t, err, ErrCodePairLimitExceeded)
	})

	t.Run("enforces default MaxTransactionsPerRun boundary", func(t *testing.T) {
		over := make([]TransactionSnapshot, MaxTransactionsPerRun+1)
		for i := range over {
			over[i] = makeSnapshot(int64(i+1), 1, fmt.Sprintf("TXN-%d", i+1), fmt.Sprintf("VND-%d", i+1), "INV1001", "INR", 10000, baseTime)
		}
		_, err := DetectFuzzyDuplicates(ctx, over)
		assertLimitErrorCode(t, err, ErrCodeTransactionLimitExceeded)
	})

	t.Run("respects context cancellation", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := DetectFuzzyDuplicates(canceledCtx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1001", "INR", 1000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV1007", "INR", 1000, baseTime),
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})

	t.Run("rejects non-positive internal transaction ID", func(t *testing.T) {
		_, err := DetectFuzzyDuplicates(ctx, []TransactionSnapshot{
			makeSnapshot(0, 1, "TXN-0", "V1", "INV1001", "INR", 1000, baseTime),
		})
		if !errors.Is(err, ErrInvalidTransactionID) {
			t.Fatalf("expected ErrInvalidTransactionID, got %v", err)
		}
	})
}

func TestBuildNearDuplicateAlert(t *testing.T) {
	alert, err := BuildNearDuplicateAlert(FuzzyDuplicateCandidate{
		FirstTransactionID:          25,
		SecondTransactionID:         12,
		FirstExternalTransactionID:  "TXN-25",
		SecondExternalTransactionID: "TXN-12",
		FirstNormalizedInvoiceRef:   "INV1007",
		SecondNormalizedInvoiceRef:  "INV1001",
		Key: FuzzyGroupKey{
			VendorID:    "VND-FUZ-001",
			Currency:    "INR",
			AmountMinor: 500000,
		},
		EditDistance:      1,
		SimilarityPercent: 85.71,
		TimeDifference:    86400 * time.Second,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if alert.TransactionID != 12 || alert.RelatedTransactionID != 25 {
		t.Fatalf("expected canonical IDs (12, 25), got (%d, %d)", alert.TransactionID, alert.RelatedTransactionID)
	}
	if alert.AlertType != AlertTypeNearDuplicate || alert.Status != AlertStatusPending {
		t.Fatalf("unexpected alert metadata: %+v", alert)
	}
	if alert.RiskScore != 70 || alert.Severity != SeverityHigh {
		t.Fatalf("expected 70/high from centralized policy, got %+v", alert)
	}

	var details NearDuplicateDetails
	if err := json.Unmarshal(alert.DetectionDetails, &details); err != nil {
		t.Fatalf("invalid detection_details JSON: %v", err)
	}
	if details.Algorithm != FuzzyMatchAlgorithmName ||
		details.NormalizedInvoiceRefA != "INV1001" ||
		details.NormalizedInvoiceRefB != "INV1007" ||
		details.EditDistance != 1 ||
		details.SimilarityPercent != 85.71 ||
		details.SimilarityThresholdPercent != 80 ||
		details.MaxEditDistance != 2 ||
		details.TimeDifferenceSeconds != 86400 ||
		details.MaxTimeWindowDays != 30 ||
		details.MinimumInvoiceLength != 5 ||
		details.RiskAssessment == nil ||
		details.RiskAssessment.FinalScore != 70 {
		t.Fatalf("unexpected near_duplicate details: %+v", details)
	}
}

func assertLimitErrorCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	var limitErr *LimitError
	if !errors.As(err, &limitErr) {
		t.Fatalf("expected LimitError %s, got %v", wantCode, err)
	}
	if limitErr.Code != wantCode || limitErr.HTTPStatus != http.StatusUnprocessableEntity {
		t.Fatalf("expected LimitError{Code:%s, HTTPStatus:422}, got %+v", wantCode, limitErr)
	}
}

func TestFuzzyDuplicateCandidatesCSVFixture(t *testing.T) {
	fixturePath := filepath.Join("..", "..", "..", "data", "samples", "fuzzy_duplicate_candidates.csv")
	csvBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read synthetic fuzzy fixture %s: %v", fixturePath, err)
	}

	parsedRows, err := ingestion.ParseCSV(csvBytes)
	if err != nil {
		t.Fatalf("ParseCSV failed: %v", err)
	}
	if len(parsedRows) != 12 {
		t.Fatalf("expected 12 rows in fuzzy fixture, got %d", len(parsedRows))
	}

	snapshots := make([]TransactionSnapshot, 0, len(parsedRows))
	for i, row := range parsedRows {
		validated, rowErr := ingestion.ValidateAndNormalizeRow(row)
		if rowErr != nil {
			t.Fatalf("row %d validation failed: %+v", row.RecordNumber, rowErr)
		}
		snapshots = append(snapshots, TransactionSnapshot{
			ID:                         int64(i + 1),
			IngestionBatchID:           1,
			ExternalTransactionID:      validated.ExternalTransactionID,
			VendorID:                   validated.VendorID,
			NormalizedInvoiceReference: validated.NormalizedInvoiceReference,
			Currency:                   validated.Currency,
			AmountMinor:                validated.AmountMinor,
			TransactionTimestamp:       validated.TransactionTimestamp,
		})
	}

	exactRes, err := DetectExactDuplicates(snapshots)
	if err != nil {
		t.Fatalf("DetectExactDuplicates failed: %v", err)
	}
	if exactRes.CandidatePairs != 0 {
		t.Fatalf("expected 0 exact duplicate pairs in fuzzy fixture, got %+v", exactRes)
	}

	fuzzyRes, err := DetectFuzzyDuplicates(context.Background(), snapshots)
	if err != nil {
		t.Fatalf("DetectFuzzyDuplicates failed: %v", err)
	}
	if fuzzyRes.TransactionsScanned != 12 ||
		fuzzyRes.CandidateGroups != 4 ||
		fuzzyRes.CandidatePairsExamined != 3 ||
		fuzzyRes.ExactMatchesSkipped != 0 ||
		fuzzyRes.SimilarityComparisons != 3 ||
		fuzzyRes.NearDuplicatePairs != 2 {
		t.Fatalf("unexpected fuzzy fixture analysis: %+v", fuzzyRes)
	}

	c0 := fuzzyRes.Candidates[0]
	if c0.FirstExternalTransactionID != "TXN-FUZ-001" ||
		c0.SecondExternalTransactionID != "TXN-FUZ-002" ||
		c0.EditDistance != 1 ||
		c0.SimilarityPercent != 85.71 {
		t.Fatalf("unexpected scenario A candidate: %+v", c0)
	}

	c1 := fuzzyRes.Candidates[1]
	if c1.FirstExternalTransactionID != "TXN-FUZ-003" ||
		c1.SecondExternalTransactionID != "TXN-FUZ-004" ||
		c1.EditDistance != 1 ||
		c1.SimilarityPercent != 87.5 {
		t.Fatalf("unexpected scenario B candidate: %+v", c1)
	}
}

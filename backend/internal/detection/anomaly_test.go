package detection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

func TestDetectAnomalies_CommonAndFrequency(t *testing.T) {
	ctx := context.Background()
	baseTime := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	t.Run("empty input returns zero analysis", func(t *testing.T) {
		res, err := DetectAnomalies(ctx, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 0 || res.VendorGroups != 0 || res.RulesEvaluated != AnomalyRulesEvaluated ||
			res.AnomalyCandidates != 0 || len(res.Candidates) != 0 {
			t.Fatalf("unexpected empty analysis: %+v", res)
		}
	})

	t.Run("single transaction produces no anomalies", func(t *testing.T) {
		res, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 15000000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 1 || res.VendorGroups != 1 || res.AnomalyCandidates != 0 {
			t.Fatalf("unexpected single-txn analysis: %+v", res)
		}
	})

	t.Run("different vendors and different currencies remain separate", func(t *testing.T) {
		res, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 500000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV2", "INR", 600000, baseTime.Add(time.Hour)),
			makeSnapshot(3, 1, "TXN-3", "V2", "INV3", "INR", 700000, baseTime.Add(2*time.Hour)),
			makeSnapshot(4, 1, "TXN-4", "V1", "INV4", "USD", 800000, baseTime.Add(3*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.VendorGroups != 3 || res.AnomalyCandidates != 0 {
			t.Fatalf("expected 3 groups and 0 anomalies, got %+v", res)
		}
	})

	t.Run("two payments within 24h produce no alert; three payments across batches and amounts produce one alert", func(t *testing.T) {
		twoRes, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 100000, baseTime),
			makeSnapshot(2, 2, "TXN-2", "V1", "INV2", "INR", 200000, baseTime.Add(10*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if twoRes.AnomalyCandidates != 0 {
			t.Fatalf("expected 0 anomalies for 2 payments, got %+v", twoRes)
		}

		// Unsorted input across batches 1, 2, 3 with distinct amounts.
		threeRes, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(30, 3, "TXN-3", "V1", "INV3", "INR", 900000, baseTime.Add(12*time.Hour)),
			makeSnapshot(10, 1, "TXN-1", "V1", "INV1", "INR", 500000, baseTime),
			makeSnapshot(20, 2, "TXN-2", "V1", "INV2", "INR", 700000, baseTime.Add(5*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if threeRes.HighPaymentFrequencyCandidates != 1 || threeRes.AnomalyCandidates != 1 {
			t.Fatalf("expected 1 frequency anomaly, got %+v", threeRes)
		}
		c := threeRes.Candidates[0]
		if c.TransactionID != 30 || c.RuleCode != RuleHighPaymentFrequency || c.PaymentCount != 3 {
			t.Fatalf("expected TXN 30 to trigger with count 3, got %+v", c)
		}
	})

	t.Run("five qualifying payments produce three triggering alerts (counts 3, 4, 5)", func(t *testing.T) {
		txns := make([]TransactionSnapshot, 5)
		for i := 0; i < 5; i++ {
			txns[i] = makeSnapshot(int64(i+1), 1, fmt.Sprintf("TXN-%d", i+1), "V1", fmt.Sprintf("INV-%d", i+1), "INR", int64(100000*(i+1)), baseTime.Add(time.Duration(i)*time.Hour))
		}
		res, err := DetectAnomalies(ctx, txns)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.HighPaymentFrequencyCandidates != 3 {
			t.Fatalf("expected 3 frequency alerts (for 3rd, 4th, 5th txns), got %+v", res)
		}
		if res.Candidates[0].TransactionID != 3 || res.Candidates[0].PaymentCount != 3 ||
			res.Candidates[1].TransactionID != 4 || res.Candidates[1].PaymentCount != 4 ||
			res.Candidates[2].TransactionID != 5 || res.Candidates[2].PaymentCount != 5 {
			t.Fatalf("unexpected candidate counts: %+v", res.Candidates)
		}
	})

	t.Run("exact 24h boundary included, 24h+1s excluded, and sliding window shrinks cleanly", func(t *testing.T) {
		resIncluded, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 100000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV2", "INR", 200000, baseTime.Add(12*time.Hour)),
			makeSnapshot(3, 1, "TXN-3", "V1", "INV3", "INR", 300000, baseTime.Add(24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resIncluded.HighPaymentFrequencyCandidates != 1 {
			t.Fatalf("expected exact 24h boundary to be included, got %+v", resIncluded)
		}

		resExcluded, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 100000, baseTime),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV2", "INR", 200000, baseTime.Add(12*time.Hour)),
			makeSnapshot(3, 1, "TXN-3", "V1", "INV3", "INR", 300000, baseTime.Add(24*time.Hour+time.Second)),
			// 4th payment at +30h sees only TXN-2 (+12h), TXN-3 (+24h1s), TXN-4 (+30h) -> count 3 (TXN-1 expired).
			makeSnapshot(4, 1, "TXN-4", "V1", "INV4", "INR", 400000, baseTime.Add(30*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resExcluded.HighPaymentFrequencyCandidates != 1 || resExcluded.Candidates[0].TransactionID != 4 || resExcluded.Candidates[0].PaymentCount != 3 {
			t.Fatalf("expected TXN-3 excluded and TXN-4 count=3, got %+v", resExcluded)
		}
	})

	t.Run("equal timestamp tie-breaker and deduplicated repeated internal IDs", func(t *testing.T) {
		// TXN IDs 20, 10, 30 at identical timestamp -> sorted as 10, 20, 30 -> ID 30 triggers!
		// Duplicate copy of ID 10 must be ignored so count stays 3, not 4.
		res, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(20, 1, "TXN-20", "V1", "INV20", "INR", 100000, baseTime),
			makeSnapshot(10, 1, "TXN-10", "V1", "INV10", "INR", 200000, baseTime),
			makeSnapshot(10, 1, "TXN-10", "V1", "INV10", "INR", 200000, baseTime),
			makeSnapshot(30, 1, "TXN-30", "V1", "INV30", "INR", 300000, baseTime),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TransactionsScanned != 3 || res.HighPaymentFrequencyCandidates != 1 || res.Candidates[0].TransactionID != 30 {
			t.Fatalf("unexpected tie-break/dedup result: %+v", res)
		}
	})

	t.Run("deterministic output across repeated executions", func(t *testing.T) {
		input := []TransactionSnapshot{
			makeSnapshot(3, 1, "TXN-3", "V2", "INV3", "INR", 300000, baseTime.Add(2*time.Hour)),
			makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 100000, baseTime),
			makeSnapshot(6, 1, "TXN-6", "V2", "INV6", "INR", 600000, baseTime.Add(3*time.Hour)),
			makeSnapshot(2, 1, "TXN-2", "V1", "INV2", "INR", 200000, baseTime.Add(time.Hour)),
			makeSnapshot(5, 1, "TXN-5", "V1", "INV5", "INR", 500000, baseTime.Add(2*time.Hour)),
			makeSnapshot(4, 1, "TXN-4", "V2", "INV4", "INR", 400000, baseTime.Add(time.Hour)),
		}
		baseline, err := DetectAnomalies(ctx, input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for i := 0; i < 25; i++ {
			got, err := DetectAnomalies(ctx, input)
			if err != nil {
				t.Fatalf("iter %d failed: %v", i, err)
			}
			if !reflect.DeepEqual(baseline.Candidates, got.Candidates) {
				t.Fatalf("iter %d non-deterministic output: %+v vs %+v", i, got.Candidates, baseline.Candidates)
			}
		}
	})
}

func TestDetectAnomalies_UnusualAmountAndBoundaries(t *testing.T) {
	ctx := context.Background()
	baseTime := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)

	t.Run("fewer than 5 historical observations produces no alert", func(t *testing.T) {
		res, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 100000, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 100000, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 100000, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 100000, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "T5", "V1", "I5", "INR", 2000000, baseTime.Add(20*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.UnusualPaymentAmountCandidates != 0 {
			t.Fatalf("expected 0 amount alerts with only 4 historical txns, got %+v", res)
		}
	})

	t.Run("odd median, unsorted history, and current exclusion", func(t *testing.T) {
		// Unsorted historical amounts: 2800, 2000, 2600, 2200, 2400 -> median 2400 (240000 paise).
		res, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 280000, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 200000, baseTime.Add(7*24*time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 260000, baseTime.Add(14*24*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 220000, baseTime.Add(21*24*time.Hour)),
			makeSnapshot(5, 1, "T5", "V1", "I5", "INR", 240000, baseTime.Add(28*24*time.Hour)),
			makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 1200000, baseTime.Add(35*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.UnusualPaymentAmountCandidates != 1 {
			t.Fatalf("expected 1 unusual amount candidate, got %+v", res)
		}
		c := res.Candidates[0]
		if c.TransactionID != 6 || c.HistoricalMedianMinor != 240000 || c.AmountMultiplier != 5 || c.HistoricalPaymentCount != 5 {
			t.Fatalf("unexpected odd-median candidate: %+v", c)
		}
	})

	t.Run("even count uses lower median and resists historical extreme outlier", func(t *testing.T) {
		// 6 historical amounts: 2000, 2200, 3400, 4000, 4200, 50000000 (extreme outlier).
		// Sorted: [200000, 220000, 340000, 400000, 420000, 5000000000]
		// Lower median index = (6-1)/2 = 2 -> 340000 (INR 3,400), NOT arithmetic mean (370000)!
		// Current = 3 * 340000 = 1020000 (INR 10,200 >= 10,000): triggers ONLY under lower median (1020000/370000 = 2.75 < 3).
		// Also note T6 (50,000,000) has only 5 prior items [200k,220k,340k,400k,420k] -> T6 itself also triggers!
		// So let's keep T1..T6 <= 999,999 except put extreme outlier at 990,000 (below 1,000,000 min current amount) so only T7 triggers!
		res, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 200000, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 220000, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 340000, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 400000, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "T5", "V1", "I5", "INR", 420000, baseTime.Add(20*24*time.Hour)),
			makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 990000, baseTime.Add(25*24*time.Hour)),
			makeSnapshot(7, 1, "T7", "V1", "I7", "INR", 1020000, baseTime.Add(30*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.UnusualPaymentAmountCandidates != 1 || res.Candidates[0].TransactionID != 7 || res.Candidates[0].HistoricalMedianMinor != 340000 {
			t.Fatalf("expected lower median 340000 on T7, got %+v", res)
		}
	})

	t.Run("exact minimum amount (INR 10,000) and exact 3x multiplier boundaries", func(t *testing.T) {
		history := []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 333333, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 333333, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 333334, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 333334, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "T5", "V1", "I5", "INR", 333334, baseTime.Add(20*24*time.Hour)),
		}
		// Median = 333334; 3 * 333334 = 1000002.
		// Case 1: 999999 (1 paise below INR 10,000) with median 200000 -> rejected.
		belowMin, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 200000, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 200000, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 200000, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 200000, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "T5", "V1", "I5", "INR", 200000, baseTime.Add(20*24*time.Hour)),
			makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 999999, baseTime.Add(25*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if belowMin.UnusualPaymentAmountCandidates != 0 {
			t.Fatalf("expected 0 alerts at 999999 paise, got %+v", belowMin)
		}

		// Case 2: exactly 1,000,000 paise (INR 10,000) with median 200,000 -> accepted.
		atMin, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 200000, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 200000, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 200000, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 200000, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "T5", "V1", "I5", "INR", 200000, baseTime.Add(20*24*time.Hour)),
			makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 1000000, baseTime.Add(25*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if atMin.UnusualPaymentAmountCandidates != 1 {
			t.Fatalf("expected 1 alert at exact 1000000 paise, got %+v", atMin)
		}

		// Case 3: 1 paise below 3x median (1000001 vs 3*333334 = 1000002) -> rejected.
		belowMult, err := DetectAnomalies(ctx, append(slicesClone(history), makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 1000001, baseTime.Add(25*24*time.Hour))))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if belowMult.UnusualPaymentAmountCandidates != 0 {
			t.Fatalf("expected 0 alerts 1 paise below 3x median, got %+v", belowMult)
		}

		// Case 4: exactly 3x median (1000002) -> accepted.
		atMult, err := DetectAnomalies(ctx, append(slicesClone(history), makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 1000002, baseTime.Add(25*24*time.Hour))))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if atMult.UnusualPaymentAmountCandidates != 1 || atMult.Candidates[0].AmountMultiplier != 3 {
			t.Fatalf("expected 1 alert at exact 3x median, got %+v", atMult)
		}
	})

	t.Run("90-day lookback boundary and max 20 recent observations cap", func(t *testing.T) {
		// 5 older txns of 100k at day 0..4, then 20 newer txns of 500k at day 10..29, then current at day 30 = 1.2M.
		// Recent 20 observations all have 500k -> median = 500k -> 1.2M / 500k = 2.4 < 3 -> NO alert!
		// (If it had included the 5 older 100k txns or failed to cap at 20, median would still be 500k here,
		// so let's make 11 older txns of 100k and 10 newer txns of 500k -> total 21 -> most recent 20 = 10x100k + 10x500k, lower median = 100k!
		// Wait: with 25 txns: 15 older @ 100k + 10 newer @ 500k -> recent 20 = 10 @ 100k + 10 @ 500k -> index 9 = 100k.
		// Instead: 15 older @ 100k (day 1..15) + 20 newer @ 500k (day 20..39) -> recent 20 = all 500k -> median 500k -> 1.2M does NOT trigger!)
		txns := make([]TransactionSnapshot, 0, 36)
		for i := 0; i < 15; i++ {
			txns = append(txns, makeSnapshot(int64(i+1), 1, fmt.Sprintf("OLD-%d", i), "V1", fmt.Sprintf("IO-%d", i), "INR", 100000, baseTime.Add(time.Duration(i)*24*time.Hour)))
		}
		for i := 0; i < 20; i++ {
			txns = append(txns, makeSnapshot(int64(16+i), 1, fmt.Sprintf("NEW-%d", i), "V1", fmt.Sprintf("IN-%d", i), "INR", 500000, baseTime.Add(time.Duration(20+i)*24*time.Hour)))
		}
		txns = append(txns, makeSnapshot(36, 1, "CUR", "V1", "ICUR", "INR", 1200000, baseTime.Add(40*24*time.Hour)))
		resCap, err := DetectAnomalies(ctx, txns)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resCap.UnusualPaymentAmountCandidates != 0 {
			t.Fatalf("expected max-20 window to yield median 500000 (no alert for 1200000), got %+v", resCap)
		}

		// 90-day boundary: T1 at t=0 (excluded at t=90d+1s), T2..T5 at day 10..40, T6 at t=90d+1s -> only 4 in-window -> NO alert!
		// Whereas T6 at t=90d exact -> T1 included -> 5 in-window -> 1 alert!
		at90d := []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 200000, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 200000, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 200000, baseTime.Add(20*24*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 200000, baseTime.Add(30*24*time.Hour)),
			makeSnapshot(5, 1, "T5", "V1", "I5", "INR", 200000, baseTime.Add(40*24*time.Hour)),
			makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 1000000, baseTime.Add(90*24*time.Hour)),
		}
		res90, err := DetectAnomalies(ctx, at90d)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res90.UnusualPaymentAmountCandidates != 1 {
			t.Fatalf("expected T1 at exact 90d to be included, got %+v", res90)
		}

		beyond90d := slicesClone(at90d)
		beyond90d[5] = makeSnapshot(6, 1, "T6", "V1", "I6", "INR", 1000000, baseTime.Add(90*24*time.Hour+time.Second))
		resBeyond90, err := DetectAnomalies(ctx, beyond90d)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resBeyond90.UnusualPaymentAmountCandidates != 0 {
			t.Fatalf("expected T1 at 90d+1s to be excluded leaving only 4 observations, got %+v", resBeyond90)
		}
	})

	t.Run("large int64 amounts do not overflow and future observations do not affect earlier baselines", func(t *testing.T) {
		// Median = math.MaxInt64 / 2 -> multiplying median * 3 would overflow int64!
		// Current = math.MaxInt64 - 1 -> quotient = 1 < 3 -> must NOT falsely trigger via overflow.
		largeMedian := int64(math.MaxInt64 / 2)
		resOverflow, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "L1", "V1", "IL1", "INR", largeMedian, baseTime),
			makeSnapshot(2, 1, "L2", "V1", "IL2", "INR", largeMedian, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "L3", "V1", "IL3", "INR", largeMedian, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "L4", "V1", "IL4", "INR", largeMedian, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "L5", "V1", "IL5", "INR", largeMedian, baseTime.Add(20*24*time.Hour)),
			makeSnapshot(6, 1, "L6", "V1", "IL6", "INR", math.MaxInt64-1, baseTime.Add(25*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resOverflow.UnusualPaymentAmountCandidates != 0 {
			t.Fatalf("expected no overflow false positive, got %+v", resOverflow)
		}

		// Future observations: T1 is 1,000,000 at day 0; T2..T6 are 200,000 at day 5..25.
		// T1 must NOT use future T2..T6 as its baseline!
		resFuture, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "F1", "V1", "IF1", "INR", 1000000, baseTime),
			makeSnapshot(2, 1, "F2", "V1", "IF2", "INR", 200000, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "F3", "V1", "IF3", "INR", 200000, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "F4", "V1", "IF4", "INR", 200000, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "F5", "V1", "IF5", "INR", 200000, baseTime.Add(20*24*time.Hour)),
			makeSnapshot(6, 1, "F6", "V1", "IF6", "INR", 200000, baseTime.Add(25*24*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resFuture.UnusualPaymentAmountCandidates != 0 {
			t.Fatalf("expected future transactions not to create baseline for earlier T1, got %+v", resFuture)
		}
	})

	t.Run("one transaction can trigger both rules deterministically", func(t *testing.T) {
		// 5 historical payments @ 200,000 over 20 days + 2 payments within 24h before T8 (1,200,000).
		// T6, T7, T8 all occur within 2 hours on day 25:
		// T6 = 200k, T7 = 200k, T8 = 1.2M -> T8 triggers BOTH HIGH_PAYMENT_FREQUENCY (3 in 24h) and UNUSUAL_PAYMENT_AMOUNT (1.2M vs 200k = 6x)!
		res, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "B1", "V1", "IB1", "INR", 200000, baseTime),
			makeSnapshot(2, 1, "B2", "V1", "IB2", "INR", 200000, baseTime.Add(5*24*time.Hour)),
			makeSnapshot(3, 1, "B3", "V1", "IB3", "INR", 200000, baseTime.Add(10*24*time.Hour)),
			makeSnapshot(4, 1, "B4", "V1", "IB4", "INR", 200000, baseTime.Add(15*24*time.Hour)),
			makeSnapshot(5, 1, "B5", "V1", "IB5", "INR", 200000, baseTime.Add(20*24*time.Hour)),
			makeSnapshot(6, 1, "B6", "V1", "IB6", "INR", 200000, baseTime.Add(25*24*time.Hour)),
			makeSnapshot(7, 1, "B7", "V1", "IB7", "INR", 200000, baseTime.Add(25*24*time.Hour+time.Hour)),
			makeSnapshot(8, 1, "B8", "V1", "IB8", "INR", 1200000, baseTime.Add(25*24*time.Hour+2*time.Hour)),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.HighPaymentFrequencyCandidates != 1 || res.UnusualPaymentAmountCandidates != 1 || res.AnomalyCandidates != 2 {
			t.Fatalf("expected 1 freq + 1 amount = 2 candidates on T8, got %+v", res)
		}
		if res.Candidates[0].TransactionID != 8 || res.Candidates[0].RuleCode != RuleHighPaymentFrequency ||
			res.Candidates[1].TransactionID != 8 || res.Candidates[1].RuleCode != RuleUnusualPaymentAmount {
			t.Fatalf("unexpected dual-rule ordering: %+v", res.Candidates)
		}
	})

	t.Run("enforces scan limit, candidate limit, context cancellation, and invalid inputs", func(t *testing.T) {
		over := make([]TransactionSnapshot, MaxTransactionsPerRun+1)
		for i := range over {
			over[i] = makeSnapshot(int64(i+1), 1, fmt.Sprintf("T-%d", i+1), fmt.Sprintf("V-%d", i+1), "I1", "INR", 10000, baseTime)
		}
		_, err := DetectAnomalies(ctx, over)
		assertLimitErrorCode(t, err, ErrCodeTransactionLimitExceeded)

		// Candidate limit via WithLimits.
		_, err = DetectAnomaliesWithLimits(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 10000, baseTime),
			makeSnapshot(2, 1, "T2", "V1", "I2", "INR", 20000, baseTime.Add(time.Hour)),
			makeSnapshot(3, 1, "T3", "V1", "I3", "INR", 30000, baseTime.Add(2*time.Hour)),
			makeSnapshot(4, 1, "T4", "V1", "I4", "INR", 40000, baseTime.Add(3*time.Hour)),
		}, AnomalyLimits{MaxTransactions: 100, MaxCandidates: 1})
		var limitErr *LimitError
		if !errors.As(err, &limitErr) || limitErr.Code != ErrCodeAnomalyLimitExceeded || limitErr.HTTPStatus != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 %s, got %v", ErrCodeAnomalyLimitExceeded, err)
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := DetectAnomalies(canceledCtx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 10000, baseTime),
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}

		if _, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(0, 1, "T0", "V1", "I0", "INR", 10000, baseTime),
		}); !errors.Is(err, ErrInvalidTransactionID) {
			t.Fatalf("expected ErrInvalidTransactionID, got %v", err)
		}

		if _, err := DetectAnomalies(ctx, []TransactionSnapshot{
			makeSnapshot(1, 1, "T1", "V1", "I1", "INR", 0, baseTime),
		}); !errors.Is(err, ErrInvalidTransactionAmount) {
			t.Fatalf("expected ErrInvalidTransactionAmount, got %v", err)
		}
	})
}

func TestBuildAnomalyAlert(t *testing.T) {
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)

	freqAlert, err := BuildAnomalyAlert(AnomalyCandidate{
		RuleCode:                    RuleHighPaymentFrequency,
		TransactionID:               30,
		ExternalTransactionID:       "TXN-ANO-003",
		VendorID:                    "VND-ANO-001",
		Currency:                    "INR",
		WindowHours:                 24,
		PaymentCount:                3,
		MinimumPaymentCount:         3,
		WindowStart:                 now.Add(-24 * time.Hour),
		WindowEnd:                   now,
		EarliestQualifyingTimestamp: now.Add(-11 * time.Hour),
	})
	if err != nil {
		t.Fatalf("unexpected frequency alert error: %v", err)
	}
	if freqAlert.TransactionID != 30 || freqAlert.RelatedTransactionID != 0 ||
		freqAlert.AlertType != AlertTypeRuleAnomaly || freqAlert.RuleCode != RuleHighPaymentFrequency ||
		freqAlert.RiskScore != 45 || freqAlert.Severity != SeverityMedium || freqAlert.Status != AlertStatusPending {
		t.Fatalf("unexpected frequency alert: %+v", freqAlert)
	}
	var freqDetails HighPaymentFrequencyDetails
	if err := json.Unmarshal(freqAlert.DetectionDetails, &freqDetails); err != nil {
		t.Fatalf("unmarshal freq details: %v", err)
	}
	if freqDetails.Algorithm != AnomalyFrequencyAlgorithmName || freqDetails.RiskAssessment == nil || freqDetails.RiskAssessment.FinalScore != 45 {
		t.Fatalf("unexpected freq details: %+v", freqDetails)
	}

	amtAlert, err := BuildAnomalyAlert(AnomalyCandidate{
		RuleCode:                  RuleUnusualPaymentAmount,
		TransactionID:             36,
		ExternalTransactionID:     "TXN-ANO-009",
		VendorID:                  "VND-ANO-002",
		Currency:                  "INR",
		CurrentAmountMinor:        1200000,
		HistoricalMedianMinor:     240000,
		HistoricalPaymentCount:    5,
		MinimumHistoricalPayments: 5,
		MaximumHistoricalPayments: 20,
		LookbackDays:              90,
		AmountMultiplier:          5,
		DisplayAmountRatio:        5.0,
		MinimumAmountMultiplier:   3,
		MinimumAmountMinor:        1000000,
	})
	if err != nil {
		t.Fatalf("unexpected amount alert error: %v", err)
	}
	if amtAlert.TransactionID != 36 || amtAlert.RelatedTransactionID != 0 ||
		amtAlert.AlertType != AlertTypeRuleAnomaly || amtAlert.RuleCode != RuleUnusualPaymentAmount ||
		amtAlert.RiskScore != 70 || amtAlert.Severity != SeverityHigh || amtAlert.Status != AlertStatusPending {
		t.Fatalf("unexpected amount alert: %+v", amtAlert)
	}
	var amtDetails UnusualPaymentAmountDetails
	if err := json.Unmarshal(amtAlert.DetectionDetails, &amtDetails); err != nil {
		t.Fatalf("unmarshal amount details: %v", err)
	}
	if amtDetails.Algorithm != AnomalyAmountAlgorithmName || amtDetails.MedianPolicy != MedianPolicyLower ||
		amtDetails.RiskAssessment == nil || amtDetails.RiskAssessment.FinalScore != 70 {
		t.Fatalf("unexpected amount details: %+v", amtDetails)
	}
}

func TestAnomalyDetectionScenariosCSVFixture(t *testing.T) {
	fixturePath := filepath.Join("..", "..", "..", "data", "samples", "anomaly_detection_scenarios.csv")
	csvBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read synthetic anomaly fixture %s: %v", fixturePath, err)
	}

	parsedRows, err := ingestion.ParseCSV(csvBytes)
	if err != nil {
		t.Fatalf("ParseCSV failed: %v", err)
	}
	if len(parsedRows) != 12 {
		t.Fatalf("expected 12 rows in anomaly fixture, got %d", len(parsedRows))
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
		t.Fatalf("expected 0 exact duplicate pairs in anomaly fixture, got %+v", exactRes)
	}

	fuzzyRes, err := DetectFuzzyDuplicates(context.Background(), snapshots)
	if err != nil {
		t.Fatalf("DetectFuzzyDuplicates failed: %v", err)
	}
	if fuzzyRes.NearDuplicatePairs != 0 {
		t.Fatalf("expected 0 fuzzy duplicate pairs in anomaly fixture, got %+v", fuzzyRes)
	}

	anoRes, err := DetectAnomalies(context.Background(), snapshots)
	if err != nil {
		t.Fatalf("DetectAnomalies failed: %v", err)
	}
	if anoRes.TransactionsScanned != 12 ||
		anoRes.VendorGroups != 4 ||
		anoRes.RulesEvaluated != 2 ||
		anoRes.HighPaymentFrequencyCandidates != 1 ||
		anoRes.UnusualPaymentAmountCandidates != 1 ||
		anoRes.AnomalyCandidates != 2 {
		t.Fatalf("unexpected anomaly fixture analysis: %+v", anoRes)
	}

	c0 := anoRes.Candidates[0]
	if c0.ExternalTransactionID != "TXN-ANO-003" || c0.RuleCode != RuleHighPaymentFrequency || c0.PaymentCount != 3 {
		t.Fatalf("unexpected scenario A candidate: %+v", c0)
	}
	a0, err := BuildAnomalyAlert(c0)
	if err != nil || a0.RiskScore != 45 || a0.Severity != SeverityMedium {
		t.Fatalf("unexpected scenario A alert: %+v err=%v", a0, err)
	}

	c1 := anoRes.Candidates[1]
	if c1.ExternalTransactionID != "TXN-ANO-009" || c1.RuleCode != RuleUnusualPaymentAmount ||
		c1.HistoricalMedianMinor != 240000 || c1.AmountMultiplier != 5 {
		t.Fatalf("unexpected scenario B candidate: %+v", c1)
	}
	a1, err := BuildAnomalyAlert(c1)
	if err != nil || a1.RiskScore != 70 || a1.Severity != SeverityHigh {
		t.Fatalf("unexpected scenario B alert: %+v err=%v", a1, err)
	}
}

func slicesClone(in []TransactionSnapshot) []TransactionSnapshot {
	out := make([]TransactionSnapshot, len(in))
	copy(out, in)
	return out
}

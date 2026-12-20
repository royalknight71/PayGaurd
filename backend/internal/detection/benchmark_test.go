package detection

import (
	"context"
	"fmt"
	"testing"
	"time"
)

var (
	benchExactSink ExactDetectionAnalysis
	benchFuzzySink FuzzyDetectionAnalysis
	benchAnomSink  AnomalyDetectionAnalysis
	benchDistSink  int
)

func buildExactBenchmarkDataset(size int, distribution string) []TransactionSnapshot {
	baseTime := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	snapshots := make([]TransactionSnapshot, 0, size)

	switch distribution {
	case "mostly_unique":
		// ~2% of rows form duplicate pairs; 98% are unique keys.
		dupPairs := max(1, size/100)
		idx := 1
		for p := 0; p < dupPairs && len(snapshots)+2 <= size; p++ {
			ts := baseTime.Add(time.Duration(p) * time.Hour)
			for k := 0; k < 2; k++ {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-EX-U-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-EX-U-%04d", p+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVEXU%05d", p+1),
					Currency:                   "INR",
					AmountMinor:                250000 + int64(p*100),
					TransactionTimestamp:       ts.Add(time.Duration(k) * 10 * time.Minute),
				})
				idx++
			}
		}
		for len(snapshots) < size {
			snapshots = append(snapshots, TransactionSnapshot{
				ID:                         int64(idx),
				IngestionBatchID:           1,
				ExternalTransactionID:      fmt.Sprintf("BM-EX-U-%06d", idx),
				VendorID:                   fmt.Sprintf("VND-UNQ-%06d", idx),
				NormalizedInvoiceReference: fmt.Sprintf("INVUNQ%06d", idx),
				Currency:                   "INR",
				AmountMinor:                100000 + int64(idx*13),
				TransactionTimestamp:       baseTime.Add(time.Duration(idx) * time.Minute),
			})
			idx++
		}

	case "moderate_duplicates":
		// ~20% of rows belong to 2-item and 3-item duplicate groups.
		targetDupRows := size / 5
		idx := 1
		g := 0
		for len(snapshots) < targetDupRows && len(snapshots)+2 <= size {
			groupLen := 2
			if g%3 == 0 && len(snapshots)+3 <= targetDupRows {
				groupLen = 3
			}
			ts := baseTime.Add(time.Duration(g) * time.Hour)
			for k := 0; k < groupLen; k++ {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-EX-M-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-EX-M-%04d", g+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVEXM%05d", g+1),
					Currency:                   "INR",
					AmountMinor:                300000 + int64(g*100),
					TransactionTimestamp:       ts.Add(time.Duration(k) * 15 * time.Minute),
				})
				idx++
			}
			g++
		}
		for len(snapshots) < size {
			snapshots = append(snapshots, TransactionSnapshot{
				ID:                         int64(idx),
				IngestionBatchID:           1,
				ExternalTransactionID:      fmt.Sprintf("BM-EX-M-%06d", idx),
				VendorID:                   fmt.Sprintf("VND-UNQ-%06d", idx),
				NormalizedInvoiceReference: fmt.Sprintf("INVUNQ%06d", idx),
				Currency:                   "INR",
				AmountMinor:                120000 + int64(idx*17),
				TransactionTimestamp:       baseTime.Add(time.Duration(idx) * time.Minute),
			})
			idx++
		}

	case "concentrated_duplicates":
		// Concentrated duplicate buckets sized safely within MaxCandidatePairsPerRun (10,000):
		// e.g. 10,000 -> 100 groups of 14 items (9,100 pairs); 5,000 -> 50 groups of 15 items (5,250 pairs);
		// 1,000 -> 10 groups of 20 items (1,900 pairs); 100 -> 2 groups of 10 items (90 pairs).
		groupCount := 100
		groupLen := 14
		switch {
		case size <= 100:
			groupCount, groupLen = 2, 10
		case size <= 1000:
			groupCount, groupLen = 10, 20
		case size <= 5000:
			groupCount, groupLen = 50, 15
		}
		idx := 1
		for g := 0; g < groupCount && len(snapshots)+groupLen <= size; g++ {
			ts := baseTime.Add(time.Duration(g) * 2 * time.Hour)
			for k := 0; k < groupLen; k++ {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-EX-C-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-EX-C-%04d", g+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVEXC%05d", g+1),
					Currency:                   "INR",
					AmountMinor:                500000 + int64(g*250),
					TransactionTimestamp:       ts.Add(time.Duration(k) * 5 * time.Minute),
				})
				idx++
			}
		}
		for len(snapshots) < size {
			snapshots = append(snapshots, TransactionSnapshot{
				ID:                         int64(idx),
				IngestionBatchID:           1,
				ExternalTransactionID:      fmt.Sprintf("BM-EX-C-%06d", idx),
				VendorID:                   fmt.Sprintf("VND-UNQ-%06d", idx),
				NormalizedInvoiceReference: fmt.Sprintf("INVUNQ%06d", idx),
				Currency:                   "INR",
				AmountMinor:                140000 + int64(idx*19),
				TransactionTimestamp:       baseTime.Add(time.Duration(idx) * time.Minute),
			})
			idx++
		}
	}

	return snapshots
}

func buildFuzzyBenchmarkDataset(size int, distribution string) []TransactionSnapshot {
	baseTime := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	snapshots := make([]TransactionSnapshot, 0, size)
	idx := 1

	appendUniqueFiller := func() {
		for len(snapshots) < size {
			snapshots = append(snapshots, TransactionSnapshot{
				ID:                         int64(idx),
				IngestionBatchID:           1,
				ExternalTransactionID:      fmt.Sprintf("BM-FZ-%06d", idx),
				VendorID:                   fmt.Sprintf("VND-FZUNQ-%06d", idx),
				NormalizedInvoiceReference: fmt.Sprintf("INVUNQ%06d", idx),
				Currency:                   "INR",
				AmountMinor:                110000 + int64(idx*11),
				TransactionTimestamp:       baseTime.Add(time.Duration(idx) * time.Minute),
			})
			idx++
		}
	}

	switch distribution {
	case "small_buckets":
		// Many 2-item buckets (~40% of rows): half near-duplicate (dist 1), half non-matching (dist 4).
		bucketCount := max(1, size/5)
		for b := 0; b < bucketCount && len(snapshots)+2 <= size; b++ {
			invA := fmt.Sprintf("INVFZ%05d", b+1)
			invB := fmt.Sprintf("INVFZ%05d", b+1)
			if b%2 == 0 {
				invB = invB[:len(invB)-1] + "X" // distance 1 -> match
			} else {
				invB = "ALT" + invB[3:len(invB)-2] + "ZZ" // distance > 2 -> non-match
			}
			ts := baseTime.Add(time.Duration(b) * time.Hour)
			for k, inv := range []string{invA, invB} {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-FZ-S-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-FZS-%04d", b+1),
					NormalizedInvoiceReference: inv,
					Currency:                   "INR",
					AmountMinor:                220000 + int64(b*100),
					TransactionTimestamp:       ts.Add(time.Duration(k) * time.Hour),
				})
				idx++
			}
		}
		appendUniqueFiller()

	case "moderate_buckets":
		// 10-item buckets within 30d window: 10,000 -> 100 buckets * 45 = 4,500 comparisons.
		bucketLen := 10
		bucketCount := max(1, size/(bucketLen*2))
		for b := 0; b < bucketCount && len(snapshots)+bucketLen <= size; b++ {
			ts := baseTime.Add(time.Duration(b) * 2 * time.Hour)
			for k := 0; k < bucketLen; k++ {
				inv := fmt.Sprintf("INVMOD%03d%02d", b+1, k)
				if k == 1 {
					inv = fmt.Sprintf("INVMOD%03d0X", b+1) // near-dup of k==0 (edit distance 1)
				} else if k >= 2 {
					// Ensure each k>=2 item differs in >=4 distinct positions from all other items.
					ch := byte('A' + k)
					inv = fmt.Sprintf("INVALT%c%c%c%c%03d", ch, ch, ch, ch, b+1)
				}
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-FZ-M-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-FZM-%04d", b+1),
					NormalizedInvoiceReference: inv,
					Currency:                   "INR",
					AmountMinor:                310000 + int64(b*100),
					TransactionTimestamp:       ts.Add(time.Duration(k) * 2 * time.Hour),
				})
				idx++
			}
		}
		appendUniqueFiller()

	case "concentrated_buckets":
		// Concentrated 40-item buckets staying below MaxComparisons (50,000):
		// 10,000 -> 50 buckets * 780 = 39,000 examined pairs; 5,000 -> 40 buckets * 780 = 31,200;
		// 1,000 -> 15 buckets * 780 = 11,700; 100 -> 2 buckets * 780? No, 2 buckets of 25 = 600 pairs.
		bucketLen := 40
		bucketCount := 50
		switch {
		case size <= 100:
			bucketLen, bucketCount = 25, 2
		case size <= 1000:
			bucketLen, bucketCount = 40, 15
		case size <= 5000:
			bucketLen, bucketCount = 40, 40
		}
		for b := 0; b < bucketCount && len(snapshots)+bucketLen <= size; b++ {
			ts := baseTime.Add(time.Duration(b) * time.Hour)
			for k := 0; k < bucketLen; k++ {
				// Distinct length-12 invoices (dist >= 3 for most pairs, dist 1 for k=0/1)
				inv := fmt.Sprintf("INVC%02d%c%c%c%03d", b%100, 'A'+(k%26), 'Z'-(k%26), 'A'+((k*3)%26), k)
				if k == 0 {
					inv = fmt.Sprintf("INVC%02dAAA000", b%100)
				} else if k == 1 {
					inv = fmt.Sprintf("INVC%02dAAA001", b%100)
				}
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-FZ-C-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-FZC-%04d", b+1),
					NormalizedInvoiceReference: inv,
					Currency:                   "INR",
					AmountMinor:                420000 + int64(b*100),
					TransactionTimestamp:       ts.Add(time.Duration(k) * time.Hour),
				})
				idx++
			}
		}
		appendUniqueFiller()

	case "varying_lengths":
		// Cycles across short (6), medium (12), and long (24) invoice lengths in matching 4-item buckets.
		bucketCount := max(1, size/8)
		for b := 0; b < bucketCount && len(snapshots)+4 <= size; b++ {
			ts := baseTime.Add(time.Duration(b) * 2 * time.Hour)
			var invs [4]string
			switch b % 3 {
			case 0: // length 6
				invs = [4]string{"INV101", "INV102", "XYZ999", "ABC888"}
			case 1: // length 12
				invs = [4]string{"INV202600101", "INV202600102", "INV999988887", "INV555544443"}
			default: // length 24
				invs = [4]string{
					"INVOICE2026DEC0000000101",
					"INVOICE2026DEC0000000102",
					"INVOICE2026DEC9999999999",
					"INVOICE2026DEC8888888888",
				}
			}
			for k, inv := range invs {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-FZ-L-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-FZL-%04d", b+1),
					NormalizedInvoiceReference: inv,
					Currency:                   "INR",
					AmountMinor:                510000 + int64(b*100),
					TransactionTimestamp:       ts.Add(time.Duration(k) * 3 * time.Hour),
				})
				idx++
			}
		}
		appendUniqueFiller()
	}

	return snapshots
}

func buildAnomalyBenchmarkDataset(size int, distribution string) []TransactionSnapshot {
	baseTime := time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)
	snapshots := make([]TransactionSnapshot, 0, size)
	idx := 1

	switch distribution {
	case "many_vendors":
		// Distributed across size/2 vendors (2 txns each, spaced 48h apart -> low candidate volume).
		vendorCount := max(1, size/2)
		for v := 0; v < vendorCount && len(snapshots) < size; v++ {
			for k := 0; k < 2 && len(snapshots) < size; k++ {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-AN-MV-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-MV-%05d", v+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVANMV%06d", idx),
					Currency:                   "INR",
					AmountMinor:                200000 + int64((idx%50)*1000),
					TransactionTimestamp:       baseTime.Add(time.Duration(k*48) * time.Hour),
				})
				idx++
			}
		}

	case "concentrated_vendors":
		// Concentrated among 10 vendors (spaced 12h apart so baseline lookback & sliding window run heavily,
		// keeping candidates well below MaxAnomalyCandidatesPerRun = 10,000).
		vendorCount := 10
		perVendor := size / vendorCount
		for v := 0; v < vendorCount; v++ {
			count := perVendor
			if v == vendorCount-1 {
				count = size - len(snapshots)
			}
			for k := 0; k < count; k++ {
				amt := int64(250000 + (k%7)*15000)
				if k%25 == 24 {
					amt = 1500000 // periodic spike triggering Rule 2
				}
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-AN-CV-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-CV-%02d", v+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVANCV%06d", idx),
					Currency:                   "INR",
					AmountMinor:                amt,
					TransactionTimestamp:       baseTime.Add(time.Duration(k*16) * time.Hour),
				})
				idx++
			}
		}

	case "high_frequency":
		// Vendors receive 4-payment bursts within 12 hours, triggering HIGH_PAYMENT_FREQUENCY.
		burstVendors := max(1, size/4)
		for v := 0; v < burstVendors && len(snapshots) < size; v++ {
			ts := baseTime.Add(time.Duration(v) * 24 * time.Hour)
			for k := 0; k < 4 && len(snapshots) < size; k++ {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-AN-HF-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-HF-%05d", v+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVANHF%06d", idx),
					Currency:                   "INR",
					AmountMinor:                180000 + int64(k*10000),
					TransactionTimestamp:       ts.Add(time.Duration(k*3) * time.Hour),
				})
				idx++
			}
		}

	case "unusual_amount":
		// Each vendor has 10 historical payments (INR 2,000..2,900) over 50 days + 1 spike >= 6x median.
		vendors := max(1, size/11)
		for v := 0; v < vendors && len(snapshots) < size; v++ {
			for k := 0; k < 10 && len(snapshots) < size; k++ {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-AN-UA-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-UA-%05d", v+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVANUA%06d", idx),
					Currency:                   "INR",
					AmountMinor:                int64(200000 + k*10000),
					TransactionTimestamp:       baseTime.Add(time.Duration(k*5) * 24 * time.Hour),
				})
				idx++
			}
			if len(snapshots) < size {
				snapshots = append(snapshots, TransactionSnapshot{
					ID:                         int64(idx),
					IngestionBatchID:           1,
					ExternalTransactionID:      fmt.Sprintf("BM-AN-UA-%06d", idx),
					VendorID:                   fmt.Sprintf("VND-UA-%05d", v+1),
					NormalizedInvoiceReference: fmt.Sprintf("INVANUA%06d", idx),
					Currency:                   "INR",
					AmountMinor:                1600000,
					TransactionTimestamp:       baseTime.Add(55 * 24 * time.Hour),
				})
				idx++
			}
		}
	}

	return snapshots
}

func BenchmarkDetectExactDuplicates(b *testing.B) {
	sizes := []int{100, 1000, 5000, 10000}
	distributions := []string{"mostly_unique", "moderate_duplicates", "concentrated_duplicates"}

	for _, dist := range distributions {
		for _, size := range sizes {
			name := fmt.Sprintf("dist=%s/n=%d", dist, size)
			b.Run(name, func(b *testing.B) {
				dataset := buildExactBenchmarkDataset(size, dist)
				b.ReportAllocs()
				b.ResetTimer()

				var last ExactDetectionAnalysis
				for i := 0; i < b.N; i++ {
					res, err := DetectExactDuplicates(dataset)
					if err != nil {
						b.Fatalf("DetectExactDuplicates failed: %v", err)
					}
					last = res
				}
				b.StopTimer()
				benchExactSink = last
				b.ReportMetric(float64(last.TransactionsScanned), "txns/op")
				b.ReportMetric(float64(last.DuplicateGroups), "groups/op")
				b.ReportMetric(float64(last.CandidatePairs), "pairs/op")
			})
		}
	}
}

func BenchmarkLevenshteinDistance(b *testing.B) {
	cases := []struct {
		name string
		a    string
		b    string
	}{
		{name: "len6_edit1", a: "INV101", b: "INV102"},
		{name: "len16_edit2", a: "INVOICE202600101", b: "INVOICE202600199"},
		{name: "len32_edit2", a: "INVOICE2026DEC000000000000000101", b: "INVOICE2026DEC000000000000000199"},
		{name: "unicode_len16_edit1", a: "बीजक2026संदर्भ01", b: "बीजक2026संदर्भ02"},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			var d int
			for i := 0; i < b.N; i++ {
				d = LevenshteinDistance(tc.a, tc.b)
			}
			benchDistSink = d
		})
	}
}

func BenchmarkDetectFuzzyDuplicates(b *testing.B) {
	sizes := []int{100, 1000, 5000, 10000}
	distributions := []string{"small_buckets", "moderate_buckets", "concentrated_buckets", "varying_lengths"}
	ctx := context.Background()

	for _, dist := range distributions {
		for _, size := range sizes {
			name := fmt.Sprintf("dist=%s/n=%d", dist, size)
			b.Run(name, func(b *testing.B) {
				dataset := buildFuzzyBenchmarkDataset(size, dist)
				b.ReportAllocs()
				b.ResetTimer()

				var last FuzzyDetectionAnalysis
				for i := 0; i < b.N; i++ {
					res, err := DetectFuzzyDuplicates(ctx, dataset)
					if err != nil {
						b.Fatalf("DetectFuzzyDuplicates failed: %v", err)
					}
					last = res
				}
				b.StopTimer()
				benchFuzzySink = last
				b.ReportMetric(float64(last.TransactionsScanned), "txns/op")
				b.ReportMetric(float64(last.CandidateGroups), "groups/op")
				b.ReportMetric(float64(last.CandidatePairsExamined), "examined/op")
				b.ReportMetric(float64(last.SimilarityComparisons), "comparisons/op")
				b.ReportMetric(float64(last.NearDuplicatePairs), "pairs/op")
			})
		}
	}
}

func BenchmarkDetectAnomalies(b *testing.B) {
	sizes := []int{100, 1000, 5000, 10000}
	distributions := []string{"many_vendors", "concentrated_vendors", "high_frequency", "unusual_amount"}
	ctx := context.Background()

	for _, dist := range distributions {
		for _, size := range sizes {
			name := fmt.Sprintf("dist=%s/n=%d", dist, size)
			b.Run(name, func(b *testing.B) {
				dataset := buildAnomalyBenchmarkDataset(size, dist)
				b.ReportAllocs()
				b.ResetTimer()

				var last AnomalyDetectionAnalysis
				for i := 0; i < b.N; i++ {
					res, err := DetectAnomalies(ctx, dataset)
					if err != nil {
						b.Fatalf("DetectAnomalies failed: %v", err)
					}
					last = res
				}
				b.StopTimer()
				benchAnomSink = last
				b.ReportMetric(float64(last.TransactionsScanned), "txns/op")
				b.ReportMetric(float64(last.VendorGroups), "groups/op")
				b.ReportMetric(float64(last.HighPaymentFrequencyCandidates), "freq_hits/op")
				b.ReportMetric(float64(last.UnusualPaymentAmountCandidates), "amt_hits/op")
				b.ReportMetric(float64(last.AnomalyCandidates), "candidates/op")
			})
		}
	}
}

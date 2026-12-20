package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"testing"

	"github.com/royalknight71/PayGaurd/backend/internal/detection"
	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

func TestGenerateDataset_ReproducibilityAndContractCompliance(t *testing.T) {
	for _, size := range []int{100, 1000, 5000, 10000} {
		dsA, err := GenerateDataset(GeneratorConfig{Count: size, Seed: 2026, Scenario: ScenarioMixed})
		if err != nil {
			t.Fatalf("GenerateDataset(size=%d) failed: %v", size, err)
		}
		dsB, err := GenerateDataset(GeneratorConfig{Count: size, Seed: 2026, Scenario: ScenarioMixed})
		if err != nil {
			t.Fatalf("GenerateDataset repeat(size=%d) failed: %v", size, err)
		}

		if !bytes.Equal(dsA.CSVBytes, dsB.CSVBytes) {
			t.Fatalf("size=%d: identical seed produced non-identical CSV output", size)
		}
		if dsA.Manifest.TotalRows != size {
			t.Fatalf("expected %d rows, got %d", size, dsA.Manifest.TotalRows)
		}

		parsed, err := ingestion.ParseCSV(dsA.CSVBytes)
		if err != nil {
			t.Fatalf("size=%d: generated CSV rejected by ingestion.ParseCSV: %v", size, err)
		}
		if len(parsed) != size {
			t.Fatalf("size=%d: expected %d parsed rows, got %d", size, size, len(parsed))
		}
		if len(dsA.CSVBytes) > ingestion.MaxCSVFileBytes {
			t.Fatalf("size=%d: generated CSV exceeds MaxCSVFileBytes (%d > %d)", size, len(dsA.CSVBytes), ingestion.MaxCSVFileBytes)
		}
	}
}

func TestGenerateDataset_IndependentScenarioOracle(t *testing.T) {
	toSnapshots := func(t *testing.T, csvBytes []byte) []detection.TransactionSnapshot {
		t.Helper()
		records, err := csv.NewReader(bytes.NewReader(csvBytes)).ReadAll()
		if err != nil {
			t.Fatalf("csv read failed: %v", err)
		}
		parsed, err := ingestion.ParseCSV(csvBytes)
		if err != nil {
			t.Fatalf("ingestion.ParseCSV failed: %v", err)
		}
		if len(records)-1 != len(parsed) {
			t.Fatalf("row count mismatch")
		}
		snapshots := make([]detection.TransactionSnapshot, 0, len(parsed))
		for i, row := range parsed {
			validated, rowErr := ingestion.ValidateAndNormalizeRow(row)
			if rowErr != nil {
				t.Fatalf("row %d rejected by ValidateAndNormalizeRow: %+v", i, rowErr)
			}
			snapshots = append(snapshots, detection.TransactionSnapshot{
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
		return snapshots
	}

	t.Run("ordinary scenario produces zero findings", func(t *testing.T) {
		ds, err := GenerateDataset(GeneratorConfig{Count: 200, Seed: 7, Scenario: ScenarioOrdinary})
		if err != nil {
			t.Fatalf("GenerateDataset failed: %v", err)
		}
		snaps := toSnapshots(t, ds.CSVBytes)
		exact, err := detection.DetectExactDuplicates(snaps)
		if err != nil || exact.CandidatePairs != 0 {
			t.Fatalf("expected 0 exact pairs, got %+v err=%v", exact, err)
		}
		fuzzy, err := detection.DetectFuzzyDuplicates(context.Background(), snaps)
		if err != nil || fuzzy.NearDuplicatePairs != 0 {
			t.Fatalf("expected 0 fuzzy pairs, got %+v err=%v", fuzzy, err)
		}
		anomaly, err := detection.DetectAnomalies(context.Background(), snaps)
		if err != nil || anomaly.AnomalyCandidates != 0 {
			t.Fatalf("expected 0 anomalies, got %+v err=%v", anomaly, err)
		}
	})

	t.Run("mixed scenario matches independent manifest expectations", func(t *testing.T) {
		ds, err := GenerateDataset(GeneratorConfig{Count: 1000, Seed: 99, Scenario: ScenarioMixed})
		if err != nil {
			t.Fatalf("GenerateDataset failed: %v", err)
		}
		snaps := toSnapshots(t, ds.CSVBytes)
		exact, err := detection.DetectExactDuplicates(snaps)
		if err != nil {
			t.Fatalf("DetectExactDuplicates failed: %v", err)
		}
		if exact.CandidatePairs != ds.Manifest.ExpectedFindings.ExactDuplicatePairs {
			t.Fatalf("exact pairs: expected %d, got %d", ds.Manifest.ExpectedFindings.ExactDuplicatePairs, exact.CandidatePairs)
		}

		fuzzy, err := detection.DetectFuzzyDuplicates(context.Background(), snaps)
		if err != nil {
			t.Fatalf("DetectFuzzyDuplicates failed: %v", err)
		}
		if fuzzy.NearDuplicatePairs != ds.Manifest.ExpectedFindings.NearDuplicatePairs {
			t.Fatalf("fuzzy pairs: expected %d, got %d", ds.Manifest.ExpectedFindings.NearDuplicatePairs, fuzzy.NearDuplicatePairs)
		}

		anomaly, err := detection.DetectAnomalies(context.Background(), snaps)
		if err != nil {
			t.Fatalf("DetectAnomalies failed: %v", err)
		}
		if anomaly.HighPaymentFrequencyCandidates != ds.Manifest.ExpectedFindings.HighFrequencyAlerts ||
			anomaly.UnusualPaymentAmountCandidates != ds.Manifest.ExpectedFindings.UnusualAmountAlerts {
			t.Fatalf("anomalies mismatch: expected freq=%d amt=%d, got freq=%d amt=%d",
				ds.Manifest.ExpectedFindings.HighFrequencyAlerts,
				ds.Manifest.ExpectedFindings.UnusualAmountAlerts,
				anomaly.HighPaymentFrequencyCandidates,
				anomaly.UnusualPaymentAmountCandidates,
			)
		}
	})

	t.Run("rejects invalid counts and scenarios", func(t *testing.T) {
		if _, err := GenerateDataset(GeneratorConfig{Count: 0, Seed: 1, Scenario: ScenarioMixed}); err == nil {
			t.Fatal("expected error for count=0")
		}
		if _, err := GenerateDataset(GeneratorConfig{Count: MaxDatasetRows + 1, Seed: 1, Scenario: ScenarioMixed}); err == nil {
			t.Fatal("expected error for count > MaxDatasetRows")
		}
		if _, err := GenerateDataset(GeneratorConfig{Count: 10, Seed: 1, Scenario: "unknown"}); err == nil {
			t.Fatal("expected error for unknown scenario")
		}
	})
}

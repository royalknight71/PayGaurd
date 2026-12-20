package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	MaxDatasetRows = 10000

	ScenarioMixed        = "mixed"
	ScenarioOrdinary     = "ordinary"
	ScenarioExact        = "exact"
	ScenarioFuzzy        = "fuzzy"
	ScenarioFrequency    = "frequency"
	ScenarioUnusualAmt   = "unusual_amount"
	ScenarioConcentrated = "concentrated"
)

var validScenarios = map[string]bool{
	ScenarioMixed:        true,
	ScenarioOrdinary:     true,
	ScenarioExact:        true,
	ScenarioFuzzy:        true,
	ScenarioFrequency:    true,
	ScenarioUnusualAmt:   true,
	ScenarioConcentrated: true,
}

// GeneratorConfig controls deterministic synthetic transaction CSV generation.
type GeneratorConfig struct {
	Count        int
	Seed         int64
	Scenario     string
	OutPath      string
	ManifestPath string
}

// ExpectedFindings summarizes independently computed expected detections for injected scenarios.
type ExpectedFindings struct {
	ExactDuplicatePairs     int `json:"exact_duplicate_pairs"`
	NearDuplicatePairs      int `json:"near_duplicate_pairs"`
	HighFrequencyAlerts     int `json:"high_frequency_alerts"`
	UnusualAmountAlerts     int `json:"unusual_amount_alerts"`
	NegativeControlVendors  int `json:"negative_control_vendors"`
	InjectedExactGroups     int `json:"injected_exact_groups"`
	InjectedFuzzyPairs      int `json:"injected_fuzzy_pairs"`
	InjectedFrequencyBursts int `json:"injected_frequency_bursts"`
	InjectedAmountSpikes    int `json:"injected_amount_spikes"`
}

// DatasetManifest records reproducible metadata and independent scenario expectations.
type DatasetManifest struct {
	Seed             int64            `json:"seed"`
	Scenario         string           `json:"scenario"`
	TotalRows        int              `json:"total_rows"`
	Currency         string           `json:"currency"`
	GeneratedAtUTC   string           `json:"generated_at_utc"`
	ExpectedFindings ExpectedFindings `json:"expected_findings"`
	Notes            []string         `json:"notes"`
}

// GeneratedDataset holds the rendered CSV bytes and accompanying manifest.
type GeneratedDataset struct {
	CSVBytes []byte
	Manifest DatasetManifest
}

type syntheticRow struct {
	ExternalTransactionID string
	VendorID              string
	VendorName            string
	InvoiceReference      string
	AmountMinor           int64
	Currency              string
	Timestamp             time.Time
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "generate-dataset error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("generate-dataset", flag.ContinueOnError)
	count := fs.Int("count", 1000, "Number of synthetic transactions to generate (1..10000)")
	seed := fs.Int64("seed", 42, "Deterministic random seed")
	scenario := fs.String("scenario", ScenarioMixed, "Dataset scenario: ordinary, exact, fuzzy, frequency, unusual_amount, mixed, concentrated")
	outPath := fs.String("out", "", "Output CSV file path")
	manifestPath := fs.String("manifest", "", "Optional JSON manifest output path")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*outPath) == "" {
		return errors.New("-out CSV path is required")
	}

	cfg := GeneratorConfig{
		Count:        *count,
		Seed:         *seed,
		Scenario:     strings.TrimSpace(*scenario),
		OutPath:      strings.TrimSpace(*outPath),
		ManifestPath: strings.TrimSpace(*manifestPath),
	}

	dataset, err := GenerateDataset(cfg)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(cfg.OutPath), 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	if err := os.WriteFile(cfg.OutPath, dataset.CSVBytes, 0o644); err != nil {
		return fmt.Errorf("write CSV file: %w", err)
	}

	manifestJSON, err := json.MarshalIndent(dataset.Manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}

	if cfg.ManifestPath != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.ManifestPath), 0o755); err != nil {
			return fmt.Errorf("create manifest directory: %w", err)
		}
		if err := os.WriteFile(cfg.ManifestPath, append(manifestJSON, '\n'), 0o644); err != nil {
			return fmt.Errorf("write manifest file: %w", err)
		}
	}

	fmt.Printf("Generated %d synthetic transactions (%s, seed=%d) -> %s (%d bytes)\n",
		dataset.Manifest.TotalRows, dataset.Manifest.Scenario, dataset.Manifest.Seed, cfg.OutPath, len(dataset.CSVBytes))
	fmt.Printf("Expected findings: exact_pairs=%d, fuzzy_pairs=%d, high_freq=%d, unusual_amt=%d\n",
		dataset.Manifest.ExpectedFindings.ExactDuplicatePairs,
		dataset.Manifest.ExpectedFindings.NearDuplicatePairs,
		dataset.Manifest.ExpectedFindings.HighFrequencyAlerts,
		dataset.Manifest.ExpectedFindings.UnusualAmountAlerts,
	)
	return nil
}

// GenerateDataset deterministically synthesizes CSV transaction records and an independent
// scenario manifest matching PayGuard's Day 2 CSV ingestion contract.
func GenerateDataset(cfg GeneratorConfig) (GeneratedDataset, error) {
	if cfg.Count < 1 || cfg.Count > MaxDatasetRows {
		return GeneratedDataset{}, fmt.Errorf("count must be between 1 and %d (got %d)", MaxDatasetRows, cfg.Count)
	}
	if !validScenarios[cfg.Scenario] {
		return GeneratedDataset{}, fmt.Errorf("unsupported scenario %q", cfg.Scenario)
	}

	rng := rand.New(rand.NewPCG(uint64(cfg.Seed), uint64(cfg.Seed)^0x9e3779b97f4a7c15))
	baseTime := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	rows := make([]syntheticRow, 0, cfg.Count)
	expected := ExpectedFindings{}
	seq := 1

	nextTxnID := func(prefix string) string {
		id := fmt.Sprintf("SYN-%s-%06d", prefix, seq)
		seq++
		return id
	}

	switch cfg.Scenario {
	case ScenarioOrdinary:
		rows = append(rows, buildOrdinaryRows(rng, cfg.Count, baseTime, nextTxnID)...)
		expected.NegativeControlVendors = cfg.Count

	case ScenarioExact:
		groupCount := max(1, cfg.Count/20)
		for g := 0; g < groupCount && len(rows)+2 <= cfg.Count; g++ {
			vendorID := fmt.Sprintf("VND-EX-%04d", g+1)
			vendorName := fmt.Sprintf("Synthetic Exact Vendor %04d", g+1)
			invBase := fmt.Sprintf("INV-EX-%05d", 10000+g)
			amount := int64(250000 + rng.IntN(500000))
			ts := baseTime.Add(time.Duration(g) * 6 * time.Hour)
			rows = append(rows,
				syntheticRow{nextTxnID("EX"), vendorID, vendorName, invBase, amount, "INR", ts},
				syntheticRow{nextTxnID("EX"), vendorID, vendorName, strings.ToLower(strings.ReplaceAll(invBase, "-", "/")), amount, "INR", ts.Add(30 * time.Minute)},
			)
			expected.InjectedExactGroups++
			expected.ExactDuplicatePairs++
		}
		if rem := cfg.Count - len(rows); rem > 0 {
			rows = append(rows, buildOrdinaryRows(rng, rem, baseTime, nextTxnID)...)
			expected.NegativeControlVendors += rem
		}

	case ScenarioFuzzy:
		pairCount := max(1, cfg.Count/25)
		for p := 0; p < pairCount && len(rows)+2 <= cfg.Count; p++ {
			vendorID := fmt.Sprintf("VND-FZ-%04d", p+1)
			vendorName := fmt.Sprintf("Synthetic Fuzzy Vendor %04d", p+1)
			invA := fmt.Sprintf("INV-FZ%05d", 10000+p)
			invB := fmt.Sprintf("INV-FZ%05d", 10000+p)
			invB = invB[:len(invB)-1] + string(rune('A'+(p%9))) // 1-rune edit distance, len=10 >= 5, 90% similarity
			amount := int64(180000 + rng.IntN(400000))
			ts := baseTime.Add(time.Duration(p) * 4 * time.Hour)
			rows = append(rows,
				syntheticRow{nextTxnID("FZ"), vendorID, vendorName, invA, amount, "INR", ts},
				syntheticRow{nextTxnID("FZ"), vendorID, vendorName, invB, amount, "INR", ts.Add(2 * time.Hour)},
			)
			expected.InjectedFuzzyPairs++
			expected.NearDuplicatePairs++
		}
		// Inject one negative control fuzzy pair beyond 30-day window if space permits.
		if len(rows)+2 <= cfg.Count {
			rows = append(rows,
				syntheticRow{nextTxnID("FZNEG"), "VND-FZNEG-0001", "Fuzzy Negative Control", "INV-NEG10001", 310000, "INR", baseTime},
				syntheticRow{nextTxnID("FZNEG"), "VND-FZNEG-0001", "Fuzzy Negative Control", "INV-NEG10009", 310000, "INR", baseTime.Add(35 * 24 * time.Hour)},
			)
			expected.NegativeControlVendors++
		}
		if rem := cfg.Count - len(rows); rem > 0 {
			rows = append(rows, buildOrdinaryRows(rng, rem, baseTime, nextTxnID)...)
			expected.NegativeControlVendors += rem
		}

	case ScenarioFrequency:
		burstCount := max(1, cfg.Count/30)
		for b := 0; b < burstCount && len(rows)+3 <= cfg.Count; b++ {
			vendorID := fmt.Sprintf("VND-FRQ-%04d", b+1)
			vendorName := fmt.Sprintf("Synthetic Burst Vendor %04d", b+1)
			ts := baseTime.Add(time.Duration(b) * 24 * time.Hour)
			for k := 0; k < 3; k++ {
				rows = append(rows, syntheticRow{
					ExternalTransactionID: nextTxnID("FRQ"),
					VendorID:              vendorID,
					VendorName:            vendorName,
					InvoiceReference:      fmt.Sprintf("INV-FRQ-%04d-%d", b+1, k+1),
					AmountMinor:           int64(110000 + k*15000 + b*100),
					Currency:              "INR",
					Timestamp:             ts.Add(time.Duration(k) * 2 * time.Hour),
				})
			}
			expected.InjectedFrequencyBursts++
			expected.HighFrequencyAlerts++
		}
		if rem := cfg.Count - len(rows); rem > 0 {
			rows = append(rows, buildOrdinaryRows(rng, rem, baseTime, nextTxnID)...)
			expected.NegativeControlVendors += rem
		}

	case ScenarioUnusualAmt:
		spikeVendors := max(1, cfg.Count/40)
		for s := 0; s < spikeVendors && len(rows)+7 <= cfg.Count; s++ {
			vendorID := fmt.Sprintf("VND-AMT-%04d", s+1)
			vendorName := fmt.Sprintf("Synthetic Spike Vendor %04d", s+1)
			// 6 historical baseline transactions spaced 5 days apart (within 90d, outside 24h)
			for k := 0; k < 6; k++ {
				rows = append(rows, syntheticRow{
					ExternalTransactionID: nextTxnID("AMT"),
					VendorID:              vendorID,
					VendorName:            vendorName,
					InvoiceReference:      fmt.Sprintf("INV-AMT-%04d-%02d", s+1, k+1),
					AmountMinor:           int64(200000 + k*10000), // INR 2,000..2,500; median = 220,000
					Currency:              "INR",
					Timestamp:             baseTime.Add(time.Duration(k*5) * 24 * time.Hour),
				})
			}
			// 7th transaction spikes >= 5x median and >= INR 10,000 (1,000,000 paise).
			rows = append(rows, syntheticRow{
				ExternalTransactionID: nextTxnID("AMT"),
				VendorID:              vendorID,
				VendorName:            vendorName,
				InvoiceReference:      fmt.Sprintf("INV-AMT-%04d-SPIKE", s+1),
				AmountMinor:           1500000, // INR 15,000 (> 6x median)
				Currency:              "INR",
				Timestamp:             baseTime.Add(35 * 24 * time.Hour),
			})
			expected.InjectedAmountSpikes++
			expected.UnusualAmountAlerts++
		}
		if rem := cfg.Count - len(rows); rem > 0 {
			rows = append(rows, buildOrdinaryRows(rng, rem, baseTime, nextTxnID)...)
			expected.NegativeControlVendors += rem
		}

	case ScenarioMixed:
		exactGroups := max(1, cfg.Count/100)
		fuzzyPairs := max(1, cfg.Count/100)
		freqBursts := max(1, cfg.Count/100)
		amtSpikes := max(1, cfg.Count/150)

		for g := 0; g < exactGroups && len(rows)+2 <= cfg.Count; g++ {
			vendorID := fmt.Sprintf("VND-MIXEX-%04d", g+1)
			vendorName := fmt.Sprintf("\"Meridian Supplies, Unit %04d\"", g+1)
			inv := fmt.Sprintf("INV-MXE-%05d", 1000+g)
			amount := int64(320000 + g*1000)
			ts := baseTime.Add(time.Duration(g) * 3 * time.Hour)
			rows = append(rows,
				syntheticRow{nextTxnID("MXE"), vendorID, vendorName, inv, amount, "INR", ts},
				syntheticRow{nextTxnID("MXE"), vendorID, vendorName, strings.ToLower(inv), amount, "INR", ts.Add(15 * time.Minute)},
			)
			expected.InjectedExactGroups++
			expected.ExactDuplicatePairs++
		}
		for p := 0; p < fuzzyPairs && len(rows)+2 <= cfg.Count; p++ {
			vendorID := fmt.Sprintf("VND-MIXFZ-%04d", p+1)
			vendorName := fmt.Sprintf("Mixed Fuzzy Vendor %04d", p+1)
			invA := fmt.Sprintf("INV-MXF%05d", 2000+p)
			invB := invA[:len(invA)-1] + "X"
			amount := int64(410000 + p*1000)
			ts := baseTime.Add(time.Duration(p) * 4 * time.Hour)
			rows = append(rows,
				syntheticRow{nextTxnID("MXF"), vendorID, vendorName, invA, amount, "INR", ts},
				syntheticRow{nextTxnID("MXF"), vendorID, vendorName, invB, amount, "INR", ts.Add(90 * time.Minute)},
			)
			expected.InjectedFuzzyPairs++
			expected.NearDuplicatePairs++
		}
		for b := 0; b < freqBursts && len(rows)+3 <= cfg.Count; b++ {
			vendorID := fmt.Sprintf("VND-MIXFQ-%04d", b+1)
			vendorName := fmt.Sprintf("Mixed Burst Vendor %04d", b+1)
			ts := baseTime.Add(time.Duration(b) * 12 * time.Hour)
			for k := 0; k < 3; k++ {
				rows = append(rows, syntheticRow{
					nextTxnID("MXQ"),
					vendorID,
					vendorName,
					fmt.Sprintf("INV-MXQ-%04d-%d", b+1, k+1),
					int64(150000 + k*20000 + b*500),
					"INR",
					ts.Add(time.Duration(k) * time.Hour),
				})
			}
			expected.InjectedFrequencyBursts++
			expected.HighFrequencyAlerts++
		}
		for s := 0; s < amtSpikes && len(rows)+7 <= cfg.Count; s++ {
			vendorID := fmt.Sprintf("VND-MIXAM-%04d", s+1)
			vendorName := fmt.Sprintf("Mixed Spike Vendor %04d", s+1)
			for k := 0; k < 6; k++ {
				rows = append(rows, syntheticRow{
					nextTxnID("MXA"),
					vendorID,
					vendorName,
					fmt.Sprintf("INV-MXA-%04d-%02d", s+1, k+1),
					int64(200000 + k*5000),
					"INR",
					baseTime.Add(time.Duration(k*4) * 24 * time.Hour),
				})
			}
			rows = append(rows, syntheticRow{
				nextTxnID("MXA"),
				vendorID,
				vendorName,
				fmt.Sprintf("INV-MXA-%04d-99", s+1),
				1400000,
				"INR",
				baseTime.Add(30 * 24 * time.Hour),
			})
			expected.InjectedAmountSpikes++
			expected.UnusualAmountAlerts++
		}
		if rem := cfg.Count - len(rows); rem > 0 {
			rows = append(rows, buildOrdinaryRows(rng, rem, baseTime, nextTxnID)...)
			expected.NegativeControlVendors += rem
		}

	case ScenarioConcentrated:
		// Concentrates records into large buckets for stress/limit benchmarking (200 rows per matching key -> 19,900 pairs if unchecked).
		bucketSize := 150
		if cfg.Count < bucketSize {
			bucketSize = cfg.Count
		}
		bucketIdx := 0
		for len(rows) < cfg.Count {
			take := min(bucketSize, cfg.Count-len(rows))
			vendorID := fmt.Sprintf("VND-CONC-%03d", bucketIdx+1)
			vendorName := fmt.Sprintf("Concentrated Vendor %03d", bucketIdx+1)
			for k := 0; k < take; k++ {
				rows = append(rows, syntheticRow{
					ExternalTransactionID: nextTxnID("CNC"),
					VendorID:              vendorID,
					VendorName:            vendorName,
					InvoiceReference:      fmt.Sprintf("INV-CONC-%03d", bucketIdx+1),
					AmountMinor:           500000,
					Currency:              "INR",
					Timestamp:             baseTime.Add(time.Duration(k) * 5 * time.Minute),
				})
			}
			if take >= 2 {
				expected.InjectedExactGroups++
				expected.ExactDuplicatePairs += (take * (take - 1)) / 2
			}
			if take >= 3 {
				expected.HighFrequencyAlerts += take - 2
			}
			bucketIdx++
		}
	}

	// Deterministic shuffle to avoid unnatural clustering in CSV order.
	rng.Shuffle(len(rows), func(i, j int) {
		rows[i], rows[j] = rows[j], rows[i]
	})

	csvBytes, err := encodeSyntheticCSV(rows)
	if err != nil {
		return GeneratedDataset{}, err
	}

	manifest := DatasetManifest{
		Seed:             cfg.Seed,
		Scenario:         cfg.Scenario,
		TotalRows:        len(rows),
		Currency:         "INR",
		GeneratedAtUTC:   time.Now().UTC().Format(time.RFC3339),
		ExpectedFindings: expected,
		Notes: []string{
			"All vendor IDs, names, and transaction references are synthetic test fixtures.",
			"Ordinary negative-control rows use unique VND-ORD-* vendor IDs to prevent cross-scenario collisions.",
			"Concentrated workloads exceeding 10,000 candidate pairs intentionally exercise detection workload limits.",
		},
	}

	return GeneratedDataset{
		CSVBytes: csvBytes,
		Manifest: manifest,
	}, nil
}

func buildOrdinaryRows(rng *rand.Rand, count int, baseTime time.Time, nextTxnID func(string) string) []syntheticRow {
	rows := make([]syntheticRow, 0, count)
	for i := 0; i < count; i++ {
		idx := i + 1
		amountMinor := int64(50000 + rng.IntN(900000)) // INR 500.00 .. 9,500.00
		offsetMinutes := i*7 + rng.IntN(5)
		rows = append(rows, syntheticRow{
			ExternalTransactionID: nextTxnID("ORD"),
			VendorID:              fmt.Sprintf("VND-ORD-%05d", idx),
			VendorName:            fmt.Sprintf("Ordinary Vendor %05d", idx),
			InvoiceReference:      fmt.Sprintf("INV-ORD-%06d", 100000+idx),
			AmountMinor:           amountMinor,
			Currency:              "INR",
			Timestamp:             baseTime.Add(time.Duration(offsetMinutes) * time.Minute),
		})
	}
	return rows
}

func encodeSyntheticCSV(rows []syntheticRow) ([]byte, error) {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)

	if err := writer.Write([]string{
		"external_transaction_id",
		"vendor_id",
		"vendor_name",
		"invoice_reference",
		"amount",
		"currency",
		"transaction_timestamp",
	}); err != nil {
		return nil, err
	}

	for _, row := range rows {
		amountStr := strconv.FormatInt(row.AmountMinor/100, 10) + fmt.Sprintf(".%02d", row.AmountMinor%100)
		if err := writer.Write([]string{
			row.ExternalTransactionID,
			row.VendorID,
			row.VendorName,
			row.InvoiceReference,
			amountStr,
			row.Currency,
			row.Timestamp.UTC().Format(time.RFC3339),
		}); err != nil {
			return nil, err
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

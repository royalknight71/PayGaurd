package config

import (
	"log/slog"
	"strings"
	"testing"
)

func mapLookup(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func TestLoadFromLookup_ValidConfigAndDefaults(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"DATABASE_URL": "postgres://payguard:secret@localhost:5432/payguard?sslmode=disable",
	}))
	if err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}

	if cfg.Env != "development" {
		t.Errorf("expected default Env=development, got %q", cfg.Env)
	}
	if cfg.Host != "127.0.0.1" {
		t.Errorf("expected default Host=127.0.0.1, got %q", cfg.Host)
	}
	if cfg.Port != 8080 {
		t.Errorf("expected default Port=8080, got %d", cfg.Port)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("expected default LogLevel=INFO, got %v", cfg.LogLevel)
	}
	if cfg.Addr() != "127.0.0.1:8080" {
		t.Errorf("expected Addr=127.0.0.1:8080, got %q", cfg.Addr())
	}
	expectedRisk := RiskScoringConfig{
		ExactBase:                80,
		ExactCloseTimeBonus:      10,
		FuzzyBase:                50,
		FuzzySingleEditBonus:     10,
		FuzzyHighSimilarityBonus: 10,
		FuzzyCloseTimeBonus:      10,
		FrequencyBase:            45,
		FrequencyHighCountBonus:  15,
		AmountBase:               55,
		AmountHighRatioBonus:     15,
	}
	if cfg.RiskScoring != expectedRisk {
		t.Errorf("expected default RiskScoring %+v, got %+v", expectedRisk, cfg.RiskScoring)
	}
}

func TestLoadFromLookup_CustomValidValues(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"APP_ENV":      "production",
		"APP_HOST":     "0.0.0.0",
		"APP_PORT":     "9090",
		"LOG_LEVEL":    "WARN",
		"DATABASE_URL": "postgresql://user:pass@db.internal:5432/payguard",
	}))
	if err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}

	if cfg.Env != "production" {
		t.Errorf("expected Env=production, got %q", cfg.Env)
	}
	if cfg.Host != "0.0.0.0" {
		t.Errorf("expected Host=0.0.0.0, got %q", cfg.Host)
	}
	if cfg.Port != 9090 {
		t.Errorf("expected Port=9090, got %d", cfg.Port)
	}
	if cfg.Addr() != "0.0.0.0:9090" {
		t.Errorf("expected Addr=0.0.0.0:9090, got %q", cfg.Addr())
	}
	if cfg.LogLevel != slog.LevelWarn {
		t.Errorf("expected LogLevel=WARN, got %v", cfg.LogLevel)
	}
}

func TestLoadFromLookup_IPv6Host(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"APP_HOST":     "::1",
		"APP_PORT":     "8080",
		"DATABASE_URL": "postgres://payguard:secret@localhost:5432/payguard",
	}))
	if err != nil {
		t.Fatalf("expected valid config for IPv6 host, got error: %v", err)
	}
	if cfg.Addr() != "[::1]:8080" {
		t.Errorf("expected Addr=[::1]:8080, got %q", cfg.Addr())
	}
}

func TestLoadFromLookup_InvalidHost(t *testing.T) {
	for _, rawHost := range []string{"http://localhost", "127.0.0.1:8080", "bad host"} {
		t.Run(rawHost, func(t *testing.T) {
			_, err := LoadFromLookup(mapLookup(map[string]string{
				"APP_HOST":     rawHost,
				"DATABASE_URL": "postgres://payguard:secret@localhost:5432/payguard",
			}))
			if err == nil {
				t.Fatalf("expected error for APP_HOST=%q, got nil", rawHost)
			}
		})
	}
}

func TestLoadFromLookup_MissingDatabaseURL(t *testing.T) {
	_, err := LoadFromLookup(mapLookup(map[string]string{
		"APP_ENV":  "development",
		"APP_PORT": "8080",
	}))
	if err == nil {
		t.Fatal("expected error when DATABASE_URL is missing, got nil")
	}
	if !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("expected error mentioning DATABASE_URL, got %v", err)
	}
}

func TestLoadFromLookup_InvalidDatabaseURL(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{name: "wrong scheme", url: "mysql://user:pass@localhost:3306/payguard"},
		{name: "missing host", url: "postgres:///payguard"},
		{name: "missing db name", url: "postgres://user:pass@localhost:5432/"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadFromLookup(mapLookup(map[string]string{
				"DATABASE_URL": tc.url,
			}))
			if err == nil {
				t.Fatalf("expected error for %s (%q), got nil", tc.name, tc.url)
			}
		})
	}
}

func TestLoadFromLookup_InvalidPort(t *testing.T) {
	for _, rawPort := range []string{"abc", "0", "-1", "65536"} {
		t.Run(rawPort, func(t *testing.T) {
			_, err := LoadFromLookup(mapLookup(map[string]string{
				"APP_PORT":     rawPort,
				"DATABASE_URL": "postgres://payguard:secret@localhost:5432/payguard",
			}))
			if err == nil {
				t.Fatalf("expected error for APP_PORT=%q, got nil", rawPort)
			}
		})
	}
}

func TestLoadFromLookup_InvalidLogLevel(t *testing.T) {
	_, err := LoadFromLookup(mapLookup(map[string]string{
		"LOG_LEVEL":    "trace",
		"DATABASE_URL": "postgres://payguard:secret@localhost:5432/payguard",
	}))
	if err == nil {
		t.Fatal("expected error for invalid LOG_LEVEL, got nil")
	}
}

func TestLoadFromLookup_InvalidEnv(t *testing.T) {
	_, err := LoadFromLookup(mapLookup(map[string]string{
		"APP_ENV":      "qa",
		"DATABASE_URL": "postgres://payguard:secret@localhost:5432/payguard",
	}))
	if err == nil {
		t.Fatal("expected error for invalid APP_ENV, got nil")
	}
}

func TestConfig_LogValueRedactsDatabaseURL(t *testing.T) {
	cfg := Config{
		Env:         "development",
		Port:        8080,
		DatabaseURL: "postgres://payguard:super_secret_password@localhost:5432/payguard",
		LogLevel:    slog.LevelInfo,
	}

	val := cfg.LogValue().String()
	if strings.Contains(val, "super_secret_password") {
		t.Fatalf("LogValue exposed database password: %s", val)
	}
	if !strings.Contains(val, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in LogValue, got: %s", val)
	}
}

func TestLoadFromLookup_RiskScoringWeights(t *testing.T) {
	t.Run("accepts valid overrides including explicit zero and 100", func(t *testing.T) {
		cfg, err := LoadFromLookup(mapLookup(map[string]string{
			"DATABASE_URL":                     "postgres://payguard:secret@localhost:5432/payguard",
			"RISK_EXACT_BASE":                  "100",
			"RISK_EXACT_CLOSE_TIME_BONUS":      "0",
			"RISK_FUZZY_BASE":                  "40",
			"RISK_FUZZY_SINGLE_EDIT_BONUS":     "15",
			"RISK_FUZZY_HIGH_SIMILARITY_BONUS": "5",
			"RISK_FUZZY_CLOSE_TIME_BONUS":      "0",
			"RISK_FREQUENCY_BASE":              "35",
			"RISK_FREQUENCY_HIGH_COUNT_BONUS":  "25",
			"RISK_AMOUNT_BASE":                 "60",
			"RISK_AMOUNT_HIGH_RATIO_BONUS":     "20",
		}))
		if err != nil {
			t.Fatalf("expected valid risk overrides, got error: %v", err)
		}
		if cfg.RiskScoring.ExactBase != 100 || cfg.RiskScoring.ExactCloseTimeBonus != 0 ||
			cfg.RiskScoring.FuzzyBase != 40 || cfg.RiskScoring.FuzzySingleEditBonus != 15 ||
			cfg.RiskScoring.FuzzyHighSimilarityBonus != 5 || cfg.RiskScoring.FuzzyCloseTimeBonus != 0 ||
			cfg.RiskScoring.FrequencyBase != 35 || cfg.RiskScoring.FrequencyHighCountBonus != 25 ||
			cfg.RiskScoring.AmountBase != 60 || cfg.RiskScoring.AmountHighRatioBonus != 20 {
			t.Fatalf("unexpected RiskScoring overrides: %+v", cfg.RiskScoring)
		}
	})

	riskKeys := []string{
		"RISK_EXACT_BASE",
		"RISK_EXACT_CLOSE_TIME_BONUS",
		"RISK_FUZZY_BASE",
		"RISK_FUZZY_SINGLE_EDIT_BONUS",
		"RISK_FUZZY_HIGH_SIMILARITY_BONUS",
		"RISK_FUZZY_CLOSE_TIME_BONUS",
		"RISK_FREQUENCY_BASE",
		"RISK_FREQUENCY_HIGH_COUNT_BONUS",
		"RISK_AMOUNT_BASE",
		"RISK_AMOUNT_HIGH_RATIO_BONUS",
	}

	for _, key := range riskKeys {
		for _, bad := range []string{"abc", "10.5", "-1", "101"} {
			t.Run(key+"="+bad, func(t *testing.T) {
				_, err := LoadFromLookup(mapLookup(map[string]string{
					"DATABASE_URL": "postgres://payguard:secret@localhost:5432/payguard",
					key:            bad,
				}))
				if err == nil {
					t.Fatalf("expected error for %s=%q, got nil", key, bad)
				}
				if !strings.Contains(err.Error(), key) {
					t.Errorf("expected error mentioning %s, got %v", key, err)
				}
			})
		}
	}
}

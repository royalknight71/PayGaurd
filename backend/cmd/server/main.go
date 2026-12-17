package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/royalknight71/PayGaurd/backend/internal/config"
	"github.com/royalknight71/PayGaurd/backend/internal/database"
	"github.com/royalknight71/PayGaurd/backend/internal/detection"
	apphttp "github.com/royalknight71/PayGaurd/backend/internal/http"
	"github.com/royalknight71/PayGaurd/backend/internal/ingestion"
)

const (
	startupTimeout  = 10 * time.Second
	shutdownTimeout = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stderr, nil)).Error("invalid application configuration", slog.String("error", err.Error()))
		return err
	}

	logger := newLogger(cfg)
	logger.Info("starting payguard backend",
		slog.String("env", cfg.Env),
		slog.String("addr", cfg.Addr()),
		slog.String("log_level", cfg.LogLevel.String()),
	)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), startupTimeout)
	defer cancelStartup()

	pool, err := database.NewPool(startupCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to connect to postgresql", slog.String("error", err.Error()))
		return err
	}
	defer pool.Close()

	logger.Info("postgresql connection pool established")

	ingestionRepo := ingestion.NewPostgresRepository(pool)
	ingestionService := ingestion.NewService(ingestionRepo, logger)

	detectionRepo := detection.NewPostgresRepository(pool)
	riskPolicy := detection.RiskPolicy{
		PolicyVersion:            detection.RiskPolicyVersionV1,
		ExactBase:                cfg.RiskScoring.ExactBase,
		ExactCloseTimeBonus:      cfg.RiskScoring.ExactCloseTimeBonus,
		FuzzyBase:                cfg.RiskScoring.FuzzyBase,
		FuzzySingleEditBonus:     cfg.RiskScoring.FuzzySingleEditBonus,
		FuzzyHighSimilarityBonus: cfg.RiskScoring.FuzzyHighSimilarityBonus,
		FuzzyCloseTimeBonus:      cfg.RiskScoring.FuzzyCloseTimeBonus,
		FrequencyBase:            cfg.RiskScoring.FrequencyBase,
		FrequencyHighCountBonus:  cfg.RiskScoring.FrequencyHighCountBonus,
		AmountBase:               cfg.RiskScoring.AmountBase,
		AmountHighRatioBonus:     cfg.RiskScoring.AmountHighRatioBonus,
	}
	detectionService, err := detection.NewServiceWithPolicy(detectionRepo, riskPolicy, logger)
	if err != nil {
		logger.Error("invalid detection risk policy", slog.String("error", err.Error()))
		return err
	}
	logger.Info("detection risk policy initialized",
		slog.String("policy_version", riskPolicy.PolicyVersion),
		slog.Int("exact_base", riskPolicy.ExactBase),
		slog.Int("fuzzy_base", riskPolicy.FuzzyBase),
		slog.Int("frequency_base", riskPolicy.FrequencyBase),
		slog.Int("amount_base", riskPolicy.AmountBase),
	)

	router := apphttp.NewRouter(logger, pool, ingestionService, detectionService)
	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	serverErrCh := make(chan error, 1)
	go func() {
		logger.Info("http server listening", slog.String("addr", srv.Addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
		close(serverErrCh)
	}()

	select {
	case err := <-serverErrCh:
		if err != nil {
			logger.Error("http server terminated unexpectedly", slog.String("error", err.Error()))
			return err
		}
	case <-signalCtx.Done():
		logger.Info("shutdown signal received, draining http server")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful http server shutdown failed", slog.String("error", err.Error()))
		return err
	}

	logger.Info("payguard backend stopped cleanly")
	return nil
}

func newLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}
	if cfg.Env == "production" || cfg.Env == "staging" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

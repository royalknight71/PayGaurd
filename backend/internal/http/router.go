package http

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/royalknight71/PayGaurd/backend/internal/http/handlers"
	"github.com/royalknight71/PayGaurd/backend/internal/http/middleware"
)

const defaultReadinessTimeout = 2 * time.Second

// NewRouter configures HTTP routes and essential middleware for the PayGuard API.
func NewRouter(logger *slog.Logger, pinger handlers.Pinger, ingestionSvc handlers.IngestionService, detectionSvc handlers.DetectionService) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", handlers.Health)
	mux.HandleFunc("GET /ready", handlers.NewReadyHandler(pinger, logger, defaultReadinessTimeout))

	ingestionHandler := handlers.NewIngestionHandler(ingestionSvc, logger)
	mux.HandleFunc("POST /api/v1/transactions/import", ingestionHandler.ImportTransactions)
	mux.HandleFunc("GET /api/v1/transactions", ingestionHandler.ListTransactions)
	mux.HandleFunc("GET /api/v1/ingestion/batches", ingestionHandler.ListIngestionBatches)
	mux.HandleFunc("GET /api/v1/ingestion/batches/{id}", ingestionHandler.GetIngestionBatch)

	detectionHandler := handlers.NewDetectionHandler(detectionSvc, logger)
	mux.HandleFunc("GET /api/v1/dashboard/summary", detectionHandler.GetDashboardSummary)
	mux.HandleFunc("POST /api/v1/detection/exact", detectionHandler.RunExactDetection)
	mux.HandleFunc("POST /api/v1/detection/fuzzy", detectionHandler.RunFuzzyDetection)
	mux.HandleFunc("POST /api/v1/detection/anomalies", detectionHandler.RunAnomalyDetection)
	mux.HandleFunc("GET /api/v1/alerts", detectionHandler.ListAlerts)
	mux.HandleFunc("GET /api/v1/alerts/{id}", detectionHandler.GetAlert)
	mux.HandleFunc("POST /api/v1/alerts/{id}/review", detectionHandler.ReviewAlert)
	mux.HandleFunc("GET /api/v1/audit-logs", detectionHandler.ListAuditLogs)
	mux.HandleFunc("GET /api/v1/reports/alerts.csv", detectionHandler.ExportAlertsCSV)

	var handler http.Handler = mux
	handler = middleware.Recover(logger)(handler)
	handler = middleware.RequestLogger(logger)(handler)
	return handler
}

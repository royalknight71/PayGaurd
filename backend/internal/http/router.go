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
func NewRouter(logger *slog.Logger, pinger handlers.Pinger) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", handlers.Health)
	mux.HandleFunc("GET /ready", handlers.NewReadyHandler(pinger, logger, defaultReadinessTimeout))

	// /api/v1 routes are reserved for future transaction ingestion, detection, and review endpoints.

	var handler http.Handler = mux
	handler = middleware.Recover(logger)(handler)
	handler = middleware.RequestLogger(logger)(handler)
	return handler
}

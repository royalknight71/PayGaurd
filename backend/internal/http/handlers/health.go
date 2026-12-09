package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/royalknight71/PayGaurd/backend/internal/http/response"
)

// Pinger represents the minimal database connectivity contract needed by the readiness probe.
type Pinger interface {
	Ping(ctx context.Context) error
}

type healthResponse struct {
	Status  string `json:"status"`
	Service string `json:"service"`
}

type readyResponse struct {
	Status   string `json:"status"`
	Database string `json:"database"`
}

// Health handles GET /health liveness checks without depending on database availability.
func Health(w http.ResponseWriter, _ *http.Request) {
	response.JSON(w, http.StatusOK, healthResponse{
		Status:  "ok",
		Service: "payguard",
	})
}

// NewReadyHandler returns a handler for GET /ready that checks database connectivity within timeout.
func NewReadyHandler(pinger Pinger, logger *slog.Logger, timeout time.Duration) http.HandlerFunc {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if pinger == nil {
			response.JSON(w, http.StatusServiceUnavailable, readyResponse{
				Status:   "not_ready",
				Database: "unavailable",
			})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()

		if err := pinger.Ping(ctx); err != nil {
			if logger != nil {
				logger.WarnContext(r.Context(), "readiness check failed", slog.String("error", err.Error()))
			}
			response.JSON(w, http.StatusServiceUnavailable, readyResponse{
				Status:   "not_ready",
				Database: "unavailable",
			})
			return
		}

		response.JSON(w, http.StatusOK, readyResponse{
			Status:   "ready",
			Database: "connected",
		})
	}
}

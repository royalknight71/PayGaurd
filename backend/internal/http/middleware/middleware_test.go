package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestLogger_PreservesHandlerAndLogsStatus(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test-Header", "preserved")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("created"))
	})

	handler := RequestLogger(logger)(inner)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/test?secret=ignore", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d", rec.Code)
	}
	if rec.Body.String() != "created" {
		t.Fatalf("expected body %q, got %q", "created", rec.Body.String())
	}
	if rec.Header().Get("X-Test-Header") != "preserved" {
		t.Fatalf("expected X-Test-Header to be preserved")
	}

	var logEntry map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &logEntry); err != nil {
		t.Fatalf("expected JSON log line, got %q (err: %v)", logBuf.String(), err)
	}
	if logEntry["method"] != http.MethodPost {
		t.Errorf("expected logged method POST, got %v", logEntry["method"])
	}
	if logEntry["path"] != "/api/v1/test" {
		t.Errorf("expected logged path /api/v1/test, got %v", logEntry["path"])
	}
	if logEntry["status"] != float64(http.StatusCreated) {
		t.Errorf("expected logged status 201, got %v", logEntry["status"])
	}
	if strings.Contains(logBuf.String(), "secret=ignore") {
		t.Errorf("query string leaked into logs: %s", logBuf.String())
	}
}

func TestRequestLogger_CapturesImplicit200Status(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	handler := RequestLogger(logger)(inner)
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var logEntry map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &logEntry); err != nil {
		t.Fatalf("expected JSON log line, got %v", err)
	}
	if logEntry["status"] != float64(http.StatusOK) {
		t.Errorf("expected logged status 200, got %v", logEntry["status"])
	}
}

func TestRecover_Returns500OnPanicWithoutStackTrace(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	panicking := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("unexpected nil pointer in service")
	})

	handler := Recover(logger)(panicking)
	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", rec.Code)
	}

	body := rec.Body.String()
	if strings.Contains(body, "unexpected nil pointer") || strings.Contains(body, "goroutine") {
		t.Fatalf("panic details or stack trace leaked to client: %s", body)
	}

	var errResp struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("expected valid JSON error body, got %v", err)
	}
	if errResp.Error.Code != "INTERNAL_ERROR" {
		t.Errorf("expected error code INTERNAL_ERROR, got %q", errResp.Error.Code)
	}

	if !strings.Contains(logBuf.String(), "unexpected nil pointer in service") {
		t.Errorf("expected panic diagnostic details in server log, got %s", logBuf.String())
	}
}

func TestRecover_PassesThroughNormalRequests(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("accepted"))
	})

	handler := Recover(logger)(okHandler)
	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status 202, got %d", rec.Code)
	}
	if rec.Body.String() != "accepted" {
		t.Fatalf("expected body %q, got %q", "accepted", rec.Body.String())
	}
}

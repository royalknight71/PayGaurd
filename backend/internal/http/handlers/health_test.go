package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakePinger struct {
	err         error
	sawDeadline bool
}

func (f *fakePinger) Ping(ctx context.Context) error {
	_, f.sawDeadline = ctx.Deadline()
	return f.err
}

func TestHealth_ReturnsOKWithoutDatabase(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	Health(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("expected application/json Content-Type, got %q", ct)
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected valid JSON body, got error: %v", err)
	}
	if body["status"] != "ok" || body["service"] != "payguard" {
		t.Errorf("unexpected health payload: %+v", body)
	}
}

func TestReady_ReturnsOKWhenDatabaseConnected(t *testing.T) {
	pinger := &fakePinger{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewReadyHandler(pinger, logger, 2*time.Second)

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if !pinger.sawDeadline {
		t.Error("expected Ping context to have a bounded deadline")
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected valid JSON body, got error: %v", err)
	}
	if body["status"] != "ready" || body["database"] != "connected" {
		t.Errorf("unexpected ready payload: %+v", body)
	}
}

func TestReady_Returns503WhenDatabaseUnavailable(t *testing.T) {
	pinger := &fakePinger{err: errors.New("dial tcp 127.0.0.1:5432: connection refused")}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewReadyHandler(pinger, logger, 2*time.Second)

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", rec.Code)
	}

	rawBody := rec.Body.String()
	if strings.Contains(rawBody, "connection refused") || strings.Contains(rawBody, "127.0.0.1") {
		t.Fatalf("raw internal database error leaked in response body: %s", rawBody)
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected valid JSON body, got error: %v", err)
	}
	if body["status"] != "not_ready" || body["database"] != "unavailable" {
		t.Errorf("unexpected not_ready payload: %+v", body)
	}
}

func TestReady_Returns503WhenPingerNil(t *testing.T) {
	handler := NewReadyHandler(nil, nil, 2*time.Second)

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", rec.Code)
	}
}

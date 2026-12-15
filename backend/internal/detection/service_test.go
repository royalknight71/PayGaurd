package detection

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakeDetectionStore struct {
	loadFn    func(ctx context.Context, limit int) ([]TransactionSnapshot, error)
	persistFn func(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error)
	listFn    func(ctx context.Context, query AlertListQuery) (AlertListResult, error)
}

func (f *fakeDetectionStore) LoadTransactionsForDetection(ctx context.Context, limit int) ([]TransactionSnapshot, error) {
	return f.loadFn(ctx, limit)
}

func (f *fakeDetectionStore) PersistExactDuplicateAlerts(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error) {
	if f.persistFn == nil {
		return PersistAlertsOutcome{}, nil
	}
	return f.persistFn(ctx, alerts)
}

func (f *fakeDetectionStore) ListAlerts(ctx context.Context, query AlertListQuery) (AlertListResult, error) {
	return f.listFn(ctx, query)
}

func TestService_RunExactDuplicateDetection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	baseTime := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

	t.Run("empty transaction database returns zero summary without persisting", func(t *testing.T) {
		persistCalled := false
		svc := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, limit int) ([]TransactionSnapshot, error) {
				if limit != MaxTransactionsPerRun+1 {
					t.Errorf("expected limit %d, got %d", MaxTransactionsPerRun+1, limit)
				}
				return []TransactionSnapshot{}, nil
			},
			persistFn: func(_ context.Context, _ []AlertToPersist) (PersistAlertsOutcome, error) {
				persistCalled = true
				return PersistAlertsOutcome{}, nil
			},
		}, logger)

		summary, err := svc.RunExactDuplicateDetection(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if persistCalled {
			t.Fatal("expected PersistExactDuplicateAlerts not to be called for empty dataset")
		}
		if summary.Status != DetectionStatusCompleted || summary.TransactionsScanned != 0 || summary.CandidatePairs != 0 {
			t.Fatalf("unexpected summary: %+v", summary)
		}
	})

	t.Run("no matching transactions returns zero candidate pairs", func(t *testing.T) {
		persistCalled := false
		svc := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return []TransactionSnapshot{
					makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 10000, baseTime),
					makeSnapshot(2, 1, "TXN-2", "V2", "INV2", "INR", 20000, baseTime),
				}, nil
			},
			persistFn: func(_ context.Context, _ []AlertToPersist) (PersistAlertsOutcome, error) {
				persistCalled = true
				return PersistAlertsOutcome{}, nil
			},
		}, logger)

		summary, err := svc.RunExactDuplicateDetection(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if persistCalled {
			t.Fatal("expected PersistExactDuplicateAlerts not to be called when no candidates exist")
		}
		if summary.TransactionsScanned != 2 || summary.DuplicateGroups != 0 || summary.CandidatePairs != 0 {
			t.Fatalf("unexpected summary: %+v", summary)
		}
	})

	t.Run("new alerts generated and existing alerts skipped accurately", func(t *testing.T) {
		var capturedAlerts []AlertToPersist
		svc := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return []TransactionSnapshot{
					makeSnapshot(8, 1, "TXN-DUP-001", "VND-301", "INV8801", "INR", 2500000, baseTime),
					makeSnapshot(9, 1, "TXN-DUP-002", "VND-301", "INV8801", "INR", 2500000, baseTime),
					makeSnapshot(10, 1, "TXN-DUP-003", "VND-302", "INV9902", "INR", 1450050, baseTime),
					makeSnapshot(11, 1, "TXN-DUP-004", "VND-302", "INV9902", "INR", 1450050, baseTime),
				}, nil
			},
			persistFn: func(_ context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error) {
				capturedAlerts = alerts
				return PersistAlertsOutcome{
					AlertsCreated:         1,
					AlertsAlreadyExisting: 1,
				}, nil
			},
		}, logger)

		summary, err := svc.RunExactDuplicateDetection(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(capturedAlerts) != 2 {
			t.Fatalf("expected 2 alerts passed to repository, got %d", len(capturedAlerts))
		}
		if summary.TransactionsScanned != 4 || summary.DuplicateGroups != 2 || summary.CandidatePairs != 2 {
			t.Fatalf("unexpected counts: %+v", summary)
		}
		if summary.AlertsCreated != 1 || summary.AlertsAlreadyExisting != 1 {
			t.Fatalf("unexpected created/skipped counts: %+v", summary)
		}
		if summary.CandidatePairs != summary.AlertsCreated+summary.AlertsAlreadyExisting {
			t.Fatalf("invariant candidate_pairs = created + existing violated: %+v", summary)
		}
	})

	t.Run("rejects dataset exceeding transaction limit without persisting", func(t *testing.T) {
		persistCalled := false
		over := make([]TransactionSnapshot, MaxTransactionsPerRun+1)
		for i := range over {
			over[i] = makeSnapshot(int64(i+1), 1, fmt.Sprintf("TXN-%d", i+1), "V1", fmt.Sprintf("INV-%d", i+1), "INR", 1000, baseTime)
		}

		svc := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return over, nil
			},
			persistFn: func(_ context.Context, _ []AlertToPersist) (PersistAlertsOutcome, error) {
				persistCalled = true
				return PersistAlertsOutcome{}, nil
			},
		}, logger)

		_, err := svc.RunExactDuplicateDetection(context.Background())
		var limitErr *LimitError
		if !errors.As(err, &limitErr) || limitErr.Code != ErrCodeTransactionLimitExceeded {
			t.Fatalf("expected transaction LimitError, got %v", err)
		}
		if persistCalled {
			t.Fatal("PersistExactDuplicateAlerts must not be called when limit is exceeded")
		}
	})

	t.Run("propagates repository load and persistence failures", func(t *testing.T) {
		loadErr := errors.New("connection timeout")
		svcLoadFail := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return nil, loadErr
			},
		}, logger)
		if _, err := svcLoadFail.RunExactDuplicateDetection(context.Background()); !errors.Is(err, loadErr) {
			t.Fatalf("expected load error, got %v", err)
		}

		persistErr := errors.New("deadlock detected")
		svcPersistFail := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return []TransactionSnapshot{
					makeSnapshot(1, 1, "TXN-1", "V1", "INV1", "INR", 10000, baseTime),
					makeSnapshot(2, 1, "TXN-2", "V1", "INV1", "INR", 10000, baseTime),
				}, nil
			},
			persistFn: func(_ context.Context, _ []AlertToPersist) (PersistAlertsOutcome, error) {
				return PersistAlertsOutcome{}, persistErr
			},
		}, logger)
		if _, err := svcPersistFail.RunExactDuplicateDetection(context.Background()); !errors.Is(err, persistErr) {
			t.Fatalf("expected persist error, got %v", err)
		}
	})
}

func TestService_ListAlerts(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("applies default limit and normalizes nil slice", func(t *testing.T) {
		svc := NewService(&fakeDetectionStore{
			listFn: func(_ context.Context, q AlertListQuery) (AlertListResult, error) {
				if q.Limit != DefaultAlertListLimit || q.Offset != 0 {
					t.Errorf("unexpected normalized query: %+v", q)
				}
				return AlertListResult{Alerts: nil, Limit: q.Limit, Offset: q.Offset}, nil
			},
		}, logger)

		res, err := svc.ListAlerts(context.Background(), AlertListQuery{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Alerts == nil || len(res.Alerts) != 0 {
			t.Fatalf("expected non-nil empty alerts slice, got %+v", res.Alerts)
		}
	})

	t.Run("validates limit, offset, and alert_type", func(t *testing.T) {
		svc := NewService(&fakeDetectionStore{}, logger)

		if _, err := svc.ListAlerts(context.Background(), AlertListQuery{Limit: -1}); !errors.Is(err, ErrInvalidLimit) {
			t.Errorf("expected ErrInvalidLimit, got %v", err)
		}
		if _, err := svc.ListAlerts(context.Background(), AlertListQuery{Limit: MaxAlertListLimit + 1}); !errors.Is(err, ErrInvalidLimit) {
			t.Errorf("expected ErrInvalidLimit, got %v", err)
		}
		if _, err := svc.ListAlerts(context.Background(), AlertListQuery{Limit: 10, Offset: -1}); !errors.Is(err, ErrInvalidOffset) {
			t.Errorf("expected ErrInvalidOffset, got %v", err)
		}
		if _, err := svc.ListAlerts(context.Background(), AlertListQuery{Limit: 10, AlertType: "bogus"}); !errors.Is(err, ErrInvalidAlertType) {
			t.Errorf("expected ErrInvalidAlertType, got %v", err)
		}
	})
}

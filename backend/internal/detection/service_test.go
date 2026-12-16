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

func (f *fakeDetectionStore) PersistDuplicateAlerts(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error) {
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

func TestService_RunFuzzyDuplicateDetection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("empty dataset returns zero summary without persisting", func(t *testing.T) {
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

		summary, err := svc.RunFuzzyDuplicateDetection(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if persistCalled {
			t.Fatal("expected PersistDuplicateAlerts not to be called for empty dataset")
		}
		if summary.Status != DetectionStatusCompleted || summary.TransactionsScanned != 0 || summary.NearDuplicatePairs != 0 {
			t.Fatalf("unexpected summary: %+v", summary)
		}
	})

	t.Run("no qualifying pairs returns zero near duplicates without persisting", func(t *testing.T) {
		persistCalled := false
		svc := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return []TransactionSnapshot{
					makeSnapshot(1, 1, "TXN-1", "V1", "INV1001", "INR", 10000, baseTime),
					makeSnapshot(2, 1, "TXN-2", "V1", "INV1001", "INR", 10000, baseTime.Add(time.Hour)),
					makeSnapshot(3, 1, "TXN-3", "V1", "INV9999", "INR", 10000, baseTime.Add(2*time.Hour)),
				}, nil
			},
			persistFn: func(_ context.Context, _ []AlertToPersist) (PersistAlertsOutcome, error) {
				persistCalled = true
				return PersistAlertsOutcome{}, nil
			},
		}, logger)

		summary, err := svc.RunFuzzyDuplicateDetection(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if persistCalled {
			t.Fatal("expected PersistDuplicateAlerts not to be called when no pairs qualify")
		}
		if summary.TransactionsScanned != 3 || summary.CandidateGroups != 1 || summary.CandidatePairsExamined != 3 ||
			summary.ExactMatchesSkipped != 1 || summary.SimilarityComparisons != 2 || summary.NearDuplicatePairs != 0 {
			t.Fatalf("unexpected summary: %+v", summary)
		}
	})

	t.Run("creates new alerts and counts existing skipped alerts", func(t *testing.T) {
		var capturedAlerts []AlertToPersist
		svc := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return []TransactionSnapshot{
					makeSnapshot(1, 1, "TXN-FUZ-001", "VND-FUZ-001", "INV1001", "INR", 500000, baseTime),
					makeSnapshot(2, 1, "TXN-FUZ-002", "VND-FUZ-001", "INV1007", "INR", 500000, baseTime.Add(24*time.Hour)),
					makeSnapshot(3, 1, "TXN-FUZ-003", "VND-FUZ-002", "INV2001", "INR", 1250000, baseTime),
					makeSnapshot(4, 1, "TXN-FUZ-004", "VND-FUZ-002", "INV20001", "INR", 1250000, baseTime.Add(48*time.Hour)),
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

		summary, err := svc.RunFuzzyDuplicateDetection(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(capturedAlerts) != 2 {
			t.Fatalf("expected 2 alerts passed to repository, got %d", len(capturedAlerts))
		}
		for _, a := range capturedAlerts {
			if a.AlertType != AlertTypeNearDuplicate || a.RiskScore != ProvisionalNearDuplicateRiskScore || a.Severity != ProvisionalNearDuplicateSeverity {
				t.Fatalf("unexpected alert payload: %+v", a)
			}
		}
		if summary.TransactionsScanned != 4 || summary.CandidateGroups != 2 || summary.CandidatePairsExamined != 2 ||
			summary.SimilarityComparisons != 2 || summary.NearDuplicatePairs != 2 ||
			summary.AlertsCreated != 1 || summary.AlertsAlreadyExisting != 1 {
			t.Fatalf("unexpected fuzzy summary: %+v", summary)
		}
	})

	t.Run("rejects dataset exceeding transaction limit without persisting", func(t *testing.T) {
		persistCalled := false
		over := make([]TransactionSnapshot, MaxTransactionsPerRun+1)
		for i := range over {
			over[i] = makeSnapshot(int64(i+1), 1, fmt.Sprintf("TXN-%d", i+1), "V1", fmt.Sprintf("INV%05d", i+1), "INR", 1000, baseTime)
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

		_, err := svc.RunFuzzyDuplicateDetection(context.Background())
		var limitErr *LimitError
		if !errors.As(err, &limitErr) || limitErr.Code != ErrCodeTransactionLimitExceeded {
			t.Fatalf("expected transaction LimitError, got %v", err)
		}
		if persistCalled {
			t.Fatal("PersistDuplicateAlerts must not be called when limit is exceeded")
		}
	})

	t.Run("propagates repository failures and context cancellation", func(t *testing.T) {
		loadErr := errors.New("db unavailable")
		svcLoadFail := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return nil, loadErr
			},
		}, logger)
		if _, err := svcLoadFail.RunFuzzyDuplicateDetection(context.Background()); !errors.Is(err, loadErr) {
			t.Fatalf("expected load error, got %v", err)
		}

		persistErr := errors.New("serialization failure")
		svcPersistFail := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return []TransactionSnapshot{
					makeSnapshot(1, 1, "TXN-1", "V1", "INV1001", "INR", 10000, baseTime),
					makeSnapshot(2, 1, "TXN-2", "V1", "INV1007", "INR", 10000, baseTime),
				}, nil
			},
			persistFn: func(_ context.Context, _ []AlertToPersist) (PersistAlertsOutcome, error) {
				return PersistAlertsOutcome{}, persistErr
			},
		}, logger)
		if _, err := svcPersistFail.RunFuzzyDuplicateDetection(context.Background()); !errors.Is(err, persistErr) {
			t.Fatalf("expected persist error, got %v", err)
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		svcCanceled := NewService(&fakeDetectionStore{
			loadFn: func(_ context.Context, _ int) ([]TransactionSnapshot, error) {
				return []TransactionSnapshot{
					makeSnapshot(1, 1, "TXN-1", "V1", "INV1001", "INR", 10000, baseTime),
				}, nil
			},
		}, logger)
		if _, err := svcCanceled.RunFuzzyDuplicateDetection(canceledCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

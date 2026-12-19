package ingestion

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
)

type fakeBatchStore struct {
	persistFn  func(ctx context.Context, input PersistBatchInput) (PersistBatchOutcome, error)
	getFn      func(ctx context.Context, batchID int64) (IngestionBatch, error)
	listTxnsFn func(ctx context.Context, query TransactionListQuery) (TransactionListResult, error)
	listBatFn  func(ctx context.Context, query BatchListQuery) (BatchListResult, error)
}

func (f *fakeBatchStore) PersistBatch(ctx context.Context, input PersistBatchInput) (PersistBatchOutcome, error) {
	return f.persistFn(ctx, input)
}

func (f *fakeBatchStore) GetBatchByID(ctx context.Context, batchID int64) (IngestionBatch, error) {
	return f.getFn(ctx, batchID)
}

func (f *fakeBatchStore) ListTransactions(ctx context.Context, query TransactionListQuery) (TransactionListResult, error) {
	return f.listTxnsFn(ctx, query)
}

func (f *fakeBatchStore) ListBatches(ctx context.Context, query BatchListQuery) (BatchListResult, error) {
	return f.listBatFn(ctx, query)
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestService_ImportCSV_ValidationIntraFileAndDBConflicts(t *testing.T) {
	csvPayload := validCSVHeader +
		"TXN001,V001,Alpha,INV-101,5000.00,INR,2026-12-01T10:30:00Z\n" + // 2: valid (first valid TXN001)
		"TXN001,V001,Alpha,inv_101,5000.00,INR,2026-12-01T16:00:00+05:30\n" + // 3: intra-file duplicate source record
		"TXN001,V001,Alpha,INV-101,8000.00,INR,2026-12-01T10:30:00Z\n" + // 4: intra-file conflict
		"TXN002,V002,Beta,INV-202,0,INR,2026-12-01T10:30:00Z\n" + // 5: invalid amount (not first valid TXN002)
		"TXN002,V002,Beta,INV-202,1000.00,INR,2026-12-01T10:30:00Z\n" + // 6: valid (first valid TXN002!)
		"TXN003,V003,Gamma,INV-303,2000.00,INR,2026-12-01T10:30:00Z\n" + // 7: distinct ID, same financial attrs as TXN004
		"TXN004,V003,Gamma,INV-303,2000.00,INR,2026-12-01T10:30:00Z\n" // 8: distinct ID, accepted

	var capturedInput PersistBatchInput
	store := &fakeBatchStore{
		persistFn: func(_ context.Context, input PersistBatchInput) (PersistBatchOutcome, error) {
			capturedInput = input
			// Simulate TXN003 already existing in DB from a previous batch with identical data.
			return PersistBatchOutcome{
				Batch: IngestionBatch{
					ID:           10,
					Status:       BatchStatusCompleted,
					TotalRows:    input.TotalRows,
					AcceptedRows: 3, // TXN001, TXN002, TXN004
					RejectedRows: input.PreRejectedCount + 1,
				},
				Replayed: false,
				ConflictErrors: []RowError{
					{
						RecordNumber: 7,
						Field:        "external_transaction_id",
						Code:         ErrCodeDuplicateSourceRecord,
						Message:      "Transaction has already been imported",
					},
				},
			}, nil
		},
	}

	svc := NewService(store, discardLogger())
	res, err := svc.ImportCSV(context.Background(), "../../evil/path\\sample.csv", []byte(csvPayload))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedInput.OriginalFilename != "sample.csv" {
		t.Errorf("expected sanitized filename sample.csv, got %q", capturedInput.OriginalFilename)
	}
	if len(capturedInput.Candidates) != 4 {
		t.Fatalf("expected 4 unique valid candidates (TXN001, TXN002, TXN003, TXN004), got %d", len(capturedInput.Candidates))
	}
	// Verify deterministic sorted order by ExternalTransactionID.
	for i := 1; i < len(capturedInput.Candidates); i++ {
		if capturedInput.Candidates[i-1].ExternalTransactionID >= capturedInput.Candidates[i].ExternalTransactionID {
			t.Fatalf("candidates not sorted deterministically: %+v", capturedInput.Candidates)
		}
	}

	if res.BatchID != 10 || res.Replayed {
		t.Errorf("unexpected batch id or replay flag: %+v", res)
	}
	if res.TotalRows != 7 || res.AcceptedRows != 3 || res.RejectedRows != 4 {
		t.Errorf("unexpected counts: %+v", res)
	}
	if res.Errors == nil || len(*res.Errors) != 4 {
		t.Fatalf("expected 4 errors sorted by record_number, got %+v", res.Errors)
	}
	wantOrder := []struct {
		rec  int
		code string
	}{
		{3, ErrCodeDuplicateSourceRecord},
		{4, ErrCodeTransactionIDConflict},
		{5, ErrCodeInvalidAmount},
		{7, ErrCodeDuplicateSourceRecord},
	}
	for i, w := range wantOrder {
		gotErr := (*res.Errors)[i]
		if gotErr.RecordNumber != w.rec || gotErr.Code != w.code {
			t.Errorf("error[%d]: expected rec=%d code=%s, got rec=%d code=%s", i, w.rec, w.code, gotErr.RecordNumber, gotErr.Code)
		}
	}
}

func TestService_ImportCSV_ReplayedUpload(t *testing.T) {
	csvPayload := validCSVHeader + "TXN001,V001,Alpha,INV101,100.00,INR,2026-12-01T10:00:00Z\n"
	store := &fakeBatchStore{
		persistFn: func(_ context.Context, input PersistBatchInput) (PersistBatchOutcome, error) {
			return PersistBatchOutcome{
				Batch: IngestionBatch{
					ID:           7,
					Status:       BatchStatusCompleted,
					TotalRows:    1,
					AcceptedRows: 1,
					RejectedRows: 0,
				},
				Replayed: true,
			}, nil
		},
	}

	svc := NewService(store, discardLogger())
	res, err := svc.ImportCSV(context.Background(), "upload.csv", []byte(csvPayload))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Replayed || res.BatchID != 7 {
		t.Errorf("expected replayed=true batch_id=7, got %+v", res)
	}
	if res.Errors != nil || res.ErrorsTruncated != nil {
		t.Errorf("expected Errors and ErrorsTruncated omitted on replay, got errors=%v truncated=%v", res.Errors, res.ErrorsTruncated)
	}
}

func TestService_ImportCSV_ErrorTruncation(t *testing.T) {
	var b strings.Builder
	b.WriteString(validCSVHeader)
	totalBad := MaxReturnedErrors + 25
	for i := 1; i <= totalBad; i++ {
		b.WriteString(fmt.Sprintf("TXN%04d,V001,Alpha,INV%d,0,INR,2026-12-01T10:00:00Z\n", i, i))
	}

	store := &fakeBatchStore{
		persistFn: func(_ context.Context, input PersistBatchInput) (PersistBatchOutcome, error) {
			return PersistBatchOutcome{
				Batch: IngestionBatch{
					ID:           1,
					Status:       BatchStatusCompleted,
					TotalRows:    input.TotalRows,
					AcceptedRows: 0,
					RejectedRows: input.PreRejectedCount,
				},
			}, nil
		},
	}

	svc := NewService(store, discardLogger())
	res, err := svc.ImportCSV(context.Background(), "many_errors.csv", []byte(b.String()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.RejectedRows != totalBad {
		t.Errorf("expected RejectedRows=%d, got %d", totalBad, res.RejectedRows)
	}
	if res.Errors == nil || len(*res.Errors) != MaxReturnedErrors {
		t.Fatalf("expected truncated error list length %d, got %v", MaxReturnedErrors, res.Errors)
	}
	if res.ErrorsTruncated == nil || !*res.ErrorsTruncated {
		t.Errorf("expected ErrorsTruncated=true")
	}
}

func TestService_ImportCSV_RepositoryFailure(t *testing.T) {
	csvPayload := validCSVHeader + "TXN001,V001,Alpha,INV101,100.00,INR,2026-12-01T10:00:00Z\n"
	store := &fakeBatchStore{
		persistFn: func(_ context.Context, _ PersistBatchInput) (PersistBatchOutcome, error) {
			return PersistBatchOutcome{}, errors.New("connection reset by peer")
		},
	}

	svc := NewService(store, discardLogger())
	_, err := svc.ImportCSV(context.Background(), "upload.csv", []byte(csvPayload))
	if err == nil {
		t.Fatal("expected error from repository failure, got nil")
	}
}

func TestService_ListTransactionsAndBatches(t *testing.T) {
	t.Run("applies defaults, trims search, and normalizes nil slices", func(t *testing.T) {
		store := &fakeBatchStore{
			listTxnsFn: func(_ context.Context, q TransactionListQuery) (TransactionListResult, error) {
				if q.Limit != DefaultTransactionListLimit || q.Offset != 0 || q.Search != "INV-101" {
					t.Errorf("unexpected query: %+v", q)
				}
				return TransactionListResult{Transactions: nil, Limit: q.Limit, Offset: q.Offset, Total: 0}, nil
			},
			listBatFn: func(_ context.Context, q BatchListQuery) (BatchListResult, error) {
				if q.Limit != DefaultBatchListLimit || q.Offset != 0 {
					t.Errorf("unexpected batch query: %+v", q)
				}
				return BatchListResult{Batches: nil, Limit: q.Limit, Offset: q.Offset, Total: 0}, nil
			},
		}
		svc := NewService(store, discardLogger())

		txns, err := svc.ListTransactions(context.Background(), TransactionListQuery{Search: "  INV-101  "})
		if err != nil {
			t.Fatalf("ListTransactions unexpected error: %v", err)
		}
		if txns.Transactions == nil || len(txns.Transactions) != 0 {
			t.Fatalf("expected non-nil empty transactions slice, got %+v", txns.Transactions)
		}

		batches, err := svc.ListBatches(context.Background(), BatchListQuery{})
		if err != nil {
			t.Fatalf("ListBatches unexpected error: %v", err)
		}
		if batches.Batches == nil || len(batches.Batches) != 0 {
			t.Fatalf("expected non-nil empty batches slice, got %+v", batches.Batches)
		}
	})

	t.Run("validates limits, offsets, and search length", func(t *testing.T) {
		svc := NewService(&fakeBatchStore{}, discardLogger())

		if _, err := svc.ListTransactions(context.Background(), TransactionListQuery{Limit: -1}); !errors.Is(err, ErrInvalidLimit) {
			t.Errorf("expected ErrInvalidLimit, got %v", err)
		}
		if _, err := svc.ListTransactions(context.Background(), TransactionListQuery{Limit: MaxTransactionListLimit + 1}); !errors.Is(err, ErrInvalidLimit) {
			t.Errorf("expected ErrInvalidLimit, got %v", err)
		}
		if _, err := svc.ListTransactions(context.Background(), TransactionListQuery{Limit: 10, Offset: -1}); !errors.Is(err, ErrInvalidOffset) {
			t.Errorf("expected ErrInvalidOffset, got %v", err)
		}
		if _, err := svc.ListTransactions(context.Background(), TransactionListQuery{Limit: 10, Search: strings.Repeat("a", MaxSearchQueryLen+1)}); !errors.Is(err, ErrInvalidSearch) {
			t.Errorf("expected ErrInvalidSearch, got %v", err)
		}

		if _, err := svc.ListBatches(context.Background(), BatchListQuery{Limit: 101}); !errors.Is(err, ErrInvalidLimit) {
			t.Errorf("expected ErrInvalidLimit, got %v", err)
		}
		if _, err := svc.ListBatches(context.Background(), BatchListQuery{Limit: 10, Offset: -5}); !errors.Is(err, ErrInvalidOffset) {
			t.Errorf("expected ErrInvalidOffset, got %v", err)
		}
	})
}

package ingestion

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrBatchNotFound is returned when an ingestion batch ID does not exist.
var ErrBatchNotFound = errors.New("ingestion batch not found")

// PersistBatchInput holds validated batch metadata and sorted transaction candidates for persistence.
type PersistBatchInput struct {
	OriginalFilename string
	FileHash         string
	TotalRows        int
	PreRejectedCount int
	Candidates       []ValidatedTransaction
}

// PersistBatchOutcome reports the persisted or replayed batch and any database-level row conflicts.
type PersistBatchOutcome struct {
	Batch          IngestionBatch
	Replayed       bool
	ConflictErrors []RowError
}

// PostgresRepository handles transactional PostgreSQL persistence for CSV ingestion.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository creates a repository backed by a pgx connection pool.
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// PersistBatch atomically creates an ingestion batch, inserts non-conflicting transactions,
// classifies existing external_transaction_id collisions, and finalizes batch statistics.
// Under PostgreSQL READ COMMITTED isolation, concurrent identical file uploads synchronize on
// uq_ingestion_batches_file_hash so only one creates the batch and the other sees the committed replay.
func (r *PostgresRepository) PersistBatch(ctx context.Context, input PersistBatchInput) (PersistBatchOutcome, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return PersistBatchOutcome{}, fmt.Errorf("begin ingestion transaction: %w", err)
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()

	batch, created, err := insertOrFetchBatch(ctx, tx, input.OriginalFilename, input.FileHash)
	if err != nil {
		return PersistBatchOutcome{}, err
	}

	if !created {
		if batch.Status != BatchStatusCompleted {
			return PersistBatchOutcome{}, fmt.Errorf("existing ingestion batch %d is in unexpected status %q", batch.ID, batch.Status)
		}
		if err := tx.Commit(ctx); err != nil {
			return PersistBatchOutcome{}, fmt.Errorf("commit replay lookup transaction: %w", err)
		}
		return PersistBatchOutcome{
			Batch:    batch,
			Replayed: true,
		}, nil
	}

	acceptedCount := 0
	dbRejectedCount := 0
	conflictErrors := make([]RowError, 0)

	for _, candidate := range input.Candidates {
		inserted, err := insertTransactionIfAbsent(ctx, tx, batch.ID, candidate)
		if err != nil {
			return PersistBatchOutcome{}, err
		}
		if inserted {
			acceptedCount++
			continue
		}

		existing, err := getTransactionByExternalID(ctx, tx, candidate.ExternalTransactionID)
		if err != nil {
			return PersistBatchOutcome{}, err
		}

		dbRejectedCount++
		if SameFinancialIdentity(candidate, existing) {
			conflictErrors = append(conflictErrors, RowError{
				RecordNumber: candidate.RecordNumber,
				Field:        "external_transaction_id",
				Code:         ErrCodeDuplicateSourceRecord,
				Message:      "Transaction has already been imported",
			})
		} else {
			conflictErrors = append(conflictErrors, RowError{
				RecordNumber: candidate.RecordNumber,
				Field:        "external_transaction_id",
				Code:         ErrCodeTransactionIDConflict,
				Message:      "Transaction identifier conflicts with an existing record",
			})
		}
	}

	totalRejected := input.PreRejectedCount + dbRejectedCount
	completedBatch, err := completeBatch(ctx, tx, batch.ID, input.TotalRows, acceptedCount, totalRejected)
	if err != nil {
		return PersistBatchOutcome{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return PersistBatchOutcome{}, fmt.Errorf("commit ingestion transaction: %w", err)
	}

	return PersistBatchOutcome{
		Batch:          completedBatch,
		Replayed:       false,
		ConflictErrors: conflictErrors,
	}, nil
}

// GetBatchByID retrieves persisted metadata and statistics for a single ingestion batch.
func (r *PostgresRepository) GetBatchByID(ctx context.Context, batchID int64) (IngestionBatch, error) {
	const query = `
		SELECT id, original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, created_at, completed_at
		FROM ingestion_batches
		WHERE id = $1
	`
	var batch IngestionBatch
	err := r.pool.QueryRow(ctx, query, batchID).Scan(
		&batch.ID,
		&batch.OriginalFilename,
		&batch.FileHash,
		&batch.Status,
		&batch.TotalRows,
		&batch.AcceptedRows,
		&batch.RejectedRows,
		&batch.CreatedAt,
		&batch.CompletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return IngestionBatch{}, ErrBatchNotFound
		}
		return IngestionBatch{}, fmt.Errorf("query ingestion batch: %w", err)
	}
	return batch, nil
}

var ilikeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// ListTransactions retrieves bounded, stably ordered transactions with optional server-side search.
func (r *PostgresRepository) ListTransactions(ctx context.Context, query TransactionListQuery) (TransactionListResult, error) {
	whereClause := ""
	var countArgs []any
	var selectArgs []any

	if query.Search != "" {
		pattern := "%" + ilikeEscaper.Replace(query.Search) + "%"
		whereClause = `
			WHERE (
				external_transaction_id ILIKE $1 ESCAPE '\'
				OR vendor_id ILIKE $1 ESCAPE '\'
				OR vendor_name ILIKE $1 ESCAPE '\'
				OR invoice_reference ILIKE $1 ESCAPE '\'
				OR normalized_invoice_reference ILIKE $1 ESCAPE '\'
			)
		`
		countArgs = []any{pattern}
		selectArgs = []any{pattern, query.Limit, query.Offset}
	} else {
		selectArgs = []any{query.Limit, query.Offset}
	}

	countQuery := "SELECT COUNT(*) FROM transactions " + whereClause
	var total int64
	if err := r.pool.QueryRow(ctx, countQuery, countArgs...).Scan(&total); err != nil {
		return TransactionListResult{}, fmt.Errorf("count transactions: %w", err)
	}

	limitPlaceholder := "$1"
	offsetPlaceholder := "$2"
	if query.Search != "" {
		limitPlaceholder = "$2"
		offsetPlaceholder = "$3"
	}

	selectQuery := fmt.Sprintf(`
		SELECT
			id,
			ingestion_batch_id,
			external_transaction_id,
			vendor_id,
			vendor_name,
			invoice_reference,
			normalized_invoice_reference,
			amount_minor,
			currency,
			transaction_timestamp,
			created_at
		FROM transactions
		%s
		ORDER BY transaction_timestamp DESC, id DESC
		LIMIT %s OFFSET %s
	`, whereClause, limitPlaceholder, offsetPlaceholder)

	rows, err := r.pool.Query(ctx, selectQuery, selectArgs...)
	if err != nil {
		return TransactionListResult{}, fmt.Errorf("query transactions: %w", err)
	}
	defer rows.Close()

	transactions := make([]TransactionRecord, 0)
	for rows.Next() {
		var rec TransactionRecord
		var amountMinor int64
		var currency string
		var txnTS time.Time
		var createdAt time.Time

		if err := rows.Scan(
			&rec.ID,
			&rec.IngestionBatchID,
			&rec.ExternalTransactionID,
			&rec.VendorID,
			&rec.VendorName,
			&rec.InvoiceReference,
			&rec.NormalizedInvoiceReference,
			&amountMinor,
			&currency,
			&txnTS,
			&createdAt,
		); err != nil {
			return TransactionListResult{}, fmt.Errorf("scan transaction row: %w", err)
		}

		rec.AmountMinor = strconv.FormatInt(amountMinor, 10)
		rec.Currency = strings.TrimSpace(currency)
		rec.TransactionTimestamp = txnTS.UTC()
		rec.CreatedAt = createdAt.UTC()
		transactions = append(transactions, rec)
	}

	if err := rows.Err(); err != nil {
		return TransactionListResult{}, fmt.Errorf("iterate transaction rows: %w", err)
	}

	return TransactionListResult{
		Transactions: transactions,
		Limit:        query.Limit,
		Offset:       query.Offset,
		Total:        total,
	}, nil
}

// ListBatches retrieves bounded, stably ordered ingestion batches ordered most recent first.
func (r *PostgresRepository) ListBatches(ctx context.Context, query BatchListQuery) (BatchListResult, error) {
	const countQuery = `SELECT COUNT(*) FROM ingestion_batches`
	var total int64
	if err := r.pool.QueryRow(ctx, countQuery).Scan(&total); err != nil {
		return BatchListResult{}, fmt.Errorf("count ingestion batches: %w", err)
	}

	const selectQuery = `
		SELECT id, original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, created_at, completed_at
		FROM ingestion_batches
		ORDER BY created_at DESC, id DESC
		LIMIT $1 OFFSET $2
	`
	rows, err := r.pool.Query(ctx, selectQuery, query.Limit, query.Offset)
	if err != nil {
		return BatchListResult{}, fmt.Errorf("query ingestion batches: %w", err)
	}
	defer rows.Close()

	batches := make([]IngestionBatch, 0)
	for rows.Next() {
		var batch IngestionBatch
		var createdAt time.Time
		if err := rows.Scan(
			&batch.ID,
			&batch.OriginalFilename,
			&batch.FileHash,
			&batch.Status,
			&batch.TotalRows,
			&batch.AcceptedRows,
			&batch.RejectedRows,
			&createdAt,
			&batch.CompletedAt,
		); err != nil {
			return BatchListResult{}, fmt.Errorf("scan ingestion batch row: %w", err)
		}
		batch.CreatedAt = createdAt.UTC()
		if batch.CompletedAt != nil {
			utc := batch.CompletedAt.UTC()
			batch.CompletedAt = &utc
		}
		batches = append(batches, batch)
	}

	if err := rows.Err(); err != nil {
		return BatchListResult{}, fmt.Errorf("iterate ingestion batch rows: %w", err)
	}

	return BatchListResult{
		Batches: batches,
		Limit:   query.Limit,
		Offset:  query.Offset,
		Total:   total,
	}, nil
}

func insertOrFetchBatch(ctx context.Context, tx pgx.Tx, filename, fileHash string) (IngestionBatch, bool, error) {
	const insertQuery = `
		INSERT INTO ingestion_batches (original_filename, file_hash, status)
		VALUES ($1, $2, $3)
		ON CONFLICT (file_hash) DO NOTHING
		RETURNING id, original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, created_at, completed_at
	`
	var batch IngestionBatch
	err := tx.QueryRow(ctx, insertQuery, filename, fileHash, BatchStatusProcessing).Scan(
		&batch.ID,
		&batch.OriginalFilename,
		&batch.FileHash,
		&batch.Status,
		&batch.TotalRows,
		&batch.AcceptedRows,
		&batch.RejectedRows,
		&batch.CreatedAt,
		&batch.CompletedAt,
	)
	if err == nil {
		return batch, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return IngestionBatch{}, false, fmt.Errorf("insert ingestion batch: %w", err)
	}

	const selectQuery = `
		SELECT id, original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, created_at, completed_at
		FROM ingestion_batches
		WHERE file_hash = $1
	`
	err = tx.QueryRow(ctx, selectQuery, fileHash).Scan(
		&batch.ID,
		&batch.OriginalFilename,
		&batch.FileHash,
		&batch.Status,
		&batch.TotalRows,
		&batch.AcceptedRows,
		&batch.RejectedRows,
		&batch.CreatedAt,
		&batch.CompletedAt,
	)
	if err != nil {
		return IngestionBatch{}, false, fmt.Errorf("fetch existing ingestion batch: %w", err)
	}
	return batch, false, nil
}

func insertTransactionIfAbsent(ctx context.Context, tx pgx.Tx, batchID int64, t ValidatedTransaction) (bool, error) {
	const insertTxnQuery = `
		INSERT INTO transactions (
			ingestion_batch_id,
			external_transaction_id,
			vendor_id,
			vendor_name,
			invoice_reference,
			normalized_invoice_reference,
			amount_minor,
			currency,
			transaction_timestamp
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (external_transaction_id) DO NOTHING
		RETURNING id
	`
	var id int64
	err := tx.QueryRow(
		ctx,
		insertTxnQuery,
		batchID,
		t.ExternalTransactionID,
		t.VendorID,
		t.VendorName,
		t.InvoiceReference,
		t.NormalizedInvoiceReference,
		t.AmountMinor,
		t.Currency,
		t.TransactionTimestamp.UTC(),
	).Scan(&id)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return false, fmt.Errorf("insert transaction: %w", err)
}

func getTransactionByExternalID(ctx context.Context, tx pgx.Tx, externalID string) (ValidatedTransaction, error) {
	const query = `
		SELECT
			external_transaction_id,
			vendor_id,
			vendor_name,
			invoice_reference,
			normalized_invoice_reference,
			amount_minor,
			currency,
			transaction_timestamp
		FROM transactions
		WHERE external_transaction_id = $1
	`
	var existing ValidatedTransaction
	var currency string
	var ts time.Time
	err := tx.QueryRow(ctx, query, externalID).Scan(
		&existing.ExternalTransactionID,
		&existing.VendorID,
		&existing.VendorName,
		&existing.InvoiceReference,
		&existing.NormalizedInvoiceReference,
		&existing.AmountMinor,
		&currency,
		&ts,
	)
	if err != nil {
		return ValidatedTransaction{}, fmt.Errorf("fetch existing transaction: %w", err)
	}
	existing.Currency = strings.TrimSpace(currency)
	existing.TransactionTimestamp = ts.UTC()
	return existing, nil
}

func completeBatch(ctx context.Context, tx pgx.Tx, batchID int64, totalRows, acceptedRows, rejectedRows int) (IngestionBatch, error) {
	const updateQuery = `
		UPDATE ingestion_batches
		SET status = $2,
			total_rows = $3,
			accepted_rows = $4,
			rejected_rows = $5,
			completed_at = NOW()
		WHERE id = $1
		RETURNING id, original_filename, file_hash, status, total_rows, accepted_rows, rejected_rows, created_at, completed_at
	`
	var batch IngestionBatch
	err := tx.QueryRow(ctx, updateQuery, batchID, BatchStatusCompleted, totalRows, acceptedRows, rejectedRows).Scan(
		&batch.ID,
		&batch.OriginalFilename,
		&batch.FileHash,
		&batch.Status,
		&batch.TotalRows,
		&batch.AcceptedRows,
		&batch.RejectedRows,
		&batch.CreatedAt,
		&batch.CompletedAt,
	)
	if err != nil {
		return IngestionBatch{}, fmt.Errorf("complete ingestion batch: %w", err)
	}
	return batch, nil
}

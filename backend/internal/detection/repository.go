package detection

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository handles PostgreSQL reads and transactional alert persistence for detection.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository creates a PostgreSQL detection repository backed by a pgx pool.
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// LoadTransactionsForDetection loads at most limit committed transactions in deterministic ID order.
// Callers pass MaxTransactionsPerRun + 1 so datasets exceeding the supported limit are detected explicitly.
func (r *PostgresRepository) LoadTransactionsForDetection(ctx context.Context, limit int) ([]TransactionSnapshot, error) {
	if limit <= 0 {
		limit = MaxTransactionsPerRun + 1
	}

	const query = `
		SELECT
			id,
			ingestion_batch_id,
			external_transaction_id,
			vendor_id,
			normalized_invoice_reference,
			currency,
			amount_minor,
			transaction_timestamp
		FROM transactions
		ORDER BY id ASC
		LIMIT $1
	`

	rows, err := r.pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("query transactions for detection: %w", err)
	}
	defer rows.Close()

	snapshots := make([]TransactionSnapshot, 0)
	for rows.Next() {
		var s TransactionSnapshot
		var currency string
		var ts time.Time
		if err := rows.Scan(
			&s.ID,
			&s.IngestionBatchID,
			&s.ExternalTransactionID,
			&s.VendorID,
			&s.NormalizedInvoiceReference,
			&currency,
			&s.AmountMinor,
			&ts,
		); err != nil {
			return nil, fmt.Errorf("scan transaction snapshot: %w", err)
		}
		s.Currency = strings.TrimSpace(currency)
		s.TransactionTimestamp = ts.UTC()
		snapshots = append(snapshots, s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate transaction snapshots: %w", err)
	}

	return snapshots, nil
}

// PersistDuplicateAlerts inserts pair-based duplicate alerts (exact_duplicate or near_duplicate)
// atomically inside a single READ COMMITTED transaction.
// Unordered pair uniqueness is enforced by PostgreSQL's partial unique index uq_alerts_pair_type via
// ON CONFLICT DO NOTHING, preserving existing alert statuses (confirmed/dismissed/pending) and avoiding duplicates.
func (r *PostgresRepository) PersistDuplicateAlerts(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error) {
	if len(alerts) == 0 {
		return PersistAlertsOutcome{}, nil
	}

	for _, alert := range alerts {
		if alert.AlertType != AlertTypeExactDuplicate && alert.AlertType != AlertTypeNearDuplicate {
			return PersistAlertsOutcome{}, fmt.Errorf("unsupported duplicate alert type %q for uq_alerts_pair_type persistence", alert.AlertType)
		}
		if alert.TransactionID <= 0 || alert.RelatedTransactionID <= 0 || alert.TransactionID == alert.RelatedTransactionID {
			return PersistAlertsOutcome{}, ErrInvalidTransactionID
		}
	}

	const insertQuery = `
		INSERT INTO alerts (
			transaction_id,
			related_transaction_id,
			alert_type,
			risk_score,
			severity,
			reason,
			detection_details,
			status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
		ON CONFLICT (
			LEAST(transaction_id, related_transaction_id),
			GREATEST(transaction_id, related_transaction_id),
			alert_type
		)
		WHERE alert_type IN ('exact_duplicate', 'near_duplicate')
		  AND related_transaction_id IS NOT NULL
		DO NOTHING
		RETURNING id
	`

	return r.persistAlertsInTx(ctx, alerts, func(ctx context.Context, tx pgx.Tx, alert AlertToPersist, status, details string) error {
		var insertedID int64
		return tx.QueryRow(
			ctx,
			insertQuery,
			alert.TransactionID,
			alert.RelatedTransactionID,
			alert.AlertType,
			alert.RiskScore,
			alert.Severity,
			alert.Reason,
			details,
			status,
		).Scan(&insertedID)
	})
}

// PersistAnomalyAlerts inserts single-transaction rule_anomaly alerts atomically inside a single
// READ COMMITTED transaction. Rule-level uniqueness per transaction is enforced by PostgreSQL's
// partial unique index uq_alerts_rule_single via ON CONFLICT DO NOTHING, preserving existing alert states.
func (r *PostgresRepository) PersistAnomalyAlerts(ctx context.Context, alerts []AlertToPersist) (PersistAlertsOutcome, error) {
	if len(alerts) == 0 {
		return PersistAlertsOutcome{}, nil
	}

	for _, alert := range alerts {
		if alert.AlertType != AlertTypeRuleAnomaly {
			return PersistAlertsOutcome{}, fmt.Errorf("unsupported anomaly alert type %q for uq_alerts_rule_single persistence", alert.AlertType)
		}
		if alert.TransactionID <= 0 {
			return PersistAlertsOutcome{}, ErrInvalidTransactionID
		}
		if alert.RelatedTransactionID != 0 {
			return PersistAlertsOutcome{}, fmt.Errorf("single-transaction anomaly alert must not specify related_transaction_id (got %d)", alert.RelatedTransactionID)
		}
		if alert.RuleCode != RuleHighPaymentFrequency && alert.RuleCode != RuleUnusualPaymentAmount {
			return PersistAlertsOutcome{}, fmt.Errorf("unsupported anomaly rule_code %q", alert.RuleCode)
		}
	}

	const insertQuery = `
		INSERT INTO alerts (
			transaction_id,
			related_transaction_id,
			alert_type,
			rule_code,
			risk_score,
			severity,
			reason,
			detection_details,
			status
		)
		VALUES ($1, NULL, 'rule_anomaly', $2, $3, $4, $5, $6::jsonb, $7)
		ON CONFLICT (transaction_id, rule_code)
		WHERE alert_type = 'rule_anomaly'
		  AND related_transaction_id IS NULL
		DO NOTHING
		RETURNING id
	`

	return r.persistAlertsInTx(ctx, alerts, func(ctx context.Context, tx pgx.Tx, alert AlertToPersist, status, details string) error {
		var insertedID int64
		return tx.QueryRow(
			ctx,
			insertQuery,
			alert.TransactionID,
			alert.RuleCode,
			alert.RiskScore,
			alert.Severity,
			alert.Reason,
			details,
			status,
		).Scan(&insertedID)
	})
}

func (r *PostgresRepository) persistAlertsInTx(
	ctx context.Context,
	alerts []AlertToPersist,
	insertFn func(ctx context.Context, tx pgx.Tx, alert AlertToPersist, status, details string) error,
) (PersistAlertsOutcome, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return PersistAlertsOutcome{}, fmt.Errorf("begin detection persistence transaction: %w", err)
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()

	created := 0
	alreadyExisting := 0

	for _, alert := range alerts {
		status := alert.Status
		if status == "" {
			status = AlertStatusPending
		}
		details := string(alert.DetectionDetails)
		if details == "" {
			details = "{}"
		}

		err := insertFn(ctx, tx, alert, status, details)
		if err == nil {
			created++
			continue
		}
		if err == pgx.ErrNoRows {
			alreadyExisting++
			continue
		}
		return PersistAlertsOutcome{}, fmt.Errorf("insert %s alert (txn=%d, related=%d, rule=%q): %w",
			alert.AlertType, alert.TransactionID, alert.RelatedTransactionID, alert.RuleCode, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return PersistAlertsOutcome{}, fmt.Errorf("commit detection persistence transaction: %w", err)
	}

	return PersistAlertsOutcome{
		AlertsCreated:         created,
		AlertsAlreadyExisting: alreadyExisting,
	}, nil
}

// ListAlerts retrieves bounded, stably ordered alerts joined with transaction external identifiers.
func (r *PostgresRepository) ListAlerts(ctx context.Context, query AlertListQuery) (AlertListResult, error) {
	const baseSelect = `
		SELECT
			a.id,
			a.alert_type,
			a.transaction_id,
			a.related_transaction_id,
			t1.external_transaction_id,
			t2.external_transaction_id,
			a.rule_code,
			a.risk_score,
			a.severity,
			a.status,
			a.reason,
			a.detection_details,
			a.created_at,
			a.updated_at
		FROM alerts a
		INNER JOIN transactions t1 ON t1.id = a.transaction_id
		LEFT JOIN transactions t2 ON t2.id = a.related_transaction_id
	`

	var sqlQuery string
	var args []any
	if query.AlertType != "" {
		sqlQuery = baseSelect + "WHERE a.alert_type = $1 ORDER BY a.id DESC LIMIT $2 OFFSET $3"
		args = []any{query.AlertType, query.Limit, query.Offset}
	} else {
		sqlQuery = baseSelect + "ORDER BY a.id DESC LIMIT $1 OFFSET $2"
		args = []any{query.Limit, query.Offset}
	}

	rows, err := r.pool.Query(ctx, sqlQuery, args...)
	if err != nil {
		return AlertListResult{}, fmt.Errorf("query alerts: %w", err)
	}
	defer rows.Close()

	alerts := make([]Alert, 0)
	for rows.Next() {
		var item Alert
		var detailsBytes []byte
		var createdAt time.Time
		var updatedAt time.Time

		if err := rows.Scan(
			&item.ID,
			&item.AlertType,
			&item.TransactionID,
			&item.RelatedTransactionID,
			&item.ExternalTransactionID,
			&item.RelatedExternalTransactionID,
			&item.RuleCode,
			&item.RiskScore,
			&item.Severity,
			&item.Status,
			&item.Reason,
			&detailsBytes,
			&createdAt,
			&updatedAt,
		); err != nil {
			return AlertListResult{}, fmt.Errorf("scan alert row: %w", err)
		}

		if len(detailsBytes) == 0 {
			item.DetectionDetails = json.RawMessage(`{}`)
		} else {
			item.DetectionDetails = json.RawMessage(detailsBytes)
		}
		item.CreatedAt = createdAt.UTC()
		item.UpdatedAt = updatedAt.UTC()
		alerts = append(alerts, item)
	}

	if err := rows.Err(); err != nil {
		return AlertListResult{}, fmt.Errorf("iterate alert rows: %w", err)
	}

	return AlertListResult{
		Alerts: alerts,
		Limit:  query.Limit,
		Offset: query.Offset,
	}, nil
}

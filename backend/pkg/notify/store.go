package notify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// receiptColumns is the projection every receipt read shares, so the scan order
// and the SELECTs cannot drift apart.
const receiptColumns = `event_key, topic, recipient, status, last_error, created_at, updated_at`

// Store is the Postgres-backed dedup marker of migration 032. Build it over the
// shared pool; it holds no global state.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore builds a store over pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Claim records the decision to notify for msg.EventKey and reports whether
// this call made it.
//
// The decision is one statement, so it cannot be observed half-written and
// concurrent claimers cannot both win. A key that is already present returns
// claimed=false with the existing receipt and a nil error, which the caller
// distinguishes from a storage failure.
func (s *Store) Claim(ctx context.Context, msg Notification) (Receipt, bool, error) {
	row := s.pool.QueryRow(ctx,
		`INSERT INTO notification_receipts (event_key, topic, recipient, subject, status, updated_at)
		 VALUES ($1, $2, $3, $4, $5, NOW())
		 ON CONFLICT (event_key) DO NOTHING
		 RETURNING `+receiptColumns,
		msg.EventKey, msg.Topic, msg.Recipient, msg.Subject, string(StatusPending))
	receipt, err := scanReceipt(row)
	if err == nil {
		return receipt, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, false, fmt.Errorf("notify: claim %s: %w", msg.EventKey, err)
	}
	existing, err := s.Receipt(ctx, msg.EventKey)
	if err != nil {
		return Receipt{}, false, err
	}
	return existing, false, nil
}

// Complete records the outcome of the send for key. A nil cause marks the
// receipt delivered; any cause marks it failed with the cause kept as text, so
// the failure survives the process that observed it.
func (s *Store) Complete(ctx context.Context, key string, cause error) error {
	status, lastErr := StatusDelivered, ""
	if cause != nil {
		status, lastErr = StatusFailed, cause.Error()
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE notification_receipts SET status=$2, last_error=$3, updated_at=NOW() WHERE event_key=$1`,
		key, string(status), lastErr,
	); err != nil {
		return fmt.Errorf("notify: complete %s: %w", key, err)
	}
	return nil
}

// Receipt returns the durable receipt of key, or an error when no event was
// ever claimed under that key.
func (s *Store) Receipt(ctx context.Context, key string) (Receipt, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+receiptColumns+` FROM notification_receipts WHERE event_key=$1`, key)
	receipt, err := scanReceipt(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Receipt{}, fmt.Errorf("notify: no receipt for event %s", key)
		}
		return Receipt{}, fmt.Errorf("notify: receipt %s: %w", key, err)
	}
	return receipt, nil
}

// Pending returns the claims whose send outcome is still unknown and that were
// created before olderThan — the events a dead worker may have dropped. It is
// the query that turns such a drop into a visible record instead of a silence.
func (s *Store) Pending(ctx context.Context, olderThan time.Time) ([]Receipt, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+receiptColumns+` FROM notification_receipts
		 WHERE status=$1 AND created_at < $2 ORDER BY created_at`,
		string(StatusPending), olderThan)
	if err != nil {
		return nil, fmt.Errorf("notify: pending: %w", err)
	}
	receipts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Receipt, error) {
		return scanReceipt(row)
	})
	if err != nil {
		return nil, fmt.Errorf("notify: pending: %w", err)
	}
	return receipts, nil
}

// Undelivered returns the receipts whose send is not known to have succeeded —
// pending (a claim with no recorded outcome, which includes a worker that died
// mid-send) and failed (a recorded transport failure) — created before
// olderThan. Pending answers "was a send dropped"; this answers "what has not
// delivered", which is the recovery scan an operator reads.
func (s *Store) Undelivered(ctx context.Context, olderThan time.Time) ([]Receipt, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+receiptColumns+` FROM notification_receipts
		 WHERE status <> $1 AND created_at < $2 ORDER BY created_at`,
		string(StatusDelivered), olderThan)
	if err != nil {
		return nil, fmt.Errorf("notify: undelivered: %w", err)
	}
	receipts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Receipt, error) {
		return scanReceipt(row)
	})
	if err != nil {
		return nil, fmt.Errorf("notify: undelivered: %w", err)
	}
	return receipts, nil
}

// scanReceipt reads one row in receiptColumns order.
func scanReceipt(row pgx.Row) (Receipt, error) {
	var (
		receipt Receipt
		status  string
	)
	if err := row.Scan(&receipt.EventKey, &receipt.Topic, &receipt.Recipient,
		&status, &receipt.LastError, &receipt.CreatedAt, &receipt.UpdatedAt); err != nil {
		return Receipt{}, err
	}
	receipt.Status = Status(status)
	return receipt, nil
}

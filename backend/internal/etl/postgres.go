package etl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresSink upserts batches into a Postgres table with a single statement
// per row: INSERT ... ON CONFLICT (keys) DO UPDATE.
//
// The conflict target is what makes an import idempotent. Each call runs in
// one transaction, so a batch either lands whole or not at all, and a row that
// already exists is rewritten from the source instead of duplicated. The
// statement returns whether the row was created, which separates insertions
// from updates in the report instead of hiding both behind one counter.
type PostgresSink struct {
	pool *pgxpool.Pool
	// table is kept for error messages; the statement is fully built up front.
	table  string
	upsert string
}

// NewPostgresSink builds the upsert statement for table and fails on a table
// description that cannot produce one, before the import reads anything.
func NewPostgresSink(pool *pgxpool.Pool, table Table) (*PostgresSink, error) {
	if pool == nil {
		return nil, errors.New("etl: postgres sink needs a connection pool")
	}
	if err := table.validate(); err != nil {
		return nil, err
	}
	return &PostgresSink{pool: pool, table: table.Name, upsert: upsertStatement(table)}, nil
}

// Upsert writes every row of the batch in one transaction and reports how
// many rows the statement created versus rewrote.
func (s *PostgresSink) Upsert(ctx context.Context, rows [][]string) (int, int, error) {
	if len(rows) == 0 {
		return 0, 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("begin batch into %s: %w", s.table, err)
	}
	// No-op once the batch is committed.
	defer func() { _ = tx.Rollback(ctx) }()

	inserted := 0
	for _, row := range rows {
		args := make([]any, len(row))
		for i, value := range row {
			args[i] = value
		}
		var created bool
		if err := tx.QueryRow(ctx, s.upsert, args...).Scan(&created); err != nil {
			return 0, 0, fmt.Errorf("upsert into %s: %w", s.table, err)
		}
		if created {
			inserted++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, fmt.Errorf("commit batch into %s: %w", s.table, err)
	}
	return inserted, len(rows) - inserted, nil
}

// upsertStatement builds the one statement the sink runs per row. Identifiers
// come from the operator's table description, never from the source file, and
// are quoted through pgx.Identifier so a column named like a keyword works.
func upsertStatement(table Table) string {
	columns := make([]string, len(table.Columns))
	placeholders := make([]string, len(table.Columns))
	assignments := make([]string, 0, len(table.Columns)-len(table.Keys))

	for i, column := range table.Columns {
		quoted := pgx.Identifier{column}.Sanitize()
		columns[i] = quoted
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		if slices.Contains(table.Keys, column) {
			continue
		}
		assignments = append(assignments, fmt.Sprintf("%s = EXCLUDED.%s", quoted, quoted))
	}

	keys := make([]string, len(table.Keys))
	for i, key := range table.Keys {
		keys[i] = pgx.Identifier{key}.Sanitize()
	}

	return fmt.Sprintf(
		"INSERT INTO %s (%s) VALUES (%s) ON CONFLICT (%s) DO UPDATE SET %s RETURNING (xmax = 0)",
		pgx.Identifier{table.Name}.Sanitize(),
		strings.Join(columns, ", "),
		strings.Join(placeholders, ", "),
		strings.Join(keys, ", "),
		strings.Join(assignments, ", "),
	)
}

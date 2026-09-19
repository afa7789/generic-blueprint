//go:build integration

package migrations_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/afa/blueprint/backend/pkg/database"
)

// Every exported report query must still be planned against the migrated schema.
// Raw SQL assembled outside the typed query path is the part of the app the
// compiler never checks.
func TestExportedReportQueriesMatchSchema(t *testing.T) {
	_, dsn := emptyDatabase(t)
	applyAll(t, dsn)

	if len(database.ReportQueries) == 0 {
		t.Fatal("no report queries to verify")
	}
	for _, query := range database.ReportQueries {
		t.Run(query.Name, func(t *testing.T) {
			if err := explainQuery(t, dsn, query.SQL); err != nil {
				t.Fatalf("report query %q does not match the schema: %v", query.Name, err)
			}
		})
	}
}

// Negative control: the guard above is only worth anything if it actually
// rejects SQL that no longer matches the schema.
func TestExplainRejectsInvalidQuery(t *testing.T) {
	_, dsn := emptyDatabase(t)
	applyAll(t, dsn)

	broken := `SELECT this_column_does_not_exist FROM users`
	if err := explainQuery(t, dsn, broken); err == nil {
		t.Fatal("an invalid report query must be rejected")
	}
}

func explainQuery(t *testing.T, dsn, sql string) error {
	t.Helper()
	ctx := context.Background()

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "PREPARE report_query AS "+sql); err != nil {
		return err
	}

	rows, err := tx.Query(ctx, "EXPLAIN EXECUTE report_query")
	if err != nil {
		return err
	}
	for rows.Next() {
	}
	return rows.Err()
}

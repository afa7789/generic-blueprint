//go:build integration

package migrations_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/database"
)

// The email verification migration backfills every existing user. The round trip
// proves the backfill still runs when the migration is applied a second time.
func TestEmailVerificationBackfillRoundTrip(t *testing.T) {
	pool, dsn := emptyDatabase(t)
	ctx := context.Background()

	if err := database.MigrateTo(migrations.FS, dsn, 14); err != nil {
		t.Fatalf("migrate to 14: %v", err)
	}
	if columnExists(t, pool, "users", "email_verified") {
		t.Fatal("users.email_verified must not exist before migration 15")
	}

	if _, err := pool.Exec(ctx, `INSERT INTO users (email, password_hash) VALUES ('legacy@example.test', 'x')`); err != nil {
		t.Fatalf("seed legacy user: %v", err)
	}

	if err := database.MigrateTo(migrations.FS, dsn, 15); err != nil {
		t.Fatalf("migrate to 15: %v", err)
	}
	assertLegacyUserVerified(t, pool)

	if err := database.MigrateDown(migrations.FS, dsn, 1); err != nil {
		t.Fatalf("roll back migration 15: %v", err)
	}
	if columnExists(t, pool, "users", "email_verified") {
		t.Fatal("users.email_verified survived the rollback")
	}

	if err := database.MigrateTo(migrations.FS, dsn, 15); err != nil {
		t.Fatalf("re-apply migration 15: %v", err)
	}
	assertLegacyUserVerified(t, pool)
}

func assertLegacyUserVerified(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var verified bool
	err := pool.QueryRow(context.Background(),
		`SELECT email_verified FROM users WHERE email = 'legacy@example.test'`).Scan(&verified)
	if err != nil {
		t.Fatalf("read backfilled user: %v", err)
	}
	if !verified {
		t.Fatal("the backfill did not mark the pre-existing user as verified")
	}
}

//go:build integration

package migrations_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/database"
)

// testDSN returns the connection string of the disposable Postgres the
// migrations suite runs against. The suite applies and rolls back every
// migration and drops the public schema between tests, so it must never point
// at anything but a throwaway database: TEST_DATABASE_URL is the explicit
// opt-in. When only DATABASE_URL is set the suite refuses instead of guessing,
// because in local development that variable points at the real database the
// stack writes to.
func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("DATABASE_URL") != "" {
			t.Fatal("refusing to run the migrations suite: it drops and recreates the public schema, so DATABASE_URL is never used. Set TEST_DATABASE_URL to a disposable Postgres instead.")
		}
		t.Skip("set TEST_DATABASE_URL to a disposable Postgres to run the migrations suite")
	}
	return dsn
}

// testPool connects to the disposable Postgres and skips the test when it is
// unreachable.
func testPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to %s: %v", redact(dsn), err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("Postgres at %s is unreachable: %v", redact(dsn), err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// restrictedPool connects with a different database role, which is what makes
// the row level security policies apply (the table owner bypasses them).
func restrictedPool(t *testing.T, dsn, user, password string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn %s: %v", redact(dsn), err)
	}
	cfg.ConnConfig.User = user
	cfg.ConnConfig.Password = password

	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("connect as %s: %v", user, err)
	}
	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		t.Skipf("cannot connect as %s: %v", user, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// resetSchema drops everything the suite may have created so a run starts from
// an empty database, exactly like the first deploy.
func resetSchema(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS public CASCADE"); err != nil {
		t.Fatalf("drop schema: %v", err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA public"); err != nil {
		t.Fatalf("create schema: %v", err)
	}
}

// emptyDatabase resets the schema before every test that needs a clean slate.
func emptyDatabase(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dsn := testDSN(t)
	pool := testPool(t, dsn)
	resetSchema(t, pool)
	return pool, dsn
}

func applyAll(t *testing.T, dsn string) {
	t.Helper()
	if err := database.RunMigrations(migrations.FS, dsn); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
}

func schemaState(t *testing.T, dsn string) database.Schema {
	t.Helper()
	state, err := database.ReadSchema(migrations.FS, dsn)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	return state
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var exists bool
	err := pool.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1)`,
		name).Scan(&exists)
	if err != nil {
		t.Fatalf("check table %s: %v", name, err)
	}
	return exists
}

func columnExists(t *testing.T, pool *pgxpool.Pool, table, column string) bool {
	t.Helper()
	var exists bool
	err := pool.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2)`,
		table, column).Scan(&exists)
	if err != nil {
		t.Fatalf("check column %s.%s: %v", table, column, err)
	}
	return exists
}

func rlsEnabled(t *testing.T, pool *pgxpool.Pool, table string) bool {
	t.Helper()
	var enabled bool
	err := pool.QueryRow(context.Background(),
		`SELECT relrowsecurity FROM pg_class WHERE oid = $1::regclass`, "public."+table).Scan(&enabled)
	if err != nil {
		t.Fatalf("check rls on %s: %v", table, err)
	}
	return enabled
}

func policyExists(t *testing.T, pool *pgxpool.Pool, table, policy string) bool {
	t.Helper()
	var exists bool
	err := pool.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname = 'public' AND tablename = $1 AND policyname = $2)`,
		table, policy).Scan(&exists)
	if err != nil {
		t.Fatalf("check policy %s on %s: %v", policy, table, err)
	}
	return exists
}

func redact(dsn string) string {
	at := strings.LastIndex(dsn, "@")
	if at == -1 {
		return dsn
	}
	return "..." + dsn[at:]
}

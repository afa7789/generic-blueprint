//go:build integration

package migrations_test

import (
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/database"
)

func TestMigrationsUpDownUp(t *testing.T) {
	pool, dsn := emptyDatabase(t)

	applyAll(t, dsn)
	assertSchemaApplied(t, pool, dsn)

	if err := database.MigrateDown(migrations.FS, dsn, 0); err != nil {
		t.Fatalf("migrate all the way down: %v", err)
	}
	if state := schemaState(t, dsn); state.Applied {
		t.Fatalf("expected an empty schema after a full rollback, got version %d", state.Version)
	}
	for _, table := range []string{"users", "tenants", "orders", "order_items", "blog_posts", "feature_flags", "legal_pages", "pix_config", "admin_tools"} {
		if tableExists(t, pool, table) {
			t.Fatalf("table %s survived the rollback", table)
		}
	}

	applyAll(t, dsn)
	assertSchemaApplied(t, pool, dsn)
}

func assertSchemaApplied(t *testing.T, pool *pgxpool.Pool, dsn string) {
	t.Helper()

	latest, err := database.LatestVersion(migrations.FS)
	if err != nil {
		t.Fatalf("latest version: %v", err)
	}
	state := schemaState(t, dsn)
	if !state.Applied || state.Version != latest {
		t.Fatalf("expected schema version %d, got %d", latest, state.Version)
	}
	if state.Dirty {
		t.Fatalf("schema version %d is dirty", state.Version)
	}

	for _, table := range []string{"users", "user_profiles", "feature_flags", "blog_posts", "orders", "order_items", "tenants", "security_settings", "legal_pages", "pix_config"} {
		if !tableExists(t, pool, table) {
			t.Fatalf("table %s is missing after the up migration", table)
		}
	}
	for _, column := range [][2]string{{"users", "tenant_id"}, {"users", "email_verified"}, {"orders", "receipt_url"}, {"brand_kit", "accent_color"}} {
		if !columnExists(t, pool, column[0], column[1]) {
			t.Fatalf("column %s.%s is missing after the up migration", column[0], column[1])
		}
	}
	if !rlsEnabled(t, pool, "users") {
		t.Fatal("row level security is not enabled on users")
	}
	if !policyExists(t, pool, "users", "users_tenant_isolation") {
		t.Fatal("tenant isolation policy is missing")
	}
}

// A migration file that fails half way must leave neither data nor a partial
// transaction behind.
func TestFailingMigrationFileIsAtomic(t *testing.T) {
	pool, dsn := emptyDatabase(t)
	fsys := fstest.MapFS{
		"001_first.up.sql":    &fstest.MapFile{Data: []byte("CREATE TABLE atomic_ok (id int);")},
		"001_first.down.sql":  &fstest.MapFile{Data: []byte("DROP TABLE IF EXISTS atomic_ok;")},
		"002_broken.up.sql":   &fstest.MapFile{Data: []byte("CREATE TABLE atomic_partial (id int);\nINSERT INTO atomic_ok (missing) VALUES (1);")},
		"002_broken.down.sql": &fstest.MapFile{Data: []byte("DROP TABLE IF EXISTS atomic_partial;")},
	}

	if err := database.RunMigrations(fsys, dsn); err == nil {
		t.Fatal("a migration file that fails must fail the run")
	}

	if !tableExists(t, pool, "atomic_ok") {
		t.Fatal("the successful migration was lost")
	}
	if tableExists(t, pool, "atomic_partial") {
		t.Fatal("the failed migration left a partial schema behind")
	}
	state, err := database.ReadSchema(fsys, dsn)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	if state.Version != 2 || !state.Dirty {
		t.Fatalf("expected the failed run to leave version 2 dirty, got version %d dirty=%v", state.Version, state.Dirty)
	}
}

// Two replicas starting at the same time must not apply the same migration
// twice; the advisory lock serializes them.
func TestConcurrentRunnersApplyEachMigrationOnce(t *testing.T) {
	pool, dsn := emptyDatabase(t)
	fsys := fstest.MapFS{
		"001_slow.up.sql":   &fstest.MapFile{Data: []byte("CREATE TABLE concurrent_once (id int);\nSELECT pg_sleep(0.5);")},
		"001_slow.down.sql": &fstest.MapFile{Data: []byte("DROP TABLE IF EXISTS concurrent_once;")},
	}

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = database.RunMigrations(fsys, dsn)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent runner %d failed: %v", i, err)
		}
	}
	if !tableExists(t, pool, "concurrent_once") {
		t.Fatal("the migration was not applied")
	}
	state, err := database.ReadSchema(fsys, dsn)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	if state.Version != 1 || state.Dirty {
		t.Fatalf("expected a clean version 1, got version %d dirty=%v", state.Version, state.Dirty)
	}
}

// A schema that a newer binary migrated ahead of this one must not stop this
// binary from starting.
func TestSchemaAheadIsTolerated(t *testing.T) {
	_, dsn := emptyDatabase(t)
	fsys := fstest.MapFS{
		"001_first.up.sql":   &fstest.MapFile{Data: []byte("CREATE TABLE ahead_a (id int);")},
		"001_first.down.sql": &fstest.MapFile{Data: []byte("DROP TABLE IF EXISTS ahead_a;")},
		"002_second.up.sql":  &fstest.MapFile{Data: []byte("CREATE TABLE ahead_b (id int);")},
		"002_second.down.sql": &fstest.MapFile{
			Data: []byte("DROP TABLE IF EXISTS ahead_b;"),
		},
	}
	if err := database.RunMigrations(fsys, dsn); err != nil {
		t.Fatalf("seed schema: %v", err)
	}

	// The binary only knows about migration 001 while the database is at 002.
	older := fstest.MapFS{
		"001_first.up.sql":   &fstest.MapFile{Data: []byte("CREATE TABLE ahead_a (id int);")},
		"001_first.down.sql": &fstest.MapFile{Data: []byte("DROP TABLE IF EXISTS ahead_a;")},
	}

	ahead, err := database.SchemaAhead(older, dsn)
	if err != nil {
		t.Fatalf("schema ahead check: %v", err)
	}
	if !ahead {
		t.Fatal("expected the schema to be reported ahead of the binary")
	}
	if err := database.RunMigrations(older, dsn); err != nil {
		t.Fatalf("an old binary must tolerate a newer schema: %v", err)
	}
}

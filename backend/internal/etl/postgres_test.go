//go:build integration

package etl

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// scratchDSN returns the disposable database these tests may create and drop
// tables in. Set TEST_DATABASE_URL to a throwaway PostgreSQL instance to run
// them; without it the whole database-backed half of the suite skips.
func scratchDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping the database-backed ETL tests")
	}
	return dsn
}

func scratchPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), scratchDSN(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		t.Skipf("Postgres is unreachable: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// scratchTable creates an empty table owned by this test and drops it when the
// test ends, so the suite never touches a table it does not own.
func scratchTable(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	name := "etl_scratch_" + strings.ReplaceAll(strings.ToLower(t.Name()), "/", "_")
	ctx := context.Background()

	if _, err := pool.Exec(ctx, fmt.Sprintf("DROP TABLE IF EXISTS %s", name)); err != nil {
		t.Fatalf("drop %s: %v", name, err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf("CREATE TABLE %s (id text PRIMARY KEY, nome text NOT NULL)", name)); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), fmt.Sprintf("DROP TABLE IF EXISTS %s", name)); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	return name
}

func countRows(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var rows int
	if err := pool.QueryRow(context.Background(), fmt.Sprintf("SELECT count(*) FROM %s", table)).Scan(&rows); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return rows
}

// TestPostgresImportIsIdempotent runs the real upsert twice over a Latin-1
// file. The second run must insert nothing and leave the row count untouched,
// and the accented text must survive the round trip through Postgres.
func TestPostgresImportIsIdempotent(t *testing.T) {
	pool := scratchPool(t)
	table := scratchTable(t, pool)
	sink, err := NewPostgresSink(pool, Table{Name: table, Columns: []string{"id", "nome"}, Keys: []string{"id"}})
	if err != nil {
		t.Fatalf("sink: %v", err)
	}
	source := latin1(t, "id,nome\n1,João Gonçalves\n2,Conceição Alves\n3,José Ávila\n")
	options := Options{
		Table:     Table{Name: table, Columns: []string{"id", "nome"}, Keys: []string{"id"}},
		Sink:      sink,
		Source:    "people.csv",
		HeaderRow: true,
	}

	first, err := Import(context.Background(), bytes.NewReader(source), options)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if first.Encoding != Windows1252 {
		t.Errorf("encoding = %q, want %q", first.Encoding, Windows1252)
	}
	if first.Inserted != 3 || first.Updated != 0 {
		t.Errorf("first import = %+v, want 3 inserted", first)
	}

	second, err := Import(context.Background(), bytes.NewReader(source), options)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if second.Inserted != 0 {
		t.Errorf("second import inserted %d rows, want 0", second.Inserted)
	}
	if rows := countRows(t, pool, table); rows != 3 {
		t.Errorf("table holds %d rows after two imports, want 3", rows)
	}

	var name string
	if err := pool.QueryRow(context.Background(),
		fmt.Sprintf("SELECT nome FROM %s WHERE id = '1'", table)).Scan(&name); err != nil {
		t.Fatalf("read back row: %v", err)
	}
	if name != "João Gonçalves" {
		t.Errorf("stored name = %q, want %q", name, "João Gonçalves")
	}
}

// TestPostgresImportResumesWithMarker proves the progress marker on a real
// database: the second run imports only what the file gained since the first.
func TestPostgresImportResumesWithMarker(t *testing.T) {
	pool := scratchPool(t)
	table := scratchTable(t, pool)
	tableSpec := Table{Name: table, Columns: []string{"id", "nome"}, Keys: []string{"id"}}
	sink, err := NewPostgresSink(pool, tableSpec)
	if err != nil {
		t.Fatalf("sink: %v", err)
	}
	marker, err := OpenMarker(t.TempDir() + "/people.marker")
	if err != nil {
		t.Fatalf("open marker: %v", err)
	}
	source := "people.csv"
	options := Options{
		Table:     tableSpec,
		Sink:      sink,
		Source:    source,
		HeaderRow: true,
		BatchSize: 2,
		Marker:    marker,
	}

	first := latin1(t, "id,nome\n1,João\n2,Conceição\n3,José\n")
	if _, err := Import(context.Background(), bytes.NewReader(first), options); err != nil {
		t.Fatalf("first import: %v", err)
	}
	if got := marker.Rows(source); got != 3 {
		t.Fatalf("marker rows = %d, want 3", got)
	}

	grown := latin1(t, "id,nome\n1,João\n2,Conceição\n3,José\n4,Ágata\n")
	options.Resume = true
	resumed, err := Import(context.Background(), bytes.NewReader(grown), options)
	if err != nil {
		t.Fatalf("resumed import: %v", err)
	}
	if resumed.Skipped != 3 || resumed.Inserted != 1 {
		t.Errorf("resumed import = %+v, want 3 skipped and 1 inserted", resumed)
	}
	if rows := countRows(t, pool, table); rows != 4 {
		t.Errorf("table holds %d rows, want 4", rows)
	}
}

// TestPostgresSinkRewritesExistingRows pins the upsert half of the contract:
// a row that exists is updated from the source rather than duplicated.
func TestPostgresSinkRewritesExistingRows(t *testing.T) {
	pool := scratchPool(t)
	table := scratchTable(t, pool)
	sink, err := NewPostgresSink(pool, Table{Name: table, Columns: []string{"id", "nome"}, Keys: []string{"id"}})
	if err != nil {
		t.Fatalf("sink: %v", err)
	}

	if _, _, err := sink.Upsert(context.Background(), [][]string{{"1", "Ana"}}); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	inserted, updated, err := sink.Upsert(context.Background(), [][]string{{"1", "Ana Maria"}})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if inserted != 0 || updated != 1 {
		t.Errorf("second upsert = %d inserted, %d updated, want 0 and 1", inserted, updated)
	}
	if rows := countRows(t, pool, table); rows != 1 {
		t.Errorf("table holds %d rows, want 1", rows)
	}

	var name string
	if err := pool.QueryRow(context.Background(),
		fmt.Sprintf("SELECT nome FROM %s WHERE id = '1'", table)).Scan(&name); err != nil {
		t.Fatalf("read back row: %v", err)
	}
	if name != "Ana Maria" {
		t.Errorf("stored name = %q, want %q", name, "Ana Maria")
	}
}

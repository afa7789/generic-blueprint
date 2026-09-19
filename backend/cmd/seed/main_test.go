package main

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/database"
)

// Golden ids pin the derivation to the published algorithm: if rowID ever
// changes, the next run inserts a duplicate demo profile instead of reusing
// the existing rows, which is exactly the regression this guards.
func TestRowIDIsDeterministic(t *testing.T) {
	cases := []struct {
		kind, key string
		want      string
	}{
		{"user", "admin", "f618a3f0-e04f-5236-b068-9a82b6e1ec4a"},
		{"user", "user", "aa1ee13e-72af-5151-a3e9-9b5bc266d0fb"},
		{"plan", "pro", "a2d527eb-1960-5542-94ce-aef636b2bb58"},
		{"category", "courses", "eb7926a6-50c6-555f-a33b-35c5b3eab9a1"},
		{"product", "license-pro", "32cbe30d-a554-5fb8-aa54-73151e314718"},
	}

	for _, tc := range cases {
		if got := rowID(tc.kind, tc.key); got != tc.want {
			t.Errorf("rowID(%q, %q) = %s, want %s", tc.kind, tc.key, got, tc.want)
		}
	}

	if rowID("user", "admin") == rowID("plan", "admin") {
		t.Error("rowID collides across kinds; kind must namespace the derivation")
	}
	if rowID("user", "admin") == rowID("user", "root") {
		t.Error("rowID collides across keys of the same kind; key must feed the derivation")
	}
}

// TestDemoProfileIsWellFormed keeps the dataset honest without a database:
// every product must point at a declared category and every declared kind
// key must be unique.
func TestDemoProfileIsWellFormed(t *testing.T) {
	data := demoProfile()

	seen := map[string]map[string]bool{}
	unique := func(kind, key string) {
		if seen[kind] == nil {
			seen[kind] = map[string]bool{}
		}
		if seen[kind][key] {
			t.Errorf("duplicate %s key %q", kind, key)
		}
		seen[kind][key] = true
	}

	for _, u := range data.Users {
		unique("user", u.Key)
		if u.Email == "" || u.Role == "" {
			t.Errorf("user %q is missing email or role", u.Key)
		}
	}
	for _, p := range data.Plans {
		unique("plan", p.Key)
	}
	for _, c := range data.Categories {
		unique("category", c.Key)
	}
	for _, p := range data.Products {
		unique("product", p.Key)
		if !seen["category"][p.Category] {
			t.Errorf("product %q references unknown category %q", p.Key, p.Category)
		}
	}

	if len(data.Users) == 0 || len(data.Plans) == 0 || len(data.Categories) == 0 || len(data.Products) == 0 {
		t.Error("demo profile must populate roles, plans and catalogs")
	}
}

// TestSeedIsIdempotent runs the real seeder twice against a scratch database.
// Set TEST_DATABASE_URL to a throwaway PostgreSQL instance to enable it; the
// test never truncates, so pointing it at a populated database only proves
// the no-duplication half.
func TestSeedIsIdempotent(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping database-backed idempotency test")
	}

	ctx := context.Background()
	if err := database.RunMigrations(migrations.FS, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := database.NewPool(dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	data := demoProfile()

	groups := []idGroup{
		{"users", "users", idsOf("user", userKeys(data))},
		{"plans", "user_groups", idsOf("plan", planKeys(data))},
		{"categories", "categories", idsOf("category", categoryKeys(data))},
		{"products", "products", idsOf("product", productKeys(data))},
	}

	before := countByID(t, ctx, pool, groups)
	first := apply(t, ctx, pool, data, string(hash))
	afterFirst := countByID(t, ctx, pool, groups)
	second := apply(t, ctx, pool, data, string(hash))
	afterSecond := countByID(t, ctx, pool, groups)

	for _, g := range groups {
		if afterSecond[g.name] != afterFirst[g.name] {
			t.Errorf("%s: second run changed the row count (%d -> %d)", g.name, afterFirst[g.name], afterSecond[g.name])
		}
	}

	inserts := second.Users.inserted + second.Plans.inserted + second.Categories.inserted + second.Products.inserted
	if inserts != 0 {
		t.Errorf("second run inserted %d rows, want 0 (%+v)", inserts, second)
	}

	// On a fresh database the first run must have created the whole profile.
	if before["users"] == 0 {
		want := map[string]int{
			"users":      len(data.Users),
			"plans":      len(data.Plans),
			"categories": len(data.Categories),
			"products":   len(data.Products),
		}
		created := map[string]int{
			"users":      first.Users.inserted,
			"plans":      first.Plans.inserted,
			"categories": first.Categories.inserted,
			"products":   first.Products.inserted,
		}
		for _, g := range groups {
			if created[g.name] != want[g.name] {
				t.Errorf("%s: first run inserted %d rows, want %d", g.name, created[g.name], want[g.name])
			}
		}
	}

	var adminID, role string
	if err := pool.QueryRow(ctx,
		"SELECT id, role FROM users WHERE email = 'admin@blueprint.local'").Scan(&adminID, &role); err != nil {
		t.Fatalf("read seeded admin: %v", err)
	}
	if adminID != rowID("user", "admin") {
		t.Errorf("admin id = %s, want %s", adminID, rowID("user", "admin"))
	}
	if role != "admin" {
		t.Errorf("admin role = %q, want %q", role, "admin")
	}
}

func apply(t *testing.T, ctx context.Context, pool *pgxpool.Pool, data demoData, hash string) summary {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	s, err := seedDemo(ctx, tx, data, hash)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("seed: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	return s
}

// idGroup names a seeded table and the deterministic ids the profile owns in it.
type idGroup struct {
	name  string
	table string
	ids   []string
}

func countByID(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groups []idGroup) map[string]int {
	t.Helper()
	counts := make(map[string]int, len(groups))
	for _, g := range groups {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+g.table+" WHERE id = ANY($1)", g.ids).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", g.name, err)
		}
		counts[g.name] = n
	}
	return counts
}

func idsOf(kind string, keys []string) []string {
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, rowID(kind, k))
	}
	return ids
}

func userKeys(d demoData) []string {
	keys := make([]string, 0, len(d.Users))
	for _, u := range d.Users {
		keys = append(keys, u.Key)
	}
	return keys
}

func planKeys(d demoData) []string {
	keys := make([]string, 0, len(d.Plans))
	for _, p := range d.Plans {
		keys = append(keys, p.Key)
	}
	return keys
}

func categoryKeys(d demoData) []string {
	keys := make([]string, 0, len(d.Categories))
	for _, c := range d.Categories {
		keys = append(keys, c.Key)
	}
	return keys
}

func productKeys(d demoData) []string {
	keys := make([]string, 0, len(d.Products))
	for _, p := range d.Products {
		keys = append(keys, p.Key)
	}
	return keys
}

//go:build integration

package migrations_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afa/blueprint/backend/pkg/database"
)

// The role the application is expected to use for tenant-scoped work. It is not
// the owner of the tables, so the row level security policies apply to it.
const (
	tenantAppRole     = "blueprint_tenant_app"
	tenantAppPassword = "blueprint_tenant_app"
)

func provisionTenantAppRole(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	stmts := []string{
		fmt.Sprintf(`DROP ROLE IF EXISTS %s`, tenantAppRole),
		fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD '%s'`, tenantAppRole, tenantAppPassword),
		fmt.Sprintf(`GRANT USAGE ON SCHEMA public TO %s`, tenantAppRole),
		fmt.Sprintf(`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO %s`, tenantAppRole),
	}
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Skipf("cannot provision the restricted tenant role (needs CREATEROLE): %v", err)
		}
	}
}

func seedTenantUsers(t *testing.T, pool *pgxpool.Pool) (tenantA, tenantB string) {
	t.Helper()
	ctx := context.Background()

	if err := pool.QueryRow(ctx, `INSERT INTO tenants (slug, name) VALUES ('alpha', 'Alpha') RETURNING id`).Scan(&tenantA); err != nil {
		t.Fatalf("insert tenant A: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO tenants (slug, name) VALUES ('beta', 'Beta') RETURNING id`).Scan(&tenantB); err != nil {
		t.Fatalf("insert tenant B: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (email, password_hash, tenant_id) VALUES ('a@alpha.test', 'x', $1)`, tenantA); err != nil {
		t.Fatalf("insert user of tenant A: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (email, password_hash, tenant_id) VALUES ('b@beta.test', 'x', $1)`, tenantB); err != nil {
		t.Fatalf("insert user of tenant B: %v", err)
	}
	return tenantA, tenantB
}

// emailsVisibleIn lists the users a tenant-scoped transaction can read.
func emailsVisibleIn(t *testing.T, ctx context.Context, pool *pgxpool.Pool) []string {
	t.Helper()
	var emails []string
	err := database.RunInTenantTx(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT email FROM users ORDER BY email`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var email string
			if err := rows.Scan(&email); err != nil {
				return err
			}
			emails = append(emails, email)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("tenant scoped query: %v", err)
	}
	return emails
}

func TestRLSIsolatesTenantRows(t *testing.T) {
	owner, dsn := emptyDatabase(t)
	applyAll(t, dsn)

	tenantA, tenantB := seedTenantUsers(t, owner)
	provisionTenantAppRole(t, owner)
	app := restrictedPool(t, dsn, tenantAppRole, tenantAppPassword)
	ctx := context.Background()

	seenA := emailsVisibleIn(t, database.WithTenant(ctx, tenantA), app)
	if len(seenA) != 1 || seenA[0] != "a@alpha.test" {
		t.Fatalf("tenant A must only see its own user, got %v", seenA)
	}

	seenB := emailsVisibleIn(t, database.WithTenant(ctx, tenantB), app)
	if len(seenB) != 1 || seenB[0] != "b@beta.test" {
		t.Fatalf("tenant B must only see its own user, got %v", seenB)
	}

	// The owner role keeps full access: an old binary reading a newer schema (and
	// the migration runner itself) must not be locked out by the policies.
	var ownerCount int
	if err := owner.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&ownerCount); err != nil {
		t.Fatalf("owner query: %v", err)
	}
	if ownerCount != 2 {
		t.Fatalf("table owner must bypass the policies, saw %d rows", ownerCount)
	}
}

func TestRLSRejectsCrossTenantWrite(t *testing.T) {
	owner, dsn := emptyDatabase(t)
	applyAll(t, dsn)

	tenantA, tenantB := seedTenantUsers(t, owner)
	provisionTenantAppRole(t, owner)
	app := restrictedPool(t, dsn, tenantAppRole, tenantAppPassword)
	ctx := context.Background()

	err := database.RunInTenantTx(database.WithTenant(ctx, tenantA), app, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO users (email, password_hash, tenant_id) VALUES ('c@beta.test', 'x', $1)`, tenantB)
		return err
	})
	if err == nil {
		t.Fatal("writing a row of another tenant must be rejected by the policy")
	}
}

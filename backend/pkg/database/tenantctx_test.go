package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/afa/blueprint/backend/pkg/database"
)

func TestTenantContextRoundTrip(t *testing.T) {
	ctx := database.WithTenant(context.Background(), "tenant-1")

	got, ok := database.TenantFromContext(ctx)
	if !ok || got != "tenant-1" {
		t.Fatalf("expected tenant-1, got %q (ok=%v)", got, ok)
	}
}

func TestTenantFromContext_NoTenant(t *testing.T) {
	if _, ok := database.TenantFromContext(context.Background()); ok {
		t.Fatal("plain context must not carry a tenant")
	}

	var uninitialized context.Context
	if _, ok := database.TenantFromContext(uninitialized); ok {
		t.Fatal("an uninitialized context must not carry a tenant")
	}
	if _, ok := database.TenantFromContext(database.WithTenant(context.Background(), "")); ok {
		t.Fatal("empty tenant id must not count as a tenant")
	}
}

func TestRunInTenantTx_RequiresTenant(t *testing.T) {
	called := false
	err := database.RunInTenantTx(context.Background(), nil, func(pgx.Tx) error {
		called = true
		return nil
	})
	if !errors.Is(err, database.ErrNoTenant) {
		t.Fatalf("expected ErrNoTenant, got %v", err)
	}
	if called {
		t.Fatal("fn must not run without a tenant")
	}
}

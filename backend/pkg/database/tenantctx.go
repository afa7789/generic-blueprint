package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoTenant is returned when a tenant-scoped operation runs without a tenant
// identifier in its context.
var ErrNoTenant = errors.New("database: no tenant in context")

// tenantContextKey is the context key under which the resolved tenant
// identifier travels. It is a struct so it cannot collide with other keys.
type tenantContextKey struct{}

// TenantKey is the key carrying the resolved tenant identifier. It is exported
// so HTTP transports can store the tenant on their own request context (Fiber
// stores values on *fasthttp.RequestCtx, whose Value method is the same as
// UserValue) while repositories read it back with TenantFromContext.
var TenantKey = tenantContextKey{}

// WithTenant returns a copy of ctx carrying tenantID.
func WithTenant(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, TenantKey, tenantID)
}

// TenantFromContext returns the tenant identifier carried by ctx. The second
// result is false when ctx is nil or carries no tenant.
func TenantFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	tenantID, ok := ctx.Value(TenantKey).(string)
	if !ok || tenantID == "" {
		return "", false
	}
	return tenantID, true
}

// RunInTenantTx runs fn inside a transaction bound to the tenant carried by ctx.
//
// The transaction sets app.current_tenant as a transaction-local setting, so the
// row level security policies on tenant-scoped tables apply to every statement
// fn executes and are discarded with the transaction. A context without a tenant
// is rejected with ErrNoTenant; fn's error rolls the transaction back.
//
// DORMANT: no production code path calls this yet and the application connects
// as the table owner, for whom the policies are a no-op, so tenant isolation is
// not active. See docs/DEFERRED.md DEF-010 for what activation requires and the
// trigger to reopen it.
func RunInTenantTx(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	tenantID, ok := TenantFromContext(ctx)
	if !ok {
		return ErrNoTenant
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tenant tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant', $1, true)", tenantID); err != nil {
		return fmt.Errorf("set tenant %q: %w", tenantID, err)
	}

	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

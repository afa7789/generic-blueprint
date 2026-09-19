package middleware

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/pkg/database"
)

// TenantResolver resolves the tenant identifier for a request host. It returns
// an empty identifier when the host does not belong to any tenant.
type TenantResolver func(ctx context.Context, host string) (string, error)

// SlugLookup resolves a tenant slug to its identifier, returning "" when the
// slug is unknown.
type SlugLookup func(ctx context.Context, slug string) (string, error)

// HostTenantResolver builds a resolver that takes the leftmost label of host as
// the tenant slug (acme.example.com -> acme) and resolves it with lookup. The
// base domain itself, deeper names and foreign domains resolve to no tenant.
func HostTenantResolver(baseDomain string, lookup SlugLookup) TenantResolver {
	baseDomain = strings.ToLower(strings.Trim(strings.TrimSpace(baseDomain), "."))
	return func(ctx context.Context, host string) (string, error) {
		if baseDomain == "" || lookup == nil {
			return "", nil
		}
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host == baseDomain {
			return "", nil
		}
		slug, ok := strings.CutSuffix(host, "."+baseDomain)
		if !ok || slug == "" || strings.Contains(slug, ".") {
			return "", nil
		}
		return lookup(ctx, slug)
	}
}

// RequireTenant resolves the tenant from the request host, stores it in the
// request context and rejects requests that do not resolve to a tenant.
//
// The tenant is stored as the "tenant_id" local and on the request context, so
// handlers read it through database.TenantFromContext(c.Context()) and the
// repositories reach it with database.RunInTenantTx.
//
// DORMANT: this middleware is not mounted outside its own test — no production
// route group uses it and no production code reads tenant_id — so tenant
// isolation is not active. See docs/DEFERRED.md DEF-010 for the activation plan
// and the trigger to reopen it.
func RequireTenant(resolve TenantResolver) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if resolve == nil {
			return fiber.NewError(fiber.StatusInternalServerError, "tenant resolver not configured")
		}

		tenantID, err := resolve(c.Context(), c.Hostname())
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "tenant resolution failed")
		}
		if tenantID == "" {
			return fiber.NewError(fiber.StatusBadRequest, "tenant not resolved")
		}

		c.Locals("tenant_id", tenantID)
		c.Context().SetUserValue(database.TenantKey, tenantID)
		c.SetUserContext(database.WithTenant(c.UserContext(), tenantID))
		return c.Next()
	}
}

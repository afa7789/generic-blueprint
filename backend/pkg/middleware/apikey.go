package middleware

import (
	"context"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// API key authentication for the versioned public API.
//
// An API key is a machine credential, not a session: it travels in its own
// header (never the access_token cookie and never the Authorization header the
// BFF session uses), so a request carrying no cookie at all still authenticates.
// The key carries an explicit scope set and a route is reachable only when the
// key holds every scope that route declares — a valid key with the wrong scope
// is refused with 403, while a missing, unknown, malformed or revoked key is
// refused with 401.

// APIKeyHeader is the header a caller presents its key in. It is deliberately
// not Authorization: that header already carries the BFF session token.
const APIKeyHeader = "X-API-Key"

// ScopeWildcard grants every scope. A key holding it passes every scope check.
const ScopeWildcard = "*"

// Local keys under which RequireAPIKeyScope publishes the resolved key. They are
// distinct from the user_id/role locals RequireAuth sets: an API key never
// becomes a session identity.
const (
	LocalAPIKeyID     = "api_key_id"
	LocalAPIKeyScopes = "api_key_scopes"
)

// ErrAPIKeyInvalid reports a key that is absent, malformed, unknown or revoked.
// All of those are answered with 401 so a caller cannot probe which prefixes
// exist.
var ErrAPIKeyInvalid = errors.New("api key invalid")

// APIKeyIdentity is the caller behind a valid API key.
type APIKeyIdentity struct {
	ID     string
	Name   string
	Scopes []string
}

// APIKeyAuthenticator resolves a raw API key into its identity. It must return
// ErrAPIKeyInvalid for an absent, malformed, unknown or revoked key; any other
// error is a lookup failure and is answered 401 as well, never 500 — the
// credential is what failed.
type APIKeyAuthenticator interface {
	Authenticate(ctx context.Context, rawKey string) (APIKeyIdentity, error)
}

// RequireAPIKeyScope authenticates the request with an API key and continues
// only when the key holds every scope listed. With no scopes listed it asserts
// the key alone.
func RequireAPIKeyScope(auth APIKeyAuthenticator, scopes ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		rawKey := strings.TrimSpace(c.Get(APIKeyHeader))
		if rawKey == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}

		identity, err := auth.Authenticate(c.Context(), rawKey)
		if err != nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		if !hasEveryScope(identity.Scopes, scopes) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
		}

		c.Locals(LocalAPIKeyID, identity.ID)
		c.Locals(LocalAPIKeyScopes, identity.Scopes)
		return c.Next()
	}
}

// hasEveryScope reports whether granted satisfies all of required.
func hasEveryScope(granted, required []string) bool {
	for _, need := range required {
		if !scopeGranted(granted, need) {
			return false
		}
	}
	return true
}

// scopeGranted reports whether granted contains need, directly or through the
// wildcard.
func scopeGranted(granted []string, need string) bool {
	for _, have := range granted {
		if have == need || have == ScopeWildcard {
			return true
		}
	}
	return false
}

package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/pkg/middleware"
)

// keyAuth resolves the raw keys a test hands it and reports every other key as
// invalid, which is what the production store does for a malformed, unknown or
// revoked credential.
type keyAuth struct {
	keys  map[string]middleware.APIKeyIdentity
	err   error
	calls int
}

func (a *keyAuth) Authenticate(_ context.Context, rawKey string) (middleware.APIKeyIdentity, error) {
	a.calls++
	if a.err != nil {
		return middleware.APIKeyIdentity{}, a.err
	}
	identity, ok := a.keys[rawKey]
	if !ok {
		return middleware.APIKeyIdentity{}, middleware.ErrAPIKeyInvalid
	}
	return identity, nil
}

// apiKeyApp mounts a scoped route that answers 200 once the middleware lets the
// request through.
func apiKeyApp(auth middleware.APIKeyAuthenticator, scopes ...string) *fiber.App {
	app := fiber.New()
	app.Get("/scoped", middleware.RequireAPIKeyScope(auth, scopes...), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})
	return app
}

// call sends a request with the given API key header (when non-empty) and any
// extra headers, returning the status and the locals the route observed.
func call(t *testing.T, app *fiber.App, key string, headers map[string]string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/scoped", nil)
	if key != "" {
		req.Header.Set(middleware.APIKeyHeader, key)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

func TestRequireAPIKeyScope_RejectsAbsentKey(t *testing.T) {
	auth := &keyAuth{}
	app := apiKeyApp(auth, "flags:read")

	if got := call(t, app, "", nil); got != http.StatusUnauthorized {
		t.Fatalf("absent key: want 401, got %d", got)
	}
	if auth.calls != 0 {
		t.Fatalf("an absent key must not reach the store, got %d lookups", auth.calls)
	}
}

func TestRequireAPIKeyScope_RejectsInvalidAndRevokedKey(t *testing.T) {
	auth := &keyAuth{}
	app := apiKeyApp(auth, "flags:read")

	if got := call(t, app, "bp_000000000000_00000000000000000000000000000000", nil); got != http.StatusUnauthorized {
		t.Fatalf("unknown key: want 401, got %d", got)
	}

	// A revoked key is reported by the store exactly like an unknown one, so
	// the middleware must answer 401 and never 403.
	auth.err = errors.New("lookup failed")
	if got := call(t, app, "bp_000000000000_00000000000000000000000000000000", nil); got != http.StatusUnauthorized {
		t.Fatalf("store failure: want 401, got %d", got)
	}
}

func TestRequireAPIKeyScope_AuthorizesOnlyDeclaredScopes(t *testing.T) {
	key := "bp_111111111111_22222222222222222222222222222222"
	auth := &keyAuth{keys: map[string]middleware.APIKeyIdentity{
		key: {ID: "key-1", Name: "read-only", Scopes: []string{"flags:read"}},
	}}
	app := apiKeyApp(auth, "banners:read")

	if got := call(t, app, key, nil); got != http.StatusForbidden {
		t.Fatalf("wrong scope: want 403, got %d", got)
	}

	app = apiKeyApp(auth, "flags:read")
	if got := call(t, app, key, nil); got != http.StatusOK {
		t.Fatalf("granted scope: want 200, got %d", got)
	}

	// A route declaring two scopes needs both of them.
	app = apiKeyApp(auth, "flags:read", "banners:read")
	if got := call(t, app, key, nil); got != http.StatusForbidden {
		t.Fatalf("partially granted route: want 403, got %d", got)
	}
}

func TestRequireAPIKeyScope_WildcardGrantsEveryScope(t *testing.T) {
	key := "bp_333333333333_44444444444444444444444444444444"
	auth := &keyAuth{keys: map[string]middleware.APIKeyIdentity{
		key: {ID: "key-root", Name: "root", Scopes: []string{middleware.ScopeWildcard}},
	}}
	app := apiKeyApp(auth, "flags:read", "banners:read")

	if got := call(t, app, key, nil); got != http.StatusOK {
		t.Fatalf("wildcard key: want 200, got %d", got)
	}
}

func TestRequireAPIKeyScope_IgnoresSessionCookie(t *testing.T) {
	auth := &keyAuth{}
	app := apiKeyApp(auth, "flags:read")

	got := call(t, app, "", map[string]string{"Cookie": "access_token=not-a-session-token"})
	if got != http.StatusUnauthorized {
		t.Fatalf("a cookie alone must not authenticate the public API: want 401, got %d", got)
	}
}

func TestRequireAPIKeyScope_PublishesIdentity(t *testing.T) {
	key := "bp_555555555555_66666666666666666666666666666666"
	auth := &keyAuth{keys: map[string]middleware.APIKeyIdentity{
		key: {ID: "key-2", Name: "partner", Scopes: []string{"flags:read"}},
	}}

	var seenID string
	var seenScopes []string
	app := fiber.New()
	app.Get("/scoped", middleware.RequireAPIKeyScope(auth, "flags:read"), func(c *fiber.Ctx) error {
		seenID, _ = c.Locals(middleware.LocalAPIKeyID).(string)
		seenScopes, _ = c.Locals(middleware.LocalAPIKeyScopes).([]string)
		return c.SendStatus(http.StatusOK)
	})

	if got := call(t, app, key, nil); got != http.StatusOK {
		t.Fatalf("valid key: want 200, got %d", got)
	}
	if seenID != "key-2" {
		t.Fatalf("api_key_id local: want key-2, got %q", seenID)
	}
	if len(seenScopes) != 1 || seenScopes[0] != "flags:read" {
		t.Fatalf("api_key_scopes local: want [flags:read], got %v", seenScopes)
	}
}

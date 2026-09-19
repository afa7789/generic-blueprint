package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

func testCfg() *config.Config {
	return &config.Config{
		JWTSecret:     "test-secret-key",
		JWTExpiry:     15 * time.Minute,
		RefreshExpiry: 7 * 24 * time.Hour,
		Env:           "development",
	}
}

func makeToken(cfg *config.Config, userID, role string, expiry time.Duration) string {
	claims := middleware.Claims{
		UserID: userID,
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(expiry)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, _ := token.SignedString([]byte(cfg.JWTSecret))
	return signed
}

func TestRequireAuth_ValidToken(t *testing.T) {
	cfg := testCfg()
	app := fiber.New()
	app.Get("/", middleware.RequireAuth(cfg), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	token := makeToken(cfg, "user-1", "user", time.Hour)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestRequireAuth_ExpiredToken(t *testing.T) {
	cfg := testCfg()
	app := fiber.New()
	app.Get("/", middleware.RequireAuth(cfg), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	token := makeToken(cfg, "user-1", "user", -time.Hour) // already expired
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}

func TestRequireAuth_InvalidToken(t *testing.T) {
	cfg := testCfg()
	app := fiber.New()
	app.Get("/", middleware.RequireAuth(cfg), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer this.is.garbage")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}

func TestRequireAuth_NoToken(t *testing.T) {
	cfg := testCfg()
	app := fiber.New()
	app.Get("/", middleware.RequireAuth(cfg), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}

func TestRequireRole_Allowed(t *testing.T) {
	cfg := testCfg()
	app := fiber.New()
	app.Get("/", middleware.RequireAuth(cfg), middleware.RequireRole("admin"), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	token := makeToken(cfg, "admin-1", "admin", time.Hour)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestRequireRole_Forbidden(t *testing.T) {
	cfg := testCfg()
	app := fiber.New()
	app.Get("/", middleware.RequireAuth(cfg), middleware.RequireRole("admin"), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	token := makeToken(cfg, "user-1", "user", time.Hour)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403, got %d", resp.StatusCode)
	}
}

// adminOnlyApp is exactly how the admin surface is guarded.
func adminOnlyApp(cfg *config.Config) *fiber.App {
	app := fiber.New()
	app.Get("/", middleware.RequireAuth(cfg), middleware.RequireRole("admin"), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})
	return app
}

// statusFor presents token as a bearer session and returns the status.
func statusFor(t *testing.T, app *fiber.App, token string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

// An invite token is signed with the same secret and the same registered claims
// as a session token, but carries the invite audience and no user_id. Forwarded
// as a bearer token it must not reach the admin surface, which is guarded by
// exactly RequireAuth+RequireRole("admin").
func TestRequireAuth_RejectsInviteToken(t *testing.T) {
	cfg := testCfg()
	invite := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":  "invite-1",
		"aud":  []string{"invite"},
		"role": "admin",
		"tier": "pro",
		"exp":  time.Now().Add(time.Hour).Unix(),
		"iat":  time.Now().Unix(),
	})
	token, err := invite.SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatalf("sign invite token: %v", err)
	}

	if got := statusFor(t, adminOnlyApp(cfg), token); got != 401 {
		t.Fatalf("invite token on an admin route: status = %d, want 401", got)
	}
}

// The audience is the only thing separating a session from the other tokens
// signed with the same secret, so a token that carries none — or the invite
// audience — is not a session.
func TestRequireAuth_RequiresTheSessionAudience(t *testing.T) {
	cfg := testCfg()
	expiry := time.Now().Add(time.Hour)

	for name, claims := range map[string]jwt.RegisteredClaims{
		"no audience":    {ExpiresAt: jwt.NewNumericDate(expiry), IssuedAt: jwt.NewNumericDate(time.Now())},
		"invite aud":     {Audience: jwt.ClaimStrings{"invite"}, ExpiresAt: jwt.NewNumericDate(expiry), IssuedAt: jwt.NewNumericDate(time.Now())},
		"alien audience": {Audience: jwt.ClaimStrings{"other-service"}, ExpiresAt: jwt.NewNumericDate(expiry), IssuedAt: jwt.NewNumericDate(time.Now())},
	} {
		signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, middleware.Claims{
			UserID: "user-1", Role: "admin", RegisteredClaims: claims,
		}).SignedString([]byte(cfg.JWTSecret))
		if err != nil {
			t.Fatalf("%s: sign: %v", name, err)
		}
		if got := statusFor(t, adminOnlyApp(cfg), signed); got != 401 {
			t.Fatalf("%s: status = %d, want 401", name, got)
		}
	}

	// The session audience, and nothing else, is what passes.
	if got := statusFor(t, adminOnlyApp(cfg), makeToken(cfg, "user-1", "admin", time.Hour)); got != 200 {
		t.Fatalf("session token: status = %d, want 200", got)
	}
}

// The algorithm is pinned to HS256: another HMAC variant over the same secret
// is not a session token.
func TestRequireAuth_RejectsNonHS256Token(t *testing.T) {
	cfg := testCfg()
	claims := middleware.Claims{
		UserID: "user-1",
		Role:   "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatalf("sign HS512 token: %v", err)
	}

	if got := statusFor(t, adminOnlyApp(cfg), token); got != 401 {
		t.Fatalf("HS512 token: status = %d, want 401", got)
	}
}

// A role is a fact about an account: a session-shaped token that names
// role=admin but carries no user_id cannot satisfy a role check.
func TestRequireRole_RefusesIdentityLessToken(t *testing.T) {
	cfg := testCfg()
	claims := middleware.Claims{
		Role: "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	if got := statusFor(t, adminOnlyApp(cfg), token); got != 403 {
		t.Fatalf("identity-less admin token: status = %d, want 403", got)
	}
}

type mockFeatureFlagRepo struct {
	flags map[string]domain.FeatureFlag
	err   error
}

func (m *mockFeatureFlagRepo) GetAll(ctx context.Context) ([]domain.FeatureFlag, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := make([]domain.FeatureFlag, 0, len(m.flags))
	for _, f := range m.flags {
		result = append(result, f)
	}
	return result, nil
}

func (m *mockFeatureFlagRepo) GetByKey(ctx context.Context, key string) (*domain.FeatureFlag, error) {
	if m.err != nil {
		return nil, m.err
	}
	if f, ok := m.flags[key]; ok {
		return &f, nil
	}
	return nil, nil
}

func (m *mockFeatureFlagRepo) Set(ctx context.Context, key string, enabled bool) error {
	if m.err != nil {
		return m.err
	}
	m.flags[key] = domain.FeatureFlag{Key: key, Enabled: enabled}
	return nil
}

func TestRequireFeature_NilRepo(t *testing.T) {
	app := fiber.New()
	app.Get("/", middleware.RequireFeature(nil, "some_feature"), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 (fail-open), got %d", resp.StatusCode)
	}
}

func TestRequireFeature_RepoError(t *testing.T) {
	repo := &mockFeatureFlagRepo{err: errors.New("db error")}
	app := fiber.New()
	app.Get("/", middleware.RequireFeature(repo, "some_feature"), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 500 {
		t.Fatalf("expected 500, got %d", resp.StatusCode)
	}
}

func TestRequireFeature_Enabled(t *testing.T) {
	repo := &mockFeatureFlagRepo{
		flags: map[string]domain.FeatureFlag{"some_feature": {Key: "some_feature", Enabled: true}},
	}
	app := fiber.New()
	app.Get("/", middleware.RequireFeature(repo, "some_feature"), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestRequireFeature_Disabled(t *testing.T) {
	repo := &mockFeatureFlagRepo{
		flags: map[string]domain.FeatureFlag{"some_feature": {Key: "some_feature", Enabled: false}},
	}
	app := fiber.New()
	app.Get("/", middleware.RequireFeature(repo, "some_feature"), func(c *fiber.Ctx) error {
		return c.SendStatus(200)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 404 {
		t.Fatalf("expected 404, got %d", resp.StatusCode)
	}
}

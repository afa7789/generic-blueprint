package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/pkg/config"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/crypto/bcrypt"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

// policySettings is a security_settings fake whose rows the test controls
// (testutil.MockSecuritySettingRepo only updates seeded keys).
type policySettings struct {
	rows map[string]string
	err  error
}

func (p *policySettings) GetAll(context.Context) ([]domain.SecuritySetting, error) {
	if p.err != nil {
		return nil, p.err
	}
	settings := make([]domain.SecuritySetting, 0, len(p.rows))
	for key, value := range p.rows {
		settings = append(settings, domain.SecuritySetting{Key: key, Value: value})
	}
	return settings, nil
}

func (p *policySettings) GetByKey(context.Context, string) (*domain.SecuritySetting, error) {
	return nil, errors.New("not implemented")
}

func (p *policySettings) Update(context.Context, string, string) error {
	return errors.New("not implemented")
}

func setupAuthAppWithPolicy(rows map[string]string) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	cfg := testConfig()
	h := handlers.NewAuthHandler(testutil.NewMockUserRepo(), testutil.NewMockFeatureFlagRepo(), &policySettings{rows: rows}, nil, cfg, nil)

	app.Post("/register", h.Register)
	app.Post("/login", h.Login)
	app.Post("/reset-password", h.ResetPassword)

	return app
}

// testResponse carries a response whose body the helper already read and
// closed: no caller can leak it, and the assertions read plain data.
type testResponse struct {
	StatusCode int
	Header     http.Header
	Cookies    []*http.Cookie
	Body       []byte
}

func do(t *testing.T, app *fiber.App, method, path string, body map[string]string) testResponse {
	t.Helper()
	req := httptest.NewRequest(method, path, jsonBody(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return testResponse{StatusCode: resp.StatusCode, Header: resp.Header, Cookies: resp.Cookies(), Body: raw}
}

func post(t *testing.T, app *fiber.App, path string, body map[string]string) testResponse {
	t.Helper()
	return do(t, app, http.MethodPost, path, body)
}

func decodeBody(t *testing.T, resp testResponse) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestLoadSecurityPolicy_ReadsSettings(t *testing.T) {
	t.Parallel()
	settings := &policySettings{rows: map[string]string{
		"max_login_attempts":  "3",
		"login_lock_duration": "45",
		"password_min_length": "12",
		"session_max_age":     "2",
		"unrelated_key":       "9",
	}}

	policy := handlers.LoadSecurityPolicy(context.Background(), settings)
	if policy.MaxLoginAttempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", policy.MaxLoginAttempts)
	}
	if policy.LoginLockDuration != 45*time.Minute {
		t.Fatalf("expected 45m lock, got %s", policy.LoginLockDuration)
	}
	if policy.PasswordMinLength != 12 {
		t.Fatalf("expected 12 chars minimum, got %d", policy.PasswordMinLength)
	}
	if policy.SessionMaxAge != 2*time.Hour {
		t.Fatalf("expected 2h session, got %s", policy.SessionMaxAge)
	}
}

func TestLoadSecurityPolicy_FallsBackToDefaults(t *testing.T) {
	t.Parallel()
	settings := &policySettings{rows: map[string]string{
		"max_login_attempts":  "not-a-number",
		"login_lock_duration": "0",
		"password_min_length": "-4",
	}}

	got := handlers.LoadSecurityPolicy(context.Background(), settings)
	if got != handlers.DefaultSecurityPolicy() {
		t.Fatalf("expected defaults for invalid rows, got %+v", got)
	}

	// No repository wired at all (a handler built without settings) keeps the
	// same defaults instead of disabling enforcement.
	if got := handlers.LoadSecurityPolicy(context.Background(), nil); got != handlers.DefaultSecurityPolicy() {
		t.Fatalf("expected defaults without a repository, got %+v", got)
	}
}

func TestLoadSecurityPolicy_RepositoryErrorKeepsDefaults(t *testing.T) {
	t.Parallel()
	settings := &policySettings{err: errors.New("db down")}

	if got := handlers.LoadSecurityPolicy(context.Background(), settings); got != handlers.DefaultSecurityPolicy() {
		t.Fatalf("expected defaults on repository error, got %+v", got)
	}
}

func TestRegister_RejectsPasswordBelowPolicy(t *testing.T) {
	t.Parallel()
	app := setupAuthAppWithPolicy(map[string]string{"password_min_length": "12"})

	resp := post(t, app, "/register", map[string]string{"email": "short@example.com", "password": "elevenchars"})
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for an 11-char password, got %d", resp.StatusCode)
	}
	if msg, _ := decodeBody(t, resp)["error"].(string); msg != "password must be at least 12 characters" {
		t.Fatalf("unexpected error message %q", msg)
	}

	resp = post(t, app, "/register", map[string]string{"email": "long@example.com", "password": "twelvechars!"})
	if resp.StatusCode != 201 {
		t.Fatalf("expected 201 for a 12-char password, got %d", resp.StatusCode)
	}
}

func TestResetPassword_RejectsPasswordBelowPolicy(t *testing.T) {
	t.Parallel()
	app := setupAuthAppWithPolicy(map[string]string{"password_min_length": "12"})

	resp := post(t, app, "/reset-password", map[string]string{"token": "t", "password": "short"})
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for a short password, got %d", resp.StatusCode)
	}
}

// ChangePassword is the third password-setting path, so it must reject the
// same short passwords Register does, with the same status and message.
func TestChangePassword_AppliesConfiguredPasswordPolicy(t *testing.T) {
	t.Parallel()
	users := testutil.NewMockUserRepo()
	hash, err := bcrypt.GenerateFromPassword([]byte("current-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := users.Create(context.Background(), &domain.User{
		ID:            "user-1",
		Email:         "change@example.com",
		Role:          "user",
		EmailVerified: true,
		PasswordHash:  string(hash),
	}); err != nil {
		t.Fatal(err)
	}

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	h := handlers.NewUserHandler(users, testutil.NewMockUserProfileRepo(),
		&policySettings{rows: map[string]string{"password_min_length": "12"}}, config.NewStore(testConfig()))
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("user_id", "user-1")
		return c.Next()
	})
	app.Put("/user/password", h.ChangePassword)

	resp := do(t, app, http.MethodPut, "/user/password", map[string]string{
		"current_password": "current-password",
		"new_password":     "elevenchars",
	})
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for an 11-char password, got %d", resp.StatusCode)
	}
	if msg, _ := decodeBody(t, resp)["error"].(string); msg != "password must be at least 12 characters" {
		t.Fatalf("unexpected error message %q", msg)
	}

	resp = do(t, app, http.MethodPut, "/user/password", map[string]string{
		"current_password": "current-password",
		"new_password":     "twelvechars!",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 for a 12-char password, got %d", resp.StatusCode)
	}

	// The accepted change really persisted the new hash.
	updated, err := users.FindByID(context.Background(), "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(updated.PasswordHash), []byte("twelvechars!")); err != nil {
		t.Fatal("the stored hash does not match the accepted new password")
	}
}

func TestLogin_LocksAccountAfterMaxAttempts(t *testing.T) {
	t.Parallel()
	app := setupAuthAppWithPolicy(map[string]string{
		"max_login_attempts":  "3",
		"login_lock_duration": "15",
	})

	register := post(t, app, "/register", map[string]string{"email": "lock@example.com", "password": "password123"})
	if register.StatusCode != 201 {
		t.Fatalf("register failed with %d", register.StatusCode)
	}

	for attempt := 1; attempt <= 3; attempt++ {
		resp := post(t, app, "/login", map[string]string{"email": "lock@example.com", "password": "wrong-password"})
		if resp.StatusCode != 401 {
			t.Fatalf("attempt %d: expected 401, got %d", attempt, resp.StatusCode)
		}
	}

	// Fourth attempt is past max_login_attempts: blocked even with the right
	// password, for the configured lock duration.
	resp := post(t, app, "/login", map[string]string{"email": "lock@example.com", "password": "password123"})
	if resp.StatusCode != 429 {
		t.Fatalf("expected 429 once locked, got %d", resp.StatusCode)
	}
	body := decodeBody(t, resp)
	retryAfter, ok := body["retry_after"].(float64)
	if !ok || retryAfter <= 0 || retryAfter > 15*60 {
		t.Fatalf("expected a retry_after within the 15m lock, got %v", body["retry_after"])
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("expected a Retry-After header on the locked response")
	}
}

func TestLogin_ResetsFailuresOnSuccess(t *testing.T) {
	t.Parallel()
	app := setupAuthAppWithPolicy(map[string]string{"max_login_attempts": "3"})

	register := post(t, app, "/register", map[string]string{"email": "reset@example.com", "password": "password123"})
	if register.StatusCode != 201 {
		t.Fatalf("register failed with %d", register.StatusCode)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if resp := post(t, app, "/login", map[string]string{"email": "reset@example.com", "password": "nope-nope"}); resp.StatusCode != 401 {
			t.Fatalf("attempt %d: expected 401, got %d", attempt, resp.StatusCode)
		}
	}
	if resp := post(t, app, "/login", map[string]string{"email": "reset@example.com", "password": "password123"}); resp.StatusCode != 200 {
		t.Fatalf("expected 200 on the successful login, got %d", resp.StatusCode)
	}

	// The counter was cleared, so the account is not locked by the earlier
	// failures.
	if resp := post(t, app, "/login", map[string]string{"email": "reset@example.com", "password": "nope-nope"}); resp.StatusCode != 401 {
		t.Fatalf("expected 401 after the reset, got %d", resp.StatusCode)
	}
}

func TestRefresh_UsesConfiguredSessionMaxAge(t *testing.T) {
	t.Parallel()
	app := setupAuthAppWithPolicy(map[string]string{"session_max_age": "2"})

	resp := post(t, app, "/register", map[string]string{"email": "session@example.com", "password": "password123"})
	if resp.StatusCode != 201 {
		t.Fatalf("register failed with %d", resp.StatusCode)
	}

	for _, cookie := range resp.Cookies {
		if cookie.Name != "refresh_token" {
			continue
		}
		if cookie.MaxAge != int((2 * time.Hour).Seconds()) {
			t.Fatalf("expected the refresh cookie to expire in 2h, got %d", cookie.MaxAge)
		}
		return
	}
	t.Fatal("no refresh_token cookie in the register response")
}

// The SPA refreshes its access token with the refresh cookie, so the global
// security middleware must let that state-changing request through (same
// origin) without dropping the CSRF guard.
func TestRefreshFlow_BehindGlobalSecurityMiddleware(t *testing.T) {
	t.Parallel()
	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Use(middleware.SecurityHeaders())
	cfg := testConfig()
	h := handlers.NewAuthHandler(testutil.NewMockUserRepo(), testutil.NewMockFeatureFlagRepo(), &policySettings{}, nil, cfg, nil)
	app.Post("/register", h.Register)
	app.Post("/refresh", h.Refresh)

	register := post(t, app, "/register", map[string]string{"email": "spa@example.com", "password": "password123"})
	if register.StatusCode != 201 {
		t.Fatalf("register failed with %d", register.StatusCode)
	}
	var refreshCookie *http.Cookie
	for _, cookie := range register.Cookies {
		if cookie.Name == "refresh_token" {
			refreshCookie = cookie
		}
	}
	if refreshCookie == nil {
		t.Fatal("no refresh_token cookie in the register response")
	}

	req := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: refreshCookie.Value})
	req.Header.Set("Origin", "http://example.com")
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected the same-origin refresh to pass, got %d", resp.StatusCode)
	}

	// A cross-site page cannot drive the refresh with the user's cookie.
	req = httptest.NewRequest(http.MethodPost, "/refresh", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: refreshCookie.Value})
	req.Header.Set("Origin", "https://evil.example")
	resp, err = app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 403 {
		t.Fatalf("expected the cross-origin refresh to be rejected, got %d", resp.StatusCode)
	}
}

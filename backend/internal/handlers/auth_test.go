package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	kitemail "github.com/afa/blueprint/kit/email"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

func testConfig() *config.Config {
	return &config.Config{
		JWTSecret:     "test-secret-key",
		JWTExpiry:     15 * time.Minute,
		RefreshExpiry: 7 * 24 * time.Hour,
		Env:           "development",
		BcryptCost:    4, // bcrypt.MinCost — keep tests fast
	}
}

// testTimeout is passed to (*fiber.App).Test so bcrypt-heavy auth flows don't
// hit the default 1s timeout under `-race`.
const testTimeout = -1

func setupAuthApp() *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	userRepo := testutil.NewMockUserRepo()
	flagRepo := testutil.NewMockFeatureFlagRepo()
	cfg := testConfig()
	h := handlers.NewAuthHandler(userRepo, flagRepo, nil, nil, cfg, nil)

	app.Post("/register", h.Register)
	app.Post("/login", h.Login)
	app.Post("/logout", h.Logout)
	app.Post("/refresh", h.Refresh)
	app.Get("/me", middleware.RequireAuth(cfg), h.Me)

	return app
}

func jsonBody(v any) *bytes.Buffer {
	b, _ := json.Marshal(v)
	return bytes.NewBuffer(b)
}

func TestRegister_Success(t *testing.T) {
	app := setupAuthApp()

	req := httptest.NewRequest(http.MethodPost, "/register", jsonBody(map[string]string{
		"email":    "alice@example.com",
		"password": "secret123",
	}))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 201 {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["access_token"] == nil {
		t.Fatal("expected access_token in response")
	}
	if body["user"] == nil {
		t.Fatal("expected user in response")
	}
}

func TestRegister_DuplicateEmail(t *testing.T) {
	app := setupAuthApp()

	payload := jsonBody(map[string]string{"email": "bob@example.com", "password": "secret123"})
	req := httptest.NewRequest(http.MethodPost, "/register", payload)
	req.Header.Set("Content-Type", "application/json")
	resp1, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp1.Body.Close() }()

	payload2 := jsonBody(map[string]string{"email": "bob@example.com", "password": "other-password"})
	req2 := httptest.NewRequest(http.MethodPost, "/register", payload2)
	req2.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req2, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 409 {
		t.Fatalf("expected 409, got %d", resp.StatusCode)
	}
}

func TestRegister_MissingFields(t *testing.T) {
	app := setupAuthApp()

	cases := []map[string]string{
		{"email": "", "password": "secret"},
		{"email": "x@x.com", "password": ""},
		{},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/register", jsonBody(c))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, testTimeout)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != 400 {
			t.Fatalf("expected 400 for %v, got %d", c, resp.StatusCode)
		}
	}
}

func TestLogin_Success(t *testing.T) {
	app := setupAuthApp()

	// Register first
	req := httptest.NewRequest(http.MethodPost, "/register", jsonBody(map[string]string{
		"email": "carol@example.com", "password": "pass123",
	}))
	req.Header.Set("Content-Type", "application/json")
	regResp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = regResp.Body.Close() }()

	// Login
	req2 := httptest.NewRequest(http.MethodPost, "/login", jsonBody(map[string]string{
		"email": "carol@example.com", "password": "pass123",
	}))
	req2.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req2, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["access_token"] == nil {
		t.Fatal("expected access_token in login response")
	}
}

func TestLogin_WrongPassword(t *testing.T) {
	app := setupAuthApp()

	req := httptest.NewRequest(http.MethodPost, "/register", jsonBody(map[string]string{
		"email": "dave@example.com", "password": "correct",
	}))
	req.Header.Set("Content-Type", "application/json")
	regResp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = regResp.Body.Close() }()

	req2 := httptest.NewRequest(http.MethodPost, "/login", jsonBody(map[string]string{
		"email": "dave@example.com", "password": "wrong",
	}))
	req2.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req2, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}

func TestLogin_NonexistentEmail(t *testing.T) {
	app := setupAuthApp()

	req := httptest.NewRequest(http.MethodPost, "/login", jsonBody(map[string]string{
		"email": "ghost@example.com", "password": "pass",
	}))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}

func TestMe_WithValidToken(t *testing.T) {
	app := setupAuthApp()
	cfg := testConfig()

	// Register to get a real user
	req := httptest.NewRequest(http.MethodPost, "/register", jsonBody(map[string]string{
		"email": "eve@example.com", "password": "pass123",
	}))
	req.Header.Set("Content-Type", "application/json")
	regResp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = regResp.Body.Close() }()
	var regBody map[string]any
	if err := json.NewDecoder(regResp.Body).Decode(&regBody); err != nil {
		t.Fatal(err)
	}
	token, ok := regBody["access_token"].(string)
	if !ok || token == "" {
		t.Fatal("no access_token in register response")
	}
	_ = cfg // used for reference

	meReq := httptest.NewRequest(http.MethodGet, "/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+token)
	resp, err := app.Test(meReq, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestMe_WithoutToken(t *testing.T) {
	app := setupAuthApp()

	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}

func TestRefresh_Success(t *testing.T) {
	app := setupAuthApp()

	// Register to get cookies
	req := httptest.NewRequest(http.MethodPost, "/register", jsonBody(map[string]string{
		"email": "frank@example.com", "password": "pass123",
	}))
	req.Header.Set("Content-Type", "application/json")
	regResp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = regResp.Body.Close() }()

	// Extract refresh_token cookie
	var refreshCookie string
	for _, c := range regResp.Cookies() {
		if c.Name == "refresh_token" {
			refreshCookie = c.Value
		}
	}
	if refreshCookie == "" {
		t.Fatal("no refresh_token cookie in register response")
	}

	refreshReq := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	refreshReq.AddCookie(&http.Cookie{Name: "refresh_token", Value: refreshCookie})
	resp, err := app.Test(refreshReq, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["access_token"] == nil {
		t.Fatal("expected access_token in refresh response")
	}
}

// refreshApp wires the refresh surface plus an admin-only route, so a test can
// observe both the token a refresh emits and what that token may reach.
func refreshApp() (*fiber.App, *testutil.MockUserRepo) {
	users := testutil.NewMockUserRepo()
	cfg := testConfig()
	h := handlers.NewAuthHandler(users, testutil.NewMockFeatureFlagRepo(), nil, nil, cfg, nil)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Post("/register", h.Register)
	app.Post("/login", h.Login)
	app.Post("/refresh", h.Refresh)
	app.Get("/admin", middleware.RequireAuth(cfg), middleware.RequireRole("admin"), func(c *fiber.Ctx) error {
		return c.SendString("admin ok")
	})
	return app, users
}

func cookieValue(t *testing.T, resp *http.Response, name string) string {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// accessRole decodes the role a freshly minted access token carries.
func accessRole(t *testing.T, accessToken string) string {
	t.Helper()
	claims := &middleware.Claims{}
	if _, err := jwt.ParseWithClaims(accessToken, claims, func(*jwt.Token) (interface{}, error) {
		return []byte(testConfig().JWTSecret), nil
	}, jwt.WithAudience(middleware.SessionTokenAudience)); err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	return claims.Role
}

// A refresh for an account the database no longer has must not mint anything:
// otherwise deleting a user leaves their session alive for the refresh
// lifetime. Acceptance: 401 and no new token.
func TestRefresh_DeletedAccountIsRefused(t *testing.T) {
	app, users := refreshApp()
	ctx := context.Background()

	reg, err := app.Test(jsonReq(http.MethodPost, "/register", map[string]string{"email": "gone@example.com", "password": "pass123"}), testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reg.Body.Close() }()
	if reg.StatusCode != 201 {
		t.Fatalf("register: expected 201, got %d", reg.StatusCode)
	}
	refreshCookie := cookieValue(t, reg, "refresh_token")
	if refreshCookie == "" {
		t.Fatal("register did not set a refresh_token cookie")
	}

	u, err := users.FindByEmail(ctx, "gone@example.com")
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	if err := users.Delete(ctx, u.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: refreshCookie})
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 401 {
		t.Fatalf("deleted account refresh: expected 401, got %d", resp.StatusCode)
	}
	if got := cookieValue(t, resp, "access_token"); got != "" {
		t.Fatalf("deleted account refresh emitted an access token cookie %q", got)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "refresh_token" && c.Value != "" && c.MaxAge > 0 {
			t.Fatalf("deleted account refresh left the refresh cookie live (value %q, max-age %d)", c.Value, c.MaxAge)
		}
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err == nil {
		if _, ok := body["access_token"]; ok {
			t.Fatal("deleted account refresh returned an access_token")
		}
	}
}

// A role change must take effect on the next refresh: the request carries an
// admin-role refresh token, but the database says user, so the new access token
// must be a user and the admin route must refuse it. Acceptance: demotion.
func TestRefresh_RoleComesFromDatabaseNotClaim(t *testing.T) {
	app, users := refreshApp()
	ctx := context.Background()
	const email = "demote@example.com"

	reg, err := app.Test(jsonReq(http.MethodPost, "/register", map[string]string{"email": email, "password": "pass123"}), testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reg.Body.Close() }()
	if reg.StatusCode != 201 {
		t.Fatalf("register: expected 201, got %d", reg.StatusCode)
	}

	u, err := users.FindByEmail(ctx, email)
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	u.Role = "admin"
	if err := users.Update(ctx, u); err != nil {
		t.Fatalf("promote user: %v", err)
	}

	// Log in after promotion so the refresh token carries role=admin.
	login, err := app.Test(jsonReq(http.MethodPost, "/login", map[string]string{"email": email, "password": "pass123"}), testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = login.Body.Close() }()
	if login.StatusCode != 200 {
		t.Fatalf("login: expected 200, got %d", login.StatusCode)
	}
	adminRefresh := cookieValue(t, login, "refresh_token")
	if adminRefresh == "" {
		t.Fatal("login did not set a refresh_token cookie")
	}
	if role := accessRole(t, cookieValue(t, login, "access_token")); role != "admin" {
		t.Fatalf("precondition: login token carries role %q, want admin", role)
	}

	// Demote in the database; the still-valid admin refresh token must not
	// re-mint an admin.
	u, err = users.FindByEmail(ctx, email)
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	u.Role = "user"
	if err := users.Update(ctx, u); err != nil {
		t.Fatalf("demote user: %v", err)
	}

	refreshReq := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	refreshReq.AddCookie(&http.Cookie{Name: "refresh_token", Value: adminRefresh})
	resp, err := app.Test(refreshReq, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("refresh after demotion: expected 200, got %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	access, _ := body["access_token"].(string)
	if access == "" {
		t.Fatal("refresh response missing access_token")
	}
	if role := accessRole(t, access); role != "user" {
		t.Fatalf("refreshed token carries role %q, want user", role)
	}

	adminReq := httptest.NewRequest(http.MethodGet, "/admin", nil)
	adminReq.Header.Set("Authorization", "Bearer "+access)
	adminResp, err := app.Test(adminReq, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adminResp.Body.Close() }()
	if adminResp.StatusCode != 403 {
		t.Fatalf("demoted user reached admin route: expected 403, got %d", adminResp.StatusCode)
	}
}

func TestLogout_ClearsCookies(t *testing.T) {
	app := setupAuthApp()

	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	// Verify that cookies are cleared.
	// Fiber sets MaxAge=-1 internally; the HTTP response encodes this as Max-Age=0
	// (which instructs browsers to delete the cookie) or an Expires in the past.
	cleared := map[string]bool{}
	for _, c := range resp.Cookies() {
		if c.Name == "access_token" || c.Name == "refresh_token" {
			// MaxAge=0 with empty value signals deletion; also accept negative values
			if c.Value == "" && c.MaxAge <= 0 {
				cleared[c.Name] = true
			}
		}
	}
	for _, name := range []string{"access_token", "refresh_token"} {
		if !cleared[name] {
			t.Fatalf("expected cookie %s to be cleared (empty value + MaxAge<=0)", name)
		}
	}
}

// --- FEAT-002/003: real password-reset and e-mail-verification flows ---------

// recordingNotifier captures the messages the handler schedules, so a test can
// follow the link the user would actually receive.
type recordingNotifier struct{ sent []kitemail.Message }

func (r *recordingNotifier) Send(_ context.Context, msg kitemail.Message) error {
	r.sent = append(r.sent, msg)
	return nil
}

// jsonReq builds a JSON request; Fiber's BodyParser only parses a body when
// the content type says how.
func jsonReq(method, path string, body any) *http.Request {
	req := httptest.NewRequest(method, path, jsonBody(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// tokenFromMail pulls the single-use token out of the link the e-mail carries.
func tokenFromMail(t *testing.T, msg kitemail.Message) string {
	t.Helper()
	idx := strings.Index(msg.Text, "token=")
	if idx < 0 {
		t.Fatalf("no token in message %q", msg.Text)
	}
	rest := msg.Text[idx+len("token="):]
	end := strings.IndexAny(rest, "\r\n \t")
	if end < 0 {
		end = len(rest)
	}
	return rest[:end]
}

// flowApp wires the whole auth surface the way main.go does, with no Redis
// (the token stores fall back to in-process state) and a recording notifier.
func flowApp(t *testing.T) (*fiber.App, *testutil.MockUserRepo, *testutil.MockFeatureFlagRepo, *recordingNotifier) {
	t.Helper()
	users := testutil.NewMockUserRepo()
	flags := testutil.NewMockFeatureFlagRepo()
	notifier := &recordingNotifier{}
	h := handlers.NewAuthHandler(users, flags, nil, nil, testConfig(), notifier)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Post("/register", h.Register)
	app.Post("/login", h.Login)
	app.Post("/forgot-password", h.ForgotPassword)
	app.Post("/reset-password", h.ResetPassword)
	app.Get("/verify-email", h.VerifyEmail)
	return app, users, flags, notifier
}

func TestForgotPassword_EmailsARealSingleUseResetLink(t *testing.T) {
	app, users, _, notifier := flowApp(t)
	ctx := context.Background()

	oldHash, _ := bcrypt.GenerateFromPassword([]byte("old-secret1"), bcrypt.MinCost)
	id := uuid.NewString()
	if err := users.Create(ctx, &domain.User{ID: id, Email: "reset@example.com", PasswordHash: string(oldHash), Role: "user"}); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	resp, err := app.Test(jsonReq(http.MethodPost, "/forgot-password",
		map[string]string{"email": "reset@example.com"}).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("forgot-password: status = %d, want 200", resp.StatusCode)
	}
	_ = resp.Body.Close()

	if len(notifier.sent) != 1 {
		t.Fatalf("scheduled %d messages, want 1", len(notifier.sent))
	}
	msg := notifier.sent[0]
	if len(msg.To) != 1 || msg.To[0] != "reset@example.com" {
		t.Fatalf("message to %v, want the requested address", msg.To)
	}
	token := tokenFromMail(t, msg)

	// The link works once.
	resp, err = app.Test(jsonReq(http.MethodPost, "/reset-password",
		map[string]string{"token": token, "password": "brand-new-secret"}).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset-password: status = %d, want 200", resp.StatusCode)
	}
	_ = resp.Body.Close()

	u, err := users.FindByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("brand-new-secret")); err != nil {
		t.Fatalf("stored hash does not match the new password: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("old-secret1")); err == nil {
		t.Fatal("stored hash still matches the old password")
	}

	// Reusing the token is refused.
	resp, err = app.Test(jsonReq(http.MethodPost, "/reset-password",
		map[string]string{"token": token, "password": "third-secret"}).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("reused token: status = %d, want 400", resp.StatusCode)
	}
}

func TestForgotPassword_UnknownEmailIsNotRevealedAndSendsNothing(t *testing.T) {
	app, _, _, notifier := flowApp(t)

	resp, err := app.Test(jsonReq(http.MethodPost, "/forgot-password",
		map[string]string{"email": "nobody@example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (no address enumeration)", resp.StatusCode)
	}
	if len(notifier.sent) != 0 {
		t.Fatalf("scheduled %d messages for an unknown address, want 0", len(notifier.sent))
	}
}

func TestRegister_VerificationEmailUnblocksLogin(t *testing.T) {
	app, _, flags, notifier := flowApp(t)
	ctx := context.Background()
	if err := flags.Set(ctx, "email_verification_required", true); err != nil {
		t.Fatalf("enable flag: %v", err)
	}

	resp, err := app.Test(jsonReq(http.MethodPost, "/register",
		map[string]string{"email": "verify@example.com", "password": "secret123"}).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: status = %d, want 201", resp.StatusCode)
	}
	var registered struct {
		VerificationRequired bool `json:"verification_required"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&registered); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !registered.VerificationRequired {
		t.Fatal("register did not report verification_required")
	}
	if len(notifier.sent) != 1 {
		t.Fatalf("scheduled %d messages, want 1 verification e-mail", len(notifier.sent))
	}
	token := tokenFromMail(t, notifier.sent[0])

	// Unverified accounts cannot log in while the flag is on.
	resp, err = app.Test(jsonReq(http.MethodPost, "/login",
		map[string]string{"email": "verify@example.com", "password": "secret123"}).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("login before verification: status = %d, want 403", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Consuming the link verifies the account, once.
	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/verify-email?token="+token, nil).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify-email: status = %d, want 200", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/verify-email?token="+token, nil).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("reused verification token: status = %d, want 400", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// The account can log in now.
	resp, err = app.Test(jsonReq(http.MethodPost, "/login",
		map[string]string{"email": "verify@example.com", "password": "secret123"}).WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login after verification: status = %d, want 200", resp.StatusCode)
	}
}

package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/crypto/bcrypt"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
)

// Each helper below drives one password-setting path end to end and returns the
// hash the path stored, so the test can read the cost back off it.

func registerCostHash(t *testing.T, cfg *config.Config) string {
	t.Helper()
	users := testutil.NewMockUserRepo()
	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	h := handlers.NewAuthHandler(users, nil, nil, nil, cfg, nil)
	app.Post("/register", h.Register)

	resp := post(t, app, "/register", map[string]string{"email": "cost@example.com", "password": "supersecret"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: got %d (%s)", resp.StatusCode, resp.Body)
	}
	u, err := users.FindByEmail(context.Background(), "cost@example.com")
	if err != nil {
		t.Fatalf("registered user not stored: %v", err)
	}
	return u.PasswordHash
}

func resetCostHash(t *testing.T, cfg *config.Config) string {
	t.Helper()
	users := testutil.NewMockUserRepo()
	if err := users.Create(context.Background(), &domain.User{
		ID: "user-reset", Email: "reset@example.com", Role: "user", PasswordHash: "old-hash",
	}); err != nil {
		t.Fatal(err)
	}
	mail := &recordingMailer{}
	h := handlers.NewAuthHandler(users, nil, nil, nil, cfg, mail)
	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Post("/forgot-password", h.ForgotPassword)
	app.Post("/reset-password", h.ResetPassword)

	if resp := post(t, app, "/forgot-password", map[string]string{"email": "reset@example.com"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("forgot-password: got %d (%s)", resp.StatusCode, resp.Body)
	}
	sent := mail.sent()
	if len(sent) != 1 {
		t.Fatalf("expected one reset e-mail, got %d", len(sent))
	}
	// The link is one line inside the message body; the token is its last
	// query parameter.
	var link string
	for _, line := range strings.Split(sent[0].Text, "\n") {
		if strings.Contains(line, "token=") {
			link = strings.TrimSpace(line)
			break
		}
	}
	if link == "" {
		t.Fatalf("reset e-mail carries no link: %q", sent[0].Text)
	}
	token := tokenOf(t, link)

	if resp := post(t, app, "/reset-password", map[string]string{"token": token, "password": "brandnewsecret"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("reset-password: got %d (%s)", resp.StatusCode, resp.Body)
	}
	u, err := users.FindByID(context.Background(), "user-reset")
	if err != nil {
		t.Fatal(err)
	}
	return u.PasswordHash
}

func inviteCostHash(t *testing.T, cfg *config.Config) string {
	t.Helper()
	invites := newMemInvites()
	invite := handlers.Invite{
		ID: "invite-1", Email: "invited@example.com", Role: "user", Tier: "free",
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := invites.Create(context.Background(), &invite); err != nil {
		t.Fatal(err)
	}
	token := signInviteForTest(t, cfg.JWTSecret, invite)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	h := handlers.NewInvitesHandler(invites, nil, nil, cfg)
	app.Post("/invites/accept", h.Accept)

	if resp := post(t, app, "/invites/accept", map[string]string{"token": token, "password": "supersecret"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("invite accept: got %d (%s)", resp.StatusCode, resp.Body)
	}
	account, ok := invites.accounts["invited@example.com"]
	if !ok {
		t.Fatalf("accept installed no account: %+v", invites.accounts)
	}
	return account.PasswordHash
}

func changePasswordCostHash(t *testing.T, cfg *config.Config) string {
	t.Helper()
	users := testutil.NewMockUserRepo()
	current, err := bcrypt.GenerateFromPassword([]byte("current-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := users.Create(context.Background(), &domain.User{
		ID: "user-1", Email: "change@example.com", Role: "user", EmailVerified: true, PasswordHash: string(current),
	}); err != nil {
		t.Fatal(err)
	}

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	h := handlers.NewUserHandler(users, testutil.NewMockUserProfileRepo(), nil, config.NewStore(cfg))
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("user_id", "user-1")
		return c.Next()
	})
	app.Put("/user/password", h.ChangePassword)

	if resp := do(t, app, http.MethodPut, "/user/password", map[string]string{
		"current_password": "current-password",
		"new_password":     "brandnewsecret",
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("change-password: got %d (%s)", resp.StatusCode, resp.Body)
	}
	u, err := users.FindByID(context.Background(), "user-1")
	if err != nil {
		t.Fatal(err)
	}
	return u.PasswordHash
}

// Every path that writes a password hash uses the deployment's configured
// bcrypt cost — one rule, so a password change cannot install a weaker hash
// than registration or a reset wrote. With BCRYPT_COST unset they all fall back
// to the same default.
func TestPasswordHashCost_UnifiedAcrossSettingPaths(t *testing.T) {
	t.Parallel()

	paths := []struct {
		name string
		hash func(t *testing.T, cfg *config.Config) string
	}{
		{"register", registerCostHash},
		{"reset-password", resetCostHash},
		{"invite-accept", inviteCostHash},
		{"change-password", changePasswordCostHash},
	}
	cases := []struct {
		name string
		cost int // 0 is an unset BCRYPT_COST
		want int
	}{
		{"configured", 5, 5},
		{"unset", 0, 12}, // config's BCRYPT_COST default
	}

	for _, tc := range cases {
		for _, p := range paths {
			t.Run(fmt.Sprintf("%s/%s", tc.name, p.name), func(t *testing.T) {
				t.Parallel()
				cfg := testConfig()
				cfg.BcryptCost = tc.cost

				stored := p.hash(t, cfg)
				got, err := bcrypt.Cost([]byte(stored))
				if err != nil {
					t.Fatalf("stored password hash is not a bcrypt hash: %v", err)
				}
				if got != tc.want {
					t.Fatalf("hash cost = %d, want %d", got, tc.want)
				}
			})
		}
	}
}

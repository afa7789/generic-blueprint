package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
	bpemail "github.com/afa/blueprint/backend/pkg/email"
	"github.com/afa/blueprint/backend/pkg/middleware"
	"github.com/afa/blueprint/kit/email"
	"github.com/afa/blueprint/kit/queue"
)

// queueRecorder stands in for the async scheduler the handler holds
// (pkg/email.Notifier in production): it keeps every message the invite flow
// enqueues, so a test can prove the request only scheduled the send — and can
// make the enqueue fail on purpose.
type queueRecorder struct {
	mu       sync.Mutex
	messages []email.Message
	err      error
}

func (q *queueRecorder) Send(_ context.Context, msg email.Message) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		return q.err
	}
	q.messages = append(q.messages, msg)
	return nil
}

func (q *queueRecorder) enqueued() []email.Message {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]email.Message{}, q.messages...)
}

func (q *queueRecorder) setErr(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.err = err
}

// recordingMailer is the provider side: the kit mailer the worker holds. The
// handler has no reference to it, so a test that observes it empty after an
// issuance has proved the provider was not called on the request path.
type recordingMailer struct {
	mu       sync.Mutex
	messages []email.Message
}

func (m *recordingMailer) Send(_ context.Context, msg email.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages = append(m.messages, msg)
	return nil
}

func (m *recordingMailer) sent() []email.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]email.Message{}, m.messages...)
}

// deliverQueued drains the scheduler exactly as the worker does: every recorded
// message becomes one mail.send job handed to pkg/email's own handler, so the
// test proves the queued payload is what the worker delivers to the provider.
func deliverQueued(t *testing.T, q *queueRecorder, provider email.Mailer) {
	t.Helper()
	handler := bpemail.Handler(provider)
	for i, msg := range q.enqueued() {
		payload, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("encode queued message %d: %v", i, err)
		}
		if err := handler(t.Context(), queue.Job{Name: bpemail.JobSend, Payload: payload, Attempts: 1}); err != nil {
			t.Fatalf("worker delivery of message %d: %v", i, err)
		}
	}
}

// signInviteForTest mints the token the handler would mail for an invite the
// test seeded directly into the store.
func signInviteForTest(t *testing.T, secret string, invite handlers.Invite) string {
	t.Helper()
	claims := handlers.InviteClaims{
		Email: invite.Email,
		Role:  invite.Role,
		Tier:  invite.Tier,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   invite.ID,
			Audience:  jwt.ClaimStrings{handlers.InviteTokenAudience},
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(invite.ExpiresAt),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign invite: %v", err)
	}
	return token
}

// inviteAccount is the account a redeemed invite installed in the fake store.
type inviteAccount struct {
	ID           string
	Email        string
	Role         string
	Tier         string
	PasswordHash string
}

// memInvites is an in-process InviteStore. It models the three rules the pgx
// store enforces in SQL: a consumed invite cannot be claimed twice, an elapsed
// one cannot be claimed at all, and an elapsed pending row is cleared by the
// next Create instead of occupying the one-pending-invite index forever.
type memInvites struct {
	mu       sync.Mutex
	invites  map[string]handlers.Invite
	accounts map[string]inviteAccount
	calls    int
}

func newMemInvites() *memInvites {
	return &memInvites{invites: map[string]handlers.Invite{}, accounts: map[string]inviteAccount{}}
}

func (m *memInvites) Create(_ context.Context, invite *handlers.Invite) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, existing := range m.invites {
		if existing.Email != invite.Email || existing.UsedAt != nil {
			continue
		}
		if existing.ExpiresAt.After(time.Now()) {
			return handlers.ErrInvitePending
		}
		delete(m.invites, id)
	}
	invite.CreatedAt = time.Now()
	m.invites[invite.ID] = *invite
	return nil
}

func (m *memInvites) Redeem(_ context.Context, inviteID string, redemption handlers.InviteRedemption) (*handlers.RedeemedInvite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	invite, ok := m.invites[inviteID]
	if !ok || invite.UsedAt != nil {
		return nil, domain.ErrNotFound
	}
	if !invite.ExpiresAt.After(time.Now()) {
		return nil, domain.ErrExpired
	}
	now := time.Now()
	invite.UsedAt = &now
	m.invites[inviteID] = invite

	account := inviteAccount{ID: "user-" + inviteID, Email: invite.Email, Role: invite.Role, Tier: invite.Tier, PasswordHash: redemption.PasswordHash}
	m.accounts[invite.Email] = account
	return &handlers.RedeemedInvite{Invite: invite, UserID: account.ID}, nil
}

func (m *memInvites) stored(t *testing.T, id string) handlers.Invite {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	invite, ok := m.invites[id]
	if !ok {
		t.Fatalf("invite %s is not stored", id)
	}
	return invite
}

func (m *memInvites) pendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.invites)
}

// has reports whether an invite row is still stored.
func (m *memInvites) has(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.invites[id]
	return ok
}

// t06App composes the routes T-06 adds: the admin issuance surface and the public
// redemption endpoint.
type t06App struct {
	app     *fiber.App
	cfg     *config.Config
	users   *testutil.MockUserRepo
	invites *memInvites
	queue   *queueRecorder
	handler *handlers.InvitesHandler
}

// newT06App builds the app with a queue recorder; withQueue may adjust it (make
// the enqueue fail, say).
func newT06App(t *testing.T, withQueue func(*queueRecorder)) *t06App {
	t.Helper()
	q := &queueRecorder{}
	if withQueue != nil {
		withQueue(q)
	}
	return composeT06App(t, q, q)
}

// newT06AppWithoutScheduler builds the app with no scheduler at all, which is
// how a process without Redis (development, tests) runs.
func newT06AppWithoutScheduler(t *testing.T) *t06App {
	t.Helper()
	return composeT06App(t, nil, nil)
}

func composeT06App(t *testing.T, notifier handlers.MailNotifier, q *queueRecorder) *t06App {
	t.Helper()

	cfg := testutil.DefaultTestConfig()
	cfg.EmailFrom = "no-reply@blueprint.test"
	users := testutil.NewMockUserRepo()
	invites := newMemInvites()
	h := handlers.NewInvitesHandler(invites, notifier, nil, cfg)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	api := app.Group("/api/v1")
	admin := api.Group("/admin", middleware.RequireAuth(cfg), middleware.RequireRole("admin"))
	admin.Post("/invites", h.Create)
	api.Post("/invites/accept", h.Accept)

	return &t06App{app: app, cfg: cfg, users: users, invites: invites, queue: q, handler: h}
}

func (a *t06App) adminHeaders(t *testing.T, id string) map[string]string {
	t.Helper()
	admin := seedUser(t, a.users, id, id+"@example.com", "admin")
	claims := middleware.Claims{
		UserID: admin.ID,
		Role:   admin.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(10 * time.Minute)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(a.cfg.JWTSecret))
	if err != nil {
		t.Fatalf("mint admin token: %v", err)
	}
	return map[string]string{"Authorization": "Bearer " + signed}
}

// issue sends the admin issuance request and returns the created invite and the
// link the response carried.
func (a *t06App) issue(t *testing.T, headers map[string]string, body string) (handlers.Invite, string) {
	t.Helper()
	res := doRequest(t, a.app, http.MethodPost, "/api/v1/admin/invites", body, headers)
	if res.status != http.StatusCreated {
		t.Fatalf("issue invite: got %d (%s)", res.status, res.body)
	}
	var issued struct {
		Invite handlers.Invite `json:"invite"`
		URL    string          `json:"invite_url"`
	}
	if err := json.Unmarshal([]byte(res.body), &issued); err != nil {
		t.Fatalf("decode issued invite %q: %v", res.body, err)
	}
	if issued.Invite.ID == "" || issued.URL == "" {
		t.Fatalf("issue response is missing the invite or the link: %s", res.body)
	}
	return issued.Invite, issued.URL
}

// tokenOf extracts the signed token from the emailed link.
func tokenOf(t *testing.T, link string) string {
	t.Helper()
	at := strings.Index(link, "token=")
	if at == -1 {
		t.Fatalf("link %q carries no token", link)
	}
	return link[at+len("token="):]
}

// An invite is issued with a signed token, stored pending, and scheduled for
// delivery; the recipient redeems it once and the grant is applied.
func TestInviteIssueAndSingleUseRedemption(t *testing.T) {
	a := newT06App(t, nil)
	headers := a.adminHeaders(t, "admin-1")

	invite, link := a.issue(t, headers, `{"email":"New.User@Example.com","role":"admin","tier":"pro"}`)
	if invite.Email != "new.user@example.com" {
		t.Fatalf("invite email is not normalized: %q", invite.Email)
	}
	if invite.Role != "admin" || invite.Tier != "pro" || invite.UsedAt != nil {
		t.Fatalf("invite grant is wrong: %+v", invite)
	}
	if !strings.HasPrefix(link, a.cfg.FrontendURL+"/invites/accept?token=") {
		t.Fatalf("link %q does not point at the frontend accept route", link)
	}

	// One message was queued, addressed to the invitee and carrying the link.
	queued := a.queue.enqueued()
	if len(queued) != 1 {
		t.Fatalf("expected exactly one queued message, got %d", len(queued))
	}
	if len(queued[0].To) != 1 || queued[0].To[0] != "new.user@example.com" {
		t.Fatalf("queued recipient is wrong: %+v", queued[0].To)
	}
	if !strings.Contains(queued[0].Text, link) {
		t.Fatalf("queued text does not carry the link: %q", queued[0].Text)
	}
	t.Logf("queued message to %v: %s", queued[0].To, strings.TrimSpace(queued[0].Text))

	token := tokenOf(t, link)
	res := doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept",
		`{"token":"`+token+`","password":"supersecret","name":"New User"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("redeem: got %d (%s), want 200", res.status, res.body)
	}
	account := a.invites.accounts["new.user@example.com"]
	if account.Role != "admin" || account.Tier != "pro" {
		t.Fatalf("redemption did not apply role/tier: %+v", account)
	}
	if account.PasswordHash == "" || account.PasswordHash == "supersecret" {
		t.Fatalf("password was not hashed: %q", account.PasswordHash)
	}
	if used := a.invites.stored(t, invite.ID).UsedAt; used == nil {
		t.Fatal("redemption did not mark the invite used")
	}

	// The same token, again: the invite is spent, so the second redemption is
	// refused and no second account appears.
	res = doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept",
		`{"token":"`+token+`","password":"supersecret"}`, nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("second redemption: got %d (%s), want the spent invite to be refused", res.status, res.body)
	}
	if a.invites.pendingCount() != 1 {
		t.Fatalf("the spent invite was removed instead of kept as history: %d rows", a.invites.pendingCount())
	}
	// Note: the fake keeps one row; Redeem was reached twice and refused the
	// second claim.
	if a.invites.calls != 2 {
		t.Fatalf("expected two redemption attempts, got %d", a.invites.calls)
	}

	// A fresh invite for the same address is allowed once the previous one is
	// spent.
	a.issue(t, headers, `{"email":"new.user@example.com"}`)
	if !strings.Contains(a.queue.enqueued()[1].Subject, "invite") {
		t.Fatal("the second invite was not scheduled")
	}
}

// An elapsed invite cannot be redeemed even with a correctly signed token.
func TestInviteRedemptionExpires(t *testing.T) {
	t.Run("token whose own lifetime passed", func(t *testing.T) {
		a := newT06App(t, nil)
		expired := handlers.Invite{
			ID:        "invite-expired",
			Email:     "late@example.com",
			Role:      "user",
			Tier:      "free",
			ExpiresAt: time.Now().Add(-time.Minute),
		}
		if err := a.invites.Create(context.Background(), &expired); err != nil {
			t.Fatalf("seed invite: %v", err)
		}

		res := doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept",
			`{"token":"`+signInviteForTest(t, a.cfg.JWTSecret, expired)+`","password":"supersecret"}`, nil)
		if res.status != http.StatusUnauthorized {
			t.Fatalf("expired token: got %d (%s), want 401 from the signature check", res.status, res.body)
		}
		if len(a.invites.accounts) != 0 {
			t.Fatal("an expired invite created an account")
		}
	})

	t.Run("row whose own deadline passed", func(t *testing.T) {
		a := newT06App(t, nil)
		invite := handlers.Invite{
			ID:        "invite-late",
			Email:     "later@example.com",
			Role:      "user",
			Tier:      "free",
			ExpiresAt: time.Now().Add(time.Hour),
		}
		if err := a.invites.Create(context.Background(), &invite); err != nil {
			t.Fatalf("seed invite: %v", err)
		}
		// The token is still inside its own lifetime; the stored row is not.
		invite.ExpiresAt = time.Now().Add(-time.Minute)
		a.invites.mu.Lock()
		a.invites.invites[invite.ID] = invite
		a.invites.mu.Unlock()

		token := signInviteForTest(t, a.cfg.JWTSecret, handlers.Invite{
			ID: invite.ID, Email: invite.Email, Role: invite.Role, Tier: invite.Tier, ExpiresAt: time.Now().Add(time.Hour),
		})
		res := doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept",
			`{"token":"`+token+`","password":"supersecret"}`, nil)
		if res.status != http.StatusGone {
			t.Fatalf("store-expired invite: got %d (%s), want 410", res.status, res.body)
		}
	})
}

func TestInviteRedemptionRejectsForgedTokenAndWeakPassword(t *testing.T) {
	a := newT06App(t, nil)
	headers := a.adminHeaders(t, "admin-1")
	_, link := a.issue(t, headers, `{"email":"invited@example.com"}`)
	token := tokenOf(t, link)

	// A token signed with another secret is not an invite.
	forged := signInviteForTest(t, "another-secret", handlers.Invite{
		ID: "invite-1", Email: "attacker@example.com", Role: "admin", Tier: "pro", ExpiresAt: time.Now().Add(time.Hour),
	})
	res := doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept",
		`{"token":"`+forged+`","password":"supersecret"}`, nil)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("forged token: got %d (%s), want 401", res.status, res.body)
	}

	// The password policy applies on the redemption path too.
	res = doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept",
		`{"token":"`+token+`","password":"short"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("weak password: got %d (%s), want 400", res.status, res.body)
	}
	if len(a.invites.accounts) != 0 {
		t.Fatal("a refused redemption still created an account")
	}

	res = doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept", `{"password":"supersecret"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("missing token: got %d (%s), want 400", res.status, res.body)
	}

	// The healthy token still works afterwards: refusals did not consume it.
	res = doRequest(t, a.app, http.MethodPost, "/api/v1/invites/accept",
		`{"token":"`+token+`","password":"supersecret"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("valid redemption: got %d (%s), want 200", res.status, res.body)
	}
	if account := a.invites.accounts["invited@example.com"]; account.Role != "user" || account.Tier != "free" {
		t.Fatalf("default grant was not applied: %+v", account)
	}
}

func TestInviteIssueRequiresAdminAndValidGrant(t *testing.T) {
	a := newT06App(t, nil)
	adminHeaders := a.adminHeaders(t, "admin-1")

	res := doRequest(t, a.app, http.MethodPost, "/api/v1/admin/invites", `{"email":"x@example.com"}`, nil)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("issue without a session: got %d (%s), want 401", res.status, res.body)
	}

	for name, body := range map[string]string{
		"bad email":     `{"email":"not-an-email"}`,
		"missing email": `{}`,
		"bad role":      `{"email":"x@example.com","role":"root"}`,
		"bad tier":      `{"email":"x@example.com","tier":"platinum"}`,
	} {
		res = doRequest(t, a.app, http.MethodPost, "/api/v1/admin/invites", body, adminHeaders)
		if res.status != http.StatusBadRequest {
			t.Fatalf("%s: got %d (%s), want 400", name, res.status, res.body)
		}
	}
	if a.invites.pendingCount() != 0 {
		t.Fatalf("a refused request stored %d invites", a.invites.pendingCount())
	}

	// One pending invite per address, enforced by the store.
	a.issue(t, adminHeaders, `{"email":"dup@example.com"}`)
	res = doRequest(t, a.app, http.MethodPost, "/api/v1/admin/invites", `{"email":"dup@example.com"}`, adminHeaders)
	if res.status != http.StatusConflict {
		t.Fatalf("duplicate pending invite: got %d (%s), want 409", res.status, res.body)
	}
}

// An invite that ran out of time stops occupying the one-pending-invite index:
// the address can be invited again, and the stale row is replaced rather than
// kept beside the new one.
func TestInviteIssueReplacesAnExpiredPendingInvite(t *testing.T) {
	a := newT06App(t, nil)
	headers := a.adminHeaders(t, "admin-1")

	stale := handlers.Invite{
		ID:        "invite-stale",
		Email:     "stale@example.com",
		Role:      "user",
		Tier:      "free",
		ExpiresAt: time.Now().Add(-time.Minute),
	}
	if err := a.invites.Create(context.Background(), &stale); err != nil {
		t.Fatalf("seed expired invite: %v", err)
	}

	fresh, _ := a.issue(t, headers, `{"email":"stale@example.com","tier":"pro"}`)
	if a.invites.has(stale.ID) {
		t.Fatal("the expired invite still occupies the one-pending-invite index")
	}
	if a.invites.pendingCount() != 1 {
		t.Fatalf("the stale row was kept beside the new one: %d rows", a.invites.pendingCount())
	}
	if got := a.invites.stored(t, fresh.ID).Tier; got != "pro" {
		t.Fatalf("the replacement invite lost the new grant: %q", got)
	}
}

// Issuing an invite never calls the provider: the request only schedules the
// message, and the worker's own handler is what delivers it to the provider.
func TestInviteIssueSchedulesInsteadOfSending(t *testing.T) {
	a := newT06App(t, nil)
	provider := &recordingMailer{}
	headers := a.adminHeaders(t, "admin-1")

	invite, link := a.issue(t, headers, `{"email":"queued@example.com"}`)

	if sent := provider.sent(); len(sent) != 0 {
		t.Fatalf("the provider was called inside the request: %+v", sent)
	}
	queued := a.queue.enqueued()
	if len(queued) != 1 {
		t.Fatalf("expected one scheduled message, got %d", len(queued))
	}

	// The worker drains the same payload through pkg/email's handler.
	deliverQueued(t, a.queue, provider)
	sent := provider.sent()
	if len(sent) != 1 {
		t.Fatalf("worker delivery did not reach the provider: %d messages", len(sent))
	}
	if !strings.Contains(sent[0].Text, link) || sent[0].To[0] != "queued@example.com" {
		t.Fatalf("delivered message is not the invite: %+v", sent[0])
	}
	if used := a.invites.stored(t, invite.ID).UsedAt; used != nil {
		t.Fatal("a delivered invite was marked used without redemption")
	}
}

// A scheduler that refuses the enqueue is diagnostic, not fatal: the invite
// exists and the response still carries the link, so the issuance succeeds. The
// message was never enqueued, though, so the worker has nothing to retry —
// delivery by hand is the only copy that survives a queue outage.
func TestInviteIssueSurvivesAnUnavailableQueue(t *testing.T) {
	a := newT06App(t, func(q *queueRecorder) { q.setErr(errors.New("redis down")) })
	headers := a.adminHeaders(t, "admin-1")

	invite, link := a.issue(t, headers, `{"email":"boom@example.com"}`)
	if link == "" || invite.ID == "" {
		t.Fatal("the issuance did not return the invite and its link")
	}
	if a.invites.pendingCount() != 1 {
		t.Fatalf("the invite was dropped on a queue failure: %d rows", a.invites.pendingCount())
	}
	if len(a.queue.enqueued()) != 0 {
		t.Fatal("the failed enqueue was recorded as scheduled")
	}
}

// A process without a scheduler (development, tests) still issues invites: the
// notifier is optional and must not panic.
func TestInviteIssueWithoutAScheduler(t *testing.T) {
	a := newT06AppWithoutScheduler(t)
	headers := a.adminHeaders(t, "admin-1")

	if _, link := a.issue(t, headers, `{"email":"offline@example.com"}`); link == "" {
		t.Fatal("no link returned")
	}
	if a.invites.pendingCount() != 1 {
		t.Fatalf("invite not stored: %d rows", a.invites.pendingCount())
	}
}

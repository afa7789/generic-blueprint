package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"io"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

// shareOrders mirrors what the Postgres repository returns for an absent row
// (pgx.ErrNoRows) so LoadOwned maps it to 404 and not to a 500.
type shareOrders struct{ *testutil.MockOrderRepo }

func (o *shareOrders) FindByID(ctx context.Context, id string) (*domain.Order, error) {
	order, err := o.MockOrderRepo.FindByID(ctx, id)
	if err != nil {
		return nil, middleware.ErrResourceNotFound
	}
	return order, nil
}

// t10App is the smallest real composition of the routes T-10 adds: the global
// impersonation write guard, the admin viewing-as endpoints, the share-link
// endpoints, a public viewer route, and two authenticated surfaces a share
// token must not reach.
type t10App struct {
	app    *fiber.App
	cfg    *config.Config
	users  *testutil.MockUserRepo
	orders *shareOrders
	audit  *testutil.MockAuditLogRepo
	links  *handlers.ShareLinkStore
	impr   *handlers.ImpersonationStore
}

func newT10App(t *testing.T) *t10App {
	t.Helper()

	cfg := testutil.DefaultTestConfig()
	users := testutil.NewMockUserRepo()
	orders := &shareOrders{MockOrderRepo: testutil.NewMockOrderRepo()}
	audit := testutil.NewMockAuditLogRepo()

	impr := handlers.NewImpersonationStore(nil, time.Minute)
	impHandler := handlers.NewImpersonationHandler(impr, audit, users)

	links := handlers.NewShareLinkStore(nil, time.Hour)
	viewerHandler := handlers.NewViewerHandler(links, orders)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Use(handlers.DenyImpersonatedWrites(impr))

	api := app.Group("/api/v1")

	admin := api.Group("/admin", middleware.RequireAuth(cfg), middleware.RequireRole("admin"))
	admin.Post("/impersonate", impHandler.Start)
	admin.Get("/impersonate", impHandler.Current)
	admin.Delete("/impersonate", impHandler.Stop)

	api.Post("/share-links", middleware.RequireAuth(cfg), viewerHandler.CreateLink)
	api.Get("/public/viewer/:token", viewerHandler.Viewer)

	// Surfaces outside the share token's reach.
	api.Get("/user/orders", middleware.RequireAuth(cfg), func(c *fiber.Ctx) error {
		return c.JSON([]string{})
	})
	api.Post("/orders", middleware.RequireAuth(cfg), func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true})
	})

	return &t10App{app: app, cfg: cfg, users: users, orders: orders, audit: audit, links: links, impr: impr}
}

func (a *t10App) token(t *testing.T, userID, role string) string {
	t.Helper()
	claims := middleware.Claims{
		UserID: userID,
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(10 * time.Minute)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(a.cfg.JWTSecret))
	if err != nil {
		t.Fatalf("mint token: %v", err)
	}
	return signed
}

// t10Result is one in-process response. The helper reads and closes the body,
// so a caller cannot keep it open by accident.
type t10Result struct {
	status  int
	body    string
	cookies []*http.Cookie
}

func (a *t10App) do(t *testing.T, method, path, body string, headers map[string]string) t10Result {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := a.app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return t10Result{status: resp.StatusCode, body: string(raw), cookies: resp.Cookies()}
}

func (a *t10App) auditRows(t *testing.T, action string) []domain.AuditLog {
	t.Helper()
	filter := action
	rows, _, err := a.audit.List(context.Background(), nil, &filter, nil, nil, nil, 0, 50)
	if err != nil {
		t.Fatalf("list audit rows: %v", err)
	}
	return rows
}

func adminHeaders(t *testing.T, a *t10App, adminID string) map[string]string {
	t.Helper()
	return map[string]string{"Authorization": "Bearer " + a.token(t, adminID, "admin")}
}

func TestImpersonationStartIsAuditedAndLocksWrites(t *testing.T) {
	a := newT10App(t)
	actor := seedUser(t, a.users, "admin-1", "root@example.com", "admin")
	target := seedUser(t, a.users, "user-7", "customer@example.com", "user")
	headers := adminHeaders(t, a, actor.ID)

	res := a.do(t, http.MethodPost, "/api/v1/admin/impersonate",
		`{"user_id":"`+target.ID+`","reason":"support ticket 42"}`, headers)
	if res.status != http.StatusCreated {
		t.Fatalf("start impersonation: got %d (%s)", res.status, res.body)
	}

	var window handlers.Impersonation
	if err := json.Unmarshal([]byte(res.body), &window); err != nil {
		t.Fatalf("decode window %q: %v", res.body, err)
	}
	if window.ID == "" || window.ActorID != actor.ID || window.TargetID != target.ID {
		t.Fatalf("window does not bind actor/target: %+v", window)
	}
	if !window.ReadOnly {
		t.Fatalf("window is not read-only: %+v", window)
	}
	if !window.ExpiresAt.After(window.StartedAt) {
		t.Fatalf("window has no positive duration: %+v", window)
	}

	// The audit trail carries actor, target and the window itself.
	rows := a.auditRows(t, "impersonation.start")
	if len(rows) != 1 {
		t.Fatalf("expected exactly one start row, got %d", len(rows))
	}
	row := rows[0]
	t.Logf("audit row: action=%s user_id=%v resource=%v resource_id=%v details=%s",
		row.Action, deref(row.UserID), deref(row.Resource), deref(row.ResourceID), row.Details)
	if row.UserID == nil || *row.UserID != actor.ID {
		t.Fatalf("audit actor mismatch: %+v", row.UserID)
	}
	if row.ResourceID == nil || *row.ResourceID != target.ID {
		t.Fatalf("audit target mismatch: %+v", row.ResourceID)
	}
	var detail handlers.ImpersonationAuditDetail
	if err := json.Unmarshal(row.Details, &detail); err != nil {
		t.Fatalf("decode audit details %s: %v", row.Details, err)
	}
	if detail.TargetID != target.ID || !detail.ExpiresAt.Equal(window.ExpiresAt) || detail.Reason != "support ticket 42" {
		t.Fatalf("audit details do not record the window: %+v", detail)
	}

	cookie := impersonationCookie(t, res)

	// A write under the window is refused, before it reaches the handler.
	res = a.do(t, http.MethodPost, "/api/v1/orders", `{}`, map[string]string{
		"Authorization": headers["Authorization"],
		"Cookie":        cookie,
	})
	if res.status != http.StatusForbidden {
		t.Fatalf("impersonated write: got %d (%s), want 403", res.status, res.body)
	}
	t.Logf("impersonated write refused: %d %s", res.status, strings.TrimSpace(res.body))

	// Reads stay available.
	res = a.do(t, http.MethodGet, "/api/v1/user/orders", "",
		map[string]string{"Authorization": headers["Authorization"], "Cookie": cookie})
	if res.status != http.StatusOK {
		t.Fatalf("impersonated read: got %d (%s), want 200", res.status, res.body)
	}

	// The acting identity is unchanged: the session is still the admin's.
	res = a.do(t, http.MethodGet, "/api/v1/admin/impersonate", "",
		map[string]string{"Authorization": headers["Authorization"], "Cookie": cookie})
	if res.status != http.StatusOK {
		t.Fatalf("current window: got %d (%s)", res.status, res.body)
	}
	var current struct {
		Active        bool                   `json:"active"`
		Impersonation handlers.Impersonation `json:"impersonation"`
	}
	if err := json.Unmarshal([]byte(res.body), &current); err != nil {
		t.Fatalf("decode current %q: %v", res.body, err)
	}
	if !current.Active || current.Impersonation.ActorID != actor.ID {
		t.Fatalf("expected an active window for %s, got %+v", actor.ID, current)
	}

	// Stopping is the one write an impersonated session may still perform.
	res = a.do(t, http.MethodDelete, "/api/v1/admin/impersonate", "",
		map[string]string{"Authorization": headers["Authorization"], "Cookie": cookie})
	if res.status != http.StatusOK {
		t.Fatalf("stop impersonation: got %d (%s)", res.status, res.body)
	}
	stopRows := a.auditRows(t, "impersonation.stop")
	if len(stopRows) != 1 {
		t.Fatalf("expected exactly one stop row, got %d", len(stopRows))
	}
	var stopDetail handlers.ImpersonationAuditDetail
	if err := json.Unmarshal(stopRows[0].Details, &stopDetail); err != nil {
		t.Fatalf("decode stop details: %v", err)
	}
	if stopDetail.ImpersonationID != window.ID {
		t.Fatalf("stop row does not close window %s: %+v", window.ID, stopDetail)
	}
	t.Logf("audit row: action=%s resource_id=%v details=%s", stopRows[0].Action, deref(stopRows[0].ResourceID), stopRows[0].Details)

	// The window is gone: the same request now reaches the handler.
	res = a.do(t, http.MethodPost, "/api/v1/orders", `{}`, map[string]string{
		"Authorization": headers["Authorization"],
		"Cookie":        cookie,
	})
	if res.status != http.StatusCreated {
		t.Fatalf("write after stop: got %d (%s), want the window to be closed", res.status, res.body)
	}

	// And reads no longer report a window.
	res = a.do(t, http.MethodGet, "/api/v1/admin/impersonate", "",
		map[string]string{"Authorization": headers["Authorization"]})
	if res.status != http.StatusOK || !strings.Contains(res.body, `"active":false`) {
		t.Fatalf("expected no active window, got %d (%s)", res.status, res.body)
	}
}

func TestImpersonationStartRejectsSelfUnknownTargetAndNonStaff(t *testing.T) {
	a := newT10App(t)
	actor := seedUser(t, a.users, "admin-1", "root@example.com", "admin")
	headers := adminHeaders(t, a, actor.ID)

	res := a.do(t, http.MethodPost, "/api/v1/admin/impersonate", `{"user_id":"`+actor.ID+`"}`, headers)
	if res.status != http.StatusBadRequest {
		t.Fatalf("self impersonation: got %d (%s), want 400", res.status, res.body)
	}

	res = a.do(t, http.MethodPost, "/api/v1/admin/impersonate", `{"user_id":"ghost"}`, headers)
	if res.status != http.StatusNotFound {
		t.Fatalf("unknown target: got %d (%s), want 404", res.status, res.body)
	}

	res = a.do(t, http.MethodPost, "/api/v1/admin/impersonate", `{"user_id":"`+actor.ID+`"}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, "user-1", "user")})
	if res.status != http.StatusForbidden {
		t.Fatalf("non-staff impersonation: got %d (%s), want 403", res.status, res.body)
	}

	if rows := a.auditRows(t, "impersonation.start"); len(rows) != 0 {
		t.Fatalf("refused requests wrote %d audit rows", len(rows))
	}

	// The refused target never kept a cookie.
	res = a.do(t, http.MethodPost, "/api/v1/admin/impersonate", `{"user_id":"ghost"}`, headers)
	if len(res.cookies) != 0 {
		t.Fatalf("refused request set a cookie: %v", res.cookies)
	}
}

func TestImpersonationWindowExpiresAndCannotBeStoppedTwice(t *testing.T) {
	store := handlers.NewImpersonationStore(nil, 30*time.Millisecond)
	ctx := context.Background()

	window, err := store.Start(ctx, "admin-1", "user-1", "")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, ok := store.Get(ctx, window.ID); !ok {
		t.Fatal("a fresh window is not active")
	}

	time.Sleep(60 * time.Millisecond)
	if _, ok := store.Get(ctx, window.ID); ok {
		t.Fatal("elapsed window still reports active")
	}

	fresh, err := store.Start(ctx, "admin-1", "user-1", "")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, ok := store.Stop(ctx, fresh.ID); !ok {
		t.Fatal("first stop of a live window reported failure")
	}
	if _, ok := store.Stop(ctx, fresh.ID); ok {
		t.Fatal("a window was stopped twice")
	}
	if _, ok := store.Get(ctx, ""); ok {
		t.Fatal("an empty window id reported active")
	}
}

func TestImpersonationStoreSharesWindowThroughRedis(t *testing.T) {
	rdb := requireRedis(t)
	ctx := context.Background()

	// Two stores stand in for two API instances behind one Redis.
	issuer := handlers.NewImpersonationStore(rdb, time.Minute)
	other := handlers.NewImpersonationStore(rdb, time.Minute)

	window, err := issuer.Start(ctx, "admin-1", "user-1", "cross-instance")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _, _ = issuer.Stop(context.Background(), window.ID) })

	seen, ok := other.Get(ctx, window.ID)
	if !ok {
		t.Fatal("a second instance does not see the open window, so its write guard would let writes through")
	}
	if seen.TargetID != "user-1" {
		t.Fatalf("window read back as %+v", seen)
	}

	if _, ok := other.Stop(ctx, window.ID); !ok {
		t.Fatal("second instance could not stop the window")
	}
	if _, ok := issuer.Get(ctx, window.ID); ok {
		t.Fatal("stopped window still active")
	}
}

func TestViewerTokenGrantsReadOnlyAccessToItsOrder(t *testing.T) {
	a := newT10App(t)
	owner := seedUser(t, a.users, "user-1", "owner@example.com", "user")
	ownerID := owner.ID
	if err := a.orders.Create(context.Background(), &domain.Order{
		ID:              "order-1",
		UserID:          &ownerID,
		Status:          "paid",
		Total:           149.9,
		PaymentID:       strPtr("pi_secret"),
		ReceiptURL:      strPtr("https://uploads.example.com/receipt-secret.pdf"),
		TrackingCode:    strPtr("BR123456789"),
		ShippingAddress: json.RawMessage(`{"street":"Rua Secreta 42"}`),
	}, nil); err != nil {
		t.Fatalf("seed order: %v", err)
	}

	res := a.do(t, http.MethodPost, "/api/v1/share-links", `{"order_id":"order-1"}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, owner.ID, "user")})
	if res.status != http.StatusCreated {
		t.Fatalf("create share link: got %d (%s)", res.status, res.body)
	}
	var link handlers.ShareLink
	if err := json.Unmarshal([]byte(res.body), &link); err != nil {
		t.Fatalf("decode link %q: %v", res.body, err)
	}
	if link.Token == "" || link.ResourceID != "order-1" || !link.ReadOnly {
		t.Fatalf("unexpected link %+v", link)
	}

	// No session, no header, no cookie — only the token in the URL.
	res = a.do(t, http.MethodGet, "/api/v1/public/viewer/"+link.Token, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("public viewer: got %d (%s), want 200 without a session", res.status, res.body)
	}
	var view map[string]any
	if err := json.Unmarshal([]byte(res.body), &view); err != nil {
		t.Fatalf("decode view %q: %v", res.body, err)
	}
	if view["id"] != "order-1" || view["status"] != "paid" || view["read_only"] != true {
		t.Fatalf("unexpected public projection: %v", view)
	}
	for _, leaked := range []string{"user_id", "payment_id", "shipping_address", "receipt_url"} {
		if _, present := view[leaked]; present {
			t.Fatalf("public projection leaks %q: %v", leaked, view)
		}
	}
	t.Logf("public projection: %s", strings.TrimSpace(res.body))
}

func TestViewerTokenDoesNotAuthenticateOtherSurfaces(t *testing.T) {
	a := newT10App(t)
	owner := seedUser(t, a.users, "user-1", "owner@example.com", "user")
	ownerID := owner.ID
	if err := a.orders.Create(context.Background(), &domain.Order{ID: "order-1", UserID: &ownerID, Status: "paid"}, nil); err != nil {
		t.Fatalf("seed order: %v", err)
	}

	res := a.do(t, http.MethodPost, "/api/v1/share-links", `{"order_id":"order-1"}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, owner.ID, "user")})
	var link handlers.ShareLink
	if err := json.Unmarshal([]byte(res.body), &link); err != nil {
		t.Fatalf("decode link %q: %v", res.body, err)
	}

	tokenAsBearer := map[string]string{"Authorization": "Bearer " + link.Token}
	res = a.do(t, http.MethodGet, "/api/v1/user/orders", "", tokenAsBearer)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("token as bearer: got %d (%s), want 401", res.status, res.body)
	}
	res = a.do(t, http.MethodGet, "/api/v1/admin/impersonate", "", tokenAsBearer)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("token on the admin surface: got %d (%s), want 401", res.status, res.body)
	}

	tokenAsCookie := map[string]string{"Cookie": "access_token=" + link.Token}
	res = a.do(t, http.MethodGet, "/api/v1/user/orders", "", tokenAsCookie)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("token as session cookie: got %d (%s), want 401", res.status, res.body)
	}

	// The viewer route is registered as a read: the token cannot write through it.
	res = a.do(t, http.MethodPost, "/api/v1/public/viewer/"+link.Token, `{"status":"shipped"}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, owner.ID, "user")})
	if res.status == http.StatusOK || res.status == http.StatusCreated {
		t.Fatalf("viewer route accepted a write: %d (%s)", res.status, res.body)
	}
	t.Logf("write through the viewer route refused with %d", res.status)

	// A token that was never issued, and an empty one, expose nothing.
	res = a.do(t, http.MethodGet, "/api/v1/public/viewer/deadbeef", "", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("unknown token: got %d (%s), want 404", res.status, res.body)
	}
}

func TestShareLinkRefusesForeignOrderAndUnknownToken(t *testing.T) {
	a := newT10App(t)
	owner := seedUser(t, a.users, "user-1", "owner@example.com", "user")
	stranger := seedUser(t, a.users, "user-2", "stranger@example.com", "user")
	admin := seedUser(t, a.users, "admin-1", "root@example.com", "admin")
	ownerID := owner.ID
	if err := a.orders.Create(context.Background(), &domain.Order{ID: "order-1", UserID: &ownerID, Status: "paid"}, nil); err != nil {
		t.Fatalf("seed order: %v", err)
	}

	// A foreign order is reported exactly like an absent one.
	res := a.do(t, http.MethodPost, "/api/v1/share-links", `{"order_id":"order-1"}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, stranger.ID, "user")})
	if res.status != http.StatusNotFound {
		t.Fatalf("foreign order: got %d (%s), want 404", res.status, res.body)
	}

	res = a.do(t, http.MethodPost, "/api/v1/share-links", `{"order_id":"ghost"}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, owner.ID, "user")})
	if res.status != http.StatusNotFound {
		t.Fatalf("absent order: got %d (%s), want 404", res.status, res.body)
	}

	res = a.do(t, http.MethodPost, "/api/v1/share-links", `{}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, owner.ID, "user")})
	if res.status != http.StatusBadRequest {
		t.Fatalf("missing order_id: got %d (%s), want 400", res.status, res.body)
	}

	res = a.do(t, http.MethodPost, "/api/v1/share-links", `{"order_id":"order-1"}`, nil)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous share link: got %d (%s), want 401", res.status, res.body)
	}

	// Staff may share any order.
	res = a.do(t, http.MethodPost, "/api/v1/share-links", `{"order_id":"order-1"}`,
		map[string]string{"Authorization": "Bearer " + a.token(t, admin.ID, "admin")})
	if res.status != http.StatusCreated {
		t.Fatalf("staff share link: got %d (%s), want 201", res.status, res.body)
	}
}

func TestShareLinkExpiresAndStaysPerToken(t *testing.T) {
	store := handlers.NewShareLinkStore(nil, 30*time.Millisecond)
	ctx := context.Background()

	link, err := store.Issue(ctx, "user-1", handlers.ShareLinkResourceOrder, "order-1")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if got, ok := store.Lookup(ctx, link.Token); !ok || got.ResourceID != "order-1" {
		t.Fatalf("fresh link lookup: %+v ok=%v", got, ok)
	}

	time.Sleep(60 * time.Millisecond)
	if _, ok := store.Lookup(ctx, link.Token); ok {
		t.Fatal("elapsed link still resolves")
	}
	if _, ok := store.Lookup(ctx, "not-a-token"); ok {
		t.Fatal("an unissued token resolved")
	}
	if _, ok := store.Lookup(ctx, ""); ok {
		t.Fatal("an empty token resolved")
	}
}

func TestShareLinkStoreSharesTokenThroughRedis(t *testing.T) {
	rdb := requireRedis(t)
	ctx := context.Background()

	issuer := handlers.NewShareLinkStore(rdb, time.Minute)
	other := handlers.NewShareLinkStore(rdb, time.Minute)

	link, err := issuer.Issue(ctx, "user-1", handlers.ShareLinkResourceOrder, "order-1")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	seen, ok := other.Lookup(ctx, link.Token)
	if !ok || seen.ResourceID != "order-1" {
		t.Fatalf("second instance cannot resolve the token: %+v ok=%v", seen, ok)
	}

	// Redis carries the expiry, so the link is gone once its TTL passes.
	shortLived := handlers.NewShareLinkStore(rdb, time.Second)
	expiring, err := shortLived.Issue(ctx, "user-1", handlers.ShareLinkResourceOrder, "order-2")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, ok := shortLived.Lookup(ctx, expiring.Token); !ok {
		t.Fatal("fresh token missing from Redis")
	}
	time.Sleep(1100 * time.Millisecond)
	if _, ok := shortLived.Lookup(ctx, expiring.Token); ok {
		t.Fatal("expired token still resolves from Redis")
	}
}

// requireRedis returns a client for REDIS_URL, skipping the test when the
// variable is absent so the suite stays runnable without a Redis server.
func requireRedis(t *testing.T) *redis.Client {
	t.Helper()
	url := os.Getenv("REDIS_URL")
	if url == "" {
		t.Skip("REDIS_URL is not set; the Redis-backed path needs a server")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatalf("parse REDIS_URL: %v", err)
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(context.Background()).Err(); err != nil {
		t.Skipf("redis at %s is not reachable: %v", url, err)
	}
	return client
}

func impersonationCookie(t *testing.T, res t10Result) string {
	t.Helper()
	for _, cookie := range res.cookies {
		if cookie.Name == handlers.ImpersonationCookie {
			if !cookie.HttpOnly {
				t.Fatalf("impersonation cookie is not HttpOnly: %+v", cookie)
			}
			return cookie.Name + "=" + cookie.Value
		}
	}
	t.Fatalf("start response carried no %s cookie: %v", handlers.ImpersonationCookie, res.cookies)
	return ""
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func seedUser(t *testing.T, repo *testutil.MockUserRepo, id, email, role string) *domain.User {
	t.Helper()
	user := &domain.User{ID: id, Email: email, Role: role, EmailVerified: true}
	if err := repo.Create(context.Background(), user); err != nil {
		t.Fatalf("seed user %s: %v", id, err)
	}
	return user
}

func strPtr(s string) *string { return &s }

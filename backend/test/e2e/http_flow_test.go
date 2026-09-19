// Package e2e drives the composed Fiber app in-process through
// testutil.NewHarness. No Postgres, Redis, S3, Stripe or LLM provider is
// contacted: repositories and object storage are in-memory fakes, the rate
// limiter runs with a nil Redis client, and externally-backed routes fail
// closed (503) when their credentials are absent.
package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
)

// TestHarness_AuthAndProfileJourney exercises register → login → me → profile
// update entirely over HTTP against the fakes.
func TestHarness_AuthAndProfileJourney(t *testing.T) {
	h := testutil.NewHarness(t)

	// Register: bcrypt cost 4 from the test config keeps this fast.
	resp := h.Post("/api/v1/auth/register", map[string]any{
		"email":    "alice@example.com",
		"password": "secret123",
		"name":     "Alice",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: want 201, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	var registered struct {
		AccessToken string `json:"access_token"`
		User        struct {
			ID            string `json:"id"`
			Email         string `json:"email"`
			EmailVerified bool   `json:"email_verified"`
		} `json:"user"`
	}
	h.Decode(resp, &registered)
	_ = resp.Body.Close()
	if registered.AccessToken == "" {
		t.Fatal("register: missing access_token")
	}
	if registered.User.ID == "" {
		t.Fatal("register: missing user id")
	}
	if !registered.User.EmailVerified {
		t.Fatal("register: email should be auto-verified when no verification flag is set")
	}

	// Login returns a fresh token.
	resp = h.Post("/api/v1/auth/login", map[string]any{
		"email":    "alice@example.com",
		"password": "secret123",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login: want 200, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	var login struct {
		AccessToken string `json:"access_token"`
	}
	h.Decode(resp, &login)
	_ = resp.Body.Close()
	if login.AccessToken == "" {
		t.Fatal("login: missing access_token")
	}

	// A wrong password is rejected.
	resp = h.Post("/api/v1/auth/login", map[string]any{
		"email":    "alice@example.com",
		"password": "nope",
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login with wrong password: want 401, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Authenticated identity comes from the JWT, not from the request.
	resp = h.Get("/api/v1/auth/me", h.Auth(login.AccessToken))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("me: want 200, got %d", resp.StatusCode)
	}
	var me struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}
	h.Decode(resp, &me)
	_ = resp.Body.Close()
	if me.ID != registered.User.ID || me.Email != "alice@example.com" {
		t.Fatalf("me: unexpected identity %+v", me)
	}

	// Unauthenticated access is a hard 401.
	resp = h.Get("/api/v1/auth/me", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me without token: want 401, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Profile update round-trips through the UserProfile fake.
	resp = h.Put("/api/v1/user/profile", map[string]any{
		"name":  "Alice Cooper",
		"phone": "+55 11 99999-0000",
	}, h.Auth(login.AccessToken))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update profile: want 200, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	_ = resp.Body.Close()

	resp = h.Get("/api/v1/user/profile", h.Auth(login.AccessToken))
	var profile struct {
		Name  *string `json:"name"`
		Phone *string `json:"phone"`
	}
	h.Decode(resp, &profile)
	_ = resp.Body.Close()
	if profile.Name == nil || *profile.Name != "Alice Cooper" {
		t.Fatalf("profile name not persisted: %+v", profile.Name)
	}
	if profile.Phone == nil || *profile.Phone != "+55 11 99999-0000" {
		t.Fatalf("profile phone not persisted: %+v", profile.Phone)
	}
}

// TestHarness_StoreAdminJourney creates a product as an admin, then reads it
// back through the public storefront. It also proves the feature gate is live:
// flipping store_enabled off turns the public route into a 404.
func TestHarness_StoreAdminJourney(t *testing.T) {
	h := testutil.NewHarness(t)
	admin := h.Fakes.SeedAdmin("root@example.com")
	adminAuth := h.Auth(h.Token(admin.ID, "admin"))

	resp := h.Post("/api/v1/admin/products", map[string]any{
		"name":      "Starter Kit",
		"price":     49.9,
		"stock":     3,
		"is_active": true,
	}, adminAuth)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create product: want 201, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	var created domain.Product
	h.Decode(resp, &created)
	_ = resp.Body.Close()
	if created.ID == "" {
		t.Fatal("create product: mock did not assign an id")
	}

	// The storefront sees the product without authentication.
	resp = h.Get("/api/v1/products", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list products: want 200, got %d", resp.StatusCode)
	}
	var listing struct {
		Data  []domain.Product `json:"data"`
		Total int              `json:"total"`
	}
	h.Decode(resp, &listing)
	_ = resp.Body.Close()
	if listing.Total != 1 || len(listing.Data) != 1 || listing.Data[0].ID != created.ID {
		t.Fatalf("list products: unexpected payload %+v", listing)
	}

	// Non-admins cannot reach the admin surface.
	plain := h.Fakes.SeedUser("user-1", "user@example.com", "user")
	resp = h.Get("/api/v1/admin/products", h.Auth(h.Token(plain.ID, "user")))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("admin products as user: want 403, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Disabling the flag makes the public route disappear.
	if err := h.Fakes.Flags.Set(context.Background(), "store_enabled", false); err != nil {
		t.Fatalf("flip flag: %v", err)
	}
	resp = h.Get("/api/v1/products", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("list products with flag off: want 404, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

// TestHarness_JobFuncSeam registers a cron handler through the narrow
// handlers.JobFunc seam and triggers it over HTTP. The fake repository records
// the execution, proving the handler really ran.
func TestHarness_JobFuncSeam(t *testing.T) {
	ran := make(chan struct{})
	h := testutil.NewHarness(t, testutil.WithJob("test.echo", func(_ context.Context) (json.RawMessage, error) {
		close(ran)
		return json.RawMessage(`{"ok":true}`), nil
	}))
	adminAuth := h.Auth(h.Token(h.Fakes.SeedAdmin("root@example.com").ID, "admin"))

	// An unregistered handler is rejected before any job row is written.
	resp := h.Post("/api/v1/admin/jobs", map[string]any{
		"name": "bogus", "schedule": "*/5 * * * *", "handler": "test.missing",
	}, adminAuth)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("create job with unknown handler: want 400, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	_ = resp.Body.Close()

	resp = h.Post("/api/v1/admin/jobs", map[string]any{
		"name": "echo", "schedule": "*/5 * * * *", "handler": "test.echo",
	}, adminAuth)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create job: want 201, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	var created struct {
		Job struct {
			ID string `json:"id"`
		} `json:"job"`
	}
	h.Decode(resp, &created)
	_ = resp.Body.Close()
	if created.Job.ID == "" {
		t.Fatal("create job: missing job id")
	}

	resp = h.Post("/api/v1/admin/jobs/"+created.Job.ID+"/run", nil, adminAuth)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run job: want 200, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	_ = resp.Body.Close()

	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("run job: handler was never invoked")
	}

	// executeJob writes the execution row after the handler returns; poll for it.
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp = h.Get("/api/v1/admin/jobs/"+created.Job.ID+"/executions", adminAuth)
		var executions struct {
			Executions []domain.JobExecution `json:"executions"`
			Total      int                   `json:"total"`
		}
		h.Decode(resp, &executions)
		_ = resp.Body.Close()
		if executions.Total == 1 {
			if len(executions.Executions) != 1 {
				t.Fatalf("total is 1 but payload has %d rows", len(executions.Executions))
			}
			if executions.Executions[0].Status != "success" {
				t.Fatalf("execution status: want success, got %q", executions.Executions[0].Status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution was not recorded, last payload %+v", executions)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestHarness_ExternalBoundariesFailClosedWithoutCredentials pins the property
// that makes the suite infra-free: routes backed by unconfigured providers
// answer 503 instead of dialing out.
func TestHarness_ExternalBoundariesFailClosedWithoutCredentials(t *testing.T) {
	h := testutil.NewHarness(t)
	userAuth := h.Auth(h.Token(h.Fakes.SeedUser("user-1", "user@example.com", "user").ID, "user"))
	adminAuth := h.Auth(h.Token(h.Fakes.SeedAdmin("root@example.com").ID, "admin"))

	cases := []struct {
		name string
		exec func() *http.Response
	}{
		{"stripe payment", func() *http.Response {
			return h.Post("/api/v1/payments/stripe", map[string]any{"order_id": "does-not-matter"}, userAuth)
		}},
		{"openai blog draft", func() *http.Response {
			return h.Post("/api/v1/admin/blog/ai-generate", map[string]any{"prompt": "hello"}, adminAuth)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := tc.exec()
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("want 503 without credentials, got %d", resp.StatusCode)
			}
		})
	}
}

// TestHarness_UnknownRouteIsExplicitNotFound guards the harness itself: an
// unmounted path must not render an empty success from a catch-all.
func TestHarness_UnknownRouteIsExplicitNotFound(t *testing.T) {
	h := testutil.NewHarness(t)
	resp := h.Get("/api/v1/does-not-exist", nil)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown route: want 404, got %d", resp.StatusCode)
	}
}

// TestHarness_StripePaymentJourney exercises the payment route end to end with
// the stripe-go client pointed at an in-process backend, proving the external
// boundary is faked rather than merely skipped.
func TestHarness_StripePaymentJourney(t *testing.T) {
	stripemock := testutil.NewMockStripeBackend(t)
	h := testutil.NewHarness(t, testutil.WithStripeMock("sk_test", "pk_test"))
	user := h.Fakes.SeedUser("user-1", "buyer@example.com", "user")
	auth := h.Auth(h.Token(user.ID, "user"))

	if err := h.Fakes.Products.Create(context.Background(), &domain.Product{
		Name:     "Starter Kit",
		Price:    120.50,
		Stock:    2,
		IsActive: true,
	}); err != nil {
		t.Fatalf("seed product: %v", err)
	}
	products, _, err := h.Fakes.Products.List(context.Background(), nil, true, 0, 10)
	if err != nil || len(products) == 0 {
		t.Fatalf("seed product not found: %v", err)
	}

	resp := h.Post("/api/v1/orders", map[string]any{
		"items":            []map[string]any{{"product_id": products[0].ID, "quantity": 1}},
		"shipping_address": map[string]any{"city": "Rio de Janeiro"},
	}, auth)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create order: want 201, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	var order domain.Order
	h.Decode(resp, &order)
	_ = resp.Body.Close()
	if order.ID == "" {
		t.Fatal("create order: mock did not assign an id")
	}

	resp = h.Post("/api/v1/payments/stripe", map[string]any{"order_id": order.ID}, auth)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stripe payment: want 200, got %d (%v)", resp.StatusCode, h.JSONBody(resp))
	}
	var payment struct {
		ClientSecret   string `json:"client_secret"`
		PublishableKey string `json:"publishable_key"`
	}
	h.Decode(resp, &payment)
	_ = resp.Body.Close()
	if payment.ClientSecret != "pi_test_1_secret" {
		t.Fatalf("stripe payment: unexpected client_secret %q", payment.ClientSecret)
	}
	if payment.PublishableKey != "pk_test" {
		t.Fatalf("stripe payment: unexpected publishable_key %q", payment.PublishableKey)
	}

	customerForm, ok := stripemock.LastPosts("/v1/customers")
	if !ok {
		t.Fatal("stripe mock: customer was never created")
	}
	if !strings.Contains(customerForm.Get("email"), "buyer@example.com") {
		t.Fatalf("stripe mock: unexpected customer email %q", customerForm.Get("email"))
	}
	intentForm, ok := stripemock.LastPosts("/v1/payment_intents")
	if !ok {
		t.Fatal("stripe mock: payment intent was never created")
	}
	if intentForm.Get("amount") != "12050" || intentForm.Get("currency") != "brl" {
		t.Fatalf("stripe mock: unexpected intent form %v", intentForm)
	}
}

// Compile-time check that the harness wires a *handlers.JobRegistry, the
// narrow function seam used by the cron worker.
var _ = func(h *testutil.Harness) *handlers.JobRegistry { return h.JobRegistry }

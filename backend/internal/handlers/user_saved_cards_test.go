package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/gofiber/fiber/v2"
	stripe "github.com/stripe/stripe-go/v82"
)

// savedCardStripeMock is the minimum Stripe REST surface DeleteSavedCard
// touches: retrieve a payment method (whose body carries the owning customer)
// and detach it. Every detach is recorded so a test can prove a refused
// request never reached Stripe's mutating endpoint.
type savedCardStripeMock struct {
	mu       sync.Mutex
	owners   map[string]string // payment-method id -> owning customer id
	detached []string
	server   *httptest.Server
}

func newSavedCardStripeMock(t *testing.T, owners map[string]string) *savedCardStripeMock {
	t.Helper()
	m := &savedCardStripeMock{owners: owners}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/v1/payment_methods/")
		switch {
		case r.Method == http.MethodGet:
			m.mu.Lock()
			customer, ok := m.owners[path]
			m.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such payment_method"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       path,
				"object":   "payment_method",
				"customer": customer,
			})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/detach"):
			id := strings.TrimSuffix(path, "/detach")
			m.mu.Lock()
			m.detached = append(m.detached, id)
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "object": "payment_method"})
		default:
			http.Error(w, "stripe mock: unexpected "+r.Method+" "+r.URL.Path, http.StatusNotImplemented)
		}
	}))

	origAPI := stripe.GetBackend(stripe.APIBackend)
	origKey := stripe.Key
	origLogger := stripe.DefaultLeveledLogger
	// The unowned-method probes below intentionally get a 404 out of Stripe;
	// keep stripe-go's error log from drowning the test output.
	stripe.DefaultLeveledLogger = &stripe.LeveledLogger{Level: stripe.LevelNull}
	url := m.server.URL
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{URL: &url}))
	stripe.Key = "sk_test"
	t.Cleanup(func() {
		stripe.SetBackend(stripe.APIBackend, origAPI)
		stripe.Key = origKey
		stripe.DefaultLeveledLogger = origLogger
		m.server.Close()
	})
	return m
}

func (m *savedCardStripeMock) detachedIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.detached...)
}

type savedCardsEnv struct {
	app  *fiber.App
	mock *savedCardStripeMock
}

// setupSavedCardsApp wires DeleteSavedCard behind a header-driven stand-in for
// RequireAuth: users A and B each own a Stripe customer, user C has never saved
// a card.
func setupSavedCardsApp(t *testing.T, owners map[string]string) *savedCardsEnv {
	t.Helper()
	mock := newSavedCardStripeMock(t, owners)

	users := testutil.NewMockUserRepo()
	ctx := context.Background()
	for _, u := range []struct{ id, customer string }{
		{id: "user-a", customer: "cus_a"},
		{id: "user-b", customer: "cus_b"},
		{id: "user-c"},
	} {
		if err := users.Create(ctx, &domain.User{ID: u.id, Email: u.id + "@example.com"}); err != nil {
			t.Fatal(err)
		}
		if u.customer != "" {
			if err := users.UpdateStripeCustomerID(ctx, u.id, u.customer); err != nil {
				t.Fatal(err)
			}
		}
	}

	h := handlers.NewUserHandler(users, testutil.NewMockUserProfileRepo(), nil,
		config.NewStore(&config.Config{StripeKey: "sk_test"}))

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("user_id", c.Get("X-User-Id"))
		return c.Next()
	})
	app.Delete("/user/saved-cards/:id", h.DeleteSavedCard)

	return &savedCardsEnv{app: app, mock: mock}
}

func deleteSavedCard(t *testing.T, env *savedCardsEnv, asUser, pmID string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, "/user/saved-cards/"+pmID, nil)
	req.Header.Set("X-User-Id", asUser)
	resp, err := env.app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

// Stripe's Detach only requires a method to be attached to some customer on the
// account, so a caller who learns another user's pm_ id must not be able to
// detach that card: the request is refused and never reaches the detach call.
func TestDeleteSavedCard_ForbidsOtherUsersMethod(t *testing.T) {
	env := setupSavedCardsApp(t, map[string]string{"pm_a": "cus_a"})

	status, body := deleteSavedCard(t, env, "user-b", "pm_a")

	if status != fiber.StatusNotFound {
		t.Fatalf("user B detaching user A's card = %d (%v), want 404", status, body)
	}
	if got, _ := body["error"].(string); got != "not found" {
		t.Fatalf("body = %v, want the not-found shape", body)
	}
	if got := env.mock.detachedIDs(); len(got) != 0 {
		t.Fatalf("detached %v, want none — user B detached user A's card", got)
	}
}

// A method owned by somebody else and a method Stripe does not know must be
// indistinguishable, or the response becomes an oracle for other users' ids.
func TestDeleteSavedCard_ForeignMethodLooksLikeUnknownMethod(t *testing.T) {
	env := setupSavedCardsApp(t, map[string]string{"pm_a": "cus_a"})

	foreignStatus, foreignBody := deleteSavedCard(t, env, "user-b", "pm_a")
	unknownStatus, unknownBody := deleteSavedCard(t, env, "user-b", "pm_missing")

	if foreignStatus != fiber.StatusNotFound || unknownStatus != fiber.StatusNotFound {
		t.Fatalf("foreign = %d (%v), unknown = %d (%v), want both 404",
			foreignStatus, foreignBody, unknownStatus, unknownBody)
	}
	if foreignBody["error"] != unknownBody["error"] {
		t.Fatalf("foreign body %v differs from unknown body %v", foreignBody, unknownBody)
	}
}

// A caller who has never saved a card owns no customer, so no method id can
// resolve for them — and the check must not create a customer as a side effect.
func TestDeleteSavedCard_NoStripeCustomerIsNotFound(t *testing.T) {
	env := setupSavedCardsApp(t, map[string]string{"pm_a": "cus_a"})

	status, body := deleteSavedCard(t, env, "user-c", "pm_a")

	if status != fiber.StatusNotFound {
		t.Fatalf("caller with no Stripe customer = %d (%v), want 404", status, body)
	}
	if got := env.mock.detachedIDs(); len(got) != 0 {
		t.Fatalf("detached %v, want none", got)
	}
}

// The ownership check must not block the legitimate caller.
func TestDeleteSavedCard_OwnerDetaches(t *testing.T) {
	env := setupSavedCardsApp(t, map[string]string{"pm_a": "cus_a"})

	status, body := deleteSavedCard(t, env, "user-a", "pm_a")

	if status != fiber.StatusOK {
		t.Fatalf("owner detaching own card = %d (%v), want 200", status, body)
	}
	if body["success"] != true {
		t.Fatalf("body = %v, want success true", body)
	}
	if got := env.mock.detachedIDs(); len(got) != 1 || got[0] != "pm_a" {
		t.Fatalf("detached %v, want [pm_a]", got)
	}
}

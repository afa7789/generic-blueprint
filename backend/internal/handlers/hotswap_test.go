package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	stripe "github.com/stripe/stripe-go/v82"
	"github.com/stripe/stripe-go/v82/webhook"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
)

// signedWebhook is the body and the Stripe-Signature header of one delivery
// signed with secret, exactly as Stripe would send it.
func signedWebhook(t *testing.T, payload []byte, secret string) ([]byte, string) {
	t.Helper()
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: secret})
	return signed.Payload, signed.Header
}

// deliverWebhook posts one delivery to the handler and reports the status.
func deliverWebhook(t *testing.T, app *fiber.App, payload []byte, signature string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/payments/stripe/webhook", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Stripe-Signature", signature)
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatalf("deliver webhook: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

// postPanelImport writes body through the panel's real import endpoint — the
// operator's write path — and returns the decoded result.
func postPanelImport(t *testing.T, app *fiber.App, body string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/panel/import", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "text/plain")
	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatalf("panel import: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("panel import = %d, want 200", resp.StatusCode)
	}
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode panel import: %v", err)
	}
	return result
}

// TestHotSwap_PanelEditChangesWebhookBehaviourWithoutRestart is the
// end-to-end proof: the operator edits STRIPE_WEBHOOK_SECRET through the panel
// and the very next delivery to the payment handler is validated with the new
// secret — same process, no restart. The same store the panel writes is the one
// the handler snapshots, which is the wiring cmd/server/main.go performs.
func TestHotSwap_PanelEditChangesWebhookBehaviourWithoutRestart(t *testing.T) {
	panel := handlers.NewEnvConfigHandler(nil, nil, &config.Config{StripeWebhookSecret: "whsec_boot"})
	payments := handlers.NewPaymentHandler(nil, nil, nil, panel.ConfigStore(), nil)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Post("/payments/stripe/webhook", payments.StripeWebhook)
	app.Post("/panel/import", panel.ImportEnv)

	payload := []byte(`{"id":"evt_1","object":"event","type":"customer.created","api_version":"` + stripe.APIVersion + `"}`)
	bootBody, bootSignature := signedWebhook(t, payload, "whsec_boot")
	newBody, newSignature := signedWebhook(t, payload, "whsec_new")

	if got := deliverWebhook(t, app, bootBody, bootSignature); got != fiber.StatusOK {
		t.Fatalf("before the edit: delivery signed with the boot secret = %d, want 200", got)
	}
	if got := deliverWebhook(t, app, newBody, newSignature); got != fiber.StatusBadRequest {
		t.Fatalf("before the edit: delivery signed with the new secret = %d, want 400", got)
	}

	result := postPanelImport(t, app, "STRIPE_WEBHOOK_SECRET=whsec_new\n")
	if got := result["updated"]; got != float64(1) {
		t.Fatalf("panel import updated = %v, want 1 (%v)", got, result)
	}

	if got := deliverWebhook(t, app, newBody, newSignature); got != fiber.StatusOK {
		t.Fatalf("after the edit: delivery signed with the new secret = %d, want 200 without a restart", got)
	}
	if got := deliverWebhook(t, app, bootBody, bootSignature); got != fiber.StatusBadRequest {
		t.Fatalf("after the edit: delivery signed with the retired secret = %d, want 400", got)
	}
}

// TestHotSwap_PanelEditOpensTheStripeGateWithoutRestart is the second wired
// consumer: user.go reads the live snapshot for its Stripe-key gate, so setting
// STRIPE_KEY in the panel flips an existing endpoint from 503 to served.
func TestHotSwap_PanelEditOpensTheStripeGateWithoutRestart(t *testing.T) {
	panel := handlers.NewEnvConfigHandler(nil, nil, &config.Config{})
	users := testutil.NewMockUserRepo()
	userID := "user-1"
	if err := users.Create(context.Background(), &domain.User{ID: userID, Email: "u@example.com"}); err != nil {
		t.Fatal(err)
	}
	userHandler := handlers.NewUserHandler(users, testutil.NewMockUserProfileRepo(), nil, panel.ConfigStore())

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Get("/user/saved-cards", func(c *fiber.Ctx) error {
		c.Locals("user_id", userID)
		return userHandler.ListSavedCards(c)
	})
	app.Post("/panel/import", panel.ImportEnv)

	savedCards := func() int {
		t.Helper()
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/user/saved-cards", nil), testTimeout)
		if err != nil {
			t.Fatalf("saved cards: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	if got := savedCards(); got != fiber.StatusServiceUnavailable {
		t.Fatalf("before the edit: saved cards = %d, want 503 without STRIPE_KEY", got)
	}

	postPanelImport(t, app, "STRIPE_KEY=sk_panel\n")

	if got := savedCards(); got != fiber.StatusOK {
		t.Fatalf("after the edit: saved cards = %d, want 200 — the handler never saw the new key", got)
	}
}

// gatedOrders parks the order lookup so a test can swap the live configuration
// while the request that already read it is still in flight.
type gatedOrders struct {
	*testutil.MockOrderRepo
	reached chan struct{}
	release chan struct{}
}

func (g *gatedOrders) FindByID(ctx context.Context, id string) (*domain.Order, error) {
	select {
	case g.reached <- struct{}{}:
	default:
	}
	<-g.release
	return g.MockOrderRepo.FindByID(ctx, id)
}

// installIntentBackend points stripe-go at an in-process payment-intent
// endpoint so the success path of CreateStripePayment needs no network.
func installIntentBackend(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/payment_intents" {
			http.Error(w, "unexpected "+r.URL.Path, http.StatusNotImplemented)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"pi_hot","object":"payment_intent","client_secret":"pi_hot_secret","status":"requires_payment_method"}`))
	}))
	originBackend := stripe.GetBackend(stripe.APIBackend)
	origKey := stripe.Key
	url := srv.URL
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{URL: &url}))
	stripe.Key = "sk_boot"
	t.Cleanup(func() {
		stripe.SetBackend(stripe.APIBackend, originBackend)
		stripe.Key = origKey
		srv.Close()
	})
}

// TestHotSwap_InFlightRequestKeepsOneSnapshot proves the consistency half of
// the contract: a request parked mid-flight when the panel swaps both Stripe
// fields answers with the pair it started with, and the next request sees the
// new pair. An implementation that read the store per field would answer with
// the new publishable key (or trip on the emptied key) instead.
func TestHotSwap_InFlightRequestKeepsOneSnapshot(t *testing.T) {
	installIntentBackend(t)

	panel := handlers.NewEnvConfigHandler(nil, nil, &config.Config{
		StripeKey:            "sk_boot",
		StripePublishableKey: "pk_boot",
		FrontendURL:          "http://boot.example",
	})
	orders := &gatedOrders{
		MockOrderRepo: testutil.NewMockOrderRepo(),
		reached:       make(chan struct{}, 1),
		release:       make(chan struct{}),
	}
	users := testutil.NewMockUserRepo()
	userID := "user-1"
	owner := userID
	customerID := "cus_boot"
	if err := users.Create(context.Background(), &domain.User{
		ID: userID, Email: "u@example.com", StripeCustomerID: &customerID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := orders.Create(context.Background(), &domain.Order{
		ID: "order-1", UserID: &owner, Status: "pending", Total: 10,
	}, nil); err != nil {
		t.Fatal(err)
	}

	payments := handlers.NewPaymentHandler(orders, users, nil, panel.ConfigStore(), nil)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	app.Post("/payments/stripe", func(c *fiber.Ctx) error {
		c.Locals("user_id", userID)
		return payments.CreateStripePayment(c)
	})
	app.Post("/panel/import", panel.ImportEnv)

	type outcome struct {
		status int
		body   map[string]any
	}
	inflight := make(chan outcome, 1)
	go func() {
		status, body := doPostJSON(t, app, map[string]any{"order_id": "order-1"})
		inflight <- outcome{status, body}
	}()

	select {
	case <-orders.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight request never reached the order lookup")
	}

	postPanelImport(t, app, "STRIPE_PUBLISHABLE_KEY=pk_new\nSTRIPE_KEY=\n")
	live := panel.ConfigStore().Snapshot()
	if live.StripePublishableKey != "pk_new" || live.StripeKey != "" {
		t.Fatalf("the swap did not publish: StripePublishableKey=%q StripeKey=%q", live.StripePublishableKey, live.StripeKey)
	}

	close(orders.release)
	got := <-inflight

	if got.status != fiber.StatusOK {
		t.Fatalf("in-flight request = %d (%v), want 200 from the snapshot it started with", got.status, got.body)
	}
	if key, _ := got.body["publishable_key"].(string); key != "pk_boot" {
		t.Fatalf("in-flight request answered publishable_key %q, want pk_boot: the new snapshot leaked into a request that started before the swap", key)
	}

	// The next request sees the whole swap: the emptied key closes the gate.
	status, body := doPostJSON(t, app, map[string]any{"order_id": "order-1"})
	if status != fiber.StatusServiceUnavailable {
		t.Fatalf("the next request = %d (%v), want 503 from the new snapshot", status, body)
	}
}

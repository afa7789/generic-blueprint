package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v2"
	stripe "github.com/stripe/stripe-go/v82"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
)

// stripeMock spins up an httptest server that mimics the minimum Stripe
// REST surface used by the payment handler (customer create + payment
// intent create). It records the form values posted to each endpoint so
// tests can assert what the handler sent.
type stripeMock struct {
	mu               sync.Mutex
	server           *httptest.Server
	createdCustomers []url.Values
	createdPIs       []url.Values
}

func newStripeMock(t *testing.T) *stripeMock {
	t.Helper()
	m := &stripeMock{}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		m.mu.Lock()
		defer m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/customers":
			m.createdCustomers = append(m.createdCustomers, r.PostForm)
			_, _ = w.Write([]byte(`{"id":"cus_test_123","object":"customer","email":"u@example.com"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/payment_intents":
			m.createdPIs = append(m.createdPIs, r.PostForm)
			_, _ = w.Write([]byte(`{"id":"pi_test_abc","object":"payment_intent","client_secret":"pi_test_abc_secret_xyz","status":"requires_payment_method"}`))
		default:
			http.Error(w, "stripe mock: unexpected "+r.Method+" "+r.URL.Path, http.StatusNotImplemented)
		}
	}))

	origAPI := stripe.GetBackend(stripe.APIBackend)
	url := m.server.URL
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{URL: &url}))
	t.Cleanup(func() {
		stripe.SetBackend(stripe.APIBackend, origAPI)
		m.server.Close()
	})
	return m
}

type paymentTestEnv struct {
	app     *fiber.App
	orders  *testutil.MockOrderRepo
	users   *testutil.MockUserRepo
	cfg     *config.Config
	userID  string
	orderID string
	mock    *stripeMock
}

func setupPaymentApp(t *testing.T, stripeKey, publishableKey string) *paymentTestEnv {
	t.Helper()
	return setupPaymentAppWithSecret(t, stripeKey, publishableKey, "")
}

func setupPaymentAppWithSecret(t *testing.T, stripeKey, publishableKey, webhookSecret string) *paymentTestEnv {
	t.Helper()
	mock := newStripeMock(t)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	orders := testutil.NewMockOrderRepo()
	users := testutil.NewMockUserRepo()
	cfg := &config.Config{
		StripeKey:            stripeKey,
		StripePublishableKey: publishableKey,
		StripeWebhookSecret:  webhookSecret,
		FrontendURL:          "http://localhost:5173",
	}

	// Set the global stripe.Key so the stripe-go client can authenticate
	// against the mock backend.
	origKey := stripe.Key
	stripe.Key = stripeKey
	t.Cleanup(func() { stripe.Key = origKey })

	userID := "user-1"
	_ = users.Create(t.Context(), &domain.User{ID: userID, Email: "u@example.com", Role: "user"})

	orderID := "order-1"
	userIDPtr := userID
	_ = orders.Create(t.Context(), &domain.Order{
		ID:     orderID,
		UserID: &userIDPtr,
		Status: "pending",
		Total:  120.50,
	}, nil)

	pixCfg := testutil.NewMockPixConfigRepo()
	if err := pixCfg.Update(t.Context(), &domain.PixConfig{
		PixKey:      "chave@pix.test",
		Beneficiary: "Blueprint",
		City:        "SAO PAULO",
	}); err != nil {
		t.Fatal(err)
	}

	h := handlers.NewPaymentHandler(orders, users, pixCfg, config.NewStore(cfg), nil)

	app.Post("/payments/stripe", func(c *fiber.Ctx) error {
		c.Locals("user_id", userID)
		return h.CreateStripePayment(c)
	})
	app.Post("/payments/stripe/webhook", h.StripeWebhook)
	app.Post("/payments/pix", func(c *fiber.Ctx) error {
		c.Locals("user_id", userID)
		return h.CreatePixPayment(c)
	})
	app.Post("/payments/pix/:order_id/receipt", func(c *fiber.Ctx) error {
		c.Locals("user_id", userID)
		return h.UploadPixReceipt(c)
	})

	return &paymentTestEnv{
		app:     app,
		orders:  orders,
		users:   users,
		cfg:     cfg,
		userID:  userID,
		orderID: orderID,
		mock:    mock,
	}
}

func doPostJSON(t *testing.T, app *fiber.App, body any) (int, map[string]any) {
	t.Helper()
	return doPostJSONPath(t, app, "/payments/stripe", body)
}

func doPostJSONPath(t *testing.T, app *fiber.App, path string, body any) (int, map[string]any) {
	t.Helper()
	buf, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(buf))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var parsed map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	return resp.StatusCode, parsed
}

func TestCreateStripePayment_StripeNotConfigured(t *testing.T) {
	env := setupPaymentApp(t, "", "")
	statusCode, body := doPostJSON(t, env.app, map[string]any{"order_id": env.orderID})
	if statusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d (%v)", statusCode, body)
	}
	if got, _ := body["error"].(string); got != "stripe not configured" {
		t.Fatalf("unexpected error: %v", body)
	}
}

func TestCreateStripePayment_PublishableKeyMissing(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "")
	statusCode, _ := doPostJSON(t, env.app, map[string]any{"order_id": env.orderID})
	if statusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("expected 503 when publishable key missing, got %d", statusCode)
	}
}

func TestCreateStripePayment_MissingOrderID(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	statusCode, _ := doPostJSON(t, env.app, map[string]any{})
	if statusCode != fiber.StatusBadRequest {
		t.Fatalf("expected 400, got %d", statusCode)
	}
}

func TestCreateStripePayment_OrderNotFound(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	statusCode, _ := doPostJSON(t, env.app, map[string]any{"order_id": "missing"})
	if statusCode != fiber.StatusNotFound {
		t.Fatalf("expected 404, got %d", statusCode)
	}
}

func TestCreateStripePayment_OrderNotPending(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	_ = env.orders.UpdateStatus(t.Context(), env.orderID, "paid")
	statusCode, _ := doPostJSON(t, env.app, map[string]any{"order_id": env.orderID})
	if statusCode != fiber.StatusBadRequest {
		t.Fatalf("expected 400, got %d", statusCode)
	}
}

func TestCreateStripePayment_HappyPath_CreatesCustomerAndIntent(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test_live")

	statusCode, body := doPostJSON(t, env.app, map[string]any{"order_id": env.orderID})
	if statusCode != fiber.StatusOK {
		t.Fatalf("expected 200, got %d (%v)", statusCode, body)
	}

	if cs, _ := body["client_secret"].(string); !strings.HasPrefix(cs, "pi_test_abc_secret") {
		t.Fatalf("missing client_secret: %v", body)
	}
	if pk, _ := body["publishable_key"].(string); pk != "pk_test_live" {
		t.Fatalf("publishable_key not echoed: %v", body)
	}

	// customer was created
	if len(env.mock.createdCustomers) != 1 {
		t.Fatalf("expected 1 customer created, got %d", len(env.mock.createdCustomers))
	}
	// payment intent posted with required fields
	if len(env.mock.createdPIs) != 1 {
		t.Fatalf("expected 1 PI created, got %d", len(env.mock.createdPIs))
	}
	form := env.mock.createdPIs[0]
	if form.Get("amount") != "12050" {
		t.Fatalf("expected amount 12050 (cents), got %q", form.Get("amount"))
	}
	if form.Get("currency") != "brl" {
		t.Fatalf("expected currency brl, got %q", form.Get("currency"))
	}
	if form.Get("customer") != "cus_test_123" {
		t.Fatalf("expected customer cus_test_123, got %q", form.Get("customer"))
	}
	if form.Get("automatic_payment_methods[enabled]") != "true" {
		t.Fatalf("automatic_payment_methods not enabled: %v", form)
	}

	// user record was updated with the new stripe customer id
	u, _ := env.users.FindByID(t.Context(), env.userID)
	if u.StripeCustomerID == nil || *u.StripeCustomerID != "cus_test_123" {
		t.Fatalf("user customer id not persisted: %+v", u.StripeCustomerID)
	}
}

func TestCreateStripePayment_SaveCard_SetsFutureUsage(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	statusCode, _ := doPostJSON(t, env.app, map[string]any{
		"order_id":  env.orderID,
		"save_card": true,
	})
	if statusCode != fiber.StatusOK {
		t.Fatalf("expected 200, got %d", statusCode)
	}
	form := env.mock.createdPIs[0]
	if form.Get("setup_future_usage") != "off_session" {
		t.Fatalf("expected setup_future_usage=off_session, got %q", form.Get("setup_future_usage"))
	}
}

func TestCreateStripePayment_SavedPaymentMethod_ConfirmsImmediately(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	statusCode, _ := doPostJSON(t, env.app, map[string]any{
		"order_id":          env.orderID,
		"payment_method_id": "pm_card_visa",
	})
	if statusCode != fiber.StatusOK {
		t.Fatalf("expected 200, got %d", statusCode)
	}
	form := env.mock.createdPIs[0]
	if form.Get("payment_method") != "pm_card_visa" {
		t.Fatalf("payment_method not forwarded: %v", form)
	}
	if form.Get("confirm") != "true" {
		t.Fatalf("expected confirm=true, got %q", form.Get("confirm"))
	}
	if !strings.Contains(form.Get("return_url"), env.orderID) {
		t.Fatalf("return_url missing order id: %q", form.Get("return_url"))
	}
}

func TestCreateStripePayment_ForbidsOtherUserOrder(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	// create order owned by a different user
	other := "user-2"
	otherPtr := other
	_ = env.orders.Create(t.Context(), &domain.Order{ID: "order-2", UserID: &otherPtr, Status: "pending", Total: 10}, nil)

	statusCode, _ := doPostJSON(t, env.app, map[string]any{"order_id": "order-2"})
	if statusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403, got %d", statusCode)
	}
}

func TestCreateStripePayment_ForbidsNilOwnerOrder(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	// order with no owner (nil user_id) must not be accessible by any user
	_ = env.orders.Create(t.Context(), &domain.Order{ID: "order-nil", UserID: nil, Status: "pending", Total: 10}, nil)

	statusCode, _ := doPostJSON(t, env.app, map[string]any{"order_id": "order-nil"})
	if statusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403 for nil-owner order, got %d", statusCode)
	}
}

// The PIX path takes an order id from the body exactly like the Stripe path, so
// it must enforce the same ownership boundary: another user's order is refused.
func TestCreatePixPayment_ForbidsOtherUserOrder(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	other := "user-2"
	otherPtr := other
	_ = env.orders.Create(t.Context(), &domain.Order{ID: "order-2", UserID: &otherPtr, Status: "pending", Total: 10}, nil)

	statusCode, _ := doPostJSONPath(t, env.app, "/payments/pix", map[string]any{"order_id": "order-2"})
	if statusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403 for another user's order, got %d", statusCode)
	}
}

// An order with no owner is payable by no one, on the PIX path as on Stripe's.
func TestCreatePixPayment_ForbidsNilOwnerOrder(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	_ = env.orders.Create(t.Context(), &domain.Order{ID: "order-nil", UserID: nil, Status: "pending", Total: 10}, nil)

	statusCode, _ := doPostJSONPath(t, env.app, "/payments/pix", map[string]any{"order_id": "order-nil"})
	if statusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403 for nil-owner order, got %d", statusCode)
	}
}

// The owner still gets a charge: the ownership check must not block the
// legitimate caller.
func TestCreatePixPayment_AllowsOwner(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")

	statusCode, body := doPostJSONPath(t, env.app, "/payments/pix", map[string]any{"order_id": env.orderID})
	if statusCode != fiber.StatusOK {
		t.Fatalf("expected 200, got %d (%v)", statusCode, body)
	}
	if brcode, _ := body["brcode"].(string); brcode == "" {
		t.Fatalf("expected a PIX brcode in the response: %v", body)
	}

	order, err := env.orders.FindByID(t.Context(), env.orderID)
	if err != nil {
		t.Fatal(err)
	}
	if order.PaymentMethod == nil || *order.PaymentMethod != "pix_manual" {
		t.Fatalf("the owner's order was not marked for PIX payment: %+v", order.PaymentMethod)
	}
}

// UploadPixReceipt identifies the order by path parameter, but the ownership
// rule is the shared one: orders.user_id is nullable (004_create_store.up.sql,
// ON DELETE SET NULL), so a nil owner is an orphaned/system order that no
// caller may upload a receipt for — refused exactly as CreatePixPayment
// refuses it.
func TestUploadPixReceipt_ForbidsNilOwnerOrder(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	pixMethod := "pix_manual"
	_ = env.orders.Create(t.Context(), &domain.Order{
		ID:            "order-nil",
		UserID:        nil,
		Status:        "pending",
		Total:         10,
		PaymentMethod: &pixMethod,
	}, nil)

	statusCode, body := doPostJSONPath(t, env.app, "/payments/pix/order-nil/receipt", nil)
	if statusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403 for nil-owner order, got %d (%v)", statusCode, body)
	}
}

// linkOrderToIntent makes env.orderID findable by the payment intent id a
// webhook delivery names — the lookup the handler does before marking paid.
func linkOrderToIntent(t *testing.T, env *paymentTestEnv, paymentIntentID string) {
	t.Helper()
	if err := env.orders.UpdatePayment(t.Context(), env.orderID, "stripe", paymentIntentID); err != nil {
		t.Fatal(err)
	}
}

// succeededEvent is a payment_intent.succeeded delivery naming intentFor and
// reporting the given settled amount (minor unit) and currency.
func succeededEvent(t *testing.T, intentFor string, amountReceived int, currency string) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"id":          "evt_test_1",
		"object":      "event",
		"api_version": stripe.APIVersion,
		"type":        "payment_intent.succeeded",
		"data": map[string]any{
			"object": map[string]any{
				"id":              intentFor,
				"object":          "payment_intent",
				"amount_received": amountReceived,
				"amount":          amountReceived,
				"currency":        currency,
				"status":          "succeeded",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func assertOrderStatus(t *testing.T, env *paymentTestEnv, want string) {
	t.Helper()
	order, err := env.orders.FindByID(t.Context(), env.orderID)
	if err != nil {
		t.Fatal(err)
	}
	if order.Status != want {
		t.Fatalf("order status = %q, want %q", order.Status, want)
	}
}

// With no signing secret the route must fail closed: validating against an
// empty HMAC key accepts anything an attacker can sign, and the order would be
// marked paid for free.
func TestStripeWebhook_NoSecretRefusesDeliveryAndLeavesOrderPending(t *testing.T) {
	env := setupPaymentApp(t, "sk_test", "pk_test")
	linkOrderToIntent(t, env, "pi_test_abc")

	payload := succeededEvent(t, "pi_test_abc", 12050, "brl")
	// Exactly the forgery the reviewer proved: signed with the empty key.
	body, signature := signedWebhook(t, payload, "")

	if got := deliverWebhook(t, env.app, body, signature); got != fiber.StatusServiceUnavailable {
		t.Fatalf("webhook with no configured secret = %d, want 503", got)
	}
	assertOrderStatus(t, env, "pending")
}

// A signature computed with the empty key must be refused even when the
// deployment has a real secret configured.
func TestStripeWebhook_EmptyKeySignatureRefused(t *testing.T) {
	env := setupPaymentAppWithSecret(t, "sk_test", "pk_test", "whsec_real")
	linkOrderToIntent(t, env, "pi_test_abc")

	payload := succeededEvent(t, "pi_test_abc", 12050, "brl")
	body, signature := signedWebhook(t, payload, "")

	if got := deliverWebhook(t, env.app, body, signature); got != fiber.StatusBadRequest {
		t.Fatalf("empty-key signature = %d, want 400", got)
	}
	assertOrderStatus(t, env, "pending")
}

// A correctly signed delivery whose amount disagrees with the order is
// acknowledged and ignored, never marked paid.
func TestStripeWebhook_AmountMismatchDoesNotMarkPaid(t *testing.T) {
	env := setupPaymentAppWithSecret(t, "sk_test", "pk_test", "whsec_real")
	linkOrderToIntent(t, env, "pi_test_abc")

	payload := succeededEvent(t, "pi_test_abc", 1, "brl")
	body, signature := signedWebhook(t, payload, "whsec_real")

	if got := deliverWebhook(t, env.app, body, signature); got != fiber.StatusOK {
		t.Fatalf("mismatched amount delivery = %d, want 200 (acknowledged, ignored)", got)
	}
	assertOrderStatus(t, env, "pending")
}

// Currency is part of the check: a same-amount charge in another currency is
// not this order's payment.
func TestStripeWebhook_CurrencyMismatchDoesNotMarkPaid(t *testing.T) {
	env := setupPaymentAppWithSecret(t, "sk_test", "pk_test", "whsec_real")
	linkOrderToIntent(t, env, "pi_test_abc")

	payload := succeededEvent(t, "pi_test_abc", 12050, "usd")
	body, signature := signedWebhook(t, payload, "whsec_real")

	if got := deliverWebhook(t, env.app, body, signature); got != fiber.StatusOK {
		t.Fatalf("mismatched currency delivery = %d, want 200 (acknowledged, ignored)", got)
	}
	assertOrderStatus(t, env, "pending")
}

// The genuine delivery — right secret, intent, amount and currency — still
// marks the order paid.
func TestStripeWebhook_MatchingDeliveryMarksPaid(t *testing.T) {
	env := setupPaymentAppWithSecret(t, "sk_test", "pk_test", "whsec_real")
	linkOrderToIntent(t, env, "pi_test_abc")

	payload := succeededEvent(t, "pi_test_abc", 12050, "brl")
	body, signature := signedWebhook(t, payload, "whsec_real")

	if got := deliverWebhook(t, env.app, body, signature); got != fiber.StatusOK {
		t.Fatalf("matching delivery = %d, want 200", got)
	}
	assertOrderStatus(t, env, "paid")
}

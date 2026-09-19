package handlers

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/pix"
	"github.com/gofiber/fiber/v2"
	stripe "github.com/stripe/stripe-go/v82"
	"github.com/stripe/stripe-go/v82/paymentintent"
	"github.com/stripe/stripe-go/v82/webhook"
)

type PaymentHandler struct {
	orders  domain.OrderRepository
	users   domain.UserRepository
	pixCfg  domain.PixConfigRepository
	storage domain.Storage
	// store is the live configuration, never a boot-time copy: every request
	// takes one Snapshot() at the top, so a panel edit applies to the next
	// request without a restart while a request in flight keeps a single
	// consistent configuration.
	store *config.Store
}

func NewPaymentHandler(orders domain.OrderRepository, users domain.UserRepository, pixCfg domain.PixConfigRepository, store *config.Store, storage domain.Storage) *PaymentHandler {
	return &PaymentHandler{orders: orders, users: users, pixCfg: pixCfg, store: store, storage: storage}
}

type createPaymentRequest struct {
	OrderID string `json:"order_id"`
}

// authorizeOrder enforces the ownership invariant every payment route that
// takes an order id shares: an order whose stored owner is unset, or is
// someone other than the caller, is not payable. One boundary, so a new
// payment route cannot reintroduce the IDOR by forgetting the check.
func authorizeOrder(order *domain.Order, userID string) error {
	if order.UserID == nil || *order.UserID != userID {
		return domain.ErrForbidden
	}
	return nil
}

// Provider configuration errors: the body tells the operator what is missing.
var (
	errStripePaymentNotConfigured = newHTTPError(fiber.StatusServiceUnavailable, "stripe not configured", fiber.Map{
		"env_required": "STRIPE_KEY, STRIPE_PUBLISHABLE_KEY",
	})
	errPixNotConfigured = newHTTPError(fiber.StatusServiceUnavailable, "PIX not configured", fiber.Map{
		"env_required": "Configure PIX in Admin > Payments",
	})
	// errStripeWebhookNotConfigured fails the webhook closed: with no signing
	// secret stripe-go would validate against an empty HMAC key, which anyone
	// can compute, and the public route would accept forged events.
	errStripeWebhookNotConfigured = newHTTPError(fiber.StatusServiceUnavailable, "stripe webhook not configured", fiber.Map{
		"env_required": "STRIPE_WEBHOOK_SECRET",
	})
)

// stripeCurrency is the currency every Stripe charge is created in; a webhook
// delivery naming any other currency is not this deployment's payment.
const stripeCurrency = "brl"

type createStripePaymentRequest struct {
	OrderID         string  `json:"order_id" binding:"required"`
	PaymentMethodID *string `json:"payment_method_id,omitempty"`
	SaveCard        bool    `json:"save_card,omitempty"`
}

// CreateStripePayment godoc
// @Summary     Create a Stripe payment intent
// @Tags        Payments
// @Accept      json
// @Produce     json
// @Param       body body createStripePaymentRequest true "Stripe payment request"
// @Success     200 {object} map[string]interface{}
// @Router      /payments/stripe [post]
func (h *PaymentHandler) CreateStripePayment(c *fiber.Ctx) error {
	cfg := h.store.Snapshot()
	if cfg.StripeKey == "" || cfg.StripePublishableKey == "" {
		return errStripePaymentNotConfigured
	}

	var req createStripePaymentRequest
	if err := c.BodyParser(&req); err != nil || req.OrderID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "order_id required")
	}

	userID, _ := c.Locals("user_id").(string)
	if userID == "" {
		return domain.ErrUnauthorized
	}

	order, err := h.orders.FindByID(c.Context(), req.OrderID)
	if err != nil {
		return domain.ErrNotFound
	}
	if order.Status != "pending" {
		return fiber.NewError(fiber.StatusBadRequest, "order is not pending")
	}
	if err := authorizeOrder(order, userID); err != nil {
		return err
	}

	user, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}
	customerID, err := GetOrCreateStripeCustomer(c.Context(), h.users, user)
	if err != nil {
		return err
	}

	params := &stripe.PaymentIntentParams{
		Amount:   stripe.Int64(int64(order.Total * 100)),
		Currency: stripe.String(stripeCurrency),
		Customer: stripe.String(customerID),
		AutomaticPaymentMethods: &stripe.PaymentIntentAutomaticPaymentMethodsParams{
			Enabled: stripe.Bool(true),
		},
	}
	if req.SaveCard {
		params.SetupFutureUsage = stripe.String("off_session")
	}
	if req.PaymentMethodID != nil && *req.PaymentMethodID != "" {
		params.PaymentMethod = stripe.String(*req.PaymentMethodID)
		params.Confirm = stripe.Bool(true)
		params.OffSession = stripe.Bool(false)
		params.ReturnURL = stripe.String(cfg.FrontendURL + "/store/orders?payment=success&order=" + order.ID)
	}

	pi, err := paymentintent.New(params)
	if err != nil {
		return err
	}

	if err := h.orders.UpdatePayment(c.Context(), order.ID, "stripe", pi.ID); err != nil {
		return err
	}

	return c.JSON(fiber.Map{
		"client_secret":     pi.ClientSecret,
		"publishable_key":   cfg.StripePublishableKey,
		"payment_intent_id": pi.ID,
		"status":            string(pi.Status),
	})
}

// StripeWebhook godoc
// @Summary     Handle Stripe webhook events
// @Tags        Payments
// @Accept      json
// @Produce     json
// @Success     200 {object} map[string]interface{}
// @Router      /payments/stripe/webhook [post]
func (h *PaymentHandler) StripeWebhook(c *fiber.Ctx) error {
	// One snapshot for the whole request: the secret that validates this
	// delivery cannot change halfway through it.
	cfg := h.store.Snapshot()
	if cfg.StripeWebhookSecret == "" {
		return errStripeWebhookNotConfigured
	}
	payload := c.Body()
	sigHeader := c.Get("Stripe-Signature")

	event, err := webhook.ConstructEvent(payload, sigHeader, cfg.StripeWebhookSecret)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid signature")
	}

	switch event.Type {
	case "payment_intent.succeeded":
		pi, ok := event.Data.Object["id"].(string)
		if !ok {
			return c.SendStatus(fiber.StatusOK)
		}
		order, err := h.orders.FindByPaymentID(c.Context(), pi)
		if err != nil {
			return c.SendStatus(fiber.StatusOK)
		}
		// The signature proves Stripe sent the delivery, not that it is the
		// charge this order was created for: a delivery whose amount or
		// currency disagrees with the order is acknowledged and ignored.
		if !paymentMatchesOrder(order, event) {
			return c.SendStatus(fiber.StatusOK)
		}
		_ = h.orders.UpdateStatus(c.Context(), order.ID, "paid")
	case "payment_intent.payment_failed":
		pi, ok := event.Data.Object["id"].(string)
		if !ok {
			return c.SendStatus(fiber.StatusOK)
		}
		order, err := h.orders.FindByPaymentID(c.Context(), pi)
		if err != nil {
			return c.SendStatus(fiber.StatusOK)
		}
		_ = h.orders.UpdateStatus(c.Context(), order.ID, "cancelled")
	}

	return c.SendStatus(fiber.StatusOK)
}

// paymentMatchesOrder reports whether a payment_intent delivery settles the
// order it names. The event body is only as trustworthy as the signature that
// covers it, so the amount (minor unit) and currency must agree with what the
// order was charged before it can be marked paid.
func paymentMatchesOrder(order *domain.Order, event stripe.Event) bool {
	amount, ok := eventAmountMinorUnit(event)
	if !ok {
		return false
	}
	currency, ok := event.Data.Object["currency"].(string)
	if !ok || !strings.EqualFold(currency, stripeCurrency) {
		return false
	}
	return amount == int64(order.Total*100)
}

// eventAmountMinorUnit reads the settled amount in the minor unit. A succeeded
// intent reports the amount actually received in amount_received; amount is the
// fallback for deliveries that omit it.
func eventAmountMinorUnit(event stripe.Event) (int64, bool) {
	for _, key := range []string{"amount_received", "amount"} {
		if v, ok := event.Data.Object[key].(float64); ok {
			return int64(v), true
		}
	}
	return 0, false
}

// CreatePixPayment godoc
// @Summary     Create a PIX payment
// @Tags        Payments
// @Accept      json
// @Produce     json
// @Param       body body createPaymentRequest true "Order ID"
// @Success     200 {object} map[string]interface{}
// @Router      /payments/pix [post]
func (h *PaymentHandler) CreatePixPayment(c *fiber.Ctx) error {
	var req createPaymentRequest
	if err := c.BodyParser(&req); err != nil || req.OrderID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "order_id required")
	}

	userID, _ := c.Locals("user_id").(string)
	if userID == "" {
		return domain.ErrUnauthorized
	}

	order, err := h.orders.FindByID(c.Context(), req.OrderID)
	if err != nil {
		return domain.ErrNotFound
	}
	if order.Status != "pending" {
		return fiber.NewError(fiber.StatusBadRequest, "order is not pending")
	}
	if err := authorizeOrder(order, userID); err != nil {
		return err
	}

	pixCfg, err := h.pixCfg.Get(c.Context())
	if err != nil || pixCfg.PixKey == "" {
		return errPixNotConfigured
	}

	txID := fmt.Sprintf("TX_%s", order.ID)
	paymentMethod := "pix_manual"

	if err := h.orders.UpdatePayment(c.Context(), order.ID, paymentMethod, txID); err != nil {
		return err
	}

	brcode := pix.GeneratePayload(pixCfg.PixKey, pixCfg.Beneficiary, pixCfg.City, int64(order.Total*100))

	return c.JSON(fiber.Map{
		"brcode":      brcode,
		"tx_id":       txID,
		"pix_key":     pixCfg.PixKey,
		"beneficiary": pixCfg.Beneficiary,
		"amount":      order.Total,
		"message":     "Scan QR code to pay via PIX, then upload receipt",
	})
}

// GetPixConfig godoc
// @Summary     Get PIX configuration (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/pix-config [get]
func (h *PaymentHandler) GetPixConfig(c *fiber.Ctx) error {
	cfg, err := h.pixCfg.Get(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(cfg)
}

// UpdatePixConfig godoc
// @Summary     Update PIX configuration (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/pix-config [put]
func (h *PaymentHandler) UpdatePixConfig(c *fiber.Ctx) error {
	var cfg domain.PixConfig
	if err := c.BodyParser(&cfg); err != nil {
		return domain.ErrInvalidInput
	}
	if len(cfg.Beneficiary) > 25 {
		cfg.Beneficiary = cfg.Beneficiary[:25]
	}
	if len(cfg.City) > 15 {
		cfg.City = cfg.City[:15]
	}
	if err := h.pixCfg.Update(c.Context(), &cfg); err != nil {
		return err
	}
	return c.JSON(cfg)
}

// UploadPixReceipt godoc
// @Summary     Upload PIX payment receipt
// @Tags        Payments
// @Accept      multipart/form-data
// @Produce     json
// @Param       order_id path string true "Order ID"
// @Success     200 {object} map[string]interface{}
// @Router      /payments/pix/{order_id}/receipt [post]
func (h *PaymentHandler) UploadPixReceipt(c *fiber.Ctx) error {
	orderID := c.Params("order_id")
	userID, _ := c.Locals("user_id").(string)

	order, err := h.orders.FindByID(c.Context(), orderID)
	if err != nil {
		return domain.ErrNotFound
	}
	// Same boundary as every other payment route: orders.user_id is nullable
	// (004_create_store.up.sql, ON DELETE SET NULL), so a nil owner is a
	// system/orphaned order that no caller may act on. authorizeOrder refuses
	// nil owners; do not widen that here.
	if err := authorizeOrder(order, userID); err != nil {
		return err
	}
	if order.PaymentMethod == nil || *order.PaymentMethod != "pix_manual" {
		return fiber.NewError(fiber.StatusBadRequest, "not a PIX manual order")
	}

	file, err := c.FormFile("receipt")
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "receipt file is required")
	}

	url, err := UploadFormFile(c.Context(), h.storage, file, "receipts")
	if err != nil {
		if errors.Is(err, domain.ErrInvalidInput) {
			return fiber.NewError(fiber.StatusBadRequest, "invalid upload")
		}
		log.Printf("payment.UploadPixReceipt: upload failed (order=%s, file=%s): %v", orderID, file.Filename, err)
		return fiber.NewError(fiber.StatusInternalServerError, "upload failed")
	}

	if err := h.orders.UpdateReceiptURL(c.Context(), orderID, url); err != nil {
		return err
	}
	if err := h.orders.UpdateStatus(c.Context(), orderID, "awaiting_approval"); err != nil {
		return err
	}

	return c.JSON(fiber.Map{
		"message":     "receipt uploaded, awaiting admin approval",
		"receipt_url": url,
		"order_id":    orderID,
	})
}

// ApprovePixPayment godoc
// @Summary     Approve a PIX payment (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/orders/{id}/approve-pix [put]
func (h *PaymentHandler) ApprovePixPayment(c *fiber.Ctx) error {
	orderID := c.Params("id")
	order, err := h.orders.FindByID(c.Context(), orderID)
	if err != nil {
		return domain.ErrNotFound
	}

	if err := h.orders.UpdateStatus(c.Context(), orderID, "paid"); err != nil {
		return err
	}

	order.Status = "paid"
	return c.JSON(order)
}

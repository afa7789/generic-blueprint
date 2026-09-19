package handlers

import (
	"encoding/json"
	"errors"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	stripe "github.com/stripe/stripe-go/v82"
	stripepaymentmethod "github.com/stripe/stripe-go/v82/paymentmethod"
	stripesetupintent "github.com/stripe/stripe-go/v82/setupintent"
	"golang.org/x/crypto/bcrypt"
)

type UserHandler struct {
	users    domain.UserRepository
	profiles domain.UserProfileRepository
	settings domain.SecuritySettingRepository
	// store is the live configuration: the Stripe-key gate reads a fresh
	// Snapshot() per request so a panel edit applies without a restart.
	store *config.Store
}

// errStripeNotConfigured is returned while the deployment has no Stripe secret
// key; env_required tells the operator what to set.
var errStripeNotConfigured = newHTTPError(fiber.StatusServiceUnavailable, "stripe not configured", fiber.Map{
	"env_required": "STRIPE_KEY",
})

func NewUserHandler(users domain.UserRepository, profiles domain.UserProfileRepository, settings domain.SecuritySettingRepository, store *config.Store) *UserHandler {
	return &UserHandler{users: users, profiles: profiles, settings: settings, store: store}
}

type profileResponse struct {
	ID               string          `json:"id"`
	Email            string          `json:"email"`
	Name             *string         `json:"name"`
	Role             string          `json:"role"`
	EmailVerified    bool            `json:"email_verified"`
	Phone            *string         `json:"phone,omitempty"`
	AvatarURL        *string         `json:"avatar_url,omitempty"`
	Address          json.RawMessage `json:"address,omitempty"`
	StripeCustomerID *string         `json:"stripe_customer_id,omitempty"`
}

// GetProfile godoc
// @Summary     Get user profile
// @Tags        User
// @Produce     json
// @Success     200 {object} profileResponse
// @Security    BearerAuth
// @Router      /user/profile [get]
func (h *UserHandler) GetProfile(c *fiber.Ctx) error {
	userID, _ := c.Locals("user_id").(string)
	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}

	resp := profileResponse{
		ID:               u.ID,
		Email:            u.Email,
		Name:             u.Name,
		Role:             u.Role,
		EmailVerified:    u.EmailVerified,
		StripeCustomerID: u.StripeCustomerID,
	}

	p, err := h.profiles.FindByUserID(c.Context(), userID)
	if err == nil {
		resp.Phone = p.Phone
		resp.AvatarURL = p.AvatarURL
		resp.Address = p.Address
	}

	return c.JSON(resp)
}

// UpdateProfile godoc
// @Summary     Update user profile
// @Tags        User
// @Accept      json
// @Produce     json
// @Success     200 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /user/profile [put]
func (h *UserHandler) UpdateProfile(c *fiber.Ctx) error {
	userID, _ := c.Locals("user_id").(string)

	var body struct {
		Name      *string         `json:"name"`
		Phone     *string         `json:"phone"`
		AvatarURL *string         `json:"avatar_url"`
		Address   json.RawMessage `json:"address"`
	}
	if err := c.BodyParser(&body); err != nil {
		return domain.ErrInvalidInput
	}

	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}

	if body.Name != nil {
		u.Name = body.Name
	}
	if err := h.users.Update(c.Context(), u); err != nil {
		return err
	}

	// Upsert profile
	p, err := h.profiles.FindByUserID(c.Context(), userID)
	if err != nil {
		// No profile yet — create one
		p = &domain.UserProfile{
			ID:     uuid.NewString(),
			UserID: userID,
		}
	}
	if body.Phone != nil {
		p.Phone = body.Phone
	}
	if body.AvatarURL != nil {
		p.AvatarURL = body.AvatarURL
	}
	if body.Address != nil {
		p.Address = body.Address
	}
	if err := h.profiles.Upsert(c.Context(), p); err != nil {
		return err
	}

	resp := profileResponse{
		ID:               u.ID,
		Email:            u.Email,
		Name:             u.Name,
		Role:             u.Role,
		EmailVerified:    u.EmailVerified,
		Phone:            p.Phone,
		AvatarURL:        p.AvatarURL,
		Address:          p.Address,
		StripeCustomerID: u.StripeCustomerID,
	}
	return c.JSON(resp)
}

// ChangePassword godoc
// @Summary     Change user password
// @Tags        User
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /user/password [put]
func (h *UserHandler) ChangePassword(c *fiber.Ctx) error {
	userID, _ := c.Locals("user_id").(string)

	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := c.BodyParser(&body); err != nil {
		return domain.ErrInvalidInput
	}
	if body.CurrentPassword == "" || body.NewPassword == "" {
		return fiber.NewError(fiber.StatusBadRequest, "current_password and new_password are required")
	}
	// Same policy and error mapping as Register/ResetPassword: a new password
	// below password_min_length is rejected before any hash is written.
	if err := CheckPasswordPolicy(c.Context(), h.settings, body.NewPassword); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}

	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(body.CurrentPassword)); err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "current password is incorrect")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcryptCost(h.store.Snapshot()))
	if err != nil {
		return err
	}
	u.PasswordHash = string(hash)

	if err := h.users.Update(c.Context(), u); err != nil {
		return err
	}

	return c.JSON(fiber.Map{"success": true})
}

// CreateSetupIntent godoc
// @Summary     Create Stripe SetupIntent for saved cards
// @Tags        User
// @Produce     json
// @Security    BearerAuth
// @Router      /user/saved-cards [post]
func (h *UserHandler) CreateSetupIntent(c *fiber.Ctx) error {
	if h.store.Snapshot().StripeKey == "" {
		return errStripeNotConfigured
	}

	userID, _ := c.Locals("user_id").(string)
	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}

	customerID, err := GetOrCreateStripeCustomer(c.Context(), h.users, u)
	if err != nil {
		return err
	}

	si, err := stripesetupintent.New(&stripe.SetupIntentParams{
		Customer:           stripe.String(customerID),
		PaymentMethodTypes: stripe.StringSlice([]string{"card"}),
	})
	if err != nil {
		return err
	}

	return c.JSON(fiber.Map{"client_secret": si.ClientSecret})
}

// ListSavedCards godoc
// @Summary     List saved payment cards
// @Tags        User
// @Produce     json
// @Security    BearerAuth
// @Router      /user/saved-cards [get]
func (h *UserHandler) ListSavedCards(c *fiber.Ctx) error {
	if h.store.Snapshot().StripeKey == "" {
		return errStripeNotConfigured
	}

	userID, _ := c.Locals("user_id").(string)
	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}

	if u.StripeCustomerID == nil {
		return c.JSON([]fiber.Map{})
	}

	params := &stripe.PaymentMethodListParams{
		Customer: u.StripeCustomerID,
		Type:     stripe.String("card"),
	}
	iter := stripepaymentmethod.List(params)

	type cardInfo struct {
		ID       string `json:"id"`
		Brand    string `json:"brand"`
		Last4    string `json:"last4"`
		ExpMonth int64  `json:"exp_month"`
		ExpYear  int64  `json:"exp_year"`
	}
	var cards []cardInfo
	for iter.Next() {
		pm := iter.PaymentMethod()
		if pm.Card != nil {
			cards = append(cards, cardInfo{
				ID:       pm.ID,
				Brand:    string(pm.Card.Brand),
				Last4:    pm.Card.Last4,
				ExpMonth: pm.Card.ExpMonth,
				ExpYear:  pm.Card.ExpYear,
			})
		}
	}
	if err := iter.Err(); err != nil {
		return err
	}
	if cards == nil {
		cards = []cardInfo{}
	}
	return c.JSON(cards)
}

// DeleteSavedCard godoc
// @Summary     Delete a saved payment card
// @Tags        User
// @Produce     json
// @Security    BearerAuth
// @Router      /user/saved-cards/{id} [delete]
func (h *UserHandler) DeleteSavedCard(c *fiber.Ctx) error {
	if h.store.Snapshot().StripeKey == "" {
		return errStripeNotConfigured
	}

	userID, _ := c.Locals("user_id").(string)
	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}
	// A user with no Stripe customer owns no saved card, so every method id is
	// as good as unknown to them. Loading the customer here (rather than
	// creating one) keeps delete free of the side effect the list path also
	// avoids.
	if u.StripeCustomerID == nil {
		return fiber.NewError(fiber.StatusNotFound, "not found")
	}

	pmID := c.Params("id")
	// Stripe's Detach only requires the method to be attached to some customer
	// on the account, so the path id alone would let any authenticated caller
	// detach a stranger's card. Load the method and require its owner to be the
	// caller's customer, masking a foreign method as absent exactly like
	// middleware.CheckOwned masks a foreign resource.
	pm, err := stripepaymentmethod.Get(pmID, nil)
	if err != nil {
		var stripeErr *stripe.Error
		if errors.As(err, &stripeErr) && stripeErr.HTTPStatusCode == fiber.StatusNotFound {
			return fiber.NewError(fiber.StatusNotFound, "not found")
		}
		return err
	}
	if pm.Customer == nil || pm.Customer.ID != *u.StripeCustomerID {
		return fiber.NewError(fiber.StatusNotFound, "not found")
	}

	_, err = stripepaymentmethod.Detach(pmID, nil)
	if err != nil {
		var stripeErr *stripe.Error
		if errors.As(err, &stripeErr) {
			return fiber.NewError(fiber.StatusBadRequest, stripeErr.Msg)
		}
		return err
	}

	return c.JSON(fiber.Map{"success": true})
}

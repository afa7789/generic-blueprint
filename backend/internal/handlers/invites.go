package handlers

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/kit/email"
)

// Invites: an administrator grants an address a pre-set role and plan, and the
// recipient turns the emailed link into an account.
//
// The link carries an HMAC-signed (HS256) token whose subject is the invite row.
// The signature is what makes the token unforgeable; the row is what makes it
// single-use and expiring — redemption claims the row with a single UPDATE that
// only matches while used_at IS NULL and expires_at is in the future, so a second
// attempt (or a concurrent one) finds nothing to claim. No token, signed or not,
// is stored: the table holds no secret.

const (
	// DefaultInviteTTL bounds how long a fresh invite stays redeemable.
	DefaultInviteTTL = 7 * 24 * time.Hour
	// InviteTokenAudience distinguishes an invite token from a session token:
	// both are signed with the same secret, so the audience is what stops a
	// session token from being redeemed as an invite — and middleware.RequireAuth
	// demands middleware.SessionTokenAudience, which stops this token from being
	// presented as a session.
	InviteTokenAudience = "invite"
	// invitePath is where the emailed link sends the recipient.
	invitePath = "/invites/accept"
)

// inviteRoles is the role vocabulary RequireRole recognises; inviteTiers mirrors
// the CHECK constraint on users.tier added by migration 024.
var (
	inviteRoles = []string{"user", "admin"}
	inviteTiers = []string{"free", "pro", "enterprise"}
)

// ErrInvitePending reports an address that already holds a redeemable invite.
var ErrInvitePending = errors.New("invite already pending")

// Invite is a grant of role and plan to one address, redeemable until it expires
// or is used.
type Invite struct {
	ID        string     `json:"id"`
	Email     string     `json:"email"`
	Role      string     `json:"role"`
	Tier      string     `json:"tier"`
	InvitedBy *string    `json:"invited_by,omitempty"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// RedeemedInvite is what a redemption produced: the consumed invite and the
// account it installed.
type RedeemedInvite struct {
	Invite Invite `json:"invite"`
	UserID string `json:"user_id"`
}

// InviteRedemption is the account data an accepted invite installs.
type InviteRedemption struct {
	PasswordHash string
	Name         *string
}

// InviteClaims is the payload of a signed invite token. The invite row stays
// authoritative for role, plan and expiry; the claims carry them only so a link
// is self-describing.
type InviteClaims struct {
	Email string `json:"email"`
	Role  string `json:"role"`
	Tier  string `json:"tier"`
	jwt.RegisteredClaims
}

// InviteStore persists invites and performs the single-use redemption.
type InviteStore interface {
	Create(ctx context.Context, invite *Invite) error
	Redeem(ctx context.Context, inviteID string, redemption InviteRedemption) (*RedeemedInvite, error)
}

// InvitesHandler issues invites over the admin surface and redeems them on the
// public one.
type InvitesHandler struct {
	store    InviteStore
	notifier MailNotifier
	settings domain.SecuritySettingRepository
	cfg      *config.Config
}

// NewInvitesHandler builds the handler. The notification travels the queue, not
// the provider: notifier is the same async publisher the auth flows use
// (pkg/email.Notifier in production, a no-op when nil), so issuing an invite
// costs one XADD and never a provider round-trip.
func NewInvitesHandler(store InviteStore, notifier MailNotifier, settings domain.SecuritySettingRepository, cfg *config.Config) *InvitesHandler {
	return &InvitesHandler{store: store, notifier: notifier, settings: settings, cfg: cfg}
}

type createInviteRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
	Tier  string `json:"tier"`
}

// Create godoc
// @Summary     Invite an address with a pre-set role and plan
// @Description Signs an expiring token, stores the invite and queues the link e-mail for the worker. The link is returned as well, for delivery by hand.
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Param       body body object{email=string,role=string,tier=string} true "Recipient and grant"
// @Success     201 {object} map[string]interface{}
// @Failure     400 {object} map[string]interface{}
// @Failure     409 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/invites [post]
func (h *InvitesHandler) Create(c *fiber.Ctx) error {
	var req createInviteRequest
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}

	address, err := mail.ParseAddress(strings.TrimSpace(req.Email))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "a valid email is required")
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = inviteRoles[0]
	}
	if !contains(inviteRoles, role) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid role")
	}
	tier := strings.TrimSpace(req.Tier)
	if tier == "" {
		tier = inviteTiers[0]
	}
	if !contains(inviteTiers, tier) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid tier")
	}

	invite := &Invite{
		ID:        uuid.NewString(),
		Email:     strings.ToLower(address.Address),
		Role:      role,
		Tier:      tier,
		InvitedBy: optionalLocalString(c, "user_id"),
		ExpiresAt: time.Now().Add(DefaultInviteTTL),
	}
	// The token is signed before the row is stored: a signing failure must not
	// leave a pending invite nobody can redeem or replace.
	token, err := signInviteToken(h.cfg.JWTSecret, invite)
	if err != nil {
		return err
	}
	if err := h.store.Create(c.Context(), invite); err != nil {
		if errors.Is(err, ErrInvitePending) {
			return fiber.NewError(fiber.StatusConflict, "an invite is already pending for that address")
		}
		return err
	}

	link := h.inviteLink(token)
	// The provider is never called on the request path: the message is queued and
	// cmd/worker delivers it, exactly as the auth flows do. The enqueue is the
	// last step and its failure is diagnostic only — the invite exists and the
	// response still carries its link, so a queue outage cannot fail an issuance.
	// Nothing was queued in that case, though, so the worker has nothing to
	// retry: the returned link is the only copy of the invite.
	if h.notifier != nil {
		if err := h.notifier.Send(c.Context(), inviteMessage(h.cfg.EmailFrom, invite, link)); err != nil {
			log.Printf("invites: schedule invite to %s: %v", invite.Email, err)
		}
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"invite": invite, "invite_url": link})
}

type acceptInviteRequest struct {
	Token    string  `json:"token"`
	Password string  `json:"password"`
	Name     *string `json:"name"`
}

// Accept godoc
// @Summary     Redeem an invite
// @Description Applies the invited role and plan, sets the password and marks the invite used. A second attempt on the same token fails.
// @Tags        Auth
// @Accept      json
// @Produce     json
// @Param       body body object{token=string,password=string,name=string} true "Invite token and account password"
// @Success     200 {object} map[string]interface{}
// @Failure     400 {object} map[string]interface{}
// @Failure     401 {object} map[string]interface{}
// @Failure     404 {object} map[string]interface{}
// @Failure     410 {object} map[string]interface{}
// @Router      /invites/accept [post]
func (h *InvitesHandler) Accept(c *fiber.Ctx) error {
	var req acceptInviteRequest
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	if req.Token == "" || req.Password == "" {
		return fiber.NewError(fiber.StatusBadRequest, "token and password are required")
	}

	claims, err := parseInviteToken(h.cfg.JWTSecret, req.Token)
	if err != nil {
		return err
	}
	if err := CheckPasswordPolicy(c.Context(), h.settings, req.Password); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcryptCost(h.cfg))
	if err != nil {
		return err
	}

	redeemed, err := h.store.Redeem(c.Context(), claims.Subject, InviteRedemption{
		PasswordHash: string(hash),
		Name:         req.Name,
	})
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{
		"invite":  redeemed.Invite,
		"user_id": redeemed.UserID,
	})
}

// inviteLink builds the URL the recipient opens. The token is a query parameter
// because the frontend route owns the rest of the path.
func (h *InvitesHandler) inviteLink(token string) string {
	return strings.TrimSuffix(h.cfg.FrontendURL, "/") + invitePath + "?token=" + url.QueryEscape(token)
}

// signInviteToken signs the invite with HS256 and the deployment secret, bound
// to the invite audience and its expiry.
func signInviteToken(secret string, invite *Invite) (string, error) {
	claims := InviteClaims{
		Email: invite.Email,
		Role:  invite.Role,
		Tier:  invite.Tier,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   invite.ID,
			Audience:  jwt.ClaimStrings{InviteTokenAudience},
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(invite.ExpiresAt),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

// parseInviteToken verifies the signature, the algorithm, the audience and the
// expiry. Anything wrong is reported as unauthorized — the caller learns nothing
// about which part failed.
func parseInviteToken(secret, token string) (*InviteClaims, error) {
	claims := &InviteClaims{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(InviteTokenAudience),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !parsed.Valid || claims.Subject == "" {
		return nil, domain.ErrUnauthorized
	}
	return claims, nil
}

// inviteMessage composes the invite e-mail. The link is escaped for the HTML
// part, so a token can never break out of the anchor.
func inviteMessage(from string, invite *Invite, link string) email.Message {
	return email.Message{
		From:    from,
		To:      []string{invite.Email},
		Subject: "Your Blueprint invite",
		Text: fmt.Sprintf(
			"You have been invited to Blueprint with the %s plan.\n\nAccept the invite: %s\n\nThe link expires on %s.\n",
			invite.Tier, link, invite.ExpiresAt.UTC().Format(time.RFC3339)),
		HTML: fmt.Sprintf(
			"<p>You have been invited to Blueprint with the <strong>%s</strong> plan.</p>"+
				"<p><a href=\"%s\">Accept the invite</a></p>"+
				"<p>The link expires on %s.</p>",
			html.EscapeString(invite.Tier), html.EscapeString(link), invite.ExpiresAt.UTC().Format(time.RFC3339)),
	}
}

// contains reports whether values holds want.
func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

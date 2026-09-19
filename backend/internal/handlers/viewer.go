package handlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

// Public viewer: a share link grants read access to one resource, outside the
// authenticated shell, without a session. The token is the only credential and
// it is a URL path segment — it is never a session: presenting it as a bearer
// token or an access_token cookie authenticates nothing (RequireAuth ignores
// it), and the viewer route is registered for GET only, so a token cannot
// write and cannot address any other resource.
//
// Links are bound to the resource that created them and expire on their own
// TTL. Only a read-only projection leaves the API: the order's user, payment
// id, shipping address and receipt URL stay behind.
//
// State lives in Redis when a client is configured and in an in-process map
// otherwise (tests), so links survive a restart when Redis is present.

const (
	// DefaultShareLinkTTL bounds a share link when NewShareLinkStore gets a
	// non-positive TTL.
	DefaultShareLinkTTL = 7 * 24 * time.Hour

	// ShareLinkResourceOrder is the resource a share link currently exposes.
	ShareLinkResourceOrder = "order"

	shareLinkKeyPrefix = "share:"
)

// ShareLink is an issued public share token.
type ShareLink struct {
	Token      string    `json:"token"`
	Resource   string    `json:"resource"`
	ResourceID string    `json:"resource_id"`
	CreatedBy  string    `json:"created_by"`
	ReadOnly   bool      `json:"read_only"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// ShareLinkStore keeps share links by token. A nil Redis client selects the
// in-process fallback.
type ShareLinkStore struct {
	rdb *redis.Client

	mu      sync.Mutex
	ttl     time.Duration
	byToken map[string]ShareLink
}

func NewShareLinkStore(rdb *redis.Client, ttl time.Duration) *ShareLinkStore {
	if ttl <= 0 {
		ttl = DefaultShareLinkTTL
	}
	return &ShareLinkStore{rdb: rdb, ttl: ttl, byToken: make(map[string]ShareLink)}
}

// Issue mints a token granting read access to resource/resourceID.
func (s *ShareLinkStore) Issue(ctx context.Context, createdBy, resource, resourceID string) (ShareLink, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ShareLink{}, err
	}

	now := time.Now()
	link := ShareLink{
		Token:      hex.EncodeToString(raw[:]),
		Resource:   resource,
		ResourceID: resourceID,
		CreatedBy:  createdBy,
		ReadOnly:   true,
		CreatedAt:  now,
		ExpiresAt:  now.Add(s.ttl),
	}

	if s.rdb != nil {
		payload, err := json.Marshal(link)
		if err != nil {
			return ShareLink{}, err
		}
		if err := s.rdb.Set(ctx, shareLinkKeyPrefix+link.Token, payload, s.ttl).Err(); err != nil {
			return ShareLink{}, err
		}
		return link, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reapExpiredLocked(time.Now())
	s.byToken[link.Token] = link
	return link, nil
}

// Lookup returns the link bound to token. An unknown and an expired token are
// both reported as absent — a caller must not be able to tell a used-up link
// from a token that never existed.
func (s *ShareLinkStore) Lookup(ctx context.Context, token string) (ShareLink, bool) {
	if token == "" {
		return ShareLink{}, false
	}

	if s.rdb != nil {
		payload, err := s.rdb.Get(ctx, shareLinkKeyPrefix+token).Bytes()
		if err != nil {
			return ShareLink{}, false
		}
		var link ShareLink
		if err := json.Unmarshal(payload, &link); err != nil {
			return ShareLink{}, false
		}
		return link, true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	link, ok := s.byToken[token]
	if !ok {
		return ShareLink{}, false
	}
	if time.Now().After(link.ExpiresAt) {
		delete(s.byToken, token)
		return ShareLink{}, false
	}
	return link, true
}

func (s *ShareLinkStore) reapExpiredLocked(now time.Time) {
	for token, link := range s.byToken {
		if now.After(link.ExpiresAt) {
			delete(s.byToken, token)
		}
	}
}

// ViewerHandler issues share links and serves the public view they unlock.
type ViewerHandler struct {
	links  *ShareLinkStore
	orders domain.OrderRepository
}

func NewViewerHandler(links *ShareLinkStore, orders domain.OrderRepository) *ViewerHandler {
	return &ViewerHandler{links: links, orders: orders}
}

type createShareLinkRequest struct {
	OrderID string `json:"order_id"`
}

// CreateLink godoc
// @Summary     Mint a read-only public share link for an order
// @Tags        Store
// @Accept      json
// @Produce     json
// @Param       body body object{order_id=string} true "Order to share"
// @Success     201 {object} ShareLink
// @Failure     404 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /share-links [post]
func (h *ViewerHandler) CreateLink(c *fiber.Ctx) error {
	var req createShareLinkRequest
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	if req.OrderID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "order_id is required")
	}

	// Ownership is decided in one place: the caller's own order, or any order
	// for staff. A foreign order is reported exactly like an absent one.
	order, err := middleware.LoadOwned(c, req.OrderID, h.orders.FindByID, orderOwnerID, "admin")
	if err != nil {
		return err
	}

	creator, _ := c.Locals("user_id").(string)
	link, err := h.links.Issue(c.Context(), creator, ShareLinkResourceOrder, order.ID)
	if err != nil {
		return err
	}

	return c.Status(fiber.StatusCreated).JSON(link)
}

// Viewer godoc
// @Summary     Read the order a share token unlocks
// @Tags        Public
// @Produce     json
// @Param       token path string true "Share token"
// @Success     200 {object} publicOrderView
// @Failure     404 {object} map[string]interface{}
// @Router      /public/viewer/{token} [get]
func (h *ViewerHandler) Viewer(c *fiber.Ctx) error {
	link, ok := h.links.Lookup(c.Context(), c.Params("token"))
	if !ok {
		return domain.ErrNotFound
	}

	order, err := h.orders.FindByID(c.Context(), link.ResourceID)
	if err != nil || order == nil {
		return domain.ErrNotFound
	}

	return c.JSON(toPublicOrderView(order))
}

// publicOrderView is what a share token may expose: no user id, no payment id,
// no shipping address and no receipt URL.
type publicOrderView struct {
	ID           string    `json:"id"`
	Status       string    `json:"status"`
	Total        float64   `json:"total"`
	TrackingCode *string   `json:"tracking_code"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	ReadOnly     bool      `json:"read_only"`
}

func toPublicOrderView(o *domain.Order) publicOrderView {
	return publicOrderView{
		ID:           o.ID,
		Status:       o.Status,
		Total:        o.Total,
		TrackingCode: o.TrackingCode,
		CreatedAt:    o.CreatedAt,
		UpdatedAt:    o.UpdatedAt,
		ReadOnly:     true,
	}
}

func orderOwnerID(o *domain.Order) string {
	if o == nil || o.UserID == nil {
		return ""
	}
	return *o.UserID
}

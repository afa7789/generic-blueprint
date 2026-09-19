package handlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"

	"github.com/afa/blueprint/backend/internal/domain"
)

// Impersonation lets staff see the app as another user ("viewing-as") without
// changing the authenticated identity: the acting session keeps its own JWT,
// the target is attached as a read-only viewer context, and every mutating
// request is refused while the window is open. Start and stop are written to
// the audit trail with actor, target and window.
//
// State lives in Redis when a client is configured and falls back to an
// in-process map otherwise (tests, single-instance runs). The write guard is a
// security boundary, so a multi-instance deployment MUST run with Redis —
// otherwise instance B would not see the window opened on instance A and would
// accept writes.

const (
	// ImpersonationCookie carries the impersonation window id. It is a
	// separate credential from access_token: presenting it never authenticates
	// a request, it only narrows what the already-authenticated session may do.
	ImpersonationCookie = "impersonation_id"
	// ImpersonationStopPath is the canonical stop endpoint. DenyImpersonatedWrites
	// always lets it through, otherwise an impersonated session could never exit;
	// the route must be registered at exactly this path.
	ImpersonationStopPath = "/api/v1/admin/impersonate"
	// DefaultImpersonationTTL bounds how long a viewing-as window stays open
	// when NewImpersonationStore gets a non-positive TTL.
	DefaultImpersonationTTL = 30 * time.Minute

	impersonationKeyPrefix = "impersonation:"
)

// Impersonation is an open viewing-as window.
type Impersonation struct {
	ID        string    `json:"id"`
	ActorID   string    `json:"actor_id"`
	TargetID  string    `json:"target_id"`
	Reason    string    `json:"reason,omitempty"`
	ReadOnly  bool      `json:"read_only"`
	StartedAt time.Time `json:"started_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type ImpersonationStore struct {
	rdb *redis.Client

	mu   sync.Mutex
	ttl  time.Duration
	byID map[string]Impersonation
}

// NewImpersonationStore builds the store. A nil Redis client selects the
// in-process fallback; rdb is shared across instances when present.
func NewImpersonationStore(rdb *redis.Client, ttl time.Duration) *ImpersonationStore {
	if ttl <= 0 {
		ttl = DefaultImpersonationTTL
	}
	return &ImpersonationStore{rdb: rdb, ttl: ttl, byID: make(map[string]Impersonation)}
}

// Start opens a window for actor against target and returns it. The window is
// read-only by construction: Impersonation.ReadOnly is never false.
func (s *ImpersonationStore) Start(ctx context.Context, actorID, targetID, reason string) (Impersonation, error) {
	id, err := newImpersonationID()
	if err != nil {
		return Impersonation{}, err
	}

	now := time.Now()
	window := Impersonation{
		ID:        id,
		ActorID:   actorID,
		TargetID:  targetID,
		Reason:    reason,
		ReadOnly:  true,
		StartedAt: now,
		ExpiresAt: now.Add(s.ttl),
	}

	if s.rdb != nil {
		payload, err := json.Marshal(window)
		if err != nil {
			return Impersonation{}, err
		}
		if err := s.rdb.Set(ctx, impersonationKeyPrefix+id, payload, s.ttl).Err(); err != nil {
			return Impersonation{}, err
		}
		return window, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reapExpiredLocked(time.Now())
	s.byID[id] = window
	return window, nil
}

// Get returns the open window bound to id. A window whose TTL elapsed is
// reported as closed.
func (s *ImpersonationStore) Get(ctx context.Context, id string) (Impersonation, bool) {
	if id == "" {
		return Impersonation{}, false
	}

	if s.rdb != nil {
		payload, err := s.rdb.Get(ctx, impersonationKeyPrefix+id).Bytes()
		if err != nil {
			return Impersonation{}, false
		}
		var window Impersonation
		if err := json.Unmarshal(payload, &window); err != nil {
			return Impersonation{}, false
		}
		return window, true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	window, ok := s.byID[id]
	if !ok {
		return Impersonation{}, false
	}
	if time.Now().After(window.ExpiresAt) {
		delete(s.byID, id)
		return Impersonation{}, false
	}
	return window, true
}

// Stop closes the window bound to id and returns it so the caller can record
// the closed window in the audit trail.
func (s *ImpersonationStore) Stop(ctx context.Context, id string) (Impersonation, bool) {
	if s.rdb != nil {
		payload, err := s.rdb.GetDel(ctx, impersonationKeyPrefix+id).Bytes()
		if err != nil {
			return Impersonation{}, false
		}
		var window Impersonation
		if err := json.Unmarshal(payload, &window); err != nil {
			return Impersonation{}, false
		}
		return window, true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	window, ok := s.byID[id]
	if !ok {
		return Impersonation{}, false
	}
	delete(s.byID, id)
	if time.Now().After(window.ExpiresAt) {
		return Impersonation{}, false
	}
	return window, true
}

// reapExpiredLocked drops elapsed windows so an open-and-abandon session does
// not pin its entry. Callers must hold s.mu.
func (s *ImpersonationStore) reapExpiredLocked(now time.Time) {
	for id, window := range s.byID {
		if now.After(window.ExpiresAt) {
			delete(s.byID, id)
		}
	}
}

func newImpersonationID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// ImpersonationHandler exposes the viewing-as lifecycle over HTTP.
type ImpersonationHandler struct {
	store *ImpersonationStore
	audit domain.AuditLogRepository
	users domain.UserRepository
}

func NewImpersonationHandler(store *ImpersonationStore, audit domain.AuditLogRepository, users domain.UserRepository) *ImpersonationHandler {
	return &ImpersonationHandler{store: store, audit: audit, users: users}
}

type startImpersonationRequest struct {
	UserID string `json:"user_id"`
	Reason string `json:"reason"`
}

// Start godoc
// @Summary     Start an audited read-only viewing-as session
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Param       body body object{user_id=string,reason=string} true "Target user"
// @Success     201 {object} Impersonation
// @Failure     400 {object} map[string]interface{}
// @Failure     404 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/impersonate [post]
func (h *ImpersonationHandler) Start(c *fiber.Ctx) error {
	var req startImpersonationRequest
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	req.UserID = strings.TrimSpace(req.UserID)
	if req.UserID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "user_id is required")
	}

	actor, _ := c.Locals("user_id").(string)
	if actor == "" {
		return domain.ErrUnauthorized
	}
	if actor == req.UserID {
		return fiber.NewError(fiber.StatusBadRequest, "cannot impersonate yourself")
	}

	target, err := h.users.FindByID(c.Context(), req.UserID)
	if err != nil || target == nil {
		return domain.ErrNotFound
	}

	window, err := h.store.Start(c.Context(), actor, target.ID, req.Reason)
	if err != nil {
		return err
	}
	if err := h.record(c, impersonationStartAction, window); err != nil {
		return err
	}

	c.Cookie(&fiber.Cookie{
		Name:     ImpersonationCookie,
		Value:    window.ID,
		HTTPOnly: true,
		SameSite: "Lax",
		Path:     "/",
		// No MaxAge: the cookie dies with the browser session, while the
		// window's own TTL decides how long the server honours it.
	})

	return c.Status(fiber.StatusCreated).JSON(window)
}

// Stop godoc
// @Summary     End the current viewing-as session
// @Tags        Admin
// @Produce     json
// @Success     200 {object} Impersonation
// @Failure     404 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/impersonate [delete]
func (h *ImpersonationHandler) Stop(c *fiber.Ctx) error {
	id := c.Cookies(ImpersonationCookie)
	if id == "" {
		return domain.ErrNotFound
	}

	window, ok := h.store.Stop(c.Context(), id)
	if !ok {
		h.clearCookie(c)
		return domain.ErrNotFound
	}
	if err := h.record(c, impersonationStopAction, window); err != nil {
		return err
	}
	h.clearCookie(c)

	return c.JSON(window)
}

// Current godoc
// @Summary     Report whether a viewing-as session is open
// @Tags        Admin
// @Produce     json
// @Success     200 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/impersonate [get]
func (h *ImpersonationHandler) Current(c *fiber.Ctx) error {
	window, ok := h.store.Get(c.Context(), c.Cookies(ImpersonationCookie))
	if !ok {
		return c.JSON(fiber.Map{"active": false})
	}
	return c.JSON(fiber.Map{"active": true, "impersonation": window})
}

const (
	impersonationStartAction = "impersonation.start"
	impersonationStopAction  = "impersonation.stop"
)

// ImpersonationAuditDetail is the audit payload for both transitions: the
// actor, the target and the window the entry refers to.
type ImpersonationAuditDetail struct {
	ImpersonationID string    `json:"impersonation_id"`
	ActorID         string    `json:"actor_id"`
	TargetID        string    `json:"target_id"`
	Reason          string    `json:"reason,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	ExpiresAt       time.Time `json:"expires_at"`
}

// record writes one audit row for a transition. Auditing is not best-effort:
// the request fails when the row cannot be written, so no window can exist
// without a trail.
func (h *ImpersonationHandler) record(c *fiber.Ctx, action string, window Impersonation) error {
	if h.audit == nil {
		return errors.New("impersonation: audit log repository is not configured")
	}

	details, err := json.Marshal(ImpersonationAuditDetail{
		ImpersonationID: window.ID,
		ActorID:         window.ActorID,
		TargetID:        window.TargetID,
		Reason:          window.Reason,
		StartedAt:       window.StartedAt,
		ExpiresAt:       window.ExpiresAt,
	})
	if err != nil {
		return err
	}

	actor, target, ip := window.ActorID, window.TargetID, c.IP()
	resource := "users"
	return h.audit.Create(c.Context(), &domain.AuditLog{
		UserID:     &actor,
		Action:     action,
		Resource:   &resource,
		ResourceID: &target,
		Details:    details,
		IPAddress:  &ip,
	})
}

func (h *ImpersonationHandler) clearCookie(c *fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name:     ImpersonationCookie,
		Value:    "",
		HTTPOnly: true,
		SameSite: "Lax",
		Path:     "/",
		MaxAge:   -1,
	})
}

// DenyImpersonatedWrites refuses mutating requests while an impersonation
// window is open, which is what makes a viewing-as session read-only. Safe
// methods pass, and DELETE on ImpersonationStopPath passes so the session can
// still exit. A request that does not carry a live window is untouched.
func DenyImpersonatedWrites(store *ImpersonationStore) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if isSafeMethod(c.Method()) {
			return c.Next()
		}
		if c.Method() == fiber.MethodDelete && c.Path() == ImpersonationStopPath {
			return c.Next()
		}
		if _, ok := store.Get(c.Context(), c.Cookies(ImpersonationCookie)); !ok {
			return c.Next()
		}
		return newHTTPError(fiber.StatusForbidden, "impersonation is read-only", nil)
	}
}

func isSafeMethod(method string) bool {
	switch method {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return true
	default:
		return false
	}
}

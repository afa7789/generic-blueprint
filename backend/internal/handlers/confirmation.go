package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/gofiber/fiber/v2"
)

// DefaultConfirmationTTL is how long a pending destructive operation stays
// confirmable when the store is created without an explicit TTL.
const DefaultConfirmationTTL = 10 * time.Minute

// PendingOp describes a destructive operation a client has requested and must
// confirm with a one-shot token before it may run.
type PendingOp struct {
	Operation   string `json:"operation"`
	ResourceID  string `json:"resource_id"`
	RequestedBy string `json:"requested_by"`
}

type pendingEntry struct {
	op        PendingOp
	expiresAt time.Time
}

// ConfirmationStore keeps pending destructive operations and their one-shot
// confirmation tokens in memory only — nothing is written to disk or to the
// database. A token is revealed exactly once, by Issue, and Consume removes
// its entry under the lock, so concurrent attempts to use the same token yield
// a single success. Entries older than the TTL are rejected and reaped.
type ConfirmationStore struct {
	mu  sync.Mutex
	ttl time.Duration
	ops map[string]pendingEntry
}

// NewConfirmationStore builds a store with the given TTL. A non-positive TTL
// falls back to DefaultConfirmationTTL.
func NewConfirmationStore(ttl time.Duration) *ConfirmationStore {
	if ttl <= 0 {
		ttl = DefaultConfirmationTTL
	}
	return &ConfirmationStore{ttl: ttl, ops: make(map[string]pendingEntry)}
}

// Issue binds op to a fresh random token and returns both the token and the
// instant it stops being confirmable. The token is returned to this caller
// only; it is never handed out again.
func (s *ConfirmationStore) Issue(op PendingOp) (token string, expiresAt time.Time, err error) {
	var raw [32]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	token = hex.EncodeToString(raw[:])
	expiresAt = time.Now().Add(s.ttl)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reapExpiredLocked(time.Now())
	s.ops[token] = pendingEntry{op: op, expiresAt: expiresAt}
	return token, expiresAt, nil
}

// Consume returns the pending operation bound to token and drops it. ok is
// false when the token is unknown or was already used; expired reports a token
// that was found but whose TTL had passed.
func (s *ConfirmationStore) Consume(token string) (op PendingOp, expired bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, found := s.ops[token]
	if !found {
		return PendingOp{}, false, false
	}
	delete(s.ops, token)
	if time.Now().After(entry.expiresAt) {
		return PendingOp{}, true, false
	}
	return entry.op, false, true
}

// reapExpiredLocked drops entries whose TTL passed so tokens that are never
// consumed do not pin their operation in memory. Callers must hold s.mu.
func (s *ConfirmationStore) reapExpiredLocked(now time.Time) {
	for token, entry := range s.ops {
		if now.After(entry.expiresAt) {
			delete(s.ops, token)
		}
	}
}

// ConfirmationHandler exposes the one-shot confirmation flow over HTTP.
type ConfirmationHandler struct {
	ops *ConfirmationStore
}

func NewConfirmationHandler(ops *ConfirmationStore) *ConfirmationHandler {
	return &ConfirmationHandler{ops: ops}
}

type issueConfirmationRequest struct {
	Operation  string `json:"operation"`
	ResourceID string `json:"resource_id"`
}

// Issue godoc
// @Summary     Reserve a one-shot confirmation token for a destructive operation
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Param       body body object{operation=string,resource_id=string} true "Pending operation"
// @Success     201 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/confirmations [post]
func (h *ConfirmationHandler) Issue(c *fiber.Ctx) error {
	var req issueConfirmationRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Operation == "" {
		return fiber.NewError(fiber.StatusBadRequest, "operation is required")
	}

	requestedBy, _ := c.Locals("user_id").(string)
	token, expiresAt, err := h.ops.Issue(PendingOp{
		Operation:   req.Operation,
		ResourceID:  req.ResourceID,
		RequestedBy: requestedBy,
	})
	if err != nil {
		return err
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"token":      token,
		"expires_at": expiresAt.UTC(),
	})
}

// Consume godoc
// @Summary     Consume a one-shot confirmation token
// @Tags        Admin
// @Produce     json
// @Param       token path string true "Confirmation token"
// @Success     200 {object} PendingOp
// @Security    BearerAuth
// @Router      /admin/confirmations/{token} [post]
func (h *ConfirmationHandler) Consume(c *fiber.Ctx) error {
	op, expired, ok := h.ops.Consume(c.Params("token"))
	if expired {
		return domain.ErrExpired
	}
	if !ok {
		return domain.ErrNotFound
	}
	return c.JSON(op)
}

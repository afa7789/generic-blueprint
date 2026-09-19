package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/llm"
	"github.com/afa/blueprint/backend/pkg/middleware"
	"github.com/gofiber/fiber/v2"
)

// The assistant envelope (FEAT-056) wraps the shipped chat service with the
// checks a model-facing feature needs before it may spend money or apply an
// effect: role authorization, a per-user turn quota, a per-session turn lock, a
// role-scoped tool registry, and a propose→confirm gate in front of every
// destructive tool.
//
// The turn itself is llm.ChatService — moderation, session persistence,
// provider routing and usage accounting stay in one place. The envelope only
// decides whether the turn may run at all.
//
// ponytail: tools are declared to the caller, not to the provider, because
// llm.Response carries no tool-call output yet (only text). Add Tools to the
// ChatService request when the provider layer returns tool calls.

// assistantFeature is the llm feature assistant sessions and usage are
// attributed to.
const assistantFeature = "assistant"

// AssistantTool is one tool the assistant may call. Roles gates who may trigger
// it, and Destructive marks a tool whose effect is only applied after the user
// confirms a proposal.
type AssistantTool struct {
	llm.Tool
	Roles       []string
	Destructive bool
}

// Allows reports whether role may trigger the tool. An empty role list opens
// the tool to every authenticated caller.
func (t AssistantTool) Allows(role string) bool { return roleAllowed(role, t.Roles) }

// roleAllowed reports whether role satisfies any of roles.
func roleAllowed(role string, roles []string) bool {
	if len(roles) == 0 {
		return true
	}
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

// AssistantRegistry is the declared tool catalog. Registration order is kept so
// the exposed catalog is stable across requests.
type AssistantRegistry struct {
	mu    sync.RWMutex
	order []string
	tools map[string]AssistantTool
}

// NewAssistantRegistry builds an empty catalog.
func NewAssistantRegistry() *AssistantRegistry {
	return &AssistantRegistry{tools: map[string]AssistantTool{}}
}

// Register adds a tool. A nameless tool or a name already registered is an
// error: the catalog is code, and two tools sharing a name would make the
// model's call ambiguous.
func (r *AssistantRegistry) Register(tool AssistantTool) error {
	name := strings.TrimSpace(tool.Schema.Name)
	if name == "" {
		return errors.New("assistant: tool name is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.tools[name]; dup {
		return errors.New("assistant: tool " + name + " already registered")
	}
	tool.Schema.Name = name
	r.tools[name] = tool
	r.order = append(r.order, name)
	return nil
}

// Lookup returns the tool registered under name.
func (r *AssistantRegistry) Lookup(name string) (AssistantTool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	return tool, ok
}

// Views returns what role may see of the catalog, in registration order. It is
// the only exposure path: a caller is never shown a tool it may not invoke.
func (r *AssistantRegistry) Views(role string) []assistantToolView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	views := make([]assistantToolView, 0, len(r.order))
	for _, name := range r.order {
		tool := r.tools[name]
		if !tool.Allows(role) {
			continue
		}
		views = append(views, assistantToolView{
			Name:        tool.Schema.Name,
			Description: tool.Schema.Description,
			Destructive: tool.Destructive,
		})
	}
	return views
}

// assistantToolView is the client-facing declaration of one exposed tool.
type assistantToolView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Destructive bool   `json:"destructive"`
}

// quotaWindow is one user's spend inside the current window.
type quotaWindow struct {
	used    int
	resetAt time.Time
}

// AssistantQuota enforces a per-user ceiling on assistant turns. The counters
// are keyed by user id, so one user reaching the limit does not spend another
// user's turns.
type AssistantQuota struct {
	limit  int
	window time.Duration
	clock  func() time.Time

	mu    sync.Mutex
	turns map[string]quotaWindow
}

// NewAssistantQuota builds a quota of limit turns per user per window. A
// non-positive limit leaves the quota open; a non-positive window makes each
// window permanent.
func NewAssistantQuota(limit int, window time.Duration) *AssistantQuota {
	return &AssistantQuota{limit: limit, window: window, clock: time.Now, turns: map[string]quotaWindow{}}
}

// Allow reserves one turn for userID. It returns a 429 carrying the stable
// "quota_exceeded" code when the ceiling is already reached, and nil otherwise.
// The reservation is taken under the lock, so concurrent calls cannot both spend
// the last turn.
func (q *AssistantQuota) Allow(userID string) error {
	if q.limit <= 0 {
		return nil
	}
	now := q.clock()

	q.mu.Lock()
	defer q.mu.Unlock()
	spend := q.turns[userID]
	if q.window > 0 && !now.Before(spend.resetAt) {
		spend = quotaWindow{resetAt: now.Add(q.window)}
	}
	if spend.used >= q.limit {
		return newHTTPError(fiber.StatusTooManyRequests, "assistant turn limit reached", fiber.Map{
			"code":     "quota_exceeded",
			"limit":    q.limit,
			"reset_at": spend.resetAt.UTC(),
		})
	}
	spend.used++
	q.turns[userID] = spend
	return nil
}

// Used reports how many turns userID has spent in its current window.
func (q *AssistantQuota) Used(userID string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.turns[userID].used
}

// AssistantTurnLock serializes the turns of one session: a second concurrent
// turn is refused instead of interleaving two completions into one history.
type AssistantTurnLock struct {
	mu   sync.Mutex
	held map[string]struct{}
}

// NewAssistantTurnLock builds an empty lock.
func NewAssistantTurnLock() *AssistantTurnLock {
	return &AssistantTurnLock{held: map[string]struct{}{}}
}

// Acquire takes the turn of sessionID. The returned release function must be
// called when the turn ends; calling it more than once is safe. A session whose
// turn is already running yields a 409 carrying "turn_in_progress".
func (l *AssistantTurnLock) Acquire(sessionID string) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, busy := l.held[sessionID]; busy {
		return nil, newHTTPError(fiber.StatusConflict, "a turn is already in progress for this session", fiber.Map{
			"code": "turn_in_progress",
		})
	}
	l.held[sessionID] = struct{}{}

	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			delete(l.held, sessionID)
		})
	}, nil
}

// Busy reports whether a turn is currently running for sessionID.
func (l *AssistantTurnLock) Busy(sessionID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, busy := l.held[sessionID]
	return busy
}

// DefaultProposalTTL is how long an unconfirmed proposal stays confirmable.
const DefaultProposalTTL = 10 * time.Minute

// AssistantProposal is a destructive tool call the assistant has proposed and
// the user has not confirmed yet. Its arguments are held with the token, so a
// confirmation applies the exact call the user was shown.
type AssistantProposal struct {
	Token       string          `json:"token"`
	Tool        string          `json:"tool"`
	SessionID   string          `json:"session_id"`
	Arguments   json.RawMessage `json:"arguments"`
	RequestedBy string          `json:"requested_by"`
	ExpiresAt   time.Time       `json:"expires_at"`
}

// AssistantProposalStore keeps unconfirmed proposals in memory only: an
// unconfirmed proposal disappears with the process. It is separate from
// ConfirmationStore because a proposal carries the tool's arguments, which the
// admin confirmation record does not.
type AssistantProposalStore struct {
	ttl   time.Duration
	clock func() time.Time

	mu      sync.Mutex
	byToken map[string]AssistantProposal
}

// NewAssistantProposalStore builds a store with the given TTL. A non-positive
// TTL falls back to DefaultProposalTTL.
func NewAssistantProposalStore(ttl time.Duration) *AssistantProposalStore {
	if ttl <= 0 {
		ttl = DefaultProposalTTL
	}
	return &AssistantProposalStore{ttl: ttl, clock: time.Now, byToken: map[string]AssistantProposal{}}
}

// Issue binds a destructive tool call to a fresh random one-shot token.
func (s *AssistantProposalStore) Issue(proposal AssistantProposal) (AssistantProposal, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return AssistantProposal{}, err
	}
	proposal.Token = hex.EncodeToString(raw[:])
	proposal.ExpiresAt = s.clock().Add(s.ttl)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reapLocked(s.clock())
	s.byToken[proposal.Token] = proposal
	return proposal, nil
}

// Consume returns the proposal bound to token and drops it, so a token applies
// exactly one call. An unknown or already consumed token reports
// domain.ErrNotFound; an expired one reports domain.ErrExpired.
func (s *AssistantProposalStore) Consume(token string) (AssistantProposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	proposal, found := s.byToken[token]
	if !found {
		return AssistantProposal{}, domain.ErrNotFound
	}
	delete(s.byToken, token)
	if s.clock().After(proposal.ExpiresAt) {
		return AssistantProposal{}, domain.ErrExpired
	}
	return proposal, nil
}

// reapLocked drops proposals whose TTL passed so a token that is never
// confirmed does not pin its arguments in memory. Callers must hold s.mu.
func (s *AssistantProposalStore) reapLocked(now time.Time) {
	for token, proposal := range s.byToken {
		if now.After(proposal.ExpiresAt) {
			delete(s.byToken, token)
		}
	}
}

// AssistantConfig configures the envelope.
type AssistantConfig struct {
	// Chat runs the turn: moderation, persistence and the completion. Required.
	Chat *llm.ChatService
	// Tools is the declared catalog. Nil exposes no tool.
	Tools *AssistantRegistry
	// Roles allowed to open a turn. Empty opens the assistant to every
	// authenticated caller.
	Roles []string
	// StaffRoles bypass session ownership, exactly like the resource handlers.
	StaffRoles []string
	// Quota caps turns per user. Nil means unlimited.
	Quota *AssistantQuota
	// Turns is the per-session lock. Nil uses a fresh lock.
	Turns *AssistantTurnLock
	// Proposals holds unconfirmed destructive calls. Nil uses a fresh store
	// with the default TTL.
	Proposals *AssistantProposalStore
}

// Assistant is the assistant envelope.
type Assistant struct {
	chat       *llm.ChatService
	tools      *AssistantRegistry
	roles      []string
	staffRoles []string
	quota      *AssistantQuota
	turns      *AssistantTurnLock
	proposals  *AssistantProposalStore
}

// NewAssistant builds the envelope, defaulting the collaborators a caller may
// leave out.
func NewAssistant(cfg AssistantConfig) *Assistant {
	tools := cfg.Tools
	if tools == nil {
		tools = NewAssistantRegistry()
	}
	quota := cfg.Quota
	if quota == nil {
		quota = NewAssistantQuota(0, 0)
	}
	turns := cfg.Turns
	if turns == nil {
		turns = NewAssistantTurnLock()
	}
	proposals := cfg.Proposals
	if proposals == nil {
		proposals = NewAssistantProposalStore(0)
	}
	return &Assistant{
		chat:       cfg.Chat,
		tools:      tools,
		roles:      cfg.Roles,
		staffRoles: cfg.StaffRoles,
		quota:      quota,
		turns:      turns,
		proposals:  proposals,
	}
}

// principal reads the authenticated caller the auth middleware stored and
// authorizes it against the roles the assistant is open to. It runs before any
// quota, lock or provider work.
func (a *Assistant) principal(c *fiber.Ctx) (userID, role string, err error) {
	userID = localUserID(c)
	if userID == "" {
		return "", "", fiber.NewError(fiber.StatusUnauthorized, "unauthorized")
	}
	role, _ = c.Locals("role").(string)
	if !roleAllowed(role, a.roles) {
		return "", "", fiber.NewError(fiber.StatusForbidden, "forbidden")
	}
	return userID, role, nil
}

// session authorizes the caller against the session's owner through the single
// possession helper: a session owned by somebody else is masked as not found,
// never as forbidden.
//
// A session the store cannot read is answered the same way — the llm layer
// distinguishes neither, and a caller must not tell a foreign session, an absent
// one and an unreadable one apart. The store failure is logged here, because a
// 404 never reaches the ErrorHandler's log.
func (a *Assistant) session(c *fiber.Ctx, id string) error {
	if strings.TrimSpace(id) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "session id is required")
	}
	session, _, err := a.chat.History(c.Context(), id)
	if err != nil {
		log.Printf("assistant: session %q unreadable: %v", id, err)
		return fiber.NewError(fiber.StatusNotFound, "session not found")
	}
	return middleware.CheckOwned(c, session.UserID, a.staffRoles...)
}

type createAssistantSessionRequest struct {
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	Title        string `json:"title"`
}

// CreateSession godoc
// @Summary     Open an assistant session for the caller
// @Tags        Assistant
// @Accept      json
// @Produce     json
// @Success     201 {object} llm.Session
// @Security    BearerAuth
// @Router      /assistant/sessions [post]
func (a *Assistant) CreateSession(c *fiber.Ctx) error {
	userID, _, err := a.principal(c)
	if err != nil {
		return err
	}
	var body createAssistantSessionRequest
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	// The feature is fixed by the envelope: the caller does not choose which
	// feature config and usage bucket the session is accounted to.
	session := &llm.Session{
		UserID:       userID,
		Feature:      assistantFeature,
		ResourceType: strings.TrimSpace(body.ResourceType),
		ResourceID:   strings.TrimSpace(body.ResourceID),
		Title:        strings.TrimSpace(body.Title),
	}
	if err := a.chat.CreateSession(c.Context(), session); err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(session)
}

// ListTools godoc
// @Summary     List the assistant tools the caller may invoke
// @Tags        Assistant
// @Produce     json
// @Success     200 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /assistant/tools [get]
func (a *Assistant) ListTools(c *fiber.Ctx) error {
	_, role, err := a.principal(c)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"tools": a.tools.Views(role)})
}

type assistantTurnRequest struct {
	Message string `json:"message"`
}

type assistantTurnResponse struct {
	Reply string              `json:"reply"`
	Tools []assistantToolView `json:"tools"`
}

// Turn godoc
// @Summary     Run one assistant turn on a session
// @Tags        Assistant
// @Accept      json
// @Produce     json
// @Param       id path string true "Session id"
// @Success     200 {object} assistantTurnResponse
// @Security    BearerAuth
// @Router      /assistant/sessions/{id}/turns [post]
func (a *Assistant) Turn(c *fiber.Ctx) error {
	userID, role, err := a.principal(c)
	if err != nil {
		return err
	}
	sessionID := c.Params("id")
	if err := a.session(c, sessionID); err != nil {
		return err
	}
	var body assistantTurnRequest
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	message := strings.TrimSpace(body.Message)
	if message == "" {
		return fiber.NewError(fiber.StatusBadRequest, "message is required")
	}

	// The lock first: a turn refused for concurrency must not spend quota the
	// caller never used.
	release, err := a.turns.Acquire(sessionID)
	if err != nil {
		return err
	}
	defer release()

	if err := a.quota.Allow(userID); err != nil {
		return err
	}

	reply, err := a.chat.Send(c.Context(), sessionID, message)
	if err != nil {
		return assistantChatError(err)
	}
	return c.JSON(assistantTurnResponse{Reply: reply.Content, Tools: a.tools.Views(role)})
}

// assistantChatError maps a chat failure to the response a caller can act on:
// blocked content is a bad request, an exhausted provider set is a 503, and a
// provider failure is a gateway error.
func assistantChatError(err error) error {
	switch {
	case errors.Is(err, llm.ErrBlocked):
		return newHTTPError(fiber.StatusBadRequest, "message blocked by moderation", fiber.Map{"code": "content_blocked"})
	case errors.Is(err, llm.ErrNoProvider):
		return fiber.NewError(fiber.StatusServiceUnavailable, "no assistant provider available")
	default:
		return fiber.NewError(fiber.StatusBadGateway, "assistant provider failed")
	}
}

type assistantToolCallResponse struct {
	Status   string             `json:"status"`
	Tool     string             `json:"tool"`
	Output   string             `json:"output,omitempty"`
	Proposal *AssistantProposal `json:"proposal,omitempty"`
}

// CallTool godoc
// @Summary     Invoke an assistant tool, or propose it when it is destructive
// @Tags        Assistant
// @Accept      json
// @Produce     json
// @Param       id path string true "Session id"
// @Param       tool path string true "Tool name"
// @Success     200 {object} assistantToolCallResponse
// @Success     202 {object} assistantToolCallResponse
// @Security    BearerAuth
// @Router      /assistant/sessions/{id}/tools/{tool} [post]
func (a *Assistant) CallTool(c *fiber.Ctx) error {
	_, role, err := a.principal(c)
	if err != nil {
		return err
	}
	sessionID := c.Params("id")
	if err := a.session(c, sessionID); err != nil {
		return err
	}
	tool, ok := a.tools.Lookup(c.Params("tool"))
	if !ok {
		return fiber.NewError(fiber.StatusNotFound, "unknown tool")
	}
	// Authorization before anything may run: a caller outside the tool's roles
	// never reaches the handler, confirmed or not.
	if !tool.Allows(role) {
		return fiber.NewError(fiber.StatusForbidden, "forbidden")
	}
	args := json.RawMessage(c.Body())
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	if err := llm.ValidateToolArgs(tool.Schema, args); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid tool arguments")
	}

	// A destructive tool is never applied here: the call becomes a proposal the
	// user must confirm, and its arguments are held with the token.
	if tool.Destructive {
		proposal, err := a.proposals.Issue(AssistantProposal{
			Tool:        tool.Schema.Name,
			SessionID:   sessionID,
			Arguments:   args,
			RequestedBy: localUserID(c),
		})
		if err != nil {
			return err
		}
		return c.Status(fiber.StatusAccepted).JSON(assistantToolCallResponse{
			Status:   "proposed",
			Tool:     tool.Schema.Name,
			Proposal: &proposal,
		})
	}

	output, err := tool.Invoke(c.Context(), args)
	if err != nil {
		return assistantToolError(err)
	}
	return c.JSON(assistantToolCallResponse{Status: "executed", Tool: tool.Schema.Name, Output: output})
}

// Confirm godoc
// @Summary     Apply a proposed destructive tool call
// @Tags        Assistant
// @Produce     json
// @Param       token path string true "Proposal token"
// @Success     200 {object} assistantToolCallResponse
// @Security    BearerAuth
// @Router      /assistant/confirmations/{token} [post]
func (a *Assistant) Confirm(c *fiber.Ctx) error {
	_, role, err := a.principal(c)
	if err != nil {
		return err
	}
	proposal, err := a.proposals.Consume(c.Params("token"))
	if err != nil {
		return err
	}
	// The session is re-authorized at confirm time: the confirmer must own the
	// session the proposal was made in, and the token applies to that session
	// only.
	if err := a.session(c, proposal.SessionID); err != nil {
		return err
	}
	tool, ok := a.tools.Lookup(proposal.Tool)
	if !ok {
		return fiber.NewError(fiber.StatusNotFound, "unknown tool")
	}
	if !tool.Allows(role) {
		return fiber.NewError(fiber.StatusForbidden, "forbidden")
	}
	output, err := tool.Invoke(c.Context(), proposal.Arguments)
	if err != nil {
		return assistantToolError(err)
	}
	return c.JSON(assistantToolCallResponse{Status: "executed", Tool: proposal.Tool, Output: output})
}

// assistantToolError maps a tool failure: a typed invalid-arguments error is a
// bad request, anything the handler returned is a gateway error.
func assistantToolError(err error) error {
	if errors.Is(err, llm.ErrInvalidToolArgs) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid tool arguments")
	}
	return fiber.NewError(fiber.StatusBadGateway, "assistant tool failed")
}

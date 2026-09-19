package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/llm"
	"github.com/gofiber/fiber/v2"
)

// The envelope's proofs: authorization runs before the provider, quota is per
// user with a stable limit status, the turn lock refuses concurrency, and a
// destructive tool only runs once the user confirms the proposal.

// countingProvider is a scripted llm.Provider that records how often it was
// called. entered/release let a test hold a completion open and drive a second
// request into the turn lock.
type countingProvider struct {
	output  string
	entered chan struct{}
	release chan struct{}

	mu    sync.Mutex
	calls int
}

func (p *countingProvider) ID() string       { return "fake" }
func (p *countingProvider) AcceptsPII() bool { return true }

func (p *countingProvider) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	if p.entered != nil {
		p.entered <- struct{}{}
	}
	if p.release != nil {
		<-p.release
	}
	return llm.Response{Provider: "fake", Model: req.Model, Output: p.output}, nil
}

func (p *countingProvider) Stream(context.Context, llm.Request) (llm.Stream, error) {
	return llm.NewSliceStream(llm.Event{Type: llm.EventDone}), nil
}

func (p *countingProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// toolRecorder is a tool handler that counts its invocations, so a test can
// prove an unconfirmed destructive call never reached the handler.
type toolRecorder struct {
	mu    sync.Mutex
	calls int
	last  string
}

func (r *toolRecorder) handler(_ context.Context, args json.RawMessage) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.last = string(args)
	return "applied", nil
}

func (r *toolRecorder) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type assistantTestApp struct {
	app      *fiber.App
	env      *Assistant
	provider *countingProvider
	chat     *llm.ChatService
}

// newAssistantTestApp wires the envelope over an in-memory chat service and a
// scripted provider. The principal comes from test headers, standing in for the
// auth middleware.
func newAssistantTestApp(t *testing.T, cfg AssistantConfig) *assistantTestApp {
	t.Helper()
	provider := &countingProvider{output: "assistant reply"}
	chat := llm.NewChatService(llm.ChatServiceConfig{
		Store:        llm.NewMemorySessionStore(),
		Orchestrator: llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{provider}, Attempts: 1}),
	})
	cfg.Chat = chat
	env := NewAssistant(cfg)

	app := fiber.New(fiber.Config{ErrorHandler: ErrorHandler})
	app.Use(func(c *fiber.Ctx) error {
		// c.Get returns a string backed by the reusable request buffer; the real
		// auth middleware stores a decoded JWT claim. Clone it so the keys the
		// quota and the proposal store keep outlive the request.
		c.Locals("user_id", strings.Clone(c.Get("X-Test-User")))
		c.Locals("role", c.Get("X-Test-Role"))
		return c.Next()
	})
	app.Post("/assistant/sessions", env.CreateSession)
	app.Get("/assistant/tools", env.ListTools)
	app.Post("/assistant/sessions/:id/turns", env.Turn)
	app.Post("/assistant/sessions/:id/tools/:tool", env.CallTool)
	app.Post("/assistant/confirmations/:token", env.Confirm)

	return &assistantTestApp{app: app, env: env, provider: provider, chat: chat}
}

// openSession persists a session owned by user, the way the client does before
// its first turn.
func (f *assistantTestApp) openSession(t *testing.T, user string) string {
	t.Helper()
	session := &llm.Session{UserID: user, Feature: assistantFeature}
	if err := f.chat.CreateSession(context.Background(), session); err != nil {
		t.Fatalf("create session: %v", err)
	}
	return session.ID
}

func doPostAs(t *testing.T, app *fiber.App, path, body, user, role string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", user)
	req.Header.Set("X-Test-Role", role)
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func doGetAs(t *testing.T, app *fiber.App, path, user, role string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("X-Test-User", user)
	req.Header.Set("X-Test-Role", role)
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func decodeBody[T any](t *testing.T, body string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return value
}

// testTool declares a tool with one required property, optionally destructive
// and role-gated.
func testTool(rec *toolRecorder, name string, destructive bool, roles ...string) AssistantTool {
	return AssistantTool{
		Tool: llm.Tool{
			Schema: llm.ToolSchema{
				Name:        name,
				Description: "test tool",
				Parameters: llm.JSONSchema{
					Type:                 "object",
					Properties:           map[string]llm.JSONSchema{"post_id": {Type: "string"}},
					Required:             []string{"post_id"},
					AdditionalProperties: boolPtr(false),
				},
			},
			Handler: rec.handler,
		},
		Roles:       roles,
		Destructive: destructive,
	}
}

func mustRegistry(t *testing.T, tools ...AssistantTool) *AssistantRegistry {
	t.Helper()
	registry := NewAssistantRegistry()
	for _, tool := range tools {
		if err := registry.Register(tool); err != nil {
			t.Fatalf("register %s: %v", tool.Schema.Name, err)
		}
	}
	return registry
}

func TestAssistantRegistryRejectsNamelessAndDuplicateTools(t *testing.T) {
	registry := NewAssistantRegistry()
	if err := registry.Register(AssistantTool{}); err == nil {
		t.Fatal("a tool without a name was accepted")
	}
	rec := &toolRecorder{}
	if err := registry.Register(testTool(rec, "delete_post", true)); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := registry.Register(testTool(rec, "delete_post", true)); err == nil {
		t.Fatal("a duplicate tool name was accepted")
	}
}

func TestAssistantToolRefusesRoleBeforeRunningTheHandler(t *testing.T) {
	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, testTool(rec, "delete_post", false, "admin"))})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_post", `{"post_id":"p1"}`, "u1", "user")
	if status != http.StatusForbidden {
		t.Fatalf("turn as a role outside the tool's roles: got %d (%s), want 403", status, body)
	}
	if rec.callCount() != 0 {
		t.Fatalf("the tool handler ran %d times for an unauthorized caller", rec.callCount())
	}

	status, body = doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_post", `{"post_id":"p1"}`, "u1", "admin")
	if status != http.StatusOK {
		t.Fatalf("the authorized role: got %d (%s), want 200", status, body)
	}
	if rec.callCount() != 1 {
		t.Fatalf("handler calls = %d, want 1", rec.callCount())
	}
}

func TestAssistantDestructiveToolWaitsForConfirmation(t *testing.T) {
	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, testTool(rec, "delete_post", true))})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_post", `{"post_id":"p1"}`, "u1", "user")
	if status != http.StatusAccepted {
		t.Fatalf("propose: got %d (%s), want 202", status, body)
	}
	proposed := decodeBody[assistantToolCallResponse](t, body)
	if proposed.Status != "proposed" || proposed.Proposal == nil || proposed.Proposal.Token == "" {
		t.Fatalf("propose response %q lacks a proposal token", body)
	}
	if rec.callCount() != 0 {
		t.Fatalf("the destructive handler ran %d times before confirmation", rec.callCount())
	}

	status, body = doPostAs(t, f.app, "/assistant/confirmations/"+proposed.Proposal.Token, "", "u1", "user")
	if status != http.StatusOK {
		t.Fatalf("confirm: got %d (%s), want 200", status, body)
	}
	applied := decodeBody[assistantToolCallResponse](t, body)
	if applied.Status != "executed" || applied.Output != "applied" {
		t.Fatalf("confirm response %q, want the tool output", body)
	}
	if rec.callCount() != 1 {
		t.Fatalf("handler calls after confirmation = %d, want 1", rec.callCount())
	}
	if rec.last != `{"post_id":"p1"}` {
		t.Fatalf("the handler received %q, want the proposed arguments", rec.last)
	}

	status, body = doPostAs(t, f.app, "/assistant/confirmations/"+proposed.Proposal.Token, "", "u1", "user")
	if status != http.StatusNotFound {
		t.Fatalf("re-confirming a spent token: got %d (%s), want 404", status, body)
	}
	if rec.callCount() != 1 {
		t.Fatalf("handler calls after a replayed token = %d, want 1", rec.callCount())
	}
}

func TestAssistantNonDestructiveToolRunsWithoutConfirmation(t *testing.T) {
	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, testTool(rec, "read_post", false))})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/read_post", `{"post_id":"p1"}`, "u1", "user")
	if status != http.StatusOK {
		t.Fatalf("read tool: got %d (%s), want 200", status, body)
	}
	if got := decodeBody[assistantToolCallResponse](t, body); got.Status != "executed" {
		t.Fatalf("status = %q, want executed", got.Status)
	}
	if rec.callCount() != 1 {
		t.Fatalf("handler calls = %d, want 1", rec.callCount())
	}
}

func TestAssistantDestructiveToolRejectsInvalidArgsBeforeProposing(t *testing.T) {
	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, testTool(rec, "delete_post", true))})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_post", `{"post_id":7}`, "u1", "user")
	if status != http.StatusBadRequest {
		t.Fatalf("invalid args: got %d (%s), want 400", status, body)
	}
	if rec.callCount() != 0 {
		t.Fatalf("handler calls = %d, want 0", rec.callCount())
	}
}

func TestAssistantExpiredProposalIsGone(t *testing.T) {
	store := NewAssistantProposalStore(time.Minute)
	now := time.Now()
	store.clock = func() time.Time { return now }

	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{
		Tools:     mustRegistry(t, testTool(rec, "delete_post", true)),
		Proposals: store,
	})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_post", `{"post_id":"p1"}`, "u1", "user")
	if status != http.StatusAccepted {
		t.Fatalf("propose: got %d (%s), want 202", status, body)
	}
	token := decodeBody[assistantToolCallResponse](t, body).Proposal.Token

	now = now.Add(2 * time.Minute)
	status, body = doPostAs(t, f.app, "/assistant/confirmations/"+token, "", "u1", "user")
	if status != http.StatusGone {
		t.Fatalf("confirming an expired proposal: got %d (%s), want 410", status, body)
	}
	if rec.callCount() != 0 {
		t.Fatalf("handler calls = %d, want 0", rec.callCount())
	}
}

func TestAssistantTurnRefusesRoleBeforeCallingTheProvider(t *testing.T) {
	f := newAssistantTestApp(t, AssistantConfig{Roles: []string{"admin"}})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"hi"}`, "u1", "user")
	if status != http.StatusForbidden {
		t.Fatalf("turn as a role outside the envelope's roles: got %d (%s), want 403", status, body)
	}
	if got := f.provider.callCount(); got != 0 {
		t.Fatalf("the provider was called %d times for an unauthorized caller, want 0", got)
	}

	status, body = doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"hi"}`, "u1", "admin")
	if status != http.StatusOK {
		t.Fatalf("turn as an authorized role: got %d (%s), want 200", status, body)
	}
	if got := decodeBody[assistantTurnResponse](t, body).Reply; got != "assistant reply" {
		t.Fatalf("reply = %q, want the provider output", got)
	}
	if got := f.provider.callCount(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestAssistantQuotaIsPerUserAndRefusedWithALimitStatus(t *testing.T) {
	f := newAssistantTestApp(t, AssistantConfig{Quota: NewAssistantQuota(2, time.Minute)})
	first := f.openSession(t, "u1")
	second := f.openSession(t, "u2")

	for turn := 1; turn <= 2; turn++ {
		status, body := doPostAs(t, f.app, "/assistant/sessions/"+first+"/turns", `{"message":"hi"}`, "u1", "user")
		if status != http.StatusOK {
			t.Fatalf("turn %d: got %d (%s), want 200", turn, status, body)
		}
	}

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+first+"/turns", `{"message":"hi"}`, "u1", "user")
	if status != http.StatusTooManyRequests {
		t.Fatalf("turn over the quota: got %d (%s), want 429", status, body)
	}
	refusal := decodeBody[struct {
		Error string `json:"error"`
		Code  string `json:"code"`
		Limit int    `json:"limit"`
	}](t, body)
	if refusal.Code != "quota_exceeded" || refusal.Limit != 2 {
		t.Fatalf("quota refusal %q lacks the stable limit code and ceiling", body)
	}
	if calls := f.provider.callCount(); calls != 2 {
		t.Fatalf("provider calls = %d after a refused turn, want 2", calls)
	}

	// The second user still has its own turns: the counter is per user.
	status, body = doPostAs(t, f.app, "/assistant/sessions/"+second+"/turns", `{"message":"hi"}`, "u2", "user")
	if status != http.StatusOK {
		t.Fatalf("another user's turn: got %d (%s), want 200", status, body)
	}
	if used := f.env.quota.Used("u1"); used != 2 {
		t.Fatalf("u1 used = %d, want 2 (the refusal must not spend a turn)", used)
	}
}

func TestAssistantQuotaWindowRestoresTurns(t *testing.T) {
	quota := NewAssistantQuota(1, time.Minute)
	now := time.Now()
	quota.clock = func() time.Time { return now }

	f := newAssistantTestApp(t, AssistantConfig{Quota: quota})
	session := f.openSession(t, "u1")

	if status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"hi"}`, "u1", "user"); status != http.StatusOK {
		t.Fatalf("first turn: got %d (%s), want 200", status, body)
	}
	if status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"hi"}`, "u1", "user"); status != http.StatusTooManyRequests {
		t.Fatalf("second turn in the same window: got %d (%s), want 429", status, body)
	}

	now = now.Add(2 * time.Minute)
	if status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"hi"}`, "u1", "user"); status != http.StatusOK {
		t.Fatalf("first turn of the next window: got %d (%s), want 200", status, body)
	}
}

func TestAssistantTurnLockRefusesConcurrentTurn(t *testing.T) {
	f := newAssistantTestApp(t, AssistantConfig{})
	f.provider.entered = make(chan struct{}, 1)
	f.provider.release = make(chan struct{})
	session := f.openSession(t, "u1")

	type result struct {
		status int
		body   string
	}
	done := make(chan result, 1)
	go func() {
		status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"first"}`, "u1", "user")
		done <- result{status: status, body: body}
	}()
	<-f.provider.entered // the first turn is inside the provider

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"second"}`, "u1", "user")
	if status != http.StatusConflict {
		t.Fatalf("concurrent turn: got %d (%s), want 409", status, body)
	}
	if code := decodeBody[struct {
		Code string `json:"code"`
	}](t, body).Code; code != "turn_in_progress" {
		t.Fatalf("concurrent turn body %q lacks the turn_in_progress code", body)
	}
	if calls := f.provider.callCount(); calls != 1 {
		t.Fatalf("provider calls = %d while the turn lock held, want 1", calls)
	}

	close(f.provider.release)
	if got := <-done; got.status != http.StatusOK {
		t.Fatalf("the held turn: got %d (%s), want 200", got.status, got.body)
	}

	status, body = doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"third"}`, "u1", "user")
	if status != http.StatusOK {
		t.Fatalf("turn after the lock was released: got %d (%s), want 200", status, body)
	}
}

func TestAssistantMasksAnotherUsersSession(t *testing.T) {
	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, testTool(rec, "read_post", false))})
	session := f.openSession(t, "owner")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/turns", `{"message":"hi"}`, "intruder", "user")
	if status != http.StatusNotFound {
		t.Fatalf("turn on a foreign session: got %d (%s), want 404", status, body)
	}
	status, body = doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/read_post", `{"post_id":"p1"}`, "intruder", "user")
	if status != http.StatusNotFound {
		t.Fatalf("tool call on a foreign session: got %d (%s), want 404", status, body)
	}
	if rec.callCount() != 0 {
		t.Fatalf("handler calls = %d, want 0", rec.callCount())
	}
	if f.env.turns.Busy(session) {
		t.Fatal("a refused turn left the turn lock held")
	}
}

func TestAssistantExposesOnlyTheToolsTheCallerMayInvoke(t *testing.T) {
	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t,
		testTool(rec, "read_post", false),
		testTool(rec, "delete_post", true, "admin"),
	)})

	status, body := doGetAs(t, f.app, "/assistant/tools", "u1", "user")
	if status != http.StatusOK {
		t.Fatalf("list tools: got %d (%s), want 200", status, body)
	}
	exposed := decodeBody[struct {
		Tools []assistantToolView `json:"tools"`
	}](t, body)
	if len(exposed.Tools) != 1 || exposed.Tools[0].Name != "read_post" {
		t.Fatalf("a plain user saw %+v, want only read_post", exposed.Tools)
	}

	status, body = doGetAs(t, f.app, "/assistant/tools", "u1", "admin")
	if status != http.StatusOK {
		t.Fatalf("list tools as admin: got %d (%s), want 200", status, body)
	}
	exposed = decodeBody[struct {
		Tools []assistantToolView `json:"tools"`
	}](t, body)
	if len(exposed.Tools) != 2 {
		t.Fatalf("admin saw %d tools, want 2", len(exposed.Tools))
	}
	if !exposed.Tools[1].Destructive {
		t.Fatal("the destructive flag is missing from the exposed catalog")
	}
}

func TestAssistantTurnOnAnOpenedSession(t *testing.T) {
	f := newAssistantTestApp(t, AssistantConfig{})

	status, body := doPostAs(t, f.app, "/assistant/sessions", `{"resource_type":"blog_post","resource_id":"p1","title":"Draft"}`, "u1", "user")
	if status != http.StatusCreated {
		t.Fatalf("create session: got %d (%s), want 201", status, body)
	}
	session := decodeBody[llm.Session](t, body)
	if session.ID == "" || session.UserID != "u1" || session.Feature != assistantFeature {
		t.Fatalf("created session %+v, want the caller as owner and the assistant feature", session)
	}

	status, body = doPostAs(t, f.app, "/assistant/sessions/"+session.ID+"/turns", `{"message":"hi"}`, "u1", "user")
	if status != http.StatusOK {
		t.Fatalf("turn on the opened session: got %d (%s), want 200", status, body)
	}
}

func TestAssistantProposalStoreIsOneShotAndPerInstance(t *testing.T) {
	store := NewAssistantProposalStore(time.Minute)
	proposal, err := store.Issue(AssistantProposal{Tool: "delete_post", SessionID: "s1", Arguments: json.RawMessage(`{"post_id":"p1"}`)})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if proposal.Token == "" || !proposal.ExpiresAt.After(time.Now()) {
		t.Fatalf("issued proposal %+v lacks a live token", proposal)
	}

	consumed, err := store.Consume(proposal.Token)
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if consumed.Tool != "delete_post" || string(consumed.Arguments) != `{"post_id":"p1"}` {
		t.Fatalf("consume returned %+v, want the issued call", consumed)
	}
	if _, err := store.Consume(proposal.Token); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second consume error = %v, want domain.ErrNotFound", err)
	}

	other := NewAssistantProposalStore(time.Minute)
	if _, err := other.Consume(proposal.Token); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a token from another store: error = %v, want domain.ErrNotFound", err)
	}
}

// fakeBlogRepo records the calls the shipped blog tools make.
type fakeBlogRepo struct {
	mu      sync.Mutex
	posts   []domain.BlogPost
	deleted []string
}

func (r *fakeBlogRepo) FindBySlug(context.Context, string) (*domain.BlogPost, error) {
	return nil, domain.ErrNotFound
}

func (r *fakeBlogRepo) FindByID(context.Context, string) (*domain.BlogPost, error) {
	return nil, domain.ErrNotFound
}

func (r *fakeBlogRepo) List(_ context.Context, status string, _, limit int) ([]domain.BlogPost, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var matched []domain.BlogPost
	for _, post := range r.posts {
		if status == "" || post.Status == status {
			matched = append(matched, post)
		}
	}
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, len(matched), nil
}

func (r *fakeBlogRepo) Create(context.Context, *domain.BlogPost) error { return nil }
func (r *fakeBlogRepo) Update(context.Context, *domain.BlogPost) error { return nil }

func (r *fakeBlogRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted = append(r.deleted, id)
	return nil
}

func (r *fakeBlogRepo) deletedIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.deleted...)
}

// The shipped catalog declares its schemas by hand: this is the check that the
// declaration still matches the Go type the handler reads.
func TestBlogAssistantToolsMatchTheirTypedHandlers(t *testing.T) {
	set := blogToolset{posts: &fakeBlogRepo{}}
	handlers := map[string]any{
		"list_blog_posts":  set.ListBlogPosts,
		"delete_blog_post": set.DeleteBlogPost,
	}

	tools := NewBlogAssistantTools(&fakeBlogRepo{})
	if len(tools) != len(handlers) {
		t.Fatalf("catalog has %d tools, the parity check knows %d", len(tools), len(handlers))
	}
	for _, tool := range tools {
		handler, ok := handlers[tool.Schema.Name]
		if !ok {
			t.Fatalf("tool %q has no typed handler to check against", tool.Schema.Name)
		}
		if err := llm.CheckToolParity(tool.Schema, handler); err != nil {
			t.Fatalf("tool %q drifted from its handler: %v", tool.Schema.Name, err)
		}
	}
}

func TestBlogAssistantToolsKeepDeleteBehindTheConfirmationGate(t *testing.T) {
	posts := &fakeBlogRepo{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, NewBlogAssistantTools(posts)...)})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_blog_post", `{"id":"p1"}`, "u1", "admin")
	if status != http.StatusAccepted {
		t.Fatalf("propose delete: got %d (%s), want 202", status, body)
	}
	token := decodeBody[assistantToolCallResponse](t, body).Proposal.Token
	if deleted := posts.deletedIDs(); len(deleted) != 0 {
		t.Fatalf("the post was deleted before confirmation: %v", deleted)
	}

	status, body = doPostAs(t, f.app, "/assistant/confirmations/"+token, "", "u1", "admin")
	if status != http.StatusOK {
		t.Fatalf("confirm delete: got %d (%s), want 200", status, body)
	}
	if got := decodeBody[assistantToolCallResponse](t, body); got.Output != "deleted blog post p1" {
		t.Fatalf("confirm output = %q", got.Output)
	}
	if deleted := posts.deletedIDs(); len(deleted) != 1 || deleted[0] != "p1" {
		t.Fatalf("deleted %v, want exactly p1", deleted)
	}
}

func TestBlogAssistantToolsExposeDeleteOnlyToAdmins(t *testing.T) {
	posts := &fakeBlogRepo{posts: []domain.BlogPost{{ID: "p1", Title: "Hello", Status: "draft"}}}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, NewBlogAssistantTools(posts)...)})
	session := f.openSession(t, "u1")

	status, body := doGetAs(t, f.app, "/assistant/tools", "u1", "operator")
	if status != http.StatusOK {
		t.Fatalf("list tools: got %d (%s), want 200", status, body)
	}
	exposed := decodeBody[struct {
		Tools []assistantToolView `json:"tools"`
	}](t, body)
	if len(exposed.Tools) != 1 || exposed.Tools[0].Name != "list_blog_posts" {
		t.Fatalf("an operator saw %+v, want only list_blog_posts", exposed.Tools)
	}

	status, body = doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_blog_post", `{"id":"p1"}`, "u1", "operator")
	if status != http.StatusForbidden {
		t.Fatalf("operator deleting a post: got %d (%s), want 403", status, body)
	}

	status, body = doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/list_blog_posts", `{"limit":1}`, "u1", "operator")
	if status != http.StatusOK {
		t.Fatalf("list posts: got %d (%s), want 200", status, body)
	}
	if output := decodeBody[assistantToolCallResponse](t, body).Output; !strings.Contains(output, `[draft] "Hello"`) {
		t.Fatalf("list output %q lacks the post", output)
	}
}

func TestBlogDeleteConfirmationRechecksTheRoleBeforeApplying(t *testing.T) {
	posts := &fakeBlogRepo{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, NewBlogAssistantTools(posts)...)})
	session := f.openSession(t, "u1")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_blog_post", `{"id":"p1"}`, "u1", "admin")
	if status != http.StatusAccepted {
		t.Fatalf("propose delete: got %d (%s), want 202", status, body)
	}
	token := decodeBody[assistantToolCallResponse](t, body).Proposal.Token

	// The role a proposal was made with is re-checked at confirmation time: a
	// caller who lost it cannot apply the call.
	status, body = doPostAs(t, f.app, "/assistant/confirmations/"+token, "", "u1", "operator")
	if status != http.StatusForbidden {
		t.Fatalf("confirm without the tool's role: got %d (%s), want 403", status, body)
	}
	if deleted := posts.deletedIDs(); len(deleted) != 0 {
		t.Fatalf("a refused confirmation applied the call: %v", deleted)
	}
}

func TestAssistantConfirmRejectsAnotherUsersToken(t *testing.T) {
	rec := &toolRecorder{}
	f := newAssistantTestApp(t, AssistantConfig{Tools: mustRegistry(t, testTool(rec, "delete_post", true))})
	session := f.openSession(t, "owner")

	status, body := doPostAs(t, f.app, "/assistant/sessions/"+session+"/tools/delete_post", `{"post_id":"p1"}`, "owner", "user")
	if status != http.StatusAccepted {
		t.Fatalf("propose: got %d (%s), want 202", status, body)
	}
	token := decodeBody[assistantToolCallResponse](t, body).Proposal.Token

	status, body = doPostAs(t, f.app, "/assistant/confirmations/"+token, "", "intruder", "user")
	if status != http.StatusNotFound {
		t.Fatalf("a stranger confirming another user's proposal: got %d (%s), want 404", status, body)
	}
	if rec.callCount() != 0 {
		t.Fatalf("handler calls = %d, want 0", rec.callCount())
	}
}

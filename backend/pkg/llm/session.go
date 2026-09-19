package llm

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Session is a persisted chat session, optionally bound to a resource (a blog
// post, an order, …) through its context provider.
type Session struct {
	ID           string
	UserID       string
	Feature      string
	ResourceType string
	ResourceID   string
	Title        string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ChatMessage is one persisted turn of a session.
type ChatMessage struct {
	ID        string
	SessionID string
	Role      Role
	Content   string
	CreatedAt time.Time
}

// SessionStore persists sessions and messages. A reload reads them back.
type SessionStore interface {
	CreateSession(ctx context.Context, s *Session) error
	Session(ctx context.Context, id string) (*Session, error)
	AppendMessage(ctx context.Context, m *ChatMessage) error
	Messages(ctx context.Context, sessionID string) ([]ChatMessage, error)
}

// Moderator decides whether content may be persisted. It returns a
// *BlockedError (ErrBlocked) to reject.
type Moderator interface {
	Moderate(ctx context.Context, feature, content string) error
}

// AllowAll is the permissive moderator used when no policy is configured.
type AllowAll struct{}

// Moderate implements Moderator.
func (AllowAll) Moderate(context.Context, string, string) error { return nil }

// BlocklistModerator rejects content containing any configured term. The match
// is case-insensitive.
type BlocklistModerator struct {
	Terms []string
}

// Moderate implements Moderator.
func (m BlocklistModerator) Moderate(_ context.Context, _, content string) error {
	lower := strings.ToLower(content)
	for _, term := range m.Terms {
		if term != "" && strings.Contains(lower, strings.ToLower(term)) {
			return &BlockedError{Reason: "content violates policy"}
		}
	}
	return nil
}

// ChatService runs moderated, persisted chat: it blocks violating input before
// persisting it, persists the exchange, and attributes the call's usage.
type ChatServiceConfig struct {
	Store        SessionStore
	Moderator    Moderator
	Orchestrator *Orchestrator
	Config       *ConfigManager
	// Clock stamps messages. Nil means time.Now.
	Clock func() time.Time
}

// ChatService is the chat orchestrator.
type ChatService struct {
	store    SessionStore
	moderate Moderator
	orch     *Orchestrator
	config   *ConfigManager
	clock    func() time.Time
}

// NewChatService builds a ChatService.
func NewChatService(cfg ChatServiceConfig) *ChatService {
	moderator := cfg.Moderator
	if moderator == nil {
		moderator = AllowAll{}
	}
	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	return &ChatService{store: cfg.Store, moderate: moderator, orch: cfg.Orchestrator, config: cfg.Config, clock: clock}
}

// CreateSession persists a new session bound to a resource.
func (s *ChatService) CreateSession(ctx context.Context, session *Session) error {
	if session.ID == "" {
		session.ID = uuid.NewString()
	}
	now := s.clock()
	if session.CreatedAt.IsZero() {
		session.CreatedAt = now
	}
	session.UpdatedAt = now
	return s.store.CreateSession(ctx, session)
}

// History reads back a session and its messages after a reload.
func (s *ChatService) History(ctx context.Context, sessionID string) (*Session, []ChatMessage, error) {
	session, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	msgs, err := s.store.Messages(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].CreatedAt.Before(msgs[j].CreatedAt) })
	return session, msgs, nil
}

// Send moderates the input, persists it, completes the model, moderates the
// output and persists the reply. Blocked content is never persisted.
func (s *ChatService) Send(ctx context.Context, sessionID, input string) (ChatMessage, error) {
	session, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return ChatMessage{}, err
	}
	if err := s.moderate.Moderate(ctx, session.Feature, input); err != nil {
		return ChatMessage{}, err
	}
	userMsg := &ChatMessage{ID: uuid.NewString(), SessionID: sessionID, Role: RoleUser, Content: input, CreatedAt: s.clock()}
	if err := s.store.AppendMessage(ctx, userMsg); err != nil {
		return ChatMessage{}, err
	}

	history, err := s.store.Messages(ctx, sessionID)
	if err != nil {
		return ChatMessage{}, err
	}
	req := s.buildRequest(session, history)
	resp, err := s.orch.Complete(ctx, req)
	if err != nil {
		return ChatMessage{}, err
	}
	if err := s.moderate.Moderate(ctx, session.Feature, resp.Output); err != nil {
		return ChatMessage{}, err
	}
	reply := ChatMessage{ID: uuid.NewString(), SessionID: sessionID, Role: RoleAssistant, Content: resp.Output, CreatedAt: s.clock()}
	if err := s.store.AppendMessage(ctx, &reply); err != nil {
		return ChatMessage{}, err
	}
	return reply, nil
}

func (s *ChatService) buildRequest(session *Session, history []ChatMessage) Request {
	req := Request{UserID: session.UserID, Feature: session.Feature}
	var system string
	if s.config != nil {
		cfg := s.config.Get(session.Feature)
		req.Model = cfg.Model
		req.Temperature = cfg.Temperature
		req.MaxTokens = cfg.MaxTokens
		system = cfg.SystemPrompt
	}
	if system != "" {
		req.Messages = append(req.Messages, Message{Role: RoleSystem, Content: system})
	}
	for _, m := range history {
		req.Messages = append(req.Messages, Message{Role: m.Role, Content: m.Content})
	}
	return req
}

// MemorySessionStore is an in-memory SessionStore for tests and single-process
// deployments without a database.
type MemorySessionStore struct {
	mu       sync.Mutex
	sessions map[string]Session
	messages map[string][]ChatMessage
}

// NewMemorySessionStore builds an empty in-memory store.
func NewMemorySessionStore() *MemorySessionStore {
	return &MemorySessionStore{sessions: map[string]Session{}, messages: map[string][]ChatMessage{}}
}

// CreateSession implements SessionStore.
func (s *MemorySessionStore) CreateSession(_ context.Context, session *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[session.ID]; ok {
		return errors.New("llm: session already exists")
	}
	s.sessions[session.ID] = *session
	return nil
}

// Session implements SessionStore.
func (s *MemorySessionStore) Session(_ context.Context, id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[id]
	if !ok {
		return nil, errors.New("llm: session not found")
	}
	return &session, nil
}

// AppendMessage implements SessionStore.
func (s *MemorySessionStore) AppendMessage(_ context.Context, m *ChatMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages[m.SessionID] = append(s.messages[m.SessionID], *m)
	return nil
}

// Messages implements SessionStore.
func (s *MemorySessionStore) Messages(_ context.Context, sessionID string) ([]ChatMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ChatMessage(nil), s.messages[sessionID]...), nil
}

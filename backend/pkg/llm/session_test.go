package llm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/afa/blueprint/backend/pkg/llm"
)

func newChatService(t *testing.T, store llm.SessionStore, provider llm.Provider) *llm.ChatService {
	t.Helper()
	return llm.NewChatService(llm.ChatServiceConfig{
		Store:        store,
		Moderator:    llm.BlocklistModerator{Terms: []string{"forbidden"}},
		Orchestrator: llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{provider}}),
	})
}

func mustCreateSession(t *testing.T, svc *llm.ChatService, feature string) *llm.Session {
	t.Helper()
	session := &llm.Session{UserID: "user-1", Feature: feature, ResourceType: "blog_post", ResourceID: "post-9"}
	if err := svc.CreateSession(context.Background(), session); err != nil {
		t.Fatalf("create session: %v", err)
	}
	return session
}

func TestChatService_BlockedInputIsNeverPersisted(t *testing.T) {
	store := llm.NewMemorySessionStore()
	svc := newChatService(t, store, &fakeProvider{id: "fake"})
	session := mustCreateSession(t, svc, "blog")

	if _, err := svc.Send(context.Background(), session.ID, "please write something forbidden"); !errors.Is(err, llm.ErrBlocked) {
		t.Fatalf("expected ErrBlocked, got %v", err)
	}
	_, msgs, err := svc.History(context.Background(), session.ID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(msgs) != 0 {
		t.Fatalf("blocked input was persisted: %+v", msgs)
	}
}

func TestChatService_BlockedOutputIsNotPersistedButTheInputIs(t *testing.T) {
	store := llm.NewMemorySessionStore()
	provider := &fakeProvider{id: "fake", completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{Output: "this reply is forbidden"}, nil
	}}
	svc := newChatService(t, store, provider)
	session := mustCreateSession(t, svc, "blog")

	if _, err := svc.Send(context.Background(), session.ID, "a clean question"); !errors.Is(err, llm.ErrBlocked) {
		t.Fatalf("expected ErrBlocked, got %v", err)
	}
	_, msgs, err := svc.History(context.Background(), session.ID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Role != llm.RoleUser {
		t.Fatalf("only the user turn should be persisted, got %+v", msgs)
	}
}

func TestChatService_SessionAndMessagesSurviveAReload(t *testing.T) {
	store := llm.NewMemorySessionStore()
	provider := &fakeProvider{id: "fake", completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{Output: "the answer"}, nil
	}}
	svc := newChatService(t, store, provider)
	session := mustCreateSession(t, svc, "blog")
	if _, err := svc.Send(context.Background(), session.ID, "the question"); err != nil {
		t.Fatalf("send: %v", err)
	}

	// A fresh service over the same store is what a process reload looks like.
	reloaded := newChatService(t, store, provider)
	gotSession, msgs, err := reloaded.History(context.Background(), session.ID)
	if err != nil {
		t.Fatalf("history after reload: %v", err)
	}
	if gotSession.ResourceID != "post-9" || gotSession.Feature != "blog" {
		t.Fatalf("session did not survive the reload: %+v", gotSession)
	}
	if len(msgs) != 2 || msgs[0].Content != "the question" || msgs[1].Content != "the answer" {
		t.Fatalf("messages did not survive the reload: %+v", msgs)
	}
	if msgs[0].Role != llm.RoleUser || msgs[1].Role != llm.RoleAssistant {
		t.Fatalf("roles were not preserved: %+v", msgs)
	}
}

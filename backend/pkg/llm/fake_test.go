package llm_test

import (
	"context"
	"sync"

	"github.com/afa/blueprint/backend/pkg/llm"
)

// fakeProvider is a scripted Provider: each field records what the test wants
// it to do, and the counters prove how the orchestrator routed to it.
type fakeProvider struct {
	id         string
	acceptsPII bool

	mu       sync.Mutex
	complete int
	stream   int
	requests []llm.Request

	completeFn func(ctx context.Context, req llm.Request, attempt int) (llm.Response, error)
	streamFn   func(ctx context.Context, req llm.Request, attempt int) (llm.Stream, error)
}

func (f *fakeProvider) ID() string       { return f.id }
func (f *fakeProvider) AcceptsPII() bool { return f.acceptsPII }

func (f *fakeProvider) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	f.mu.Lock()
	f.complete++
	attempt := f.complete
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	if f.completeFn == nil {
		return llm.Response{Provider: f.id, Model: req.Model, Output: "ok"}, nil
	}
	return f.completeFn(ctx, req, attempt)
}

func (f *fakeProvider) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	f.mu.Lock()
	f.stream++
	attempt := f.stream
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	if f.streamFn == nil {
		return llm.NewSliceStream(llm.Event{Type: llm.EventDone}), nil
	}
	return f.streamFn(ctx, req, attempt)
}

func (f *fakeProvider) completeCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.complete
}

func (f *fakeProvider) streamCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stream
}

func (f *fakeProvider) gotPIIRequest() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if r.PII {
			return true
		}
	}
	return false
}

func req() llm.Request {
	return llm.Request{
		UserID:  "user-1",
		Feature: "blog",
		Model:   "gpt-4o-mini",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "hello"},
		},
	}
}

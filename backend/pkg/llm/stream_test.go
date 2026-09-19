package llm_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/pkg/httpx"
	"github.com/afa/blueprint/backend/pkg/llm"
)

// recvWithin fails the test if Recv does not return within d, so a provider that
// buffers the whole response instead of streaming cannot silently hang the suite.
func recvWithin(t *testing.T, s llm.Stream, d time.Duration) llm.Event {
	t.Helper()
	type result struct {
		ev  llm.Event
		err error
	}
	ch := make(chan result, 1)
	go func() {
		ev, err := s.Recv()
		ch <- result{ev, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("recv: %v", r.err)
		}
		return r.ev
	case <-time.After(d):
		t.Fatal("Recv did not return in time: the stream was buffered instead of delivered incrementally")
		return llm.Event{}
	}
}

func TestOpenAIProvider_StreamsChunksAsTheProviderFlushesThem(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
		flusher.Flush()
		<-release // hold the rest of the body until the client got the first chunk
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	provider := llm.NewOpenAIProvider(llm.OpenAIProviderConfig{
		Name:    "local",
		BaseURL: srv.URL,
		Model:   "gpt-4o-mini",
		Client:  httpx.New(httpx.Options{Name: "local"}),
	})
	stream, err := provider.Stream(context.Background(), req())
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer func() { _ = stream.Close() }()

	first := recvWithin(t, stream, 3*time.Second)
	if first.Type != llm.EventToken || first.Text != "Hel" {
		t.Fatalf("expected the first flushed chunk, got %+v", first)
	}

	close(release)

	second := recvWithin(t, stream, 3*time.Second)
	if second.Type != llm.EventToken || second.Text != "lo" {
		t.Fatalf("expected the second chunk, got %+v", second)
	}
	done := recvWithin(t, stream, 3*time.Second)
	if done.Type != llm.EventDone {
		t.Fatalf("expected done, got %+v", done)
	}
	if done.Usage.PromptTokens != 7 || done.Usage.CompletionTokens != 3 {
		t.Fatalf("expected the streamed usage, got %+v", done.Usage)
	}
}

// roundTripFunc lets a test stand in for the network and capture the URL.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOpenAIProvider_UsesInjectedBaseURLAndTransport(t *testing.T) {
	var gotURL string
	body := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	provider := llm.NewOpenAIProvider(llm.OpenAIProviderConfig{
		Name:    "recorded",
		BaseURL: "https://llm.internal/v1/",
		APIKey:  "secret",
		Model:   "gpt-4o-mini",
		Client:  httpx.New(httpx.Options{Name: "recorded", Transport: transport}),
	})

	stream, err := provider.Stream(context.Background(), req())
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	out, _, err := llm.Collect(stream)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if out != "ok" {
		t.Fatalf("expected recorded output, got %q", out)
	}
	if gotURL != "https://llm.internal/v1/chat/completions" {
		t.Fatalf("provider did not use the injected base URL: %s", gotURL)
	}
}

func TestOrchestrator_StreamOpeningIsRetriedAndFallsBack(t *testing.T) {
	unavailable := &fakeProvider{id: "down", streamFn: func(context.Context, llm.Request, int) (llm.Stream, error) {
		return nil, errors.New("502")
	}}
	healthy := &fakeProvider{id: "up", streamFn: func(context.Context, llm.Request, int) (llm.Stream, error) {
		return llm.NewSliceStream(llm.Event{Type: llm.EventToken, Text: "hi"}, llm.Event{Type: llm.EventDone}), nil
	}}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{unavailable, healthy}})

	stream, err := orch.Stream(context.Background(), req())
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	out, _, err := llm.Collect(stream)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if out != "hi" {
		t.Fatalf("expected output from the healthy provider, got %q", out)
	}
	if unavailable.streamCalls() != 2 {
		t.Fatalf("expected the failing open to be retried, got %d calls", unavailable.streamCalls())
	}
}

func TestOrchestrator_MidStreamErrorIsNotRetriedNorReplayed(t *testing.T) {
	broken := &fakeProvider{id: "broken", streamFn: func(context.Context, llm.Request, int) (llm.Stream, error) {
		return llm.NewSliceStream(
			llm.Event{Type: llm.EventToken, Text: "already sent"},
			llm.Event{Type: llm.EventError, Err: errors.New("connection reset")},
		), nil
	}}
	sibling := &fakeProvider{id: "sibling", streamFn: func(context.Context, llm.Request, int) (llm.Stream, error) {
		return llm.NewSliceStream(llm.Event{Type: llm.EventDone}), nil
	}}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{broken, sibling}})

	stream, err := orch.Stream(context.Background(), req())
	if err != nil {
		t.Fatalf("stream open should have succeeded: %v", err)
	}
	out, _, err := llm.Collect(stream)
	if err == nil {
		t.Fatal("expected the mid-stream error to surface")
	}
	if out != "already sent" {
		t.Fatalf("emitted text must not be replayed or lost, got %q", out)
	}
	if broken.streamCalls() != 1 {
		t.Fatalf("a mid-stream failure must not be retried, got %d opens", broken.streamCalls())
	}
	if sibling.streamCalls() != 0 {
		t.Fatalf("a mid-stream failure must not fail over and duplicate text, sibling opened %d times", sibling.streamCalls())
	}
}

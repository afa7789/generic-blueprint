package llm_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/pkg/llm"
)

func TestOrchestrator_FallsBackToNextProviderInOrder(t *testing.T) {
	down := &fakeProvider{id: "down", completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{}, errors.New("provider down")
	}}
	up := &fakeProvider{id: "up", completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{Model: "gpt-4o-mini", Output: "from up"}, nil
	}}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{down, up}})

	resp, err := orch.Complete(context.Background(), req())
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if resp.Provider != "up" || resp.Output != "from up" {
		t.Fatalf("expected fallback to the second provider, got %+v", resp)
	}
	if got := down.completeCalls(); got != 2 {
		t.Fatalf("expected 2 attempts on the failing provider, got %d", got)
	}
	if got := up.completeCalls(); got != 1 {
		t.Fatalf("expected 1 attempt on the healthy provider, got %d", got)
	}
}

func TestOrchestrator_OrderIsConfigurable(t *testing.T) {
	first := &fakeProvider{id: "first", completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{Output: "first"}, nil
	}}
	preferred := &fakeProvider{id: "preferred", completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{Output: "preferred"}, nil
	}}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{
		Providers: []llm.Provider{first, preferred},
		Order:     []string{"preferred", "first"},
	})

	resp, err := orch.Complete(context.Background(), req())
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if resp.Provider != "preferred" {
		t.Fatalf("expected the configured order to win, got %s", resp.Provider)
	}
	if first.completeCalls() != 0 {
		t.Fatal("the later provider was called before the preferred one")
	}
}

func TestOrchestrator_PIIRequestNeverReachesNonPIIProvider(t *testing.T) {
	strict := &fakeProvider{id: "no-pii", acceptsPII: false}
	open := &fakeProvider{id: "pii-ok", acceptsPII: true, completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{Output: "handled"}, nil
	}}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{strict, open}})

	pii := req()
	pii.PII = true
	resp, err := orch.Complete(context.Background(), pii)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if resp.Provider != "pii-ok" {
		t.Fatalf("expected the PII-capable provider, got %s", resp.Provider)
	}
	if strict.completeCalls() != 0 {
		t.Fatalf("a PII request reached a provider that does not accept PII (%d calls)", strict.completeCalls())
	}
	if strict.gotPIIRequest() {
		t.Fatal("a PII request was handed to a provider that does not accept PII")
	}
}

func TestOrchestrator_PIIRequestWithoutPIIProviderFails(t *testing.T) {
	strict := &fakeProvider{id: "no-pii", acceptsPII: false}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{strict}})

	pii := req()
	pii.PII = true
	if _, err := orch.Complete(context.Background(), pii); !errors.Is(err, llm.ErrNoProvider) {
		t.Fatalf("expected ErrNoProvider, got %v", err)
	}
	if strict.completeCalls() != 0 {
		t.Fatal("the PII request was sent anyway")
	}
}

func TestOrchestrator_RetriesPerProviderBeforeFallingBack(t *testing.T) {
	flaky := &fakeProvider{id: "flaky", completeFn: func(_ context.Context, _ llm.Request, attempt int) (llm.Response, error) {
		if attempt == 1 {
			return llm.Response{}, errors.New("transient")
		}
		return llm.Response{Output: "recovered"}, nil
	}}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{Providers: []llm.Provider{flaky}, Attempts: 2})

	resp, err := orch.Complete(context.Background(), req())
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if resp.Output != "recovered" || flaky.completeCalls() != 2 {
		t.Fatalf("expected recovery on the retry, got %+v with %d calls", resp, flaky.completeCalls())
	}
}

func TestOrchestrator_RecordsUsageWhenPricingIsKnown(t *testing.T) {
	clock := func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	store := llm.NewMemoryUsageStore()
	provider := &fakeProvider{id: "fake", completeFn: func(context.Context, llm.Request, int) (llm.Response, error) {
		return llm.Response{Model: "gpt-4o-mini", Output: "hi", Usage: llm.Usage{PromptTokens: 2000, CompletionTokens: 1000}}, nil
	}}
	orch := llm.NewOrchestrator(llm.OrchestratorConfig{
		Providers: []llm.Provider{provider},
		Usage:     store,
		Clock:     clock,
	})

	if _, err := orch.Complete(context.Background(), req()); err != nil {
		t.Fatalf("complete: %v", err)
	}

	aggs, err := store.Aggregate(context.Background(), clock().Add(-time.Hour), clock().Add(time.Hour))
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if len(aggs) != 1 {
		t.Fatalf("expected one aggregate, got %d", len(aggs))
	}
	agg := aggs[0]
	if agg.Feature != "blog" || agg.Calls != 1 || agg.PromptTokens != 2000 || agg.CompletionTokens != 1000 {
		t.Fatalf("unexpected aggregate %+v", agg)
	}
	// gpt-4o-mini: $0.00015/1K input + $0.0006/1K output.
	const want = 2*0.00015 + 1*0.0006
	if diff := agg.CostUSD - want; diff > 1e-12 || diff < -1e-12 {
		t.Fatalf("expected cost %.6f, got %.6f", want, agg.CostUSD)
	}
}

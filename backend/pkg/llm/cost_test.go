package llm_test

import (
	"context"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/pkg/llm"
)

func TestPricing_CostOfAKnownUsageTuple(t *testing.T) {
	pricing := llm.NewPricing(map[string]llm.ModelPrice{
		"test-model": {InputPer1K: 1.5, OutputPer1K: 6.0},
	})

	got := pricing.Cost("test-model", llm.Usage{PromptTokens: 200, CompletionTokens: 100})
	// 200/1000 * 1.5 + 100/1000 * 6.0 = 0.3 + 0.6
	if diff := got - 0.9; diff > 1e-12 || diff < -1e-12 {
		t.Fatalf("expected 0.9 USD, got %v", got)
	}
	if unknown := pricing.Cost("missing", llm.Usage{PromptTokens: 999}); unknown != 0 {
		t.Fatalf("an unpriced model must cost zero, got %v", unknown)
	}
}

func TestMemoryUsageStore_AggregatesByFeatureAndPeriod(t *testing.T) {
	store := llm.NewMemoryUsageStore()
	jan := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	feb := time.Date(2026, 2, 15, 12, 0, 0, 0, time.UTC)
	mustRecord := func(feature string, at time.Time, cost float64) {
		t.Helper()
		err := store.Record(context.Background(), llm.UsageRecord{
			UserID: "u1", Feature: feature, Provider: "fake", Model: "m",
			Usage: llm.Usage{PromptTokens: 10, CompletionTokens: 5}, CostUSD: cost, At: at,
		})
		if err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	mustRecord("blog", jan, 0.001)
	mustRecord("blog", jan.Add(time.Hour), 0.002)
	mustRecord("chat", jan, 0.004)
	mustRecord("blog", feb, 9.0) // outside the January window

	aggs, err := store.Aggregate(context.Background(),
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if len(aggs) != 2 {
		t.Fatalf("expected 2 features, got %d (%+v)", len(aggs), aggs)
	}
	byFeature := map[string]llm.UsageAggregate{}
	for _, a := range aggs {
		byFeature[a.Feature] = a
	}
	blog := byFeature["blog"]
	if blog.Calls != 2 || blog.PromptTokens != 20 || blog.CompletionTokens != 10 {
		t.Fatalf("unexpected blog aggregate %+v", blog)
	}
	if diff := blog.CostUSD - 0.003; diff > 1e-12 || diff < -1e-12 {
		t.Fatalf("expected blog cost 0.003, got %v", blog.CostUSD)
	}
	if byFeature["chat"].CostUSD != 0.004 {
		t.Fatalf("unexpected chat aggregate %+v", byFeature["chat"])
	}
}

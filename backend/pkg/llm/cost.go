package llm

import (
	"context"
	"fmt"
	"time"
)

// ModelPrice is the price of one model in USD per 1,000 tokens.
type ModelPrice struct {
	InputPer1K  float64
	OutputPer1K float64
}

// Pricing resolves the price of a model and computes the cost of a Usage. An
// unknown model costs zero, so an unpriced model never breaks a call.
type Pricing struct {
	models map[string]ModelPrice
}

// DefaultPricing returns the price list shipped with the code. A feature
// override can point at a model missing from this list; the call still runs and
// its usage is recorded at zero cost.
func DefaultPricing() *Pricing {
	return NewPricing(map[string]ModelPrice{
		"gpt-4o-mini":      {InputPer1K: 0.00015, OutputPer1K: 0.0006},
		"gpt-4o":           {InputPer1K: 0.0025, OutputPer1K: 0.01},
		"claude-3-5-haiku": {InputPer1K: 0.0008, OutputPer1K: 0.004},
	})
}

// NewPricing builds a Pricing from a price list.
func NewPricing(models map[string]ModelPrice) *Pricing {
	m := make(map[string]ModelPrice, len(models))
	for k, v := range models {
		m[k] = v
	}
	return &Pricing{models: m}
}

// Cost returns the USD cost of usage on model.
func (p *Pricing) Cost(model string, u Usage) float64 {
	if p == nil {
		return 0
	}
	price, ok := p.models[model]
	if !ok {
		return 0
	}
	return float64(u.PromptTokens)/1000*price.InputPer1K +
		float64(u.CompletionTokens)/1000*price.OutputPer1K
}

// UsageRecord is one accounted LLM call.
type UsageRecord struct {
	UserID   string
	Feature  string
	Provider string
	Model    string
	Usage    Usage
	CostUSD  float64
	At       time.Time
}

// UsageAggregate is the usage of one feature over a period.
type UsageAggregate struct {
	Feature          string
	Calls            int
	PromptTokens     int
	CompletionTokens int
	CostUSD          float64
}

// UsageRecorder persists one accounted call.
type UsageRecorder interface {
	Record(ctx context.Context, rec UsageRecord) error
}

// UsageStore is the queryable usage ledger.
type UsageStore interface {
	UsageRecorder
	// Aggregate sums usage per feature for records in [from, to).
	Aggregate(ctx context.Context, from, to time.Time) ([]UsageAggregate, error)
}

// NopRecorder drops every record. It is the zero-cost default when no ledger is
// configured.
type NopRecorder struct{}

// Record implements UsageRecorder.
func (NopRecorder) Record(context.Context, UsageRecord) error { return nil }

// MemoryUsageStore is an in-memory UsageStore used by tests and by deployments
// without a database.
type MemoryUsageStore struct {
	records []UsageRecord
}

// NewMemoryUsageStore builds an empty in-memory ledger.
func NewMemoryUsageStore() *MemoryUsageStore { return &MemoryUsageStore{} }

// Record appends a usage record.
func (s *MemoryUsageStore) Record(_ context.Context, rec UsageRecord) error {
	s.records = append(s.records, rec)
	return nil
}

// Aggregate sums the records in [from, to) per feature.
func (s *MemoryUsageStore) Aggregate(_ context.Context, from, to time.Time) ([]UsageAggregate, error) {
	byFeature := map[string]*UsageAggregate{}
	var order []string
	for _, rec := range s.records {
		if rec.At.Before(from) || !rec.At.Before(to) {
			continue
		}
		agg, ok := byFeature[rec.Feature]
		if !ok {
			agg = &UsageAggregate{Feature: rec.Feature}
			byFeature[rec.Feature] = agg
			order = append(order, rec.Feature)
		}
		agg.Calls++
		agg.PromptTokens += rec.Usage.PromptTokens
		agg.CompletionTokens += rec.Usage.CompletionTokens
		agg.CostUSD += rec.CostUSD
	}
	out := make([]UsageAggregate, 0, len(order))
	for _, f := range order {
		out = append(out, *byFeature[f])
	}
	return out, nil
}

// String renders an aggregate for logs.
func (a UsageAggregate) String() string {
	return fmt.Sprintf("%s: calls=%d prompt=%d completion=%d cost=$%.6f",
		a.Feature, a.Calls, a.PromptTokens, a.CompletionTokens, a.CostUSD)
}

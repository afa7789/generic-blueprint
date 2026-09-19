package llm

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// OrchestratorConfig configures the multi-provider router.
type OrchestratorConfig struct {
	// Providers are the registered backends, tried in this order unless Order
	// is set.
	Providers []Provider
	// Order, when non-empty, selects and orders providers by ID. IDs that are
	// not registered are ignored.
	Order []string
	// Attempts is the number of tries per provider before falling back to the
	// next one. Zero means 2.
	Attempts int
	// Usage receives one record per successful call. Nil drops usage.
	Usage UsageRecorder
	// Pricing resolves the cost recorded with each call. Nil means DefaultPricing.
	Pricing *Pricing
	// Clock stamps usage records. Nil means time.Now.
	Clock func() time.Time
}

// Orchestrator routes completion requests across providers: configurable order,
// PII exclusion, per-provider retry and ordered fallback. It returns the output
// together with the provider that produced it and the consumption.
type Orchestrator struct {
	providers []Provider
	attempts  int
	usage     UsageRecorder
	pricing   *Pricing
	clock     func() time.Time
}

// NewOrchestrator builds an Orchestrator from config.
func NewOrchestrator(cfg OrchestratorConfig) *Orchestrator {
	attempts := cfg.Attempts
	if attempts <= 0 {
		attempts = 2
	}
	pricing := cfg.Pricing
	if pricing == nil {
		pricing = DefaultPricing()
	}
	usage := cfg.Usage
	if usage == nil {
		usage = NopRecorder{}
	}
	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	byID := make(map[string]Provider, len(cfg.Providers))
	for _, p := range cfg.Providers {
		byID[p.ID()] = p
	}
	ordered := cfg.Providers
	if len(cfg.Order) > 0 {
		ordered = make([]Provider, 0, len(cfg.Order))
		for _, id := range cfg.Order {
			if p, ok := byID[id]; ok {
				ordered = append(ordered, p)
			}
		}
	}
	return &Orchestrator{
		providers: ordered,
		attempts:  attempts,
		usage:     usage,
		pricing:   pricing,
		clock:     clock,
	}
}

// eligible returns the providers that may receive req, in order.
func (o *Orchestrator) eligible(req Request) []Provider {
	out := make([]Provider, 0, len(o.providers))
	for _, p := range o.providers {
		if req.PII && !p.AcceptsPII() {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Complete routes req with ordered fallback and per-provider retry.
func (o *Orchestrator) Complete(ctx context.Context, req Request) (Response, error) {
	candidates := o.eligible(req)
	if len(candidates) == 0 {
		return Response{}, fmt.Errorf("%w: no provider accepts this request", ErrNoProvider)
	}
	var errs []error
	for _, p := range candidates {
		for attempt := 0; attempt < o.attempts; attempt++ {
			if err := ctx.Err(); err != nil {
				return Response{}, err
			}
			resp, err := p.Complete(ctx, req)
			if err == nil {
				resp.Provider = p.ID()
				o.account(ctx, req, resp.Provider, resp.Model, resp.Usage)
				return resp, nil
			}
			errs = append(errs, &ProviderError{Provider: p.ID(), Err: err})
		}
	}
	return Response{}, fmt.Errorf("%w: %w", ErrNoProvider, errors.Join(errs...))
}

// Stream opens a stream on the first provider that accepts the request and
// opens successfully. Only stream opening is retried and falls back; an error
// after the first event is delivered as an EventError and the already emitted
// text is never replayed.
func (o *Orchestrator) Stream(ctx context.Context, req Request) (Stream, error) {
	candidates := o.eligible(req)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("%w: no provider accepts this request", ErrNoProvider)
	}
	var errs []error
	for _, p := range candidates {
		for attempt := 0; attempt < o.attempts; attempt++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			stream, err := p.Stream(ctx, req)
			if err == nil {
				return &accountingStream{
					Stream: stream,
					done: func(u Usage) {
						o.account(ctx, req, p.ID(), req.Model, u)
					},
				}, nil
			}
			errs = append(errs, &ProviderError{Provider: p.ID(), Err: err})
		}
	}
	return nil, fmt.Errorf("%w: %w", ErrNoProvider, errors.Join(errs...))
}

// account records one successful call's usage and cost.
func (o *Orchestrator) account(ctx context.Context, req Request, provider, model string, u Usage) {
	if o.usage == nil {
		return
	}
	if model == "" {
		model = req.Model
	}
	err := o.usage.Record(ctx, UsageRecord{
		UserID:   req.UserID,
		Feature:  req.Feature,
		Provider: provider,
		Model:    model,
		Usage:    u,
		CostUSD:  o.pricing.Cost(model, u),
		At:       o.clock(),
	})
	_ = err // accounting must never fail a completion
}

// accountingStream records usage on the done event and guarantees the stream is
// closed at most once, whatever the caller does.
type accountingStream struct {
	Stream
	done     func(Usage)
	recorded bool
}

func (s *accountingStream) Recv() (Event, error) {
	ev, err := s.Stream.Recv()
	if err == nil && ev.Type == EventDone && !s.recorded {
		s.recorded = true
		s.done(ev.Usage)
	}
	return ev, err
}

func (s *accountingStream) Close() error { return s.Stream.Close() }

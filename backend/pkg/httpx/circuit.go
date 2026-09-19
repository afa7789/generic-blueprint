package httpx

import (
	"errors"
	"sync"
	"time"
)

// ErrCircuitOpen is returned instead of calling a provider whose circuit is
// open, i.e. that failed FailureThreshold consecutive calls.
var ErrCircuitOpen = errors.New("httpx: provider circuit open")

// State is the circuit breaker state.
type State int

const (
	// StateClosed lets every call through.
	StateClosed State = iota
	// StateOpen refuses calls until OpenTimeout elapses.
	StateOpen
	// StateHalfOpen admits a single probe call to check whether the provider recovered.
	StateHalfOpen
)

func (s State) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// BreakerConfig configures a Breaker. A FailureThreshold of 0 or less disables
// the breaker: every call is allowed and no health is tracked.
type BreakerConfig struct {
	// FailureThreshold is the number of consecutive failures that opens the circuit.
	FailureThreshold int
	// OpenTimeout is how long the circuit stays open before a single probe
	// call is allowed through.
	OpenTimeout time.Duration
}

// BreakerStats is the health metric of one provider.
type BreakerStats struct {
	State               State
	ConsecutiveFailures int
	Successes           uint64
	Failures            uint64
	OpenedAt            time.Time
	LastFailureAt       time.Time
}

// Health is the share of successful calls since the breaker was created, in
// [0,1]. It is 0 while the circuit is open and 1 while the provider was never
// called.
func (s BreakerStats) Health() float64 {
	if s.State == StateOpen {
		return 0
	}
	total := s.Successes + s.Failures
	if total == 0 {
		return 1
	}
	return float64(s.Successes) / float64(total)
}

// Breaker is a consecutive-failure circuit breaker. It is safe for concurrent
// use.
type Breaker struct {
	cfg BreakerConfig

	mu                  sync.Mutex
	state               State
	consecutiveFailures int
	successes           uint64
	failures            uint64
	openedAt            time.Time
	lastFailureAt       time.Time
	probing             bool
}

// NewBreaker builds a Breaker. A non-positive FailureThreshold disables it.
func NewBreaker(cfg BreakerConfig) *Breaker {
	return &Breaker{cfg: cfg}
}

// Allow reports whether a call may proceed. Once the circuit is open and
// OpenTimeout elapsed, Allow flips it to half-open and admits a single probe
// call; further calls are refused until the probe resolves.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cfg.FailureThreshold <= 0 {
		return true
	}
	switch b.state {
	case StateOpen:
		if time.Since(b.openedAt) < b.cfg.OpenTimeout {
			return false
		}
		b.state = StateHalfOpen
		b.probing = true
		return true
	case StateHalfOpen:
		if b.probing {
			return false
		}
		b.probing = true
		return true
	default:
		return true
	}
}

// Success records a healthy call and closes the circuit.
func (b *Breaker) Success() {
	if b.cfg.FailureThreshold <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.successes++
	b.consecutiveFailures = 0
	b.probing = false
	b.state = StateClosed
	b.openedAt = time.Time{}
}

// Failure records an unhealthy call. A failure from the half-open probe
// re-opens the circuit for another full OpenTimeout.
func (b *Breaker) Failure() {
	if b.cfg.FailureThreshold <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures++
	b.consecutiveFailures++
	b.probing = false
	b.lastFailureAt = time.Now()
	if b.state == StateHalfOpen || b.consecutiveFailures >= b.cfg.FailureThreshold {
		b.state = StateOpen
		b.openedAt = time.Now()
	}
}

// Stats returns the current health snapshot.
func (b *Breaker) Stats() BreakerStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BreakerStats{
		State:               b.state,
		ConsecutiveFailures: b.consecutiveFailures,
		Successes:           b.successes,
		Failures:            b.failures,
		OpenedAt:            b.openedAt,
		LastFailureAt:       b.lastFailureAt,
	}
}

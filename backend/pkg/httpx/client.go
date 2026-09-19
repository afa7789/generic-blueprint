// Package httpx is the common envelope for outbound HTTP integrations with
// external providers: a per-attempt timeout, a single typed retry for HTTP 429,
// a circuit breaker with a health metric and the provider unavailability
// calendar. Calls made through a Client never reach a provider whose circuit is
// open or whose calendar marks it unavailable.
package httpx

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// DefaultTimeout caps one attempt when Options.Timeout is not set.
	DefaultTimeout = 30 * time.Second
	// DefaultRetryDelay is the 429 backoff when the provider sends no Retry-After.
	DefaultRetryDelay = time.Second
	// DefaultMaxRetryDelay caps the 429 backoff when Options.Retry.MaxDelay is not set.
	DefaultMaxRetryDelay = 30 * time.Second
)

// UnavailableError is returned for a provider inside one of its calendar
// windows. The provider is not called.
type UnavailableError struct {
	Provider string
	Reason   string
	Until    time.Time
}

func (e *UnavailableError) Error() string {
	return "httpx: provider " + e.Provider + " unavailable until " + e.Until.Format(time.RFC3339) + " (" + e.Reason + ")"
}

// Options configures the envelope for one provider.
type Options struct {
	// Name identifies the provider in errors and health stats.
	Name string
	// Timeout caps a single attempt. Zero means DefaultTimeout.
	Timeout time.Duration
	// Retry configures the single retry performed for 429. Zero values mean
	// DefaultRetryDelay and DefaultMaxRetryDelay.
	Retry RetryPolicy
	// Breaker configures the circuit breaker. Leave FailureThreshold at zero
	// for calls that must always reach the target, such as diagnostic probes.
	Breaker BreakerConfig
	// Calendar lists the provider's unavailability windows. Nil means always available.
	Calendar *Calendar
	// Transport reaches the provider. Nil means http.DefaultTransport. Tests
	// and fakes substitute an http.RoundTripper here.
	Transport http.RoundTripper
}

// Client is the common envelope for one external HTTP provider. Build it once
// per provider and share it, so the circuit breaker sees every call.
type Client struct {
	name     string
	hc       *http.Client
	retry    RetryPolicy
	breaker  *Breaker
	calendar *Calendar
}

// New builds a provider client.
func New(opts Options) *Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	retry := opts.Retry
	if retry.BaseDelay <= 0 {
		retry.BaseDelay = DefaultRetryDelay
	}
	if retry.MaxDelay <= 0 {
		retry.MaxDelay = DefaultMaxRetryDelay
	}
	return &Client{
		name:     opts.Name,
		hc:       &http.Client{Timeout: timeout, Transport: opts.Transport},
		retry:    retry,
		breaker:  NewBreaker(opts.Breaker),
		calendar: opts.Calendar,
	}
}

// Do sends req through the envelope.
//
// A provider marked unavailable by its calendar or with an open circuit is not
// called at all: Do returns a *UnavailableError or ErrCircuitOpen instead. A
// transport error or a 5xx/timeout answer counts as a failure for the circuit
// breaker; any other status counts as a success.
//
// On HTTP 429 the envelope waits for the backoff announced by the provider
// (Retry-After, or Retry.BaseDelay), replays the request once and only once.
// When the retry is also 429 the response is returned together with a
// *RateLimitError and the caller owns the response body. A request whose body
// cannot be replayed is not retried and its 429 response is returned as is.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	if w, ok := c.calendar.UnavailableAt(time.Now()); ok {
		return nil, &UnavailableError{Provider: c.name, Reason: w.Reason, Until: w.To}
	}
	if !c.breaker.Allow() {
		return nil, fmt.Errorf("%w: %s", ErrCircuitOpen, c.name)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		c.breaker.Failure()
		return nil, err
	}
	if resp.StatusCode != http.StatusTooManyRequests {
		c.record(resp.StatusCode)
		return resp, nil
	}

	delay := retryAfter(resp, c.retry.BaseDelay, c.retry.MaxDelay)
	replay, ok := replayable(req)
	if !ok {
		c.breaker.Failure()
		return resp, &RateLimitError{Provider: c.name, RetryAfter: delay}
	}
	drain(resp)

	if err := sleep(req.Context(), delay); err != nil {
		c.breaker.Failure()
		return nil, err
	}

	retryReq, err := replay()
	if err != nil {
		c.breaker.Failure()
		return nil, err
	}
	resp, err = c.hc.Do(retryReq)
	if err != nil {
		c.breaker.Failure()
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		c.breaker.Failure()
		return resp, &RateLimitError{Provider: c.name, RetryAfter: retryAfter(resp, c.retry.BaseDelay, c.retry.MaxDelay)}
	}
	c.record(resp.StatusCode)
	return resp, nil
}

// Health is the share of successful calls since the client was built, in
// [0,1]. It is 0 while the circuit is open and 1 for a provider never called.
func (c *Client) Health() float64 {
	return c.breaker.Stats().Health()
}

// Stats returns the provider health metric.
func (c *Client) Stats() BreakerStats {
	return c.breaker.Stats()
}

func (c *Client) record(status int) {
	if status >= http.StatusInternalServerError {
		c.breaker.Failure()
		return
	}
	c.breaker.Success()
}

// replayable reports whether req can be sent a second time and returns the
// builder for that copy.
func replayable(req *http.Request) (func() (*http.Request, error), bool) {
	if req.Body == nil {
		return func() (*http.Request, error) { return req.Clone(req.Context()), nil }, true
	}
	if req.GetBody == nil {
		return nil, false
	}
	return func() (*http.Request, error) {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		clone := req.Clone(req.Context())
		clone.Body = body
		return clone, nil
	}, true
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

package httpx_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/pkg/httpx"
)

// providerStub answers every request with status and counts the attempts.
func providerStub(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &attempts
}

func post(t *testing.T, url, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestDo_OpensCircuitAndStopsCallingProvider(t *testing.T) {
	srv, attempts := providerStub(t, http.StatusInternalServerError)
	c := httpx.New(httpx.Options{
		Name:    "provider-a",
		Breaker: httpx.BreakerConfig{FailureThreshold: 3, OpenTimeout: time.Hour},
	})

	for i := 1; i <= 3; i++ {
		resp, err := c.Do(post(t, srv.URL, "{}"))
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		_ = resp.Body.Close()
	}

	resp, err := c.Do(post(t, srv.URL, "{}"))
	if resp != nil {
		_ = resp.Body.Close()
		t.Fatal("open circuit returned a response")
	}
	if !errors.Is(err, httpx.ErrCircuitOpen) {
		t.Fatalf("err = %v, want ErrCircuitOpen", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("provider received %d calls, want 3: the open circuit called it again", got)
	}
	if got := c.Health(); got != 0 {
		t.Fatalf("health = %v, want 0 while open", got)
	}
}

func TestDo_HalfOpenProbeClosesCircuitOnSuccess(t *testing.T) {
	var attempts atomic.Int32
	var down atomic.Bool
	down.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := httpx.New(httpx.Options{
		Name:    "provider-b",
		Breaker: httpx.BreakerConfig{FailureThreshold: 1, OpenTimeout: 30 * time.Millisecond},
	})

	resp, err := c.Do(post(t, srv.URL, "{}"))
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	_ = resp.Body.Close()

	resp, err = c.Do(post(t, srv.URL, "{}"))
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, httpx.ErrCircuitOpen) {
		t.Fatalf("err = %v, want ErrCircuitOpen", err)
	}

	down.Store(false)
	time.Sleep(40 * time.Millisecond)

	resp, err = c.Do(post(t, srv.URL, "{}"))
	if err != nil {
		t.Fatalf("probe call: %v", err)
	}
	_ = resp.Body.Close()

	if got := attempts.Load(); got != 2 {
		t.Fatalf("provider received %d calls, want 2 (failure + probe)", got)
	}
	if got := c.Stats().State; got != httpx.StateClosed {
		t.Fatalf("state = %v, want closed after a successful probe", got)
	}
	if got := c.Health(); got != 0.5 {
		t.Fatalf("health = %v, want 0.5 after one failure and one success", got)
	}
}

func TestDo_DisabledBreakerKeepsCallingProvider(t *testing.T) {
	srv, attempts := providerStub(t, http.StatusInternalServerError)
	c := httpx.New(httpx.Options{Name: "probe"})

	for i := 1; i <= 5; i++ {
		resp, err := c.Do(post(t, srv.URL, "{}"))
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		_ = resp.Body.Close()
	}
	if got := attempts.Load(); got != 5 {
		t.Fatalf("provider received %d calls, want 5 with the breaker disabled", got)
	}
}

func TestDo_ClientErrorsDoNotOpenCircuit(t *testing.T) {
	srv, attempts := providerStub(t, http.StatusNotFound)
	c := httpx.New(httpx.Options{
		Name:    "provider-c",
		Breaker: httpx.BreakerConfig{FailureThreshold: 2, OpenTimeout: time.Hour},
	})

	for i := 1; i <= 4; i++ {
		resp, err := c.Do(post(t, srv.URL, "{}"))
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		_ = resp.Body.Close()
	}
	if got := attempts.Load(); got != 4 {
		t.Fatalf("provider received %d calls, want 4: a 404 must not open the circuit", got)
	}
}

func TestDo_RateLimitRetriesOnceWithBodyReplay(t *testing.T) {
	var attempts atomic.Int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()

		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := httpx.New(httpx.Options{Name: "openai", Retry: httpx.RetryPolicy{BaseDelay: time.Millisecond}})

	resp, err := c.Do(post(t, srv.URL, `{"model":"gpt-4o-mini"}`))
	if err != nil {
		t.Fatalf("err = %v, want nil after the single retry", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 from the retried attempt", resp.StatusCode)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2 (initial + one retry)", got)
	}
	if len(bodies) != 2 || bodies[0] != bodies[1] || bodies[0] == "" {
		t.Fatalf("request body not replayed on retry: %q", bodies)
	}
}

func TestDo_RateLimitHonorsRetryAfterHeader(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := httpx.New(httpx.Options{Name: "openai", Retry: httpx.RetryPolicy{BaseDelay: time.Millisecond}})

	start := time.Now()
	resp, err := c.Do(post(t, srv.URL, "{}"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("err = %v, want nil after the single retry", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if elapsed < time.Second-50*time.Millisecond {
		t.Fatalf("retried after %v, want the 1s announced by Retry-After", elapsed)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
}

func TestDo_RateLimitExhaustedReturnsTypedError(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)

	c := httpx.New(httpx.Options{Name: "openai", Retry: httpx.RetryPolicy{BaseDelay: time.Millisecond}})

	resp, err := c.Do(post(t, srv.URL, "{}"))
	var rate *httpx.RateLimitError
	if !errors.As(err, &rate) {
		t.Fatalf("err = %v, want *RateLimitError", err)
	}
	if rate.Provider != "openai" {
		t.Fatalf("provider = %q, want openai", rate.Provider)
	}
	if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("resp = %+v, want the 429 response returned to the caller", resp)
	}
	_ = resp.Body.Close()

	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
}

func TestDo_RateLimitWithoutReplayableBodyIsNotRetried(t *testing.T) {
	srv, attempts := providerStub(t, http.StatusTooManyRequests)
	c := httpx.New(httpx.Options{Name: "openai", Retry: httpx.RetryPolicy{BaseDelay: time.Millisecond}})

	req := post(t, srv.URL, "x")
	req.Body = io.NopCloser(strings.NewReader("x"))
	req.GetBody = nil

	resp, err := c.Do(req)
	var rate *httpx.RateLimitError
	if !errors.As(err, &rate) {
		t.Fatalf("err = %v, want *RateLimitError", err)
	}
	if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("resp = %+v, want the 429 response returned untouched", resp)
	}
	_ = resp.Body.Close()

	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1: a body that cannot be replayed must not be retried", got)
	}
}

func TestDo_CalendarSkipsUnavailableProvider(t *testing.T) {
	srv, attempts := providerStub(t, http.StatusOK)
	now := time.Now()
	c := httpx.New(httpx.Options{
		Name: "provider-d",
		Calendar: httpx.NewCalendar(httpx.Window{
			From:   now.Add(-time.Minute),
			To:     now.Add(time.Hour),
			Reason: "maintenance",
		}),
	})

	resp, err := c.Do(post(t, srv.URL, "{}"))
	if resp != nil {
		_ = resp.Body.Close()
		t.Fatal("unavailable provider returned a response")
	}
	var unavailable *httpx.UnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("err = %v, want *UnavailableError", err)
	}
	if unavailable.Reason != "maintenance" {
		t.Fatalf("reason = %q, want maintenance", unavailable.Reason)
	}
	if got := attempts.Load(); got != 0 {
		t.Fatalf("provider received %d calls during its unavailability window, want 0", got)
	}
}

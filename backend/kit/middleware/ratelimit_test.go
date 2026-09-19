package middleware_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/kit/middleware"
)

// fakeStore is an in-memory Store: a counter only ever grows inside a window,
// and the window's TTL is the time left before that counter resets.
type fakeStore struct {
	mu     sync.Mutex
	counts map[string]int64
	ttls   map[string]time.Duration
	down   bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{counts: map[string]int64{}, ttls: map[string]time.Duration{}}
}

func (f *fakeStore) Incr(_ context.Context, key string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return 0, errors.New("store unavailable")
	}
	f.counts[key]++
	return f.counts[key], nil
}

func (f *fakeStore) Expire(_ context.Context, key string, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return errors.New("store unavailable")
	}
	f.ttls[key] = ttl
	return nil
}

func (f *fakeStore) TTL(_ context.Context, key string) (time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return 0, errors.New("store unavailable")
	}
	return f.ttls[key], nil
}

type countingObserver struct {
	degraded, rejected int
}

func (o *countingObserver) Degraded(string) { o.degraded++ }
func (o *countingObserver) Rejected(string) { o.rejected++ }

func keyByIP(c *fiber.Ctx) string { return "ip:" + c.IP() }

func get(t *testing.T, app *fiber.App, path string) *http.Response {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
	if err != nil {
		t.Fatalf("request %s: %v", path, err)
	}
	return resp
}

func TestRateLimit_AllowsThenRejectsWithCoherentRetryAfter(t *testing.T) {
	obs := &countingObserver{}
	app := fiber.New()
	app.Get("/", middleware.RateLimit(newFakeStore(), middleware.LimiterConfig{
		Max: 2, Window: time.Minute, KeyFunc: keyByIP, Observer: obs,
	}), func(c *fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	for i := 1; i <= 2; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, resp.StatusCode)
		}
		if got := resp.Header.Get("X-RateLimit-Remaining"); got != string(rune('0'+2-i)) {
			t.Fatalf("request %d: X-RateLimit-Remaining = %q, want %d", i, got, 2-i)
		}
		_ = resp.Body.Close()
	}

	resp := get(t, app, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third request: status = %d, want 429", resp.StatusCode)
	}
	if got := resp.Header.Get(fiber.HeaderRetryAfter); got != "60" {
		t.Fatalf("Retry-After = %q, want 60 (the remaining minute)", got)
	}
	var body struct {
		RetryAfter int `json:"retry_after"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.RetryAfter != 60 {
		t.Fatalf("body retry_after = %d, want 60", body.RetryAfter)
	}
	if obs.rejected != 1 {
		t.Fatalf("observer rejected = %d, want 1", obs.rejected)
	}
}

func TestRateLimit_FailsOpenAndReportsDegraded(t *testing.T) {
	store := newFakeStore()
	store.down = true
	obs := &countingObserver{}
	app := fiber.New()
	app.Get("/", middleware.RateLimit(store, middleware.LimiterConfig{
		Max: 1, Window: time.Minute, KeyFunc: keyByIP, Observer: obs,
	}), func(c *fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	for i := 0; i < 5; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200 (fail open)", i+1, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
	if obs.degraded != 5 {
		t.Fatalf("degraded reports = %d, want 5", obs.degraded)
	}
}

// A definitive ceiling (the lifetime window) never resets, so Retry-After would
// be a lie and is omitted.
func TestReject_OmitsRetryAfterForDefinitiveCeiling(t *testing.T) {
	app := fiber.New()
	app.Get("/", func(c *fiber.Ctx) error {
		return middleware.Reject(c, middleware.Decision{
			Allowed: false, Limit: 1, Remaining: 0, RetryAfter: time.Minute, Definitive: true,
		}, fiber.Map{"error": "too many requests"})
	})

	resp := get(t, app, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", resp.StatusCode)
	}
	if got := resp.Header.Get(fiber.HeaderRetryAfter); got != "" {
		t.Fatalf("Retry-After = %q, want it omitted", got)
	}
}

func TestHashKey_IsStableAndIrreversible(t *testing.T) {
	key := middleware.HashKey("email", "Vitor.Rocha@Example.com")

	if !strings.HasPrefix(key, "email:") {
		t.Fatalf("key = %q, want an email: prefix", key)
	}
	if strings.Contains(strings.ToLower(key), "vitor") || strings.Contains(key, "@") {
		t.Fatalf("key %q leaks the identifier in clear text", key)
	}
	if again := middleware.HashKey("email", "vitor.rocha@example.com"); again != key {
		t.Fatalf("case-variant key = %q, want %q", again, key)
	}
}

func TestKeyType_ClassifiesByPrefix(t *testing.T) {
	for in, want := range map[string]string{
		"ip:1.2.3.4": "ip",
		"email:abc":  "email",
		"token:abc":  "token",
		"apikey:abc": "ip",
		"plain":      "ip",
	} {
		if got := middleware.KeyType(in); got != want {
			t.Errorf("KeyType(%q) = %q, want %q", in, got, want)
		}
	}
}

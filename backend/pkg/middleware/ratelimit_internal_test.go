package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/prometheus/client_golang/prometheus/testutil"

	kitmw "github.com/afa/blueprint/kit/middleware"

	"github.com/afa/blueprint/backend/pkg/config"
)

// fakeStore is an in-memory kitmw.Store. It reproduces the two properties
// the limiter relies on: a counter only ever grows inside a window, and the
// window's TTL is the time left before that counter resets.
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

// flush drops every counter, reproducing FLUSHDB: the ephemeral windows are
// forgotten. A durable ledger is a different store and is not touched.
func (f *fakeStore) flush() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts = map[string]int64{}
	f.ttls = map[string]time.Duration{}
}

// fakeLedger is an in-memory LifetimeLedger standing in for the usage_lifetime
// table. It is deliberately NOT cleared by fakeStore.flush: surviving that
// flush is the property under test.
type fakeLedger struct {
	mu     sync.Mutex
	counts map[string]int64
	down   bool
}

func newFakeLedger() *fakeLedger { return &fakeLedger{counts: map[string]int64{}} }

func (l *fakeLedger) Incr(_ context.Context, userID string) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.down {
		return 0, errors.New("ledger unavailable")
	}
	l.counts[userID]++
	return l.counts[userID], nil
}

// count reports the durable units spent by userID.
func (l *fakeLedger) count(userID string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.counts[userID]
}

func get(t *testing.T, app *fiber.App, path string) *http.Response {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
	if err != nil {
		t.Fatalf("request %s: %v", path, err)
	}
	return resp
}

func ok(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) }

// --- FEAT-010: hardening of the route limiter -----------------------------

func TestRateLimit_EmitsRetryAfterCoherentWithWindow(t *testing.T) {
	store := newFakeStore()
	app := fiber.New()
	app.Get("/", rateLimit(store, RateLimitConfig{Max: 2, Window: time.Minute, KeyFunc: KeyByIP}), ok)

	for i := 1; i <= 2; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, resp.StatusCode)
		}
		if got := resp.Header.Get("X-RateLimit-Remaining"); got != strconv.Itoa(2-i) {
			t.Fatalf("request %d: X-RateLimit-Remaining = %q, want %d", i, got, 2-i)
		}
		_ = resp.Body.Close()
	}

	resp := get(t, app, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third request: status = %d, want 429", resp.StatusCode)
	}
	if got := resp.Header.Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want %q (the remaining minute)", got, "60")
	}
	if got := resp.Header.Get("X-RateLimit-Limit"); got != "2" {
		t.Fatalf("X-RateLimit-Limit = %q, want 2", got)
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
}

func TestRateLimit_FailsOpenAndCountsDegraded(t *testing.T) {
	store := newFakeStore()
	store.down = true
	before := testutil.ToFloat64(rateLimitDegraded.WithLabelValues("ip"))

	app := fiber.New()
	app.Get("/", rateLimit(store, RateLimitConfig{Max: 1, Window: time.Minute, KeyFunc: KeyByIP}), ok)

	for i := 0; i < 5; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200 (fail open)", i+1, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
	if got := testutil.ToFloat64(rateLimitDegraded.WithLabelValues("ip")) - before; got != 5 {
		t.Fatalf("degraded metric delta = %v, want 5", got)
	}
}

func TestKeyByEmail_HashesAddress(t *testing.T) {
	key := emailKey(t, "Vitor.Rocha@Example.com")

	if !strings.HasPrefix(key, "email:") {
		t.Fatalf("key = %q, want an email: prefix", key)
	}
	if strings.Contains(strings.ToLower(key), "vitor") || strings.Contains(key, "@") || strings.Contains(key, "example") {
		t.Fatalf("key %q leaks the e-mail in clear text", key)
	}
	// Same address, different casing, must land in the same bucket.
	if again := emailKey(t, "vitor.rocha@example.com"); again != key {
		t.Fatalf("case-variant key = %q, want %q", again, key)
	}
}

func TestKeyByPhone_HashesNumber(t *testing.T) {
	app := fiber.New()
	var key string
	app.Post("/", func(c *fiber.Ctx) error {
		key = KeyByPhone(c)
		return c.SendStatus(http.StatusOK)
	})

	postJSON(t, app, `{"phone":"+55 11 98765-4321"}`)

	if !strings.HasPrefix(key, "phone:") {
		t.Fatalf("key = %q, want a phone: prefix", key)
	}
	if strings.Contains(key, "98765") || strings.Contains(key, "11") {
		t.Fatalf("key %q leaks the phone number in clear text", key)
	}
}

func TestKeyByAPIToken_RedactsAndBuckets(t *testing.T) {
	keyFor := func(header, value string) string {
		app := fiber.New()
		var key string
		app.Get("/", func(c *fiber.Ctx) error {
			key = KeyByAPIToken(c)
			return c.SendStatus(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(header, value)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		_ = resp.Body.Close()
		return key
	}

	bearer := keyFor("Authorization", "Bearer sk_live_secret_value")
	if !strings.HasPrefix(bearer, "token:") || strings.Contains(bearer, "sk_live_secret_value") {
		t.Fatalf("key = %q, want a redacted token bucket", bearer)
	}
	if again := keyFor("Authorization", "Bearer sk_live_secret_value"); again != bearer {
		t.Fatalf("same token produced %q then %q", bearer, again)
	}
	if other := keyFor("X-API-Key", "another_token"); other == bearer {
		t.Fatal("two different API tokens share a bucket")
	}
}

// --- FEAT-009: per-tier windows -------------------------------------------

func TestTierRateLimit_MonthlyCeilingBindsWithinMinuteWindow(t *testing.T) {
	store := newFakeStore()
	limits := map[Tier]TierLimits{TierFree: {PerMinute: 100, PerDay: 100, PerMonth: 3}}
	app := tierApp(store, nil, limits, "free", "user-1")

	for i := 1; i <= 3; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}

	resp := get(t, app, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("fourth request: status = %d, want 429 even though the minute window is untouched", resp.StatusCode)
	}
	month := int((30 * 24 * time.Hour) / time.Second)
	if got := resp.Header.Get("Retry-After"); got != strconv.Itoa(month) {
		t.Fatalf("Retry-After = %q, want %d (the monthly window)", got, month)
	}
	var body struct {
		Limit string `json:"limit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Limit != "month" {
		t.Fatalf("body limit = %q, want month", body.Limit)
	}
}

func TestTierRateLimit_LifetimeCeilingBlocksDefinitively(t *testing.T) {
	store := newFakeStore()
	ledger := newFakeLedger()
	limits := map[Tier]TierLimits{TierFree: {PerMinute: 100, PerDay: 100, PerMonth: 100, Lifetime: 2}}
	app := tierApp(store, ledger, limits, "free", "user-1")

	for i := 1; i <= 2; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}

	resp := get(t, app, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third request: status = %d, want 429 from the lifetime ceiling", resp.StatusCode)
	}
	var body struct {
		Limit string `json:"limit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Limit != "lifetime" {
		t.Fatalf("body limit = %q, want lifetime", body.Limit)
	}
	if got := resp.Header.Get("Retry-After"); got != "" {
		t.Fatalf("Retry-After = %q, want it omitted: a lifetime block never resets", got)
	}
}

// TestTierRateLimit_LifetimeSurvivesCacheFlush is the durable-ceiling proof:
// with the lifetime ceiling exhausted, flushing the cache (FLUSHDB) must not
// hand the quota back. The minute/day/month windows are forgotten; the ledger
// is not, so the next request is still refused.
func TestTierRateLimit_LifetimeSurvivesCacheFlush(t *testing.T) {
	store := newFakeStore()
	ledger := newFakeLedger()
	limits := map[Tier]TierLimits{TierFree: {PerMinute: 100, PerDay: 100, PerMonth: 100, Lifetime: 2}}
	app := tierApp(store, ledger, limits, "free", "user-1")

	for i := 1; i <= 2; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}

	store.flush() // every Redis key is gone, as after FLUSHDB

	resp := get(t, app, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after FLUSHDB: status = %d, want 429 — the lifetime ceiling is durable", resp.StatusCode)
	}
	var body struct {
		Limit string `json:"limit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Limit != "lifetime" {
		t.Fatalf("after FLUSHDB: body limit = %q, want lifetime", body.Limit)
	}
}

// TestTierRateLimit_RefusedRequestDoesNotSpendLifetime is the lifetime-leak
// fix: a request refused by the short minute window must not advance the
// durable ledger, because that quota never resets and spending it on traffic
// that was denied is the opposite of a ceiling. Once the short window clears,
// a permitted request spends it as usual.
func TestTierRateLimit_RefusedRequestDoesNotSpendLifetime(t *testing.T) {
	store := newFakeStore()
	ledger := newFakeLedger()
	limits := map[Tier]TierLimits{TierFree: {PerMinute: 2, PerDay: 1_000, PerMonth: 10_000, Lifetime: 100}}
	app := tierApp(store, ledger, limits, "free", "user-1")

	for i := 1; i <= 2; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("permitted request %d: status = %d, want 200", i, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
	if got := ledger.count("user-1"); got != 2 {
		t.Fatalf("after two permitted requests: lifetime = %d, want 2", got)
	}

	// The minute window is exhausted: every further request is refused by it
	// and must leave the durable ledger alone.
	for i := 3; i <= 6; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("request %d: status = %d, want 429 from the minute window", i, resp.StatusCode)
		}
		if got := resp.Header.Get("Retry-After"); got != "60" {
			t.Fatalf("request %d: Retry-After = %q, want 60 (the minute window)", i, got)
		}
		_ = resp.Body.Close()
	}
	if got := ledger.count("user-1"); got != 2 {
		t.Fatalf("lifetime = %d after four requests the minute window refused, want 2: refused traffic spent the never-resetting quota", got)
	}

	// Flushing the cache clears the minute window but not the ledger, so the
	// next request is permitted again and spends exactly one more unit.
	store.flush()
	resp := get(t, app, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("after the minute window reset: status = %d, want 200", resp.StatusCode)
	}
	if got := ledger.count("user-1"); got != 3 {
		t.Fatalf("after one permitted request: lifetime = %d, want 3", got)
	}
}

// TestTierRateLimit_ThroughRequireAuth_ClaimsDriveTheTier is the wiring proof:
// the composition main.go mounts (RequireAuth, then the tier limiter) on a real
// Fiber router, driven by real signed tokens. The claim sealed at issue time
// decides the ceiling, so a free caller 429s with a coherent Retry-After while
// a pro caller keeps succeeding — and a token with no tier claim (a legacy
// token, or none at all) falls back to free.
func TestTierRateLimit_ThroughRequireAuth_ClaimsDriveTheTier(t *testing.T) {
	store := newFakeStore()
	cfg := &config.Config{JWTSecret: "test-secret-key"}
	limits := map[Tier]TierLimits{
		TierFree: {PerMinute: 2, PerDay: 1_000, PerMonth: 10_000},
		TierPro:  {PerMinute: 5, PerDay: 1_000, PerMonth: 10_000},
	}
	app := fiber.New()
	app.Get("/me", RequireAuth(cfg), tierRateLimit(store, TierRateLimitConfig{Limits: limits}), func(c *fiber.Ctx) error {
		if tier, _ := c.Locals("tier").(string); tier != "" {
			if tier != "pro" && tier != "free" {
				t.Errorf("RequireAuth stored an unexpected tier %q", tier)
			}
		}
		return c.SendStatus(fiber.StatusOK)
	})

	call := func(t *testing.T, token string) *http.Response {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		return resp
	}

	// free: the third request is refused with the remaining minute as Retry-After.
	freeToken := tierToken(t, cfg, "user-free", "free")
	for i := 1; i <= 2; i++ {
		resp := call(t, freeToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("free request %d: status = %d, want 200", i, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
	blocked := call(t, freeToken)
	if blocked.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("free request 3: status = %d, want 429", blocked.StatusCode)
	}
	if got := blocked.Header.Get("Retry-After"); got != "60" {
		t.Fatalf("free Retry-After = %q, want 60 (the remaining minute)", got)
	}
	_ = blocked.Body.Close()

	// pro: the same request pattern keeps succeeding.
	proToken := tierToken(t, cfg, "user-pro", "pro")
	for i := 1; i <= 3; i++ {
		resp := call(t, proToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("pro request %d: status = %d, want 200", i, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}

	// no tier claim (legacy token): the safe default is free.
	legacy := call(t, tierToken(t, cfg, "user-legacy", ""))
	if legacy.StatusCode != http.StatusOK {
		t.Fatalf("legacy request 1: status = %d, want 200", legacy.StatusCode)
	}
	_ = legacy.Body.Close()
	_ = call(t, tierToken(t, cfg, "user-legacy", "")).Body.Close()
	legacyBlocked := call(t, tierToken(t, cfg, "user-legacy", ""))
	defer legacyBlocked.Body.Close()
	if legacyBlocked.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("legacy request 3: status = %d, want 429 (free fallback)", legacyBlocked.StatusCode)
	}

	// anonymous: RequireAuth refuses before the limiter, so no quota is spent.
	anon := call(t, "")
	defer anon.Body.Close()
	if anon.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous request: status = %d, want 401", anon.StatusCode)
	}
}

// tierToken signs a token carrying an explicit tier, mirroring what
// AuthHandler.generateTokens does from users.tier.
func tierToken(t *testing.T, cfg *config.Config, userID, tier string) string {
	t.Helper()
	claims := Claims{
		UserID: userID,
		Role:   "user",
		Tier:   tier,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

// TestTierRateLimit_TiersDiffer is the acceptance proof: the same store and
// the same request pattern, two identities on two tiers, two different limits.
func TestTierRateLimit_TiersDiffer(t *testing.T) {
	store := newFakeStore()
	limits := map[Tier]TierLimits{
		TierFree: {PerMinute: 2, PerDay: 1_000, PerMonth: 10_000},
		TierPro:  {PerMinute: 5, PerDay: 1_000, PerMonth: 10_000},
	}

	free := tierApp(store, nil, limits, "free", "user-free")
	resp := get(t, free, "/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("free request 1: status = %d, want 200", resp.StatusCode)
	}
	_ = resp.Body.Close()
	resp = get(t, free, "/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("free request 2: status = %d, want 200", resp.StatusCode)
	}
	_ = resp.Body.Close()
	blocked := get(t, free, "/")
	if blocked.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("free request 3: status = %d, want 429", blocked.StatusCode)
	}
	if got := blocked.Header.Get("Retry-After"); got != "60" {
		t.Fatalf("free Retry-After = %q, want 60", got)
	}
	_ = blocked.Body.Close()

	pro := tierApp(store, nil, limits, "pro", "user-pro")
	for i := 1; i <= 3; i++ {
		resp := get(t, pro, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("pro request %d: status = %d, want 200 (higher tier keeps succeeding)", i, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
}

func TestTierRateLimit_NilRedis_PassesThrough(t *testing.T) {
	app := fiber.New()
	app.Get("/", TierRateLimit(nil, TierRateLimitConfig{}), ok)
	for i := 0; i < 3; i++ {
		resp := get(t, app, "/")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i+1, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
}

func TestNormalizeTier_DefaultsToFree(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  Tier
	}{
		{"pro", TierPro},
		// The whitespace is deliberate: NormalizeTier trims and lower-cases
		// its input, so " PRO " must land on the same tier as "pro".
		{" PRO ", TierPro},
		{"enterprise", TierEnterprise},
		{"", TierFree},
		{"platinum", TierFree},
	} {
		if got := NormalizeTier(tc.input); got != tc.want {
			t.Fatalf("NormalizeTier(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

// tierApp mounts the tier limiter for a fixed identity/tier, as an auth layer
// would populate before the limiter runs. ledger may be nil for tests that do
// not exercise the lifetime window.
func tierApp(store kitmw.Store, ledger LifetimeLedger, limits map[Tier]TierLimits, tier, userID string) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("tier", tier)
		c.Locals("user_id", userID)
		return c.Next()
	})
	app.Get("/", tierRateLimit(store, TierRateLimitConfig{Limits: limits, Lifetime: ledger}), ok)
	return app
}

func postJSON(t *testing.T, app *fiber.App, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200 (%s)", resp.StatusCode, raw)
	}
}

func emailKey(t *testing.T, email string) string {
	t.Helper()
	app := fiber.New()
	var key string
	app.Post("/", func(c *fiber.Ctx) error {
		key = KeyByEmail(c)
		return c.SendStatus(http.StatusOK)
	})
	postJSON(t, app, `{"email":"`+email+`"}`)
	return key
}

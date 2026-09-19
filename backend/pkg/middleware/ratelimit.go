package middleware

import (
	"context"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/redis/go-redis/v9"

	kitmw "github.com/afa/blueprint/kit/middleware"

	"github.com/afa/blueprint/backend/pkg/metrics"
)

// The fixed-window limiter itself — store interface, window evaluation, the
// X-RateLimit-* headers and the 429 body — is domain-free and lives in
// github.com/afa/blueprint/kit/middleware. What stays here is the application
// policy: the Redis adapter, the metric names, and the identity key functions
// that know this app's request shapes (login e-mail, phone, API token).

// rateLimitDegraded counts the checks that fell open because the store was
// unreachable, so a silently degraded limiter is still observable (FEAT-010).
// The Redis-backed route limiter never fails the request on a store error: the
// alternative is taking the whole API down with Redis.
var rateLimitDegraded = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "blueprint_rate_limit_degraded_total",
	Help: "Rate limit checks that failed open because the store was unreachable",
}, []string{"key_type"})

// RateLimitConfig configures the per-route limiter.
type RateLimitConfig struct {
	Max     int                     // max requests
	Window  time.Duration           // time window
	KeyFunc func(*fiber.Ctx) string // how to identify the client
}

// redisStore adapts *redis.Client to the kit's Store.
type redisStore struct{ rdb *redis.Client }

func (s redisStore) Incr(ctx context.Context, key string) (int64, error) {
	return s.rdb.Incr(ctx, key).Result()
}

func (s redisStore) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return s.rdb.Expire(ctx, key, ttl).Err()
}

func (s redisStore) TTL(ctx context.Context, key string) (time.Duration, error) {
	return s.rdb.TTL(ctx, key).Result()
}

// shellObserver routes the kit limiter's two events to this app's metrics.
type shellObserver struct{}

func (shellObserver) Degraded(keyType string) { rateLimitDegraded.WithLabelValues(keyType).Inc() }
func (shellObserver) Rejected(keyType string) { metrics.RateLimitHits.WithLabelValues(keyType).Inc() }

// RateLimit caps requests per identity inside a fixed window. A nil Redis skips
// the limiter entirely; a Redis error fails open but is counted in
// blueprint_rate_limit_degraded_total.
func RateLimit(rdb *redis.Client, cfg RateLimitConfig) fiber.Handler {
	if rdb == nil {
		return func(c *fiber.Ctx) error { return c.Next() }
	}
	return rateLimit(redisStore{rdb}, cfg)
}

// rateLimit adapts the kit limiter to this app's metrics, so a test can inject
// any Store without a live Redis.
func rateLimit(store kitmw.Store, cfg RateLimitConfig) fiber.Handler {
	return kitmw.RateLimit(store, kitmw.LimiterConfig{
		Max:      cfg.Max,
		Window:   cfg.Window,
		KeyFunc:  cfg.KeyFunc,
		Observer: shellObserver{},
	})
}

// KeyByIP buckets by client address.
func KeyByIP(c *fiber.Ctx) string {
	return "ip:" + c.IP()
}

// KeyByEmail buckets by the e-mail in the request body, falling back to the IP.
// The address is hashed: the Redis keyspace is not a place for PII.
func KeyByEmail(c *fiber.Ctx) string {
	// Parse email from request body for login/register
	var body struct {
		Email string `json:"email"`
	}
	_ = c.BodyParser(&body)
	if body.Email != "" {
		return kitmw.HashKey("email", body.Email)
	}
	return "ip:" + c.IP()
}

// KeyByAPIToken buckets by the bearer token or X-API-Key the caller presents,
// falling back to the IP for anonymous traffic (FEAT-010). The token is hashed
// for the same reason e-mail is.
func KeyByAPIToken(c *fiber.Ctx) string {
	if token := strings.TrimSpace(strings.TrimPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")); token != "" {
		return kitmw.HashKey("token", token)
	}
	if token := strings.TrimSpace(c.Get("X-API-Key")); token != "" {
		return kitmw.HashKey("token", token)
	}
	return "ip:" + c.IP()
}

// KeyByPhone buckets by the phone number in the request body, falling back to
// the IP. The number is hashed so the Redis keyspace holds no PII.
func KeyByPhone(c *fiber.Ctx) string {
	var body struct {
		Phone string `json:"phone"`
	}
	_ = c.BodyParser(&body)
	if body.Phone != "" {
		return kitmw.HashKey("phone", body.Phone)
	}
	return "ip:" + c.IP()
}

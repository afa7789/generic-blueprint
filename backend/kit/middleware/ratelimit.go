package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

// Store is the slice of a counter store the limiter needs, so every branch
// (hit, over-limit, store failure) is exercisable without a live backend.
type Store interface {
	Incr(ctx context.Context, key string) (int64, error)
	Expire(ctx context.Context, key string, ttl time.Duration) error
	TTL(ctx context.Context, key string) (time.Duration, error)
}

// Observer receives the two events a limiter emits, so a caller can count them
// without the kit holding a package-level metric. A nil Observer observes
// nothing.
type Observer interface {
	// Degraded reports a check that failed open because the store was
	// unreachable or misbehaved.
	Degraded(keyType string)
	// Rejected reports a request refused with 429.
	Rejected(keyType string)
}

// Decision is the outcome of one counter evaluation.
type Decision struct {
	Allowed    bool
	Degraded   bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration
	KeyType    string
	WindowName string
	// Definitive marks a ceiling that never resets (the lifetime window), so
	// Retry-After would be a lie and is omitted.
	Definitive bool
}

// Evaluate increments the counter behind key and reports whether the request
// stays inside the ceiling. window == 0 means the counter never expires (the
// lifetime window). Every store error fails open and is reported to obs as
// degraded, never returned to the caller: taking the whole API down with the
// store is worse than letting a request through.
func Evaluate(ctx context.Context, store Store, key string, max int, window time.Duration, keyType string, obs Observer) Decision {
	d := Decision{Limit: max, KeyType: keyType}

	count, err := store.Incr(ctx, key)
	if err != nil {
		degraded(obs, keyType)
		return Decision{Allowed: true, Degraded: true, KeyType: keyType}
	}
	if count == 1 && window > 0 {
		if err := store.Expire(ctx, key, window); err != nil {
			degraded(obs, keyType)
		}
	}

	retryAfter := window
	if window > 0 {
		if ttl, err := store.TTL(ctx, key); err == nil && ttl > 0 {
			retryAfter = ttl
		} else if err != nil {
			degraded(obs, keyType)
		}
	}

	d.Remaining = max - int(count)
	if d.Remaining < 0 {
		d.Remaining = 0
	}
	d.RetryAfter = retryAfter
	d.Allowed = int(count) <= max
	d.Definitive = window == 0
	return d
}

// SetHeaders writes the X-RateLimit-* response headers for a decision.
func SetHeaders(c *fiber.Ctx, d Decision) {
	c.Set("X-RateLimit-Limit", strconv.Itoa(d.Limit))
	c.Set("X-RateLimit-Remaining", strconv.Itoa(d.Remaining))
	c.Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(d.RetryAfter).Unix(), 10))
}

// Reject answers 429. Retry-After is only emitted for a window that resets; a
// lifetime ceiling has no moment after which the request would succeed.
func Reject(c *fiber.Ctx, d Decision, body fiber.Map) error {
	body["retry_after"] = RetryAfterSeconds(d.RetryAfter)
	if !d.Definitive {
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(RetryAfterSeconds(d.RetryAfter)))
	}
	return c.Status(fiber.StatusTooManyRequests).JSON(body)
}

// RetryAfterSeconds rounds up, so a 429 never tells the client to retry before
// the window has actually reset.
func RetryAfterSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Second - 1) / time.Second)
}

// LimiterConfig configures RateLimit. Max and Window are the ceiling and its
// period; KeyFunc identifies the client. An empty KeyFunc is a programming
// error, not a default.
type LimiterConfig struct {
	Max      int
	Window   time.Duration
	KeyFunc  func(*fiber.Ctx) string
	Observer Observer
}

// RateLimit caps requests per identity inside a fixed window. The store is
// supplied by the caller — a kit load with its own store never shares state
// with another.
func RateLimit(store Store, cfg LimiterConfig) fiber.Handler {
	return func(c *fiber.Ctx) error {
		identity := cfg.KeyFunc(c)
		keyType := KeyType(identity)
		d := Evaluate(context.Background(), store, "rl:"+identity, cfg.Max, cfg.Window, keyType, cfg.Observer)

		if d.Degraded {
			return c.Next() // fail open: already reported as degraded
		}

		SetHeaders(c, d)

		if !d.Allowed {
			if cfg.Observer != nil {
				cfg.Observer.Rejected(keyType)
			}
			return Reject(c, d, fiber.Map{"error": "too many requests"})
		}
		return c.Next()
	}
}

// KeyType classifies a rate limit key for the metrics label.
func KeyType(key string) string {
	name, _, ok := strings.Cut(key, ":")
	if !ok {
		return "ip"
	}
	switch name {
	case "email", "phone", "token", "user":
		return name
	default:
		return "ip"
	}
}

// HashKey derives a stable, irreversible tag from a sensitive identifier, so a
// rate limit key never stores an e-mail, phone number or API token in clear
// text. Truncated to 128 bits, which is ample to keep buckets apart.
func HashKey(prefix, value string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(value))))
	return fmt.Sprintf("%s:%s", prefix, hex.EncodeToString(sum[:])[:32])
}

func degraded(obs Observer, keyType string) {
	if obs != nil {
		obs.Degraded(keyType)
	}
}

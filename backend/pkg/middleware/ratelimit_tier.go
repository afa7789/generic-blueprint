package middleware

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	kitmw "github.com/afa/blueprint/kit/middleware"

	"github.com/afa/blueprint/backend/pkg/metrics"
)

// Per-tier rate limiting is application policy: the ceiling of each plan, the
// users.tier source and the durable lifetime ledger. It is built on the kit's
// fixed-window primitives (Store, Evaluate, Decision, SetHeaders, Reject)
// rather than on a second copy of them.

// Tier identifies the plan a caller belongs to. The values match the users.tier
// column added by migration 024.
type Tier string

const (
	TierFree       Tier = "free"
	TierPro        Tier = "pro"
	TierEnterprise Tier = "enterprise"
)

// TierLimits holds the simultaneous ceilings of one tier (FEAT-009). A zero
// field means unlimited.
type TierLimits struct {
	PerMinute int
	PerDay    int
	PerMonth  int
	Lifetime  int // never resets; exhausting it blocks the identity for good
}

// DefaultTierLimits resolves the ceiling of each known tier. Keep in sync with
// the CHECK constraint on users.tier in migration 024.
var DefaultTierLimits = map[Tier]TierLimits{
	TierFree:       {PerMinute: 60, PerDay: 1_000, PerMonth: 10_000, Lifetime: 100_000},
	TierPro:        {PerMinute: 600, PerDay: 50_000, PerMonth: 500_000},
	TierEnterprise: {}, // unlimited
}

// tierWindow names one counter and picks its ceiling from a TierLimits. A zero
// window never expires (the lifetime ceiling).
type tierWindow struct {
	name   string
	window time.Duration
	pick   func(TierLimits) int
}

// tierWindows are the ceilings of one tier, ordered slowest-first and ending
// with the durable lifetime window. Being inside one window does not excuse
// being over another, but the order is load-bearing: a request is charged
// against the windows in turn and the first refusal ends the evaluation. So
// the first refusal is the slowest exceeded window — the one whose Retry-After
// the client must be told about — and none of the windows behind it is spent.
// The lifetime window comes last so that only a request every other window
// permits touches the ledger that never resets.
//
// The min/day/month windows live in Redis and are genuinely ephemeral. The
// lifetime window (window == 0) does not use Redis: it is consumed from the
// durable LifetimeLedger, so flushing the cache cannot hand the quota back.
var tierWindows = []tierWindow{
	{"month", 30 * 24 * time.Hour, func(l TierLimits) int { return l.PerMonth }},
	{"day", 24 * time.Hour, func(l TierLimits) int { return l.PerDay }},
	{"minute", time.Minute, func(l TierLimits) int { return l.PerMinute }},
	{"lifetime", 0, func(l TierLimits) int { return l.Lifetime }},
}

// LifetimeLedger is the durable record of a user's lifetime consumption
// (FEAT-009). Incr consumes one unit and returns the new total; it must be
// atomic, because the increment *is* the consumption. A ledger that survives
// a cache flush is the whole point: the lifetime ceiling never resets.
type LifetimeLedger interface {
	Incr(ctx context.Context, userID string) (int64, error)
}

// PostgresLifetimeLedger keeps the lifetime counter in the usage_lifetime
// table (migration 027). One UPSERT both consumes the request and reads the
// new total, so concurrent requests cannot lose an increment to a lost update.
type PostgresLifetimeLedger struct{ pool *pgxpool.Pool }

// NewPostgresLifetimeLedger adapts a pool to LifetimeLedger. A nil pool yields
// a ledger whose Incr always fails, which the limiter treats like any other
// store outage: fail open, counted in blueprint_rate_limit_degraded_total.
func NewPostgresLifetimeLedger(pool *pgxpool.Pool) *PostgresLifetimeLedger {
	return &PostgresLifetimeLedger{pool: pool}
}

func (l *PostgresLifetimeLedger) Incr(ctx context.Context, userID string) (int64, error) {
	if l.pool == nil {
		return 0, errors.New("lifetime ledger: no database pool")
	}
	var count int64
	err := l.pool.QueryRow(ctx,
		`INSERT INTO usage_lifetime (user_id, count) VALUES ($1::uuid, 1)
		 ON CONFLICT (user_id) DO UPDATE
		   SET count = usage_lifetime.count + 1, updated_at = NOW()
		 RETURNING count`,
		userID).Scan(&count)
	return count, err
}

// TierRateLimitConfig configures the per-tier limiter. Every field has a
// working zero value.
type TierRateLimitConfig struct {
	Limits   map[Tier]TierLimits     // ceilings; default DefaultTierLimits
	KeyFunc  func(*fiber.Ctx) string // identity; default KeyByIdentity
	TierFunc func(*fiber.Ctx) Tier   // plan source; default TierFromLocals
	// Lifetime is the durable lifetime counter. Without it the lifetime window
	// is skipped — a Redis lifetime counter would reset on FLUSHDB, which is
	// exactly the bug this replaces, so there is deliberately no fallback.
	Lifetime LifetimeLedger
}

// TierRateLimit enforces every window of the caller's tier on top of the
// existing per-route limiter. A nil Redis skips the limiter, mirroring
// RateLimit.
func TierRateLimit(rdb *redis.Client, cfg TierRateLimitConfig) fiber.Handler {
	if rdb == nil {
		return func(c *fiber.Ctx) error { return c.Next() }
	}
	return tierRateLimit(redisStore{rdb}, cfg)
}

func tierRateLimit(store kitmw.Store, cfg TierRateLimitConfig) fiber.Handler {
	limits := cfg.Limits
	if limits == nil {
		limits = DefaultTierLimits
	}
	keyFunc := cfg.KeyFunc
	if keyFunc == nil {
		keyFunc = KeyByIdentity
	}
	tierFunc := cfg.TierFunc
	if tierFunc == nil {
		tierFunc = TierFromLocals
	}
	lifetime := cfg.Lifetime

	return func(c *fiber.Ctx) error {
		tier := tierFunc(c)
		ceilings := limits[tier]
		identity := keyFunc(c)
		keyType := kitmw.KeyType(identity)
		// The lifetime ledger is keyed by account, so only a real user id has
		// one; an anonymous identity (IP-bucketed) has no durable record.
		userID := ""
		if keyType == "user" {
			userID = strings.TrimPrefix(identity, "user:")
		}

		var exceeded, tightest *kitmw.Decision
		for _, w := range tierWindows {
			limit := w.pick(ceilings)
			if limit <= 0 {
				continue // unlimited at this tier
			}

			var d kitmw.Decision
			if w.window == 0 {
				if lifetime == nil || userID == "" {
					continue // no durable account to spend the lifetime allowance
				}
				d = evaluateLifetime(context.Background(), lifetime, userID, limit, keyType)
			} else {
				key := "rl:tier:" + string(tier) + ":" + w.name + ":" + identity
				d = kitmw.Evaluate(context.Background(), store, key, limit, w.window, keyType, shellObserver{})
			}
			d.WindowName = w.name

			if d.Degraded {
				return c.Next() // fail open, already counted
			}
			if !d.Allowed {
				// The windows are ordered slowest-first, so the first refusal
				// is the slowest exceeded window. Stop here: a request already
				// refused must not spend the windows behind it — least of all
				// the durable lifetime counter, which never resets.
				exceeded = &d
				break
			}
			if tightest == nil || d.Remaining < tightest.Remaining {
				tightest = &d
			}
		}

		binding := exceeded
		if binding == nil {
			binding = tightest
		}
		if binding == nil {
			return c.Next() // every window unbounded at this tier
		}
		kitmw.SetHeaders(c, *binding)

		if !binding.Allowed {
			metrics.RateLimitHits.WithLabelValues(binding.KeyType).Inc()
			return kitmw.Reject(c, *binding, fiber.Map{
				"error": "too many requests",
				"tier":  string(tier),
				"limit": binding.WindowName,
			})
		}
		return c.Next()
	}
}

// evaluateLifetime consumes one unit of userID's durable lifetime allowance.
// The ledger write *is* the consumption (one atomic UPSERT), so no separate
// read-modify-write can lose an increment or be undone by a cache flush. A
// ledger failure fails open, exactly like a Redis outage on the other windows.
func evaluateLifetime(ctx context.Context, ledger LifetimeLedger, userID string, max int, keyType string) kitmw.Decision {
	count, err := ledger.Incr(ctx, userID)
	if err != nil {
		shellObserver{}.Degraded(keyType)
		return kitmw.Decision{Allowed: true, Degraded: true, KeyType: keyType}
	}

	d := kitmw.Decision{
		Limit:      max,
		KeyType:    keyType,
		Definitive: true, // never resets, so Retry-After is omitted
	}
	d.Remaining = max - int(count)
	if d.Remaining < 0 {
		d.Remaining = 0
	}
	d.Allowed = int(count) <= max
	return d
}

// TierFromLocals reads the tier an upstream auth layer stored on the request
// (c.Locals("tier"), loaded from users.tier). An absent or unknown tier is the
// free tier, the safe default.
func TierFromLocals(c *fiber.Ctx) Tier {
	tier, _ := c.Locals("tier").(string)
	return NormalizeTier(tier)
}

// NormalizeTier maps arbitrary input to a known tier, defaulting to free.
func NormalizeTier(tier string) Tier {
	switch Tier(strings.ToLower(strings.TrimSpace(tier))) {
	case TierPro:
		return TierPro
	case TierEnterprise:
		return TierEnterprise
	default:
		return TierFree
	}
}

// KeyByIdentity buckets by the authenticated user id, falling back to the IP
// for anonymous callers.
func KeyByIdentity(c *fiber.Ctx) string {
	if id, _ := c.Locals("user_id").(string); id != "" {
		return "user:" + id
	}
	return "ip:" + c.IP()
}

package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// cacheKeyPrefix namespaces identity-scoped cache entries so they stay distinct
// from the raw keys used by rate limiting ("rl:*") and verification tokens
// ("verify:*").
const cacheKeyPrefix = "cache:v1"

// ErrEmptyIdentity is returned by identity-scoped cache operations performed
// without an identity. Caching without one would share a single namespace
// between every caller.
var ErrEmptyIdentity = errors.New("database: cache identity is required")

// ErrEmptyCacheKind is returned when no cache kind is given, which would map
// every value of an identity onto the same key.
var ErrEmptyCacheKind = errors.New("database: cache kind is required")

func NewRedisClient(url string) (*redis.Client, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}

	client := redis.NewClient(opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("ping redis: %w", err)
	}

	return client, nil
}

// CacheKey builds the Redis key for a value of kind cached under identity.
//
// The identity is encoded into the key, so a value cached for one identity can
// never be read back for another. Segments are escaped before they are joined:
// without that, CacheKey("a:b", "x") and CacheKey("a", "b:x") would collide and
// two identities would share a single entry.
func CacheKey(identity, kind string) (string, error) {
	if identity == "" {
		return "", ErrEmptyIdentity
	}
	if kind == "" {
		return "", ErrEmptyCacheKind
	}
	return strings.Join([]string{
		cacheKeyPrefix,
		escapeCacheKeySegment(identity),
		escapeCacheKeySegment(kind),
	}, ":"), nil
}

var cacheKeySegmentEscaper = strings.NewReplacer("%", "%25", ":", "%3A")

func escapeCacheKeySegment(segment string) string {
	return cacheKeySegmentEscaper.Replace(segment)
}

// BusinessWindow declares the recurring daily window that cache lifetimes
// depend on. Inside the window the cached value goes stale quickly, so the TTL
// is short; outside it the last known value stays cached longer, which keeps
// the entry from being refreshed at the moment the window opens. A window
// whose Start equals End covers the whole day, and a Start after End wraps past
// midnight.
type BusinessWindow struct {
	Location  *time.Location // calendar the window is read in; nil means UTC
	Start     time.Duration  // offset from local midnight, inclusive
	End       time.Duration  // offset from local midnight, exclusive
	OpenTTL   time.Duration  // cache lifetime inside the window
	ClosedTTL time.Duration  // cache lifetime outside the window
}

// InWindow reports whether t falls inside the declared window.
func (w BusinessWindow) InWindow(t time.Time) bool {
	loc := w.Location
	if loc == nil {
		loc = time.UTC
	}
	lt := t.In(loc)
	offset := time.Duration(lt.Hour())*time.Hour +
		time.Duration(lt.Minute())*time.Minute +
		time.Duration(lt.Second())*time.Second +
		time.Duration(lt.Nanosecond())

	switch {
	case w.Start == w.End:
		return true
	case w.Start < w.End:
		return offset >= w.Start && offset < w.End
	default:
		return offset >= w.Start || offset < w.End
	}
}

// TTL returns the cache lifetime declared for the window state at t.
func (w BusinessWindow) TTL(t time.Time) time.Duration {
	if w.InWindow(t) {
		return w.OpenTTL
	}
	return w.ClosedTTL
}

// DefaultBusinessWindow is the business calendar this kit ships with: business
// hours run 09:00-18:00 UTC, cached values live one minute during them and
// fifteen minutes outside. Callers with a different calendar declare their own
// BusinessWindow and pass it to SetIdentityCache.
func DefaultBusinessWindow() BusinessWindow {
	return BusinessWindow{
		Location:  time.UTC,
		Start:     9 * time.Hour,
		End:       18 * time.Hour,
		OpenTTL:   time.Minute,
		ClosedTTL: 15 * time.Minute,
	}
}

// SetIdentityCache stores value in Redis under identity's namespace, expiring
// with the TTL that window declares for t. A nil client (Redis unavailable)
// makes the write a no-op so callers keep working without a cache.
func SetIdentityCache(ctx context.Context, rdb *redis.Client, identity, kind string, value any, window BusinessWindow, t time.Time) error {
	key, err := CacheKey(identity, kind)
	if err != nil {
		return err
	}
	if rdb == nil {
		return nil
	}
	return rdb.Set(ctx, key, value, window.TTL(t)).Err()
}

// GetIdentityCache reads a value written by SetIdentityCache. It returns
// redis.Nil when the identity has nothing cached.
func GetIdentityCache(ctx context.Context, rdb *redis.Client, identity, kind string) (string, error) {
	key, err := CacheKey(identity, kind)
	if err != nil {
		return "", err
	}
	if rdb == nil {
		return "", redis.Nil
	}
	return rdb.Get(ctx, key).Result()
}

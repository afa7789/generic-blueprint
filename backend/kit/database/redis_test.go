package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/afa/blueprint/kit/database"
)

func TestCacheKey_IsolatesIdentities(t *testing.T) {
	alice, err := database.CacheKey("alice", "profile")
	if err != nil {
		t.Fatalf("CacheKey(alice, profile): %v", err)
	}
	bob, err := database.CacheKey("bob", "profile")
	if err != nil {
		t.Fatalf("CacheKey(bob, profile): %v", err)
	}
	if alice == bob {
		t.Fatalf("different identities share the key %q", alice)
	}

	aliceFeed, err := database.CacheKey("alice", "feed")
	if err != nil {
		t.Fatalf("CacheKey(alice, feed): %v", err)
	}
	if aliceFeed == alice {
		t.Fatalf("different kinds share the key %q", alice)
	}

	again, err := database.CacheKey("alice", "profile")
	if err != nil {
		t.Fatalf("CacheKey(alice, profile): %v", err)
	}
	if again != alice {
		t.Fatalf("key is not stable: %q != %q", again, alice)
	}
}

func TestCacheKey_KeepsSegmentBoundaries(t *testing.T) {
	// identity "a:b" + kind "x" and identity "a" + kind "b:x" must not collapse
	// onto the same key, or two identities would share one entry.
	colonInIdentity, err := database.CacheKey("a:b", "x")
	if err != nil {
		t.Fatalf("CacheKey(a:b, x): %v", err)
	}
	colonInKind, err := database.CacheKey("a", "b:x")
	if err != nil {
		t.Fatalf("CacheKey(a, b:x): %v", err)
	}
	if colonInIdentity == colonInKind {
		t.Fatalf("segment boundaries collapsed into %q", colonInIdentity)
	}
}

func TestCacheKey_RequiresIdentityAndKind(t *testing.T) {
	if _, err := database.CacheKey("", "profile"); !errors.Is(err, database.ErrEmptyIdentity) {
		t.Fatalf("empty identity: want ErrEmptyIdentity, got %v", err)
	}
	if _, err := database.CacheKey("alice", ""); !errors.Is(err, database.ErrEmptyCacheKind) {
		t.Fatalf("empty kind: want ErrEmptyCacheKind, got %v", err)
	}
}

func TestBusinessWindow_TTLFollowsWindow(t *testing.T) {
	window := database.BusinessWindow{
		Location:  time.UTC,
		Start:     9 * time.Hour,
		End:       18 * time.Hour,
		OpenTTL:   time.Minute,
		ClosedTTL: 15 * time.Minute,
	}

	at := func(hour, minute int) time.Time {
		return time.Date(2026, time.September, 18, hour, minute, 0, 0, time.UTC)
	}

	cases := []struct {
		name string
		when time.Time
		want time.Duration
	}{
		{"at open", at(9, 0), time.Minute},
		{"inside", at(12, 30), time.Minute},
		{"before open", at(8, 59), 15 * time.Minute},
		{"at close", at(18, 0), 15 * time.Minute},
		{"after close", at(23, 0), 15 * time.Minute},
	}
	for _, tc := range cases {
		if got := window.TTL(tc.when); got != tc.want {
			t.Errorf("%s (%s): want %s, got %s", tc.name, tc.when, tc.want, got)
		}
	}
}

func TestBusinessWindow_WrapsMidnight(t *testing.T) {
	window := database.BusinessWindow{
		Location:  time.UTC,
		Start:     22 * time.Hour,
		End:       6 * time.Hour,
		OpenTTL:   time.Minute,
		ClosedTTL: 15 * time.Minute,
	}

	at := func(hour int) time.Time {
		return time.Date(2026, time.September, 18, hour, 0, 0, 0, time.UTC)
	}

	for _, hour := range []int{22, 23, 0, 5} {
		if !window.InWindow(at(hour)) {
			t.Errorf("%02d:00 should be inside the overnight window", hour)
		}
		if got := window.TTL(at(hour)); got != time.Minute {
			t.Errorf("%02d:00: want open TTL %s, got %s", hour, time.Minute, got)
		}
	}
	for _, hour := range []int{6, 12, 21} {
		if window.InWindow(at(hour)) {
			t.Errorf("%02d:00 should be outside the overnight window", hour)
		}
	}
}

func TestBusinessWindow_ReadsDeclaredCalendar(t *testing.T) {
	saoPaulo := time.FixedZone("BRT", -3*60*60)
	window := database.BusinessWindow{
		Location:  saoPaulo,
		Start:     9 * time.Hour,
		End:       18 * time.Hour,
		OpenTTL:   time.Minute,
		ClosedTTL: 15 * time.Minute,
	}

	// 19:00 UTC is 16:00 in Sao Paulo: inside the window there, outside in UTC.
	when := time.Date(2026, time.September, 18, 19, 0, 0, 0, time.UTC)
	if !window.InWindow(when) {
		t.Fatalf("%s should be inside 09:00-18:00 BRT", when)
	}
	if got := window.TTL(when); got != time.Minute {
		t.Fatalf("want open TTL, got %s", got)
	}
}

func TestDefaultBusinessWindow_DeclaresDistinctTTLs(t *testing.T) {
	window := database.DefaultBusinessWindow()

	inside := time.Date(2026, time.September, 18, 10, 0, 0, 0, time.UTC)
	outside := time.Date(2026, time.September, 18, 3, 0, 0, 0, time.UTC)

	open, closed := window.TTL(inside), window.TTL(outside)
	if open == closed {
		t.Fatalf("declared window does not change the TTL (both %s)", open)
	}
	if open > closed {
		t.Fatalf("cached values age longer inside the business window (%s > %s)", open, closed)
	}
}

func TestIdentityCache_WithoutRedisIsANoop(t *testing.T) {
	ctx := context.Background()
	window := database.DefaultBusinessWindow()
	now := time.Date(2026, time.September, 18, 10, 0, 0, 0, time.UTC)

	// Redis is optional: writes are dropped and reads report a miss so callers
	// fall back to their source of truth instead of failing.
	if err := database.SetIdentityCache(ctx, nil, "alice", "profile", "value", window, now); err != nil {
		t.Fatalf("SetIdentityCache without redis: %v", err)
	}
	if _, err := database.GetIdentityCache(ctx, nil, "alice", "profile"); !errors.Is(err, redis.Nil) {
		t.Fatalf("GetIdentityCache without redis: want redis.Nil, got %v", err)
	}

	// An identity is required even when there is no client to write to.
	if err := database.SetIdentityCache(ctx, nil, "", "profile", "value", window, now); !errors.Is(err, database.ErrEmptyIdentity) {
		t.Fatalf("empty identity: want ErrEmptyIdentity, got %v", err)
	}
	if _, err := database.GetIdentityCache(ctx, nil, "", "profile"); !errors.Is(err, database.ErrEmptyIdentity) {
		t.Fatalf("empty identity: want ErrEmptyIdentity, got %v", err)
	}
}

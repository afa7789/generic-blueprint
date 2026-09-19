package database

import (
	"context"
	"time"

	kitdatabase "github.com/afa/blueprint/kit/database"
	"github.com/redis/go-redis/v9"
)

// The identity-scoped cache primitives live in the database kit
// (github.com/afa/blueprint/kit/database) since task T-52; the re-exports below
// keep the shell's callers compiling against the unchanged API.
//
// ponytail: pass-through shim; delete it and this file once cmd/ and
// internal/ import the kit directly.

// ErrEmptyIdentity and ErrEmptyCacheKind are the database kit's identity-scoped
// cache errors, re-exported so shell callers keep matching on the same values.
var (
	ErrEmptyIdentity  = kitdatabase.ErrEmptyIdentity
	ErrEmptyCacheKind = kitdatabase.ErrEmptyCacheKind
)

// BusinessWindow is the kit's cache-lifetime window type.
type BusinessWindow = kitdatabase.BusinessWindow

// NewRedisClient builds a Redis client from url, delegating to the database kit.
func NewRedisClient(url string) (*redis.Client, error) {
	return kitdatabase.NewRedisClient(url)
}

// CacheKey builds the identity-scoped cache key, delegating to the database kit.
func CacheKey(identity, kind string) (string, error) {
	return kitdatabase.CacheKey(identity, kind)
}

// DefaultBusinessWindow returns the kit's default business calendar.
func DefaultBusinessWindow() BusinessWindow {
	return kitdatabase.DefaultBusinessWindow()
}

// SetIdentityCache stores a value under identity, delegating to the database kit.
func SetIdentityCache(ctx context.Context, rdb *redis.Client, identity, kind string, value any, window BusinessWindow, t time.Time) error {
	return kitdatabase.SetIdentityCache(ctx, rdb, identity, kind, value, window, t)
}

// GetIdentityCache reads a value written by SetIdentityCache, delegating to the
// database kit.
func GetIdentityCache(ctx context.Context, rdb *redis.Client, identity, kind string) (string, error) {
	return kitdatabase.GetIdentityCache(ctx, rdb, identity, kind)
}

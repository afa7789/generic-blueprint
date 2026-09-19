// Package database is the Blueprint database kit: Postgres pool and Redis client
// built from an explicit connection string, without package-level state.
//
// It is a standalone Go module (github.com/afa/blueprint/kit/database) released
// under the tag database/vX.Y.Z and consumed by shell projects through the
// workspace or a pinned version. It never imports backend/internal/** — the
// boundary is enforced by backend/kit/check-boundary.sh, not by review.
//
// The connection primitives (db.go, redis.go) land here in task T-52, the
// drift-zero extraction pilot.
package database

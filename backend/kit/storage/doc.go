// Package storage is the Blueprint object-storage kit: one abstraction over a
// local filesystem and any S3-compatible bucket (AWS S3, Cloudflare R2, MinIO),
// plus the two-phase content-addressed upload built on top of it.
//
// It is a standalone Go module (github.com/afa/blueprint/kit/storage) released
// under the tag storage/vX.Y.Z and consumed by shell projects through the
// workspace or a pinned version. It never imports backend/internal/** — the
// boundary is enforced by backend/kit/check-boundary.sh, not by review.
//
// # Single interface
//
// ObjectStore is the whole storage surface: Put, Presign, Head, Get, List,
// Delete. LocalStore and S3Store are the two implementations; contract_test.go
// runs the same suite against both to prove they are interchangeable.
//
// # Two-phase content-addressed upload
//
// BlobStore orchestrates initiate → browser PUT direct to storage → commit:
//
//	ticket, _ := blobs.Initiate(ctx, UploadRequest{Hash: sha256Hex, Size: n})
//	// the browser PUTs its bytes straight to ticket.URL; the API binary never
//	// sees the body.
//	blob, _ := blobs.Commit(ctx, sha256Hex)   // idempotent by hash
//	blobs.Release(ctx, sha256Hex)             // publish out of quarantine
//
// Objects are keyed by their SHA-256 and written immutably: storing the same
// hash twice is a no-op. An uploaded object lives in quarantine until Release
// copies it to the public prefix, so a quarantined blob is not served publicly
// (GET/HEAD return ErrNotFound).
//
// # Typed 404
//
// Every backend normalises a missing object to ErrNotFound, wrapped where
// context helps; callers branch on IsNotFound instead of matching provider
// error strings.
//
// # Configuration
//
// Every constructor takes an explicit config struct (LocalConfig, S3Config,
// BlobConfig) and there is no package-level state, so two stores can coexist
// in one process.
package storage

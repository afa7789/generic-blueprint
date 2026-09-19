package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

// Sentinel errors. A missing object is always ErrNotFound — never a provider
// string, never a bare error — so callers can branch with IsNotFound.
var (
	// ErrNotFound is returned when an object does not exist.
	ErrNotFound = errors.New("storage: object not found")
	// ErrInvalidInput is returned for a malformed key, hash, config or request.
	ErrInvalidInput = errors.New("storage: invalid input")
	// ErrQuarantined is returned when a quarantined blob is served publicly.
	ErrQuarantined = errors.New("storage: object is quarantined")
)

// IsNotFound reports whether err is, or wraps, ErrNotFound.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

// IsInvalidInput reports whether err is, or wraps, ErrInvalidInput.
func IsInvalidInput(err error) bool { return errors.Is(err, ErrInvalidInput) }

// IsQuarantined reports whether err is, or wraps, ErrQuarantined.
func IsQuarantined(err error) bool { return errors.Is(err, ErrQuarantined) }

// PresignOp is the HTTP method an object may be presigned for.
type PresignOp string

const (
	// PresignGet presigns a download.
	PresignGet PresignOp = "GET"
	// PresignPut presigns a direct upload.
	PresignPut PresignOp = "PUT"
)

// ObjectInfo is the metadata Head returns and List yields per object.
type ObjectInfo struct {
	Key         string
	Size        int64
	ContentType string
	ETag        string
	ModTime     time.Time
}

// ObjectStore is the single storage abstraction: the same interface over a
// local filesystem and any S3-compatible bucket. Missing objects surface as
// ErrNotFound from Head and Get.
//
// Put is a low-level unconditional write; immutability by content hash is a
// property of BlobStore, which sits on top of ObjectStore.
type ObjectStore interface {
	// Put writes body under key, replacing any existing object.
	Put(ctx context.Context, key string, body io.Reader, contentType string) error
	// Presign returns a URL authorising op on key for ttl. Clients PUT or GET
	// the bytes directly against that URL.
	Presign(ctx context.Context, key string, op PresignOp, ttl time.Duration) (string, error)
	// Head returns key's metadata, or ErrNotFound.
	Head(ctx context.Context, key string) (ObjectInfo, error)
	// Get returns key's bytes, or ErrNotFound.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// List returns every object whose key begins with prefix, sorted by key.
	List(ctx context.Context, prefix string) ([]ObjectInfo, error)
	// Delete removes key. A missing key is not an error: Delete is idempotent.
	Delete(ctx context.Context, key string) error
}

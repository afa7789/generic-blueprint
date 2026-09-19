package domain

import (
	"context"
	"io"
	"time"

	kitstorage "github.com/afa/blueprint/kit/storage"
)

// Storage is the legacy single-shot upload surface: the API binary reads the
// multipart body and writes it itself. Deprecated in favour of BlobStore, which
// presigns a direct browser→storage PUT and never carries the bytes through the
// API. Migrated call sites (UploadFormFile) are tracked by T-11.
//
// URL contract — read carefully before persisting Upload's return value:
//
//   - LocalStorage.Upload returns a stable, non-expiring relative path
//     (e.g. "/static/covers/xyz.png") served by the app's static handler.
//     Safe to persist in the database.
//
//   - S3Storage.Upload returns a presigned GET URL valid for 24h. Storing
//     it directly will produce broken links after expiry. Callers that
//     need durable links should persist the key and call SignedURL on
//     read, or proxy reads through the backend.
//
// SignedURL is always a time-limited URL. For LocalStorage it returns the
// same stable path as Upload (TTL is advisory and ignored). For S3Storage
// it returns a fresh presigned URL valid for ttl.
type Storage interface {
	Upload(ctx context.Context, key string, r io.Reader, contentType string) (url string, err error)
	Download(ctx context.Context, key string) (io.ReadCloser, error)
	Exists(ctx context.Context, key string) (bool, error)
	SignedURL(ctx context.Context, key string, ttl time.Duration) (string, error)
	Delete(ctx context.Context, key string) error
}

// The canonical object-storage primitive (FEAT-028/029/030) lives in
// github.com/afa/blueprint/kit/storage. These are aliases, not copies: the kit
// owns the single definition and the shell composes it. main.go builds one
// *BlobStore from LocalConfig or S3Config and injects it into AdminHandler.
type (
	// ObjectStore is the single Put/Presign/Head/Get/List/Delete abstraction
	// implemented for local and S3-compatible backends.
	ObjectStore = kitstorage.ObjectStore
	// BlobStore adds the two-phase, content-addressed, quarantine-gated upload.
	BlobStore = kitstorage.BlobStore
	// BlobConfig names the public/quarantine/incoming key namespaces.
	BlobConfig = kitstorage.BlobConfig
	// Blob is a stored content-addressed artifact.
	Blob = kitstorage.Blob
	// UploadRequest describes a two-phase upload (client-computed SHA-256).
	UploadRequest = kitstorage.UploadRequest
	// UploadTicket is where the browser PUTs its bytes.
	UploadTicket = kitstorage.UploadTicket
	// PresignOp selects GET or PUT when presigning.
	PresignOp = kitstorage.PresignOp
	// ObjectInfo is object metadata.
	ObjectInfo = kitstorage.ObjectInfo
)

// Storage sentinels the kit returns, re-exported so HTTP handlers can map a
// missing object to 404 and a quarantined blob to 403 without importing the kit.
var (
	// ErrObjectNotFound maps to 404.
	ErrObjectNotFound = kitstorage.ErrNotFound
	// ErrObjectInvalidInput maps to 400.
	ErrObjectInvalidInput = kitstorage.ErrInvalidInput
	// ErrObjectQuarantined maps to 403.
	ErrObjectQuarantined = kitstorage.ErrQuarantined
)

// Presign operation constants re-exported for callers.
const (
	PresignGet = kitstorage.PresignGet
	PresignPut = kitstorage.PresignPut
)

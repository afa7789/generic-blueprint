package storage

import (
	"context"
	"errors"

	kitstorage "github.com/afa/blueprint/kit/storage"
)

// Blobs is the two-phase upload surface the admin handler drives. The bare kit
// store satisfies it, and so does ScannedBlobStore — which is how the malware
// scanner is injected without the handler knowing about it.
type Blobs interface {
	Initiate(ctx context.Context, req kitstorage.UploadRequest) (kitstorage.UploadTicket, error)
	Commit(ctx context.Context, hash string) (kitstorage.Blob, error)
	Release(ctx context.Context, hash string) (kitstorage.Blob, error)
	IsQuarantined(ctx context.Context, hash string) (bool, error)
	PublicHead(ctx context.Context, hash string) (kitstorage.ObjectInfo, error)
}

// Both the bare kit store and the scanning wrapper are injectable where a
// Blobs is expected, so wrapping is the only change the wiring needs.
var (
	_ Blobs = (*kitstorage.BlobStore)(nil)
	_ Blobs = (*ScannedBlobStore)(nil)
)

// ScannedBlobStore wraps the kit's two-phase store and refuses to commit an
// object the scanner flags (FEAT-017). The scan happens once, at Commit, which
// is the only moment the bytes are on the server's side of the flow: Initiate
// hands the browser a presigned URL and the bytes go straight to storage.
type ScannedBlobStore struct {
	*kitstorage.BlobStore
	scanner Scanner
}

// NewScannedBlobStore wraps blobs with scanner. A nil scanner means no scanner
// configured, which is NoOpScanner — never "skip the check".
func NewScannedBlobStore(blobs *kitstorage.BlobStore, scanner Scanner) *ScannedBlobStore {
	if scanner == nil {
		scanner = NoOpScanner{}
	}
	return &ScannedBlobStore{BlobStore: blobs, scanner: scanner}
}

// Commit scans the staged bytes and, when they are clean, delegates to the kit
// store. A flagged object is never moved into quarantine: the hash stays
// uncommitted and the staged bytes are dropped, so a retry starts from the
// browser's copy instead of from known malware. A scanner failure is propagated
// as-is — the upload stays staged and can be retried.
//
// A hash with nothing staged (already committed or released) skips the scan
// and goes straight to the kit store: those bytes were scanned on the way into
// quarantine, and Commit is idempotent for them.
func (s *ScannedBlobStore) Commit(ctx context.Context, hash string) (kitstorage.Blob, error) {
	key := s.IncomingKey(hash)
	staged, err := s.BlobStore.Store().Get(ctx, key)
	switch {
	case err == nil:
		scanErr := s.scanner.Scan(ctx, staged)
		_ = staged.Close()
		if scanErr != nil {
			if errors.Is(scanErr, ErrMalware) {
				_ = s.BlobStore.Store().Delete(ctx, key)
			}
			return kitstorage.Blob{}, scanErr
		}
	case kitstorage.IsNotFound(err):
		// Nothing staged: the kit store reports the existing blob or ErrNotFound.
	default:
		return kitstorage.Blob{}, err
	}
	return s.BlobStore.Commit(ctx, hash)
}

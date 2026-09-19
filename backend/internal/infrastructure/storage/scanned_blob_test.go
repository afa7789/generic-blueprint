package storage_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	kitstorage "github.com/afa/blueprint/kit/storage"

	"github.com/afa/blueprint/backend/internal/infrastructure/storage"
)

// stubScanner stands in for ClamAV: it records what it scanned and returns the
// configured verdict.
type stubScanner struct {
	verdict error
	seen    *bytes.Buffer
}

func (s stubScanner) Scan(_ context.Context, r io.Reader) error {
	if s.seen != nil {
		_, _ = io.Copy(s.seen, r)
	}
	return s.verdict
}

func newTestBlobs(t *testing.T) (*kitstorage.BlobStore, kitstorage.ObjectStore) {
	t.Helper()
	store, err := kitstorage.NewLocalStore(kitstorage.LocalConfig{
		Root:       t.TempDir(),
		BaseURL:    "http://127.0.0.1:1/static",
		SigningKey: []byte("test-signing-key"),
	})
	if err != nil {
		t.Fatalf("local store: %v", err)
	}
	blobs, err := kitstorage.NewBlobStore(store, kitstorage.BlobConfig{})
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	return blobs, store
}

// stage plays the browser's half of the flow: the bytes land under the incoming
// key via the presigned PUT, and the hash identifies them.
func stage(t *testing.T, blobs *kitstorage.BlobStore, body []byte) string {
	t.Helper()
	hash := kitstorage.HexSHA256(body)
	if err := blobs.Store().Put(context.Background(), blobs.IncomingKey(hash), bytes.NewReader(body), "image/png"); err != nil {
		t.Fatalf("stage upload: %v", err)
	}
	return hash
}

// The whole chain, no stubs: kit BlobStore over a real local store, the real
// ClamAV TCP scanner, a clamd that answers FOUND. Nothing reaches quarantine.
func TestScannedBlobStore_ClamAVRefusesFlaggedUpload(t *testing.T) {
	ctx := context.Background()
	blobs, store := newTestBlobs(t)
	body := []byte("X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*")
	hash := stage(t, blobs, body)

	addr, seen := startFakeClamd(t, "stream: Eicar-Test-Signature FOUND\x00")
	scanner := storage.NewScanner(storage.ScanConfig{Addr: addr, Timeout: 5 * time.Second})
	guarded := storage.NewScannedBlobStore(blobs, scanner)

	if _, err := guarded.Commit(ctx, hash); !errors.Is(err, storage.ErrMalware) {
		t.Fatalf("commit of flagged upload: got %v, want ErrMalware", err)
	}
	if got := seen(); !bytes.Equal(got, body) {
		t.Errorf("clamd scanned %d bytes, want %d", len(got), len(body))
	}
	if _, err := store.Head(ctx, blobs.QuarantineKey(hash)); !kitstorage.IsNotFound(err) {
		t.Errorf("flagged upload reached quarantine: %v", err)
	}
}

func TestScannedBlobStore_RefusesFlaggedUpload(t *testing.T) {
	ctx := context.Background()
	blobs, store := newTestBlobs(t)
	body := []byte("malicious payload")
	hash := stage(t, blobs, body)

	seen := &bytes.Buffer{}
	guarded := storage.NewScannedBlobStore(blobs, stubScanner{verdict: storage.ErrMalware, seen: seen})

	if _, err := guarded.Commit(ctx, hash); !errors.Is(err, storage.ErrMalware) {
		t.Fatalf("commit of flagged upload: got %v, want ErrMalware", err)
	}
	if got := seen.Bytes(); !bytes.Equal(got, body) {
		t.Errorf("scanner saw %d bytes, want %d", len(got), len(body))
	}
	if _, err := store.Head(ctx, blobs.QuarantineKey(hash)); !kitstorage.IsNotFound(err) {
		t.Errorf("flagged upload reached quarantine: %v", err)
	}
	if _, err := blobs.PublicHead(ctx, hash); !kitstorage.IsNotFound(err) {
		t.Errorf("flagged upload is publicly readable: %v", err)
	}
	if _, err := store.Head(ctx, blobs.IncomingKey(hash)); !kitstorage.IsNotFound(err) {
		t.Errorf("flagged bytes are still staged for a retry: %v", err)
	}
}

func TestScannedBlobStore_CommitsCleanUpload(t *testing.T) {
	ctx := context.Background()
	blobs, store := newTestBlobs(t)
	hash := stage(t, blobs, []byte("clean payload"))

	guarded := storage.NewScannedBlobStore(blobs, nil) // nil = no scanner configured

	blob, err := guarded.Commit(ctx, hash)
	if err != nil {
		t.Fatalf("commit of clean upload: %v", err)
	}
	if !blob.Quarantined {
		t.Errorf("clean upload not quarantined: %+v", blob)
	}
	if _, err := store.Head(ctx, blobs.QuarantineKey(hash)); err != nil {
		t.Errorf("clean upload missing from quarantine: %v", err)
	}
	// Quarantine is not publication.
	if _, err := blobs.PublicHead(ctx, hash); !kitstorage.IsNotFound(err) {
		t.Errorf("quarantined upload is publicly readable: %v", err)
	}
}

// Committing the same hash twice stays idempotent once the scanner is in the
// path: the second commit reads the quarantine copy, not staged bytes.
func TestScannedBlobStore_CommitIsIdempotent(t *testing.T) {
	ctx := context.Background()
	blobs, _ := newTestBlobs(t)
	hash := stage(t, blobs, []byte("clean payload"))

	if _, err := storage.NewScannedBlobStore(blobs, nil).Commit(ctx, hash); err != nil {
		t.Fatalf("first commit: %v", err)
	}
	// A scanner that flags everything must not see the already-committed bytes.
	seen := &bytes.Buffer{}
	blob, err := storage.NewScannedBlobStore(blobs, stubScanner{verdict: storage.ErrMalware, seen: seen}).Commit(ctx, hash)
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	if !blob.Quarantined || seen.Len() != 0 {
		t.Errorf("second commit re-scanned or rewrote the blob: blob=%+v seen=%d", blob, seen.Len())
	}
}

// With no scanner configured (CLAMAV_ADDR unset) the guard must not change the
// commit outcome: same shape of Blob, same objects left behind as the bare kit
// store — the no-op path is the today path.
func TestScannedBlobStore_NoScannerMatchesBareStore(t *testing.T) {
	ctx := context.Background()
	blobs, store := newTestBlobs(t)
	bareHash := stage(t, blobs, []byte("payload A"))
	guardedHash := stage(t, blobs, []byte("payload B"))

	bare, err := blobs.Commit(ctx, bareHash)
	if err != nil {
		t.Fatalf("bare commit: %v", err)
	}
	guarded, err := storage.NewScannedBlobStore(blobs, nil).Commit(ctx, guardedHash)
	if err != nil {
		t.Fatalf("guarded commit: %v", err)
	}

	if bare.Quarantined != guarded.Quarantined || bare.Size != guarded.Size || bare.ContentType != guarded.ContentType {
		t.Errorf("guarded commit differs from bare: bare=%+v guarded=%+v", bare, guarded)
	}
	for _, hash := range []string{bareHash, guardedHash} {
		if _, err := store.Head(ctx, blobs.QuarantineKey(hash)); err != nil {
			t.Errorf("quarantined object for %s: %v", hash, err)
		}
		if _, err := store.Head(ctx, blobs.IncomingKey(hash)); !kitstorage.IsNotFound(err) {
			t.Errorf("staging object for %s still present: %v", hash, err)
		}
	}
}

package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// contractBackend is one implementation under the shared contract. abs turns a
// presigned URL into one the test's plain HTTP client can call: identity for a
// remote bucket, host-prefixing for the local handler whose Presign returns a
// root-relative path.
type contractBackend struct {
	name  string
	store ObjectStore
	abs   func(string) string
}

var namespaceSeq atomic.Int64

func uniqueNamespace(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("contract-%d-%d/", time.Now().UnixNano(), namespaceSeq.Add(1))
}

// runObjectStoreContract exercises the single ObjectStore interface. Every
// assertion is backend-agnostic: it passes only if local and S3 behave alike.
func runObjectStoreContract(t *testing.T, b contractBackend) {
	t.Helper()
	ctx := context.Background()
	ns := uniqueNamespace(t)

	t.Run(b.name+"/put-get-head", func(t *testing.T) {
		key := ns + "hello.txt"
		want := []byte("hello world")
		if err := b.store.Put(ctx, key, bytes.NewReader(want), "text/plain"); err != nil {
			t.Fatalf("Put: %v", err)
		}
		rc, err := b.store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		got, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !bytes.Equal(got, want) {
			t.Fatalf("Get mismatch: got %q want %q", got, want)
		}
		info, err := b.store.Head(ctx, key)
		if err != nil {
			t.Fatalf("Head: %v", err)
		}
		if info.Size != int64(len(want)) {
			t.Fatalf("Head size = %d, want %d", info.Size, len(want))
		}
	})

	t.Run(b.name+"/missing-is-typed-not-found", func(t *testing.T) {
		if _, err := b.store.Get(ctx, ns+"absent"); !IsNotFound(err) {
			t.Fatalf("Get(missing) err = %v, want ErrNotFound", err)
		}
		if _, err := b.store.Head(ctx, ns+"absent"); !IsNotFound(err) {
			t.Fatalf("Head(missing) err = %v, want ErrNotFound", err)
		}
	})

	t.Run(b.name+"/list-prefix", func(t *testing.T) {
		for _, k := range []string{ns + "a/1.txt", ns + "a/2.txt", ns + "b/3.txt"} {
			if err := b.store.Put(ctx, k, strings.NewReader("x"), "text/plain"); err != nil {
				t.Fatalf("Put(%s): %v", k, err)
			}
		}
		got, err := b.store.List(ctx, ns+"a/")
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("List(%sa/) = %d objects, want 2", ns, len(got))
		}
		for _, o := range got {
			if !strings.HasPrefix(o.Key, ns+"a/") {
				t.Fatalf("List returned %q outside prefix", o.Key)
			}
		}
	})

	t.Run(b.name+"/delete-is-idempotent", func(t *testing.T) {
		key := ns + "del.txt"
		if err := b.store.Put(ctx, key, strings.NewReader("bye"), "text/plain"); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := b.store.Delete(ctx, key); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, err := b.store.Get(ctx, key); !IsNotFound(err) {
			t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
		}
		if err := b.store.Delete(ctx, key); err != nil {
			t.Fatalf("Delete(missing) = %v, want nil", err)
		}
	})

	t.Run(b.name+"/presign-get-serves-bytes", func(t *testing.T) {
		key := ns + "get.txt"
		want := []byte("presigned download")
		if err := b.store.Put(ctx, key, bytes.NewReader(want), "text/plain"); err != nil {
			t.Fatalf("Put: %v", err)
		}
		url, err := b.store.Presign(ctx, key, PresignGet, time.Minute)
		if err != nil {
			t.Fatalf("Presign(GET): %v", err)
		}
		resp, err := http.Get(b.abs(url))
		if err != nil {
			t.Fatalf("GET presigned: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("presigned GET status = %d, want 200", resp.StatusCode)
		}
		got, _ := io.ReadAll(resp.Body)
		if !bytes.Equal(got, want) {
			t.Fatalf("presigned GET body mismatch")
		}
	})

	t.Run(b.name+"/presign-put-writes-directly", func(t *testing.T) {
		key := ns + "put-direct.bin"
		want := []byte("bytes sent straight to storage")
		url, err := b.store.Presign(ctx, key, PresignPut, time.Minute)
		if err != nil {
			t.Fatalf("Presign(PUT): %v", err)
		}
		req, _ := http.NewRequest(http.MethodPut, b.abs(url), bytes.NewReader(want))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("PUT presigned: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Fatalf("presigned PUT status = %d, want 2xx", resp.StatusCode)
		}
		rc, err := b.store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get after presigned PUT: %v", err)
		}
		defer func() { _ = rc.Close() }()
		got, _ := io.ReadAll(rc)
		if !bytes.Equal(got, want) {
			t.Fatalf("presigned PUT stored %q, want %q", got, want)
		}
	})
}

// runBlobContract exercises the two-phase, content-addressed, immutable upload
// with quarantine. It runs against each backend unchanged.
func runBlobContract(t *testing.T, b contractBackend) {
	t.Helper()
	ctx := context.Background()

	t.Run(b.name+"/two-phase-quarantine-release", func(t *testing.T) {
		blobs, err := NewBlobStore(b.store, BlobConfig{PresignTTL: 5 * time.Minute})
		if err != nil {
			t.Fatalf("NewBlobStore: %v", err)
		}
		content := []byte("two phase upload payload")
		hash := HexSHA256(content)

		ticket, err := blobs.Initiate(ctx, UploadRequest{Hash: hash, Size: int64(len(content)), ContentType: "text/plain"})
		if err != nil {
			t.Fatalf("Initiate: %v", err)
		}
		if ticket.AlreadyStored {
			t.Fatalf("Initiate reported AlreadyStored for a fresh hash")
		}
		if ticket.Method != http.MethodPut {
			t.Fatalf("ticket method = %q, want PUT", ticket.Method)
		}
		// The browser PUTs directly to storage; the API binary is not in the path.
		// It carries the content type it declared, which is what Commit checks.
		req, _ := http.NewRequest(http.MethodPut, b.abs(ticket.URL), bytes.NewReader(content))
		req.Header.Set("Content-Type", "text/plain")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("direct PUT: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Fatalf("direct PUT status = %d, want 2xx", resp.StatusCode)
		}

		blob, err := blobs.Commit(ctx, hash)
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		if !blob.Quarantined {
			t.Fatalf("Commit left blob unquarantined")
		}
		if blob.Size != int64(len(content)) {
			t.Fatalf("Commit size = %d, want %d", blob.Size, len(content))
		}
		if blob.ContentType != "text/plain" {
			t.Fatalf("Commit content type = %q, want the declared text/plain", blob.ContentType)
		}
		countAfterFirst := countHashObjects(t, blobs, hash)
		if countAfterFirst != 1 {
			t.Fatalf("object count after first commit = %d, want 1", countAfterFirst)
		}

		// Commit again with the same hash must not duplicate the object.
		if _, err := blobs.Commit(ctx, hash); err != nil {
			t.Fatalf("second Commit: %v", err)
		}
		if n := countHashObjects(t, blobs, hash); n != countAfterFirst {
			t.Fatalf("second commit changed object count %d -> %d", countAfterFirst, n)
		}
		// Re-initiate reports AlreadyStored and hands back no upload URL.
		again, err := blobs.Initiate(ctx, UploadRequest{Hash: hash})
		if err != nil {
			t.Fatalf("re-Initiate: %v", err)
		}
		if !again.AlreadyStored || again.URL != "" {
			t.Fatalf("re-Initiate = %+v, want AlreadyStored with no URL", again)
		}

		// Quarantined: nothing public yet.
		if _, err := blobs.PublicGet(ctx, hash); !IsNotFound(err) {
			t.Fatalf("PublicGet before release = %v, want ErrNotFound", err)
		}
		if _, err := blobs.PublicHead(ctx, hash); !IsNotFound(err) {
			t.Fatalf("PublicHead before release = %v, want ErrNotFound", err)
		}
		if _, err := blobs.PublicURL(ctx, hash, time.Minute); !IsNotFound(err) {
			t.Fatalf("PublicURL before release = %v, want ErrNotFound", err)
		}

		released, err := blobs.Release(ctx, hash)
		if err != nil {
			t.Fatalf("Release: %v", err)
		}
		if released.Quarantined {
			t.Fatalf("Release left blob quarantined")
		}
		rc, err := blobs.PublicGet(ctx, hash)
		if err != nil {
			t.Fatalf("PublicGet after release: %v", err)
		}
		got, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !bytes.Equal(got, content) {
			t.Fatalf("released bytes mismatch")
		}
		pubURL, err := blobs.PublicURL(ctx, hash, time.Minute)
		if err != nil {
			t.Fatalf("PublicURL after release: %v", err)
		}
		presp, err := http.Get(b.abs(pubURL))
		if err != nil {
			t.Fatalf("GET public presigned: %v", err)
		}
		_ = presp.Body.Close()
		if presp.StatusCode != http.StatusOK {
			t.Fatalf("public presigned GET after release = %d, want 200", presp.StatusCode)
		}
		if n := countHashObjects(t, blobs, hash); n != 1 {
			t.Fatalf("object count after release = %d, want 1", n)
		}
		// Release again is a no-op.
		if _, err := blobs.Release(ctx, hash); err != nil {
			t.Fatalf("second Release: %v", err)
		}
		if n := countHashObjects(t, blobs, hash); n != 1 {
			t.Fatalf("object count after second release = %d, want 1", n)
		}
	})

	t.Run(b.name+"/commit-unknown-hash-is-typed-not-found", func(t *testing.T) {
		blobs, _ := NewBlobStore(b.store, BlobConfig{})
		absent := HexSHA256([]byte("never uploaded " + b.name))
		if _, err := blobs.Commit(ctx, absent); !IsNotFound(err) {
			t.Fatalf("Commit(unknown) = %v, want ErrNotFound", err)
		}
		if _, err := blobs.Release(ctx, absent); !IsNotFound(err) {
			t.Fatalf("Release(unknown) = %v, want ErrNotFound", err)
		}
	})

	t.Run(b.name+"/initiate-refuses-upload-over-ceiling", func(t *testing.T) {
		const ceiling = 1 << 10
		blobs, _ := NewBlobStore(b.store, BlobConfig{MaxUploadSize: ceiling})
		hash := HexSHA256([]byte("over the ceiling " + b.name))
		if _, err := blobs.Initiate(ctx, UploadRequest{
			Hash: hash, Size: ceiling + 1, ContentType: "text/plain",
		}); !IsInvalidInput(err) {
			t.Fatalf("Initiate(size over ceiling) = %v, want ErrInvalidInput", err)
		}
		ticket, err := blobs.Initiate(ctx, UploadRequest{
			Hash: hash, Size: ceiling, ContentType: "text/plain",
		})
		if err != nil {
			t.Fatalf("Initiate(size at ceiling): %v", err)
		}
		if ticket.URL == "" {
			t.Fatalf("Initiate at the ceiling returned no upload URL")
		}
	})

	t.Run(b.name+"/commit-refuses-bytes-larger-than-declared", func(t *testing.T) {
		blobs, _ := NewBlobStore(b.store, BlobConfig{})
		content := []byte("declared small " + b.name)
		hash := HexSHA256(content)
		if _, err := blobs.Initiate(ctx, UploadRequest{
			Hash: hash, Size: int64(len(content)), ContentType: "text/plain",
		}); err != nil {
			t.Fatalf("Initiate: %v", err)
		}
		// Commit is the moment the server sees the bytes: they carry the declared
		// type but more of them than were declared.
		bigger := append(bytes.Clone(content), []byte(" plus a payload that was never declared")...)
		if err := b.store.Put(ctx, blobs.IncomingKey(hash), bytes.NewReader(bigger), "text/plain"); err != nil {
			t.Fatalf("stage larger bytes: %v", err)
		}
		if _, err := blobs.Commit(ctx, hash); !IsInvalidInput(err) {
			t.Fatalf("Commit(larger than declared) = %v, want ErrInvalidInput", err)
		}
		if _, err := b.store.Head(ctx, blobs.QuarantineKey(hash)); !IsNotFound(err) {
			t.Fatalf("mismatched bytes reached quarantine: Head = %v, want ErrNotFound", err)
		}
	})

	t.Run(b.name+"/commit-refuses-content-type-mismatch", func(t *testing.T) {
		blobs, _ := NewBlobStore(b.store, BlobConfig{})
		content := []byte("declared as text " + b.name)
		hash := HexSHA256(content)
		if _, err := blobs.Initiate(ctx, UploadRequest{
			Hash: hash, Size: int64(len(content)), ContentType: "text/plain",
		}); err != nil {
			t.Fatalf("Initiate: %v", err)
		}
		if err := b.store.Put(ctx, blobs.IncomingKey(hash), bytes.NewReader(content), "image/png"); err != nil {
			t.Fatalf("stage mismatched type: %v", err)
		}
		if _, err := blobs.Commit(ctx, hash); !IsInvalidInput(err) {
			t.Fatalf("Commit(content type mismatch) = %v, want ErrInvalidInput", err)
		}
		if _, err := b.store.Head(ctx, blobs.QuarantineKey(hash)); !IsNotFound(err) {
			t.Fatalf("mismatched type reached quarantine: Head = %v, want ErrNotFound", err)
		}
	})

	t.Run(b.name+"/commit-refuses-staged-bytes-over-the-ceiling", func(t *testing.T) {
		const ceiling = 1 << 10
		blobs, _ := NewBlobStore(b.store, BlobConfig{MaxUploadSize: ceiling})
		// Staged with no declaration at all, the way a server-side Put leaves
		// bytes: the ceiling still holds, so an evicted declaration cannot be
		// used to land an over-ceiling object.
		content := bytes.Repeat([]byte("y"), ceiling+1)
		hash := HexSHA256(content)
		if err := b.store.Put(ctx, blobs.IncomingKey(hash), bytes.NewReader(content), "application/octet-stream"); err != nil {
			t.Fatalf("stage over-ceiling bytes: %v", err)
		}
		if _, err := blobs.Commit(ctx, hash); !IsInvalidInput(err) {
			t.Fatalf("Commit(over ceiling, undeclared) = %v, want ErrInvalidInput", err)
		}
	})

	t.Run(b.name+"/same-hash-overwrite-is-noop", func(t *testing.T) {
		counting := &putCounter{ObjectStore: b.store}
		blobs, _ := NewBlobStore(counting, BlobConfig{})
		content := []byte("immutable content " + b.name)
		hash := HexSHA256(content)

		if _, err := blobs.Put(ctx, hash, bytes.NewReader(content), "text/plain"); err != nil {
			t.Fatalf("first Put: %v", err)
		}
		first := counting.puts.Load()
		if first != 1 {
			t.Fatalf("first Put made %d store writes, want 1", first)
		}
		blob, err := blobs.Put(ctx, hash, bytes.NewReader([]byte("different bytes")), "text/plain")
		if err != nil {
			t.Fatalf("second Put: %v", err)
		}
		if blob.Hash != hash {
			t.Fatalf("second Put returned hash %q, want %q", blob.Hash, hash)
		}
		if got := counting.puts.Load(); got != first {
			t.Fatalf("overwriting same hash caused a write: %d -> %d", first, got)
		}
		if n := countHashObjects(t, blobs, hash); n != 1 {
			t.Fatalf("object count after overwrite = %d, want 1", n)
		}
	})
}

func countHashObjects(t *testing.T, blobs *BlobStore, hash string) int {
	t.Helper()
	ctx := context.Background()
	n := 0
	for _, prefix := range []string{
		blobs.cfg.IncomingPrefix, blobs.cfg.QuarantinePrefix, blobs.cfg.PublicPrefix,
	} {
		objs, err := blobs.store.List(ctx, prefix+"/")
		if err != nil {
			t.Fatalf("List(%s): %v", prefix, err)
		}
		for _, o := range objs {
			if strings.HasSuffix(o.Key, "/"+hash) {
				n++
			}
		}
	}
	return n
}

// putCounter records how many writes reach the underlying store.
type putCounter struct {
	ObjectStore
	puts atomic.Int64
}

func (c *putCounter) Put(ctx context.Context, key string, body io.Reader, contentType string) error {
	c.puts.Add(1)
	return c.ObjectStore.Put(ctx, key, body, contentType)
}

// ---- backends ----

func newLocalBackend(t *testing.T) contractBackend {
	t.Helper()
	store, err := NewLocalStore(LocalConfig{
		Root:       t.TempDir(),
		SigningKey: []byte("contract-test-key"),
		PresignTTL: 5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	srv := httptest.NewServer(store.Handler())
	t.Cleanup(srv.Close)
	return contractBackend{
		name:  "local",
		store: store,
		abs:   func(u string) string { return srv.URL + u },
	}
}

func newS3Backend(t *testing.T) contractBackend {
	t.Helper()
	endpoint := os.Getenv("STORAGE_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("STORAGE_S3_ENDPOINT not set: skipping S3-compatible contract leg")
	}
	store, err := NewS3Store(S3Config{
		Bucket:          envOr("STORAGE_S3_BUCKET", "kit-storage-test"),
		Region:          envOr("STORAGE_S3_REGION", "us-east-1"),
		AccessKeyID:     envOr("STORAGE_S3_ACCESS_KEY", "minioadmin"),
		SecretAccessKey: envOr("STORAGE_S3_SECRET_KEY", "minioadmin"),
		Endpoint:        endpoint,
		UsePathStyle:    true,
		PresignTTL:      5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	if err := store.EnsureBucket(context.Background()); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	return contractBackend{name: "s3", store: store, abs: func(u string) string { return u }}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// TestContractLocal and TestContractS3 run the same suite against each backend.
func TestContractLocal(t *testing.T) {
	b := newLocalBackend(t)
	runObjectStoreContract(t, b)
	runBlobContract(t, b)
}

func TestContractS3Compatible(t *testing.T) {
	b := newS3Backend(t)
	runObjectStoreContract(t, b)
	runBlobContract(t, b)
}

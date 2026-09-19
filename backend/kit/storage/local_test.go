package storage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLocalPresignedPutRejectsForgedSignature guards the upload trust
// boundary: only a URL the store signed may write bytes.
func TestLocalPresignedPutRejectsForgedSignature(t *testing.T) {
	store, err := NewLocalStore(LocalConfig{Root: t.TempDir(), SigningKey: []byte("secret")})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	srv := httptest.NewServer(store.Handler())
	t.Cleanup(srv.Close)

	valid, err := store.Presign(context.Background(), "incoming/x", PresignPut, time.Minute)
	if err != nil {
		t.Fatalf("Presign: %v", err)
	}

	cases := []struct {
		name string
		url  string
	}{
		{"no signature", "/incoming/x"},
		{"forged signature", strings.Split(valid, "&sig=")[0] + "&sig=deadbeef"},
		{"expired", expiredSignedURL(t, store, "incoming/y")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPut, srv.URL+tc.url, strings.NewReader("body"))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("PUT: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("PUT with %s = %d, want 403", tc.name, resp.StatusCode)
			}
		})
	}
}

func expiredSignedURL(t *testing.T, store *LocalStore, key string) string {
	t.Helper()
	exp := time.Now().Add(-time.Minute).Unix()
	return store.baseURL + "/" + key + "?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + store.sign(key, exp)
}

func TestLocalRejectsTraversalKey(t *testing.T) {
	store, err := NewLocalStore(LocalConfig{Root: t.TempDir(), SigningKey: []byte("secret")})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	if _, err := store.Presign(context.Background(), "../../etc/passwd", PresignGet, 0); !IsInvalidInput(err) {
		t.Fatalf("Presign(traversal) = %v, want ErrInvalidInput", err)
	}
	if err := store.Put(context.Background(), "../escape", strings.NewReader("x"), ""); !IsInvalidInput(err) {
		t.Fatalf("Put(traversal) = %v, want ErrInvalidInput", err)
	}
	if err := store.Put(context.Background(), ".meta/incoming/x", strings.NewReader("x"), ""); !IsInvalidInput(err) {
		t.Fatalf("Put(reserved metadata key) = %v, want ErrInvalidInput", err)
	}
}

// TestLocalPresignedPutRefusesBodyOverCeiling guards the byte bound on the
// signed-URL write path: a valid signature authorises an object of the
// configured size, never an unbounded stream.
func TestLocalPresignedPutRefusesBodyOverCeiling(t *testing.T) {
	store, err := NewLocalStore(LocalConfig{
		Root:           t.TempDir(),
		SigningKey:     []byte("secret"),
		MaxUploadBytes: 1 << 10,
	})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	srv := httptest.NewServer(store.Handler())
	t.Cleanup(srv.Close)

	url, err := store.Presign(context.Background(), "incoming/big", PresignPut, time.Minute)
	if err != nil {
		t.Fatalf("Presign: %v", err)
	}
	req, _ := http.NewRequest(http.MethodPut, srv.URL+url, strings.NewReader(strings.Repeat("x", 1<<11)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("PUT over the ceiling = %d, want 413", resp.StatusCode)
	}
	if _, err := store.Head(context.Background(), "incoming/big"); !IsNotFound(err) {
		t.Fatalf("oversized PUT left an object behind: Head = %v, want ErrNotFound", err)
	}
}

// TestLocalHeadReportsPutContentType pins the local backend to what the S3
// backend already does: the type handed to Put is the type Head and List
// report, rather than one guessed from the key's extension.
func TestLocalHeadReportsPutContentType(t *testing.T) {
	store, err := NewLocalStore(LocalConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	ctx := context.Background()
	// The key has no extension, so only the recorded type can produce this answer.
	if err := store.Put(ctx, "incoming/abc", strings.NewReader("x"), "image/png"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	info, err := store.Head(ctx, "incoming/abc")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	if info.ContentType != "image/png" {
		t.Fatalf("Head content type = %q, want image/png", info.ContentType)
	}
	// A recorded type outranks the extension, and clearing it restores the guess.
	if err := store.Put(ctx, "public/cover.jpg", strings.NewReader("x"), "image/webp"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if info, err = store.Head(ctx, "public/cover.jpg"); err != nil || info.ContentType != "image/webp" {
		t.Fatalf("Head content type = %q (err %v), want image/webp", info.ContentType, err)
	}
	if err := store.Put(ctx, "public/cover.jpg", strings.NewReader("x"), ""); err != nil {
		t.Fatalf("Put without a type: %v", err)
	}
	if info, err = store.Head(ctx, "public/cover.jpg"); err != nil || info.ContentType != "image/jpeg" {
		t.Fatalf("Head content type = %q (err %v), want the extension-derived image/jpeg", info.ContentType, err)
	}
}

// TestLocalListNeverReturnsMetadata keeps the reserved metadata tree out of the
// object namespace: a listing of the store returns objects, not the sidecars
// Put writes beside them.
func TestLocalListNeverReturnsMetadata(t *testing.T) {
	store, err := NewLocalStore(LocalConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	ctx := context.Background()
	if err := store.Put(ctx, "incoming/one", strings.NewReader("1"), "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := store.Put(ctx, "quarantine/two", strings.NewReader("2"), "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := store.List(ctx, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var keys []string
	for _, o := range got {
		keys = append(keys, o.Key)
	}
	if len(keys) != 2 || keys[0] != "incoming/one" || keys[1] != "quarantine/two" {
		t.Fatalf("List(\"\") = %v, want exactly the two stored objects", keys)
	}
}

func TestInitiateRejectsMalformedHash(t *testing.T) {
	store, _ := NewLocalStore(LocalConfig{Root: t.TempDir(), SigningKey: []byte("secret")})
	blobs, err := NewBlobStore(store, BlobConfig{})
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}
	if _, err := blobs.Initiate(context.Background(), UploadRequest{Hash: "nope"}); !IsInvalidInput(err) {
		t.Fatalf("Initiate(bad hash) = %v, want ErrInvalidInput", err)
	}
}

// TestLocalHandlerStripsMountPrefix guards the shell mount: with
// BaseURL="/static" the handler must map "/static/<key>" to object key "<key>",
// not "<key>" prefixed by the mount, or presigned PUTs land in the wrong place.
func TestLocalHandlerStripsMountPrefix(t *testing.T) {
	store, err := NewLocalStore(LocalConfig{
		Root:       t.TempDir(),
		BaseURL:    "/static",
		SigningKey: []byte("secret"),
	})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/static/", store.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	url, err := store.Presign(context.Background(), "incoming/abc", PresignPut, time.Minute)
	if err != nil {
		t.Fatalf("Presign: %v", err)
	}
	if !strings.HasPrefix(url, "/static/incoming/abc") {
		t.Fatalf("presigned URL = %q, want /static/incoming/abc prefix", url)
	}
	req, _ := http.NewRequest(http.MethodPut, srv.URL+url, strings.NewReader("payload"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("PUT status = %d, want 2xx", resp.StatusCode)
	}
	got, err := store.Get(context.Background(), "incoming/abc")
	if err != nil {
		t.Fatalf("Get(incoming/abc): %v", err)
	}
	defer func() { _ = got.Close() }()
	body, _ := io.ReadAll(got)
	if string(body) != "payload" {
		t.Fatalf("stored key body = %q, want %q", body, "payload")
	}
}

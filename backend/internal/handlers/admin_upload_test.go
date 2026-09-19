package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	kitstorage "github.com/afa/blueprint/kit/storage"
)

// newUploadTestHandler wires an AdminHandler with a real local BlobStore and
// the storage handler it presigns for. No API binary is involved in the PUT.
func newUploadTestHandler(t *testing.T) (*AdminHandler, *httptest.Server, *kitstorage.BlobStore) {
	t.Helper()
	store, err := kitstorage.NewLocalStore(kitstorage.LocalConfig{
		Root:       t.TempDir(),
		SigningKey: []byte("upload-test-signing-key"),
	})
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	blobs, err := kitstorage.NewBlobStore(store, kitstorage.BlobConfig{})
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}
	srv := httptest.NewServer(store.Handler())
	t.Cleanup(srv.Close)
	h := NewAdminHandler(nil, nil, nil, nil, nil, nil, nil, nil, blobs, nil)
	return h, srv, blobs
}

func uploadTestApp(h *AdminHandler) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: ErrorHandler})
	app.Post("/admin/uploads/initiate", h.InitiateUpload)
	app.Post("/admin/uploads/commit", h.CommitUpload)
	app.Post("/admin/uploads/:sha256/release", h.ReleaseUpload)
	app.Get("/admin/uploads/:sha256", h.GetUploadStatus)
	return app
}

func doJSON(t *testing.T, app *fiber.App, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s %s: %v", method, path, err)
	}
	return resp.StatusCode, out
}

func TestAdminTwoPhaseUploadFlow(t *testing.T) {
	h, storageSrv, blobs := newUploadTestHandler(t)
	app := uploadTestApp(h)
	ctx := context.Background()

	content := []byte("admin two-phase upload payload")
	hash := kitstorage.HexSHA256(content)

	// initiate
	status, body := doJSON(t, app, http.MethodPost, "/admin/uploads/initiate", map[string]any{
		"sha256": hash, "size": len(content), "content_type": "text/plain",
	})
	if status != http.StatusOK {
		t.Fatalf("initiate status = %d body=%v", status, body)
	}
	uploadURL, _ := body["url"].(string)
	if uploadURL == "" {
		t.Fatalf("initiate returned no upload URL: %v", body)
	}
	if body["method"] != http.MethodPut {
		t.Fatalf("initiate method = %v, want PUT", body["method"])
	}
	if body["already_stored"] == true {
		t.Fatalf("initiate reported already_stored for a fresh hash")
	}

	// The browser PUTs directly to storage: the Fiber app is not in this path.
	// It sends the content type it declared, which is what Commit checks.
	req, _ := http.NewRequest(http.MethodPut, storageSrv.URL+uploadURL, bytes.NewReader(content))
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("direct PUT: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("direct PUT status = %d, want 2xx", resp.StatusCode)
	}

	// commit → quarantined
	status, body = doJSON(t, app, http.MethodPost, "/admin/uploads/commit", map[string]any{"sha256": hash})
	if status != http.StatusOK {
		t.Fatalf("commit status = %d body=%v", status, body)
	}
	if body["quarantined"] != true {
		t.Fatalf("commit quarantined = %v, want true", body["quarantined"])
	}

	// commit again: idempotent, no duplicate object.
	if _, err := h.blobs.Commit(ctx, hash); err != nil {
		t.Fatalf("second commit via store: %v", err)
	}
	if n := countHashObjects(t, blobs, hash); n != 1 {
		t.Fatalf("object count after re-commit = %d, want 1", n)
	}

	// status: quarantined, not released.
	status, body = doJSON(t, app, http.MethodGet, "/admin/uploads/"+hash, nil)
	if status != http.StatusOK || body["quarantined"] != true || body["released"] != false {
		t.Fatalf("quarantined status = %d %v", status, body)
	}

	// Not served publicly yet: the public URL is a 404.
	pubURL := storageSrv.URL + "/" + blobs.PublicKey(hash)
	pubResp, err := http.Get(pubURL)
	if err != nil {
		t.Fatalf("public GET while quarantined: %v", err)
	}
	_ = pubResp.Body.Close()
	if pubResp.StatusCode != http.StatusNotFound {
		t.Fatalf("public GET while quarantined = %d, want 404", pubResp.StatusCode)
	}

	// release → served publicly.
	status, body = doJSON(t, app, http.MethodPost, "/admin/uploads/"+hash+"/release", nil)
	if status != http.StatusOK || body["quarantined"] != false {
		t.Fatalf("release = %d %v", status, body)
	}
	status, body = doJSON(t, app, http.MethodGet, "/admin/uploads/"+hash, nil)
	if status != http.StatusOK || body["released"] != true || body["quarantined"] != false {
		t.Fatalf("released status = %d %v", status, body)
	}
	pubResp, err = http.Get(pubURL)
	if err != nil {
		t.Fatalf("public GET after release: %v", err)
	}
	got, _ := io.ReadAll(pubResp.Body)
	_ = pubResp.Body.Close()
	if pubResp.StatusCode != http.StatusOK || !bytes.Equal(got, content) {
		t.Fatalf("public GET after release = %d body=%q", pubResp.StatusCode, got)
	}
	if n := countHashObjects(t, blobs, hash); n != 1 {
		t.Fatalf("object count after release = %d, want 1", n)
	}
}

func TestAdminTwoPhaseUploadErrors(t *testing.T) {
	h, _, _ := newUploadTestHandler(t)
	app := uploadTestApp(h)
	absent := kitstorage.HexSHA256([]byte("never uploaded"))

	if status, _ := doJSON(t, app, http.MethodPost, "/admin/uploads/commit", map[string]any{"sha256": absent}); status != http.StatusNotFound {
		t.Fatalf("commit unknown hash = %d, want 404", status)
	}
	if status, _ := doJSON(t, app, http.MethodPost, "/admin/uploads/"+absent+"/release", nil); status != http.StatusNotFound {
		t.Fatalf("release unknown hash = %d, want 404", status)
	}
	if status, _ := doJSON(t, app, http.MethodPost, "/admin/uploads/initiate", map[string]any{"sha256": "not-a-hash"}); status != http.StatusBadRequest {
		t.Fatalf("initiate invalid hash = %d, want 400", status)
	}
	// The declared size is bounded, so the ceiling reaches the client as a 400
	// instead of a ticket for an arbitrarily large object.
	if status, _ := doJSON(t, app, http.MethodPost, "/admin/uploads/initiate", map[string]any{
		"sha256": kitstorage.HexSHA256([]byte("over the ceiling")), "size": 33 << 20, "content_type": "text/plain",
	}); status != http.StatusBadRequest {
		t.Fatalf("initiate with a size over the ceiling = %d, want 400", status)
	}
	if status, _ := doJSON(t, app, http.MethodGet, "/admin/uploads/"+absent, nil); status != http.StatusNotFound {
		t.Fatalf("status unknown hash = %d, want 404", status)
	}
}

func TestAdminTwoPhaseUploadUnconfigured(t *testing.T) {
	h := NewAdminHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	app := uploadTestApp(h)
	if status, _ := doJSON(t, app, http.MethodPost, "/admin/uploads/initiate", map[string]any{"sha256": kitstorage.HexSHA256([]byte("x"))}); status != http.StatusServiceUnavailable {
		t.Fatalf("initiate without store = %d, want 503", status)
	}
}

func countHashObjects(t *testing.T, blobs *kitstorage.BlobStore, hash string) int {
	t.Helper()
	ctx := context.Background()
	n := 0
	for _, prefix := range []string{"incoming/", "quarantine/", "public/"} {
		objs, err := blobs.Store().List(ctx, prefix)
		if err != nil {
			t.Fatalf("List(%s): %v", prefix, err)
		}
		for _, o := range objs {
			if len(o.Key) >= len(hash) && o.Key[len(o.Key)-len(hash):] == hash {
				n++
			}
		}
	}
	return n
}

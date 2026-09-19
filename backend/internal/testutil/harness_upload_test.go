package testutil

import (
	"net/http"
	"strings"
	"testing"

	kitstorage "github.com/afa/blueprint/kit/storage"
)

// TestHarnessAdminUploadRoutes proves the two-phase upload endpoints are
// reachable through the composed app (routes mounted, admin auth applied, the
// same storage mount as cmd/server/main.go) and that the quarantine gate holds
// at the HTTP layer.
func TestHarnessAdminUploadRoutes(t *testing.T) {
	h := NewHarness(t)
	token := h.Token(h.Fakes.SeedAdmin("root@example.com").ID, "admin")

	content := []byte("harness two-phase payload")
	hash := kitstorage.HexSHA256(content)
	publicPath := h.Cfg.StorageURLPrefix + "/" + h.Blobs.PublicKey(hash)

	// The admin group rejects anonymous callers: the route is mounted and gated.
	resp := h.Post("/api/v1/admin/uploads/initiate", map[string]any{"sha256": hash}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated initiate = %d, want 401", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = h.Post("/api/v1/admin/uploads/initiate", map[string]any{
		"sha256": hash, "size": len(content), "content_type": "text/plain",
	}, h.Auth(token))
	defer resp.Body.Close()
	body := h.JSONBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initiate = %d body=%v", resp.StatusCode, body)
	}
	uploadURL, _ := body["url"].(string)
	if uploadURL == "" {
		t.Fatalf("initiate returned no presigned URL: %v", body)
	}
	if !strings.HasPrefix(uploadURL, h.Cfg.StorageURLPrefix+"/") {
		t.Fatalf("presigned URL %q not under the mounted prefix", uploadURL)
	}

	// The browser PUTs straight at the presigned URL, through the same mount
	// cmd/server/main.go registers (Static for GET, kit handler for PUT), with
	// the content type it declared at initiate.
	putResp := h.Do(http.MethodPut, uploadURL, content, map[string]string{"Content-Type": "text/plain"})
	_ = putResp.Body.Close()
	if putResp.StatusCode/100 != 2 {
		t.Fatalf("direct PUT through composed app = %d, want 2xx", putResp.StatusCode)
	}

	// commit through the API
	resp = h.Post("/api/v1/admin/uploads/commit", map[string]any{"sha256": hash}, h.Auth(token))
	defer resp.Body.Close()
	body = h.JSONBody(resp)
	if resp.StatusCode != http.StatusOK || body["quarantined"] != true {
		t.Fatalf("commit = %d body=%v, want 200 quarantined", resp.StatusCode, body)
	}

	resp = h.Get("/api/v1/admin/uploads/"+hash, h.Auth(token))
	defer resp.Body.Close()
	body = h.JSONBody(resp)
	if resp.StatusCode != http.StatusOK || body["quarantined"] != true || body["released"] != false {
		t.Fatalf("quarantined status = %d body=%v", resp.StatusCode, body)
	}

	// Not served publicly while quarantined.
	pubResp := h.Get(publicPath, nil)
	_ = pubResp.Body.Close()
	if pubResp.StatusCode != http.StatusNotFound {
		t.Fatalf("public GET while quarantined = %d, want 404", pubResp.StatusCode)
	}

	resp = h.Post("/api/v1/admin/uploads/"+hash+"/release", nil, h.Auth(token))
	defer resp.Body.Close()
	body = h.JSONBody(resp)
	if resp.StatusCode != http.StatusOK || body["quarantined"] != false {
		t.Fatalf("release = %d body=%v", resp.StatusCode, body)
	}

	resp = h.Get("/api/v1/admin/uploads/"+hash, h.Auth(token))
	defer resp.Body.Close()
	body = h.JSONBody(resp)
	if resp.StatusCode != http.StatusOK || body["released"] != true {
		t.Fatalf("released status = %d body=%v", resp.StatusCode, body)
	}

	pubResp = h.Get(publicPath, nil)
	defer pubResp.Body.Close()
	got := h.RawBody(pubResp)
	if pubResp.StatusCode != http.StatusOK || string(got) != string(content) {
		t.Fatalf("public GET after release = %d body=%q", pubResp.StatusCode, got)
	}

	resp = h.Post("/api/v1/admin/uploads/commit", map[string]any{"sha256": kitstorage.HexSHA256([]byte("never uploaded"))}, h.Auth(token))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("commit unknown hash = %d, want 404", resp.StatusCode)
	}
}

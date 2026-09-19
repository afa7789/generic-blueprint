package testutil

import (
	"net/http"
	"strings"
	"testing"

	"github.com/afa/blueprint/backend/internal/handlers"
)

// TestHarnessImpersonationGuard proves the in-process harness mirrors the
// composition root for the viewing-as path: an open window is carried by the
// impersonation cookie, every mutating method is refused while it is open, the
// stop endpoint stays reachable, and the same request succeeds once the window
// is closed. Without this the harness could silently keep rejecting writes (or
// accepting them) after main.go changed.
func TestHarnessImpersonationGuard(t *testing.T) {
	h := NewHarness(t)
	admin := h.Fakes.SeedAdmin("root@example.com")
	target := h.Fakes.SeedUser("user-viewed", "viewed@example.com", "user")
	token := h.Token(admin.ID, "admin")

	resp := h.Post("/api/v1/admin/impersonate", map[string]any{
		"user_id": target.ID,
		"reason":  "support ticket",
	}, h.Auth(token))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("start = %d, want 201", resp.StatusCode)
	}
	windowCookie := windowValue(resp.Cookies(), handlers.ImpersonationCookie)
	if windowCookie == "" {
		t.Fatal("start did not set the impersonation cookie")
	}

	// A mutating request is refused while the window is open — the guard runs
	// ahead of routing, so the target route is irrelevant.
	headers := h.Auth(token)
	headers["Cookie"] = handlers.ImpersonationCookie + "=" + windowCookie
	resp = h.Put("/api/v1/user/profile", map[string]any{"name": "changed"}, headers)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("write during impersonation = %d, want 403", resp.StatusCode)
	}
	if body := h.JSONBody(resp); body["error"] != "impersonation is read-only" {
		t.Fatalf("write refusal body = %v", body)
	}

	// Reads stay open, so viewing-as is actually usable.
	resp = h.Get("/api/v1/features", headers)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read during impersonation = %d, want 200", resp.StatusCode)
	}

	// The stop endpoint is the single exempted write.
	resp = h.Delete("/api/v1/admin/impersonate", headers)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stop = %d, want 200", resp.StatusCode)
	}

	// Once closed, the same write is no longer refused by the guard. It fails
	// on its own merits (the token identifies the admin, whose profile write is
	// a handler-level concern), so assert only that it is not the 403 guard.
	resp = h.Put("/api/v1/user/profile", map[string]any{"name": "changed"}, h.Auth(token))
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden && strings.Contains(string(h.RawBody(resp)), "impersonation") {
		t.Fatalf("write after stop still refused by the impersonation guard: %d", resp.StatusCode)
	}
}

func windowValue(cookies []*http.Cookie, name string) string {
	for _, c := range cookies {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

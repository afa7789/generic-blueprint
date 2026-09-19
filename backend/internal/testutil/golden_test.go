package testutil

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// seedBlogPost creates a published/draft post through the production admin
// route, so the golden baselines below are produced by the shipped handler and
// not by a test-only copy of it.
func seedBlogPost(t *testing.T, h *Harness, token string, body map[string]any) {
	t.Helper()
	resp := h.Post("/api/v1/admin/blog", body, h.Auth(token))
	defer resp.Body.Close()
	raw := h.RawBody(resp) // always drain and close
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("seed blog post %v: status %d, body %s", body["slug"], resp.StatusCode, raw)
	}
}

// TestGoldenHarnessBlogList pins the public blog list against a versioned
// baseline. The fake repo stores posts in a map and stamps ids and created_at
// from the clock, so without NormalizeJSON the baseline would be flaky; the
// committed golden has both stripped to placeholders.
func TestGoldenHarnessBlogList(t *testing.T) {
	h := NewHarness(t)
	token := h.Token(h.Fakes.SeedAdmin("root@example.com").ID, "admin")
	for _, post := range []map[string]any{
		{"title": "Alpha ships", "slug": "alpha-ships", "excerpt": "release notes", "status": "published"},
		{"title": "Beta notes", "slug": "beta-notes", "status": "published"},
		{"title": "Gamma draft", "slug": "gamma-draft", "status": "draft"},
	} {
		seedBlogPost(t, h, token, post)
	}

	resp := h.Get("/api/v1/blog", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/blog: status %d, want 200", resp.StatusCode)
	}
	GoldenJSON(t, "blog_published", h.RawBody(resp))
}

// TestGoldenHarnessProductsPublic pins the public product list, whose price is
// the numeric field the tolerance applies to.
func TestGoldenHarnessProductsPublic(t *testing.T) {
	h := NewHarness(t)
	token := h.Token(h.Fakes.SeedAdmin("root@example.com").ID, "admin")
	for _, product := range []map[string]any{
		{"name": "Sticker pack", "price": 19.9, "stock": 12, "is_active": true},
		{"name": "Hoodie", "price": 149.0, "stock": 3, "is_active": true},
	} {
		resp := h.Post("/api/v1/admin/products", product, h.Auth(token))
		defer resp.Body.Close()
		raw := h.RawBody(resp)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("seed product %v: status %d, body %s", product["name"], resp.StatusCode, raw)
		}
	}

	resp := h.Get("/api/v1/products", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/products: status %d, want 200", resp.StatusCode)
	}
	GoldenJSON(t, "products_public", h.RawBody(resp), WithNumericTolerance(1e-6))
}

// TestGoldenGuardDetectsOutputMutation is the guard test: it runs the
// production constructor (NewHarness builds the real route table against the
// real handlers, not a copy), takes a real response and mutates it the way a
// handler regression would. Every mutation must make compareGolden fail. If
// the guard is removed — compareGolden returning nil, or the production route
// taken out so no golden output exists — this test fails instead of passing
// vacuously.
func TestGoldenGuardDetectsOutputMutation(t *testing.T) {
	h := NewHarness(t)
	token := h.Token(h.Fakes.SeedAdmin("root@example.com").ID, "admin")
	seedBlogPost(t, h, token, map[string]any{"title": "Alpha ships", "slug": "alpha-ships", "status": "published"})

	resp := h.Get("/api/v1/blog", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("production route /api/v1/blog is not mounted: status %d", resp.StatusCode)
	}
	baseline, err := NormalizeJSON(h.RawBody(resp))
	if err != nil {
		t.Fatalf("normalize production output: %v", err)
	}
	if err := compareGolden(baseline, baseline, 0); err != nil {
		t.Fatalf("guard rejects its own baseline (vacuous guard): %v", err)
	}

	mutations := []struct{ name, old, new string }{
		{"title", `"title": "Alpha ships"`, `"title": "Alpha ships (regressed)"`},
		{"published count", `"total": 1`, `"total": 2`},
		{"status", `"status": "published"`, `"status": "draft"`},
	}
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			mutated := strings.Replace(string(baseline), m.old, m.new, 1)
			if mutated == string(baseline) {
				t.Fatalf("mutation %q did not apply to the production output; update the guard fixture", m.name)
			}
			if err := compareGolden(baseline, []byte(mutated), 0); err == nil {
				t.Fatalf("guard has no teeth: mutated %s compared equal to the baseline", m.name)
			}
		})
	}
}

func TestNormalizeJSONStripsVolatileValues(t *testing.T) {
	// Shape mirrors a paginated blog list: volatile ids, UUIDs, timestamps and
	// author ids, next to the stable fields the golden is meant to guard.
	raw := []byte(`{
		"total": 2,
		"data": [
			{"id":"post-20260919120000","slug":"beta","author_id":"admin-root@example.com","created_at":"2026-09-19T12:00:00Z","trace":"9f1c8a28-0d1e-4bb2-9f39-4a06b2b9a1c9","views":42},
			{"id":"post-20260919120001","slug":"alpha","author_id":"admin-root@example.com","created_at":"2026-09-19T12:00:01Z","trace":"9f1c8a28-0d1e-4bb2-9f39-4a06b2b9a1c9","views":7}
		]
	}`)

	got, err := NormalizeJSON(raw)
	if err != nil {
		t.Fatalf("NormalizeJSON: %v", err)
	}
	text := string(got)

	for _, volatile := range []string{"post-20260919120000", "2026-09-19T12:00:00Z", "admin-root@example.com", "9f1c8a28-0d1e-4bb2-9f39-4a06b2b9a1c9"} {
		if strings.Contains(text, volatile) {
			t.Errorf("volatile value %q leaked into the normalized output:\n%s", volatile, text)
		}
	}
	for _, want := range []string{`"<id>"`, `"<timestamp>"`, `"views": 42`, `"slug": "alpha"`} {
		if !strings.Contains(text, want) {
			t.Errorf("normalized output missing %s:\n%s", want, text)
		}
	}

	// Stable ordering: the two-element array must come out in canonical order,
	// whatever order the map-backed repo produced it in.
	if strings.Index(text, `"slug": "alpha"`) > strings.Index(text, `"slug": "beta"`) {
		t.Errorf("array of objects was not sorted canonically:\n%s", text)
	}

	again, err := NormalizeJSON(got)
	if err != nil {
		t.Fatalf("NormalizeJSON(normalized): %v", err)
	}
	if !bytes.Equal(got, again) {
		t.Errorf("normalization is not idempotent:\nfirst:\n%s\nsecond:\n%s", got, again)
	}
}

func TestGoldenCompareTolerance(t *testing.T) {
	baseline := []byte(`{"name": "sticker", "price": 19.9, "tags": [1, 2]}`)
	tests := []struct {
		name    string
		got     string
		rel     float64
		wantErr bool
	}{
		{"identical", `{"name": "sticker", "price": 19.9, "tags": [1, 2]}`, 0, false},
		{"key order and whitespace are irrelevant", "{\n  \"tags\": [1,2], \"price\": 19.9,\n  \"name\": \"sticker\"}", 0, false},
		{"numeric drift within tolerance passes", `{"name": "sticker", "price": 19.9000001, "tags": [1, 2]}`, 1e-6, false},
		{"numeric drift outside tolerance fails", `{"name": "sticker", "price": 20.5, "tags": [1, 2]}`, 1e-6, true},
		{"without tolerance any drift fails", `{"name": "sticker", "price": 19.9000001, "tags": [1, 2]}`, 0, true},
		{"tolerance does not excuse a string change", `{"name": "sticker v2", "price": 19.9, "tags": [1, 2]}`, 1e-6, true},
		{"array order still matters", `{"name": "sticker", "price": 19.9, "tags": [2, 1]}`, 1e-6, true},
		{"array length still matters", `{"name": "sticker", "price": 19.9, "tags": [1]}`, 0, true},
		{"missing key fails", `{"price": 19.9, "tags": [1, 2]}`, 0, true},
		{"extra key fails", `{"name": "sticker", "price": 19.9, "tags": [1, 2], "sale": true}`, 0, true},
		{"type change fails", `{"name": "sticker", "price": "19.9", "tags": [1, 2]}`, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := compareGolden(baseline, []byte(tc.got), tc.rel)
			if tc.wantErr != (err != nil) {
				t.Fatalf("compareGolden() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestGoldenRegenerationRequiresAuthorization(t *testing.T) {
	tests := []struct {
		name          string
		requested     bool
		authorization string
		wantErr       bool
	}{
		{"no update requested", false, "", false},
		{"authorized update", true, "1", false},
		{"unauthorized update is blocked", true, "", true},
		{"only 1 authorizes", true, "true", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := goldenUpdateAllowed(tc.requested, tc.authorization)
			if tc.wantErr != (err != nil) {
				t.Fatalf("goldenUpdateAllowed(%v, %q) error = %v, wantErr %v", tc.requested, tc.authorization, err, tc.wantErr)
			}
		})
	}
}

// Guard against silently changing the JSON contract of NormalizeJSON: the
// golden baselines on disk must stay parseable and their numbers untouched.
func TestNormalizeJSONKeepsNumbers(t *testing.T) {
	got, err := NormalizeJSON([]byte(`{"price": 19.90, "stock": 3}`))
	if err != nil {
		t.Fatalf("NormalizeJSON: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatalf("normalized output is not valid JSON: %v", err)
	}
	if doc["price"] != 19.9 || doc["stock"] != float64(3) {
		t.Fatalf("numbers changed: %s", got)
	}
}

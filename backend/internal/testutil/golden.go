package testutil

// Golden-file discipline for the in-process harness.
//
// A golden test drives the real route table (see NewHarness), normalizes the
// response so map-backed fakes and clocks cannot make it flaky, and compares it
// against a versioned baseline under testdata/. Baselines are only rewritten
// through an explicit, authorized update:
//
//	BLUEPRINT_GOLDEN_UPDATE=1 go test ./internal/testutil/... -run TestGoldenHarness -golden-update
//
// Passing -golden-update without BLUEPRINT_GOLDEN_UPDATE=1 fails the test, so a
// stray update can never rewrite a baseline silently.
//
// Usage:
//
//	resp := h.Get("/api/v1/blog", nil)
//	testutil.GoldenJSON(t, "blog_published", h.RawBody(resp))
//
// The flag is namespaced (-golden-update, not -update) because this package is
// linked into every consuming test binary and an unprefixed name would collide
// with a package-local flag.

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// GoldenUpdateEnv authorizes the -golden-update flow. Regeneration is blocked
// unless it is exactly "1".
const GoldenUpdateEnv = "BLUEPRINT_GOLDEN_UPDATE"

var updateGolden = flag.Bool("golden-update", false,
	"rewrite golden files under testdata (authorized by "+GoldenUpdateEnv+"=1)")

// goldenUpdateAllowed reports whether an update may proceed. A requested
// update without the authorization env var is an error: unauthorized
// regeneration must fail the test, not rewrite a baseline.
func goldenUpdateAllowed(requested bool, authorization string) error {
	if !requested {
		return nil
	}
	if authorization != "1" {
		return fmt.Errorf("golden regeneration blocked: -golden-update requires %s=1", GoldenUpdateEnv)
	}
	return nil
}

// goldenConfig holds the comparison knobs.
type goldenConfig struct {
	tolerance float64 // relative numeric tolerance; 0 means exact
}

// GoldenOption customises a golden comparison.
type GoldenOption func(*goldenConfig)

// WithNumericTolerance accepts numbers whose relative difference from the
// baseline is at most rel: |got-want| <= rel*max(|got|,|want|). Without it,
// numbers must match exactly. Strings, booleans, key sets, array order and
// array length are always compared exactly.
func WithNumericTolerance(rel float64) GoldenOption {
	return func(c *goldenConfig) { c.tolerance = rel }
}

// GoldenJSON compares raw (usually a harness response body) against
// testdata/<name>.golden — resolved relative to the calling package's test
// directory — after normalizing it with NormalizeJSON, which makes the
// comparison independent of map iteration order, ids and clocks. name may
// contain subdirectories, e.g. "blog/published".
//
// A missing baseline fails the test unless an authorized -golden-update is in
// effect; so does a mismatch, whose error names the JSON path that drifted.
func GoldenJSON(tb testing.TB, name string, raw []byte, opts ...GoldenOption) {
	tb.Helper()

	if err := goldenUpdateAllowed(*updateGolden, os.Getenv(GoldenUpdateEnv)); err != nil {
		tb.Fatalf("testutil: %v", err)
	}
	cfg := goldenConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}

	normalized, err := NormalizeJSON(raw)
	if err != nil {
		tb.Fatalf("testutil: normalize golden %s: %v", name, err)
	}
	path := filepath.Join("testdata", name+".golden")

	baseline, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if !*updateGolden {
			tb.Fatalf("testutil: golden %s is missing; regenerate with %s=1 go test ./... -golden-update", path, GoldenUpdateEnv)
		}
		writeGolden(tb, path, normalized)
		return
	case err != nil:
		tb.Fatalf("testutil: read golden %s: %v", path, err)
	}

	if *updateGolden {
		writeGolden(tb, path, normalized)
		return
	}
	if err := compareGolden(baseline, normalized, cfg.tolerance); err != nil {
		tb.Fatalf("testutil: golden %s drifted: %v\nif the change is intended, regenerate with %s=1 go test ./... -golden-update",
			path, err, GoldenUpdateEnv)
	}
}

func writeGolden(tb testing.TB, path string, body []byte) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		tb.Fatalf("testutil: create golden dir: %v", err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		tb.Fatalf("testutil: write golden %s: %v", path, err)
	}
	tb.Logf("testutil: updated golden %s", path)
}

// NormalizeJSON rewrites a JSON document into its deterministic form:
//
//   - object keys are emitted in sorted order and indentation is fixed
//   - volatile values are replaced by placeholders: ids (key "id" or "*_id"),
//     timestamps (key "*_at", "timestamp", "date"), secrets (key "token",
//     "*_token", "secret", "password", "authorization"), plus any string that
//     parses as an RFC 3339 timestamp or a UUID regardless of its key
//   - arrays whose elements are all objects are sorted by their canonical
//     JSON, so a map-backed fake cannot shuffle the baseline between runs
//   - numbers are preserved; tolerance is applied at comparison time
//
// The transformation is idempotent, so already-normalized input can be
// normalized again safely.
func NormalizeJSON(raw []byte) ([]byte, error) {
	var doc any
	if err := decodeJSON(raw, &doc); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	doc = normalizeValue("", doc)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// Placeholders like <id> must stay literal; the default encoder escapes
	// them into \u003c... and makes the baselines unreadable.
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode normalized JSON: %w", err)
	}
	return buf.Bytes(), nil
}

func normalizeValue(key string, v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			t[k] = normalizeValue(k, child)
		}
		return t
	case []any:
		for i, child := range t {
			t[i] = normalizeValue("", child)
		}
		sortByCanonical(t)
		return t
	case string:
		if ph, ok := volatilePlaceholder(key); ok {
			return ph
		}
		if _, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return "<timestamp>"
		}
		if _, err := uuid.Parse(t); err == nil {
			return "<id>"
		}
		return t
	default:
		return v
	}
}

// volatilePlaceholder maps a JSON key to the placeholder that replaces its
// value, or ok=false when the key carries stable data.
func volatilePlaceholder(key string) (string, bool) {
	k := strings.ToLower(key)
	switch {
	case k == "id" || strings.HasSuffix(k, "_id"):
		return "<id>", true
	case strings.HasSuffix(k, "_at") || k == "timestamp" || k == "date":
		return "<timestamp>", true
	case k == "token" || strings.HasSuffix(k, "_token") || k == "secret" || k == "password" || k == "authorization":
		return "<redacted>", true
	}
	return "", false
}

// sortByCanonical orders an array in place when every element is an object.
// Arrays of scalars keep their order: there the order is usually the meaning.
func sortByCanonical(arr []any) {
	for _, el := range arr {
		if _, ok := el.(map[string]any); !ok {
			return
		}
	}
	sort.SliceStable(arr, func(i, j int) bool {
		return canonical(arr[i]) < canonical(arr[j])
	})
}

func canonical(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// compareGolden reports nil when the normalized output matches the baseline.
// Numbers may differ by rel (relative) when rel > 0; everything else must
// match exactly.
func compareGolden(golden, got []byte, rel float64) error {
	var want, have any
	if err := decodeJSON(golden, &want); err != nil {
		return fmt.Errorf("baseline is not valid JSON: %w", err)
	}
	if err := decodeJSON(got, &have); err != nil {
		return fmt.Errorf("output is not valid JSON: %w", err)
	}
	return diffJSON(want, have, rel, "$")
}

func diffJSON(want, got any, rel float64, path string) error {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return mismatch(path, want, got)
		}
		for _, k := range unionKeys(w, g) {
			sub := path + "." + k
			wv, wok := w[k]
			gv, gok := g[k]
			switch {
			case wok && !gok:
				return fmt.Errorf("%s: key missing from output (baseline has %s)", sub, shortJSON(wv))
			case !wok && gok:
				return fmt.Errorf("%s: unexpected key in output (%s)", sub, shortJSON(gv))
			}
			if err := diffJSON(wv, gv, rel, sub); err != nil {
				return err
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			return mismatch(path, want, got)
		}
		if len(w) != len(g) {
			return fmt.Errorf("%s: baseline has %d elements, output has %d", path, len(w), len(g))
		}
		for i := range w {
			if err := diffJSON(w[i], g[i], rel, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case json.Number:
		g, ok := got.(json.Number)
		if !ok {
			return mismatch(path, want, got)
		}
		wf, werr := w.Float64()
		gf, gerr := g.Float64()
		if werr != nil || gerr != nil {
			return mismatch(path, want, got)
		}
		if !withinTolerance(wf, gf, rel) {
			return fmt.Errorf("%s: baseline has %s, output has %s (relative tolerance %g)", path, w, g, rel)
		}
	default:
		if want != got {
			return mismatch(path, want, got)
		}
	}
	return nil
}

func withinTolerance(want, got, rel float64) bool {
	if want == got {
		return true
	}
	if rel <= 0 {
		return false
	}
	scale := math.Max(math.Abs(want), math.Abs(got))
	return math.Abs(want-got) <= rel*scale
}

func mismatch(path string, want, got any) error {
	return fmt.Errorf("%s: baseline has %s, output has %s", path, shortJSON(want), shortJSON(got))
}

func shortJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

func unionKeys(a, b map[string]any) []string {
	keys := make([]string, 0, len(a)+len(b))
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// decodeJSON decodes with json.Number so the comparison sees the literal
// number instead of a lossy float64.
func decodeJSON(raw []byte, v *any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(v)
}

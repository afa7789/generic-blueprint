package handlers_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
)

// panelEnvEntry mirrors the JSON shape GET /admin/config/env returns.
type panelEnvEntry struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	IsSet   bool   `json:"is_set"`
	Runtime bool   `json:"runtime"`
}

func panelAdminToken(t *testing.T, h *testutil.Harness, email string) string {
	t.Helper()
	return h.Token(h.Fakes.SeedAdmin(email).ID, "admin")
}

func panelStatus(t *testing.T, h *testutil.Harness, token string) []panelEnvEntry {
	t.Helper()
	resp := h.Get("/api/v1/admin/config/env", h.Auth(token))
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/config/env = %d", resp.StatusCode)
	}
	var body struct {
		Data []panelEnvEntry `json:"data"`
	}
	h.Decode(resp, &body)
	return body.Data
}

func panelEnv(t *testing.T, entries []panelEnvEntry, key string) panelEnvEntry {
	t.Helper()
	for _, entry := range entries {
		if entry.Key == key {
			return entry
		}
	}
	t.Fatalf("%s is missing from the panel", key)
	return panelEnvEntry{}
}

func panelImport(t *testing.T, h *testutil.Harness, token, body string) map[string]any {
	t.Helper()
	resp := h.Do(http.MethodPost, "/api/v1/admin/config/import", []byte(body), map[string]string{
		"Authorization": "Bearer " + token,
		"Content-Type":  "text/plain",
	})
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /admin/config/import = %d", resp.StatusCode)
	}
	return h.JSONBody(resp)
}

func panelErrors(t *testing.T, result map[string]any) []string {
	t.Helper()
	raw, ok := result["errors"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		msg, ok := item.(string)
		if !ok {
			t.Fatalf("panel error is not a string: %#v", item)
		}
		out = append(out, msg)
	}
	return out
}

// TestEnvConfigPanel_AppliesProviderEditWithoutRestart is the hot-swap proof:
// the panel changes a provider and the very next read — same process, no
// restart — already reports the new value.
func TestEnvConfigPanel_AppliesProviderEditWithoutRestart(t *testing.T) {
	t.Setenv("EMAIL_PROVIDER", "")
	h := testutil.NewHarness(t)
	token := panelAdminToken(t, h, "panel-hot@example.com")

	before := panelEnv(t, panelStatus(t, h, token), "EMAIL_PROVIDER")
	if !before.Runtime {
		t.Fatal("EMAIL_PROVIDER must be advertised as runtime-overridable")
	}
	if before.Value != "" {
		t.Fatalf("EMAIL_PROVIDER started at %q, want unset", before.Value)
	}

	result := panelImport(t, h, token, "EMAIL_PROVIDER=resend\n")
	if got := result["updated"]; got != float64(1) {
		t.Fatalf("import updated = %v, want 1", got)
	}
	if msg, _ := result["message"].(string); !strings.Contains(msg, "applied without restart") {
		t.Fatalf("import message %q does not report the hot-swap", msg)
	}
	if errs := panelErrors(t, result); len(errs) != 0 {
		t.Fatalf("import reported errors: %v", errs)
	}

	after := panelEnv(t, panelStatus(t, h, token), "EMAIL_PROVIDER")
	if after.Value != "resend" {
		t.Fatalf("EMAIL_PROVIDER = %q after the panel edit, want resend (no restart)", after.Value)
	}

	// Export reads the live value too, so the exported file round-trips into
	// the running process instead of the value it booted with.
	export := h.Get("/api/v1/admin/config/export", h.Auth(token))
	defer func() { _ = export.Body.Close() }()
	if got := string(h.RawBody(export)); !strings.Contains(got, "EMAIL_PROVIDER=resend") {
		t.Fatalf("export does not carry the live provider:\n%s", got)
	}
}

// TestEnvConfigPanel_AppliesCredentialEditWithoutRestart covers a secret: the
// panel learns it is now set while the value stays masked.
func TestEnvConfigPanel_AppliesCredentialEditWithoutRestart(t *testing.T) {
	t.Setenv("OPENAI_KEY", "")
	h := testutil.NewHarness(t)
	token := panelAdminToken(t, h, "panel-cred@example.com")

	before := panelEnv(t, panelStatus(t, h, token), "OPENAI_KEY")
	if !before.Runtime {
		t.Fatal("OPENAI_KEY must be advertised as runtime-overridable")
	}
	if before.IsSet {
		t.Fatal("OPENAI_KEY must start unset")
	}

	panelImport(t, h, token, "OPENAI_KEY=sk-panel-secret\n")

	after := panelEnv(t, panelStatus(t, h, token), "OPENAI_KEY")
	if !after.IsSet {
		t.Fatal("OPENAI_KEY still reads as unset after the panel edit")
	}
	if after.Value != "***" {
		t.Fatalf("OPENAI_KEY leaked through the panel: %q", after.Value)
	}
}

// TestEnvConfigPanel_DevBypassAppliesInDevelopment is the "bypass works in
// dev" half of the guard.
func TestEnvConfigPanel_DevBypassAppliesInDevelopment(t *testing.T) {
	h := testutil.NewHarness(t)
	token := panelAdminToken(t, h, "panel-dev@example.com")

	result := panelImport(t, h, token, "DEV_BYPASS_AUTH=true\n")

	if got := result["updated"]; got != float64(1) {
		t.Fatalf("import updated = %v, want 1", got)
	}
	if errs := panelErrors(t, result); len(errs) != 0 {
		t.Fatalf("development refused the bypass: %v", errs)
	}
	if got := panelEnv(t, panelStatus(t, h, token), "DEV_BYPASS_AUTH").Value; got != "true" {
		t.Fatalf("DEV_BYPASS_AUTH = %q, want true", got)
	}
}

// TestEnvConfigPanel_RefusesDevBypassInProduction is the "refused in
// production" half: the panel reports the refusal and the switch stays off.
func TestEnvConfigPanel_RefusesDevBypassInProduction(t *testing.T) {
	prod := testutil.DefaultTestConfig()
	prod.Env = config.EnvProduction
	h := testutil.NewHarness(t, testutil.WithConfig(prod))
	token := panelAdminToken(t, h, "panel-prod@example.com")

	result := panelImport(t, h, token, "DEV_BYPASS_AUTH=true\n")

	if got := result["updated"]; got != float64(0) {
		t.Fatalf("import updated = %v, want 0 — production must not accept the bypass", got)
	}
	errs := panelErrors(t, result)
	if len(errs) != 1 {
		t.Fatalf("import errors = %v, want exactly one refusal", errs)
	}
	if !strings.Contains(errs[0], "DEV_BYPASS_AUTH") || !strings.Contains(errs[0], "refused") {
		t.Fatalf("refusal %q does not name the switch and read as a refusal", errs[0])
	}

	if got := panelEnv(t, panelStatus(t, h, token), "DEV_BYPASS_AUTH").Value; got != "false" {
		t.Fatalf("DEV_BYPASS_AUTH = %q after the refusal, want false", got)
	}
}

// TestEnvConfigPanel_RefusesUnknownProvider shows a bad panel value fails
// closed instead of pointing the app at a backend that does not exist.
func TestEnvConfigPanel_RefusesUnknownProvider(t *testing.T) {
	h := testutil.NewHarness(t)
	token := panelAdminToken(t, h, "panel-provider@example.com")

	result := panelImport(t, h, token, "EMAIL_PROVIDER=sendgrid\n")

	if errs := panelErrors(t, result); len(errs) != 1 || !strings.Contains(errs[0], "EMAIL_PROVIDER") {
		t.Fatalf("unknown provider not refused: %v", errs)
	}
	if got := panelEnv(t, panelStatus(t, h, token), "EMAIL_PROVIDER").Value; got != "" {
		t.Fatalf("EMAIL_PROVIDER = %q after a refused edit, want unset", got)
	}
}

// TestEnvConfigPanel_PublishesToTheSharedStore pins the mechanism: the panel
// writes a live store, an independent reader of that same store sees the new
// value at its next snapshot, and the config the process booted with is never
// mutated in place.
func TestEnvConfigPanel_PublishesToTheSharedStore(t *testing.T) {
	boot := testutil.DefaultTestConfig()
	handler := handlers.NewEnvConfigHandler(nil, nil, boot)

	app := fiber.New()
	app.Post("/import", handler.ImportEnv)

	req := httptest.NewRequest(http.MethodPost, "/import", strings.NewReader("EMAIL_PROVIDER=resend\n"))
	req.Header.Set("Content-Type", "text/plain")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("panel import: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("panel import = %d", resp.StatusCode)
	}

	if got := handler.ConfigStore().Snapshot().EmailProvider; got != "resend" {
		t.Fatalf("live snapshot EmailProvider = %q, want resend", got)
	}
	if boot.EmailProvider != "" {
		t.Fatalf("boot config was mutated in place: %q", boot.EmailProvider)
	}
}

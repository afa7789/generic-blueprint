package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestVersionHandler_ExposesBuildMetadata(t *testing.T) {
	buildVersion, buildSHA, buildDate = "1.2.3", "abcdef1234567890", "2026-01-02T03:04:05Z"

	app := fiber.New()
	app.Get("/version", versionHandler())

	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/version", nil))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}

	var body struct {
		Version   string `json:"version"`
		SHA       string `json:"sha"`
		BuildDate string `json:"build_date"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Version != "1.2.3" || body.SHA != "abcdef1234567890" || body.BuildDate != "2026-01-02T03:04:05Z" {
		t.Fatalf("unexpected payload: %+v", body)
	}
}

// TestResolveBuildInfo_NeverEmpty proves the ldflags-missing path still yields
// a complete answer for /version.
func TestResolveBuildInfo_NeverEmpty(t *testing.T) {
	buildVersion, buildSHA, buildDate = "", "", ""

	version, sha, date := resolveBuildInfo()
	if version == "" || sha == "" || date == "" {
		t.Fatalf("resolveBuildInfo returned empties: %q %q %q", version, sha, date)
	}
}

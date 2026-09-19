package middleware_test

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/pkg/middleware"
)

// storagePrefix mirrors STORAGE_URL_PREFIX, where the browser PUTs presigned
// uploads directly.
const storagePrefix = "/static"

// serveApp starts app on a random loopback port so requests go through the real
// fasthttp server — HeaderReceived is only exercised there, never by app.Test.
func serveApp(t *testing.T, app *fiber.App) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = app.Shutdown() })
	go func() { _ = app.Listener(ln) }()
	return "http://" + ln.Addr().String()
}

func postBody(t *testing.T, method, url, body string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return doRequest(t, req)
}

// postRefused sends the body only after the server accepts it: fasthttp decides
// an oversized body from Content-Length and closes the connection, so a plain
// client racing to write the bytes gets a broken pipe instead of the 413.
func postRefused(t *testing.T, method, url, body string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Expect", "100-continue")
	return doRequest(t, req)
}

func doRequest(t *testing.T, req *http.Request) int {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode
}

// largePayloadApp mounts the routes that carry a large body (the multipart admin
// upload and the presigned direct PUT) next to a JSON route, under the given
// configured storage mount point.
func largePayloadApp(t *testing.T, storageMount string, globalMax int) string {
	t.Helper()
	app := fiber.New()
	middleware.InstallRouteBodyLimits(app, middleware.DefaultBodyLimits(storageMount), globalMax)
	ok := func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) }
	app.Post(middleware.UploadPath, ok)
	app.Post("/api/v1/admin/uploads/initiate", ok)
	app.Put(storagePrefix+"/*", ok)
	return serveApp(t, app)
}

// The large-payload routes accept a body of the same size the JSON route
// refuses: the ceiling is per route, not per app.
func TestRouteBodyLimits_LargeRoutesAcceptWhatJSONRejects(t *testing.T) {
	base := largePayloadApp(t, storagePrefix, 0)
	overJSON := strings.Repeat("a", middleware.JSONBodyLimitBytes+1)
	underBoth := strings.Repeat("a", middleware.JSONBodyLimitBytes/2)

	if got := postRefused(t, http.MethodPost, base+"/api/v1/admin/uploads/initiate", overJSON); got != http.StatusRequestEntityTooLarge {
		t.Errorf("JSON route with %d bytes: got %d, want 413", len(overJSON), got)
	}
	if got := postBody(t, http.MethodPost, base+middleware.UploadPath, overJSON); got != http.StatusOK {
		t.Errorf("upload route with %d bytes: got %d, want 200", len(overJSON), got)
	}
	// The presigned direct PUT is the same payload, straight to storage.
	if got := postBody(t, http.MethodPut, base+storagePrefix+"/incoming/deadbeef", overJSON); got != http.StatusOK {
		t.Errorf("presigned PUT with %d bytes: got %d, want 200", len(overJSON), got)
	}
	// The JSON route still accepts a body under its own limit.
	if got := postBody(t, http.MethodPost, base+"/api/v1/admin/uploads/initiate", underBoth); got != http.StatusOK {
		t.Errorf("JSON route with %d bytes: got %d, want 200", len(underBoth), got)
	}
}

// An absolute storage mount point keeps its path in the rule, so a configured
// "http://host/static" still covers the request's "/static/..." path.
func TestRouteBodyLimits_AbsoluteStoragePrefix(t *testing.T) {
	base := largePayloadApp(t, "http://127.0.0.1:1"+storagePrefix, 0)
	overJSON := strings.Repeat("a", middleware.JSONBodyLimitBytes+1)

	if got := postBody(t, http.MethodPut, base+storagePrefix+"/incoming/deadbeef", overJSON); got != http.StatusOK {
		t.Errorf("presigned PUT with %d bytes: got %d, want 200", len(overJSON), got)
	}
	if got := postRefused(t, http.MethodPost, base+"/api/v1/admin/uploads/initiate", overJSON); got != http.StatusRequestEntityTooLarge {
		t.Errorf("JSON route with %d bytes: got %d, want 413", len(overJSON), got)
	}
}

// The env-configured global limit stays a ceiling: a route limit larger than it
// is clamped, so no route accepts a body the global limit refuses.
func TestRouteBodyLimits_GlobalLimitIsTheCeiling(t *testing.T) {
	const globalMax = 1 << 20
	base := largePayloadApp(t, storagePrefix, globalMax)

	if got := postRefused(t, http.MethodPost, base+middleware.UploadPath, strings.Repeat("a", globalMax+1)); got != http.StatusRequestEntityTooLarge {
		t.Errorf("upload route past the global ceiling: got %d, want 413", got)
	}
	if got := postBody(t, http.MethodPost, base+middleware.UploadPath, strings.Repeat("a", globalMax)); got != http.StatusOK {
		t.Errorf("upload route at the global ceiling: got %d, want 200", got)
	}
}

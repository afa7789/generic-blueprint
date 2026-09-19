package middleware_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/pkg/middleware"
)

// securityApp mounts the global security middleware in front of a route that
// answers for both safe and state-changing methods.
func securityApp(t *testing.T) *fiber.App {
	t.Helper()
	app := fiber.New()
	app.Use(middleware.SecurityHeaders())
	handler := func(c *fiber.Ctx) error { return c.SendStatus(200) }
	app.Get("/", handler)
	app.Post("/", handler)
	return app
}

// response carries the parts of an HTTP response these tests assert on. The
// helper reads and closes the real body before returning, so no caller can
// leak it (and bodyclose can see the close).
type response struct {
	StatusCode int
	Header     http.Header
	Cookies    []*http.Cookie
}

func request(t *testing.T, app *fiber.App, method string, prepare func(*http.Request)) response {
	t.Helper()
	req := httptest.NewRequest(method, "/", nil)
	if prepare != nil {
		prepare(req)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return response{StatusCode: resp.StatusCode, Header: resp.Header, Cookies: resp.Cookies()}
}

func TestSecurityHeaders_EmitsReportOnlyCSP(t *testing.T) {
	app := securityApp(t)

	resp := request(t, app, http.MethodGet, nil)
	policy := resp.Header.Get("Content-Security-Policy-Report-Only")
	if policy == "" {
		t.Fatal("expected Content-Security-Policy-Report-Only on every response")
	}
	if resp.Header.Get("Content-Security-Policy") != "" {
		t.Fatal("report-only mode must not enforce the policy yet")
	}
	for _, directive := range []string{"default-src 'self'", "frame-ancestors 'none'", "object-src 'none'"} {
		if !strings.Contains(policy, directive) {
			t.Fatalf("policy %q is missing %q", policy, directive)
		}
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("expected the standard security headers to survive")
	}
}

func TestSecurityHeaders_EnforcesWhenReportOnlyDisabled(t *testing.T) {
	t.Setenv("CSP_REPORT_ONLY", "false")
	app := securityApp(t)

	resp := request(t, app, http.MethodGet, nil)
	if resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatal("expected an enforcing Content-Security-Policy")
	}
	if resp.Header.Get("Content-Security-Policy-Report-Only") != "" {
		t.Fatal("expected no report-only header when enforcing")
	}
}

// Production mode must not require new configuration: the policy is still
// emitted and the CSRF cookie is flagged Secure.
func TestSecurityHeaders_ProductionEnvNeedsNoExtraConfig(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("CSP_REPORT_ONLY", "")
	app := securityApp(t)

	resp := request(t, app, http.MethodGet, nil)
	if resp.Header.Get("Content-Security-Policy-Report-Only") == "" {
		t.Fatal("expected the report-only CSP in production too")
	}
	for _, cookie := range resp.Cookies {
		if cookie.Name == middleware.CSRFCookieName && !cookie.Secure {
			t.Fatal("expected a Secure CSRF cookie outside development")
		}
	}
}

func TestCSRF_SafeRequestsGetTokenCookie(t *testing.T) {
	app := securityApp(t)

	resp := request(t, app, http.MethodGet, func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "access_token", Value: "token"})
	})
	if resp.StatusCode != 200 {
		t.Fatalf("expected a safe request with cookies to pass, got %d", resp.StatusCode)
	}

	for _, cookie := range resp.Cookies {
		if cookie.Name == middleware.CSRFCookieName {
			if cookie.Value == "" || cookie.HttpOnly {
				t.Fatalf("expected a readable non-empty csrf cookie, got %+v", cookie)
			}
			return
		}
	}
	t.Fatalf("expected a %s cookie to be issued", middleware.CSRFCookieName)
}

func TestCSRF_MutationWithForeignOriginRejected(t *testing.T) {
	app := securityApp(t)

	resp := request(t, app, http.MethodPost, func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "access_token", Value: "token"})
		req.Header.Set("Origin", "https://evil.example")
	})
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for a cross-origin mutation with cookies, got %d", resp.StatusCode)
	}
}

func TestCSRF_MutationWithoutAuthCookiesAllowed(t *testing.T) {
	app := securityApp(t)

	// Login/register/webhook style requests carry no ambient credentials, so a
	// cross-site page cannot make the browser forge them.
	resp := request(t, app, http.MethodPost, func(req *http.Request) {
		req.Header.Set("Origin", "https://evil.example")
	})
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 for a mutation without auth cookies, got %d", resp.StatusCode)
	}
}

func TestCSRF_MutationWithSameOriginAllowed(t *testing.T) {
	app := securityApp(t)

	// httptest.NewRequest uses example.com as the request host.
	resp := request(t, app, http.MethodPost, func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "access_token", Value: "token"})
		req.Header.Set("Origin", "http://example.com")
	})
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 for a same-origin mutation, got %d", resp.StatusCode)
	}

	resp = request(t, app, http.MethodPost, func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "refresh_token", Value: "token"})
		req.Header.Set("Referer", "http://example.com/admin/security")
	})
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 for a mutation whose Referer matches the host, got %d", resp.StatusCode)
	}
}

func TestCSRF_MutationWithConfiguredFrontendOriginAllowed(t *testing.T) {
	t.Setenv("FRONTEND_URL", "http://localhost:5173")
	app := securityApp(t)

	// The SPA calls the API directly in dev (VITE_API_URL), so its origin is
	// not the API host.
	resp := request(t, app, http.MethodPost, func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "access_token", Value: "token"})
		req.Header.Set("Origin", "http://localhost:5173")
	})
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 for the configured frontend origin, got %d", resp.StatusCode)
	}
}

func TestCSRF_MutationWithDoubleSubmitTokenAllowed(t *testing.T) {
	app := securityApp(t)

	resp := request(t, app, http.MethodPost, func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "access_token", Value: "token"})
		req.AddCookie(&http.Cookie{Name: middleware.CSRFCookieName, Value: "csrf-value"})
		req.Header.Set(middleware.CSRFHeaderName, "csrf-value")
		req.Header.Set("Origin", "https://evil.example")
	})
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 when the double-submit token matches, got %d", resp.StatusCode)
	}

	resp = request(t, app, http.MethodPost, func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "access_token", Value: "token"})
		req.AddCookie(&http.Cookie{Name: middleware.CSRFCookieName, Value: "csrf-value"})
		req.Header.Set(middleware.CSRFHeaderName, "other-value")
		req.Header.Set("Origin", "https://evil.example")
	})
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 when the double-submit token does not match, got %d", resp.StatusCode)
	}
}

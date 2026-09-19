package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

// Cookie and header names of the double-submit CSRF check. The cookie is
// readable by the SPA on purpose: the client echoes it back in the header, so
// a cross-site request can carry the cookie but never the matching header.
const (
	CSRFCookieName = "csrf_token"
	CSRFHeaderName = "X-CSRF-Token"
)

// contentSecurityPolicy covers what the frontend actually loads: bundled
// assets and FontAwesome fonts from the app origin, Stripe.js and its iframes,
// and remote product/blog cover images.
//
// ponytail: single policy string, also duplicated in nginx/default.conf for
// the SPA document; extract to a shared template when a third consumer appears.
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self' https://js.stripe.com; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob: https:; " +
	"font-src 'self' data:; " +
	"connect-src 'self' https://api.stripe.com; " +
	"frame-src https://js.stripe.com https://hooks.stripe.com; " +
	"worker-src 'self' blob:; " +
	"object-src 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'none'"

// SecurityHeaders installs the global security middleware: the standard
// security headers, the Content-Security-Policy, and the cross-origin (CSRF)
// guard for state-changing requests.
//
// The CSRF guard is composed here because this is the middleware main.go
// already mounts globally; move it to its own app.Use entry point once
// main.go is free to add one.
//
// CSP_REPORT_ONLY (default true) emits Content-Security-Policy-Report-Only;
// set it to "false" to enforce. FRONTEND_URL (comma separated) and ENV mirror
// the values config.Load uses — the middleware takes no *config.Config yet.
func SecurityHeaders() fiber.Handler {
	allowedOrigins := frontendOrigins()
	secureCookies := envOr("ENV", "development") != "development"
	reportOnly := envOr("CSP_REPORT_ONLY", "true") != "false"

	return func(c *fiber.Ctx) error {
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("X-Frame-Options", "DENY")
		c.Set("X-XSS-Protection", "1; mode=block")
		c.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if reportOnly {
			c.Set("Content-Security-Policy-Report-Only", contentSecurityPolicy)
		} else {
			c.Set("Content-Security-Policy", contentSecurityPolicy)
		}
		return enforceCrossOrigin(c, allowedOrigins, secureCookies)
	}
}

// enforceCrossOrigin rejects state-changing requests that carry ambient
// credentials (the auth cookies) but come from another origin without a valid
// double-submit token. Requests authenticated by an explicit header
// (Bearer/API key), webhooks and unauthenticated posts carry no cookies, so
// they are not forgeable and pass through untouched.
func enforceCrossOrigin(c *fiber.Ctx, allowedOrigins map[string]struct{}, secureCookies bool) error {
	if isSafeMethod(c.Method()) {
		issueCSRFToken(c, secureCookies)
		return c.Next()
	}
	if !hasAuthCookie(c) {
		return c.Next()
	}
	if sameOrigin(c, allowedOrigins) || hasValidCSRFToken(c) {
		return c.Next()
	}
	return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "cross-origin request rejected"})
}

func isSafeMethod(method string) bool {
	switch method {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions, fiber.MethodTrace:
		return true
	}
	return false
}

func hasAuthCookie(c *fiber.Ctx) bool {
	return c.Cookies("access_token") != "" || c.Cookies("refresh_token") != ""
}

// sameOrigin reports whether the request was initiated by the app itself:
// either the Origin/Referer matches the requested host, or it is one of the
// configured frontend origins (the SPA calls the API directly on its own
// origin when VITE_API_URL points at the backend).
func sameOrigin(c *fiber.Ctx, allowedOrigins map[string]struct{}) bool {
	origin := c.Get("Origin")
	if origin == "" {
		origin = originFromReferer(c.Get("Referer"))
	}
	if origin == "" {
		return false
	}
	if _, ok := allowedOrigins[strings.ToLower(strings.TrimSuffix(origin, "/"))]; ok {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, c.Get("Host"))
}

func originFromReferer(referer string) string {
	u, err := url.Parse(referer)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// hasValidCSRFToken compares the header against the cookie in constant time.
func hasValidCSRFToken(c *fiber.Ctx) bool {
	cookie := c.Cookies(CSRFCookieName)
	header := c.Get(CSRFHeaderName)
	if cookie == "" || header == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookie), []byte(header)) == 1
}

// issueCSRFToken hands the browser a token to echo back on mutations. It is
// issued on safe requests so the SPA has one before it ever mutates state.
func issueCSRFToken(c *fiber.Ctx, secureCookies bool) {
	if c.Cookies(CSRFCookieName) != "" {
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return
	}
	c.Cookie(&fiber.Cookie{
		Name:     CSRFCookieName,
		Value:    hex.EncodeToString(raw[:]),
		Path:     "/",
		HTTPOnly: false,
		SameSite: "Lax",
		Secure:   secureCookies,
		MaxAge:   int((7 * 24 * time.Hour).Seconds()),
	})
}

// frontendOrigins reads the same FRONTEND_URL list config.Load and the CORS
// config use, so a directly-addressed SPA origin is accepted as same-site.
func frontendOrigins() map[string]struct{} {
	origins := make(map[string]struct{})
	for _, o := range strings.Split(envOr("FRONTEND_URL", "http://localhost:5173"), ",") {
		o = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(o), "/"))
		if o != "" {
			origins[o] = struct{}{}
		}
	}
	return origins
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// RequestSizeLimit limits request body size
func RequestSizeLimit(maxBytes int) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if len(c.Body()) > maxBytes {
			return c.Status(413).JSON(fiber.Map{"error": "request too large"})
		}
		return c.Next()
	}
}

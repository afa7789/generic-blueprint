package middleware

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

// JSONBodyLimitBytes is the default ceiling for every route that does not
// declare its own rule.
const JSONBodyLimitBytes = 1 << 20 // 1 MiB

// RouteBodyLimit gives one path its own body ceiling. Path matches exactly, or
// as a prefix when it ends with "/".
type RouteBodyLimit struct {
	Path     string
	MaxBytes int
}

func (r RouteBodyLimit) matches(path string) bool {
	if strings.HasSuffix(r.Path, "/") {
		return strings.HasPrefix(path, r.Path)
	}
	return path == r.Path
}

// RouteBodyLimits returns the fasthttp HeaderReceived callback enforcing rules.
// Unlisted paths get JSONBodyLimitBytes; globalMax is the ceiling every route
// is clamped to (0 leaves the per-route value unclamped).
//
// The ceiling is decided from the request path inside fasthttp's HeaderReceived
// hook — before a single body byte is read, so an oversized request is refused
// instead of buffered.
func RouteBodyLimits(rules []RouteBodyLimit, globalMax int) func(*fasthttp.RequestHeader) fasthttp.RequestConfig {
	return func(h *fasthttp.RequestHeader) fasthttp.RequestConfig {
		limit := JSONBodyLimitBytes
		path := requestPath(h.RequestURI())
		for _, rule := range rules {
			if rule.matches(path) {
				limit = rule.MaxBytes
				break
			}
		}
		if globalMax > 0 && limit > globalMax {
			limit = globalMax
		}
		return fasthttp.RequestConfig{MaxRequestBodySize: limit}
	}
}

// InstallRouteBodyLimits enables route-aware body ceilings on app. Fiber builds
// its fasthttp server lazily (only when it starts serving), so the patch is
// registered as an OnListen hook and applied right before the listener runs.
func InstallRouteBodyLimits(app *fiber.App, rules []RouteBodyLimit, globalMax int) {
	app.Hooks().OnListen(func(fiber.ListenData) error {
		if srv := app.Server(); srv != nil {
			srv.HeaderReceived = RouteBodyLimits(rules, globalMax)
		}
		return nil
	})
}

// requestPath drops the query string and fragment from a request URI.
func requestPath(requestURI []byte) string {
	path := string(requestURI)
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	return path
}

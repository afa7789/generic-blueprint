package middleware_test

import (
	"testing"

	"github.com/valyala/fasthttp"

	"github.com/afa/blueprint/kit/middleware"
)

func bodyLimitFor(rules []middleware.RouteBodyLimit, globalMax int, uri string) int {
	var h fasthttp.RequestHeader
	h.SetRequestURI(uri)
	return middleware.RouteBodyLimits(rules, globalMax)(&h).MaxRequestBodySize
}

// An unlisted path gets the JSON ceiling; a listed prefix keeps its own, and
// the query string never confuses the match.
func TestRouteBodyLimits_SelectsByPath(t *testing.T) {
	rules := []middleware.RouteBodyLimit{{Path: "/static/", MaxBytes: 32 << 20}}

	if got := bodyLimitFor(rules, 0, "/api/v1/items"); got != middleware.JSONBodyLimitBytes {
		t.Fatalf("unlisted path limit = %d, want %d", got, middleware.JSONBodyLimitBytes)
	}
	if got := bodyLimitFor(rules, 0, "/static/logo.png"); got != 32<<20 {
		t.Fatalf("listed prefix limit = %d, want %d", got, 32<<20)
	}
	if got := bodyLimitFor(rules, 0, "/static/logo.png?token=x"); got != 32<<20 {
		t.Fatalf("prefix with query limit = %d, want %d", got, 32<<20)
	}
	if got := bodyLimitFor(rules, 0, "/static"); got != middleware.JSONBodyLimitBytes {
		t.Fatalf("prefix without the trailing slash = %d, want the JSON ceiling", got)
	}
}

// A rule larger than the global ceiling is clamped, so no route accepts a body
// the global limit refuses.
func TestRouteBodyLimits_GlobalLimitClamps(t *testing.T) {
	rules := []middleware.RouteBodyLimit{{Path: "/upload", MaxBytes: 32 << 20}}
	const globalMax = 1 << 20

	if got := bodyLimitFor(rules, globalMax, "/upload"); got != globalMax {
		t.Fatalf("clamped limit = %d, want %d", got, globalMax)
	}
	if got := bodyLimitFor(nil, 0, "/upload"); got != middleware.JSONBodyLimitBytes {
		t.Fatalf("unclamped default = %d, want %d", got, middleware.JSONBodyLimitBytes)
	}
}

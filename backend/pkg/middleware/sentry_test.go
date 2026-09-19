package middleware_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/pkg/middleware"
)

func TestNewSentry_NoDSNIsDisabled(t *testing.T) {
	s, err := middleware.NewSentry(middleware.SentryConfig{})
	if err != nil {
		t.Fatalf("NewSentry without DSN: %v", err)
	}
	if s != nil {
		t.Fatal("no DSN must yield a nil (disabled) reporter")
	}
	if s.Enabled() {
		t.Fatal("nil reporter must report disabled")
	}
}

func TestNewSentry_RejectsMalformedDSN(t *testing.T) {
	if _, err := middleware.NewSentry(middleware.SentryConfig{DSN: "not-a-dsn"}); err == nil {
		t.Fatal("malformed DSN must be rejected")
	}
}

// TestSentry_CapturesErrorWithRequestID proves the disabled/enabled contract
// and that the event carries the request id as a Sentry tag.
func TestSentry_CapturesErrorWithRequestID(t *testing.T) {
	var (
		mu     sync.Mutex
		events []capturedEvent
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		events = append(events, capturedEvent{path: r.URL.Path, auth: r.Header.Get("X-Sentry-Auth"), body: string(body)})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dsn := "http://public-key@" + strings.TrimPrefix(srv.URL, "http://") + "/42"
	reporter, err := middleware.NewSentry(middleware.SentryConfig{DSN: dsn, Environment: "test"})
	if err != nil {
		t.Fatalf("NewSentry: %v", err)
	}

	app := fiber.New()
	app.Use(middleware.SentryMiddleware(reporter))
	app.Use(middleware.RequestID())
	app.Get("/boom", func(*fiber.Ctx) error { return fiber.NewError(fiber.StatusInternalServerError, "kaboom") })
	app.Get("/missing", func(*fiber.Ctx) error { return fiber.NewError(fiber.StatusNotFound, "nope") })

	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	req.Header.Set(middleware.HeaderRequestID, "corr-sentry-1")
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test /boom: %v", err)
	}
	_ = res.Body.Close()

	mu.Lock()
	got := append([]capturedEvent(nil), events...)
	mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("expected 1 captured event, got %d", len(got))
	}
	if got[0].path != "/api/42/store/" {
		t.Errorf("store path = %q", got[0].path)
	}
	if !strings.Contains(got[0].auth, "sentry_key=public-key") {
		t.Errorf("auth header = %q", got[0].auth)
	}
	if !strings.Contains(got[0].body, `"request_id":"corr-sentry-1"`) {
		t.Errorf("event missing request_id tag: %s", got[0].body)
	}
	if !strings.Contains(got[0].body, "kaboom") {
		t.Errorf("event missing error message: %s", got[0].body)
	}

	// A 4xx is not an application error: it must not reach Sentry.
	notFound, err := app.Test(httptest.NewRequest(http.MethodGet, "/missing", nil))
	if err != nil {
		t.Fatalf("app.Test /missing: %v", err)
	}
	_ = notFound.Body.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("4xx must not be captured, events = %d", len(events))
	}
}

type capturedEvent struct {
	path string
	auth string
	body string
}

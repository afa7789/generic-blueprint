package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

func TestRequestID_GeneratesAndEchoes(t *testing.T) {
	app := fiber.New()
	var seenInHandler string
	app.Use(middleware.RequestID())
	app.Get("/", func(c *fiber.Ctx) error {
		seenInHandler = middleware.RequestIDFrom(c)
		return c.SendStatus(fiber.StatusOK)
	})

	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer res.Body.Close()
	echoed := res.Header.Get(middleware.HeaderRequestID)
	if echoed == "" {
		t.Fatal("response is missing X-Request-ID")
	}
	if seenInHandler != echoed {
		t.Fatalf("handler saw %q but response echoed %q", seenInHandler, echoed)
	}
}

func TestRequestID_PreservesClientValue(t *testing.T) {
	app := fiber.New()
	var seenInHandler string
	app.Use(middleware.RequestID())
	app.Get("/", func(c *fiber.Ctx) error {
		seenInHandler = middleware.RequestIDFrom(c)
		return c.SendStatus(fiber.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(middleware.HeaderRequestID, "client-supplied-id-42")
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer res.Body.Close()
	if got := res.Header.Get(middleware.HeaderRequestID); got != "client-supplied-id-42" {
		t.Fatalf("response echoed %q, want the client id", got)
	}
	if seenInHandler != "client-supplied-id-42" {
		t.Fatalf("handler saw %q, want the client id", seenInHandler)
	}
}

func TestRequestID_DiscardsHostileValue(t *testing.T) {
	app := fiber.New()
	app.Use(middleware.RequestID())
	app.Get("/", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(middleware.HeaderRequestID, strings.Repeat("x", 200))
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer res.Body.Close()
	if got := res.Header.Get(middleware.HeaderRequestID); len(got) > 128 || got == "" {
		t.Fatalf("oversized id was not replaced: %d chars", len(got))
	}
}

type logCaptureRepo struct {
	entries chan *domain.AppLog
}

func (c *logCaptureRepo) Create(_ context.Context, entry *domain.AppLog) error {
	c.entries <- entry
	return nil
}

func (c *logCaptureRepo) List(context.Context, *string, *string, *string, *time.Time, *time.Time, int, int) ([]domain.AppLog, int, error) {
	return nil, 0, nil
}

func (c *logCaptureRepo) LatestSince(context.Context, int64, int) ([]domain.AppLog, error) {
	return nil, nil
}

func (c *logCaptureRepo) Cleanup(context.Context, int) (int64, error) { return 0, nil }

// TestAppLog_CarriesRequestID proves the same id that reaches the response
// header also reaches the persisted log line for that request.
func TestAppLog_CarriesRequestID(t *testing.T) {
	repo := &logCaptureRepo{entries: make(chan *domain.AppLog, 1)}
	app := fiber.New()
	app.Use(middleware.RequestID())
	app.Use(middleware.AppLog(repo))
	app.Post("/things", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	req := httptest.NewRequest(http.MethodPost, "/things", nil)
	req.Header.Set(middleware.HeaderRequestID, "corr-777")
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer res.Body.Close()
	if got := res.Header.Get(middleware.HeaderRequestID); got != "corr-777" {
		t.Fatalf("response header = %q", got)
	}

	select {
	case entry := <-repo.entries:
		if metadata := string(entry.Metadata); !strings.Contains(metadata, `"request_id":"corr-777"`) {
			t.Fatalf("log metadata missing correlation id: %s", metadata)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no log entry persisted")
	}
}

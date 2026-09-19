package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/kit/middleware"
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

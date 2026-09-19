package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/httpx"
	"github.com/gofiber/fiber/v2"
)

func TestErrorHandlerMapsTypedErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"not found", domain.ErrNotFound, http.StatusNotFound},
		{"not found, wrapped", fmt.Errorf("jobs.FindByID: %w", domain.ErrNotFound), http.StatusNotFound},
		{"invalid input", domain.ErrInvalidInput, http.StatusBadRequest},
		{"unauthorized", domain.ErrUnauthorized, http.StatusUnauthorized},
		{"forbidden", domain.ErrForbidden, http.StatusForbidden},
		{"expired", domain.ErrExpired, http.StatusGone},
		{"circuit open", httpx.ErrCircuitOpen, http.StatusServiceUnavailable},
		{"rate limited", &httpx.RateLimitError{Provider: "stripe", RetryAfter: 2 * time.Second}, http.StatusTooManyRequests},
		{"fiber error", fiber.NewError(fiber.StatusConflict, "email already in use"), http.StatusConflict},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body, header := callFailedRoute(t, tc.err)
			if status != tc.code {
				t.Fatalf("got status %d, want %d (body=%v)", status, tc.code, body)
			}
			if msg, _ := body["error"].(string); msg == "" {
				t.Fatalf("expected a non-empty error message, got %v", body)
			}
			var rateLimited *httpx.RateLimitError
			if errors.As(tc.err, &rateLimited) && header.Get("Retry-After") == "" {
				t.Fatal("expected a Retry-After header for a rate-limited provider")
			}
		})
	}
}

func TestErrorHandlerKeepsExtraErrorFields(t *testing.T) {
	err := newHTTPError(fiber.StatusTooManyRequests, "too many failed login attempts", fiber.Map{"retry_after": 42})
	status, body, _ := callFailedRoute(t, err)
	if status != http.StatusTooManyRequests {
		t.Fatalf("got status %d, want 429", status)
	}
	if body["error"] != "too many failed login attempts" {
		t.Fatalf("got error %v", body["error"])
	}
	if body["retry_after"] != float64(42) {
		t.Fatalf("extra field lost: %v", body)
	}
}

func TestErrorHandlerDoesNotLeakUnexpectedErrors(t *testing.T) {
	const secret = "postgres://blueprint:hunter2@db:5432/blueprint"
	status, body, _ := callFailedRoute(t, fmt.Errorf("query failed against %s", secret))
	if status != http.StatusInternalServerError {
		t.Fatalf("got status %d, want 500", status)
	}
	if msg, _ := body["error"].(string); msg != "internal server error" {
		t.Fatalf("got error message %q, want the generic one", msg)
	}
	raw, _ := json.Marshal(body)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("response leaked the wrapped error: %s", raw)
	}
}

// callFailedRoute serves err from a route on an app configured with the real
// ErrorHandler, and returns the status, decoded body and response headers.
func callFailedRoute(t *testing.T, err error) (int, map[string]any, http.Header) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: ErrorHandler})
	app.All("/failed", func(c *fiber.Ctx) error { return err })

	resp, err2 := app.Test(httptest.NewRequest(http.MethodGet, "/failed", nil), -1)
	if err2 != nil {
		t.Fatal(err2)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err2 := io.ReadAll(resp.Body)
	if err2 != nil {
		t.Fatal(err2)
	}
	var body map[string]any
	if err2 := json.Unmarshal(raw, &body); err2 != nil {
		t.Fatalf("decode body %q: %v", raw, err2)
	}
	return resp.StatusCode, body, resp.Header
}

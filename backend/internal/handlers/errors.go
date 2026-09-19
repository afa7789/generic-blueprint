package handlers

import (
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/httpx"
	"github.com/gofiber/fiber/v2"
)

// ErrorHandler is the API's single Fiber error handler. Handlers return typed
// errors — a domain sentinel for a condition the domain recognises, or a
// *fiber.Error when the response needs a message the handler authored — and
// only this function formats the body. Anything else is unexpected: it is
// logged in full server-side and answered with a bare 500, so stack traces
// and secrets never leak through a response body.
func ErrorHandler(c *fiber.Ctx, err error) error {
	status, message := errorResponse(err)
	body := fiber.Map{"error": message}

	// A few responses carry more than a status and a message — the lockout
	// window, the env var an operator must set. Those fields stay here so the
	// handler never formats an error body itself.
	var withFields *httpError
	if errors.As(err, &withFields) {
		for key, value := range withFields.fields {
			body[key] = value
		}
	}

	// A provider that answered 429 tells the client when to come back.
	var rateLimited *httpx.RateLimitError
	if errors.As(err, &rateLimited) {
		if secs := int((rateLimited.RetryAfter + time.Second - 1) / time.Second); secs > 0 {
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(secs))
		}
	}

	if status >= fiber.StatusInternalServerError {
		log.Printf("http %s %s: %v", c.Method(), c.Path(), err)
	}
	return c.Status(status).JSON(body)
}

// httpError carries a status, a client-safe message and extra client-safe JSON
// fields. Callers use newHTTPError when a response needs something beyond a
// status and a message; the ErrorHandler remains the only place that writes
// the body.
type httpError struct {
	status  int
	message string
	fields  fiber.Map
}

func (e *httpError) Error() string { return e.message }

// newHTTPError builds an HTTP error with additional response fields. Both the
// message and the fields must be safe to expose to the client.
func newHTTPError(status int, message string, fields fiber.Map) error {
	return &httpError{status: status, message: message, fields: fields}
}

// errorResponse maps err to a status code and a client-safe message.
func errorResponse(err error) (status int, message string) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return fiber.StatusNotFound, domain.ErrNotFound.Error()
	case errors.Is(err, domain.ErrInvalidInput):
		return fiber.StatusBadRequest, domain.ErrInvalidInput.Error()
	case errors.Is(err, domain.ErrUnauthorized):
		return fiber.StatusUnauthorized, domain.ErrUnauthorized.Error()
	case errors.Is(err, domain.ErrForbidden):
		return fiber.StatusForbidden, domain.ErrForbidden.Error()
	case errors.Is(err, domain.ErrExpired):
		return fiber.StatusGone, domain.ErrExpired.Error()
	case errors.Is(err, httpx.ErrCircuitOpen):
		return fiber.StatusServiceUnavailable, "provider unavailable"
	}

	var rateLimited *httpx.RateLimitError
	if errors.As(err, &rateLimited) {
		return fiber.StatusTooManyRequests, "provider rate limited"
	}

	var withFields *httpError
	if errors.As(err, &withFields) {
		return withFields.status, withFields.message
	}

	var fe *fiber.Error
	if errors.As(err, &fe) {
		return fe.Code, fe.Message
	}

	return fiber.StatusInternalServerError, "internal server error"
}

package middleware

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// HeaderRequestID is the correlation header echoed on every response and
// accepted (and preserved) from the client.
const HeaderRequestID = "X-Request-ID"

// requestIDLocals is the Fiber Locals key holding the id for the request.
const requestIDLocals = "request_id"

// maxRequestIDLen bounds an id taken from the client so a hostile header cannot
// bloat every log line.
const maxRequestIDLen = 128

// RequestID assigns a correlation id to the request: it reuses the incoming
// X-Request-ID when the client sent a usable one and generates a UUID
// otherwise, stores it in Locals for handlers and middleware, and echoes it on
// the response so the caller can correlate its own logs.
func RequestID() fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Locals(requestIDLocals, usableRequestID(c.Get(HeaderRequestID)))
		c.Set(HeaderRequestID, RequestIDFrom(c))
		return c.Next()
	}
}

// RequestIDFrom returns the correlation id of the current request, or "" when
// the RequestID middleware was not mounted.
func RequestIDFrom(c *fiber.Ctx) string {
	id, _ := c.Locals(requestIDLocals).(string)
	return id
}

func usableRequestID(candidate string) string {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" || len(candidate) > maxRequestIDLen || strings.ContainsAny(candidate, "\r\n") {
		return uuid.NewString()
	}
	return candidate
}

package domain

import "errors"

// Sentinel errors returned by handlers when a request fails for a reason the
// domain recognises. The HTTP layer maps each one to exactly one status code
// and one client-safe message, in a single Fiber ErrorHandler, so handlers
// never build error bodies themselves.
//
// Anything that is not one of these sentinels — or a *fiber.Error carrying a
// message the handler authored — is treated as unexpected: it is logged with
// full detail server-side and reported to the client as a bare 500, so stack
// traces and secrets never reach a response body.
var (
	// ErrNotFound maps to 404.
	ErrNotFound = errors.New("not found")
	// ErrInvalidInput maps to 400.
	ErrInvalidInput = errors.New("invalid input")
	// ErrUnauthorized maps to 401.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrForbidden maps to 403.
	ErrForbidden = errors.New("forbidden")
	// ErrExpired maps to 410.
	ErrExpired = errors.New("expired")
)

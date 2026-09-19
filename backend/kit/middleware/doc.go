// Package middleware is the Blueprint HTTP-machinery kit: the domain-free
// pieces a Fiber app composes from values it owns — correlation ids, per-route
// request-body ceilings and fixed-window rate limiting (with the store and the
// metrics observer injected by the caller).
//
// It is a standalone Go module (github.com/afa/blueprint/kit/middleware)
// released under the tag middleware/vX.Y.Z and consumed by the shell through
// the workspace. It never imports backend/internal/** — the boundary is
// enforced by backend/kit/check-boundary.sh, not by review.
//
// What is deliberately NOT here is the application policy that lives in the
// shell's pkg/middleware: JWT session auth and role claims, API-key scopes,
// tenant resolution, audit/access logging, the CSP and CSRF rules, and the
// per-tier ceilings (users.tier, the usage_lifetime ledger). Those carry the
// product's vocabulary, so they stay in the shell.
//
// Nothing here is package-level state: Store and Observer are supplied by the
// caller in a LimiterConfig, so two limiters with two stores can live in one
// process. The package holds only constants.
package middleware

# Kit boundary

Kits are the reusable surface of Blueprint: standalone Go modules under `backend/kit/`
published under their own module path and semantic tag. Everything else stays in the
cloned shell (`cmd/`, `internal/{handlers,domain,infrastructure}`, `migrations/`,
`frontend/views` and visual components).

## Layout

| Path | Module path | Tag |
|---|---|---|
| `backend/kit/<name>/` | `github.com/afa/blueprint/kit/<name>` | `<name>/vX.Y.Z` |

The root `go.work` lists the shell module and every kit module, so the workspace
resolves kits from the tree while each kit keeps its own `go.mod`.

## Eligibility gate

A package is only promoted to a kit when it satisfies all four rules:

1. **Reinvented in >= 2 forks.** A single occurrence is a shell concern; two
   independent implementations are evidence of a shared contract.
2. **Drift > 0.** It did not survive byte-identical in every repository. A package
   that is identical everywhere is cheaper to copy than to version. (The pilot
   extraction of `pkg/database` + `pkg/pix/brcode` is the deliberate exception.)
3. **Zero import of `backend/internal/**`.** Enforced by command, not by review.
4. **Explicit struct configuration, no package-level global variable.** A kit must
   be constructible from values its caller owns; global state makes two consumers
   in one process impossible.

Rules 1, 2 and 4 are recorded here and judged at promotion time. Rule 3 is mechanized by
`make lint-kit-boundary`, which both `make lint` (the pre-push hook) and `make lint-ci`
(CI) run — so the rule is enforced by the gate, not by review:

```sh
sh backend/kit/check-boundary.sh
```

The script resolves the real import graph of every `backend/kit/*/go.mod` module
with `go list` and exits non-zero listing each forbidden import. Go records a test
file's imports under `TestImports`/`XTestImports` rather than `Imports`, so all three
are rendered: a kit `_test.go` importing `backend/internal/**` fails the gate too. A
module without an `internal/` import prints `OK: N kit module(s) without internal/
imports`.

Each kit is linted on its own too: `make lint-kit` walks the same
`backend/kit/*/go.mod` set and runs golangci-lint with the backend config and
`GOWORK=off`, because `cd backend && golangci-lint run ./...` never crosses into a
separate module. Both `make lint` and `make lint-ci` call it, so a finding in a kit
fails the same gate as a finding in the shell.

The same separation applies to tests: `cd backend && go test ./...` never crosses
into a kit module either, so a kit's tests ran in no lane at all. `make test-kit`
walks the same `backend/kit/*/go.mod` set with `GOWORK=off` and runs `go test ./...
-race -count=1` in each module, printing how many modules it tested. It is part of
`make test` (the pre-push hook's aggregate) and of the CI `unit` lane, so a kit test
that fails reddens the same gate as a shell test.

## Current state

`backend/kit/middleware` is the HTTP-machinery kit (T-54): correlation ids,
per-route body ceilings and fixed-window rate limiting, all built from values the
caller owns (`Store`, `Observer`, `LimiterConfig`). The shell's `pkg/middleware`
keeps only the application policy — JWT session auth and role claims, API-key
scopes, tenant resolution, audit/access logging, CSP/CSRF rules and the per-tier
ceilings (`users.tier`, the `usage_lifetime` ledger) — and re-exports the
domain-free surface so application call sites keep one middleware import.

`backend/kit/database` and `backend/kit/pix` exist as module scaffolding: module
path, workspace entry and package documentation. The primitives themselves
(`db.go`, `redis.go`, `brcode.go`) are moved here by task T-52, which then adds the
kit requirements to the shell's `go.mod` and pins the released tags.

The architectural decision behind this boundary is recorded in
`docs/adr/ADR-001-fronteira-de-kit.md`.

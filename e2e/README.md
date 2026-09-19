# Root e2e harness (Playwright)

Single Playwright harness for the whole repo, driven from the root config
(`playwright.config.ts`). It talks to the **real stack** — Postgres, Redis,
backend and frontend behind nginx — and never mocks the API.

This harness is the e2e half of the **harness kit** (`@afa/bp-harness-kit`,
version in `.ux-review/package.json`, tag `bp-harness-kit/vX.Y.Z`). The
consumer-facing contract — every env var, entry point and the versioned
artefacts — is `docs/HARNESS-KIT.md`; the decision is
`docs/adr/ADR-002-kit-de-harnesses.md`. The helper surface below is the pinned
contract: `node .ux-review/tools/check-kit.mjs` fails when an export disappears.

## Running it

Infra is orchestrated outside the harness (the config deliberately has no
`webServer` block: booting Docker inside a test run hides stack failures behind
Playwright timeouts).

```bash
docker compose up -d --wait      # provision the stack (external to the harness)
npm install                      # root deps, including @playwright/test
npx playwright install chromium  # once per machine
npm run test:e2e                 # = playwright test
```

The suite runs `workers: 1` on one shared database, retries only in CI
(`retries: 2` when `CI` is set), and keeps `trace`, `screenshot` and `video`
only for failures. Artifacts land in `e2e/test-results/` and
`e2e/playwright-report/` (both gitignored).

| Env var | Default | Meaning |
| --- | --- | --- |
| `E2E_BASE_URL` | `http://localhost` | Base URL of the stack under test |
| `E2E_PROJECT_ROOT` | `process.cwd()` | Root where the seed runs `docker compose` |
| `E2E_COMPOSE_FILE` | `docker-compose.yml` at the repo root | Compose file used by the seed helpers |
| `E2E_DB_SERVICE` / `E2E_DB_USER` / `E2E_DB_NAME` | `postgres` / `blueprint` / `blueprint` | Seed SQL target |
| `E2E_REDIS_SERVICE` | `redis` | Service whose `rl:*` counters are reset |

## Layout

| Path | Role |
| --- | --- |
| `playwright.config.ts` | Root config: testDir `e2e/`, workers 1, chromium only, failure artifacts, no `webServer` |
| `e2e/global-setup.ts` | Waits for `/healthz`, resets rate limits, reprovisions the canonical state |
| `e2e/helpers/api.ts` | Registration, login, unique emails, cookie transplant, stack readiness |
| `e2e/helpers/seed.ts` | SQL seeding through `docker compose exec` and Redis rate-limit reset |
| `e2e/smoke.spec.ts` | Health, SPA shell, authenticated browser context |
| `e2e/auth.spec.ts` | Registration/login, session cookies, rate-limit window |

Every feature adds its specs under `e2e/`; the root config picks them up without
further wiring.

## Auth helpers

The API is the only writer of the HttpOnly auth cookies, so specs authenticate
through it and transplant the resulting cookies into a browser context:

```ts
import { E2E_PASSWORD, newAuthenticatedContext, registerUser, uniqueEmail } from './helpers/api'

const credentials = { email: uniqueEmail('store.checkout'), password: E2E_PASSWORD }
await registerUser(request, credentials)

const context = await newAuthenticatedContext(browser, request, credentials, baseURL)
const page = await context.newPage()          // already authenticated
```

- `uniqueEmail(prefix)` mints a fresh address per execution — registration is
  not idempotent, so a fixed email would break the second run of the day.
- `newAuthenticatedContext` logs in through `/api/v1/auth/login` and passes the
  API context `storageState` to `browser.newContext`, so the browser carries the
  same `access_token` / `refresh_token` cookies.
- `page.request` / `context.request` share the browser context cookies: use them
  for API-level authenticated assertions, and locators for UI assertions.
- Canonical fixtures (see `CANONICAL_USERS`) are provisioned by the global setup
  and use the same `E2E_PASSWORD`: `admin`, `operator` and `user` roles.

## Seeding and rate limits

`globalSetup` makes a clean run reproducible on a warm stack:

1. waits for `/healthz`;
2. `resetRateLimits()` — deletes every `rl:*` counter in Redis (`rl:ip:*` and
   `rl:email:*`), so auth scenarios start with a full window;
3. `provisionCanonicalState()` — disables `email_verification_required`,
   (re)creates the canonical users through the API, then applies what the API
   does not express via SQL: roles, `email_verified` and a canonical catalog
   entry (`CANONICAL_PRODUCT`).

`runSql(sql)` is the escape hatch for the same reason: use it when the state you
need has no HTTP endpoint. Specs that depend on the auth rate limit call
`resetRateLimits()` in `beforeAll`/`afterAll` so a rerun does not inherit an
exhausted window.

The per-IP API limit (`RATE_LIMIT_API`, default 60/min) applies to the whole
suite from a single IP: a long run can trip it even with per-email counters
clean. Raise it on the e2e stack (backend env) before growing the suite much
beyond a few dozen requests per minute.

## `data-testid` convention (FEAT-124)

Locators must survive refactors, so components and every test layer agree on one
attribute: `data-testid`.

- Attribute: always `data-testid` (Playwright's default test id attribute — read
  it with `getByTestId()` / `[data-testid="..."]`, never via CSS classes, DOM
  position or translated text).
- Format: `<feature>-<element>[-<qualifier>]`, lowercase kebab-case, ASCII,
  stable across locales, no indices and no implementation words
  (`store-checkout-confirm`, `user-profile-email`, `admin-banner-preview`).
- One test id per interactive element; if a test needs a value, assert on the
  element's accessible text, not on a second test id.
- Unit tests (`frontend/src/**/__tests__`) and e2e specs use the same literal
  string, so a renamed id fails both layers at once.
- Existing examples to follow and extend: `stripe-payment-element`,
  `retry-stripe-btn`, `confirm-stripe-btn` (`frontend/src/views/Store/Checkout.vue`
  + `frontend/src/views/Store/__tests__/Checkout.test.ts`).

Adding the attribute to a component is the component owner's change; specs in
this harness may only rely on ids that already exist in the rendered DOM.

## Known gaps

- Infra is never booted by the harness (the config has no `webServer`):
  `docker compose up -d --wait` (or `make up`) is a prerequisite, so a missing
  stack surfaces as a Playwright timeout instead of a setup failure.

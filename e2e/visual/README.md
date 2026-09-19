# Visual regression suite (FEAT-111 / FEAT-112)

Full-page snapshots of the public screens, with **versioned baselines**, an
**explicit tolerance** and a **determinism check** that hashes the screenshots of
two consecutive runs byte by byte.

It has its own Playwright config — the root harness (`playwright.config.ts`)
keeps the behavioural specs and its default snapshot template, which would mint
a second, divergent baseline directory if it also ran these captures. So the
spec is named `*.e2e.ts`, which is outside the default `*.spec.ts` / `*.test.ts`
match, and this config is the only way to run it.

## Running it

The stack stays external, exactly like the root harness (no `webServer` block —
booting Docker inside a test run hides stack failures behind Playwright
timeouts):

```bash
docker compose up -d --wait                              # prerequisite
npx playwright install chromium                          # once per machine
npx playwright test --config e2e/visual/playwright.config.ts
```

`--list` prints the collected tests without touching the stack.

| Env var | Default | Meaning |
| --- | --- | --- |
| `E2E_BASE_URL` | `http://localhost` | Base URL of the stack under test |
| `E2E_VISUAL_RUN_DIR` | `e2e/visual/run-output/latest` | Directory the raw capture of each screen is written to |

## What is captured

Public screens only — no session, no feature flag, no seeded row, the three
conditions that keep a baseline reproducible on a freshly provisioned stack:

| Screen | Route |
| --- | --- |
| `landing` | `/` |
| `login` | `/login` |
| `register` | `/register` |
| `forgot-password` | `/forgot-password` |

Before each capture the spec waits for `networkidle`, the `#app` shell, and
`document.fonts.ready` — an unstyled fallback font measured mid-load would
freeze the wrong bitmap into the baseline. It then injects a stylesheet that
kills animations/transitions and parks the pointer at `(0, 0)`, so no hover
state is captured.

Each screen is captured twice per test: once with `page.screenshot()` into
`E2E_VISUAL_RUN_DIR` (the raw bytes the determinism check hashes) and once by
`expect(page).toHaveScreenshot()`, which compares against the baseline with
`maxDiffPixelRatio: 0.002` (0.2% of the full-page pixels). The tolerance is
declared once as `MAX_DIFF_PIXEL_RATIO` in `visual.e2e.ts`.

Feature-flag sensitivity: the routes above do not need a flag, but `/` renders
its waitlist form only while `waitlist_enabled` is on. Toggling that flag (or
any flag that changes the shared header/footer) invalidates the `landing`
baseline — re-run with `--update-snapshots` and review the diff.

## Precondition: the API must not be rate-limited

A `429` from `GET /api/v1/features` flips the app's fail-open path (flags stay
unknown, so the waitlist renders) and changes the page. The suite asserts that
response is `200` and fails with that reason instead of a pixel diff. On the
shared dev stack the per-IP limit (`RATE_LIMIT_API`, 60/min) is shared by every
harness run, so reset the counters first — the same thing the root harness's
`globalSetup` does:

```bash
docker compose exec redis sh -c "redis-cli --scan --pattern 'rl:*' | xargs -r redis-cli DEL"
```

## Proving the tolerance actually fails

```bash
E2E_VISUAL_MUTATE=1 npx playwright test --config e2e/visual/playwright.config.ts
```

The lever injects a style perturbation (recolours every pixel without changing
the page size) before capture. All four snapshots must fail with a diff ratio
far above `0.002` — observed `0.07` to `0.21`. Unset the variable to get the
clean captures back; nothing on disk is modified by the lever.

## Baselines

Baselines live in `e2e/visual/baselines/visual.e2e.ts/<screen>-<platform>.png`
and **are committed**. They are partitioned by platform because text
rasterisation differs per OS — a `darwin` baseline says nothing about Linux.

Regenerate after an intentional visual change:

```bash
npx playwright test --config e2e/visual/playwright.config.ts --update-snapshots
```

Review the resulting PNG diff before committing: `--update-snapshots` accepts
whatever is on screen, including an unintended regression.

## Determinism check (FEAT-112)

```bash
node e2e/visual/check-determinism.mjs                # runs the suite twice, then compares
node e2e/visual/check-determinism.mjs <dirA> <dirB>  # compares two existing capture dirs
```

The first form runs the suite into `run-output/run1` and `run-output/run2` and
prints one `sha256` per file for each run. Identical hashes prove the baseline
is reproducible; any divergence is listed per file and the process exits `1`.
`retries: 0` on purpose: retries would hide the flakiness this check exists to
measure.

Anything outside `baselines/` is throwaway: `run-output/`, `test-results/` and
`playwright-report/` are gitignored.

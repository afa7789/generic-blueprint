# .ux-review — screen catalogue, capture, audit and consolidated report

Machine-readable QA for the frontend: one catalogue drives a deterministic
capture matrix, an automated WCAG audit and a single report that agents and CI
lanes can consume.

This directory is the pipeline half of the **harness kit**
(`@afa/bp-harness-kit`, version in `package.json`, tag
`bp-harness-kit/vX.Y.Z`). The consumer-facing contract — every env var, entry
point and the versioned artefacts — is `docs/HARNESS-KIT.md`; the decision is
`docs/adr/ADR-002-kit-de-harnesses.md`. Nothing in `tools/` encodes this
repository's layout: paths come from `UX_*` env vars (see `tools/config.mjs`),
defaulting to the blueprint tree.

```bash
make up            # the stack the pipeline points at (or any app on UX_BASE_URL)
make ux-review     # catalogue → capture → audit → report    (fails on budget)
make ux-review UX_ARGS="--screen store-index --repeat 2"     # subset + reproducibility
make ux-review-test
node .ux-review/tools/check-kit.mjs   # verify the kit contract by command
```

| Path | Role |
| --- | --- |
| `screens.yaml` | **Single source of truth**: screen, route, component, role, implemented states, data endpoints |
| `budget.yaml` | Versioned quality budget: WCAG norms + frozen finding ceilings + pipeline floors |
| `fixtures/*.json` | Deterministic API answers per endpoint, with `states` and role `variants` |
| `package.json` | The kit manifest: version, entry points (`exports`), Node-only runtime |
| `tools/run.mjs` | Pipeline entry point (`--list`, `--screen`, `--state`, `--viewport`, `--repeat`) |
| `tools/config.mjs` | Resolves every project path from `UX_*` env vars (defaults reproduce this tree) |
| `tools/check-kit.mjs` | Verifies the kit contract: version, artefacts, pinned exports, env, runtime |
| `tools/catalogue.mjs` | Catalogue + router reader and the validator that fails before a browser opens |
| `tools/mocks.mjs` | Fixture layer, state selector, uncovered-endpoint and external-request reporting |
| `tools/render.mjs` | Determinism setup (clock, locale, TZ, motion, fonts) and the render gate |
| `tools/audit.mjs` | In-page WCAG audit: contrast, target size, overflow/clipping, a11y subset |
| `tools/report.mjs` | Report + inventory writer and the budget gate |
| `out/` | Generated: `report.json`, `INVENTORY.md`, `shots/`, `determinism/` (gitignored) |

## Contract

- **The catalogue is the matrix.** Nothing in `tools/` hard-codes a route, a
  screen or an endpoint: adding, removing or editing a `screens.yaml` entry
  changes what is captured without touching code.
- **Invalid catalogues fail early.** Before a browser opens, the run proves that
  every route exists in `frontend/src/router/index.ts`, that the component file
  exists, that the screen's role can satisfy the route meta (auth, role, feature
  flag) and that every declared non-default state has a fixture variant. Any
  violation prints the list and exits `2`.
- **An empty shell never becomes a PNG.** The render gate checks the landed URL,
  the presence of a non-empty `<main>`, the absence of an unmatched-route warning
  and of page errors. Failing screens are reported as findings, not saved.
- **The screenshot and the audit describe the same page.** Both run on the same
  page object, right after the gate, with no second navigation.
- **Every finding carries** rule, WCAG norm, severity, selector and the measured
  value (contrast ratio, target size, overflow pixels, clipped text width).
- **Endpoints without a fixture are reported**, never silenced: they appear under
  `mocks.uncovered` and under "Known gaps" in `INVENTORY.md`.
- **Determinism**: clock frozen at `2026-01-01T00:00:00Z` (`page.clock.setFixedTime`),
  `locale=en-US`, `timezone=UTC`, `prefers-reduced-motion`, `color-scheme: light`,
  `deviceScaleFactor=1`, service workers blocked, animations/transitions disabled,
  stable Chromium rasterization flags, and every non-origin request aborted and
  reported. `--repeat N` re-captures and compares PNG bytes; a mismatch is a
  budget failure.
- **Budget violations fail the run** (exit `1`), so the same command is a gate.

## Fixtures

An entry is `{ match: "METHOD /path", body, states?, variants? }` — `:param`
matches one segment, `*` the rest. `states.{loading,empty,error}` override the
body for those render states; `variants.<role>` selects a session (used by
`GET /api/v1/auth/me`). `loading` needs no fixture: the mock layer leaves the
screen's own data endpoints pending so the loading state is observable, while the
app shell keeps loading normally.

The baseline enables every feature flag (`fixtures/site.json`) and returns no
brand-kit colour overrides, so the review measures the token palette in
`frontend/src/styles`, not the state of someone's database.

## Reading the report

```jsonc
{
  "catalogue": { "screens": 38, "captures": 146, "viewports": ["desktop", "mobile"] },
  "totals": {
    "findings": 1144, "unique_findings": 396,
    "by_severity_unique": { "serious": 177, "moderate": 209, "minor": 10 },
    "by_category_unique": { "contrast": 118, "target": 149, "a11y": 128, "overflow": 1 }
  },
  "screens": [ { "id": "store-index", "captures": [ { "state": "empty", "png": "…", "sha256": "…", "gate": {}, "audit": {} } ] } ],
  "findings": [ { "rule": "contrast", "norm": "WCAG 2.1 AA 1.4.3", "severity": "serious", "selector": "…", "measured": {}, "screen": "…" } ],
  "unique_findings": [ { "rule": "target-size", "selector": "…", "occurrences": 146, "screens": ["…"] } ],
  "mocks": { "endpoints": [], "uncovered": [], "external_blocked": [] },
  "determinism": { "checks": [ { "identical": true } ] },
  "gaps": [],
  "budget": { "status": "pass", "checks": [] }
}
```

`findings` carries one row per capture; `unique_findings` collapses the rows a shared
shell repeats on every screen (rule + selector + state + viewport) and is what the
severity budget reads, so a regression moves the number by one instead of by the
number of screens that render the same nav.

`INVENTORY.md` is generated from the same document and lists the screens, their
states, the evidence per screen and a "Known gaps" section (gate failures,
endpoints without a fixture, screens that declare only the `default` state).

## Known limitations

- Findings describe the mocked baseline: an endpoint served by a fixture is not
  the real backend. Use `make ux-review UX_BASE_URL=…` for a real environment —
  the mock layer still answers `/api/**`.
- Contrast is measured against the nearest opaque background; translucent
  backgrounds are approximated over white and text on background images is
  reported as a caveat, not as a ratio.
- Target size (`2.5.8`) exempts inline links inside a sentence; the audit applies
  that exemption and nothing more.
- `--repeat` doubles the runtime; keep it to the screens under review.

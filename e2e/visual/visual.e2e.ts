import path from 'node:path'
import { fileURLToPath } from 'node:url'

import { expect, test } from '@playwright/test'

/**
 * Declared tolerance (FEAT-111): up to 0.2% of the full-page pixels may
 * differ before the snapshot fails. The suite proves its captures are
 * byte-identical run to run (`check-determinism.mjs`), so this budget only
 * absorbs rasteriser noise — a real layout change blows straight past it.
 */
const MAX_DIFF_PIXEL_RATIO = 0.002

/**
 * Public screens: no session, no feature flag, no seeded row — the three
 * conditions that keep a baseline reproducible on a freshly provisioned stack.
 * `ready` is the heading that only exists once the route actually rendered:
 * the `#app` mount container is ambiguous (App.vue's root carries the same id).
 */
const PUBLIC_SCREENS = [
  { name: 'landing', route: '/', ready: { level: 1 as const, name: /Starter Kit/ } },
  { name: 'login', route: '/login', ready: { level: 2 as const, name: 'Sign in' } },
  { name: 'register', route: '/register', ready: { level: 2 as const, name: 'Create account' } },
  { name: 'forgot-password', route: '/forgot-password', ready: { level: 2 as const, name: 'Reset password' } },
] as const

/**
 * Where the raw capture of each run lands. `check-determinism.mjs` points two
 * consecutive runs at two different directories and hashes them byte by byte.
 */
const RUN_DIR = path.resolve(
  process.env.E2E_VISUAL_RUN_DIR ?? fileURLToPath(new URL('./run-output/latest', import.meta.url)),
)

/**
 * Animations and transitions never settle on their own — two captures of the
 * same screen would differ purely by timing. Injected for the raw capture;
 * `animations: 'disabled'` covers the assertion's own capture.
 */
const FREEZE_CSS =
  '*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}'

test.describe('public screens — fullPage snapshots', () => {
  for (const screen of PUBLIC_SCREENS) {
    test(`${screen.name} matches its baseline`, async ({ page }) => {
      // The flags response decides the whole page (fail-open renders the
      // waitlist form), so a rate-limited stack is asserted here instead of
      // surfacing later as a mystery pixel diff.
      const flags = page.waitForResponse((response) => response.url().includes('/api/v1/features'), {
        timeout: 15_000,
      })
      await page.goto(screen.route, { waitUntil: 'networkidle' })
      expect(
        (await flags).status(),
        'GET /api/v1/features must answer 200 — on 429 the app fails open and renders a different layout',
      ).toBe(200)
      await expect(page.getByRole('heading', { level: screen.ready.level, name: screen.ready.name })).toBeVisible()
      // Fonts must be loaded before capture: an unstyled fallback measured
      // during load would freeze the wrong bitmap into the baseline.
      await page.evaluate(async () => {
        await document.fonts.ready
      })
      await page.addStyleTag({ content: FREEZE_CSS })
      // Park the pointer away from the page so no hover state is captured.
      await page.mouse.move(0, 0)

      // Mutation-proof lever (see README): `E2E_VISUAL_MUTATE=1` perturbs the
      // public styling so the run must fail above the declared tolerance.
      // Recolours every pixel without changing the page size, so the failure is
      // a diff ratio rather than a dimension mismatch.
      if (process.env.E2E_VISUAL_MUTATE) {
        await page.addStyleTag({ content: 'body{filter:invert(1) hue-rotate(90deg)!important}' })
      }

      await page.screenshot({
        path: path.join(RUN_DIR, `${screen.name}.png`),
        fullPage: true,
        animations: 'disabled',
        caret: 'hide',
      })

      await expect(page).toHaveScreenshot(`${screen.name}.png`, {
        fullPage: true,
        animations: 'disabled',
        caret: 'hide',
        maxDiffPixelRatio: MAX_DIFF_PIXEL_RATIO,
      })
    })
  }
})

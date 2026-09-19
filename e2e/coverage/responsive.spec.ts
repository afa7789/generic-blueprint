import { expect, test } from '@playwright/test'

import { resetRateLimits } from '../helpers/seed'
import {
  MIN_TOUCH_TARGET_PX,
  MOBILE_VIEWPORT,
  expectNoHorizontalOverflow,
  expectTouchTargetsAtLeast,
  measureBreakpoint,
  measureOverflow,
  measureTouchTargets,
} from './support'

/**
 * FEAT-122 — mobile viewport: measured horizontal overflow, measured touch
 * targets and the 768px breakpoint the landing page declares.
 *
 * Thresholds are visible on purpose: `scrollWidth <= clientWidth + 1px` (the
 * 1px absorbs sub-pixel rounding) and `MIN_TOUCH_TARGET_PX` from support.ts.
 */
const PUBLIC_ROUTES = ['/', '/login', '/register']

test.describe('mobile viewport', () => {
  test.use({ viewport: MOBILE_VIEWPORT, isMobile: true, hasTouch: true })

  // Every page load spends the stack's shared per-IP API window; the run is
  // serialized on the stack lock, so zeroing it per test is safe.
  test.beforeEach(async () => {
    await resetRateLimits()
  })

  for (const route of PUBLIC_ROUTES) {
    test(`${route} does not scroll horizontally`, async ({ page }) => {
      await page.goto(route)
      expectNoHorizontalOverflow(await measureOverflow(page), `${route} @ ${MOBILE_VIEWPORT.width}px`)
    })

    test(`${route} keeps every control at the touch target floor`, async ({ page }) => {
      await page.goto(route)
      const targets = await measureTouchTargets(page)
      expectTouchTargetsAtLeast(targets, MIN_TOUCH_TARGET_PX, `${route} @ ${MOBILE_VIEWPORT.width}px`)
    })
  }
})

test.describe('breakpoints', () => {
  test.beforeEach(async () => {
    await resetRateLimits()
  })

  test('the 768px breakpoint collapses the landing grids and scales the hero', async ({ page }) => {
    await page.goto('/')

    await page.setViewportSize({ width: 1280, height: 900 })
    const wide = await measureBreakpoint(page)

    await page.setViewportSize(MOBILE_VIEWPORT)
    const narrow = await measureBreakpoint(page)

    expect(wide.featureGridColumns, 'desktop must lay the feature cards out in a grid').toBeGreaterThan(1)
    expect(narrow.featureGridColumns, 'below 768px the same grid must collapse to one column').toBe(1)
    expect(narrow.heroHeadingFontSize).toBeLessThan(wide.heroHeadingFontSize)
  })
})

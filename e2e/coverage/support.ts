import { expect, type Page } from '@playwright/test'

/**
 * Shared geometry for the coverage suites: mobile overflow and touch targets.
 *
 * Thresholds are the repo's own contract, not a taste call: `frontend/src/styles/DESIGN.md`
 * §7 requires an effective touch target of at least 24×24 px, which is also
 * WCAG 2.5.8 (AA) Target Size Minimum.
 */
export const MIN_TOUCH_TARGET_PX = 24

/** iPhone SE class viewport: the narrowest width the app claims to support. */
export const MOBILE_VIEWPORT = { width: 375, height: 667 }

/**
 * Actionable controls measured on the mobile viewport. Text links are out of
 * scope on purpose: WCAG 2.5.8 exempts targets inside a sentence or block of
 * text, and the top-nav/`in-prose` links are exactly that.
 */
export const CONTROL_SELECTOR = 'button, [role="button"], input[type="submit"], a.btn'

export interface TouchTarget {
  label: string
  width: number
  height: number
}

export interface OverflowReport {
  scrollWidth: number
  clientWidth: number
  /** Fixed-position layers are excluded: they cannot create page scroll. */
  offenders: string[]
}

export interface BreakpointReport {
  viewportWidth: number
  featureGridColumns: number
  heroHeadingFontSize: number
}

/** Measures the document's horizontal overflow and names the widest offenders. */
export async function measureOverflow(page: Page): Promise<OverflowReport> {
  return page.evaluate(() => {
    const label = (element: Element): string => {
      const className = typeof element.className === 'string' ? element.className.trim().split(/\s+/).join('.') : ''
      return `${element.tagName.toLowerCase()}${element.id ? `#${element.id}` : ''}${className ? `.${className}` : ''}`
    }
    const root = document.documentElement
    const offenders: string[] = []
    for (const element of Array.from(document.body.querySelectorAll('*'))) {
      if (getComputedStyle(element).position === 'fixed') continue
      const rect = element.getBoundingClientRect()
      if (rect.width === 0 || rect.height === 0) continue
      if (rect.right > root.clientWidth + 1 || rect.left < -1) offenders.push(label(element))
    }
    return { scrollWidth: root.scrollWidth, clientWidth: root.clientWidth, offenders: offenders.slice(0, 8) }
  })
}

/** Measures every visible control matched by `selector`. */
export async function measureTouchTargets(page: Page, selector = CONTROL_SELECTOR): Promise<TouchTarget[]> {
  return page.evaluate((controlSelector) => {
    const targets: { label: string; width: number; height: number }[] = []
    for (const element of Array.from(document.querySelectorAll(controlSelector))) {
      const style = getComputedStyle(element)
      if (style.visibility === 'hidden' || style.display === 'none') continue
      const rect = element.getBoundingClientRect()
      if (rect.width === 0 && rect.height === 0) continue
      const label = (element.getAttribute('aria-label') ?? element.textContent ?? element.tagName)
        .trim()
        .slice(0, 60)
      targets.push({ label, width: Math.round(rect.width * 100) / 100, height: Math.round(rect.height * 100) / 100 })
    }
    return targets
  }, selector)
}

/** Number of computed grid tracks of `selector`, read from `grid-template-columns`. */
export async function measureGridColumns(page: Page, selector: string): Promise<number> {
  const tracks = await page.locator(selector).first().evaluate((element) => {
    const value = getComputedStyle(element).gridTemplateColumns
    return value === 'none' ? '' : value
  })
  return tracks.split(/\s+/).filter(Boolean).length
}

/** Reads the responsive state the 768px breakpoint is supposed to change. */
export async function measureBreakpoint(page: Page): Promise<BreakpointReport> {
  return {
    viewportWidth: page.viewportSize()?.width ?? 0,
    featureGridColumns: await measureGridColumns(page, '.features'),
    heroHeadingFontSize: await page
      .locator('.hero h1')
      .evaluate((element) => Number.parseFloat(getComputedStyle(element).fontSize)),
  }
}

export function expectNoHorizontalOverflow(overflow: OverflowReport, context: string): void {
  expect(
    overflow.scrollWidth,
    `${context}: document scrolls horizontally (scrollWidth ${overflow.scrollWidth} > clientWidth ${overflow.clientWidth}); offenders: ${overflow.offenders.join(', ') || 'none found'}`,
  ).toBeLessThanOrEqual(overflow.clientWidth + 1)
}

export function expectTouchTargetsAtLeast(targets: TouchTarget[], minPx: number, context: string): void {
  const tooSmall = targets.filter((target) => target.width < minPx || target.height < minPx)
  expect(
    tooSmall,
    `${context}: controls below ${minPx}×${minPx}px: ${tooSmall.map((t) => `"${t.label}" ${t.width}×${t.height}`).join(', ')}`,
  ).toEqual([])
  expect(targets.length, `${context}: no controls matched, the assertion would be vacuous`).toBeGreaterThan(0)
}

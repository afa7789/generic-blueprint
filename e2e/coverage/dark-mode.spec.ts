import { expect, test, type Page } from '@playwright/test'

import { resetRateLimits } from '../helpers/seed'

/**
 * FEAT-122 — dark mode: OS default, explicit opt-in on <html>, persistence.
 *
 * The repo's mechanism is `data-theme="light|dark"` on <html> with the key
 * `theme-mode` in localStorage (`useAccessibility.ts` + the anti-FOUC script in
 * `index.html`). `system` is the absence of the attribute, and tokens.css keeps
 * the `[data-theme='dark']` block identical to the
 * `@media (prefers-color-scheme: dark)` block, so the two must resolve to the
 * same surface colour.
 */
type ThemeMarker = 'light' | 'dark' | null

/** Reads the opt-in marker from `<html>`: the `data-theme` attribute or a `dark`/`light` class. */
async function themeMarker(page: Page): Promise<ThemeMarker> {
  return page.evaluate(() => {
    const root = document.documentElement
    const attribute = root.getAttribute('data-theme')
    if (attribute === 'light' || attribute === 'dark') return attribute
    const className = typeof root.className === 'string' ? root.className : ''
    if (/(^|\s)dark(\s|$)/.test(className)) return 'dark'
    if (/(^|\s)light(\s|$)/.test(className)) return 'light'
    return null
  })
}

async function rootSurface(page: Page): Promise<string> {
  return page.evaluate(() => getComputedStyle(document.documentElement).backgroundColor)
}

async function colorScheme(page: Page): Promise<string> {
  return page.evaluate(() => getComputedStyle(document.documentElement).colorScheme)
}

/** Opens the app's appearance controls and selects a theme. */
async function chooseTheme(page: Page, title: 'Light' | 'Dark' | 'System'): Promise<void> {
  const drawerOpener = page.getByTestId('a11y-drawer-opener')
  if ((await drawerOpener.count()) > 0) await drawerOpener.click()
  else await page.locator('.a11y-toggle').click()
  await page.locator(`button[title="${title}"]`).click()
}

test.describe('dark mode', () => {
  // Page loads spend the stack's shared per-IP API window; nothing else runs
  // inside it because the whole suite is serialized on the stack lock.
  test.beforeEach(async () => {
    await resetRateLimits()
  })

  test('with no stored preference the theme follows the OS', async ({ browser, baseURL }) => {
    const darkContext = await browser.newContext({ baseURL, colorScheme: 'dark' })
    const lightContext = await browser.newContext({ baseURL, colorScheme: 'light' })
    try {
      const darkPage = await darkContext.newPage()
      await darkPage.goto('/')
      expect(await themeMarker(darkPage), 'the OS default must not opt in explicitly').toBeNull()
      expect(await colorScheme(darkPage)).toBe('dark')

      const lightPage = await lightContext.newPage()
      await lightPage.goto('/')
      expect(await themeMarker(lightPage)).toBeNull()
      // `:root` declares `color-scheme: light dark`; only the dark blocks
      // narrow it to `dark`, so that exact value is the reliable marker.
      expect(await colorScheme(lightPage)).not.toBe('dark')
      expect(await colorScheme(darkPage)).toBe('dark')

      const lightSurface = await rootSurface(lightPage)
      const darkSurface = await rootSurface(darkPage)
      expect(darkSurface, 'the dark tokens must differ from the light ones').not.toBe(lightSurface)

      // With no stored preference the page must follow the OS live.
      await lightPage.emulateMedia({ colorScheme: 'dark' })
      expect(await rootSurface(lightPage)).toBe(darkSurface)
    } finally {
      await darkContext.close()
      await lightContext.close()
    }
  })

  test('choosing dark marks the html element and resolves to the dark tokens', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'light' })
    await page.goto('/')
    const lightSurface = await rootSurface(page)

    await chooseTheme(page, 'Dark')

    expect(await themeMarker(page), 'dark must be opted in on the html element').toBe('dark')
    expect(await colorScheme(page)).toBe('dark')
    const darkSurface = await rootSurface(page)
    expect(darkSurface).not.toBe(lightSurface)

    // tokens.css keeps `[data-theme='dark']` identical to the OS-dark block, so
    // the explicit theme must land on exactly the same surface colour.
    await page.emulateMedia({ colorScheme: 'dark' })
    expect(await rootSurface(page)).toBe(darkSurface)
  })

  test('an explicit light choice overrides an OS dark preference', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'dark' })
    await page.goto('/')
    const osDarkSurface = await rootSurface(page)
    expect(await colorScheme(page)).toBe('dark')

    await chooseTheme(page, 'Light')

    expect(await themeMarker(page)).toBe('light')
    expect(await colorScheme(page), 'the explicit light block excludes the OS dark one').not.toBe('dark')
    const lightSurface = await rootSurface(page)
    expect(lightSurface).not.toBe(osDarkSurface)

    // The OS preference must not win back the tokens while light is chosen.
    await page.emulateMedia({ colorScheme: 'dark' })
    expect(await rootSurface(page)).toBe(lightSurface)
  })

  test('the choice is persisted and survives a reload in a fresh page', async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, colorScheme: 'light' })
    try {
      const page = await context.newPage()
      await page.goto('/')
      await chooseTheme(page, 'Dark')
      expect(await page.evaluate(() => localStorage.getItem('theme-mode'))).toBe('dark')
      const darkSurface = await rootSurface(page)

      await page.reload()
      expect(await themeMarker(page), 'a reload must restore the stored theme').toBe('dark')
      expect(await rootSurface(page)).toBe(darkSurface)

      // A brand-new page has to restore it without the app ever being touched,
      // while the OS still says light: the only source left is the store.
      const freshPage = await context.newPage()
      await freshPage.emulateMedia({ colorScheme: 'light' })
      await freshPage.goto('/')
      expect(await themeMarker(freshPage)).toBe('dark')
      expect(await rootSurface(freshPage)).toBe(darkSurface)
    } finally {
      await context.close()
    }
  })
})

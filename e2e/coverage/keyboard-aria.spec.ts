import { expect, test, type BrowserContextOptions, type Page } from '@playwright/test'

import { E2E_PASSWORD, login } from '../helpers/api'
import { CANONICAL_USERS, resetRateLimits } from '../helpers/seed'

/**
 * FEAT-123 — composite widgets answer the keyboard the way their declared ARIA
 * roles promise.
 *
 * Every locator is a role or a `data-testid` the component already renders, so
 * the spec survives refactors. A widget the app has not mounted skips with its
 * own reason instead of passing silently: `npx playwright test --list` shows
 * the whole intended surface.
 */
const ADMIN_EMAIL = CANONICAL_USERS.find((user) => user.role === 'admin')!.email

/**
 * Logs the admin in once for the whole file: one `newAuthenticatedContext` per
 * test spends the auth window once per test — and again per Playwright retry —
 * while a single transplanted storage state costs exactly one login.
 */
let adminStorageState: BrowserContextOptions['storageState']

/**
 * The showcase route (FEAT-085) is the stable surface the primitives are
 * mounted on. It is lazily imported, so the widgets only exist once the route
 * component has rendered — asserting the root removes the race that would make
 * a widget look absent.
 */
async function openShowcase(page: Page): Promise<void> {
  await page.goto('/a11y')
  await expect(page.getByTestId('a11y-showcase'), 'the /a11y showcase (FEAT-085) must be mounted').toBeVisible()
}

test.beforeAll(async ({ playwright, baseURL }) => {
  // Every page load spends the stack's per-IP API window, so this file zeroes
  // the counters it is about to use. The whole suite is serialized on the stack
  // lock, so nothing else is inside that window when they are cleared.
  await resetRateLimits()

  const api = await playwright.request.newContext({ baseURL })
  try {
    await login(api, { email: ADMIN_EMAIL, password: E2E_PASSWORD })
    adminStorageState = await api.storageState()
  } finally {
    await api.dispose()
  }
})

test.describe('composite widgets', () => {
  test.beforeEach(async () => {
    await resetRateLimits()
  })

  test('the landing disclosure headers toggle on Enter and Space', async ({ page }) => {
    await page.goto('/')

    const header = page.locator('.category-block button[aria-expanded]').first()
    await expect(header).toBeVisible()
    const block = page.locator('.category-block').first()
    const list = block.locator('ul.feature-items')
    const initiallyExpanded = (await header.getAttribute('aria-expanded')) === 'true'
    expect(await list.count(), 'the region follows aria-expanded from the start').toBe(initiallyExpanded ? 1 : 0)

    await header.focus()
    await expect(header).toBeFocused()

    await page.keyboard.press('Enter')
    await expect(header).toHaveAttribute('aria-expanded', initiallyExpanded ? 'false' : 'true')
    await expect(list).toHaveCount(initiallyExpanded ? 0 : 1)

    await page.keyboard.press('Space')
    await expect(header).toHaveAttribute('aria-expanded', initiallyExpanded ? 'true' : 'false')
    await expect(list).toHaveCount(initiallyExpanded ? 1 : 0)
  })

  test('the admin sidebar drawer opens and closes from the keyboard', async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, storageState: adminStorageState })
    try {
      const page = await context.newPage()
      // The toggle is the drawer's opener and only exists below the 768px
      // breakpoint (above it the sidebar is always visible).
      await page.setViewportSize({ width: 375, height: 667 })
      await page.goto('/admin')

      const toggle = page.getByRole('button', { name: 'Toggle sidebar' })
      await expect(toggle).toBeVisible()
      const sidebar = page.locator('aside.sidebar')
      await expect(sidebar).not.toHaveClass(/open/)

      await toggle.focus()
      await page.keyboard.press('Enter')
      await expect(sidebar).toHaveClass(/open/)

      await page.keyboard.press('Space')
      await expect(sidebar).not.toHaveClass(/open/)
    } finally {
      await context.close()
    }
  })

  test('the orders DataTable sorts from the keyboard and reports aria-sort', async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, storageState: adminStorageState })
    try {
      const page = await context.newPage()
      await page.goto('/admin/orders')

      // The admin shell is lazily imported: waiting for it keeps the skip below
      // from firing on a route that simply has not rendered yet.
      await expect(page.locator('.admin-layout')).toBeVisible()
      const table = page.locator('table.data-table__table')
      test.skip((await table.count()) === 0, 'the shared DataTable is not mounted on /admin/orders yet')

      // The sort button is the `th`'s direct child, so the header is its parent.
      const sortButton = table.locator('button.sort-button').first()
      await expect(sortButton).toBeVisible()
      const header = sortButton.locator('..')
      await expect(header).toHaveAttribute('aria-sort', 'none')

      await sortButton.focus()
      await page.keyboard.press('Enter')
      await expect(header).toHaveAttribute('aria-sort', 'ascending')

      await page.keyboard.press('Space')
      await expect(header).toHaveAttribute('aria-sort', 'descending')

      await page.keyboard.press('Enter')
      await expect(header).toHaveAttribute('aria-sort', 'none')

      await expect(page.locator('.data-table__toolbar [aria-live="polite"]')).toHaveText(/sort cleared/i)
    } finally {
      await context.close()
    }
  })

  test('the column separator resizes from the keyboard by a visible step', async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, storageState: adminStorageState })
    try {
      const page = await context.newPage()
      await page.goto('/admin/orders')

      await expect(page.locator('.admin-layout')).toBeVisible()
      const separator = page.locator('table.data-table__table [role="separator"][aria-orientation="vertical"]').first()
      test.skip((await separator.count()) === 0, 'the shared DataTable is not mounted on /admin/orders yet')

      await separator.focus()
      await expect(separator).toBeFocused()
      const start = Number(await separator.getAttribute('aria-valuenow'))
      expect(start, 'the separator must advertise its current width').toBeGreaterThan(0)

      await page.keyboard.press('ArrowRight')
      await expect(separator).toHaveAttribute('aria-valuenow', String(start + 8))

      await page.keyboard.press('Shift+ArrowRight')
      await expect(separator).toHaveAttribute('aria-valuenow', String(start + 40))
    } finally {
      await context.close()
    }
  })

  test('the drawer traps focus, locks the scroll and returns focus on Escape', async ({ page }) => {
    await openShowcase(page)
    const opener = page.getByTestId('a11y-showcase-drawer-open')
    test.skip((await opener.count()) === 0, 'the accessible drawer primitive is not mounted yet')

    await opener.focus()
    await opener.click()
    const drawer = page.getByTestId('drawer-panel')
    await expect(drawer).toHaveRole('dialog')
    await expect(drawer).toHaveAttribute('aria-modal', 'true')
    expect(
      await drawer.evaluate((element) => element.contains(document.activeElement)),
      'opening the drawer must move focus into it',
    ).toBe(true)
    expect(await page.evaluate(() => document.body.style.overflow), 'an open drawer locks the page scroll').toBe(
      'hidden',
    )

    for (let press = 1; press <= 8; press++) {
      await page.keyboard.press('Tab')
      expect(
        await drawer.evaluate((element) => element.contains(document.activeElement)),
        `Tab #${press} escaped the drawer`,
      ).toBe(true)
    }

    await page.keyboard.press('Escape')
    await expect(drawer).toBeHidden()
    expect(await page.evaluate(() => document.body.style.overflow), 'closing must restore the scroll').not.toBe(
      'hidden',
    )
    await expect(opener).toBeFocused()
  })

  test('the combobox navigates and selects with the keyboard', async ({ page }) => {
    await openShowcase(page)
    const input = page.getByTestId('combobox-input')
    test.skip((await input.count()) === 0, 'the accessible combobox primitive is not mounted yet')

    await expect(input).toHaveRole('combobox')
    await input.focus()
    await expect(input).toHaveAttribute('aria-expanded', 'true')
    expect(await input.getAttribute('aria-activedescendant'), 'nothing is active before an arrow key').toBeNull()

    await page.keyboard.press('ArrowDown')
    const activeOption = await input.getAttribute('aria-activedescendant')
    expect(activeOption, 'ArrowDown must put the first option in the active descendant slot').toBeTruthy()
    await expect(page.locator(`[id="${activeOption}"]`)).toHaveRole('option')

    await page.keyboard.press('Enter')
    await expect(input).toHaveAttribute('aria-expanded', 'false')
    await expect(page.getByTestId('a11y-showcase-combobox-value')).toHaveText('Selected: draft')

    await page.keyboard.press('Escape')
    await expect(input).toHaveAttribute('aria-expanded', 'false')
    await expect(input).toBeFocused()
  })

  test('the dropdown menu opens, moves with the arrows and closes on Escape', async ({ page }) => {
    await openShowcase(page)
    const trigger = page.getByTestId('dropdown-trigger')
    test.skip((await trigger.count()) === 0, 'the accessible dropdown primitive is not mounted yet')

    await expect(trigger).toHaveAttribute('aria-haspopup', 'menu')
    await expect(trigger).toHaveAttribute('aria-expanded', 'false')

    await trigger.focus()
    await page.keyboard.press('ArrowDown')
    await expect(trigger).toHaveAttribute('aria-expanded', 'true')

    const menu = page.getByTestId('dropdown-menu')
    await expect(menu).toHaveRole('menu')
    const items = menu.getByRole('menuitem')
    expect(await items.count()).toBeGreaterThan(1)
    await expect(items.nth(0), 'opening must focus the first enabled item').toBeFocused()

    await page.keyboard.press('ArrowDown')
    await expect(items.nth(1)).toBeFocused()
    const tabIndexes = await items.evaluateAll((elements) => elements.map((element) => element.getAttribute('tabindex')))
    expect(tabIndexes.filter((value) => value === '0'), 'roving tabindex keeps one item in the tab order').toHaveLength(1)

    await page.keyboard.press('Escape')
    await expect(menu).toBeHidden()
    await expect(trigger).toHaveAttribute('aria-expanded', 'false')
    await expect(trigger).toBeFocused()
  })

  test('the promise dialog is a modal alertdialog that Escape cancels', async ({ page }) => {
    await openShowcase(page)
    const opener = page.getByTestId('a11y-showcase-dialog-open')
    test.skip((await opener.count()) === 0, 'the accessible dialog primitive is not mounted yet')

    await opener.focus()
    await opener.click()
    const dialog = page.getByTestId('promise-dialog')
    await expect(dialog).toHaveRole('alertdialog')
    await expect(dialog).toHaveAttribute('aria-modal', 'true')
    await expect(page.getByTestId('promise-dialog-cancel'), 'the safe choice is the initial focus').toBeFocused()

    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(page.getByTestId('a11y-showcase-dialog-result')).toHaveText('Result: cancelled')
    await expect(opener).toBeFocused()
  })

  test('a tablist follows roving tabindex and arrow keys', async ({ page }) => {
    await page.goto('/')
    await expect(page.locator('.hero h1')).toBeVisible()

    const tablist = page.locator('[role="tablist"]')
    test.skip(
      (await tablist.count()) === 0,
      'recorded gap: no tablist exists anywhere in the app, so the FEAT-123 tabs contract has no widget to check',
    )

    const tabs = tablist.locator('[role="tab"]')
    expect(await tabs.count()).toBeGreaterThan(1)
    const tabIndexes = await tabs.evaluateAll((elements) => elements.map((element) => element.getAttribute('tabindex')))
    expect(tabIndexes.filter((value) => value === '0'), 'roving tabindex keeps exactly one tab in the tab order').toHaveLength(1)

    await tabs.nth(0).focus()
    await page.keyboard.press('ArrowRight')
    await expect(tabs.nth(1)).toBeFocused()
  })
})

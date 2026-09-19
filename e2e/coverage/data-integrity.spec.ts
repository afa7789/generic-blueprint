import { expect, test } from '@playwright/test'

import { E2E_PASSWORD, uniqueEmail } from '../helpers/api'
import { queryRows, resetRateLimits, runSql } from '../helpers/seed'

/**
 * FEAT-121 — the write effects a flow claims are read back from Postgres.
 *
 * An HTTP 200 only proves the handler answered; these specs prove the row the
 * flow is supposed to create, or not create, actually exists in the database.
 * Emails are minted per execution by `uniqueEmail`, so runs never share rows.
 */
test.describe('real persistence in Postgres', () => {
  interface WaitlistRow {
    email: string
    source: string | null
  }

  interface UserRow {
    email: string
    role: string
  }

  // The landing form only renders under this flag, and the flag is ambient
  // state other suites toggle: turn it on for this flow and put back whatever
  // was there before.
  let waitlistFlagWasEnabled = false

  test.beforeAll(async () => {
    const rows = await queryRows<{ enabled: boolean }>(
      `SELECT enabled FROM feature_flags WHERE key = 'waitlist_enabled'`,
    )
    waitlistFlagWasEnabled = rows[0]?.enabled ?? false
    if (!waitlistFlagWasEnabled) {
      await runSql(`UPDATE feature_flags SET enabled = true, updated_at = NOW() WHERE key = 'waitlist_enabled'`)
    }
  })

  test.afterAll(async () => {
    if (!waitlistFlagWasEnabled) {
      await runSql(`UPDATE feature_flags SET enabled = false, updated_at = NOW() WHERE key = 'waitlist_enabled'`)
    }
  })

  test.beforeEach(async () => {
    await resetRateLimits()
  })

  test('the waitlist form on the landing page writes a row SQL can read back', async ({ page }) => {
    const email = uniqueEmail('data.waitlist')
    await page.goto('/')

    const form = page.locator('form.waitlist-form')
    await expect(form, 'the landing waitlist form is gated by the waitlist_enabled flag').toBeVisible()

    await form.locator('input[type="email"]').fill(email)
    await form.getByRole('button', { name: /join waitlist/i }).click()
    await expect(form.locator('p.message')).toHaveText(/added to the waitlist/i)

    const rows = await queryRows<WaitlistRow>(`SELECT email, source FROM waitlist WHERE email = '${email}'`)
    expect(rows, 'the UI flow must leave exactly one waitlist row').toHaveLength(1)
    expect(rows[0].email).toBe(email)
  })

  test('a duplicate waitlist submission is rejected and leaves the single stored row untouched', async ({ page }) => {
    const email = uniqueEmail('data.waitlist.dupe')
    await page.goto('/')

    const form = page.locator('form.waitlist-form')
    await expect(form).toBeVisible()
    const input = form.locator('input[type="email"]')
    const submit = form.getByRole('button', { name: /join waitlist/i })

    await input.fill(email)
    await submit.click()
    await expect(form.locator('p.message')).toHaveText(/added to the waitlist/i)

    await input.fill(email)
    await submit.click()
    await expect(form.locator('p.message.error')).toBeVisible()

    const rows = await queryRows<WaitlistRow>(`SELECT email FROM waitlist WHERE email = '${email}'`)
    expect(rows, 'the uniqueness constraint must survive a replayed submission').toHaveLength(1)
  })

  test('registering through the UI stores the account row', async ({ page }) => {
    const email = uniqueEmail('data.register')
    await page.goto('/register')

    await page.locator('#name').fill('E2E UI Register')
    await page.locator('#email').fill(email)
    await page.locator('#password').fill(E2E_PASSWORD)
    await page.locator('#confirm').fill(E2E_PASSWORD)
    await page.getByRole('button', { name: /create account/i }).click()
    await page.waitForURL(/\/user\/profile/)

    const rows = await queryRows<UserRow>(`SELECT email, role FROM users WHERE email = '${email}'`)
    expect(rows, 'the registration form must persist a users row').toHaveLength(1)
    expect(rows[0].role).toBe('user')
  })
})

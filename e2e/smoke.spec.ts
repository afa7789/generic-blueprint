import { expect, test } from '@playwright/test'

import { E2E_PASSWORD, newAuthenticatedContext, registerUser, uniqueEmail } from './helpers/api'

test.describe('smoke', () => {
  test('stack answers on /healthz with a healthy database', async ({ request }) => {
    const response = await request.get('/healthz')
    expect(response.status()).toBe(200)
    expect(await response.json()).toMatchObject({ db: 'ok' })
  })

  test('frontend serves the SPA shell', async ({ page }) => {
    const response = await page.goto('/')
    expect(response?.ok(), 'GET / must be served by the frontend').toBe(true)
    await expect(page.locator('#app')).toBeVisible()
  })

  test('API login transplanted into the browser context keeps the session authenticated', async ({
    browser,
    request,
    baseURL,
  }) => {
    const credentials = { email: uniqueEmail('smoke.login'), password: E2E_PASSWORD }
    await registerUser(request, credentials)

    const context = await newAuthenticatedContext(browser, request, credentials, baseURL)
    try {
      const page = await context.newPage()
      await page.goto('/')

      const me = await page.request.get('/api/v1/auth/me')
      expect(me.status()).toBe(200)
      expect(await me.json()).toMatchObject({ email: credentials.email })
    } finally {
      await context.close()
    }
  })
})

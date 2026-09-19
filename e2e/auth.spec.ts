import { expect, test } from '@playwright/test'

import { E2E_PASSWORD, csrfHeaders, newAuthenticatedContext, registerUser, uniqueEmail } from './helpers/api'
import { resetRateLimits } from './helpers/seed'

test.describe('auth', () => {
  // Rate-limit windows survive a finished run, so auth scenarios zero the
  // counters around themselves to stay re-executable on a warm stack.
  test.beforeAll(async () => {
    await resetRateLimits()
  })

  test.afterAll(async () => {
    await resetRateLimits()
  })

  test('a user registered in this run stays authenticated in the browser', async ({ browser, request, baseURL }) => {
    const credentials = { email: uniqueEmail('auth.register'), password: E2E_PASSWORD }
    const created = await registerUser(request, credentials)
    expect(created.email).toBe(credentials.email)

    const context = await newAuthenticatedContext(browser, request, credentials, baseURL)
    try {
      const me = await context.request.get('/api/v1/auth/me')
      expect(me.status()).toBe(200)
      expect(await me.json()).toMatchObject({ email: credentials.email, role: 'user' })
    } finally {
      await context.close()
    }
  })

  test('a wrong password is rejected and hands out no session cookie', async ({ request }) => {
    const credentials = { email: uniqueEmail('auth.wrongpass'), password: E2E_PASSWORD }
    await registerUser(request, credentials)

    const response = await request.post('/api/v1/auth/login', {
      data: { email: credentials.email, password: 'definitely-not-the-password' },
      // registerUser left auth cookies in this shared context, so the CSRF
      // guard treats the login as a cookie-carrying mutation and rejects it
      // without the matching header (403) before auth is ever evaluated.
      headers: await csrfHeaders(request),
    })
    expect(response.status()).toBe(401)
    expect(response.headersArray().filter((header) => header.name.toLowerCase() === 'set-cookie')).toHaveLength(0)
  })

  test('repeated failed logins are blocked before the rate-limit window runs out', async ({ playwright, baseURL }) => {
    const email = uniqueEmail('auth.lockout')
    const credentials = { email, password: 'definitely-not-the-password' }

    // A fresh context on purpose: the shared one already carries auth cookies
    // from the tests above, which turns these logins into cookie-carrying
    // mutations the CSRF guard rejects with 403 before either guard is reached.
    const anon = await playwright.request.newContext({ baseURL })
    try {
      await resetRateLimits()

      const first = await anon.post('/api/v1/auth/login', { data: credentials })
      expect(first.status()).toBe(401)
      const limit = Number(first.headers()['x-ratelimit-limit'])
      expect(limit).toBeGreaterThan(0)

      // The account lockout (policy.MaxLoginAttempts, 5 by default) is stricter
      // than the advertised per-email window, so hammering one identity is
      // answered by the lockout. That is the contract worth pinning: a client
      // that keeps guessing gets a 429 with a Retry-After, not an endless 401.
      let last = first
      for (let attempt = 1; attempt < limit; attempt++) {
        last = await anon.post('/api/v1/auth/login', { data: credentials })
        if (last.status() === 429) break
      }

      expect(last.status()).toBe(429)
      expect(Number(last.headers()['retry-after'])).toBeGreaterThan(0)
      expect((await last.json()).retry_after).toBeGreaterThan(0)

      // The rate limiter is mounted too: its counter moved on every attempt.
      const remaining = Number(last.headers()['x-ratelimit-remaining'])
      expect(remaining).toBeLessThan(Number(first.headers()['x-ratelimit-remaining']))
    } finally {
      await anon.dispose()
    }
  })
})

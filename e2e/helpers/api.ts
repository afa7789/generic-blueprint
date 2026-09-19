import { setTimeout as delay } from 'node:timers/promises'

import type { APIRequestContext, Browser, BrowserContext } from '@playwright/test'

/** Password shared by every e2e fixture. Never used outside the test stack. */
export const E2E_PASSWORD = 'e2e-password-123'

export interface Credentials {
  email: string
  password: string
  name?: string
}

interface UserResponse {
  id: string
  email: string
  name: string | null
  role: string
}

/**
 * Emails must differ per execution: registration is not idempotent (409 on the
 * second run), so a fixed email would make the suite fail on the second day.
 */
export function uniqueEmail(prefix = 'e2e'): string {
  const stamp = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
  return `${prefix}.${stamp}@e2e.blueprint.test`
}

/**
 * Headers that let an API-level mutation through the backend's double-submit
 * CSRF guard (`backend/pkg/middleware/security.go`).
 *
 * The guard rejects a state-changing request that carries auth cookies but
 * neither an `Origin` matching the request host nor the `csrf_token` cookie
 * echoed in `X-CSRF-Token`. A browser sends `Origin` on its own; an
 * `APIRequestContext` sends neither, so the token has to be fetched first —
 * the API issues it on safe requests.
 */
export async function csrfHeaders(request: APIRequestContext): Promise<Record<string, string>> {
  let token = (await request.storageState()).cookies.find((cookie) => cookie.name === 'csrf_token')?.value
  if (!token) {
    await request.get('/healthz')
    token = (await request.storageState()).cookies.find((cookie) => cookie.name === 'csrf_token')?.value
  }
  return token ? { 'X-CSRF-Token': token } : {}
}

async function authPost<T>(request: APIRequestContext, path: string, data: unknown): Promise<T> {
  const response = await request.post(path, { data, headers: await csrfHeaders(request) })
  if (!response.ok()) {
    const detail = await response.text().catch(() => '<unreadable body>')
    throw new Error(`${path} failed: HTTP ${response.status()} ${detail.slice(0, 300)}`)
  }
  return (await response.json()) as T
}

/** Blocks until the externally orchestrated stack answers on /healthz. */
export async function waitForStack(baseURL: string, attempts = 30, intervalMs = 2_000): Promise<void> {
  let lastError = 'no attempt made'
  for (let attempt = 0; attempt < attempts; attempt++) {
    try {
      const response = await fetch(new URL('/healthz', baseURL))
      if (response.ok) return
      lastError = `HTTP ${response.status}`
    } catch (error) {
      lastError = error instanceof Error ? error.message : String(error)
    }
    await delay(intervalMs)
  }
  throw new Error(`stack did not become healthy at ${baseURL}/healthz after ${attempts} attempts: ${lastError}`)
}

export async function registerUser(request: APIRequestContext, credentials: Credentials): Promise<UserResponse> {
  const body = await authPost<{ user: UserResponse }>(request, '/api/v1/auth/register', {
    email: credentials.email,
    password: credentials.password,
    name: credentials.name ?? credentials.email,
  })
  return body.user
}

export async function login(request: APIRequestContext, credentials: Credentials): Promise<UserResponse> {
  const body = await authPost<{ user: UserResponse }>(request, '/api/v1/auth/login', {
    email: credentials.email,
    password: credentials.password,
  })
  return body.user
}

/**
 * Logs in through the API and transplants the resulting cookies into a real
 * browser context, so specs start authenticated without driving the login form
 * (the API is the only writer of the HttpOnly auth cookies).
 */
export async function newAuthenticatedContext(
  browser: Browser,
  request: APIRequestContext,
  credentials: Credentials,
  baseURL?: string,
): Promise<BrowserContext> {
  await login(request, credentials)
  const storageState = await request.storageState()
  return browser.newContext({ baseURL, storageState })
}

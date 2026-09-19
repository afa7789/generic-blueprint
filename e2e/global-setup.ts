import { request } from '@playwright/test'
import type { FullConfig } from '@playwright/test'

import { waitForStack } from './helpers/api'
import { provisionCanonicalState, resetRateLimits } from './helpers/seed'

export default async function globalSetup(config: FullConfig): Promise<void> {
  const baseURL = config.projects[0]?.use.baseURL ?? process.env.E2E_BASE_URL ?? 'http://localhost'

  await waitForStack(baseURL)
  await resetRateLimits()

  const api = await request.newContext({ baseURL })
  try {
    await provisionCanonicalState(api)
  } finally {
    await api.dispose()
  }
}

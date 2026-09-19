import { defineConfig, devices } from '@playwright/test'

// O recorder reusa a infra orquestrada fora do harness (`docker compose up -d --wait`)
// e o globalSetup da raiz (healthz + estado canônico + reset de rate limit).
// O nome do spec (`*.recorder.ts`) fica fora do testMatch padrão da raiz, então a
// suíte normal não arrasta a jornada completa.
const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost'

export default defineConfig({
  testDir: '.',
  testMatch: '**/*.recorder.ts',
  outputDir: './reports/artifacts',
  globalSetup: '../global-setup.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  // Uma jornada completa tem ~32 navegações por papel.
  timeout: 15 * 60_000,
  reporter: [['list']],
  use: {
    baseURL,
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
  projects: [{ name: 'recorder-chromium', use: { ...devices['Desktop Chrome'] } }],
})

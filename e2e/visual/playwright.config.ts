import { defineConfig, devices } from '@playwright/test'

// Dedicated config for the visual-regression suite (FEAT-111/112). It is
// deliberately separate from the root harness (`playwright.config.ts`):
// the root run must not capture these snapshots with the default snapshot
// template (that would mint a second, divergent baseline directory), so the
// spec is named `*.e2e.ts` — outside Playwright's default `*.spec.ts` /
// `*.test.ts` match — and is only reachable through this config.
//
// Infra stays external, exactly like the root harness: `docker compose up -d --wait`.
const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost'

export default defineConfig({
  testDir: './',
  testMatch: '**/*.e2e.ts',
  outputDir: './test-results',
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  // Retries would hide the flakiness this suite exists to measure.
  retries: 0,
  timeout: 60_000,
  reporter: [['list']],
  // Versioned baselines next to the suite, partitioned by platform: text
  // rasterisation differs per OS, so a baseline is only valid on its own.
  snapshotPathTemplate: '{testDir}/baselines/{testFilePath}/{arg}-{platform}{ext}',
  use: {
    baseURL,
    // The root harness keeps failure artifacts; here every capture is written
    // explicitly by the spec, so Playwright's own screenshots stay off.
    screenshot: 'off',
    video: 'off',
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
})

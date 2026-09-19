/**
 * Recorder de jornada por papel (FEAT-118): percorre as rotas do manifesto
 * contra a stack real, grava vídeo e agrega console/pageerror/HTTP≥400/telas em
 * branco em um JSON por papel.
 *
 * Rode com o config dedicado (o spec não entra no testMatch da suíte raiz):
 *   npx playwright test --config e2e/recorder/playwright.recorder.config.ts
 */
import { mkdir, writeFile } from 'node:fs/promises'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { test } from '@playwright/test'
import type { APIRequestContext, Browser, BrowserContext } from '@playwright/test'

import { E2E_PASSWORD, login } from '../helpers/api'
import { CANONICAL_USERS, resetRateLimits } from '../helpers/seed'
import { JourneyCollector } from './collector'
import { loadAllowlist, loadRegister } from './findings'
import type { Credentials } from '../helpers/api'
import type { FlagMap, Role } from './routes'
import { RECORDER_ROLES, ROUTES, expectedDestination } from './routes'

const RECORDER_DIR = dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = resolve(RECORDER_DIR, '../..')
const ALLOWLIST_PATH = join(RECORDER_DIR, 'allowlist.json')
const REGISTER_PATH = process.env.RECORDER_FALSE_POSITIVES ?? join(REPO_ROOT, 'scripts/ux/false-positives.json')
const REPORT_DIR = process.env.RECORDER_REPORT_DIR ?? join(RECORDER_DIR, 'reports')

test.describe.configure({ mode: 'serial' })

async function fetchFeatureFlags(request: APIRequestContext): Promise<FlagMap> {
  const response = await request.get('/api/v1/features')
  if (!response.ok()) return {}
  const body = (await response.json()) as Array<{ key: string; enabled: boolean }>
  const flags: FlagMap = {}
  for (const flag of body) flags[flag.key] = flag.enabled
  return flags
}

function credentialsFor(role: Role): Credentials {
  const user = CANONICAL_USERS.find((candidate) => candidate.role === role)
  if (user === undefined) throw new Error(`no canonical fixture for role "${role}"`)
  return { email: user.email, password: E2E_PASSWORD, name: user.email }
}

/** Visitante navega anônimo; os demais transplantam o cookie HttpOnly do login. */
async function recorderContext(
  browser: Browser,
  role: Role,
  request: APIRequestContext,
  baseURL: string | undefined,
  videoDir: string,
): Promise<BrowserContext> {
  const options = { baseURL, recordVideo: { dir: videoDir } }
  if (role === 'visitor') return browser.newContext(options)
  await login(request, credentialsFor(role))
  const storageState = await request.storageState()
  return browser.newContext({ ...options, storageState })
}

for (const role of RECORDER_ROLES) {
  test(`journey · ${role}`, async ({ browser, request, baseURL }) => {
    const allowlist = await loadAllowlist(ALLOWLIST_PATH)
    const register = await loadRegister(REGISTER_PATH)
    const flags = await fetchFeatureFlags(request)

    const videoDir = join(REPORT_DIR, 'video', role)
    await mkdir(videoDir, { recursive: true })
    await resetRateLimits()

    const context = await recorderContext(browser, role, request, baseURL, videoDir)
    const page = await context.newPage()
    const collector = new JourneyCollector(role, allowlist, register, flags)
    collector.attach(page)

    for (const entry of ROUTES) {
      await collector.maybeResetRateLimits()
      await collector.visit(page, entry, expectedDestination(entry, role, flags))
    }

    const video = page.video()
    const videoPath = video === null ? null : await video.path()
    await context.close()

    const report = collector.report(videoPath, baseURL ?? '')
    await mkdir(REPORT_DIR, { recursive: true })
    const reportPath = join(REPORT_DIR, `${role}.json`)
    await writeFile(reportPath, `${JSON.stringify(report, null, 2)}\n`)

    const { findings, allowlisted, suppressed, byCategory } = report.summary
    console.log(
      `[recorder] ${role} -> ${reportPath} findings=${findings} allowlisted=${allowlisted} suppressed=${suppressed} byCategory=${JSON.stringify(byCategory)}`,
    )
  })
}

// Deterministic render layer (FEAT-114).
//
// Clock, locale, timezone, motion, colour scheme and font rasterization are
// frozen before the first navigation; the PNG is written only after the render
// gate proves the page actually rendered the catalogued screen. A screen that
// renders an empty shell is reported as a failure, never saved as evidence.

import { createHash } from 'node:crypto'
import { chromium } from 'playwright'

export const FROZEN_TIME = '2026-01-01T00:00:00.000Z'
export const MIN_MAIN_TEXT = 8

/** Chromium flags that keep rasterization identical between machines. */
const LAUNCH_ARGS = [
  '--force-color-profile=srgb',
  '--disable-lcd-text',
  '--font-render-hinting=none',
  '--disable-partial-raster',
  '--disable-features=CalculateNativeWinOcclusion',
]

export function launchBrowser() {
  return chromium.launch({ args: LAUNCH_ARGS })
}

/**
 * Opens a context with every determinism input pinned, wires the mock layer and
 * returns the page plus the collectors the render gate reads.
 */
export async function openCapture(browser, { baseUrl, viewport, mocks }) {
  const context = await browser.newContext({
    viewport: { width: viewport.width, height: viewport.height },
    deviceScaleFactor: 1,
    locale: 'en-US',
    timezoneId: 'UTC',
    colorScheme: 'light',
    reducedMotion: 'reduce',
    serviceWorkers: 'block',
    extraHTTPHeaders: { 'accept-language': 'en-US,en' },
  })
  await mocks.install(context)

  const page = await context.newPage()
  const consoleErrors = []
  const consoleMessages = []
  const pageErrors = []
  page.on('console', message => {
    consoleMessages.push(message.text())
    if (message.type() === 'error') consoleErrors.push(message.text())
  })
  page.on('pageerror', error => pageErrors.push(String(error?.message ?? error)))

  await page.clock.setFixedTime(new Date(FROZEN_TIME))
  await page.addInitScript(() => {
    // Animations and transitions are frozen so two runs render the same frame.
    document.addEventListener('DOMContentLoaded', () => {
      const style = document.createElement('style')
      style.setAttribute('data-ux-review', 'freeze')
      style.textContent =
        '*, *::before, *::after { animation: none !important; transition: none !important; caret-color: transparent !important; }'
      document.head.appendChild(style)
    })
  })

  return { context, page, consoleErrors, consoleMessages, pageErrors }
}

/**
 * Navigates and waits until the render has stopped moving: router view mounted,
 * webfonts settled and (unless the state deliberately holds a request open) the
 * mocked API answered. A fixed sleep alone is not enough — two runs would
 * otherwise screenshot the same page at different moments of its data load.
 */
export async function render(page, { url, timeout = 20_000, expectPending = false }) {
  await page.goto(url, { waitUntil: 'load', timeout })
  let mounted = true
  try {
    await page.waitForSelector('main > *', { timeout: 8_000 })
  } catch {
    mounted = false
  }
  await page.evaluate(() => document.fonts.ready.then(() => true)).catch(() => {})
  if (!expectPending) {
    // `loading` keeps a fixture request pending forever: waiting for idle would
    // only burn the timeout, and that state is the deliberate exception.
    await page.waitForLoadState('networkidle', { timeout: 5_000 }).catch(() => {})
  }
  await page.waitForTimeout(200)
  return { mounted }
}

/**
 * The render gate: proves the document is the catalogued screen and is not an
 * empty shell. Returns failures (empty = the capture may be saved).
 */
export async function renderGate(page, { expectedPath, consoleMessages, consoleErrors, pageErrors }) {
  const metrics = await page.evaluate(() => {
    const main = document.querySelector('main')
    return {
      path: location.pathname,
      title: document.title,
      lang: document.documentElement.getAttribute('lang'),
      main_present: !!main,
      main_children: main ? main.querySelectorAll('*').length : 0,
      main_text_length: main ? main.innerText.trim().length : 0,
      main_text: main ? main.innerText.trim().replace(/\s+/g, ' ').slice(0, 200) : '',
      headings: document.querySelectorAll('h1, h2, h3').length,
    }
  })

  const failures = []
  const normalize = value => {
    const trimmed = value.replace(/\/+$/, '')
    return trimmed === '' ? '/' : trimmed
  }
  if (normalize(metrics.path) !== normalize(expectedPath)) {
    failures.push({
      rule: 'route-mismatch',
      message: `requested ${expectedPath} but the router landed on ${metrics.path} (guard redirect?)`,
    })
  }
  if (!metrics.main_present) failures.push({ rule: 'no-main', message: 'the document has no <main> region' })
  if (metrics.main_children === 0) {
    failures.push({ rule: 'empty-shell', message: '<main> has no mounted element (router view rendered nothing)' })
  }
  if (metrics.main_text_length < MIN_MAIN_TEXT) {
    failures.push({
      rule: 'empty-shell',
      message: `<main> renders ${metrics.main_text_length} chars of text (minimum ${MIN_MAIN_TEXT})`,
    })
  }
  const unmatched = consoleMessages.find(text => text.includes('No match found for location'))
  if (unmatched) failures.push({ rule: 'unmatched-route', message: unmatched.slice(0, 200) })
  if (pageErrors.length > 0) {
    failures.push({ rule: 'page-error', message: pageErrors.join(' | ').slice(0, 300) })
  }
  if (metrics.title.trim().length === 0) failures.push({ rule: 'no-title', message: 'document.title is empty' })

  return {
    ok: failures.length === 0,
    failures,
    metrics,
    console_errors: consoleErrors.slice(0, 10),
  }
}

/** Writes the PNG and returns its digest — the reproducibility fingerprint. */
export function screenshot(page, file) {
  return page
    .screenshot({ path: file, fullPage: true, animations: 'disabled', caret: 'hide', scale: 'css' })
    .then(buffer => ({
      bytes: buffer.length,
      sha256: createHash('sha256').update(buffer).digest('hex'),
    }))
}

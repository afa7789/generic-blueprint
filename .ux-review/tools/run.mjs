#!/usr/bin/env node
// UX review pipeline entry point: catalogue -> capture -> audit -> report.
//
//   node .ux-review/tools/run.mjs [--base-url http://localhost] [--screen id]
//                                [--state default,empty] [--viewport mobile]
//                                [--repeat 2] [--list]
//
// Exits 0 when the run satisfies .ux-review/budget.yaml, 1 when the budget is
// violated and 2 when the catalogue itself is invalid.

import { mkdirSync } from 'node:fs'
import path from 'node:path'
import process from 'node:process'
import { CatalogueError, loadProject, validateCatalogue } from './catalogue.mjs'
import { config } from './config.mjs'
import { MockLayer } from './mocks.mjs'
import { auditPage, installContrastHelpers } from './audit.mjs'
import { launchBrowser, openCapture, render, renderGate, screenshot } from './render.mjs'
import { buildReport, evaluateBudget, summarize, writeInventory, writeJson } from './report.mjs'

const args = parseArgs(process.argv.slice(2))

async function main() {
  if (args.help) {
    printHelp()
    return 0
  }

  const { catalogue, budget, fixtures, routes } = loadProject()
  const problems = validateCatalogue({ catalogue, fixtures, routes })
  if (problems.length > 0) {
    console.error('catalogue is not usable — nothing was captured:')
    for (const problem of problems) console.error(`  - ${problem}`)
    return 2
  }

  const selected = selectMatrix({ catalogue, args })
  if (args.list) {
    for (const screen of selected) {
      console.log(`${screen.id.padEnd(20)} ${screen.route.padEnd(24)} ${screen.role.padEnd(9)} ${screen.states.join(',')}`)
    }
    console.log(`\n${selected.length} screen(s) selected of ${catalogue.screens.length} catalogued`)
    return 0
  }
  if (selected.length === 0) {
    console.error('no screen matched the given filters')
    return 2
  }

  const outDir = args.out ?? config.outDir
  const shotsDir = path.join(outDir, 'shots')
  const repeatDir = path.join(outDir, 'determinism')
  mkdirSync(shotsDir, { recursive: true })
  const repeat = Math.max(1, Number(args.repeat ?? 1))
  if (repeat > 1) mkdirSync(repeatDir, { recursive: true })

  const baseUrl = args.baseUrl ?? config.baseUrl
  const norms = budget.norms ?? {}
  const viewportNames = selectedViewports(catalogue, args)
  const browser = await launchBrowser()
  const captures = []
  const mockHits = new Map()
  const mockUncovered = new Map()
  const mockBlocked = new Map()
  const determinism = { repeats: repeat, checks: [] }

  try {
    let index = 0
    for (const screen of selected) {
      for (const viewportName of viewportNames) {
        const viewport = catalogue.viewports[viewportName]
        for (const state of screen.states) {
          index += 1
          const common = { browser, baseUrl, screen, state, viewportName, viewport, fixtures, norms }
          const capture = await captureOnce({
            ...common,
            shotsDir,
            fileName: `${screen.id}.${state}.${viewportName}.png`,
          })
          captures.push(capture)
          mergeMocks(capture.mocks, screen.id, mockHits, mockUncovered, mockBlocked)
          if (repeat > 1) {
            determinism.checks.push(
              await verifyDeterminism({ ...common, repeatDir, repeat, first: capture }),
            )
          }
          const findings = capture.audit?.findings.length ?? 0
          console.log(
            `[${index}] ${`${screen.id} ${state} ${viewportName}`.padEnd(44)} ${
              capture.gate.ok ? 'ok'.padEnd(7) : 'FAILED '.padEnd(7)
            } ${capture.gate.ok ? `${findings} finding(s)` : capture.gate.failures.map(failure => failure.rule).join(',')}`,
          )
        }
      }
    }
  } finally {
    await browser.close()
  }

  const report = buildReport({
    catalogue,
    captures,
    baseUrl,
    determinism,
    mockSummary: {
      endpoints: [...mockHits.entries()].map(([match, hits]) => ({ match, hits })).sort((a, b) => a.match.localeCompare(b.match)),
      uncovered: [...mockUncovered.values()].sort((a, b) => a.path.localeCompare(b.path)),
      external_blocked: [...mockBlocked.entries()].map(([origin, hits]) => ({ origin, hits })).sort((a, b) => a.origin.localeCompare(b.origin)),
    },
  })
  report.budget = evaluateBudget(report, budget)

  const reportFile = path.join(outDir, 'report.json')
  writeJson(reportFile, report)
  const inventory = writeInventory(report, path.join(outDir, 'INVENTORY.md'))

  console.log('')
  console.log(summarize(report))
  console.log(`\nreport    : ${path.relative(config.root, reportFile)}`)
  console.log(`inventory : ${inventory}`)
  return report.budget.status === 'pass' ? 0 : 1
}

/** One capture: mock state set before navigation, gate, then audit and screenshot. */
async function captureOnce({ browser, baseUrl, screen, state, viewportName, viewport, fixtures, norms, shotsDir, fileName }) {
  const mocks = new MockLayer({
    fixtures,
    state,
    variant: screen.role,
    dataEndpoints: screen.data ?? [],
    baseUrl,
  })
  const { context, page, consoleErrors, consoleMessages, pageErrors } = await openCapture(browser, {
    baseUrl,
    viewport,
    mocks,
  })
  try {
    const url = new URL(screen.route, baseUrl).href
    await render(page, { url, expectPending: state === 'loading' })
    const gate = await renderGate(page, { expectedPath: screen.route, consoleMessages, consoleErrors, pageErrors })
    const capture = {
      screen: screen.id,
      route: screen.route,
      role: screen.role,
      state,
      viewport: viewportName,
      gate,
      mocks: mocks.summary(),
      console_errors: consoleErrors.slice(0, 10),
    }

    // An empty shell never becomes an approved PNG: the gate failure is the
    // evidence, so no screenshot and no audit are produced for it.
    if (!gate.ok) return capture

    await installContrastHelpers(page)
    capture.audit = await auditPage(page, { norms, viewportWidth: viewport.width })
    const file = path.join(shotsDir, fileName)
    const digest = await screenshot(page, file)
    capture.png = path.relative(config.root, file)
    capture.sha256 = digest.sha256
    capture.bytes = digest.bytes
    return capture
  } finally {
    await context.close()
  }
}

/** Re-captures the same screen N times and compares PNG bytes exactly. */
async function verifyDeterminism({ browser, baseUrl, screen, state, viewportName, viewport, fixtures, norms, repeatDir, repeat, first }) {
  // A capture that failed the render gate has no PNG to compare: that is a
  // render-gate finding, not a reproducibility one, so the check is skipped
  // instead of being counted twice.
  if (!first.gate?.ok) {
    return { screen: screen.id, state, viewport: viewportName, identical: null, skipped: 'capture failed the render gate', digests: [] }
  }
  const digests = [first.sha256]
  for (let run = 2; run <= repeat; run += 1) {
    const capture = await captureOnce({
      browser,
      baseUrl,
      screen,
      state,
      viewportName,
      viewport,
      fixtures,
      norms,
      shotsDir: repeatDir,
      fileName: `run${run}.${screen.id}.${state}.${viewportName}.png`,
    })
    digests.push(capture.sha256 ?? null)
  }
  return {
    screen: screen.id,
    state,
    viewport: viewportName,
    identical: digests[0] !== null && digests.every(digest => digest === digests[0]),
    digests,
  }
}

function mergeMocks(summary, screenId, hits, uncovered, blocked) {
  for (const endpoint of summary.endpoints) {
    hits.set(endpoint.match, (hits.get(endpoint.match) ?? 0) + endpoint.hits)
  }
  for (const endpoint of summary.uncovered) {
    const key = `${endpoint.method} ${endpoint.path}`
    const seen = uncovered.get(key) ?? { method: endpoint.method, path: endpoint.path, hits: 0, screens: [] }
    seen.hits += endpoint.hits
    seen.screens = [...new Set([...seen.screens, screenId])]
    uncovered.set(key, seen)
  }
  for (const origin of summary.external_blocked) {
    blocked.set(origin.origin, (blocked.get(origin.origin) ?? 0) + origin.hits)
  }
}

function selectMatrix({ catalogue, args }) {
  const screens = catalogue.screens ?? []
  const wantedStates = args.state ? String(args.state).split(',') : null
  return screens
    .filter(screen => !args.screen || String(args.screen).split(',').includes(screen.id))
    .map(screen => (wantedStates ? { ...screen, states: screen.states.filter(state => wantedStates.includes(state)) } : screen))
    .filter(screen => screen.states.length > 0)
}

function selectedViewports(catalogue, args) {
  const declared = Object.keys(catalogue.viewports ?? {})
  if (!args.viewport) return declared
  const wanted = String(args.viewport).split(',')
  const unknown = wanted.filter(name => !declared.includes(name))
  if (unknown.length > 0) throw new CatalogueError(`unknown viewport(s): ${unknown.join(', ')} (declared: ${declared.join(', ')})`)
  return wanted
}

function parseArgs(argv) {
  const parsed = {}
  const valued = new Set(['--base-url', '--screen', '--state', '--viewport', '--out', '--repeat'])
  for (let i = 0; i < argv.length; i += 1) {
    const token = argv[i]
    const [flag, inline] = token.split('=')
    if (flag === '--list') {
      parsed.list = true
      continue
    }
    if (flag === '--help' || flag === '-h') {
      parsed.help = true
      continue
    }
    if (!valued.has(flag)) throw new CatalogueError(`unknown flag ${token}`)
    const value = inline ?? argv[i + 1]
    if (value === undefined) throw new CatalogueError(`${flag} needs a value`)
    if (inline === undefined) i += 1
    const key = { '--base-url': 'baseUrl', '--screen': 'screen', '--state': 'state', '--viewport': 'viewport', '--out': 'out', '--repeat': 'repeat' }[flag]
    parsed[key] = key === 'screen' && parsed.screen ? `${parsed.screen},${value}` : value
  }
  return parsed
}

function printHelp() {
  console.log(`ux-review — catalogue-driven capture + audit pipeline

usage: node .ux-review/tools/run.mjs [options]

  --base-url <url>      app under review (default $UX_BASE_URL or http://localhost)
  --screen <id[,id]>    capture only these catalogued screens
  --state <state[,]>    capture only these states (default/loading/empty/error)
  --viewport <name[,]>  capture only these catalogued viewports
  --repeat <n>          re-capture every screen n times and compare PNG bytes
  --out <dir>           artifact directory (default .ux-review/out)
  --list                print the catalogue matrix and exit
`)
}

main()
  .then(code => {
    process.exitCode = code
  })
  .catch(error => {
    if (error instanceof CatalogueError) {
      console.error(`ux-review: ${error.message}`)
    } else {
      console.error(error)
    }
    process.exitCode = 2
  })

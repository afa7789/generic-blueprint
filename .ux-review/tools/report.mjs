// Consolidated report, inventory and budget gate (FEAT-117 / FEAT-130 / FEAT-142).
//
// One JSON carries capture, audit, determinism, mock coverage and structural
// findings; the inventory is generated from the same document, so a gap can
// never be declared in prose and omitted from the machine-readable report.

import { writeFileSync } from 'node:fs'
import path from 'node:path'

export const SCHEMA = 'blueprint.ux-review/1.0'

/** Writes one of the generated artifacts (report.json) without a BOM. */
export function writeJson(file, value) {
  writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`)
}

export function buildReport({ catalogue, captures, mockSummary, determinism, baseUrl }) {
  const screens = (catalogue.screens ?? []).map(screen => {
    const own = captures.filter(capture => capture.screen === screen.id)
    return {
      id: screen.id,
      route: screen.route,
      component: screen.component,
      role: screen.role,
      states: screen.states,
      captured_states: [...new Set(own.map(capture => capture.state))].sort(),
      captures: own.map(capture => ({
        state: capture.state,
        viewport: capture.viewport,
        status: capture.gate?.ok ? 'captured' : 'failed',
        png: capture.png ?? null,
        sha256: capture.sha256 ?? null,
        bytes: capture.bytes ?? null,
        gate: capture.gate ?? null,
        audit: capture.audit
          ? {
              findings: capture.audit.findings.length,
              by_severity: capture.audit.stats.by_severity,
              by_category: capture.audit.stats.by_category,
              caveats: capture.audit.caveats.length,
            }
          : null,
      })),
    }
  })

  const findings = captures.flatMap(capture =>
    (capture.audit?.findings ?? []).map(finding => ({
      ...finding,
      screen: capture.screen,
      route: capture.route,
      state: capture.state,
      viewport: capture.viewport,
    })),
  )

  const severity = { critical: 0, serious: 0, moderate: 0, minor: 0 }
  const category = {}
  for (const finding of findings) {
    severity[finding.severity] = (severity[finding.severity] ?? 0) + 1
    category[finding.category] = (category[finding.category] ?? 0) + 1
  }

  // The shared shell (nav, footer, accessibility widget) repeats on every
  // screen, so one defect would otherwise be counted 146 times. The unique view
  // is what the budget reads: a regression moves it by one.
  const uniqueByKey = new Map()
  for (const finding of findings) {
    const key = [finding.rule, finding.severity, finding.selector, finding.state, finding.viewport].join('|')
    const entry = uniqueByKey.get(key)
    if (entry) {
      entry.occurrences += 1
      if (!entry.screens.includes(finding.screen)) entry.screens.push(finding.screen)
      continue
    }
    uniqueByKey.set(key, { ...finding, occurrences: 1, screens: [finding.screen] })
  }
  const unique = [...uniqueByKey.values()].sort(
    (a, b) => a.rule.localeCompare(b.rule) || a.selector.localeCompare(b.selector) || a.state.localeCompare(b.state),
  )
  const uniqueSeverity = { critical: 0, serious: 0, moderate: 0, minor: 0 }
  const uniqueCategory = {}
  for (const finding of unique) {
    uniqueSeverity[finding.severity] = (uniqueSeverity[finding.severity] ?? 0) + 1
    uniqueCategory[finding.category] = (uniqueCategory[finding.category] ?? 0) + 1
  }

  const capturesFailed = captures.filter(capture => !capture.gate?.ok)
  const gaps = [
    ...mockSummary.uncovered.map(endpoint => ({
      kind: 'uncovered-endpoint',
      detail: `${endpoint.method} ${endpoint.path} fell through to the mock default handler (${endpoint.hits} request(s) from ${endpoint.screens.join(', ')})`,
    })),
    ...capturesFailed.map(capture => ({
      kind: 'render-gate-failed',
      detail: `${capture.screen} [${capture.state}/${capture.viewport}] produced no approved PNG: ${capture.gate.failures
        .map(failure => failure.message)
        .join('; ')}`,
    })),
    ...mockSummary.external_blocked.map(origin => ({
      kind: 'external-request-blocked',
      detail: `${origin.origin} requests were blocked to keep the run reproducible (${origin.hits} request(s))`,
    })),
  ]

  return {
    schema: SCHEMA,
    // No timestamp on purpose: the report is byte-reproducible like the PNGs.
    base_url: baseUrl,
    catalogue: {
      version: catalogue.version,
      screens: screens.length,
      viewports: Object.keys(catalogue.viewports ?? {}),
      evidence: catalogue.evidence ?? [],
      captures: captures.length,
    },
    totals: {
      findings: findings.length,
      unique_findings: unique.length,
      by_severity: severity,
      by_severity_unique: uniqueSeverity,
      by_category: category,
      by_category_unique: uniqueCategory,
      captures_failed: capturesFailed.length,
    },
    screens,
    findings,
    unique_findings: unique,
    mocks: mockSummary,
    determinism,
    gaps,
  }
}

/** Evaluates the declared budget. Any violation makes the run exit non-zero. */
export function evaluateBudget(report, budget) {
  const checks = []
  const check = (id, declared, measured, note) => {
    checks.push({ id, declared, measured, status: measured <= declared ? 'pass' : 'fail', note })
  }

  for (const [severity, ceiling] of Object.entries(budget.severity_max ?? {})) {
    check(
      `severity.${severity}`,
      ceiling,
      report.totals.by_severity_unique?.[severity] ?? 0,
      'distinct findings at this severity (rule + selector + state + viewport)',
    )
  }

  const defaultFailures = report.screens.flatMap(screen =>
    screen.captures.filter(capture => capture.state === 'default' && capture.status === 'failed'),
  )
  const stateFailures = report.totals.captures_failed - defaultFailures.length
  const missingPng = report.screens.flatMap(screen => screen.captures.filter(capture => capture.status === 'captured' && !capture.png))
  const mismatches = (report.determinism.checks ?? []).filter(entry => entry.identical === false)
  const pipeline = budget.pipeline_max ?? {}
  check('pipeline.default_capture_failures', pipeline.default_capture_failures ?? 0, defaultFailures.length, 'default-state screens that rendered nothing')
  check('pipeline.state_capture_failures', pipeline.state_capture_failures ?? 0, Math.max(stateFailures, 0), 'non-default states that rendered nothing (app gaps, declared in INVENTORY.md)')
  check('pipeline.missing_screenshot', pipeline.missing_screenshot ?? 0, missingPng.length, 'approved captures without a PNG on disk')
  check('pipeline.determinism_mismatches', pipeline.determinism_mismatches ?? 0, mismatches.length, 'repeated captures whose bytes differ')
  check('pipeline.uncovered_endpoints', pipeline.uncovered_endpoints ?? 0, report.mocks.uncovered.length, 'endpoints with no fixture')

  return { status: checks.some(entry => entry.status === 'fail') ? 'fail' : 'pass', checks }
}

export function summarize(report) {
  const lines = []
  lines.push(`screens catalogued : ${report.catalogue.screens} (${report.catalogue.captures} captures over ${report.catalogue.viewports.join(', ')})`)
  lines.push(`captures failed    : ${report.totals.captures_failed}`)
  lines.push(`findings           : ${report.totals.findings} (${report.totals.unique_findings} distinct)`)
  lines.push(`  by severity      : ${formatCounts(report.totals.by_severity_unique)} distinct`)
  lines.push(`  by category      : ${formatCounts(report.totals.by_category_unique)} distinct`)
  lines.push(`  by rule          : ${formatCounts(countByRule(report.unique_findings ?? []))} distinct`)
  lines.push(`mock coverage      : ${report.mocks.endpoints.length} fixture(s) hit, ${report.mocks.uncovered.length} uncovered endpoint(s)`)
  const compared = (report.determinism.checks ?? []).filter(entry => entry.identical !== null)
  const skipped = (report.determinism.checks ?? []).filter(entry => entry.identical === null)
  lines.push(
    `determinism        : ${compared.length} repeat capture(s) compared, ${compared.filter(entry => entry.identical === false).length} mismatch(es)${
      skipped.length > 0 ? `, ${skipped.length} skipped (no approved PNG)` : ''
    }`,
  )
  lines.push(`budget             : ${report.budget.status}`)
  for (const check of report.budget.checks.filter(entry => entry.status === 'fail')) {
    lines.push(`  FAIL ${check.id}: ${check.measured} > ${check.declared} (${check.note})`)
  }
  return lines.join('\n')
}

function countByRule(findings) {
  const counts = {}
  for (const finding of findings) counts[finding.rule] = (counts[finding.rule] ?? 0) + 1
  return counts
}

function formatCounts(counts) {
  const entries = Object.entries(counts).filter(([, value]) => value > 0)
  return entries.length === 0 ? 'none' : entries.map(([key, value]) => `${key}=${value}`).join(' ')
}

/** Inventory + declared gaps, generated from the report (FEAT-142). */
export function writeInventory(report, file) {
  const lines = []
  lines.push('# Screen inventory')
  lines.push('')
  lines.push('<!-- generated by the UX review pipeline from the screen catalogue — do not edit by hand -->')
  lines.push('')
  lines.push(
    `${report.catalogue.screens} screens, ${report.catalogue.captures} captures, viewports ${report.catalogue.viewports.join(', ')}.`,
  )
  lines.push(
    `${report.totals.findings} WCAG findings (${report.totals.unique_findings} distinct), ${report.totals.captures_failed} capture(s) without an approved PNG.`,
  )
  lines.push('')
  lines.push('### Findings by category (distinct)')
  lines.push('')
  for (const [name, count] of Object.entries(report.totals.by_category_unique ?? {})) {
    lines.push(`- ${name}: ${count}`)
  }
  const byRule = {}
  for (const finding of report.unique_findings ?? []) byRule[finding.rule] = (byRule[finding.rule] ?? 0) + 1
  lines.push('')
  lines.push('### Findings by rule (distinct)')
  lines.push('')
  for (const [rule, count] of Object.entries(byRule).sort((a, b) => b[1] - a[1])) {
    lines.push(`- ${rule}: ${count}`)
  }
  lines.push('')
  lines.push('| screen | route | component | role | states | evidence |')
  lines.push('| --- | --- | --- | --- | --- | --- |')
  for (const screen of report.screens) {
    const captured = screen.captures.filter(capture => capture.status === 'captured')
    const failed = screen.captures.filter(capture => capture.status === 'failed')
    const evidence = `${captured.length} PNG${captured.length === 1 ? '' : 's'}${
      captured.length > 0 ? `, ${screen.captures.reduce((total, capture) => total + (capture.audit?.findings ?? 0), 0)} findings` : ''
    }${failed.length > 0 ? `, ${failed.length} gate failure(s)` : ''}`
    lines.push(
      `| ${screen.id} | \`${screen.route}\` | \`${screen.component}\` | ${screen.role} | ${screen.states.join(', ')} | ${evidence} |`,
    )
  }
  lines.push('')
  lines.push('## Known gaps')
  lines.push('')
  if (report.gaps.length === 0) {
    lines.push('None: every catalogued state produced an approved PNG and every API endpoint had a fixture.')
  } else {
    for (const gap of report.gaps) lines.push(`- **${gap.kind}** — ${gap.detail}`)
  }
  lines.push('')
  lines.push('### Coverage declared by the catalogue')
  lines.push('')
  const defaultOnly = report.screens.filter(screen => screen.states.length === 1 && screen.states[0] === 'default')
  lines.push(
    defaultOnly.length === 0
      ? 'Every screen declares at least one non-default render state.'
      : `${defaultOnly.length} screen(s) declare only the \`default\` state (loading/empty/error not implemented or not yet covered): ${defaultOnly
          .map(screen => screen.id)
          .join(', ')}.`,
  )
  lines.push('')
  const failedCaptures = report.screens.flatMap(screen =>
    screen.captures.filter(capture => capture.status === 'failed').map(capture => ({ ...capture, screen: screen.id, route: screen.route })),
  )
  if (failedCaptures.length > 0) {
    lines.push('### Gate failures in detail')
    lines.push('')
    for (const capture of failedCaptures) {
      lines.push(`- \`${capture.screen} ${capture.route} [${capture.state}/${capture.viewport}]\` — ${capture.gate.failures.map(failure => failure.message).join('; ')}`)
    }
    lines.push('')
  }
  if (report.mocks.uncovered.length > 0) {
    lines.push('### Endpoints without a fixture')
    lines.push('')
    for (const endpoint of report.mocks.uncovered) {
      lines.push(`- \`${endpoint.method} ${endpoint.path}\` — ${endpoint.hits} request(s) from ${endpoint.screens.join(', ')}`)
    }
    lines.push('')
  }

  writeFileSync(file, `${lines.join('\n')}\n`)
  return path.relative(process.cwd(), file)
}

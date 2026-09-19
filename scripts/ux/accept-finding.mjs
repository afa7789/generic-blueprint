#!/usr/bin/env node
/**
 * Aceita um finding do recorder como falso positivo e o registra em
 * `scripts/ux/false-positives.json`, o registro versionado por ferramenta.
 * O `id` do finding é o fingerprint estável; a próxima execução do recorder
 * deixa de reportá-lo (ele sai em `suppressed`).
 *
 *   node scripts/ux/accept-finding.mjs e2e/recorder/reports/admin.json <id> \
 *     --reason "ruído conhecido: ..."
 */
import { readFile, writeFile } from 'node:fs/promises'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const TOOL = 'journey-recorder'
const REGISTER_PATH = fileURLToPath(new URL('./false-positives.json', import.meta.url))

function fail(message) {
  console.error(`accept-finding: ${message}`)
  process.exit(1)
}

const [reportPath, findingId, ...flags] = process.argv.slice(2)
if (reportPath === undefined || findingId === undefined) {
  fail('usage: accept-finding.mjs <report.json> <finding-id> --reason "..."')
}

const reasonIndex = flags.indexOf('--reason')
const reason = reasonIndex === -1 ? undefined : flags[reasonIndex + 1]
if (reason === undefined || reason.length === 0) fail('--reason "..." is required')

const report = JSON.parse(await readFile(resolve(reportPath), 'utf8'))
const finding = (report.findings ?? []).find((candidate) => candidate.id === findingId)
if (finding === undefined) {
  fail(`finding ${findingId} not found in report.findings of ${reportPath}`)
}

const register = JSON.parse(await readFile(REGISTER_PATH, 'utf8'))
if (register.tool !== TOOL) fail(`register ${REGISTER_PATH} belongs to tool "${register.tool}", not "${TOOL}"`)
if (register.accepted.some((entry) => entry.id === findingId)) fail(`finding ${findingId} is already accepted`)

register.accepted.push({
  id: finding.id,
  category: finding.category,
  severity: finding.severity,
  role: finding.role,
  route: finding.route,
  message: finding.message,
  reason,
  acceptedAt: new Date().toISOString(),
})
register.accepted.sort((left, right) => left.id.localeCompare(right.id))

await writeFile(REGISTER_PATH, `${JSON.stringify(register, null, 2)}\n`)
console.log(`accepted ${finding.id} — ${finding.category}/${finding.severity} · ${finding.role} ${finding.route}`)
console.log(`register ${REGISTER_PATH}: version ${register.version}, ${register.accepted.length} accepted`)

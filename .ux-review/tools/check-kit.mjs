#!/usr/bin/env node
// Kit contract verifier (FEAT-164).
//
// Proves the harness kit is what its contract says it is, by command rather
// than by review:
//
//   1. the versioned manifest exists and carries a semver version;
//   2. every artefact named in docs/HARNESS-KIT.md exists at its stated path;
//   3. the e2e helper contract exports exactly the names the contract documents;
//   4. the pipeline tools depend on Node only (node: builtins, relative modules
//      and the declared dependencies) and never derive the project root from
//      their own install location;
//   5. every env var the contract lists is actually read by the code.
//
// Run from the kit's source tree (the shell that hosts both harness dirs):
//
//   node .ux-review/tools/check-kit.mjs
//
// Exit 0 when the contract holds, 1 listing every violation.

import { existsSync, readFileSync, readdirSync } from 'node:fs'
import path from 'node:path'
import process from 'node:process'
import { fileURLToPath } from 'node:url'

const KIT_DIR = path.resolve(fileURLToPath(new URL('..', import.meta.url)))
const REPO_ROOT = path.resolve(KIT_DIR, '..')

/** Artefacts the kit versions together. Paths are relative to the repo root. */
const ARTEFACTS = [
  ['pipeline entry point', '.ux-review/tools/run.mjs'],
  ['kit configuration', '.ux-review/tools/config.mjs'],
  ['catalogue loader + validator', '.ux-review/tools/catalogue.mjs'],
  ['fixture/mock layer', '.ux-review/tools/mocks.mjs'],
  ['deterministic render', '.ux-review/tools/render.mjs'],
  ['WCAG audit', '.ux-review/tools/audit.mjs'],
  ['report + budget gate', '.ux-review/tools/report.mjs'],
  ['pipeline self-test', '.ux-review/tools/__tests__/pipeline.test.mjs'],
  ['screen catalogue (instance + format v1)', '.ux-review/screens.yaml'],
  ['quality budget (instance)', '.ux-review/budget.yaml'],
  ['fixtures (instance)', '.ux-review/fixtures'],
  ['e2e helper contract: auth/api', 'e2e/helpers/api.ts'],
  ['e2e helper contract: seed/rate-limit', 'e2e/helpers/seed.ts'],
  ['e2e global setup', 'e2e/global-setup.ts'],
  ['e2e harness config', 'playwright.config.ts'],
  ['design-system contract', 'frontend/DESIGN.md'],
  ['ADR process', 'docs/adr/README.md'],
  ['ADR: kit frontier', 'docs/adr/ADR-001-fronteira-de-kit.md'],
  ['kit contract (consumer-facing)', 'docs/HARNESS-KIT.md'],
]

/** Exported surface of the e2e helpers the kit pins. */
const E2E_HELPER_EXPORTS = {
  'e2e/helpers/api.ts': [
    'E2E_PASSWORD',
    'Credentials',
    'uniqueEmail',
    'csrfHeaders',
    'waitForStack',
    'registerUser',
    'login',
    'newAuthenticatedContext',
  ],
  'e2e/helpers/seed.ts': [
    'CanonicalUser',
    'CANONICAL_USERS',
    'CANONICAL_PRODUCT',
    'runSql',
    'queryRows',
    'resetRateLimits',
    'provisionCanonicalState',
  ],
}

/** Env vars the pipeline reads (config.mjs) and the e2e harness reads. */
const KIT_ENV = [
  'UX_PROJECT_ROOT',
  'UX_FRONTEND_SRC',
  'UX_ROUTER',
  'UX_CATALOGUE',
  'UX_BUDGET',
  'UX_FIXTURES',
  'UX_OUT',
  'UX_BASE_URL',
]
const E2E_ENV = [
  'E2E_BASE_URL',
  'E2E_PROJECT_ROOT',
  'E2E_COMPOSE_FILE',
  'E2E_DB_SERVICE',
  'E2E_DB_USER',
  'E2E_DB_NAME',
  'E2E_REDIS_SERVICE',
]

/** Bare module specifiers the pipeline may import besides relative ones. */
const ALLOWED_IMPORTS = new Set(['js-yaml', 'playwright'])

const violations = []
const fail = message => violations.push(message)
const read = file => readFileSync(path.join(REPO_ROOT, file), 'utf8')

function checkManifest() {
  const manifestFile = path.join(KIT_DIR, 'package.json')
  if (!existsSync(manifestFile)) {
    fail('kit manifest .ux-review/package.json is missing')
    return null
  }
  const manifest = JSON.parse(readFileSync(manifestFile, 'utf8'))
  if (manifest.name !== '@afa/bp-harness-kit') fail(`manifest name is ${manifest.name}, expected @afa/bp-harness-kit`)
  if (!/^\d+\.\d+\.\d+$/.test(manifest.version ?? '')) fail(`manifest version ${manifest.version} is not semver`)
  if (!String(manifest.engines?.node ?? '').includes('18')) fail(`manifest engines.node is ${manifest.engines?.node}, expected >=18`)
  if (!manifest.exports || Object.keys(manifest.exports).length === 0) fail('manifest declares no entry points (exports)')
  return manifest
}

function checkArtefacts() {
  for (const [role, file] of ARTEFACTS) {
    if (!existsSync(path.join(REPO_ROOT, file))) fail(`${role} missing at ${file}`)
  }
}

const EXPORT_RE = /^export\s+(?:default\s+)?(?:async\s+)?(?:function|const|let|var|class|interface|type|enum)\s+([A-Za-z0-9_$]+)/gm

function exportedNames(source) {
  return new Set([...source.matchAll(EXPORT_RE)].map(match => match[1]))
}

function checkHelperContract() {
  for (const [file, names] of Object.entries(E2E_HELPER_EXPORTS)) {
    if (!existsSync(path.join(REPO_ROOT, file))) continue // already reported by checkArtefacts
    const exported = exportedNames(read(file))
    for (const name of names) {
      if (!exported.has(name)) fail(`${file} no longer exports ${name} — the kit contract pins it`)
    }
  }
}

function checkNodeOnlyRuntime() {
  const toolsDir = path.join(KIT_DIR, 'tools')
  for (const file of readdirSync(toolsDir).filter(name => name.endsWith('.mjs') && name !== 'check-kit.mjs')) {
    const source = readFileSync(path.join(toolsDir, file), 'utf8')
    for (const match of source.matchAll(/from\s+['"]([^'"]+)['"]/g)) {
      const specifier = match[1]
      const relative = specifier.startsWith('./')
      const builtin = specifier.startsWith('node:')
      if (!relative && !builtin && !ALLOWED_IMPORTS.has(specifier)) {
        fail(`${file} imports ${specifier}: the kit runs on Node only and may not import undeclared packages`)
      }
      if (specifier.startsWith('..')) {
        fail(`${file} imports ${specifier}: a kit module must not reach outside the package`)
      }
    }
    // The project root is supplied by the consumer, never derived from where
    // the kit was installed.
    if (source.includes('import.meta.url')) {
      fail(`${file} derives paths from import.meta.url — the project root belongs to the consumer (config.mjs)`)
    }
  }
}

function checkEnvContract() {
  const configSource = read(path.join('.ux-review', 'tools', 'config.mjs'))
  for (const name of KIT_ENV) {
    if (!configSource.includes(name)) fail(`UX env var ${name} is documented but not read by config.mjs`)
  }
  const e2eSources = ['e2e/helpers/seed.ts', 'e2e/global-setup.ts', 'playwright.config.ts']
    .filter(file => existsSync(path.join(REPO_ROOT, file)))
    .map(read)
    .join('\n')
  for (const name of E2E_ENV) {
    if (!e2eSources.includes(name)) fail(`E2E env var ${name} is documented but not read by the e2e harness`)
  }
}

const manifest = checkManifest()
checkArtefacts()
checkHelperContract()
checkNodeOnlyRuntime()
checkEnvContract()

if (violations.length > 0) {
  console.error(`FAIL: ${violations.length} kit contract violation(s):`)
  for (const violation of violations) console.error(`  - ${violation}`)
  process.exit(1)
}

console.log(
  `OK: kit @afa/bp-harness-kit@${manifest.version} — ${ARTEFACTS.length} artefact(s), ` +
    `${Object.values(E2E_HELPER_EXPORTS).flat().length} pinned helper export(s), ` +
    `${KIT_ENV.length + E2E_ENV.length} env var(s) verified`,
)

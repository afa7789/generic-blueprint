// Catalogue loader + validator (FEAT-113).
//
// The catalogue is the single source of truth for the capture matrix: this
// module only reads it and proves it against the router, the component tree and
// the API fixtures. Nothing here hard-codes a route, a screen or an endpoint.
//
// Validation happens before any browser is launched, so a route that does not
// exist fails early instead of degrading into a screenshot of an empty shell.

import { existsSync, readFileSync, readdirSync } from 'node:fs'
import path from 'node:path'
import yaml from 'js-yaml'
import { config } from './config.mjs'

// Consumer-supplied paths (UX_* env vars); defaults reproduce the blueprint
// layout. See config.mjs for the full table.
export const ROOT = config.root
export const FRONTEND_SRC = config.frontendSrc
export const ROUTER_SOURCE = config.routerSource

const ROLES = ['anonymous', 'user', 'operator', 'admin']
// Roles satisfied by a session of each rank (mirrors frontend/src/services/access.ts).
const ROLES_OF = {
  anonymous: [],
  user: ['user'],
  operator: ['user', 'operator'],
  admin: ['user', 'operator', 'admin'],
}
const STATES = ['default', 'loading', 'empty', 'error']

export class CatalogueError extends Error {}

/** Loads a YAML document and fails with the file name when it is unusable. */
export function loadYaml(file) {
  if (!existsSync(file)) throw new CatalogueError(`missing file: ${path.relative(ROOT, file)}`)
  const doc = yaml.load(readFileSync(file, 'utf8'))
  if (doc === null || typeof doc !== 'object') {
    throw new CatalogueError(`${path.relative(ROOT, file)} is not a YAML mapping`)
  }
  return doc
}

/**
 * Parses the route table literal in frontend/src/router/index.ts.
 *
 * A full TS parser is not needed: the table is a literal of objects mapping
 * `path`/`name`/`component`/`children`/`meta`, which this scanner walks with a
 * bracket-depth stack so nested children resolve to their full path.
 */
export function parseRouteTable(source) {
  const routesDecl = source.indexOf('const routes')
  if (routesDecl === -1) throw new CatalogueError(`${path.relative(ROOT, ROUTER_SOURCE)}: no \`const routes\``)
  const open = source.indexOf('[', source.indexOf('=', routesDecl))
  if (open === -1) throw new CatalogueError(`${path.relative(ROOT, ROUTER_SOURCE)}: routes array not found`)

  const imports = new Map()
  for (const m of source.matchAll(/import\s+(\w+)\s+from\s+['"]([^'"]+)['"]/g)) {
    imports.set(m[1], m[2].replace(/^\.{1,2}\//, ''))
  }

  const routes = []
  const stack = []
  let i = open

  const readString = (pos) => {
    const quote = source[pos]
    let out = ''
    let j = pos + 1
    while (j < source.length) {
      const c = source[j]
      if (c === '\\') {
        out += source[j + 1]
        j += 2
        continue
      }
      if (c === quote) return { value: out, end: j }
      out += c
      j += 1
    }
    throw new CatalogueError('unterminated string in routes table')
  }

  const sliceBalanced = (start) => {
    const openChar = source[start]
    const closeChar = openChar === '{' ? '}' : ']'
    let depth = 0
    for (let j = start; j < source.length; j += 1) {
      const c = source[j]
      if (c === '"' || c === "'" || c === '`') {
        j = readString(j).end
        continue
      }
      if (c === openChar) depth += 1
      else if (c === closeChar) {
        depth -= 1
        if (depth === 0) return source.slice(start, j + 1)
      }
    }
    throw new CatalogueError('unbalanced literal in routes table')
  }

  const currentObject = () => [...stack].reverse().find(frame => frame.kind === 'object')

  // Skips whitespace and comment lines while matching keys inside the table.
  const skipBlanks = (pos) => {
    let j = pos
    for (;;) {
      const rest = source.slice(j)
      const ws = /^[\s,]+/.exec(rest)
      if (ws) {
        j += ws[0].length
        continue
      }
      const comment = /^\/\/[^\n]*\n/.exec(rest)
      if (comment) {
        j += comment[0].length
        continue
      }
      return j
    }
  }

  while (i < source.length) {
    const ch = source[i]
    if (ch === '"' || ch === "'" || ch === '`') {
      i = readString(i).end + 1
      continue
    }
    if (ch === '[') {
      const owner = stack[stack.length - 1]
      const arrayFrame = { kind: 'array', owner, viaChildren: owner?.expectChildren === true }
      if (owner) owner.expectChildren = false
      stack.push(arrayFrame)
      i += 1
      continue
    }
    if (ch === ']') {
      stack.pop()
      // The routes table ends at the top-level `]`; anything after it is router
      // wiring, not the table.
      if (stack.length === 0) break
      i += 1
      continue
    }
    if (ch === '{') {
      const top = stack[stack.length - 1]
      stack.push({
        kind: 'object',
        obj: {},
        viaChildren: top?.kind === 'array' && top.viaChildren === true,
        parent: currentObject() ?? null,
      })
      i += 1
      continue
    }
    if (ch === '}') {
      const frame = stack.pop()
      if (frame?.kind === 'object' && frame.obj.path !== undefined) {
        const parentPath = frame.viaChildren && frame.parent?.obj.path !== undefined ? frame.parent.obj.path : ''
        // Vue Router merges parent meta into `to.meta`, so the table reader must
        // do the same or a child screen would look unprotected.
        const inherited = frame.viaChildren ? (frame.parent?.obj.meta ?? {}) : {}
        routes.push({
          path: joinRoute(parentPath, frame.obj.path),
          rawPath: frame.obj.path,
          name: frame.obj.name ?? null,
          component: frame.obj.component ?? null,
          meta: { ...inherited, ...(frame.obj.meta ?? {}) },
        })
      }
      i += 1
      continue
    }

    const key = /^([A-Za-z_$][\w$]*)\s*:\s*/.exec(source.slice(i, i + 120))
    const frame = currentObject()
    if (!key || !frame) {
      i += 1
      continue
    }
    const keyName = key[1]
    const valueStart = skipBlanks(i + key[0].length)
    if (keyName === 'children') {
      frame.expectChildren = true
      i += key[0].length
      continue
    }
    if (keyName === 'meta') {
      const raw = sliceBalanced(valueStart)
      frame.obj.meta = parseMeta(raw)
      i = valueStart + raw.length
      continue
    }
    const c = source[valueStart]
    if (c === '"' || c === "'") {
      const { value, end } = readString(valueStart)
      frame.obj[keyName] = value
      i = end + 1
      continue
    }
    if (keyName === 'component') {
      const importMatch = /^\(?\)?\s*=>\s*import\(\s*['"]([^'"]+)['"]/.exec(source.slice(valueStart, valueStart + 160))
      if (importMatch) {
        frame.obj.component = importMatch[1].replace(/^\.{1,2}\//, '')
        i = valueStart + importMatch[0].length
        continue
      }
    }
    const bare = /^(\w+)/.exec(source.slice(valueStart, valueStart + 80))
    if (bare) {
      frame.obj[keyName] = keyName === 'component' ? (imports.get(bare[1]) ?? bare[1]) : bare[1]
      i = valueStart + bare[0].length
      continue
    }
    i = valueStart
  }

  return routes
}

function joinRoute(base, routePath) {
  if (routePath.startsWith('/')) return routePath
  if (base === '') return `/${routePath}`.replace(/\/$/, '') || '/'
  return routePath === '' ? base : `${base}/${routePath}`
}

function parseMeta(raw) {
  const meta = { __raw: raw }
  if (/\brequiresAuth\s*:\s*true/.test(raw)) meta.requiresAuth = true
  const role = /requiresRole\s*:\s*(\[[^\]]*\]|'[^']*'|"[^"]*")/.exec(raw)
  if (role) {
    meta.requiresRole = role[1].startsWith('[')
      ? [...role[1].matchAll(/['"]([^'"]+)['"]/g)].map(m => m[1])
      : role[1].slice(1, -1)
  }
  const flags = /featureFlag\s*:\s*(\[[^\]]*\]|'[^']*'|"[^"]*")/.exec(raw)
  if (flags) {
    meta.featureFlag = flags[1].startsWith('[')
      ? [...flags[1].matchAll(/['"]([^'"]+)['"]/g)].map(m => m[1])
      : flags[1].slice(1, -1)
  }
  if (/\brequiresEntitlement\s*:\s*true/.test(raw)) meta.requiresEntitlement = true
  return meta
}

/** Segment-wise match where a router `:param` accepts any single segment. */
export function routeMatches(tablePath, cataloguePath) {
  const a = tablePath.split('/').filter(Boolean)
  const b = cataloguePath.split('/').filter(Boolean)
  if (a.length !== b.length) return false
  return a.every((seg, idx) => seg.startsWith(':') || seg === b[idx])
}

/**
 * Loads catalogue + budget + fixtures + route table and returns everything the
 * run needs. Every path defaults to the consumer config (UX_* env vars, see
 * config.mjs) and can be overridden explicitly by a caller.
 */
export function loadProject({
  root = config.root,
  catalogueFile = config.catalogue,
  budgetFile = config.budget,
  fixturesDir = config.fixturesDir,
  routerSource = config.routerSource,
} = {}) {
  const catalogue = loadYaml(catalogueFile)
  const budget = loadYaml(budgetFile)
  const fixtures = loadFixtures(fixturesDir)
  const routes = parseRouteTable(readFileSync(routerSource, 'utf8'))
  return { root, catalogue, budget, fixtures, routes }
}

/** Reads every fixtures/*.json entry into one flat list. */
export function loadFixtures(dir) {
  const entries = []
  for (const file of readdirSync(dir).filter(name => name.endsWith('.json')).sort()) {
    const parsed = JSON.parse(readFileSync(path.join(dir, file), 'utf8'))
    if (!Array.isArray(parsed)) throw new CatalogueError(`fixtures/${file} must be a JSON array`)
    for (const entry of parsed) {
      if (typeof entry.match !== 'string' || !/^[A-Z]+ \//.test(entry.match)) {
        throw new CatalogueError(`fixtures/${file}: every entry needs "match": "METHOD /path"`)
      }
      const [method, ...rest] = entry.match.split(' ')
      entries.push({ ...entry, method, path: rest.join(' '), file })
    }
  }
  return entries
}

const endpointKey = entry => `${entry.method} ${entry.path}`

/**
 * Validates the catalogue against the router, the component tree and the
 * fixtures. Returns a list of problems (empty = the matrix is trustworthy).
 */
export function validateCatalogue({ catalogue, fixtures, routes, root = ROOT, frontendSrc = config.frontendSrc }) {
  const problems = []
  const byEndpoint = new Map(fixtures.map(entry => [endpointKey(entry), entry]))
  const features = fixtures.find(entry => entry.path === '/api/v1/features')
  const enabledFlags = new Map((features?.body ?? []).map(flag => [flag.key, flag.enabled === true]))

  if (catalogue.version !== 1) problems.push(`screens.yaml: unsupported version ${catalogue.version}`)
  const viewports = Object.keys(catalogue.viewports ?? {})
  if (viewports.length === 0) problems.push('screens.yaml: no viewports declared')
  const screens = catalogue.screens ?? []
  if (screens.length === 0) problems.push('screens.yaml: no screens declared')

  const seen = new Set()
  for (const screen of screens) {
    const where = `screens.yaml: screen "${screen?.id ?? '<no id>'}"`
    if (!screen?.id) {
      problems.push(`${where}: missing id`)
      continue
    }
    if (seen.has(screen.id)) problems.push(`${where}: duplicate id`)
    seen.add(screen.id)
    if (!/^[a-z0-9-]+$/.test(screen.id)) problems.push(`${where}: id must be kebab-case ascii`)

    const route = routes.find(candidate => routeMatches(candidate.path, screen.route))
    if (!route) {
      problems.push(`${where}: route ${screen.route} is not declared in frontend/src/router/index.ts`)
    } else {
      if (screen.route.includes(':')) {
        problems.push(`${where}: route ${screen.route} still contains a param placeholder`)
      }
      if (route.component && route.component !== screen.component) {
        problems.push(
          `${where}: component ${screen.component} does not match router (${route.path} -> ${route.component})`,
        )
      }
      if (route.meta.requiresRole !== undefined) {
        const required = Array.isArray(route.meta.requiresRole) ? route.meta.requiresRole : [route.meta.requiresRole]
        const satisfied = ROLES_OF[screen.role] ?? []
        if (!required.some(role => satisfied.includes(role))) {
          problems.push(`${where}: role ${screen.role} cannot satisfy requiresRole ${required.join('|')}`)
        }
      }
      if (route.meta.requiresAuth && screen.role === 'anonymous') {
        problems.push(`${where}: route requires auth but role is anonymous`)
      }
      for (const flag of [].concat(route.meta.featureFlag ?? [])) {
        if (enabledFlags.get(flag) !== true) {
          problems.push(`${where}: route needs feature flag ${flag}, which the /api/v1/features fixture leaves disabled`)
        }
      }
    }

    if (!ROLES.includes(screen.role)) problems.push(`${where}: unknown role ${screen.role}`)
    if (!existsSync(path.join(frontendSrc, screen.component ?? ''))) {
      problems.push(`${where}: component frontend/src/${screen.component} does not exist`)
    }

    const states = screen.states ?? []
    if (states.length === 0) problems.push(`${where}: no states declared`)
    for (const state of states) {
      if (!STATES.includes(state)) problems.push(`${where}: unknown state ${state}`)
    }
    const data = screen.data ?? []
    if (states.some(state => state !== 'default') && data.length === 0) {
      problems.push(`${where}: states ${states.filter(s => s !== 'default').join(',')} need a "data" endpoint list`)
    }
    for (const endpoint of data) {
      const fixture = byEndpoint.get(endpoint)
      if (!fixture) {
        problems.push(`${where}: data endpoint ${endpoint} has no fixture in .ux-review/fixtures/`)
        continue
      }
      for (const state of states.filter(s => s === 'empty' || s === 'error')) {
        if (!fixture.states?.[state]) {
          problems.push(`${where}: state ${state} has no fixture variant for ${endpoint}`)
        }
      }
    }
  }

  return problems
}

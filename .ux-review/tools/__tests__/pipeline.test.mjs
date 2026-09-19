// Decision-level tests for the review pipeline: route parsing, catalogue
// validation, fixture selection and the budget gate. They cover the behaviour a
// plausible regression would break — not the shape of the implementation.

import { strict as assert } from 'node:assert'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import path from 'node:path'
import { ROOT, loadProject, parseRouteTable, routeMatches, validateCatalogue } from '../catalogue.mjs'
import { MockLayer, pathPatternToRegExp } from '../mocks.mjs'
import { contrastHelpers } from '../audit.mjs'
import { evaluateBudget } from '../report.mjs'

const { contrastRatio, parseRgb } = contrastHelpers()
const routerSource = readFileSync(path.join(ROOT, 'frontend', 'src', 'router', 'index.ts'), 'utf8')
const routes = parseRouteTable(routerSource)

test('route table resolves nested children to their full path', () => {
  const paths = routes.map(route => route.path)
  for (const expected of ['/', '/store', '/store/cart', '/store/:id', '/blog/:slug', '/user/profile', '/admin/audit', '/legal/:slug']) {
    assert.ok(paths.includes(expected), `expected ${expected} in ${paths.join(', ')}`)
  }
  const adminAudit = routes.find(route => route.path === '/admin/audit')
  assert.equal(adminAudit.component, 'views/Admin/AdminAudit.vue')
  assert.deepEqual(adminAudit.meta.requiresRole, 'admin')
  assert.equal(adminAudit.meta.requiresAuth, true)
  // A child with an empty path shares the parent's path; Vue Router merges the
  // parent meta into it, so both entries must carry the feature flag.
  const storeEntries = routes.filter(route => route.path === '/store')
  assert.ok(storeEntries.length >= 2, 'the store layout and its index both resolve to /store')
  assert.ok(storeEntries.every(route => route.meta.featureFlag === 'store_enabled'), JSON.stringify(storeEntries))
})

test('routeMatches accepts a concrete path for a parameterised route only', () => {
  assert.equal(routeMatches('/store/:id', '/store/1'), true)
  assert.equal(routeMatches('/store/:id', '/store'), false)
  assert.equal(routeMatches('/blog/:slug', '/legal/terms'), false)
})

test('catalogue validation rejects a route that the router does not declare', () => {
  const problems = validateCatalogue({
    catalogue: catalogueWith({ id: 'ghost-screen', route: '/ghost', component: 'views/Landing.vue', role: 'anonymous', states: ['default'] }),
    fixtures: fixtures(),
    routes,
  })
  assert.ok(problems.some(problem => problem.includes('/ghost is not declared')), problems.join('\n'))
})

test('catalogue validation rejects a role that cannot satisfy the route meta', () => {
  const problems = validateCatalogue({
    catalogue: catalogueWith({ id: 'admin-users', route: '/admin/users', component: 'views/Admin/AdminUsers.vue', role: 'anonymous', states: ['default'] }),
    fixtures: fixtures(),
    routes,
  })
  assert.ok(problems.some(problem => problem.includes('requires auth')), problems.join('\n'))
})

test('catalogue validation rejects a state whose fixture variant is missing', () => {
  const problems = validateCatalogue({
    catalogue: catalogueWith({
      id: 'blog-index',
      route: '/blog',
      component: 'views/Blog/BlogIndex.vue',
      role: 'anonymous',
      states: ['default', 'empty'],
      data: ['GET /api/v1/not-fixtured'],
    }),
    fixtures: fixtures(),
    routes,
  })
  assert.ok(problems.some(problem => problem.includes('no fixture')), problems.join('\n'))
})

test('the shipped catalogue validates against the shipped router and fixtures', () => {
  const problems = validateCatalogue({
    catalogue: yamlCatalogue(),
    fixtures: fixtures(),
    routes,
  })
  assert.deepEqual(problems, [])
})

test('fixture matching is anchored, so sibling endpoints do not collide', () => {
  const layer = new MockLayer({ fixtures: fixtures(), baseUrl: 'http://localhost' })
  assert.equal(layer.findEntry('GET', '/api/v1/blog').match, 'GET /api/v1/blog')
  assert.equal(layer.findEntry('GET', '/api/v1/blog/hello').match, 'GET /api/v1/blog/:slug')
  assert.equal(layer.findEntry('GET', '/api/v1/admin/blog').match, 'GET /api/v1/admin/blog')
  assert.equal(pathPatternToRegExp('/api/v1/blog').test('/api/v1/admin/blog'), false, 'the public pattern must not swallow the admin one')
  assert.equal(layer.findEntry('DELETE', '/api/v1/blog'), undefined, 'method is part of the match')
  assert.equal(pathPatternToRegExp('/api/v1/x*').test('/api/v1/xyz'), true)
})

test('state beats role variant, and loading only stalls the screen data', () => {
  const entry = {
    match: 'GET /api/v1/admin/users',
    body: { data: [{ id: 'default' }] },
    states: { empty: { body: { data: [], total: 0 } }, error: { status: 500, body: {} } },
    variants: { admin: { body: { data: [{ id: 'admin' }] } } },
  }
  const empty = new MockLayer({ fixtures: [], state: 'empty', variant: 'admin', baseUrl: 'http://localhost' })
  assert.deepEqual(empty.pickResponse(entry).body, { data: [], total: 0 })
  const error = new MockLayer({ fixtures: [], state: 'error', variant: 'admin', baseUrl: 'http://localhost' })
  assert.equal(error.pickResponse(entry).status, 500)
  const session = new MockLayer({ fixtures: [], state: 'default', variant: 'admin', baseUrl: 'http://localhost' })
  assert.deepEqual(session.pickResponse(entry).body, { data: [{ id: 'admin' }] })

  const loading = new MockLayer({
    fixtures: [],
    state: 'loading',
    dataEndpoints: ['GET /api/v1/admin/users'],
    baseUrl: 'http://localhost',
  })
  assert.equal(loading.shouldStall(entry), true, "the screen's own data never resolves")
  assert.equal(loading.shouldStall({ match: 'GET /api/v1/features' }), false, 'the shell keeps loading')
})

test('contrast math follows WCAG 2.x', () => {
  const white = { r: 255, g: 255, b: 255, a: 1 }
  const black = { r: 0, g: 0, b: 0, a: 1 }
  assert.equal(contrastRatio(white, black), 21)
  assert.equal(contrastRatio(white, white), 1)
  // #767676 is the classic AA boundary for normal text on white.
  assert.equal(contrastRatio({ r: 118, g: 118, b: 118, a: 1 }, white), 4.54)
  assert.deepEqual(parseRgb('rgba(12, 34, 56, 0.5)'), { r: 12, g: 34, b: 56, a: 0.5 })
})

test('budget gate fails on a violation and passes at the ceiling', () => {
  const budget = {
    severity_max: { critical: 0, serious: 0 },
    pipeline_max: { default_capture_failures: 0, determinism_mismatches: 0, uncovered_endpoints: 0 },
  }
  const cleanReport = {
    totals: { by_severity_unique: { critical: 0, serious: 0 }, captures_failed: 0 },
    screens: [],
    determinism: { checks: [{ identical: true }] },
    mocks: { uncovered: [] },
  }
  assert.equal(evaluateBudget(cleanReport, budget).status, 'pass')

  const regressed = { ...cleanReport, totals: { ...cleanReport.totals, by_severity_unique: { critical: 0, serious: 1 } } }
  const result = evaluateBudget(regressed, budget)
  assert.equal(result.status, 'fail')
  assert.deepEqual(result.checks.filter(check => check.status === 'fail').map(check => check.id), ['severity.serious'])

  const drifted = { ...cleanReport, determinism: { checks: [{ identical: false }] } }
  assert.equal(evaluateBudget(drifted, budget).status, 'fail')

  // A skipped check (capture failed the render gate, no PNG to compare) is not
  // a reproducibility failure.
  const skipped = { ...cleanReport, determinism: { checks: [{ identical: null, skipped: 'no approved PNG' }] } }
  assert.equal(evaluateBudget(skipped, budget).status, 'pass')
})

function catalogueWith(screen) {
  return { version: 1, viewports: { desktop: { width: 1440, height: 900 } }, screens: [screen] }
}

function project() {
  return loadProject({ root: ROOT })
}

function yamlCatalogue() {
  return project().catalogue
}

function fixtures() {
  return project().fixtures
}

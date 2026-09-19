// Deterministic API mock layer (FEAT-116).
//
// Every /api request is answered from .ux-review/fixtures/*.json, so a capture
// never depends on database state. The state selector (`default`, `loading`,
// `empty`, `error`) is applied before the first navigation; anything that falls
// through to the default handler is reported instead of being silenced, and so
// is any external request that would make a run non-reproducible.

/** `:param` matches one segment, `*` matches the rest of the segment or path. */
export function pathPatternToRegExp(pattern) {
  const body = pattern
    .split('/')
    .map(segment => {
      if (segment === '*') return '.*'
      if (segment.startsWith(':')) return '[^/]+'
      return segment.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\\\*/g, '.*')
    })
    .join('/')
  return new RegExp(`^${body}$`)
}

export class MockLayer {
  constructor({ fixtures, state = 'default', variant, dataEndpoints = [], baseUrl }) {
    this.fixtures = fixtures
    this.state = state
    this.variant = variant
    this.dataEndpoints = dataEndpoints
    this.origin = new URL(baseUrl).origin
    this.hits = new Map()
    this.uncovered = new Map()
    this.blocked = new Map()
  }

  findEntry(method, pathname) {
    return this.fixtures.find(entry => entry.method === method && pathPatternToRegExp(entry.path).test(pathname))
  }

  pickResponse(entry) {
    const candidates = []
    if (this.state !== 'default') candidates.push(entry.states?.[this.state])
    if (this.variant) candidates.push(entry.variants?.[this.variant])
    const chosen = candidates.find(Boolean)
    return { status: chosen?.status ?? entry.status ?? 200, body: chosen?.body ?? entry.body ?? {} }
  }

  /** `loading` is selected by context: the screen's own data never resolves. */
  shouldStall(entry) {
    return this.state === 'loading' && this.dataEndpoints.includes(entry.match)
  }

  /** Registers the fixture layer plus the external-request firewall. */
  async install(context) {
    // Registered first so the API route below wins precedence for /api/**.
    await context.route('**/*', route => {
      const url = new URL(route.request().url())
      if (url.origin === this.origin) return route.continue()
      this.blocked.set(url.origin, (this.blocked.get(url.origin) ?? 0) + 1)
      return route.abort()
    })

    await context.route('**/api/**', route => {
      const request = route.request()
      const url = new URL(request.url())
      const method = request.method()
      const entry = this.findEntry(method, url.pathname)

      if (!entry) {
        const key = `${method} ${url.pathname}`
        const seen = this.uncovered.get(key) ?? { method, path: url.pathname, hits: 0 }
        seen.hits += 1
        this.uncovered.set(key, seen)
        // Default handler: deterministic empty JSON, never a network call.
        return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' }).catch(() => {})
      }

      this.hits.set(entry.match, (this.hits.get(entry.match) ?? 0) + 1)

      // `loading` is selected by context: the screen's own data never resolves,
      // so the loading state is observable without an artificial delay.
      if (this.shouldStall(entry)) return undefined

      const { status, body } = this.pickResponse(entry)
      return route
        .fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
        .catch(() => {})
    })
  }

  summary() {
    return {
      state: this.state,
      variant: this.variant ?? null,
      endpoints: [...this.hits.entries()]
        .map(([match, hits]) => ({ match, hits }))
        .sort((a, b) => a.match.localeCompare(b.match)),
      uncovered: [...this.uncovered.values()].sort((a, b) => a.path.localeCompare(b.path)),
      external_blocked: [...this.blocked.entries()]
        .map(([origin, hits]) => ({ origin, hits }))
        .sort((a, b) => a.origin.localeCompare(b.origin)),
    }
  }
}

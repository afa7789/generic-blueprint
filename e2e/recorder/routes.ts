/**
 * Manifesto de rotas que o recorder percorre por papel (FEAT-118).
 *
 * Espelha os `meta` de `frontend/src/router/index.ts`. O recorder roda no
 * runner Node do Playwright, então não importa o router (arrastaria componentes
 * Vue); duplica o contrato aqui e o verifica contra o comportamento real do
 * guard — qualquer divergência vira achado `missing` (rota esperada que não
 * resolve) ou `permission` (rota protegida que passou).
 *
 * Rotas com parâmetro dinâmico (`/store/:id`, `/blog/:slug`, `/legal/:slug`)
 * ficam de fora: sem fixture de slug estável elas só produziriam 404.
 */
export type Role = 'visitor' | 'user' | 'operator' | 'admin'

/** Precisa de auth? Qual papel? Espelha `RouteAccessMeta` de routeGuard.ts. */
export type RouteAccess = 'public' | 'auth' | 'operator' | 'admin'

/** Flags de feature lidas de `GET /api/v1/features`. */
export type FlagMap = Record<string, boolean>

export interface RouteEntry {
  path: string
  access: RouteAccess
  /** Flag exigida pelo meta da rota; desligada ⇒ guard manda para a Landing. */
  featureFlag?: string
  /** Destino final quando a rota resolve (redirects declarados no router). */
  resolvesTo?: string
}

export const RECORDER_ROLES: Role[] = ['visitor', 'user', 'operator', 'admin']

export const ROUTES: RouteEntry[] = [
  { path: '/', access: 'public' },
  { path: '/login', access: 'public' },
  { path: '/register', access: 'public' },
  { path: '/forgot-password', access: 'public' },
  { path: '/store', access: 'public', featureFlag: 'store_enabled' },
  { path: '/store/cart', access: 'public', featureFlag: 'store_enabled' },
  { path: '/store/checkout', access: 'auth', featureFlag: 'store_enabled' },
  { path: '/store/orders', access: 'auth', featureFlag: 'store_enabled' },
  { path: '/blog', access: 'public', featureFlag: 'blog_enabled' },
  { path: '/linktree', access: 'public', featureFlag: 'linktree_enabled' },
  { path: '/brand-kit', access: 'public', featureFlag: 'brand_kit_enabled' },

  { path: '/user', access: 'auth', resolvesTo: '/user/profile' },
  { path: '/user/profile', access: 'auth' },
  { path: '/user/password', access: 'auth' },
  { path: '/user/cards', access: 'auth' },
  { path: '/user/orders', access: 'auth' },

  { path: '/operator', access: 'operator' },

  { path: '/admin', access: 'admin', resolvesTo: '/admin/users' },
  { path: '/admin/users', access: 'admin' },
  { path: '/admin/waitlist', access: 'admin' },
  { path: '/admin/features', access: 'admin' },
  { path: '/admin/banners', access: 'admin' },
  { path: '/admin/linktree', access: 'admin' },
  { path: '/admin/theme', access: 'admin' },
  { path: '/admin/email-groups', access: 'admin' },
  { path: '/admin/blog', access: 'admin' },
  { path: '/admin/jobs', access: 'admin' },
  { path: '/admin/tools', access: 'admin' },
  { path: '/admin/logs', access: 'admin' },
  { path: '/admin/audit', access: 'admin' },
  { path: '/admin/legal', access: 'admin' },
  { path: '/admin/security', access: 'admin' },
  { path: '/admin/config', access: 'admin' },
  { path: '/admin/products', access: 'admin' },
  { path: '/admin/orders', access: 'admin' },
  { path: '/admin/coupons', access: 'admin' },
  { path: '/admin/payments', access: 'admin' },
]

export interface Expectation {
  reachable: boolean
  /** Path onde o guard deve terminar. */
  path: string
}

function satisfiesRole(access: RouteAccess, role: Role): boolean {
  switch (access) {
    case 'public':
      return true
    case 'auth':
      return role !== 'visitor'
    case 'operator':
      return role === 'operator' || role === 'admin'
    case 'admin':
      return role === 'admin'
  }
}

/**
 * Reproduz a ordem de decisão de `evaluateRouteAccess`: flag ⇒ auth ⇒ papel.
 * Flag desligada e papel insuficiente caem na Landing (`/`); falta de sessão
 * cai no Login (`/login`).
 */
export function expectedDestination(entry: RouteEntry, role: Role, flags: FlagMap): Expectation {
  if (entry.featureFlag !== undefined && flags[entry.featureFlag] === false) {
    return { reachable: false, path: '/' }
  }
  if (entry.access !== 'public' && role === 'visitor') {
    return { reachable: false, path: '/login' }
  }
  if (!satisfiesRole(entry.access, role)) {
    return { reachable: false, path: '/' }
  }
  return { reachable: true, path: entry.resolvesTo ?? entry.path }
}

/** Converte o caminho (+query) de uma URL absoluta no path navegável. */
export function pathOfUrl(url: string): string {
  try {
    const parsed = new URL(url)
    return `${parsed.pathname}${parsed.search}`
  } catch {
    return url
  }
}

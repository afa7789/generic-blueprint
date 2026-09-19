import type { RouteLocationRaw } from 'vue-router'
import type { AccessContext } from './access'

/** Contrato declarativo de proteção de rota, lido de route.meta. */
export interface RouteAccessMeta {
  requiresAuth?: boolean
  /** Papel exigido; qualquer papel listado satisfaz a rota. */
  requiresRole?: string | string[]
  /** Flag(s) de feature que precisam estar ligadas. */
  featureFlag?: string | string[]
  /** Exige assinatura ativa ou saldo de créditos. */
  requiresEntitlement?: boolean
}

declare module 'vue-router' {
  interface RouteMeta extends RouteAccessMeta {}
}

export type RouteAccessDecision = true | RouteLocationRaw

const LOGIN: RouteLocationRaw = { name: 'Login' }
const DENIED: RouteLocationRaw = { name: 'Landing' }

function toArray(value: string | string[] | undefined): string[] {
  if (value === undefined) return []
  return Array.isArray(value) ? value : [value]
}

/**
 * Único ponto de decisão do guard. Retorna `true` para liberar ou o destino
 * do redirecionamento conforme auth/papel/flag/entitlement do meta.
 */
export function evaluateRouteAccess(meta: RouteAccessMeta, ctx: AccessContext): RouteAccessDecision {
  if (toArray(meta.featureFlag).some(key => !ctx.isFeatureEnabled(key))) return DENIED
  if (meta.requiresAuth && !ctx.isAuthenticated) return LOGIN

  const roles = toArray(meta.requiresRole)
  if (roles.length > 0 && !roles.some(role => ctx.roles.includes(role))) return DENIED

  if (meta.requiresEntitlement && !ctx.entitled) return DENIED

  return true
}

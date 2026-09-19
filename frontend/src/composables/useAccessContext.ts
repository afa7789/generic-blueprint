import { computed } from 'vue'
import type { AccessContext } from '../services/access'
import { rolesFor } from '../services/access'
import { entitlements, hasEntitlement } from '../services/entitlements'
import { isFeatureEnabled } from '../services/featureFlags'
import { useAuthStore } from '../stores/auth'

/**
 * Contexto de acesso reativo (sessão, papéis, flags, entitlement) para o que é
 * renderizado. Diferente do snapshot do guard de rota: a navegação precisa
 * reagir a login/logout e à chegada das flags.
 */
export function useAccessContext() {
  const auth = useAuthStore()

  return computed<AccessContext>(() => ({
    isAuthenticated: auth.isAuthenticated,
    roles: rolesFor(auth.user),
    isFeatureEnabled,
    entitled: hasEntitlement(entitlements),
  }))
}

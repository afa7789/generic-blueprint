import { reactive } from 'vue'

export interface Entitlements {
  subscriptionActive: boolean
  creditBalance: number
}

/**
 * Snapshot dos direitos do usuário. A fonte de verdade (login/billing) ainda não
 * existe no blueprint: quem a possuir chama setEntitlements().
 */
export const entitlements = reactive<Entitlements & { ready: boolean }>({
  subscriptionActive: false,
  creditBalance: 0,
  ready: false,
})

/** Assinatura ativa OU saldo de créditos libera a ação. */
export function hasEntitlement(state: Entitlements = entitlements): boolean {
  return state.subscriptionActive || state.creditBalance > 0
}

export function setEntitlements(state: Partial<Entitlements>): void {
  if (typeof state.subscriptionActive === 'boolean') entitlements.subscriptionActive = state.subscriptionActive
  if (typeof state.creditBalance === 'number') entitlements.creditBalance = state.creditBalance
  entitlements.ready = true
}

export function resetEntitlements(): void {
  entitlements.subscriptionActive = false
  entitlements.creditBalance = 0
  entitlements.ready = false
}

import { ref } from 'vue'
import { api } from './api'

export interface FeatureFlag {
  id: number
  key: string
  enabled: boolean
}

export const featureFlags = ref<FeatureFlag[]>([])

/**
 * true após a primeira resposta válida do backend. Enquanto false não existe
 * "último resultado bom": as flags são desconhecidas e resolvem fail-open.
 */
export const flagsLoaded = ref(false)

let inFlight: Promise<FeatureFlag[]> | null = null

export function fetchFeatureFlags(force = false): Promise<FeatureFlag[]> {
  if (inFlight) return inFlight
  if (!force && flagsLoaded.value) return Promise.resolve(featureFlags.value)

  inFlight = (async () => {
    try {
      const data = await api.get<FeatureFlag[]>('/api/v1/features')
      if (Array.isArray(data)) {
        featureFlags.value = data
        flagsLoaded.value = true
      }
    } catch (error) {
      // Falha de rede não bloqueia a renderização: mantém o último resultado bom.
      console.error('Failed to fetch feature flags:', error)
    }
    return featureFlags.value
  })().finally(() => {
    inFlight = null
  })

  return inFlight
}

export function setFeatureFlagEnabled(key: string, enabled: boolean) {
  const candidates = [key]
  if (!key.endsWith('_enabled')) {
    candidates.push(`${key}_enabled`)
  }

  const existing = featureFlags.value.find(flag => candidates.includes(flag.key))
  if (existing) {
    existing.enabled = enabled
    flagsLoaded.value = true
    return
  }

  featureFlags.value.push({
    id: Date.now(),
    key: key.endsWith('_enabled') ? key : `${key}_enabled`,
    enabled,
  })
  flagsLoaded.value = true
}

export function isFeatureEnabled(key: string): boolean {
  // Fail-open: sem resposta do backend não há dado para bloquear a ação.
  if (!flagsLoaded.value) return true

  // Support both exact key and short name (e.g. "store" matches "store_enabled")
  const flag = featureFlags.value.find(f => f.key === key || f.key === key + '_enabled')
  return flag?.enabled ?? false
}

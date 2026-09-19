import { describe, it, expect, vi, afterEach } from 'vitest'

import { useReducedMotion } from '../useReducedMotion'

type Listener = (event: MediaQueryListEvent) => void

function stubMatchMedia(initial: boolean) {
  const listeners = new Set<Listener>()
  const query = {
    matches: initial,
    media: '(prefers-reduced-motion: reduce)',
    addEventListener: (_type: string, listener: Listener) => listeners.add(listener),
    removeEventListener: (_type: string, listener: Listener) => listeners.delete(listener),
  }
  vi.stubGlobal('matchMedia', vi.fn(() => query))
  return {
    emit(matches: boolean) {
      query.matches = matches
      listeners.forEach(listener => listener({ matches } as MediaQueryListEvent))
    },
  }
}

describe('useReducedMotion — prefers-reduced-motion (FEAT-083)', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    document.documentElement.removeAttribute('data-reduced-motion')
  })

  it('espelha o media query em data-reduced-motion, reage à mudança e liga uma única vez', () => {
    const media = stubMatchMedia(true)
    const { reduced } = useReducedMotion()

    expect(reduced.value).toBe(true)
    expect(document.documentElement.dataset.reducedMotion).toBe('true')

    media.emit(false)
    expect(reduced.value).toBe(false)
    expect(document.documentElement.dataset.reducedMotion).toBe('false')

    // Segunda chamada compartilha o mesmo sinal e não registra outro listener.
    const second = useReducedMotion()
    expect(second.reduced.value).toBe(false)
    expect(vi.mocked(window.matchMedia)).toHaveBeenCalledTimes(1)
  })

  it('assume movimento permitido quando o ambiente não expõe matchMedia', async () => {
    // Carrega o módulo do zero: o bind é único por carga do módulo, então o
    // caso "sem matchMedia" só existe numa instância nova.
    vi.resetModules()
    vi.stubGlobal('matchMedia', undefined)

    const fresh = await import('../useReducedMotion')
    const { reduced } = fresh.useReducedMotion()

    expect(reduced.value).toBe(false)
    expect(document.documentElement.dataset.reducedMotion).toBe('false')
  })
})

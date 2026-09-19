import { ref } from 'vue'

const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'

const reduced = ref(false)

let bound = false

function apply(matches: boolean) {
  reduced.value = matches
  document.documentElement.setAttribute('data-reduced-motion', String(matches))
}

/**
 * Liga `prefers-reduced-motion` ao estado reativo uma única vez por carga.
 * Sem `matchMedia` (ambiente sem browser) assume movimento permitido, para que
 * a ausência do sinal nunca esconda conteúdo.
 */
export function bindReducedMotion() {
  if (bound) return
  bound = true

  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    apply(false)
    return
  }

  const query = window.matchMedia(REDUCED_MOTION_QUERY)
  apply(query.matches)
  query.addEventListener('change', event => apply(event.matches))
}

/**
 * Preferência de movimento reduzido. O mesmo sinal vale para CSS (media query)
 * e para JS: `<html data-reduced-motion>` é escrito aqui, então componentes que
 * animam com JS leem `reduced` em vez de reimplementar o media query.
 */
export function useReducedMotion() {
  bindReducedMotion()
  return { reduced }
}

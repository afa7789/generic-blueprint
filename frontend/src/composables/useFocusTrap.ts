import { onBeforeUnmount, watch, type Ref } from 'vue'

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

function focusableWithin(container: HTMLElement): HTMLElement[] {
  return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
    element => !element.hasAttribute('inert') && element.getAttribute('aria-hidden') !== 'true',
  )
}

/**
 * Prende o foco dentro de `container` enquanto ele existir, bloqueia o scroll
 * do body e devolve o foco ao elemento que estava ativo quando o container
 * apareceu. O background é marcado como `inert`, então nada fora do container
 * recebe foco nem clique.
 *
 * Use com um container que só existe enquanto a primitiva está aberta
 * (`v-if`): montar é abrir, desmontar é fechar.
 */
export function useFocusTrap(container: Ref<HTMLElement | null>, onEscape?: () => void) {
  let restoreTo: HTMLElement | null = null
  let previousOverflow = ''
  let background: HTMLElement | null = null

  function onKeydown(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      onEscape?.()
      return
    }
    if (event.key !== 'Tab' || !container.value) return

    const focusables = focusableWithin(container.value)
    if (focusables.length === 0) {
      event.preventDefault()
      container.value.focus()
      return
    }

    const first = focusables[0]
    const last = focusables[focusables.length - 1]
    const active = document.activeElement as HTMLElement | null
    const inside = active !== null && container.value.contains(active)

    if (!inside) {
      event.preventDefault()
      ;(event.shiftKey ? last : first).focus()
      return
    }
    if (event.shiftKey && active === first) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && active === last) {
      event.preventDefault()
      first.focus()
    }
  }

  function activate(element: HTMLElement) {
    restoreTo = document.activeElement instanceof HTMLElement ? document.activeElement : null
    previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'

    // O shell (ou qualquer irmão do overlay) fica inerte: sem foco, sem clique.
    const app = document.getElementById('app')
    if (app && !app.contains(element)) {
      app.setAttribute('inert', '')
      background = app
    }

    document.addEventListener('keydown', onKeydown, true)

    // `autofocus` na primitiva decide onde o foco começa; sem ele, o primeiro
    // elemento focável, e por último o próprio container (tabindex="-1").
    const preferred = element.querySelector<HTMLElement>('[autofocus]')
    const target = preferred ?? focusableWithin(element)[0] ?? element
    target.focus()
  }

  function deactivate() {
    document.removeEventListener('keydown', onKeydown, true)
    document.body.style.overflow = previousOverflow
    background?.removeAttribute('inert')
    background = null

    if (restoreTo && restoreTo.isConnected) {
      restoreTo.focus()
    }
    restoreTo = null
  }

  watch(
    container,
    element => {
      if (element) {
        activate(element)
      } else {
        deactivate()
      }
    },
    { flush: 'post' },
  )

  onBeforeUnmount(deactivate)
}

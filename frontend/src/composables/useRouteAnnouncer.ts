import { onBeforeUnmount, ref } from 'vue'
import { useRoute, useRouter, type RouteLocationNormalized } from 'vue-router'

/** Id canônico do `<main>`: o skip link e o anúncio de rota focam o mesmo alvo. */
export const MAIN_CONTENT_ID = 'main-content'

const APP_SUFFIX = 'Blueprint'

const announcement = ref('')

/** `StoreCart` → `Store cart`, para o título anunciado não ser um identificador. */
function humanize(name: string): string {
  const spaced = name.replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/[-_]+/g, ' ').trim()
  if (spaced === '') return APP_SUFFIX
  return spaced.charAt(0).toUpperCase() + spaced.slice(1).toLowerCase()
}

export function titleForRoute(route: RouteLocationNormalized): string {
  const name = typeof route.name === 'string' ? route.name : ''
  return name === '' ? APP_SUFFIX : humanize(name)
}

/** Move o foco para o `<main>` (tabindex="-1"), alvo do skip link e da troca de rota. */
export function focusMain() {
  document.getElementById(MAIN_CONTENT_ID)?.focus()
}

function setDocumentTitle(route: RouteLocationNormalized): string {
  const title = titleForRoute(route)
  document.title = `${title} · ${APP_SUFFIX}`
  return title
}

/**
 * Foco e anúncio na troca de rota: o título vira `document.title` e o texto da
 * live region, e o foco vai para o `<main>` para que o teclado continue do
 * conteúdo, não do topo da navegação.
 *
 * A primeira navegação resolvida é a carga da página: o título sincroniza, mas
 * o foco não se move e nada é anunciado — o browser já entrega o documento no
 * topo e o leitor de tela já o lê.
 */
export function useRouteAnnouncer() {
  const route = useRoute()
  const router = useRouter()
  setDocumentTitle(route)

  let loaded = false
  const stop = router.afterEach(to => {
    const title = setDocumentTitle(to)
    if (!loaded) {
      loaded = true
      return
    }
    announcement.value = title
    focusMain()
  })

  onBeforeUnmount(stop)

  return { announcement }
}

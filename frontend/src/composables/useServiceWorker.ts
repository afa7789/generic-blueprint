import { ref } from 'vue'

const needsUpdate = ref(false)

let watching = false

/**
 * O plugin registra o service worker com `registerType: 'autoUpdate'` (vite.config.ts),
 * que injeta `skipWaiting` + `clientsClaim`: o SW novo assume o controle sozinho e não
 * existe evento de "atualização disponível" para escutar. O sinal é o `controllerchange`
 * — a página aberta continua servida pelo bundle antigo, e o reload é a única ação que
 * traz os assets novos.
 *
 * Só conta como atualização quem já estava controlado ao montar: sem controller, o
 * primeiro `controllerchange` é a instalação inicial e não há versão antiga em uso.
 * A inscrição é única por carga do módulo (remontagem/HMR não duplica o listener).
 */
function watchForUpdates() {
  if (watching || typeof navigator === 'undefined' || !navigator.serviceWorker) return

  watching = true
  const controlled = Boolean(navigator.serviceWorker.controller)

  navigator.serviceWorker.addEventListener('controllerchange', () => {
    if (controlled) needsUpdate.value = true
  })
}

export function useServiceWorker() {
  watchForUpdates()

  function updateApp() {
    window.location.reload()
  }

  return { needsUpdate, updateApp }
}

import { ref } from 'vue'

export interface PromiseDialogOptions {
  title: string
  message: string
  confirmLabel?: string
  cancelLabel?: string
  tone?: 'default' | 'danger'
}

const request = ref<PromiseDialogOptions | null>(null)

let settle: ((confirmed: boolean) => void) | null = null

/**
 * Abre o diálogo e resolve a promise com a decisão do usuário: `true` ao
 * confirmar, `false` ao cancelar, fechar no Escape, clicar no backdrop ou
 * pedir outro diálogo por cima. Um diálogo por vez — a instância única é
 * montada pelo shell (`ConfirmDialog.vue`).
 */
export function confirmDialog(options: PromiseDialogOptions): Promise<boolean> {
  settle?.(false)
  request.value = options
  return new Promise<boolean>(resolve => {
    settle = resolve
  })
}

/** Fecha o diálogo pendente com a decisão recebida. Sem diálogo aberto é no-op. */
export function resolveDialog(confirmed: boolean) {
  const pending = settle
  settle = null
  request.value = null
  pending?.(confirmed)
}

export function usePromiseDialog() {
  return { request, confirm: confirmDialog, resolve: resolveDialog }
}

import { describe, it, expect, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import type { ComponentPublicInstance } from 'vue'

import ConfirmDialog from '../ConfirmDialog.vue'
import { confirmDialog } from '../../../composables/usePromiseDialog'

let wrapper: VueWrapper<ComponentPublicInstance> | null = null
let opener: HTMLButtonElement

function dialog() {
  return document.querySelector<HTMLElement>('[data-testid="promise-dialog"]')
}

function button(testId: string) {
  return document.querySelector<HTMLButtonElement>(`[data-testid="${testId}"]`)!
}

function mountDialog() {
  opener = document.createElement('button')
  opener.textContent = 'logout'
  document.body.appendChild(opener)
  opener.focus()

  wrapper = mount(ConfirmDialog, { attachTo: document.body })
  return wrapper
}

/** Abre o diálogo e devolve a promise sem esperá-la: o teste decide a resposta. */
async function openDialog() {
  const answer = confirmDialog({ title: 'Log out?', message: 'The session ends now.', confirmLabel: 'Log out', tone: 'danger' })
  await flushPromises()
  return { answer }
}

describe('ConfirmDialog — diálogo por promise (FEAT-085)', () => {
  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
    document.body.innerHTML = ''
    document.body.style.overflow = ''
  })

  it('resolve true ao confirmar e deleta o diálogo do DOM', async () => {
    mountDialog()
    const { answer } = await openDialog()

    expect(dialog()!.getAttribute('role')).toBe('alertdialog')
    expect(dialog()!.getAttribute('aria-modal')).toBe('true')
    expect(dialog()!.textContent).toContain('Log out?')
    expect(dialog()!.getAttribute('aria-describedby')).toBe(document.querySelector('p')!.getAttribute('id'))
    expect(document.body.style.overflow).toBe('hidden')

    button('promise-dialog-confirm').click()
    await flushPromises()

    await expect(answer).resolves.toBe(true)
    expect(dialog()).toBeNull()
    expect(document.body.style.overflow).toBe('')
  })

  it('começa o foco no cancelar: a decisão perigosa não é o padrão', async () => {
    mountDialog()
    await openDialog()

    expect(document.activeElement).toBe(button('promise-dialog-cancel'))

    // Tab circula dentro do diálogo e não escapa para o background.
    button('promise-dialog-confirm').focus()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }))
    expect(document.activeElement).toBe(button('promise-dialog-cancel'))
  })

  it('resolve false no Escape, no cancelar e no clique fora, devolvendo o foco', async () => {
    mountDialog()

    const { answer: escaped } = await openDialog()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await flushPromises()
    await expect(escaped).resolves.toBe(false)
    expect(document.activeElement).toBe(opener)

    const { answer: cancelled } = await openDialog()
    button('promise-dialog-cancel').click()
    await flushPromises()
    await expect(cancelled).resolves.toBe(false)

    const { answer: dismissed } = await openDialog()
    document.querySelector<HTMLElement>('.dialog-backdrop')!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    await expect(dismissed).resolves.toBe(false)
    expect(dialog()).toBeNull()
  })

  it('cancela o diálogo anterior quando outro é pedido por cima', async () => {
    mountDialog()

    const { answer: first } = await openDialog()
    const { answer: second } = await openDialog()

    await expect(first).resolves.toBe(false)
    expect(dialog()!.textContent).toContain('Log out?')

    button('promise-dialog-confirm').click()
    await flushPromises()
    await expect(second).resolves.toBe(true)
  })
})

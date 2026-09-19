<script setup lang="ts">
import { ref } from 'vue'
import DrawerPanel from '../components/common/DrawerPanel.vue'
import ComboBox from '../components/common/ComboBox.vue'
import DropdownMenu from '../components/common/DropdownMenu.vue'
import { confirmDialog } from '../composables/usePromiseDialog'
import { useReducedMotion } from '../composables/useReducedMotion'

/**
 * Vitrine das primitivas acessíveis (FEAT-085). Não é uma feature de produto:
 * é a superfície estável onde cada primitiva fica montada e verificável por
 * teclado, leitor de tela e e2e — o consumidor real de cada uma é o shell ou
 * outro componente.
 */
const drawerOpen = ref(false)
const status = ref<string | null>(null)
const lastAction = ref('')
const { reduced } = useReducedMotion()

const statusOptions = [
  { value: 'draft', label: 'Draft' },
  { value: 'review', label: 'In review' },
  { value: 'published', label: 'Published' },
]

const menuItems = [
  { key: 'duplicate', label: 'Duplicate' },
  { key: 'archive', label: 'Archive' },
  { key: 'delete', label: 'Delete', disabled: true },
]

async function askPublish() {
  const confirmed = await confirmDialog({
    title: 'Publish this post?',
    message: 'A publicação fica visível para todo mundo. A ação não pode ser desfeita.',
    confirmLabel: 'Publish',
    cancelLabel: 'Keep draft',
    tone: 'danger',
  })
  lastAction.value = confirmed ? 'confirmed' : 'cancelled'
}
</script>

<template>
  <div class="showcase" data-testid="a11y-showcase">
    <h1 class="showcase-title">Accessible primitives</h1>
    <p class="showcase-note">
      Reduced motion:
      <strong data-testid="a11y-showcase-reduced-motion">{{ reduced ? 'on' : 'off' }}</strong>
    </p>

    <section class="showcase-block">
      <h2>Drawer</h2>
      <button type="button" class="showcase-button u-focus-ring" data-testid="a11y-showcase-drawer-open" @click="drawerOpen = true">
        Open drawer
      </button>
      <DrawerPanel :open="drawerOpen" title="Drawer" @close="drawerOpen = false">
        <p>Foco preso, scroll do body travado e foco devolvido ao fechar.</p>
        <button type="button" class="showcase-button u-focus-ring">First control</button>
        <button type="button" class="showcase-button u-focus-ring">Last control</button>
      </DrawerPanel>
    </section>

    <section class="showcase-block">
      <h2>Combobox</h2>
      <ComboBox v-model="status" :options="statusOptions" label="Post status" placeholder="Pick a status" />
      <p data-testid="a11y-showcase-combobox-value">Selected: {{ status ?? 'none' }}</p>
    </section>

    <section class="showcase-block">
      <h2>Dropdown</h2>
      <DropdownMenu label="Post actions" :items="menuItems" @select="key => (lastAction = key)" />
      <p data-testid="a11y-showcase-dropdown-value">Last action: {{ lastAction || 'none' }}</p>
    </section>

    <section class="showcase-block">
      <h2>Promise dialog</h2>
      <button type="button" class="showcase-button u-focus-ring" data-testid="a11y-showcase-dialog-open" @click="askPublish">
        Publish…
      </button>
      <p data-testid="a11y-showcase-dialog-result">Result: {{ lastAction || 'none' }}</p>
    </section>
  </div>
</template>

<style scoped>
.showcase {
  display: flex;
  flex-direction: column;
  gap: var(--space-6);
  max-width: 40rem;
  margin: 0 auto;
  padding: var(--space-8) var(--space-4);
  text-align: start;
  color: var(--color-text);
  font-family: var(--font-sans);
}

.showcase-title {
  margin: 0;
  font-family: var(--font-heading);
  font-size: var(--font-size-2xl);
  color: var(--color-text-heading);
}

.showcase-note {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--font-size-sm);
}

.showcase-block {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-lg);
  background: var(--color-surface-raised);
}

.showcase-block h2 {
  margin: 0;
  font-family: var(--font-heading);
  font-size: var(--font-size-lg);
  color: var(--color-text-heading);
}

.showcase-button {
  align-self: flex-start;
  min-height: 28px;
  padding: var(--space-2) var(--space-4);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--color-text-heading);
  font-size: var(--font-size-sm);
  cursor: pointer;
}
</style>

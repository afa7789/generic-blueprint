<script setup lang="ts">
import { useServiceWorker } from '../../composables/useServiceWorker'

// O composable inscreve o listener do service worker: este é o único consumidor do
// estado e o componente fica montado durante toda a sessão autenticada.
const { needsUpdate, updateApp } = useServiceWorker()
</script>

<template>
  <button v-if="needsUpdate" type="button" class="update-toast" @click="updateApp">
    New version available — click to refresh
  </button>
</template>

<style scoped>
.update-toast {
  position: fixed;
  bottom: 24px;
  left: 50%;
  transform: translateX(-50%);
  background: var(--color-accent);
  color: var(--color-text-on-accent);
  padding: 12px 24px;
  border: none;
  border-radius: 8px;
  font-family: inherit;
  font-size: 14px;
  font-weight: 500;
  cursor: pointer;
  box-shadow: var(--shadow-md);
  z-index: 9999;
  white-space: nowrap;
}

.update-toast:focus-visible {
  outline: var(--focus-ring);
  outline-offset: var(--focus-ring-offset);
}
</style>

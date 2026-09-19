<template>
  <div class="admin-layout">
    <!-- Token lint exemption: the sidebar toggle renders the hamburger glyph
         U+2630 as a numeric character reference, not a colour — the hex rule
         matches its digits. Declared residual. -->
    <button class="sidebar-toggle" @click="sidebarOpen = !sidebarOpen" aria-label="Toggle sidebar">
      &#9776;
    </button>
    <aside class="sidebar" :class="{ open: sidebarOpen }">
      <nav>
        <template v-for="section in sections" :key="section.title">
          <h3>{{ section.title }}</h3>
          <router-link
            v-for="item in section.items"
            :key="item.to"
            :to="item.to"
            @click="sidebarOpen = false"
          >
            <i :class="item.icon"></i> {{ item.label }}
          </router-link>
        </template>
      </nav>
    </aside>
    <main class="admin-main">
      <router-view />
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { fetchFeatureFlags } from '../../services/featureFlags'
import { adminNav, visibleNavSections } from '../../services/navigation'
import { useAccessContext } from '../../composables/useAccessContext'

const sidebarOpen = ref(false)
const accessContext = useAccessContext()
const sections = computed(() => visibleNavSections(adminNav, accessContext.value))

onMounted(async () => {
  await fetchFeatureFlags()
})
</script>

<style scoped>
.admin-layout {
  display: flex;
  min-height: 100svh;
  text-align: left;
}

.sidebar {
  width: 200px;
  flex-shrink: 0;
  border-right: 1px solid var(--color-border);
  padding: 24px 0;
  background: var(--color-surface);
}

.sidebar nav {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 0 16px;
}

.sidebar nav h3 {
  font-size: 11px;
  text-transform: uppercase;
  letter-spacing: 0.08em;
  color: var(--color-text);
  margin: 0 0 12px;
  padding: 0;
}

.sidebar nav a {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border-radius: 6px;
  color: var(--color-text);
  text-decoration: none;
  font-size: 14px;
  transition: background 0.15s, color 0.15s;
}

.sidebar nav a i {
  width: 16px;
  text-align: center;
  font-size: 13px;
  opacity: 0.7;
}

.sidebar nav a.router-link-active i {
  opacity: 1;
}

.sidebar nav a:hover {
  background: var(--color-surface-sunken);
  color: var(--color-text-heading);
}

.sidebar nav a.router-link-active {
  background: var(--color-accent-bg);
  color: var(--color-accent);
  font-weight: 500;
}

.admin-main {
  flex: 1;
  padding: 32px;
  overflow-x: auto;
}

.sidebar-toggle {
  display: none;
  position: fixed;
  top: 12px;
  left: 12px;
  z-index: 100;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: 6px;
  padding: 6px 10px;
  cursor: pointer;
  font-size: 18px;
  color: var(--color-text-heading);
}

@media (max-width: 768px) {
  .sidebar-toggle {
    display: block;
  }

  .sidebar {
    position: fixed;
    top: 0;
    left: 0;
    height: 100%;
    z-index: 99;
    transform: translateX(-100%);
    transition: transform 0.2s;
    box-shadow: var(--shadow-md);
    padding-top: 56px;
  }

  .sidebar.open {
    transform: translateX(0);
  }

  .admin-main {
    padding: 16px;
    padding-top: 52px;
  }
}
</style>

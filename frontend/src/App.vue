<script setup lang="ts">
import { RouterView } from 'vue-router'
import DynamicFooter from './components/common/DynamicFooter.vue'
import UpdateToast from './components/common/UpdateToast.vue'
import AccessibilityBar from './components/common/AccessibilityBar.vue'
import PwaInstallPrompt from './components/common/PwaInstallPrompt.vue'
import ConfirmDialog from './components/common/ConfirmDialog.vue'
import { useAuthStore } from './stores/auth'
import { useRoute, useRouter } from 'vue-router'
import { useTheme } from './composables/useTheme'
import { useAccessibility } from './composables/useAccessibility'
import { computed, onMounted } from 'vue'
import { loadSiteModules } from './services/siteModules'
import { flagsLoaded } from './services/featureFlags'
import { mainNav, visibleNavItems } from './services/navigation'
import { useAccessContext } from './composables/useAccessContext'
import { MAIN_CONTENT_ID, focusMain, useRouteAnnouncer } from './composables/useRouteAnnouncer'
import { useReducedMotion } from './composables/useReducedMotion'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
/**
 * Rota pública (viewer token-gated): a credencial é o token da URL, então a
 * página roda fora do shell autenticado — sem top-nav, rodapé, barra de
 * acessibilidade ou convite de instalação.
 */
const isPublicView = computed(() => route.meta.public === true)
const { loadTheme } = useTheme()
loadTheme()
const { init } = useAccessibility()
init()
// `data-reduced-motion` em <html> e a media query em CSS saem do mesmo sinal.
useReducedMotion()
const { announcement } = useRouteAnnouncer()

const accessContext = useAccessContext()
// O top-nav renderiza acima do guard de rota: enquanto as flags são desconhecidas
// o fail-open vale para ações, não para anunciar um módulo que pode estar desligado.
const mainNavItems = computed(() =>
  flagsLoaded.value ? visibleNavItems(mainNav, accessContext.value) : []
)

onMounted(() => {
  loadSiteModules()
})

async function logout() {
  await auth.logout()
  router.push('/')
}

/**
 * `aria-current` para um link de navegação: `page` na rota exata e `true` na
 * seção que contém a rota atual (o RouterLink só marca o caso exato, então uma
 * rota filha deixaria a navegação sem indicação).
 */
function currentNavValue(to: string): 'page' | 'true' | undefined {
  if (route.path === to) return 'page'
  return route.path.startsWith(`${to}/`) ? 'true' : undefined
}
</script>

<template>
  <div class="app-shell">
    <!-- Primeiro focável do documento: o primeiro Tab do teclado alcança o
         conteúdo sem atravessar a navegação. -->
    <a class="skip-link" href="#main-content" data-testid="app-skip-link" @click="focusMain">
      Skip to content
    </a>
    <nav v-if="!isPublicView" class="top-nav" aria-label="Main">
      <router-link to="/" class="top-nav-brand" :aria-current="currentNavValue('/')">
        <img src="/inverted-icon.svg" alt="Blueprint" class="brand-logo" />
        <span class="brand-name">Blueprint</span>
      </router-link>
      <div class="top-nav-center">
        <router-link v-for="item in mainNavItems" :key="item.to" :to="item.to" :aria-current="currentNavValue(item.to)">
          <i :class="item.icon"></i> {{ item.label }}
        </router-link>
      </div>
      <div class="top-nav-right">
        <template v-if="auth.isAuthenticated">
          <router-link to="/user" :aria-current="currentNavValue('/user')"><i class="fas fa-user"></i> My Account</router-link>
          <router-link v-if="auth.isAdmin" to="/admin" :aria-current="currentNavValue('/admin')"><i class="fas fa-gauge-high"></i> Admin</router-link>
          <button class="nav-btn" @click="logout"><i class="fas fa-right-from-bracket"></i> Logout</button>
        </template>
        <template v-else>
          <router-link to="/login" :aria-current="currentNavValue('/login')"><i class="fas fa-right-to-bracket"></i> Login</router-link>
        </template>
      </div>
    </nav>
    <main :id="MAIN_CONTENT_ID" tabindex="-1">
      <RouterView />
    </main>
    <!-- Live region de rota: o título da nova página é anunciado sem mover o
         foco do usuário para fora do conteúdo. -->
    <div class="sr-only" role="status" aria-live="polite" aria-atomic="true" data-testid="route-announcer">{{ announcement }}</div>
    <DynamicFooter v-if="!isPublicView" />
    <UpdateToast v-if="!isPublicView" />
    <AccessibilityBar v-if="!isPublicView" />
    <PwaInstallPrompt v-if="!isPublicView" />
    <ConfirmDialog />
  </div>
</template>

<style scoped>
.top-nav {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 16px;
  border-bottom: 1px solid var(--color-border);
  background: var(--color-surface);
}

.top-nav-brand {
  display: flex;
  align-items: center;
  gap: 8px;
  text-decoration: none;
}

.brand-logo {
  height: 18px;
  width: auto;
}

.brand-name {
  font-size: 15px;
  font-weight: 600;
  color: var(--color-text-heading);
  letter-spacing: -0.3px;
}

.top-nav-center {
  display: flex;
  align-items: center;
  gap: 16px;
}

.top-nav-center a {
  font-size: 13px;
  color: var(--color-text);
  text-decoration: none;
  font-weight: 500;
}

.top-nav-center a:hover {
  color: var(--color-accent);
}

.top-nav-right {
  display: flex;
  align-items: center;
  gap: 12px;
}

.top-nav-right a {
  font-size: 13px;
  color: var(--color-text);
  text-decoration: none;
}

.top-nav-right a:hover {
  color: var(--color-text-heading);
}

.nav-btn {
  background: none;
  border: none;
  font-size: 13px;
  color: var(--color-text);
  cursor: pointer;
  padding: 0;
}

.nav-btn:hover {
  color: var(--color-text-heading);
}

/* The app root. The mount container in index.html keeps id="app" for main.ts;
   a second element carrying that id is invalid HTML and makes every locator
   ambiguous. */
.app-shell {
  width: 1126px;
  max-width: 100%;
  margin: 0 auto;
  text-align: center;
  border-inline: 1px solid var(--color-border);
  min-height: 100svh;
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
}

main {
  flex: 1;
  display: flex;
  flex-direction: column;
}

main:focus-visible {
  outline: var(--focus-ring);
  outline-offset: calc(-1 * var(--focus-ring-offset));
}

/* Skip link: fora do fluxo visual até receber foco pelo teclado. */
.skip-link {
  position: absolute;
  inset-inline-start: var(--space-3);
  inset-block-start: calc(-1 * var(--space-12));
  z-index: 1200;
  padding: var(--space-2) var(--space-4);
  border: 1px solid var(--color-accent-border);
  border-end-start-radius: var(--radius-md);
  border-end-end-radius: var(--radius-md);
  background: var(--color-surface-raised);
  color: var(--color-accent);
  font-family: var(--font-sans);
  font-size: var(--font-size-sm);
  text-decoration: none;
}

.skip-link:focus {
  inset-block-start: 0;
}

/* Visível só para leitores de tela: usado pela live region de rota. */
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  margin: -1px;
  padding: 0;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
  border: 0;
}
</style>

<style>
/*
 * Movimento reduzido (FEAT-083): a media query é a fonte de verdade para CSS,
 * e `[data-reduced-motion='true']` — escrito por useReducedMotion — repete a
 * regra para quem anima por JS e para navegadores que não expõem o query.
 */
@media (prefers-reduced-motion: reduce) {
  *,
  *::before,
  *::after {
    animation-duration: 0.01ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0.01ms !important;
    scroll-behavior: auto !important;
  }
}

[data-reduced-motion='true'] *,
[data-reduced-motion='true'] *::before,
[data-reduced-motion='true'] *::after {
  animation-duration: 0.01ms !important;
  animation-iteration-count: 1 !important;
  transition-duration: 0.01ms !important;
  scroll-behavior: auto !important;
}
</style>


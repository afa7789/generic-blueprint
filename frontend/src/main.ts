import { createApp } from 'vue'
import { createPinia } from 'pinia'
import '@fortawesome/fontawesome-free/css/all.min.css'
import './style.css'
import App from './App.vue'
import router from './router'
import { useAuthStore } from './stores/auth'
import { installRequestIdPropagation } from './services/requestId'

declare global {
  interface Window {
    /** SHA do bundle, comparado com /version do backend pelo painel admin. */
    __BP_FRONTEND_SHA__?: string
  }
}

// Correlação ponta a ponta: toda requisição leva um X-Request-ID que o backend
// preserva, ecoa na resposta e grava no log da requisição.
installRequestIdPropagation()

// SHA do build do frontend, injetado via VITE_GIT_SHA; "unknown" quando o
// build não recebeu a variável.
const frontendSha = (import.meta.env.VITE_GIT_SHA as string | undefined) ?? 'unknown'
window.__BP_FRONTEND_SHA__ = frontendSha

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.mount('#app')

const auth = useAuthStore()
auth.fetchMe()

/// <reference types="vitest/config" />
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createServer, defineConfig } from 'vite'
import type { Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'
import { VitePWA } from 'vite-plugin-pwa'
import { Window } from 'happy-dom'

const frontendDir = dirname(fileURLToPath(import.meta.url))

/** Origem usada em canonical/OG/JSON-LD. Sobrescreva VITE_SITE_URL no build de produção. */
const SITE_URL = (process.env.VITE_SITE_URL || 'http://localhost:5173').replace(/\/+$/, '')
const SITE_NAME = 'Blueprint'

function readCommitSha(): string {
  if (process.env.VITE_COMMIT_SHA) return process.env.VITE_COMMIT_SHA.slice(0, 12)
  try {
    return execFileSync('git', ['rev-parse', '--short', 'HEAD'], { cwd: frontendDir, encoding: 'utf8' }).trim()
  } catch {
    return 'unknown'
  }
}

const COMMIT_SHA = readCommitSha()

interface PrerenderRoute {
  path: string
  title: string
  description: string
}

/**
 * Allowlist de rotas públicas pré-renderizadas (marketing + auth).
 *
 * Ficam de fora as rotas autenticadas (`/admin`, `/user`, `/operator`), cujo HTML
 * seria o de um visitante deslogado, e as que montam o corpo a partir do backend
 * (`/blog`, `/blog/:slug`, `/store`, `/store/:id`, `/legal/:slug`), que sairiam
 * vazias ou com skeleton. Elas continuam no shell SPA.
 */
const PRERENDER_ROUTES: PrerenderRoute[] = [
  {
    path: '/',
    title: 'Blueprint — The Starter Kit for Modern Services',
    description:
      'Full-stack foundation with Go + Vue 3: landing page, admin panel, e-commerce, payments, blog, health monitoring, and production-grade deployment — all in one kit.',
  },
  {
    path: '/login',
    title: 'Sign in · Blueprint',
    description: 'Sign in to your Blueprint account to track orders, manage cards and update your profile.',
  },
  {
    path: '/register',
    title: 'Create account · Blueprint',
    description: 'Create a Blueprint account to check out faster, follow your orders and manage your profile.',
  },
  {
    path: '/forgot-password',
    title: 'Reset password · Blueprint',
    description: 'Request a Blueprint password reset link by email.',
  },
]

const SEO_START = '<!-- seo:start -->'
const SEO_END = '<!-- seo:end -->'
/** Ponto de montagem do shell; também é onde o HTML pré-renderizado é injetado. */
const APP_MOUNT = '<div id="app"></div>'

function escapeHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

function structuredData(route: PrerenderRoute): string {
  if (route.path === '/') {
    return JSON.stringify({
      '@context': 'https://schema.org',
      '@graph': [
        { '@type': 'WebSite', name: SITE_NAME, url: SITE_URL },
        { '@type': 'Organization', name: SITE_NAME, url: SITE_URL, logo: `${SITE_URL}/icon.png` },
      ],
    })
  }
  return JSON.stringify({
    '@context': 'https://schema.org',
    '@type': 'WebPage',
    name: route.title,
    description: route.description,
    url: `${SITE_URL}${route.path}`,
    isPartOf: { '@type': 'WebSite', name: SITE_NAME, url: SITE_URL },
  })
}

/** Meta tags de uma rota: title, description, canonical, OG, Twitter e JSON-LD. */
function seoHead(route: PrerenderRoute): string {
  const title = escapeHtml(route.title)
  const description = escapeHtml(route.description)
  const url = `${SITE_URL}${route.path}`
  const image = `${SITE_URL}/banner.png`
  return [
    `<title>${title}</title>`,
    `<meta name="description" content="${description}" />`,
    `<link rel="canonical" href="${url}" />`,
    `<meta name="robots" content="index, follow" />`,
    `<meta name="commit-sha" content="${COMMIT_SHA}" />`,
    `<meta property="og:type" content="website" />`,
    `<meta property="og:site_name" content="${SITE_NAME}" />`,
    `<meta property="og:title" content="${title}" />`,
    `<meta property="og:description" content="${description}" />`,
    `<meta property="og:url" content="${url}" />`,
    `<meta property="og:image" content="${image}" />`,
    `<meta name="twitter:card" content="summary_large_image" />`,
    `<meta name="twitter:title" content="${title}" />`,
    `<meta name="twitter:description" content="${description}" />`,
    `<meta name="twitter:image" content="${image}" />`,
    `<script type="application/ld+json">${structuredData(route)}</script>`,
  ].join('\n    ')
}

/** Injeta o head da rota e o HTML renderizado no shell já construído pelo Vite. */
function buildPage(shell: string, route: PrerenderRoute, appHtml: string): string {
  const start = shell.indexOf(SEO_START)
  const end = shell.indexOf(SEO_END)
  if (start < 0 || end < start) {
    throw new Error(`[prerender] index.html must keep the ${SEO_START} / ${SEO_END} markers`)
  }
  const withHead = `${shell.slice(0, start)}${SEO_START}\n    ${seoHead(route)}\n    ${SEO_END}${shell.slice(end + SEO_END.length)}`

  const mount = withHead.indexOf(APP_MOUNT)
  if (mount < 0) {
    throw new Error(`[prerender] index.html must keep the ${APP_MOUNT} mount point`)
  }
  // O root de App.vue também é `#app`: descartamos esse wrapper para não emitir
  // dois elementos com o mesmo id — o shell fornece o elemento de montagem.
  // Se o root de App.vue deixar de carregar o id, o HTML entra como está (div
  // aninhada é válida e o mount do cliente limpa o container antes de renderizar).
  const root = /^<div id="app"[^>]*>/.exec(appHtml)
  const inner = root && appHtml.endsWith('</div>') ? appHtml.slice(root[0].length, -'</div>'.length) : appHtml
  return `${withHead.slice(0, mount)}<div id="app">${inner}</div>${withHead.slice(mount + APP_MOUNT.length)}`
}

const VIRTUAL_ENTRY = 'virtual:blueprint-prerender-entry'

/**
 * Entry de SSR mantida no próprio config: renderiza o app real (mesmo router,
 * mesmos guards) para uma rota e devolve o HTML sem JS.
 */
const VIRTUAL_ENTRY_CODE = `
import { createSSRApp } from 'vue'
import { createPinia } from 'pinia'
import { renderToString } from '@vue/server-renderer'
import App from '/src/App.vue'
import router from '/src/router/index.ts'

export async function renderRoute(path) {
  const app = createSSRApp(App)
  app.use(createPinia())
  app.use(router)
  await router.push(path)
  await router.isReady()
  return await renderToString(app)
}
`

function prerenderEntry(): Plugin {
  const resolved = `\0${VIRTUAL_ENTRY}`
  return {
    name: 'blueprint:prerender-entry',
    resolveId(id) {
      return id === VIRTUAL_ENTRY ? resolved : null
    },
    load(id) {
      return id === resolved ? VIRTUAL_ENTRY_CODE : null
    },
  }
}

interface DomEnvironment {
  restore(): void
}

/**
 * O SSR roda fora do browser, mas composables leem `localStorage` no topo do
 * módulo e `document.documentElement` no setup. O happy-dom (já usado pelos
 * testes) fornece esses globais; eles são removidos ao final do render.
 * `fetch` falha de propósito: o prerender é hermético, sem backend.
 */
function installBrowserGlobals(): DomEnvironment {
  const win = new Window({ url: `${SITE_URL}/` })
  const values: Record<string, unknown> = {
    window: win,
    document: win.document,
    localStorage: win.localStorage,
    // vue-router resolve history base a partir dos globais `location`/`history`.
    location: win.location,
    history: win.history,
    fetch: () => Promise.reject(new Error('prerender: network disabled')),
  }
  const saved = new Map<string, PropertyDescriptor | undefined>()
  for (const [key, value] of Object.entries(values)) {
    saved.set(key, Object.getOwnPropertyDescriptor(globalThis, key))
    Object.defineProperty(globalThis, key, { value, writable: true, configurable: true })
  }
  return {
    restore() {
      for (const [key, descriptor] of saved) {
        if (descriptor) Object.defineProperty(globalThis, key, descriptor)
        else Reflect.deleteProperty(globalThis, key)
      }
    },
  }
}

/**
 * FEAT-090: pré-renderiza as rotas da allowlist depois que o bundle cliente é
 * escrito (writeBundle) e antes do closeBundle do Workbox (que faz o glob do
 * outDir), então o precache PWA enxerga as páginas geradas. O `/` sobrescreve o
 * próprio index.html — as demais viram `<rota>/index.html`.
 */
function prerenderPublicRoutes(): Plugin {
  let outDir = ''
  return {
    name: 'blueprint:prerender-public-routes',
    apply: 'build',
    configResolved(config) {
      outDir = resolve(config.root, config.build.outDir)
    },
    async writeBundle() {
      const shellPath = join(outDir, 'index.html')
      if (!existsSync(shellPath)) return
      const shell = readFileSync(shellPath, 'utf8')
      const server = await createServer({
        configFile: false,
        root: frontendDir,
        logLevel: 'warn',
        appType: 'custom',
        server: { middlewareMode: true },
        define: { __COMMIT_SHA__: JSON.stringify(COMMIT_SHA) },
        plugins: [vue(), prerenderEntry()],
      })
      const dom = installBrowserGlobals()
      try {
        const mod = await server.ssrLoadModule(VIRTUAL_ENTRY)
        const renderRoute = mod.renderRoute
        if (typeof renderRoute !== 'function') {
          throw new Error(`[prerender] ${VIRTUAL_ENTRY} did not export renderRoute`)
        }
        console.log(`[prerender] renderizando ${PRERENDER_ROUTES.length} rotas públicas sem backend`)
        const emitted: string[] = []
        for (const route of PRERENDER_ROUTES) {
          const appHtml = await renderRoute(route.path)
          const fileName = route.path === '/' ? 'index.html' : `${route.path.slice(1)}/index.html`
          const target = join(outDir, fileName)
          mkdirSync(dirname(target), { recursive: true })
          writeFileSync(target, buildPage(shell, route, appHtml))
          emitted.push(fileName)
        }
        writeFileSync(
          join(outDir, 'version.json'),
          `${JSON.stringify({ commit: COMMIT_SHA, builtAt: new Date().toISOString(), prerendered: emitted }, null, 2)}\n`,
        )
        console.log(`[prerender] commit ${COMMIT_SHA} → ${emitted.join(', ')}`)
      } finally {
        dom.restore()
        await server.close()
      }
    },
  }
}

/** FEAT-091: nenhum artefato de teste entra no bundle de produção. */
function excludeDevArtifacts(): Plugin {
  const devArtifact = /(^|[/\\])(__tests__|__mocks__)[/\\]|\.(spec|test)\.[cm]?[jt]sx?$/
  const prefix = '\0blueprint-excluded-dev-artifact:'
  return {
    name: 'blueprint:exclude-dev-artifacts',
    apply: 'build',
    enforce: 'pre',
    resolveId(source) {
      return devArtifact.test(source) ? `${prefix}${source}` : null
    },
    load(id) {
      return id.startsWith(prefix) ? 'export default {}' : null
    },
  }
}

export default defineConfig({
  server: {
    host: '0.0.0.0',
    allowedHosts: true,
  },
  test: {
    environment: 'happy-dom',
    globals: true,
    exclude: ['node_modules/**', 'dist/**'],
    coverage: {
      provider: 'v8',
      thresholds: { lines: 60, statements: 60, functions: 60, branches: 55 },
    },
  },
  define: {
    // SHA também via define para o código do app; espelhado no HTML (meta) e em version.json.
    __COMMIT_SHA__: JSON.stringify(COMMIT_SHA),
  },
  build: {
    rollupOptions: {
      output: {
        // FEAT-091: SHA visível em todo chunk (runtime), além do <meta> no HTML e do
        // version.json. Comentário não sobrevive à minificação — daí a atribuição.
        intro: `globalThis.__BLUEPRINT_BUILD__ = ${JSON.stringify(COMMIT_SHA)};`,
        // Rolldown (Vite 8) + codeSplitting: separa o runtime compartilhado do
        // código de app. Stripe/qrcode seguem em chunk próprio via dynamic import.
        codeSplitting: {
          groups: [
            { name: 'vendor-vue', test: /node_modules[/\\](@vue|vue|vue-router|pinia|@vueuse)[/\\]/ },
            { name: 'vendor-icons', test: /node_modules[/\\]@fortawesome[/\\]/ },
          ],
        },
      },
    },
  },
  plugins: [
    excludeDevArtifacts(),
    vue(),
    VitePWA({
      registerType: 'autoUpdate',
      includeAssets: ['favicon.ico', 'apple-touch-icon.png', 'icon.png', 'icon.svg'],
      workbox: {
        runtimeCaching: [
          {
            urlPattern: /^https?:\/\/.*\/api\/v1\/.*/,
            handler: 'NetworkFirst',
            options: {
              cacheName: 'api-cache',
              networkTimeoutSeconds: 5,
              expiration: { maxEntries: 100, maxAgeSeconds: 86400 },
              cacheableResponse: { statuses: [0, 200] }
            }
          },
          {
            urlPattern: /^https?:\/\/.*\/static\/.*/,
            handler: 'CacheFirst',
            options: {
              cacheName: 'static-cache',
              expiration: { maxEntries: 200, maxAgeSeconds: 2592000 }
            }
          }
        ]
      },
      manifest: {
        name: 'Blueprint App',
        short_name: 'Blueprint',
        description: 'Full-stack application',
        theme_color: '#ffffff',
        icons: [
          {
            src: 'icon.png',
            sizes: '512x512',
            type: 'image/png'
          },
          {
            src: 'icon.png',
            sizes: '192x192',
            type: 'image/png'
          }
        ]
      }
    }),
    prerenderPublicRoutes(),
  ]
})

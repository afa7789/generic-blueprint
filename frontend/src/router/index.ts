import { createRouter, createWebHistory } from 'vue-router'
import Landing from '../views/Landing.vue'
import Login from '../views/Login.vue'
import Register from '../views/Register.vue'
import ForgotPassword from '../views/ForgotPassword.vue'
import { useAuthStore } from '../stores/auth'
import { fetchFeatureFlags, isFeatureEnabled } from '../services/featureFlags'
import { entitlements, hasEntitlement } from '../services/entitlements'
import { rolesFor } from '../services/access'
import { evaluateRouteAccess } from '../services/routeGuard'

declare module 'vue-router' {
  interface RouteMeta {
    /**
     * Rota pública fora do shell autenticado: a credencial é o token da URL,
     * não a sessão. O guard não resolve sessão nem feature flags antes de
     * liberá-la.
     */
    public?: boolean
  }
}

const routes = [
  {
    path: '/',
    name: 'Landing',
    component: Landing
  },
  {
    path: '/store',
    component: () => import('../views/Store/StoreLayout.vue'),
    meta: { featureFlag: 'store_enabled' },
    children: [
      { path: '', name: 'StoreIndex', component: () => import('../views/Store/StoreIndex.vue') },
      { path: 'cart', name: 'Cart', component: () => import('../views/Store/Cart.vue') },
      { path: 'checkout', name: 'Checkout', component: () => import('../views/Store/Checkout.vue'), meta: { requiresAuth: true } },
      { path: 'orders', name: 'OrderHistory', component: () => import('../views/Store/OrderHistory.vue'), meta: { requiresAuth: true } },
      { path: ':id', name: 'ProductDetail', component: () => import('../views/Store/ProductDetail.vue') },
    ]
  },
  {
    path: '/blog',
    name: 'BlogIndex',
    component: () => import('../views/Blog/BlogIndex.vue'),
    meta: { featureFlag: 'blog_enabled' },
  },
  {
    path: '/blog/:slug',
    name: 'BlogPost',
    component: () => import('../views/Blog/BlogPost.vue'),
    meta: { featureFlag: 'blog_enabled' },
  },
  {
    path: '/legal/:slug',
    name: 'LegalPage',
    component: () => import('../views/LegalPage.vue'),
  },
  {
    // Vitrine das primitivas acessíveis (FEAT-085): superfície estável para
    // teclado, leitor de tela e e2e.
    path: '/a11y',
    name: 'A11yShowcase',
    component: () => import('../views/A11yShowcase.vue'),
  },
  {
    // Viewer público token-gated: a única credencial é o token da URL, então a
    // rota fica fora do shell autenticado e o guard não busca sessão nem flags.
    path: '/viewer/:token',
    name: 'ViewerPortal',
    component: () => import('../views/public/ViewerPortal.vue'),
    meta: { public: true },
  },
  {
    path: '/linktree',
    name: 'Linktree',
    component: () => import('../views/Linktree.vue'),
    meta: { featureFlag: 'linktree_enabled' },
  },
  {
    path: '/brand-kit',
    name: 'BrandKit',
    component: () => import('../views/BrandKit.vue'),
    meta: { featureFlag: 'brand_kit_enabled' },
  },
  {
    path: '/login',
    name: 'Login',
    component: Login
  },
  {
    path: '/register',
    name: 'Register',
    component: Register
  },
  {
    path: '/forgot-password',
    name: 'ForgotPassword',
    component: ForgotPassword
  },
  {
    path: '/operator',
    name: 'OperatorDashboard',
    component: () => import('../views/Operator/OperatorDashboard.vue'),
    meta: { requiresAuth: true, requiresRole: 'operator' }
  },
  {
    path: '/user',
    component: () => import('../views/User/UserLayout.vue'),
    meta: { requiresAuth: true },
    children: [
      { path: '', redirect: '/user/profile' },
      { path: 'profile', name: 'UserProfile', component: () => import('../views/User/UserProfile.vue') },
      { path: 'password', name: 'UserPassword', component: () => import('../views/User/UserPassword.vue') },
      { path: 'cards', name: 'UserCards', component: () => import('../views/User/UserCards.vue') },
      { path: 'orders', name: 'UserOrders', component: () => import('../views/User/UserOrders.vue') },
    ]
  },
  {
    path: '/admin',
    component: () => import('../views/Admin/AdminLayout.vue'),
    meta: { requiresAuth: true, requiresRole: 'admin' },
    children: [
      { path: '', redirect: '/admin/users' },
      { path: 'users', name: 'AdminUsers', component: () => import('../views/Admin/AdminUsers.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'waitlist', name: 'AdminWaitlist', component: () => import('../views/Admin/AdminWaitlist.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'features', name: 'AdminFeatureFlags', component: () => import('../views/Admin/AdminFeatureFlags.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'banners', name: 'AdminBanners', component: () => import('../views/Admin/AdminBanners.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'linktree', name: 'AdminLinktree', component: () => import('../views/Admin/AdminLinktree.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'theme', name: 'AdminTheme', component: () => import('../views/Admin/AdminBrandKit.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'email-groups', name: 'AdminEmailGroups', component: () => import('../views/Admin/AdminEmailGroups.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'blog', name: 'AdminBlog', component: () => import('../views/Admin/AdminBlog.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'jobs', name: 'AdminJobs', component: () => import('../views/Admin/AdminJobs.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'tools', name: 'AdminTools', component: () => import('../views/Admin/AdminTools.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'logs', name: 'AdminLogs', component: () => import('../views/Admin/AdminLogs.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'audit', name: 'AdminAudit', component: () => import('../views/Admin/AdminAudit.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'legal', name: 'AdminLegal', component: () => import('../views/Admin/AdminLegal.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'security', name: 'AdminSecurity', component: () => import('../views/Admin/AdminSecurity.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'config', name: 'AdminConfig', component: () => import('../views/Admin/AdminConfig.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'products', name: 'AdminProducts', component: () => import('../views/Admin/AdminProducts.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'orders', name: 'AdminOrders', component: () => import('../views/Admin/AdminOrders.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'coupons', name: 'AdminCoupons', component: () => import('../views/Admin/AdminCoupons.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
      { path: 'payments', name: 'AdminPayments', component: () => import('../views/Admin/AdminPayments.vue'), meta: { requiresAuth: true, requiresRole: 'admin' } },
    ]
  },
]

const router = createRouter({
  history: createWebHistory(),
  routes
})

let sessionResolved: Promise<void> | null = null

/** Aguarda a sessão pronta (cookie HttpOnly) antes de avaliar auth/papel. */
function ensureSession(): Promise<void> {
  const auth = useAuthStore()
  if (auth.isAuthenticated) return Promise.resolve()
  if (!sessionResolved) {
    sessionResolved = auth.fetchMe()
  }
  return sessionResolved
}

router.beforeEach(async (to) => {
  // Rotas públicas (viewer token-gated) não dependem de sessão nem de flags:
  // o token na URL é a credencial, e o shell autenticado não é montado.
  if (to.meta.public) return

  const auth = useAuthStore()
  await Promise.all([ensureSession(), fetchFeatureFlags()])

  const decision = evaluateRouteAccess(to.meta, {
    isAuthenticated: auth.isAuthenticated,
    roles: rolesFor(auth.user),
    isFeatureEnabled,
    entitled: hasEntitlement(entitlements),
  })

  return decision === true ? undefined : decision
})

export default router

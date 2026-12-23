import { createRouter, createWebHistory } from 'vue-router'
import { createAuthGuard } from '@common-ui'
import { useAuthStore } from '../store/auth'

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    { path: '/login', name: 'Login', component: () => import('../views/Login.vue'), meta: { requiresAuth: false } },
    { path: '/', redirect: '/libraries' },
    { path: '/libraries', component: () => import('../views/Libraries.vue') }
  ]
})
router.beforeEach(createAuthGuard(useAuthStore, { router, moduleName: 'Knowledge' }))
export default router

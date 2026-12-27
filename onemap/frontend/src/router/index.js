import { createRouter, createWebHistory } from 'vue-router'
import { createAuthGuard } from '@common-ui'
import { useAuthStore } from '../store/auth'
import Login from '../views/Login.vue'
import MapShell from '../views/MapShell.vue'

const routes = [
  { path: '/login', name: 'Login', component: Login, meta: { requiresAuth: false } },
  { path: '/', name: 'OneMapHome', component: MapShell, meta: { requiresAuth: true } }
]

const router = createRouter({ history: createWebHistory(import.meta.env.BASE_URL), routes })
router.beforeEach(createAuthGuard(useAuthStore, { router, moduleName: 'OneMap', loginRouteName: 'Login' }))
export default router

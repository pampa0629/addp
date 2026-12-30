<template>
  <el-container class="console-container">
    <PortalHeader
      :groups="visibleGroups"
      :active-group="activeGroup"
      :user="user"
      :permissions="navigationPermissions"
      :context-type="authStore.contextType"
      @group-click="handleGroupClick"
      @logo-click="goHome"
      @logout="handleLogout"
      @navigate="handleMenuSelect"
    />

    <el-container class="content-container">
      <PortalSidebar
        v-if="showSidebar"
        ref="sidebarRef"
        :active-group-modules="sidebarModules"
        :active-group-key="activeGroup"
        :active-menu="activeMenu"
        :is-collapsed="effectiveSidebarCollapsed"
        :sidebar-menus="visibleSidebarMenus"
        :portal-available="Boolean(portalLandingRoute)"
        @menu-select="handleMenuSelect"
        @toggle-collapse="toggleSidebar"
      />

      <el-main class="main-content" v-loading="authorizationLoading">
        <el-result
          v-if="authorizationUnavailable && !authorizationLoading"
          icon="error"
          :title="t('console.authorizationRefresh.failed')"
        >
          <template #extra>
            <el-button type="primary" @click="retryAuthorization">{{ t('console.authorizationRefresh.retry') }}</el-button>
          </template>
        </el-result>

        <div v-show="!authorizationUnavailable" class="authorized-content" :class="{ 'configuration-content': currentModule === 'configuration' || showManagerInferenceConfiguration }">
          <div v-if="currentModule === 'api-docs'" class="api-docs-view">
            <ApiDocs />
          </div>

          <PortalHome
            v-else-if="currentModule === 'home'"
            :active-group="activeGroup"
            :home-cards="homeCards"
            :user="user"
            :permissions="navigationPermissions"
            :context-type="authStore.contextType"
            :recent-visits-key="recentVisitsKey"
            :portal-available="Boolean(portalLandingRoute)"
            @card-click="navigateToModule"
            @portal-click="openPortal"
            @navigate="handleMenuSelect"
          />

          <el-result
            v-else-if="currentModule === 'access-denied'"
            icon="warning"
            :title="t('console.accessDenied.title')"
            :sub-title="t('console.accessDenied.description')"
          >
            <template #extra>
              <el-button type="primary" @click="goHome">{{ t('console.accessDenied.backHome') }}</el-button>
            </template>
          </el-result>

          <ConfigurationManagement
            v-else-if="currentModule === 'configuration' || showManagerInferenceConfiguration"
            :show-manager-inference="showManagerInferenceConfiguration"
          >
            <PortalIframe
              v-if="showManagerInferenceConfiguration"
              :iframe-url="iframeUrl"
              :iframe-key="iframeNavigationKey"
              @load="handleIframeLoad"
              @retry="handleIframeRetry"
            />
          </ConfigurationManagement>

          <PortalIframe
            v-else
            :iframe-url="iframeUrl"
            :iframe-key="iframeNavigationKey"
            @load="handleIframeLoad"
            @retry="handleIframeRetry"
          />
        </div>
      </el-main>

    </el-container>

    <!-- 右下角魔法棒 + 向左滑出面板（仅首页显示） -->
    <transition name="fab-fade">
      <div v-if="currentModule === 'home' && (homeCards.length || portalLandingRoute)" class="copilot-fab-wrapper">
        <!-- 滑出的输入面板 -->
        <transition name="copilot-slide">
          <div v-if="copilotOpen" class="copilot-inline-panel">
            <div class="copilot-panel-header">
              <span class="copilot-panel-title">{{ t('console.copilot.title') }}</span>
              <el-icon class="copilot-panel-close" @click="copilotOpen = false"><Close /></el-icon>
            </div>
            <el-input
              ref="copilotInputRef"
              v-model="copilotQuery"
              type="textarea"
              :rows="3"
              :placeholder="t('console.copilot.placeholder')"
              :disabled="copilotLoading"
              @keydown.ctrl.enter="askCopilot"
            />
            <!-- 结果区域 -->
            <div v-if="copilotResult" class="copilot-result">
              <p class="copilot-text">{{ copilotResult.text }}</p>
              <div class="copilot-actions">
                <el-button
                  v-for="action in copilotResult.actions"
                  :key="action.route"
                  size="small"
                  type="primary"
                  plain
                  @click="handleCopilotAction(action.route)"
                >
                  {{ action.label }}
                </el-button>
              </div>
            </div>
            <div class="copilot-panel-footer">
              <span class="copilot-panel-hint">Ctrl+Enter {{ t('console.copilot.ask') }}</span>
              <el-button
                type="primary"
                :loading="copilotLoading"
                size="small"
                @click="askCopilot"
              >
                {{ t('console.copilot.ask') }}
              </el-button>
            </div>
          </div>
        </transition>

        <!-- 魔法棒 FAB 按钮 -->
        <div
          class="copilot-fab"
          :class="{ 'copilot-fab--active': copilotOpen }"
          @click="toggleCopilot"
        >
          <el-icon :size="20"><MagicStick /></el-icon>
          <span class="fab-label">{{ t('console.copilot.fab') }}</span>
        </div>
      </div>
    </transition>
  </el-container>
</template>

<script setup>
import { ref, computed, onMounted, onBeforeUnmount, nextTick, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../store/auth'
import { useLangStore } from '../store/lang'
import { ElMessage } from 'element-plus'
import {
  CONSOLE_NAVIGATION_CHANNEL,
  createNavigationDraftSlot,
  createIframeAuthCoordinator,
  getAccessToken,
  getAccessTokenExpiresAt,
  useConsoleUnsavedChangesGuard,
  registerConsoleBridgeHandler
} from '@common-ui'
import { useI18n } from 'vue-i18n'
import { MagicStick, Close } from '@element-plus/icons-vue'
import {
  MODULE_GROUPS, ALL_HOME_CARDS, SIDEBAR_MENUS,
  MODULE_URLS, PORTAL_URL, buildModuleUrl,
} from '../config/portalConfig'
import { filterSidebarMenus, firstAccessibleModuleRoute, matchesNavigationAccess } from '../utils/navigationAccess'
import { consoleRouteAccess } from '@common-ui'
import PortalHeader from '../components/portal/PortalHeader.vue'
import PortalSidebar from '../components/portal/PortalSidebar.vue'
import PortalHome from '../components/portal/PortalHome.vue'
import { navigateGuide } from '../api/copilot'
import { handleEngineScanPolicyBridge } from '../utils/engineScanPolicy'
import PortalIframe from '../components/portal/PortalIframe.vue'
import ApiDocs from './ApiDocs.vue'
import ConfigurationManagement from './ConfigurationManagement.vue'
import { MANAGER_INFERENCE_CONFIGURATION_ROUTE, consoleRouteModule, isSynchronizedIframeRoute, splitConsoleRoute } from '../utils/consoleNavigation'
import { buildRecentVisitEntry, clearUnownedRecentVisits, loadRecentVisits, prependRecentVisit, recentVisitStorageKey } from '../utils/recentVisits'

const router = useRouter()
const route = useRoute()
const authStore = useAuthStore()
const langStore = useLangStore()
const { t } = useI18n()

const user = computed(() => authStore.user)
const activeMenu = ref('/')
const currentModule = ref('home')
const showManagerInferenceConfiguration = computed(() =>
  currentModule.value === 'manager' && route.path === MANAGER_INFERENCE_CONFIGURATION_ROUTE)
const iframeUrl = ref('')
const iframeNavigationKey = ref(0)
const iframeRoute = ref('')
const iframeIdentity = ref('')
const isCollapsed = ref(false)
const isNarrowViewport = ref(false)
const activeGroup = ref(null)  // null = 全局首页
const sidebarRef = ref(null)
const sidebarModules = ref([])  // 侧边栏实际显示的模块（点卡片时只显示单个）

const ENGINE_SCAN_POLICY_CHANNEL = 'engine-scan-policy'
let stopEngineScanPolicyBridge = null
let stopConsoleNavigationBridge = null
let iframeAuthCoordinator = null
let narrowViewportQuery = null
let syncNarrowViewport = null
let synchronizedIframeModule = ''
let synchronizedIframeRoute = ''
const leaveProtection = useConsoleUnsavedChangesGuard(router, {
  getIframe: () => document.querySelector('iframe.module-iframe'),
  skipNavigation: to => synchronizedIframeRoute === to.fullPath
})
watch(iframeNavigationKey, () => leaveProtection.reset(), { flush: 'sync' })
watch(iframeUrl, url => {
  if (url) return
  iframeRoute.value = ''
  iframeIdentity.value = ''
  leaveProtection.reset()
}, { flush: 'sync' })

const effectiveSidebarCollapsed = computed(() => isCollapsed.value || isNarrowViewport.value)
const navigationPermissions = computed(() => authStore.permissions)
const authorizationUnavailable = computed(() =>
  authStore.sessionStatus === 'error' || authStore.sessionStatus === 'initializing' ||
  Boolean(authStore.token && !authStore.authContext))
const authorizationLoading = computed(() => authorizationUnavailable.value &&
  Boolean(authStore.authContextLoadPromise || authStore.sessionInitPromise))
const authorizationIdentity = computed(() => {
  const context = authStore.authContext
  return context ? JSON.stringify([
    context.principal?.type, context.principal?.id, context.context?.type,
    context.context?.tenant_id, context.context?.tenant_membership_id
  ]) : ''
})
const navigationDraft = createNavigationDraftSlot()
const draftIdentity = computed(() => JSON.stringify([authStore.authContext?.principal, authStore.authContext?.context, authStore.authContext?.delegation, navigationPermissions.value]))
watch([() => route.fullPath, draftIdentity], ([path, identity]) => navigationDraft.retain(path, identity), { flush: 'sync' })
async function retryAuthorization() {
  try {
    if (authStore.token && authStore.sessionStatus === 'authenticated') {
      await authStore.refreshAuthorization()
    } else {
      await authStore.initializeSession({ force: true })
    }
  } catch {
    // Shared authentication owns failure classification; retain the hidden draft for retry.
  }
}
const recentVisitsKey = computed(() => authorizationUnavailable.value ? '' : recentVisitStorageKey(authStore.authContext))

const currentGroupConfig = computed(() =>
  MODULE_GROUPS.find(g => g.key === activeGroup.value) || null
)

const showSidebar = computed(() =>
  !!activeGroup.value &&
  !!currentGroupConfig.value &&
  !currentGroupConfig.value.isPortal &&
  !currentGroupConfig.value.isApiDocs
)

const activeGroupModules = computed(() =>
  currentGroupConfig.value?.modules || []
)

const visibleSidebarMenus = computed(() => filterSidebarMenus(
  SIDEBAR_MENUS,
  authStore.contextType,
  navigationPermissions.value
))
const visibleModules = computed(() => new Set(Object.entries(visibleSidebarMenus.value)
  .filter(([, menu]) => menu && (menu.flat || menu.items?.length))
  .map(([module]) => module)))
const portalLandingRoute = computed(() =>
  ['/portal/home', '/portal/my/applications'].find(path => canOpenPage(path)) || '')
const visibleGroups = computed(() => MODULE_GROUPS.filter(group =>
  (group.modules.includes('portal') && !!portalLandingRoute.value) || group.isApiDocs ||
  group.modules.some(module => visibleModules.value.has(module))))
const homeCards = computed(() => {
  const accessible = ALL_HOME_CARDS.filter(card => visibleModules.value.has(card.module))
  if (!activeGroup.value) return accessible
  return accessible.filter(card => activeGroupModules.value.includes(card.module))
})
function canOpenPage(path) {
  const access = consoleRouteAccess(path)
  return !!access && matchesNavigationAccess({ access }, authStore.contextType, navigationPermissions.value)
}

onMounted(async () => {
  clearUnownedRecentVisits()
  narrowViewportQuery = window.matchMedia('(max-width: 760px)')
  syncNarrowViewport = () => { isNarrowViewport.value = narrowViewportQuery.matches }
  syncNarrowViewport()
  narrowViewportQuery.addEventListener('change', syncNarrowViewport)

  iframeAuthCoordinator = createIframeAuthCoordinator({
    allowedOrigins: [...new Set(Object.values(MODULE_URLS).map(url => new URL(url).origin))],
    getToken: getAccessToken,
    getExpiresAt: getAccessTokenExpiresAt,
    refreshToken: options => authStore.refreshAccessToken(options),
    logout: () => authStore.logout()
  })
  stopConsoleNavigationBridge = registerConsoleBridgeHandler(
    CONSOLE_NAVIGATION_CHANNEL,
    handleConsoleNavigationBridge,
    { allowedSources: ['addp-module'], acknowledgePending: true }
  )
  stopEngineScanPolicyBridge = registerConsoleBridgeHandler(
    ENGINE_SCAN_POLICY_CHANNEL,
    handleEngineScanPolicyBridge,
    { allowedSources: ['addp-system'] }
  )
})

onBeforeUnmount(() => {
  if (narrowViewportQuery && syncNarrowViewport) narrowViewportQuery.removeEventListener('change', syncNarrowViewport)
  narrowViewportQuery = null
  syncNarrowViewport = null
  navigationDraft.clear()
  stopConsoleNavigationBridge?.()
  stopConsoleNavigationBridge = null
  stopEngineScanPolicyBridge?.()
  stopEngineScanPolicyBridge = null
  iframeAuthCoordinator?.dispose()
  iframeAuthCoordinator = null
})

const handleConsoleNavigationBridge = async (payload = {}, _message, event) => {
  const iframe = document.querySelector('iframe.module-iframe')
  if (!iframe || event?.source !== iframe.contentWindow || event.origin !== new URL(iframe.src).origin) {
    throw new Error('navigation request must come from the active same-origin module iframe')
  }
  if (payload.operation === 'take-draft') return navigationDraft.take(route.fullPath, draftIdentity.value)
  const targetRoute = typeof payload.route === 'string' ? payload.route.trim() : ''
  if (!targetRoute || !targetRoute.startsWith('/') || targetRoute.startsWith('//')) throw new Error('route must be an absolute console route')
  const resolvedRoute = router.resolve(targetRoute).fullPath
  const targetModule = consoleRouteModule(resolvedRoute)
  const history = payload.history === 'replace' ? 'replace' : 'push'
  const synchronized = payload.synchronized === true

  // A descriptor describes the committed page. It must never win a race
  // against the real navigation and replace its source history entry.
  if (payload.pageDescriptor) {
    if (!synchronized || payload.draft || !targetModule || targetModule !== currentModule.value) {
      throw new Error('page descriptor must describe the active module iframe')
    }
    if (!recentVisitsKey.value || iframeIdentity.value !== authorizationIdentity.value ||
        resolvedRoute !== route.fullPath || !canOpenPage(splitConsoleRoute(resolvedRoute)[0])) {
      return { cancelled: true }
    }
    recordRecentVisit(targetModule, resolvedRoute, payload.pageDescriptor)
    return { route: resolvedRoute, history }
  }

  if (synchronized) {
    if (!targetModule || targetModule !== currentModule.value) {
      throw new Error('synchronized navigation must stay within the active module')
    }
    synchronizedIframeModule = targetModule
    synchronizedIframeRoute = resolvedRoute
  }

  if (payload.draft && (synchronized || !canOpenPage(resolvedRoute))) throw new Error('invalid draft destination')
  const draftTicket = payload.draft ? navigationDraft.publish(resolvedRoute, draftIdentity.value, payload.draft) : undefined
  let failure
  try {
    if (router.currentRoute.value.fullPath !== resolvedRoute) {
      failure = await router[history](resolvedRoute)
    }
    await nextTick()
  } catch (error) { if (draftTicket !== undefined) navigationDraft.clear(draftTicket); throw error } finally {
    if (synchronizedIframeRoute === resolvedRoute) {
      synchronizedIframeModule = ''
      synchronizedIframeRoute = ''
    }
  }
  if (failure) { if (draftTicket !== undefined) navigationDraft.clear(draftTicket); return { cancelled: true } }
  return { route: resolvedRoute, history }
}

const handleGroupClick = (group) => {
  if (group.isPortal) {
    openPortal()
    return
  }
  if (group.isApiDocs) {
    activeGroup.value = group.key
    currentModule.value = 'api-docs'
    iframeUrl.value = ''
    activeMenu.value = '/'
    return
  }
  activeGroup.value = group.key
  sidebarModules.value = group.modules  // 点群组Tab：显示全部模块
  currentModule.value = 'home'
  iframeUrl.value = ''
  activeMenu.value = '/'
}

const goHome = () => {
  // API docs and group filters can change the view without changing the URL.
  if (route.fullPath === '/') {
    syncRouteToPortal('/')
    return
  }
  router.push('/')
}

const handleMenuSelect = (index) => {
  if (!index || typeof index !== 'string' || index === '/') {
    goHome()
    return
  }
  if (portalLandingRoute.value && index === portalLandingRoute.value) {
    openPortal()
    return
  }
  router.push(index)
}

function syncRouteToPortal(fullPath) {
  const [pathPart, queryPart] = splitConsoleRoute(fullPath || '/')
  const managerInferenceConfiguration = pathPart === MANAGER_INFERENCE_CONFIGURATION_ROUTE
  activeMenu.value = pathPart === '/system/configuration' || pathPart.startsWith('/configuration/') || managerInferenceConfiguration
    ? '/configuration'
    : pathPart || '/'

  const parts = pathPart.split('/').filter(Boolean)
  if (parts.length === 0) {
    activeGroup.value = null
    sidebarModules.value = []
    currentModule.value = 'home'
    iframeUrl.value = ''
    return
  }
  const module = parts[0]
  const keepCurrentIframe = iframeIdentity.value === authorizationIdentity.value &&
    synchronizedIframeRoute === fullPath && isSynchronizedIframeRoute(synchronizedIframeModule, fullPath)
  if (keepCurrentIframe) {
    synchronizedIframeModule = ''
  }
  const pagePath = parts.slice(1).join('/')
  const page = queryPart ? `${pagePath}?${queryPart}` : pagePath
  currentModule.value = module

  if (!canOpenPage(pathPart)) {
    currentModule.value = 'access-denied'
    iframeUrl.value = ''
    return
  }

  const fallback = SIDEBAR_MENUS[module]?.items?.find(item => item.index === pathPart)?.fallbackFor
  if (fallback && visibleSidebarMenus.value[module]?.items?.some(item => item.index === fallback)) {
    activeMenu.value = fallback
  }
  if (module === 'configuration' || managerInferenceConfiguration) {
    activeGroup.value = 'system'
    sidebarModules.value = ['system']
    if (module === 'configuration') {
      iframeUrl.value = ''
      return
    }
  } else {
    // 同步 activeGroup 和 sidebarModules（搜索/最近访问跳转时也需要）
    const group = MODULE_GROUPS.find(g => g.modules.includes(module))
    if (group && !group.isPortal && !group.isApiDocs) {
      activeGroup.value = group.key
      sidebarModules.value = group.modules  // 保持显示整个群组的所有模块
    }
  }

  const url = buildModuleUrl(module, page)
  if (url && !keepCurrentIframe) {
    iframeUrl.value = url
    iframeNavigationKey.value += 1
  } else if (!url) {
    console.error('[Console] Module URL not found for:', module)
  }
  if (url) {
    iframeRoute.value = fullPath
    iframeIdentity.value = authorizationIdentity.value
  }

  // 固定菜单页自动记录；动态页面等待所属模块发布页面描述。
  recordRecentVisit(module, fullPath)
}

watch(
  [() => route.fullPath, navigationPermissions, authorizationIdentity, authorizationUnavailable],
  ([fullPath]) => {
    if (authorizationUnavailable.value) {
      if (fullPath !== iframeRoute.value) {
        iframeUrl.value = ''
        currentModule.value = consoleRouteModule(fullPath) || 'home'
      }
      return
    }
    // Reuse only the same authorized route and identity after the authority responds.
    if (iframeRoute.value === fullPath && iframeUrl.value &&
        iframeIdentity.value === authorizationIdentity.value && canOpenPage(splitConsoleRoute(fullPath)[0])) return
    syncRouteToPortal(fullPath)
  },
  { immediate: true }
)

function recordRecentVisit(module, fullPath, descriptor = null) {
  const key = recentVisitsKey.value
  if (!key) return
  const menuConfig = SIDEBAR_MENUS[module]
  const entry = buildRecentVisitEntry({ module, fullPath, menuConfig, descriptor })
  if (!entry) return
  try {
    const list = prependRecentVisit(loadRecentVisits(key), entry)
    localStorage.setItem(key, JSON.stringify(list))
  } catch { /* ignore */ }
}

const navigateToModule = async (module) => {
  const group = MODULE_GROUPS.find(g => g.modules.includes(module))
  if (group) {
    activeGroup.value = group.key
    sidebarModules.value = group.modules  // 显示整个群组的所有模块
  }
  const targetRoute = firstAccessibleModuleRoute(visibleSidebarMenus.value[module])
  if (targetRoute) {
    await router.push(targetRoute)
  }
  await nextTick()
  if (sidebarRef.value && group) {
    sidebarRef.value.openModule(module, group.modules)
  }
}

const openPortal = () => {
  if (portalLandingRoute.value) window.open(PORTAL_URL + portalLandingRoute.value, '_blank')
}

const handleIframeRetry = () => {
  iframeNavigationKey.value += 1
}

const handleIframeLoad = () => {
  leaveProtection.requestState()
  console.log('[Console] Iframe loaded:', iframeUrl.value)
  // 向刚加载的 iframe 发送当前语言（解决跨 origin localStorage 隔离问题）
  const iframe = document.querySelector('iframe.module-iframe')
  if (!iframe || !iframeUrl.value) return
  try {
    const url = new URL(iframeUrl.value)
    const targetOrigin = `${url.protocol}//${url.host}`
    iframe.contentWindow?.postMessage({
      type: 'lang-change',
      source: 'addp-console',
      lang: langStore.lang,
      timestamp: Date.now()
    }, targetOrigin)
    console.log('[Console] 已向新 iframe 发送当前语言:', langStore.lang)
  } catch (e) {
    console.warn('[Console] 发送语言消息到 iframe 失败:', e)
  }
}

const handleLogout = async () => {
  await authStore.logout()
  ElMessage.success(t('console.logoutSuccess'))
  router.push('/login')
}

const toggleSidebar = () => {
  isCollapsed.value = !isCollapsed.value
}

// ─── AI 助手 ─────────────────────────────────────────────────────────────────

// Copilot 状态
const copilotOpen = ref(false)
const copilotQuery = ref('')
const copilotLoading = ref(false)
const copilotResult = ref(null)
const copilotInputRef = ref(null)

function toggleCopilot() {
  copilotOpen.value = !copilotOpen.value
  if (copilotOpen.value) {
    copilotResult.value = null
    setTimeout(() => copilotInputRef.value?.focus(), 300)
  }
}

async function askCopilot() {
  if (!copilotQuery.value.trim()) return
  copilotLoading.value = true
  copilotResult.value = null
  try {
    const res = await navigateGuide({ query: copilotQuery.value })
    copilotResult.value = res
  } catch (e) {
    ElMessage.error('导航助手暂时不可用')
  } finally {
    copilotLoading.value = false
  }
}

function handleCopilotAction(route) {
  copilotOpen.value = false
  handleMenuSelect(route)
}
</script>

<style scoped>
.console-container {
  height: 100vh;
  display: flex;
  flex-direction: column;
}

.content-container {
  flex: 1;
  min-height: 0;
  height: auto;
  position: relative;
}

.main-content {
  background: var(--addp-bg-secondary);
  padding: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
  height: auto;
  transition: margin-right 0.3s;
}

.authorized-content {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
}

.configuration-content { container: configuration-content / inline-size; }

.api-docs-view {
  width: 100%;
  height: 100%;
  overflow: hidden;
}

/* AI 助手侧边面板 - 已移除 */

/* 右下角魔法棒浮动按钮组 */
.copilot-fab-wrapper {
  position: fixed;
  bottom: 28px;
  right: 28px;
  display: flex;
  align-items: flex-end;
  gap: 10px;
  z-index: 1000;
}

.copilot-fab {
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--el-color-primary);
  color: #fff;
  border-radius: 24px;
  padding: 10px 16px;
  cursor: pointer;
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.2);
  flex-shrink: 0;
  transition: background 0.2s, box-shadow 0.2s, transform 0.2s;
  user-select: none;
}

.copilot-fab:hover {
  background: var(--el-color-primary-dark-2);
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.3);
}

.copilot-fab--active {
  background: var(--el-color-primary-dark-2);
  transform: scale(0.96);
}

.fab-label {
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
}

/* FAB 淡入淡出 */
.fab-fade-enter-active,
.fab-fade-leave-active {
  transition: opacity 0.2s, transform 0.2s;
}
.fab-fade-enter-from,
.fab-fade-leave-to {
  opacity: 0;
  transform: scale(0.8);
}

/* Copilot 内联面板 */
.copilot-inline-panel {
  width: 320px;
  background: var(--addp-bg-primary);
  border: 1px solid var(--addp-border-color);
  border-radius: 12px;
  box-shadow: 0 8px 32px rgba(0, 0, 0, 0.25);
  padding: 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  transform-origin: right bottom;
}

.copilot-panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.copilot-panel-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.copilot-panel-close {
  cursor: pointer;
  color: var(--addp-text-secondary);
  font-size: 14px;
  transition: color 0.15s;
}

.copilot-panel-close:hover {
  color: var(--addp-text-primary);
}

.copilot-panel-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.copilot-panel-hint {
  font-size: 11px;
  color: var(--addp-text-secondary);
}

/* 滑动动画 */
.copilot-slide-enter-active {
  transition: all 0.25s cubic-bezier(0.34, 1.56, 0.64, 1);
}

.copilot-slide-leave-active {
  transition: all 0.18s ease-in;
}

.copilot-slide-enter-from {
  opacity: 0;
  transform: translateX(20px) scale(0.95);
}

.copilot-slide-leave-to {
  opacity: 0;
  transform: translateX(20px) scale(0.95);
}

/* Copilot 结果区域 */
.copilot-result {
  margin-top: 0;
  padding: 10px;
  background: var(--el-fill-color-light);
  border-radius: 6px;
}

.copilot-text {
  margin: 0 0 10px;
  font-size: 14px;
  color: var(--el-text-color-primary);
  line-height: 1.6;
}

.copilot-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>

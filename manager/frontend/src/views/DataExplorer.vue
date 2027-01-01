<template>
  <div
    class="data-explorer"
    data-testid="data-explorer"
    :data-engine-load-state="engineLoadState"
  >
    <div class="split-container" :style="{ '--explorer-tree-width': treeWidth + 'px' }">
      <!-- 左侧资源树区域 -->
      <div ref="treePanelRef" class="tree-container">
        <!-- 搜索组件 -->
        <ExplorerSearch
          v-if="showSearch"
          @select-result="handleSearchResultSelect"
        />

        <!-- 资源树组件 -->
        <ExplorerTree
          ref="treeRef"
          :loading="store.loadingEngines"
          :refreshing-catalog="refreshingCatalog"
          @refresh="handleCatalogRefresh"
          @node-select="handleNodeSelect"
          @item-refreshed="handleItemRefreshed"
        />
      </div>

      <!-- 可拖拽分隔器 -->
      <Splitter direction="horizontal" @resize="startTreeResize" />

      <!-- 右侧预览面板（独立滚动容器） -->
      <div class="preview-container">
        <PreviewFailure v-if="resourceFailure" :failure="resourceFailure" />
        <div v-else-if="selectedEngineUnavailable" class="engine-unavailable-panel">
          <el-alert
            :title="t('manager.explorer.engineUnavailableTitle')"
            type="warning"
            :closable="false"
            show-icon
          >
            <template #default>
              <p class="engine-unavailable-panel__description">
                {{ t('manager.explorer.engineUnavailableDescription', { status: selectedEngineStatusLabel }) }}
              </p>
              <dl class="engine-unavailable-panel__facts">
                <div>
                  <dt>{{ t('manager.explorer.engine') }}</dt>
                  <dd>{{ selectedEngine?.name }}</dd>
                </div>
                <div>
                  <dt>{{ t('manager.explorer.engineStatus') }}</dt>
                  <dd>{{ selectedEngineStatusLabel }}</dd>
                </div>
                <div v-if="store.selectedNode?.label">
                  <dt>{{ t('manager.explorer.selectedResource') }}</dt>
                  <dd>{{ store.selectedNode.label }}</dd>
                </div>
              </dl>
            </template>
          </el-alert>
        </div>

        <EnginePanel
          v-else-if="panelType === 'engine'"
          :engine="selectedEngine"
          :tree-root="selectedEngineTree"
        />

        <NodePanel
          v-else-if="panelType === 'node'"
          :selected-node="store.selectedNode"
          :children="currentNodeChildren"
          :scan-hooks="treeRef?.scanHooks"
          @open-node="handleOpenNode"
        />

        <ItemPanel
          v-else
          :active-tab="activeTab"
          :metadata-revision="itemMetadataRevision"
          :selected-node="selectedPreviewNode"
          :preview-data="store.previewData"
          :profile-preview-data="store.activeChildPreviewData || store.previewData"
          :selected-child-name="store.selectedChildName"
          :selected-ref-path="store.selectedRefPath"
          :selected-nested-child-path="store.selectedNestedChildPath"
          :auto-preview-embedded="routePreviewMode === 'embedded'"
          :loading="itemPreviewPending"
          @page-change="handlePageChange"
          @child-change="handleChildChange"
          @tab-change="handleTabChange"
          @open-catalog="handleOpenCatalog"
          @refresh-preview="handlePreviewRefresh"
          @item-refreshed="handleItemRefreshed"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onBeforeUnmount, onMounted, watch, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { useI18n } from 'vue-i18n'
import { engineSelectionState, isEngineSelectable, parseLocator, parseLocatorSafe } from '@addp/common-frontend'
import ExplorerTree from '@/components/explorer/ExplorerTree.vue'
import ExplorerSearch from '@/components/explorer/ExplorerSearch.vue'
import EnginePanel from '@/components/explorer/EnginePanel.vue'
import NodePanel from '@/components/explorer/NodePanel.vue'
import ItemPanel from '@/components/explorer/ItemPanel.vue'
import PreviewFailure from '@/components/explorer/PreviewFailure.vue'
import { previewFailureFromError } from '@/utils/previewFailure'
import Splitter from '@/components/explorer/Splitter.vue'
import { openConsoleRoute, useResizable } from '@common-ui'
import { prepareLocatedFile } from '@/utils/locatedFilePreview'
import { resolveLocatorIdentity } from '@/utils/dataExplorerLocator'
import { useExplorerStore } from '@/stores/explorer'
import {
  buildCatalogEntryConsoleRoute,
  buildDataExplorerQuery,
  normalizeDataExplorerTab,
  resolveDataExplorerRouteState
} from '@/utils/dataExplorerRoute'
import { navigateManagerRoute } from '@/utils/moduleNavigation'

const { t } = useI18n()

// 树形面板宽度
const treePanelRef = ref(null)
const treeResize = useResizable(320, 220, 600, 'horizontal')
const { size: treeWidth } = treeResize
function startTreeResize(event) {
  // CSS may constrain the requested width after the host panel shrinks.
  // Resume from the visible divider instead of an offscreen requested width.
  treeResize.setSize(treePanelRef.value.getBoundingClientRect().width)
  treeResize.startResize(event)
}

const route = useRoute()
const router = useRouter()
const store = useExplorerStore()
const locatorFailure = ref(null)
const recordPreviewFailure = (error) => {
  if (!store.previewError) locatorFailure.value = previewFailureFromError(error)
}
const initialRouteState = resolveDataExplorerRouteState(route.query)
const activeTab = ref(initialRouteState.tab)
const routePreviewMode = ref(initialRouteState.preview)
const itemMetadataRevision = ref(0)
const refreshingCatalog = ref(false)
const ENGINE_STATUS_REFRESH_INTERVAL_MS = 15000
let engineStatusTimer = 0
let engineInitializationPromise = null
const engineInitializationErrorShown = ref(false)
const engineLoadState = computed(() => store.loadingEngines
  ? 'loading'
  : (engineInitializationErrorShown.value ? 'error' : 'loaded'))

// 引用
const treeRef = ref(null)

// 控制搜索显示：资源树搜索只用于数据探查页内的资源定位
const showSearch = ref(true)

const hasLocatorIdentity = (loc) => !!(loc?.itemId || loc?.nodeId)

const nodeContextFromLocator = (locator, baseNode = {}) => {
  const loc = parseLocator(locator)
  const engine = store.engines.find(e => e.id === loc.engineId)
  const label = baseNode.label || loc.path[loc.path.length - 1] || engine?.name || ''
  return {
    ...baseNode,
    id: baseNode.id || locator,
    locator,
    type: baseNode.type || loc.type,
    label,
    engineId: loc.engineId,
    engineType: baseNode.engineType || engine?.engine_type || '',
    engineName: baseNode.engineName || engine?.name || t('manager.explorer.engineNotFound', { engineId: loc.engineId }),
    path: loc.path.join('/'),
    schema: loc.path[0] || '',
    table: loc.path.slice(1).join('/')
  }
}

// 构造预览面板所需的节点上下文
const selectedPreviewNode = computed(() => {
  if (!store.selectedNode) return null

  const loc = parseLocator(store.selectedLocator)
  const engine = store.engines.find(e => e.id === loc.engineId)
  const engineType = store.selectedNode.engineType || engine?.engine_type || ''
  const path = loc.path.join('/')
  const schema = loc.path[0] || ''
  const table = loc.path.slice(1).join('/')

  return {
    id: store.selectedLocator,
    locator: store.selectedLocator,
    engineId: loc.engineId,
    engineType,
    engineName: engine?.name || t('manager.explorer.engineNotFound', { engineId: loc.engineId }),
    schema,
    table,
    path,
    type: loc.type,
    label: store.selectedNode.label
  }
})

// 定位或切换路由时，选中项会先于 loadPreview 生效。等预览返回 item_meta 后再判断是否需要补查。
const itemPreviewPending = computed(() =>
  store.previewLoading || store.childPreviewLoading ||
  (activeTab.value === 'preview' && !store.previewData && !store.previewError &&
    !!parseLocatorSafe(store.selectedLocator)?.itemId)
)

const selectedEngine = computed(() => {
  if (!store.selectedLocator) return null
  const loc = parseLocator(store.selectedLocator)
  return store.engines.find(e => e.id === loc.engineId) || null
})

// 引擎从可见列表消失时，轮询会清空预览和请求错误。保留定位身份，恢复可见后重新核验。
const resourceFailure = computed(() => {
  if (locatorFailure.value) return locatorFailure.value
  return store.selectedLocator && !selectedEngine.value ? { status: 404 } : null
})

const selectedEngineTree = computed(() => {
  const engine = selectedEngine.value
  if (!engine) return null
  return store.engineTrees[engine.id] || null
})

const selectedEngineUnavailable = computed(() => (
  !!selectedEngine.value && !isEngineSelectable(selectedEngine.value)
))

const selectedEngineStatusLabel = computed(() => (
  t(`common.engineStatus.${engineSelectionState(selectedEngine.value)}`)
))

const panelType = computed(() => {
  const node = store.selectedNode
  if (!node) return 'item'
  return parseLocator(store.selectedLocator).nodeId ? 'node' : 'item'
})

const currentNodeChildren = computed(() => {
  const node = store.selectedNode
  if (!node || panelType.value !== 'node') return []
  return node.children || []
})

const replaceDataExplorerRoute = async (locator, tab = activeTab.value) => {
  const normalizedTab = normalizeDataExplorerTab(tab)
  const query = buildDataExplorerQuery(locator, normalizedTab)
  const location = { name: 'DataExplorer', query }
  if (route.fullPath === router.resolve(location).fullPath) return
  try {
    await navigateManagerRoute(router, location, { history: 'replace' })
  } catch (error) {
    console.error('[DataExplorer] 同步 Console 路由失败:', error)
  }
}

const handleCatalogRefresh = async () => {
  if (refreshingCatalog.value) return
  refreshingCatalog.value = true
  try {
    const { previousLocator, locator } = await store.refreshCatalog()
    if (locator !== previousLocator && store.selectedLocator === locator && route.name === 'DataExplorer' &&
        (!route.query.locator || route.query.locator === previousLocator)) {
      await replaceDataExplorerRoute(locator)
    }
    ElMessage.success(t('manager.explorer.refreshSuccess'))
  } catch (error) {
    ElMessage.error(t('manager.explorer.refreshFailed', { error: error.message }))
  } finally {
    refreshingCatalog.value = false
  }
}

// 事件处理：节点选择（从 ExplorerTree 组件触发）
const handleNodeSelect = async ({ node, locator }, options = {}) => {
  try {
    const loc = parseLocator(locator)
    locatorFailure.value = null
    if (!options.prepared) store.clearPreview()
    store.selectNodeContext(node, locator)
    if (options.updateRoute !== false) {
      activeTab.value = 'preview'
      await replaceDataExplorerRoute(locator, activeTab.value)
    }

    if (store.selectedLocator !== locator) return

    if (loc.nodeId && node.hasChildren && !node.loaded) {
      await store.loadNodeChildren(locator)
    }

    if (store.selectedLocator !== locator) return

    if (loc.itemId) {
      if (activeTab.value === 'preview' && store.isEngineAvailable(loc.engineId)) {
        await store.loadPreview(locator, 1)
      }
    }
  } catch (error) {
    if (store.selectedLocator !== locator) return
    console.error('加载节点数据失败:', error)
    recordPreviewFailure(error)
  }
}

// 事件处理：搜索结果选择
const handleSearchResultSelect = async (result) => {
  const resultNode = result?.node || result
  const locator = resultNode?.locator || resultNode?.id
  if (!locator) {
    return
  }

  const loc = parseLocator(locator)
  if (!hasLocatorIdentity(loc)) {
    ElMessage.warning(t('manager.explorer.locateFailed'))
    return
  }

  locatorFailure.value = null
  store.reset()
  try {
    const revealed = await store.revealLocator(locator)
    if (!revealed) return
    const selected = await selectLocatedNode(revealed.path, revealed.node || resultNode, revealed.locator || locator)
    if (!selected) return
    ElMessage.success(t('manager.explorer.locateSuccess'))
  } catch (error) {
    console.error('定位资源失败:', error)
    recordPreviewFailure(error)
  }
}

// 事件处理：分页变化
const handlePageChange = async (payload) => {
  if (!store.selectedLocator || !parseLocator(store.selectedLocator)?.itemId || selectedEngineUnavailable.value) return
  const page = typeof payload === 'object' ? payload?.page || 1 : payload
  const pageSize = typeof payload === 'object' ? Number(payload?.pageSize || 0) : 0
  if (pageSize > 0) {
    store.pagination.pageSize = pageSize
  }

  try {
    await store.loadPreview(store.selectedLocator, page, store.selectedChildName, store.selectedRefPath, store.selectedNestedChildPath, store.selectedChildKey)
  } catch (error) {
    recordPreviewFailure(error)
  }
}

const handlePreviewRefresh = async () => {
  if (!store.selectedLocator || !parseLocator(store.selectedLocator)?.itemId || selectedEngineUnavailable.value) return
  try {
    await store.reloadPreview()
  } catch (error) {
    recordPreviewFailure(error)
  }
}

const handleItemRefreshed = (locator) => {
  if (locator !== store.selectedLocator) return
  itemMetadataRevision.value += 1
  if (activeTab.value === 'preview') return handlePreviewRefresh()
  if (activeTab.value === 'lineage' || activeTab.value === 'attributes') store.clearPreview()
}

const handleChildChange = async (payload) => {
  const childName = typeof payload === 'string' ? payload : payload?.childName
  const childKey = typeof payload === 'object' ? payload?.childKey || '' : ''
  const refPath = typeof payload === 'object' ? payload?.refPath || '' : ''
  const nestedChildPath = typeof payload === 'object' ? payload?.nestedChildPath || '' : ''
  const refSwitch = typeof payload === 'object' && payload?.refSwitch
  if (!store.selectedLocator || selectedEngineUnavailable.value || (!childName && !refPath && !nestedChildPath && !refSwitch)) return
  try {
    if (activeTab.value !== 'preview') {
      activeTab.value = 'preview'
      await replaceDataExplorerRoute(store.selectedLocator, activeTab.value)
    }
    await store.loadPreview(store.selectedLocator, 1, childName, refPath, nestedChildPath, childKey)
  } catch (error) {
    recordPreviewFailure(error)
  }
}

const handleTabChange = async (tab) => {
  const normalizedTab = normalizeDataExplorerTab(tab)
  await replaceDataExplorerRoute(store.selectedLocator, normalizedTab)
}

const handleOpenCatalog = async (entryId) => {
  if (!entryId) return
  await openConsoleRoute(buildCatalogEntryConsoleRoute(entryId))
}

const handleOpenNode = async (locator) => {
  if (!locator) return
  store.selectNodeContext(nodeContextFromLocator(locator), locator)
  const node = store.selectedNode
  if (!node) return
  await handleNodeSelect({ node, locator })
}

const scrollToLocatedNode = async (path, locator) => {
  await nextTick()
  if (store.selectedLocator !== locator) return false
  if (await treeRef.value?.scrollToNode(locator, { block: 'center' })) {
    return true
  }
  for (let i = path.length - 1; i >= 0; i -= 1) {
    if (store.selectedLocator !== locator) return false
    const fallbackLocator = path[i]?.locator || path[i]?.id
    if (fallbackLocator && await treeRef.value?.scrollToNode(fallbackLocator, { block: 'center' })) {
      return true
    }
  }
  return false
}

// 祖先链已确认目标。只有树的滚动需要等展开动画，预览可以同时开始。
const selectLocatedNode = async (path, node, locator, options) => {
  if (store.selectedLocator !== locator) return false
  await Promise.all([
    scrollToLocatedNode(path || [], locator),
    handleNodeSelect({ node, locator }, options)
  ])
  return store.selectedLocator === locator
}

const ensureEnginesLoaded = () => {
  if (store.engines.length > 0) {
    return Promise.resolve(store.engines)
  }
  if (engineInitializationPromise) {
    return engineInitializationPromise
  }
  const task = store.loadEngines()
    .then(engines => {
      engineInitializationErrorShown.value = false
      return engines
    })
    .catch(error => {
      if (!engineInitializationErrorShown.value) {
        engineInitializationErrorShown.value = true
        ElMessage.error(t('manager.explorer.initFailed', { error: error.message }))
      }
      throw error
    })
    .finally(() => {
      if (engineInitializationPromise === task) {
        engineInitializationPromise = null
      }
    })
  engineInitializationPromise = task
  return task
}

let pendingRouteReveal = null

const locateRouteLocator = async (targetLocator, options = {}) => {
  locatorFailure.value = null
  store.reset()
  let loc = parseLocator(targetLocator)
  if (!loc?.engineId) {
    console.warn('[DataExplorer] 无效 locator:', targetLocator)
    return
  }
  if (!hasLocatorIdentity(loc)) {
    let resolvedLocator
    try {
      resolvedLocator = await resolveLocatorIdentity(targetLocator)
    } catch (error) {
      console.warn('[DataExplorer] 路径 locator 无法解析 Meta 身份:', targetLocator, error)
    }
    if (!resolvedLocator || resolvedLocator === targetLocator) {
      console.warn('[DataExplorer] locator 缺少 node_id/item_id，拒绝定位:', targetLocator)
      ElMessage.warning(t('manager.explorer.locateFailed'))
      return
    }
    if (route.query.locator === targetLocator) {
      await router.replace({
        name: 'DataExplorer',
        query: buildDataExplorerQuery(resolvedLocator, activeTab.value, routePreviewMode.value)
      })
    }
    return
  }
  const pending = { locator: targetLocator }
  pendingRouteReveal = pending
  let revealed
  try {
    revealed = await store.revealLocator(targetLocator, {
      enginesReady: options.enginesReady, signal: options.signal,
      prepare: options.signal && activeTab.value === 'preview'
        ? current => prepareLocatedFile(store, targetLocator, loc, options.enginesReady,
          () => current() && activeTab.value === 'preview' && route.query.locator === targetLocator)
        : undefined
    })
  } finally {
    if (pendingRouteReveal === pending) pendingRouteReveal = null
  }
  if (!revealed) return
  const revealedLocator = revealed.locator || targetLocator
  const targetNode = revealed.node || nodeContextFromLocator(revealedLocator, { type: loc.type })
  const selected = await selectLocatedNode(revealed.path, targetNode, revealedLocator, {
    updateRoute: false, prepared: revealed.prepared
  })
  if (!selected || route.name !== 'DataExplorer' || route.query.locator !== targetLocator) return

  if (revealedLocator !== targetLocator) {
    await replaceDataExplorerRoute(revealedLocator, activeTab.value)
  }
  if (options.notifySuccess !== false) {
    ElMessage.success(t('manager.explorer.locateSuccess'))
  }
}

const refreshEngineStatuses = async () => {
  const targetLocator = String(store.selectedLocator || route.query.locator || '').trim()
  const targetEngineID = targetLocator ? parseLocator(targetLocator)?.engineId : null
  const wasAvailable = targetEngineID ? store.isEngineAvailable(targetEngineID) : false
  try {
    await store.loadEngines({ silent: true })
    if (!targetEngineID) return
    if (refreshingCatalog.value || targetLocator !== String(store.selectedLocator || route.query.locator || '').trim()) return

    const isAvailable = store.isEngineAvailable(targetEngineID)
    if (!isAvailable) {
      store.clearPreview()
      return
    }
    // 定位完成前 selectedNode 为空，轮询不能重置仍在加载的同一条路径。
    if (pendingRouteReveal?.locator === targetLocator) return
    if (!wasAvailable || !store.selectedNode) {
      await locateRouteLocator(targetLocator, { notifySuccess: false })
    }
  } catch (error) {
    console.warn('[DataExplorer] 刷新引擎状态失败:', error)
  }
}

// 初始化
onMounted(async () => {
  engineStatusTimer = window.setInterval(refreshEngineStatuses, ENGINE_STATUS_REFRESH_INTERVAL_MS)
  try {
    await ensureEnginesLoaded()
    if (activeTab.value === 'preview' && store.selectedLocator === route.query.locator &&
        !store.previewData && !store.previewError && !store.previewLoading) {
      await handlePreviewRefresh()
    }
  } catch {
    // ensureEnginesLoaded 统一展示一次初始化错误；状态轮询会继续恢复。
  }
})

onBeforeUnmount(() => {
  store.discardLocatedFile()
  if (engineStatusTimer) {
    window.clearInterval(engineStatusTimer)
    engineStatusTimer = 0
  }
})

watch(() => route.query, async (query) => {
  if (route.name !== 'DataExplorer') return
  const routeState = resolveDataExplorerRouteState(query)
  const previousTab = activeTab.value
  activeTab.value = routeState.tab
  routePreviewMode.value = routeState.preview
  if (routeState.changed) {
    const location = { name: 'DataExplorer', query: routeState.query }
    if (route.fullPath !== router.resolve(location).fullPath) {
      await navigateManagerRoute(router, location, { history: 'replace' })
    }
  }
  // 节点定位负责首次预览；同一资源的视图切换（含浏览器历史恢复）在这里读取。
  if (routeState.tab === 'preview' && previousTab !== 'preview' &&
      store.selectedLocator === query.locator) {
    await handlePreviewRefresh()
  }
}, { immediate: true })

// 监听 locator 变化，根据标准资源身份定位和选中对象。
watch(() => route.query.locator, async (locator, _, onCleanup) => {
  if (route.name !== 'DataExplorer') return
  const targetLocator = String(locator || '').trim()
  if (!targetLocator) {
    return
  }

  if (targetLocator === store.selectedLocator) {
    return
  }

  // 文件直达时，两项读取只依赖已登录的用户和 locator。
  // 正式选择和展示始终等待引擎初始化及 Meta 定位。单文件可在独立核验后提前读取。
  if (route.query.locator !== targetLocator) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const loc = parseLocatorSafe(targetLocator)
  const parallel = !store.engines.length && activeTab.value === 'preview' &&
    loc.engineId > 0 && loc.type === 'file' && loc.itemId
  try {
    const enginesReady = ensureEnginesLoaded()
    if (!parallel) await enginesReady
    if (controller.signal.aborted) return
    await locateRouteLocator(targetLocator, {
      enginesReady: parallel ? enginesReady : undefined,
      signal: controller.signal
    })
  } catch (error) {
    if (controller.signal.aborted || engineInitializationErrorShown.value || route.query.locator !== targetLocator) return
    console.error('[DataExplorer] 定位失败:', error)
    recordPreviewFailure(error)
  }
}, { immediate: true })

</script>

<style scoped>
.data-explorer {
  height: 100%;
  min-width: 0;
  min-height: 0;
  container-type: inline-size;
  display: flex;
  flex-direction: column;
  background: var(--addp-bg-secondary) !important;
}

.split-container {
  flex: 1;
  display: grid;
  gap: 0;
  overflow: hidden;
  grid-template-rows: 1fr;
  grid-template-columns: min(var(--explorer-tree-width), 40%) 8px minmax(0, 1fr);
  min-width: 0;
  min-height: 0;
  background: var(--addp-bg-secondary) !important;
}

.tree-container {
  height: 100%;
  min-height: 0;
  min-width: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--addp-bg-primary) !important;
}

.preview-container {
  height: 100%;
  display: flex;
  flex-direction: column;
  min-height: 0;
  min-width: 0;
  overflow: hidden;
}

@container (max-width: 550px) {
  .split-container {
    grid-template-columns: 40% 8px minmax(0, 1fr);
  }

  .split-container > .splitter {
    pointer-events: none;
    cursor: default;
  }
}

.engine-unavailable-panel {
  padding: 24px;
}

.engine-unavailable-panel__description {
  margin: 8px 0 16px;
  line-height: 1.6;
}

.engine-unavailable-panel__facts {
  display: grid;
  gap: 10px;
  margin: 0;
}

.engine-unavailable-panel__facts > div {
  display: grid;
  grid-template-columns: 96px minmax(0, 1fr);
  gap: 12px;
}

.engine-unavailable-panel__facts dt {
  color: var(--el-text-color-secondary);
}

.engine-unavailable-panel__facts dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}
</style>

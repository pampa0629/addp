<template>
  <div class="explorer-tree">
    <!-- 加载状态：显示骨架屏 -->
    <el-skeleton
      v-if="loading"
      :rows="8"
      animated
      class="skeleton-loader"
    >
      <template #template>
        <el-skeleton-item variant="h3" style="width: 60%; margin-bottom: 20px;" />
        <div style="padding: 14px;">
          <el-skeleton-item variant="text" style="width: 40%; margin-bottom: 12px;" />
          <el-skeleton-item variant="text" style="width: 60%; margin-left: 20px; margin-bottom: 12px;" />
          <el-skeleton-item variant="text" style="width: 55%; margin-left: 20px; margin-bottom: 12px;" />
        </div>
        <div style="padding: 14px;">
          <el-skeleton-item variant="text" style="width: 45%; margin-bottom: 12px;" />
          <el-skeleton-item variant="text" style="width: 50%; margin-left: 20px; margin-bottom: 12px;" />
        </div>
        <div style="padding: 14px;">
          <el-skeleton-item variant="text" style="width: 35%; margin-bottom: 12px;" />
        </div>
      </template>
    </el-skeleton>

    <!-- 正常状态：显示树 -->
    <template v-else>
      <div
        v-if="activeScan.visible"
        class="scan-status"
      >
        <div class="scan-status__header">
          <span class="scan-status__title">{{ activeScan.title }}</span>
          <span class="scan-status__percent" :title="t('manager.explorer.scanProgress.itemRatio')">{{ !scanView.totalKnown ? t('manager.explorer.scanProgress.totalPending') : scanView.indeterminate ? scanView.title : `${scanView.percent}%` }}</span>
        </div>
        <el-button v-if="cancellableRunId" size="small" :disabled="cancelling" @click="cancelNodeScan">
          {{ t(cancelling ? 'manager.explorer.cancellingScan' : 'manager.explorer.cancelScan') }}
        </el-button>
        <div v-if="scanView.indeterminate" class="scan-status__indeterminate" role="progressbar" :aria-label="activeScan.title" />
        <el-progress
          v-else
          :percentage="scanView.percent"
          :status="activeScan.status"
          :stroke-width="6"
          :show-text="false"
        />
        <div v-if="activeScan.detail" class="scan-status__detail">{{ activeScan.detail }}</div>
        <div v-for="(line, index) in scanView.lines" :key="index" class="scan-status__metric">{{ line }}</div>
        <div v-if="scanView.timing" class="scan-status__timing">{{ scanView.timing }}</div>
        <div v-if="scanView.stale" class="scan-status__stale">{{ t('manager.explorer.scanProgress.stale') }}</div>
      </div>

      <ResourceTree
        ref="resourceTreeRef"
        :tree-data="treeData"
        :loading="refreshingCatalog"
        v-model:expanded-keys="expandedKeys"
        :default-expand-root="false"
        :current-node-key="currentNodeKey"
        :node-actions="nodeActions"
        :node-class-name="resolveNodeClassName"
        :expand-on-click-node="true"
        :title="t('manager.explorer.storageEngines')"
        :count-text="(count) => t('manager.explorer.countText', { count })"
        @refresh="handleRefresh"
        @node-click="handleNodeClick"
        @node-action="handleNodeAction"
        @node-expand="handleNodeExpand"
        @node-collapse="handleNodeCollapse"
      >
        <template #node-label="{ data }">
          <span
            class="explorer-node-label"
            :title="data.label"
            :data-testid="isCatalogRootNode(data) ? 'engine-node' : undefined"
            :data-engine-id="isCatalogRootNode(data) ? String(data.engineId) : undefined"
            :data-engine-state="isCatalogRootNode(data) ? data.engineState : undefined"
            :data-connection-status="isCatalogRootNode(data) ? data.connectionStatus : undefined"
          >
            <span class="explorer-node-label__text">{{ data.type === 'keyspace' ? t('engine.term.keyspace') : data.label }}</span>
            <el-tag
              v-if="isCatalogRootNode(data) && !isNodeEngineAvailable(data)"
              size="small"
              type="warning"
              effect="plain"
            >
              {{ engineStatusLabel(data) }}
            </el-tag>
          </span>
        </template>
      </ResourceTree>
    </template>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { useI18n } from 'vue-i18n'
import { ResourceTree } from '@addp/common-frontend'
import { parseLocator } from '@addp/common-frontend'
import { dataExplorerAPI } from '@/api/dataExplorer'
import { useExplorerStore } from '@/stores/explorer'
import { executionFailurePresentation } from '@common-ui/utils/executionFailure.mjs'
import {
  resolveCanonicalNodeSelection,
  resourceTreeRefreshKind
} from '@/utils/dataExplorerSelection'

import { scanProgressView } from '@/utils/scanProgress'

const { t } = useI18n()

// Props
const props = defineProps({
  loading: {
    type: Boolean,
    default: false
  },
  refreshingCatalog: Boolean
})

// Emits
const emit = defineEmits(['node-select', 'item-refreshed', 'refresh'])

const store = useExplorerStore()
const resourceTreeRef = ref(null)
const catalogRootLoadPromises = new Map()
let selectionRequestSeq = 0
let scanStatusTimer = 0
const scanClock = ref(Date.now())
const scanRun = ref(null)
const cancelRequests = ref(new Set())
const cancellableRunId = computed(() => {
  const run = scanRun.value
  return run?.scan_context?.node_refresh && ['pending', 'running'].includes(run.status) ? run.execution_id : ''
})
const cancelling = computed(() => cancelRequests.value.has(cancellableRunId.value) || scanRun.value?.scan_context?.cancellation_requested)

async function cancelNodeScan() {
  const id = cancellableRunId.value
  if (!id || cancelling.value) return
  cancelRequests.value.add(id)
  try {
    // Acceptance only records intent. The existing poll owns the terminal state.
    await dataExplorerAPI.cancelOwnNodeScan(id)
  } catch (error) {
    cancelRequests.value.delete(id)
    if (cancellableRunId.value === id) {
      ElMessage.error(error?.response?.data?.error || t('manager.explorer.cancelScanFailed'))
    }
  }
}

let scanClockTimer = 0
const scanView = computed(() => scanProgressView(scanRun.value || { progress: activeScan.value.percent }, t, scanClock.value))
onBeforeUnmount(() => {
  selectionRequestSeq += 1
  cancelScanStatusTimer()
  window.clearInterval(scanClockTimer)
})
function startScanClock() {
  scanClock.value = Date.now()
  if (!scanClockTimer) scanClockTimer = window.setInterval(() => { scanClock.value = Date.now() }, 1000)
}
const activeScan = ref({
  visible: false,
  title: '',
  detail: '',
  percent: 0,
  status: ''
})

// 节点操作（根据节点类型动态生成）
const nodeActions = computed(() => {
  return [
    {
      id: 'refresh-node',
      name: 'refresh-node',
      label: t('manager.explorer.refresh'),
      tooltip: t('manager.explorer.refreshNodeTooltip'),
      icon: 'Refresh',
      disabled: (node) => !isNodeEngineAvailable(node) || store.isRefreshing(node.locator || node.id),
      loading: (node) => store.isRefreshing(node.locator || node.id, 'basic'),
      visible: (node) => refreshKindForNode(node) === 'node'
    },
    {
      id: 'refresh-item',
      name: 'refresh-item',
      label: t('manager.explorer.refresh'),
      tooltip: t('manager.explorer.refreshItemTooltip'),
      icon: 'Refresh',
      disabled: (node) => !isNodeEngineAvailable(node),
      visible: (node) => refreshKindForNode(node) === 'item'
    }
  ]
})

// 计算属性：树的顶层节点（catalog root 列表）
const treeData = computed(() => {
  return store.catalogRootNodes
})

// 计算属性：展开的节点 keys
const expandedKeys = computed({
  get: () => {
    return Array.from(store.expandedLocators)
  },
  set: (keys) => {
    if (props.refreshingCatalog) return
    store.expandedLocators = new Set(keys)
  }
})

// 计算属性：当前选中的节点 key
const currentNodeKey = computed(() => store.selectedLocator || '')


const handleRefresh = () => emit('refresh')

// 事件处理：节点点击
const handleNodeClick = async (node) => {
  if (props.refreshingCatalog) return
  const requestSeq = ++selectionRequestSeq
  store.cancelLocatorReveal()
  const locatorRequestSeq = store.selectionRequestSeq
  const treeRevision = store.treeRevision
  const selectionIsCurrent = () => requestSeq === selectionRequestSeq &&
    locatorRequestSeq === store.selectionRequestSeq && treeRevision === store.treeRevision
  let selectedNode = node
  let locator = node.locator || node.id

  if (isCatalogRootNode(node) && node.engineId && !node.loaded) {
    try {
      const resolved = await resolveCanonicalNodeSelection({
        node,
        locator,
        loadTree: loadCatalogRoot
      })
      selectedNode = resolved.node
      locator = resolved.locator
    } catch {
      // 资源加载失败由 node-expand 统一报告；选择只等待规范根身份。
      return
    }
  }

  if (!selectionIsCurrent()) return
  // 选择节点
  store.selectNode(locator)
  emit('node-select', { node: selectedNode, locator })
}

// 事件处理：节点操作
const handleNodeAction = async ({ node, action }) => {
  const locator = node.locator || node.id

  if (!isNodeEngineAvailable(node)) {
    ElMessage.warning(t('manager.explorer.engineUnavailableAction'))
    return
  }

  if (action === 'refresh-node' || action === 'refresh-item') {
    try {
      if (resourceTreeRefreshKind(locator) === 'node') {
        const result = await store.refreshNode(locator, scanHooks)
        if (result?.cancelled) return
      } else {
        startScanStatus(t('manager.explorer.scanSubmitting'), t('manager.explorer.scanSubmitting'))
        await store.refreshItem(locator)
        emit('item-refreshed', locator)
      }
      completeScanStatus()
      ElMessage.success(t('manager.explorer.scanCompleted'))
    } catch (error) {
      if (error?.response?.status === 409 && error?.response?.data?.error_code === 'scan_scope_active') {
        ElMessage.warning(error.response.data.error)
        return
      }
      failScanStatus(error)
      ElMessage.error(t('manager.explorer.refreshFailed', { error: scanFailureMessage(error) }))
    }
    return
  }
}

// 事件处理：节点展开（优化版 - 使用增量加载）
const handleNodeExpand = async (node) => {
  if (props.refreshingCatalog) return
  const treeRevision = store.treeRevision
  const locator = node.locator || node.id
  store.expandNode(locator)

  // 如果是 catalog root 节点且未加载过，懒加载其内容
  if (isCatalogRootNode(node) && node.engineId && !node.loaded) {
    try {
      const catalogRoot = await loadCatalogRoot(node.engineId)
      if (treeRevision !== store.treeRevision) return
      replaceExpandedLocator(locator, catalogRoot?.locator || catalogRoot?.id)
    } catch (error) {
      if (treeRevision !== store.treeRevision) return
      store.collapseNode(locator)
      console.error('加载引擎内容失败:', error)
      ElMessage.error(t('manager.explorer.loadEngineFailed', { error: error.message }))
    }
    return
  }

  // 使用增量加载替代全量重载：容器节点首次展开时，只加载该节点的直接子节点。
  const loc = parseLocator(locator)
  if (loc?.nodeId && node.hasChildren && !node.loaded) {
    try {
      await store.loadNodeChildren(locator)
    } catch (error) {
      console.error('增量加载子节点失败:', error)
      ElMessage.error(t('manager.explorer.loadChildrenFailed', { error: error.message }))
    }
  }
}

// 事件处理：节点折叠
const handleNodeCollapse = (node) => {
  if (props.refreshingCatalog) return
  store.cancelLocatorReveal()
  const locator = node.locator || node.id
  store.collapseNode(locator)
}

const rootTypes = new Set(['root', 'server', 'service'])

const isCatalogRootNode = (node) => {
  const fullName = node?.metadata?.full_name
  return !!node && rootTypes.has(node.type) && (fullName === '' || (node.locator || node.id || '').includes('/path/?'))
}

const replaceExpandedLocator = (previousLocator, nextLocator) => {
  if (!nextLocator || nextLocator === previousLocator) return
  if (!store.expandedLocators.has(previousLocator)) return
  store.collapseNode(previousLocator)
  store.expandNode(nextLocator)
}

const loadCatalogRoot = (engineId) => {
  const id = Number(engineId)
  const key = `${store.treeRevision}:${id}`
  const existing = catalogRootLoadPromises.get(key)
  if (existing) return existing

  const request = store.loadTree(id).then((root) => {
    const loc = parseLocator(root?.locator || root?.id || '')
    if (loc?.engineId !== id || !loc.nodeId) {
      throw new Error('resource tree root is missing node_id')
    }
    return root
  }).finally(() => {
    if (catalogRootLoadPromises.get(key) === request) {
      catalogRootLoadPromises.delete(key)
    }
  })
  catalogRootLoadPromises.set(key, request)
  return request
}

const nodeEngineID = (node) => {
  if (node?.engineId) return node.engineId
  const locator = node?.locator || node?.id
  return locator ? parseLocator(locator)?.engineId : null
}

const refreshKindForNode = (node) => {
  const locator = node?.locator || node?.id || ''
  try {
    return resourceTreeRefreshKind(locator)
  } catch {
    return ''
  }
}

const isNodeEngineAvailable = (node) => store.isEngineAvailable(nodeEngineID(node))

const engineStatusLabel = (node) => t(`common.engineStatus.${store.engineState(nodeEngineID(node))}`)

const resolveNodeClassName = (node) => isNodeEngineAvailable(node) ? '' : 'engine-resource-offline'

function startScanStatus(title, detail, percent = 0) {
  scanRun.value = null
  cancelScanStatusTimer()
  activeScan.value = {
    visible: true,
    title,
    detail,
    percent: clampScanPercent(percent),
    status: ''
  }
}

function updateScanStatusFromRun(run, title = '') {
  cancelScanStatusTimer()
  scanRun.value = run
  if (!cancellableRunId.value) cancelRequests.value.delete(run.execution_id)
  startScanClock()
  const view = scanProgressView(run, t)
  activeScan.value = {
    visible: true,
    title: title || view.title || scanTitleFromRun(run),
    detail: run?.scan_progress ? '' : scanDetailFromRun(run),
    percent: view.percent,
    status: ''
  }
}

function failScanStatus(error) {
  cancelScanStatusTimer()
  if (error?.execution) scanRun.value = error.execution
  else scanRun.value = { status: 'failed', progress: activeScan.value.percent }
  window.clearInterval(scanClockTimer)
  scanClockTimer = 0
  activeScan.value = {
    visible: true,
    title: t('manager.explorer.scanFailed'),
    detail: scanFailureMessage(error),
    percent: 100,
    status: 'exception'
  }
}

function scanFailureMessage(error) {
  return error?.execution
    ? executionFailurePresentation(error.execution.error_details, t).reason
    : error?.response?.data?.error || error?.message || t('manager.explorer.scanFailed')
}

function cancelledScanStatus(run) {
  cancelScanStatusTimer()
  window.clearInterval(scanClockTimer)
  scanClockTimer = 0
  scanRun.value = run
  activeScan.value = {
    visible: true, title: t('manager.explorer.scanCancelled'), detail: '',
    percent: clampScanPercent(run.progress), status: 'warning'
  }
  scanStatusTimer = window.setTimeout(clearScanStatus, 5000)
}

function completeScanStatus() {
  cancelScanStatusTimer()
  scanRun.value = { ...scanRun.value, status: 'success', progress: 100 }
  window.clearInterval(scanClockTimer)
  scanClockTimer = 0
  activeScan.value = {
    visible: true,
    title: t('manager.explorer.scanCompleted'),
    detail: '',
    percent: 100,
    status: 'success'
  }
  scanStatusTimer = window.setTimeout(() => {
    clearScanStatus()
  }, 5000)
}

function clearScanStatus() {
  cancelScanStatusTimer()
  scanRun.value = null
  window.clearInterval(scanClockTimer)
  scanClockTimer = 0
  activeScan.value = {
    visible: false,
    title: '',
    detail: '',
    percent: 0,
    status: ''
  }
}

function cancelScanStatusTimer() {
  if (scanStatusTimer) {
    window.clearTimeout(scanStatusTimer)
    scanStatusTimer = 0
  }
}

function scanTitleFromRun(run) {
  const status = String(run?.status || '').toLowerCase()
  if (status === 'pending') {
    return t('manager.explorer.scanSubmitted')
  }
  if (status === 'running') {
    return t('manager.explorer.scanRunning')
  }
  return t('manager.explorer.scanSubmitted')
}

function scanDetailFromRun(run) {
  return run?.current_step || t('manager.explorer.scanWaiting')
}

function clampScanPercent(value) {
  return Math.max(0, Math.min(100, Math.round(value)))
}

const scanHooks = {
  onSubmitted: (run) => updateScanStatusFromRun(run, t('manager.explorer.scanSubmitted')),
  onProgress: updateScanStatusFromRun,
  onScanCompleted: (run) => updateScanStatusFromRun(run, t('manager.explorer.treeRefreshing')),
  onCompleted: completeScanStatus,
  onCancelled: cancelledScanStatus,
  onFailed: failScanStatus
}

// 暴露方法供父组件调用
defineExpose({
  scanHooks,
  expandNode: (locator) => store.expandNode(locator),
  collapseNode: (locator) => store.collapseNode(locator),
  scrollToNode: (locator, options) => resourceTreeRef.value?.scrollToNode(locator, options)
})
</script>

<style scoped>
.explorer-tree {
  flex: 1;
  min-height: 0;
  min-width: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.skeleton-loader {
  padding: 20px;
}

.scan-status__indeterminate {
  height: 6px;
  overflow: hidden;
  border-radius: 3px;
  background: var(--el-border-color-light);
}
.scan-status__indeterminate::after {
  content: '';
  display: block;
  height: 100%;
  width: 25%;
  border-radius: inherit;
  background: var(--el-color-primary);
  animation: scan-indeterminate 1.6s ease-in-out infinite alternate;
}
@keyframes scan-indeterminate { to { transform: translateX(300%); } }
@media (prefers-reduced-motion: reduce) { .scan-status__indeterminate::after { animation: none; } }
.scan-status__metric, .scan-status__timing, .scan-status__stale {
  margin-top: 5px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
  overflow-wrap: anywhere;
}
.scan-status__stale { color: var(--el-color-warning); }
.scan-status {
  flex: 0 0 auto;
  max-height: 45vh;
  overflow-y: auto;
  position: sticky;
  top: 0;
  z-index: 3;
  padding: 10px 12px;
  border-bottom: 1px solid var(--el-border-color);
  background: var(--el-bg-color);
}

.scan-status__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 6px;
  font-size: 12px;
}

.scan-status__title {
  min-width: 0;
  overflow: hidden;
  color: var(--el-text-color-primary);
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.scan-status__percent {
  flex: 0 0 auto;
  color: var(--el-text-color-secondary);
  font-variant-numeric: tabular-nums;
}

.scan-status__detail {
  margin-top: 6px;
  overflow: hidden;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.explorer-node-label {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: 8px;
}

.explorer-node-label__text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

:deep(.node-action.loading .el-icon) {
  animation: rotating 2s linear infinite;
}

:deep(.engine-resource-offline .tree-node) {
  opacity: 0.68;
}
</style>

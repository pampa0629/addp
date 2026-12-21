<template>
  <div class="task-panel">
    <ResourceTree
      ref="resourceTree"
      :current-node-key="currentNodeKey"
      :tree-data="treeData"
      :loading="initialLoading"
      :title="t('orchestrator.taskPanel.title')"
      v-model:filter-text="filterText"
      v-model:expanded-keys="expandedKeys"
      :filter-placeholder="t('orchestrator.taskPanel.searchPlaceholder')"
      :default-expand-root="false"
      :empty-text="t('orchestrator.taskPanel.emptyText')"
      :filter-empty-text="t('orchestrator.taskPanel.filterEmptyText')"
      :show-count="false"
      :show-refresh-button="false"
      card-shadow="never"
      height="100%"
    >
      <template #header-actions>
        <el-tooltip :content="t('orchestrator.taskPanel.refreshTooltip')" placement="bottom">
          <el-button
            size="small"
            :loading="loading"
            :disabled="loading"
            :aria-label="t('orchestrator.taskPanel.refreshTooltip')"
            @click="refreshAll"
          >
            <el-icon><Refresh /></el-icon>
          </el-button>
        </el-tooltip>
      </template>

      <!-- 自定义节点渲染 -->
      <template #node="{ data }">
        <div
          class="tree-node"
          :class="{
            'task-node': data.type === 'task',
            'module-node': data.type === 'module',
            'task-type-node': data.type === 'taskType'
          }"
          :draggable="data.type === 'task'"
          @dragstart="startDrag(data, $event)"
        >
          <!-- 模块节点 -->
          <template v-if="data.type === 'module'">
            <el-icon class="module-icon"><FolderOpened /></el-icon>
            <span class="module-name" :title="data.label">{{ data.label }}</span>
            <el-icon v-if="data.metadata?.loading" class="task-loading module-loading is-loading">
              <Loading />
            </el-icon>
            <el-tag
              v-else-if="!data.metadata?.available"
              size="small"
              type="warning"
              effect="plain"
            >
              {{ data.metadata?.enabled ? t('orchestrator.taskPanel.offline') : t('orchestrator.taskPanel.disabled') }}
            </el-tag>
            <el-badge
              v-else-if="data.metadata?.taskCount"
              :value="data.metadata.taskCount"
              class="task-count-badge"
            />
          </template>

          <!-- 任务类型节点 -->
          <template v-else-if="data.type === 'taskType'">
            <el-icon class="task-type-icon"><FolderOpened /></el-icon>
            <span class="task-type-name" :title="data.label">{{ data.label }}</span>
            <el-icon v-if="data.metadata?.loading" class="task-loading task-type-loading is-loading">
              <Loading />
            </el-icon>
            <el-tooltip
              v-else-if="data.metadata?.loadFailed"
              :content="t('orchestrator.taskPanel.taskTypeLoadFailed')"
              placement="right"
            >
              <el-icon class="task-load-error"><WarningFilled /></el-icon>
            </el-tooltip>
            <el-badge
              v-else
              :value="data.metadata?.taskCount || 0"
              class="task-count-badge"
            />
            <el-tooltip
              v-if="data.metadata?.createUrl"
              :content="data.metadata?.available
                ? t('orchestrator.taskPanel.createTaskTooltip')
                : t('orchestrator.taskPanel.providerUnavailable')"
              placement="right"
            >
              <el-button
                class="node-icon-button"
                size="small"
                link
                type="primary"
                :disabled="!data.metadata?.available"
                @click.stop="openCreateTask(data)"
              >
                <el-icon><Plus /></el-icon>
              </el-button>
            </el-tooltip>
          </template>

          <!-- 任务节点 -->
          <template v-else-if="data.type === 'task'">
            <el-icon class="drag-icon"><Rank /></el-icon>
            <span class="task-name" :title="data.label">{{ data.label }}</span>
            <div class="task-actions" @click.stop>
              <el-tag
                v-if="data.metadata?.status"
                size="small"
                :type="getStatusColor(data.metadata.status)"
              >
                {{ t(data.metadata.statusSource === 'execution' ? 'orchestrator.taskPanel.latestExecution' : 'orchestrator.taskPanel.taskStatus', { status: statusLabel(data.metadata.status) }) }}
              </el-tag>
              <el-tooltip
                :content="t('orchestrator.taskPanel.addToCanvas')"
                placement="right"
              >
                <el-button
                  class="node-icon-button"
                  size="small"
                  link
                  type="primary"
                  :aria-label="t('orchestrator.taskPanel.addToCanvas')"
                  @click.stop="addTaskToCanvas(data)"
                >
                  <el-icon><CirclePlus /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip
                v-if="data.metadata?.editUrl"
                :content="t('orchestrator.taskPanel.editTaskTooltip')"
                placement="right"
              >
                <el-button
                  class="node-icon-button"
                  size="small"
                  link
                  type="primary"
                  @click.stop="openEditTask(data)"
                >
                  <el-icon><Edit /></el-icon>
                </el-button>
              </el-tooltip>
            </div>
          </template>
        </div>
      </template>
    </ResourceTree>
  </div>
</template>

<script setup>
import { computed, ref, onMounted, nextTick, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CirclePlus, Edit, FolderOpened, Loading, Plus, Rank, Refresh, WarningFilled } from '@element-plus/icons-vue'
import { buildTaskOwnerUrl, ResourceTree } from '@addp/common-frontend'
import taskProvidersAPI from '../api/taskProviders'
import modulesApi from '../api/modules'
import { collectTaskPages } from '../utils/taskPages'
import { createConcurrencyLimiter } from '../utils/concurrency'
import { ElMessage } from 'element-plus'

const TASK_REQUEST_CONCURRENCY = 4
const { t } = useI18n()
const props = defineProps({ selectedTask: { type: Object, default: null } })
const emit = defineEmits(['add-task'])
const resourceTree = ref(null)
const currentNodeKey = ref(null)

const loading = ref(false)
const treeData = ref([])
const filterText = ref('')
const expandedKeys = ref([])
const initialLoading = computed(() => loading.value && treeData.value.length === 0)
const selectedTaskNode = computed(() => {
  const task = props.selectedTask
  if (!task) return null
  const provider = treeData.value.find(node => node.id === task.provider)
  const taskType = provider?.children.find(node => node.metadata.taskType === task.taskType)
  return taskType?.children.find(node => String(node.metadata.taskId) === String(task.taskId)) || null
})
watch(() => props.selectedTask, task => {
  // 只在显式选中时清除旧搜索，不能等到异步任务库加载完成后再清除。
  if (task?.revealSource) filterText.value = ''
})
watch([() => props.selectedTask, selectedTaskNode], ([task, node]) => {
  currentNodeKey.value = node?.id || null
  if (node && task.revealSource) revealTaskNode(node)
})

async function revealTaskNode(node) {
  // 清除搜索会恢复搜索前的展开状态，随后再展开精确的来源路径。
  await nextTick()
  if (filterText.value || currentNodeKey.value !== node.id) return
  const { provider, taskType } = node.metadata
  expandedKeys.value = [...new Set([...expandedKeys.value, provider, `${provider}-type-${taskType}`])]
  await nextTick()
  if (!filterText.value && currentNodeKey.value === node.id) {
    resourceTree.value?.scrollToNode(node.id, { block: 'nearest', behavior: 'instant' })
  }
}

onMounted(async () => {
  await loadAllTasks()
})

// 加载所有任务提供者及其任务
async function loadAllTasks() {
  loading.value = true
  try {
    // 1. 获取所有任务提供者
    const providers = await taskProvidersAPI.list()
    console.log('已加载任务提供者:', providers)

    const providerStates = providers.map(provider => ({
      provider,
      identifier: provider.module_name,
      available: provider.available === true,
      enabled: provider.enabled === true,
      taskCapabilities: parseTaskCapabilities(provider.capabilities)
    }))
    treeData.value = providerStates.map(buildProviderNode)
    if (!filterText.value) {
      expandedKeys.value = treeData.value.map(node => node.id)
    }

    // 所有 Provider 共用一个请求队列，每个任务类型完成后原位更新对应节点。
    const scheduleTaskRequest = createConcurrencyLimiter(TASK_REQUEST_CONCURRENCY)
    const failureCounts = await Promise.all(providerStates.map(async providerState => {
      if (!providerState.available) return 0
      try {
        return await loadProviderTasks(providerState, scheduleTaskRequest)
      } catch (error) {
        console.error(`加载任务提供者 ${providerState.identifier} 失败:`, error)
        markProviderLoadFailed(providerState.identifier)
        return providerState.taskCapabilities.length
      }
    }))
    console.log('树形数据已构建:', treeData.value)
    return failureCounts.reduce((sum, count) => sum + count, 0)
  } catch (error) {
    console.error('加载任务失败:', error)
    console.error('任务库树数据:', treeData.value)
    ElMessage.error(t('orchestrator.taskPanel.loadFailed'))
    return null
  } finally {
    loading.value = false
  }
}

// 加载单个任务提供者的任务
async function loadProviderTasks(providerState, scheduleTaskRequest) {
  const { identifier, taskCapabilities } = providerState
  console.log(`加载任务提供者任务: ${identifier}`)

  // 按 capabilities 中声明的 task_type 拉取任务，单个类型失败不丢弃其他已加载类型。
  const results = await Promise.all(taskCapabilities.map(async taskType => {
    try {
      const tasks = await collectTaskPages(page => scheduleTaskRequest(() => (
        modulesApi.listTasksByModule(identifier, { task_type: taskType.type, page, page_size: 100 })
      )))
      updateTaskTypeNode(identifier, taskType, tasks, false)
      return true
    } catch (error) {
      console.error(`加载任务提供者 ${identifier} 的 ${taskType.type} 任务失败:`, error)
      updateTaskTypeNode(identifier, taskType, [], true)
      return false
    }
  }))
  return results.filter(success => !success).length
}

function hasValue(value) {
  return value !== null && value !== undefined && String(value).trim() !== ''
}

function parseTaskCapabilities(capabilities) {
  const parsed = parseCapabilities(capabilities)
  const taskCapabilities = Array.isArray(parsed.task_capabilities) ? parsed.task_capabilities : []
  return taskCapabilities
    .filter(item => hasValue(item?.type) && !item.deprecated)
    .map(item => ({
      type: item.type,
      displayName: item.display_name || item.type,
      createUrl: item.create_url || '',
      editUrl: item.edit_url || ''
    }))
}

function parseCapabilities(capabilities) {
  if (!capabilities) return {}
  if (typeof capabilities === 'object') return capabilities
  try {
    return JSON.parse(capabilities)
  } catch (error) {
    return {}
  }
}

function buildProviderNode({ provider, identifier, available, enabled, taskCapabilities }) {
  return {
    id: identifier,
    label: provider.display_name || provider.name || identifier,
    type: 'module',
    metadata: {
      uniqueIdentifier: identifier,
      taskCount: 0,
      loading: available && taskCapabilities.length > 0,
      available,
      enabled
    },
    children: taskCapabilities.map(taskType => buildTaskTypeNode(identifier, taskType, [], {
      loading: available,
      available
    }))
  }
}

function buildTaskTypeNode(identifier, taskType, tasks, {
  loading = false,
  loadFailed = false,
  available = true
} = {}) {
  const children = tasks
    .filter(task => task.task_type === taskType.type)
    .map(task => buildTaskNode(identifier, task, taskType))
    .filter(Boolean)

  return {
    id: `${identifier}-type-${taskType.type}`,
    label: taskType.displayName,
    type: 'taskType',
    metadata: {
      provider: identifier,
      taskType: taskType.type,
      createUrl: taskType.createUrl,
      editUrl: taskType.editUrl,
      taskCount: children.length,
      loading,
      loadFailed,
      available
    },
    children
  }
}

function updateTaskTypeNode(identifier, taskType, tasks, loadFailed) {
  treeData.value = treeData.value.map(moduleNode => {
    if (moduleNode.id !== identifier) return moduleNode

    const children = moduleNode.children.map(node => (
      node.metadata?.taskType === taskType.type
        ? buildTaskTypeNode(identifier, taskType, tasks, { loadFailed })
        : node
    ))
    return {
      ...moduleNode,
      metadata: {
        ...moduleNode.metadata,
        taskCount: children.reduce((sum, child) => sum + (child.metadata?.taskCount || 0), 0),
        loading: children.some(child => child.metadata?.loading)
      },
      children
    }
  })
}

function markProviderLoadFailed(identifier) {
  treeData.value = treeData.value.map(moduleNode => {
    if (moduleNode.id !== identifier) return moduleNode
    const children = moduleNode.children.map(node => ({
      ...node,
      metadata: { ...node.metadata, loading: false, loadFailed: true }
    }))
    return {
      ...moduleNode,
      metadata: { ...moduleNode.metadata, loading: false },
      children
    }
  })
}

function buildTaskNode(identifier, task, taskTypeDef) {
  const taskType = task.task_type
  if (!hasValue(task.id) || !hasValue(taskType)) {
    return null
  }

  return {
    id: `${identifier}-${taskType}-task-${task.id}`,
    label: task.display_name || task.name || `Task ${task.id}`,
    type: 'task',
    metadata: {
      provider: identifier,
      taskType,
      taskId: task.id,
      graphId: task.graph_id,
      editUrl: taskTypeDef?.editUrl || '',
      status: task.last_execution_status || task.status || null,
      statusSource: task.last_execution_status ? 'execution' : 'task',
      enabled: task.enabled,
      parameters: task.parameters || {}
    }
  }
}

function openCreateTask(data) {
  if (!data.metadata?.available) {
    ElMessage.warning(t('orchestrator.taskPanel.providerUnavailable'))
    return
  }
  openOwnerUrl(data.metadata?.createUrl)
}

function openEditTask(data) {
  openOwnerUrl(data.metadata?.editUrl, {
    taskId: data.metadata?.taskId,
    graphId: data.metadata?.graphId
  })
}

function openOwnerUrl(rawUrl, replacements = {}) {
  if (!hasValue(rawUrl)) {
    ElMessage.warning(t('orchestrator.taskPanel.openUrlMissing'))
    return
  }

  const url = buildTaskOwnerUrl(rawUrl, replacements)
  window.open(url, '_blank', 'noopener,noreferrer')
}



// 刷新所有任务
async function refreshAll() {
  const failureCount = await loadAllTasks()
  if (failureCount === null) return
  if (failureCount > 0) {
    ElMessage.warning(t('orchestrator.taskPanel.refreshPartial'))
    return
  }
  ElMessage.success(t('orchestrator.taskPanel.refreshSuccess'))
}

function buildTaskNodeData(data) {
  if (data.type !== 'task' || !data.metadata) return

  return {
    provider: data.metadata.provider,
    taskType: data.metadata.taskType,
    taskId: data.metadata.taskId,
    graphId: data.metadata.graphId,
    editUrl: data.metadata.editUrl,
    name: data.label,
    parameters: data.metadata.parameters
  }
}

function addTaskToCanvas(data) {
  const nodeData = buildTaskNodeData(data)
  if (!nodeData) return
  filterText.value = ''
  currentNodeKey.value = data.id
  revealTaskNode(data)
  emit('add-task', nodeData)
}

// 拖拽任务到画布
function startDrag(data, event) {
  const nodeData = buildTaskNodeData(data)
  if (!nodeData) return

  console.log('拖拽任务数据:', nodeData)
  event.dataTransfer.setData('application/json', JSON.stringify(nodeData))
  event.dataTransfer.effectAllowed = 'copy'
}

function statusLabel(status) {
  const keys = { pending: 'statusPending', running: 'statusRunning', success: 'statusSuccess', failed: 'statusFailed', timeout: 'statusTimeout', cancelled: 'statusCancelled' }
  return keys[status] ? t(`orchestrator.executionList.${keys[status]}`) : t('orchestrator.taskPanel.statusOther', { status })
}

function getStatusColor(status) {
  const colors = {
    pending: 'info',
    running: 'warning',
    success: 'success',
    failed: 'danger',
    timeout: 'danger',
    cancelled: 'info',
    scheduled: 'primary'
  }
  return colors[status] || 'info'
}
</script>

<style scoped>
.task-panel {
  height: 100%;
  display: flex;
  flex-direction: column;
  background: var(--addp-bg-primary) !important;
  border-right: 1px solid var(--addp-border-color);
}

.task-panel :deep(.el-card) {
  border: none;
  border-right: 1px solid var(--addp-border-color);
}

.task-panel :deep(.el-card__header) {
  padding: 16px;
  border-bottom: 1px solid var(--addp-border-color);
}

/* 树节点样式 */
.tree-node {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 8px;
  border-radius: 4px;
  transition: all 0.3s;
  width: 100%;
  box-sizing: border-box;
}

/* 模块节点 */
.module-node {
  font-weight: 500;
  color: var(--addp-text-primary);
}

.module-node:hover {
  background-color: var(--addp-bg-secondary);
}

.module-icon {
  color: var(--el-color-primary);
  flex-shrink: 0;
}

.module-name {
  flex: 1;
  min-width: 0;
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.task-count-badge {
  margin-left: auto;
}

.task-loading {
  color: var(--addp-text-tertiary);
  flex-shrink: 0;
}

.task-load-error {
  color: var(--el-color-danger);
  flex-shrink: 0;
}

/* 任务类型节点 */
.task-type-node {
  font-weight: 500;
  color: var(--addp-text-primary);
}

.task-type-node:hover {
  background-color: var(--addp-bg-secondary);
}

.task-type-icon {
  color: var(--el-color-info);
  flex-shrink: 0;
}

.task-type-name {
  flex: 1;
  min-width: 0;
  font-size: 13px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-icon-button {
  width: 24px;
  height: 24px;
  padding: 0;
  flex-shrink: 0;
}

/* 任务节点 */
.task-node {
  cursor: move;
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr);
  padding: 8px;
  margin: 2px 0;
  border: 1px solid var(--addp-border-color);
  border-radius: 4px;
  background: var(--addp-bg-primary) !important;
}

.task-node:hover {
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.1);
  border-color: var(--el-color-primary);

}

.drag-icon {
  color: var(--addp-text-tertiary);
  flex-shrink: 0;
}

.task-name {
  min-width: 0;
  font-size: 14px;
  line-height: 1.5;
  white-space: normal;
  overflow-wrap: anywhere;
}

.task-actions {
  grid-column: 2;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  min-width: 0;
}
.task-actions :deep(.el-button + .el-button) { margin-left: 0; }
.task-actions :deep(.el-tag) {
  max-width: 100%;
  height: auto;
  white-space: normal;
  overflow-wrap: anywhere;
}

/* 覆盖 ResourceTree 的样式 */
.task-panel :deep(.tree-container) {
  padding: 8px;
}

.task-panel :deep(.el-tree-node__content) {
  height: auto !important;
  padding: 4px 0;
}

.task-panel :deep(.el-tree-node__children) {
  overflow: visible;
}

.task-panel :deep(.el-tree-node) {
  white-space: normal;
}

.task-panel :deep(.el-tree-node__expand-icon) {
  color: var(--addp-text-tertiary);
}
</style>

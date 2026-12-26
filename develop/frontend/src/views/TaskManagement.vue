<template>
  <div class="task-management-page">
    <!-- 工具栏 -->
    <div class="toolbar">
      <div class="toolbar-left">
        <h2>{{ t('develop.taskManagement.title') }}</h2>
        <el-dropdown v-if="authStore.hasPermission('develop.task.create')" @command="handleCreate">
          <el-button type="primary">
            <el-icon><Plus /></el-icon>
            {{ t('develop.taskManagement.newTask') }}
            <el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="query">{{ t('develop.taskManagement.typeQuery') }}</el-dropdown-item>
              <el-dropdown-item command="workflow">{{ t('develop.taskManagement.typeWorkflow') }}</el-dropdown-item>
              <el-dropdown-item command="script">{{ t('develop.taskManagement.typeScript') }}</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
        <MonitorExecutionsButton module="develop" :task-type="filters.dev_type">{{ t('develop.taskManagement.allExecutionRecords') }}</MonitorExecutionsButton>
        <el-button @click="handleRefresh">
          <el-icon><Refresh /></el-icon>
          {{ t('develop.taskManagement.refresh') }}
        </el-button>
      </div>
      <div class="toolbar-right">
        <!-- 筛选器 -->
        <el-select v-model="filters.production" style="width: 158px" :aria-label="t('develop.releases.title')">
          <el-option v-for="state in ['all','online','offline','unpublished','changed']" :key="state" :value="state"
            :label="t('develop.releases.' + (state === 'offline' ? 'withdrawn' : state === 'changed' ? 'changedFilter' : state))" />
        </el-select>
        <el-input
          v-model="filters.keyword"
          :placeholder="t('develop.taskManagement.searchPlaceholder')"
          clearable
          style="width: 200px; margin-right: 10px;"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
        <el-select
          v-model="filters.dev_type"
          :placeholder="t('develop.taskManagement.filterType')"
          clearable
          style="width: 120px; margin-right: 10px;"
        >
          <el-option :label="t('develop.taskManagement.typeQuery')" value="query" />
          <el-option :label="t('develop.taskManagement.typeWorkflow')" value="workflow" />
          <el-option :label="t('develop.taskManagement.typeScript')" value="script" />
        </el-select>
        <el-select
          v-model="filters.status"
          :placeholder="t('develop.taskManagement.filterStatus')"
          clearable
          style="width: 120px;"
        >
          <el-option :label="t('develop.taskManagement.statusActive')" value="active" />
          <el-option :label="t('develop.taskManagement.statusInactive')" value="inactive" />
          <el-option :label="t('develop.taskManagement.statusArchived')" value="archived" />
        </el-select>
      </div>
    </div>

    <!-- 任务列表 -->
    <div class="content-area">
      <el-table
        v-loading="loading"
        :data="tasks"
        stripe
        style="width: 100%"
      >
        <el-table-column prop="id" label="ID" width="80" />
        <el-table-column prop="name" :label="t('develop.taskManagement.colName')" min-width="180">
          <template #default="{ row }">
            <div>{{ row.name }}</div>
            <el-button v-if="row.production" link type="primary" size="small" @click="releaseTask = row">
              {{ t('develop.releases.' + (row.production.state === 'offline' ? 'withdrawn' : row.production.state)) }}
              <span v-if="row.production.state === 'online'">&nbsp;#{{ row.production.number }} · V{{ row.production.revision }}</span>
            </el-button>
            <div v-if="row.production?.state === 'online'">
              <el-tag size="small" :type="row.production.changed ? 'warning' : 'success'">{{ t('develop.releases.' + (row.production.changed ? 'changed' : 'aligned')) }}</el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="t('develop.taskManagement.colType')" width="100">
          <template #default="{ row }">
            <el-tag :type="getTypeColor(row.dev_type)">
              {{ getTypeLabel(row.dev_type) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="t('develop.taskManagement.colResource')" width="150">
          <template #default="{ row }">
            {{ getResourceName(row.engine_id) }}
          </template>
        </el-table-column>
        <el-table-column :label="t('develop.taskManagement.colStatus')" width="100">
          <template #default="{ row }">
            <el-tag :type="getStatusColor(row.status)">
              {{ getStatusLabel(row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="t('develop.taskManagement.colLastExecution')" width="180">
          <template #default="{ row }">
            <MonitorExecutionsButton v-if="row.last_execution_id && authStore.hasPermission('monitor.execution.read')"
              module="develop" scope="execution" :execution-id="row.last_execution_id" link class="latest-execution-link">
              <span class="latest-execution-summary"><span>{{ formatTime(row.last_run_at) }}</span>
              <el-tag :type="getExecutionStatusColor(row.last_execution_status)" size="small">{{ t('develop.execution.status' + row.last_execution_status.charAt(0).toUpperCase() + row.last_execution_status.slice(1)) }}</el-tag></span>
            </MonitorExecutionsButton>
            <div v-else-if="row.last_execution_id">
              <div>{{ formatTime(row.last_run_at) }}</div>
              <el-tag :type="getExecutionStatusColor(row.last_execution_status)" size="small">{{ t('develop.execution.status' + row.last_execution_status.charAt(0).toUpperCase() + row.last_execution_status.slice(1)) }}</el-tag>
            </div>
            <span v-else class="text-muted">{{ t('develop.taskManagement.notExecuted') }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('develop.taskManagement.colCreatedAt')" width="160">
          <template #default="{ row }">
            {{ formatTime(row.created_at) }}
          </template>
        </el-table-column>
        <el-table-column :label="t('develop.taskManagement.colActions')" width="320">
          <template #default="{ row }">
            <div class="task-actions">
              <el-button
                v-if="authStore.hasPermission('develop.task.execute')"
                type="primary"
                size="small"
                @click="handleExecute(row)"
              >
                <el-icon><VideoPlay /></el-icon>
                {{ t('develop.taskManagement.execute') }}
              </el-button>
              <el-button
                v-if="authStore.hasPermission('develop.task.update')"
                type="default"
                size="small"
                @click="handleEdit(row)"
              >
                <el-icon><Edit /></el-icon>
                {{ t('develop.taskManagement.edit') }}
              </el-button>
              <MonitorExecutionsButton module="develop" scope="execution" :execution-id="row.last_execution_id || ''" size="small">{{ t('develop.taskManagement.latestExecution') }}</MonitorExecutionsButton>
              <el-dropdown v-if="['query', 'workflow'].includes(row.dev_type) || authStore.hasPermission('monitor.execution.read') || authStore.hasPermission('develop.task.delete')" trigger="click">
                <el-button size="small">{{ t('develop.taskManagement.moreActions') }}</el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item v-if="['query', 'workflow'].includes(row.dev_type)" @click="releaseTask = row">
                      {{ t('develop.releases.title') }}
                    </el-dropdown-item>
                    <el-dropdown-item v-if="['query', 'workflow'].includes(row.dev_type)" @click="environmentTask = row">
                      {{ t('develop.environment.title') }}
                    </el-dropdown-item>
                    <el-dropdown-item v-if="['query', 'workflow'].includes(row.dev_type)" @click="revisionTask = row">
                      {{ t('develop.revisions.title') }}
                    </el-dropdown-item>
                    <el-dropdown-item v-if="authStore.hasPermission('monitor.execution.read')">
                      <MonitorExecutionsButton module="develop" :task-type="row.dev_type" :source-task-id="row.id" scope="task" text>{{ t('develop.taskManagement.executionRecords') }}</MonitorExecutionsButton>
                    </el-dropdown-item>
                    <el-dropdown-item v-if="authStore.hasPermission('develop.task.delete')" @click="handleDelete(row)">{{ t('develop.taskManagement.delete') }}</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="pagination">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.page_size"
          :total="pagination.total"
          :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          @size-change="handlePageSizeChange"
          @current-change="handlePageChange"
        />
      </div>
    </div>

    <TaskReleases v-if="releaseTask" :key="releaseTask.id" :task="releaseTask"
      :editable="authStore.hasPermission('develop.task.update')" :executable="authStore.hasPermission('develop.task.execute')"
      @changed="loadTasks" @close="releaseTask = null" />
    <TaskEnvironment v-if="environmentTask" :key="environmentTask.id" :task="environmentTask"
      :editable="authStore.hasPermission('develop.task.update')" @changed="loadTasks" @close="environmentTask = null" />
    <TaskRevisions v-if="revisionTask" :key="revisionTask.id" :task="revisionTask"
      :editable="authStore.hasPermission('develop.task.update')" @changed="loadTasks" @close="revisionTask = null" />

    <!-- 执行对话框 -->
    <el-dialog
      v-model="executeDialogVisible"
      class="addp-dialog"
      :title="t('develop.taskManagement.executeDialogTitle')"
      width="min(680px, calc(100vw - 24px))"
      :close-on-click-modal="false"
    >
      <el-form label-position="top">
        <el-form-item :label="t('develop.taskManagement.fieldName')">
          <el-input :value="currentTask?.name" disabled />
        </el-form-item>
        <el-form-item :label="t('develop.taskManagement.fieldType')">
          <el-tag :type="getTypeColor(currentTask?.dev_type)">
            {{ getTypeLabel(currentTask?.dev_type) }}
          </el-tag>
        </el-form-item>
        <ExecutionParameterForm
          v-if="currentTask?.execution_contract"
          v-model="executeOverrides"
          :contract="currentTask.execution_contract"
          :disabled="executing"
        />
      </el-form>
      <template #footer>
        <el-button @click="executeDialogVisible = false">{{ t('develop.taskManagement.cancel') }}</el-button>
        <el-button
          type="primary"
          @click="confirmExecute"
          :loading="executing"
        >
          {{ t('develop.taskManagement.execute') }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import TaskReleases from '@/components/TaskReleases.vue'
import TaskEnvironment from '@/components/TaskEnvironment.vue'
import TaskRevisions from '@/components/TaskRevisions.vue'

import { ref, reactive, onMounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Plus,
  ArrowDown,
  Refresh,
  Search,
  VideoPlay,
  Edit,
  Delete
} from '@element-plus/icons-vue'
import {
  listDevTasks,
  getDevTask,
  requireDevTaskExecutionContract,
  deleteDevTask,
  executeDevTask,
  listEngines
} from '@/api/devTask'
import { ExecutionParameterForm, MonitorExecutionsButton, openMonitorExecution } from '@addp/common-frontend'
import { navigateDevelopTaskEditor } from '@/utils/developNavigation'
import { useAuthStore } from '../store/auth'

const router = useRouter()
const { t } = useI18n()
const authStore = useAuthStore()

// 状态管理
const loading = ref(false)
const tasks = ref([])
const engines = ref([])

// 筛选器
const filters = reactive({
  production: 'all',
  keyword: '',
  dev_type: '',
  status: '',
  engine_id: null,
  tag: ''
})

// 分页
const pagination = reactive({
  page: 1,
  page_size: 20,
  total: 0
})

const releaseTask = ref(null)
const environmentTask = ref(null)
const revisionTask = ref(null)

// 执行对话框
const executeDialogVisible = ref(false)
const currentTask = ref(null)
const executeOverrides = ref({})
const executing = ref(false)

// 加载任务列表
let taskRequest = 0
const loadTasks = async () => {
  const current = ++taskRequest
  loading.value = true
  try {
    const params = {
      page: pagination.page,
      page_size: pagination.page_size,
      ...filters
    }
    const data = await listDevTasks(params)
    if (current !== taskRequest) return
    tasks.value = data.items || []
    pagination.total = data.total || 0
  } catch (error) {
    if (current !== taskRequest) return
    tasks.value = []
    pagination.total = 0
    console.error('加载任务失败:', error)
    ElMessage.error(t('develop.taskManagement.loadFailed') + (error.response?.data?.error || error.message))
  } finally {
    if (current === taskRequest) loading.value = false
  }
}

// 加载资源列表
const loadEngines = async () => {
  try {
    const data = await listEngines()
    engines.value = data || []
  } catch (error) {
    console.error('加载资源失败:', error)
  }
}

// 工具函数
const getTypeLabel = (type) => {
  const labels = {
    query: t('develop.taskManagement.typeQuery'),
    workflow: t('develop.taskManagement.typeWorkflow'),
    script: t('develop.taskManagement.typeScript')
  }
  return labels[type] || type
}

const getTypeColor = (type) => {
  const colors = { query: 'primary', workflow: 'success', script: 'info' }
  return colors[type] || 'info'
}

const getStatusLabel = (status) => {
  const labels = {
    active: t('develop.taskManagement.statusActive'),
    inactive: t('develop.taskManagement.statusInactive'),
    archived: t('develop.taskManagement.statusArchived')
  }
  return labels[status] || status
}

const getStatusColor = (status) => {
  const colors = { active: 'success', inactive: 'warning', archived: 'info' }
  return colors[status] || 'info'
}

const getExecutionStatusColor = (status) => {
  const colors = {
    success: 'success',
    failed: 'danger',
    running: 'primary',
    timeout: 'warning',
    cancelled: 'info'
  }
  return colors[status] || 'info'
}

const getResourceName = (engineId) => {
  if (!engineId) return '-'
  const resource = engines.value.find(r => r.id === engineId)
  return resource?.name || `ID: ${engineId}`
}

const formatTime = (time) => {
  if (!time) return '-'
  return new Date(time).toLocaleString('zh-CN')
}

// 操作函数
const openTaskEditor = async (devType, taskID = '') => {
  try {
    await navigateDevelopTaskEditor(router, devType, taskID)
  } catch (error) {
    console.error('进入任务编辑器失败:', error)
    ElMessage.error(error.message)
  }
}

const handleCreate = (devType) => openTaskEditor(devType)
const handleEdit = (row) => openTaskEditor(row.dev_type, row.id)

const handleExecute = async (row) => {
  try {
    const task = await getDevTask(row.id)
    requireDevTaskExecutionContract(task, t('develop.workflow.executionContractUnavailable'))
    currentTask.value = task
    executeOverrides.value = {}
    executeDialogVisible.value = true
  } catch (error) {
    ElMessage.error(t('develop.taskManagement.loadExecutionContractFailed') + (error.response?.data?.error || error.message))
  }
}

const confirmExecute = async () => {
  if (!currentTask.value?.execution_contract || currentTask.value.execution_contract_error) return

  try {
    executing.value = true
    const execution = await executeDevTask(currentTask.value.id, executeOverrides.value)
    ElMessage.success(t('develop.taskManagement.executeSubmitted'))
    executeDialogVisible.value = false
    loadTasks() // 刷新列表
    await openMonitorExecution(execution.execution_id)
  } catch (error) {
    console.error('执行任务失败:', error)
    ElMessage.error(t('develop.taskManagement.executeFailed') + (error.response?.data?.error || error.message))
  } finally {
    executing.value = false
  }
}

const handleDelete = async (row) => {
  try {
    await ElMessageBox.confirm(
      t('develop.taskManagement.deleteConfirmMsg', { name: row.name }),
      t('develop.taskManagement.deleteConfirmTitle'),
      {
        confirmButtonText: t('develop.taskManagement.delete'),
        cancelButtonText: t('develop.taskManagement.cancel'),
        type: 'warning',
        customClass: 'addp-message-box',
        confirmButtonClass: 'el-button--danger'
      }
    )
    await deleteDevTask(row.id)
    ElMessage.success(t('develop.taskManagement.deleteSuccess'))
    loadTasks()
  } catch (error) {
    if (error !== 'cancel') {
      console.error('删除任务失败:', error)
      ElMessage.error(t('develop.taskManagement.deleteFailed') + (error.response?.data?.error || error.message))
    }
  }
}

const handleRefresh = () => {
  loadTasks()
}

const handlePageChange = () => {
  loadTasks()
}

const handlePageSizeChange = () => {
  pagination.page = 1
  loadTasks()
}

// 监听筛选器变化
watch([filters], () => {
  pagination.page = 1
  loadTasks()
}, { deep: true })

// 初始化
onMounted(async () => {
  await loadTasks()
  await loadEngines()
})
</script>

<style scoped>
.latest-execution-link { height: auto; }
.latest-execution-summary { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; }

.task-management-page {
  display: flex;
  flex-direction: column;
  min-width: 0;
  background: var(--addp-bg-secondary);
}

.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  justify-content: space-between;
  align-items: center;
  padding: 12px 20px;
  background: var(--addp-bg-primary);
  border-bottom: 1px solid var(--addp-border-color);
}

.toolbar-left,
.toolbar-right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.toolbar h2 {
  flex-shrink: 0;
  margin: 0;
  font-size: 18px;
  color: var(--addp-text-primary);
  font-weight: 500;
  margin-right: 20px;
}

.content-area {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  overflow: visible;
  padding: 16px;
}

.pagination {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.text-muted {
  color: var(--addp-text-tertiary);
  font-style: italic;
}

.task-actions {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  white-space: nowrap;
}
</style>

<template>
  <div class="execution-detail-page">
    <!-- 顶部导航 -->
    <div class="toolbar">
      <div class="toolbar-left">
        <MonitorExecutionsButton
          module="develop"
          :execution-id="executionId"
          :return-to="route.query.return_to"
          scope="execution"
        />
        <h2>{{ t('develop.executionDetail.title') }}</h2>
        <el-tag
          :type="getStatusColor(execution?.status)"
          size="large"
          style="margin-left: 16px;"
        >
          <el-icon v-if="execution?.status === 'running'" class="rotating">
            <Loading />
          </el-icon>
          {{ execution?.file_approval_pending ? t('develop.executionDetail.awaitingFileApproval') : getStatusLabel(execution?.status) }}
        </el-tag>
      </div>
      <div class="toolbar-right">
        <el-button
          v-if="taskOrigin?.environment !== 'production' && authStore.hasPermission('develop.task.execute') && ['failed', 'timeout', 'cancelled'].includes(execution?.status)"
          type="success"
          @click="handleRetry"
        >
          <el-icon><Refresh /></el-icon>
          {{ t('develop.executionDetail.reExecute') }}
        </el-button>
        <el-button @click="handleRefresh">
          <el-icon><Refresh /></el-icon>
          {{ t('develop.executionDetail.refresh') }}
        </el-button>
      </div>
    </div>

    <ExecutionFailure
      :status="execution?.status"
      :error-details="execution?.error_details"
      :execution-id="execution?.execution_id"
    />

    <p class="execution-result-identity">
      <strong>{{ execution?.source_task_name || execution?.dev_task?.name || '—' }}</strong>
      <el-tag v-if="taskOrigin?.environment === 'production'" type="warning">
        {{ t('develop.releases.title') }} #{{ taskOrigin.release_number }} · V{{ taskOrigin.revision_number }}
      </el-tag>
      <el-tag v-else-if="taskOrigin?.environment === 'development'" type="info">{{ t('develop.releases.development') }}</el-tag>
      <span>{{ executionId }}</span>
    </p>

    <ProductionRunActions
      v-if="taskOrigin?.environment === 'production' && ['query', 'workflow'].includes(execution.task_type) && authStore.hasPermission('develop.task.read')"
      :key="execution.execution_id" :execution="execution"
      :number="taskOrigin.release_number" :revision="taskOrigin.revision_number"
      :can-run="authStore.hasPermission('develop.task.execute')" :can-edit="authStore.hasPermission('develop.task.update')"
      :read-live="readLiveRelease" :start="runTaskRelease"
      @edit="id => navigateDevelopTaskEditor(router, execution.task_type, id)"
    />

    <details v-if="taskOrigin?.environment === 'production'" class="production-origin">
      <summary>{{ t('develop.releases.bound') }} · #{{ taskOrigin.release_number }} / V{{ taskOrigin.revision_number }}</summary>
      <p>{{ t('develop.releases.digest') }} · {{ taskOrigin.content_hash }}</p>
      <p>{{ t('develop.releases.plan') }} · {{ taskOrigin.plan_hash }}</p>
      <p v-if="execution.parent_execution_id">{{ t('develop.releases.parent') }} · {{ execution.parent_execution_id }}</p>
      <ul v-if="executionInputs.production_resources?.length">
        <li v-for="(resource, i) in executionInputs.production_resources" :key="i">{{ resource.engine_id ? t('develop.releases.engine') + ' #' + resource.engine_id : [resource.locator, resource.name].filter(Boolean).join(' / ') }}</li>
      </ul>
    </details>

    <div v-if="execution?.file_approval_pending" class="file-approval-pending">
      <el-alert :title="t('develop.executionDetail.awaitingFileApproval')" type="info" :closable="false">
        <p>{{ t('develop.executionDetail.fileApprovalProgress', {
          approved: execution.file_approval_pending.approved_count,
          deadline: formatTime(execution.file_approval_pending.approval_deadline)
        }) }}</p>
        <ul>
          <li v-for="target in execution.file_approval_pending.pending_targets" :key="target.target_index">
            {{ t('develop.executionDetail.fileApprovalTarget', { index: target.target_index + 1, node: target.node_id }) }}
          </li>
        </ul>
      </el-alert>
    </div>

    <!-- Tab 页签 -->
    <div class="content-area">
      <el-tabs v-model="activeTab" type="border-card" @tab-change="handleTabChange">
        <el-tab-pane :label="t('develop.executionDetail.tabResult')" name="result">
          <div class="tab-content">
            <div v-if="execution?.status === 'success' && executionResult">
              <!-- 查询结果: 使用 QueryResult 组件 -->
              <div v-if="execution.task_type === 'query'">
                <QueryResult :result="formatSQLResult()" />
              </div>

              <!-- 工作流结果 -->
              <div v-else-if="execution.task_type === 'workflow'">
                <div class="workflow-result">
                  <div class="workflow-result-heading">
                    <h3>{{ t('develop.executionDetail.workflowResult') }}</h3>
                    <el-tag :type="workflowOutputRows.length ? 'success' : 'info'" effect="plain">
                      {{ workflowOutputRows.length
                        ? t('develop.executionDetail.outputPersisted')
                        : t('develop.executionDetail.outputNotPersisted') }}
                    </el-tag>
                  </div>
                  <el-table
                    v-if="workflowOutputRows.length"
                    :data="workflowOutputRows"
                    stripe
                    border
                  >
                    <el-table-column prop="taskId" :label="t('develop.executionDetail.outputOperator')" min-width="150">
                      <template #default="{ row }">
                        <div class="output-operator">
                          <strong>{{ row.operatorLabel }}</strong>
                          <span>{{ row.taskId }}</span>
                        </div>
                      </template>
                    </el-table-column>
                    <el-table-column prop="engineName" :label="t('develop.executionDetail.outputEngine')" min-width="150" />
                    <el-table-column prop="path" :label="t('develop.executionDetail.outputResource')" min-width="240">
                      <template #default="{ row }">
                        <span class="output-resource" :title="row.path">{{ row.path }}</span>
                      </template>
                    </el-table-column>
                    <el-table-column prop="writeModeLabel" :label="t('develop.executionDetail.writeMode')" width="110" />
                  </el-table>
                  <el-alert
                    v-else
                    type="info"
                    :title="workflowHasTransientResult
                      ? t('develop.executionDetail.transientResultGenerated')
                      : t('develop.executionDetail.noPersistentOutput')"
                    :description="workflowHasTransientResult
                      ? t('develop.executionDetail.transientResultDescription', { size: formatBytes(workflowResultSize) })
                      : t('develop.executionDetail.noPersistentOutputDescription')"
                    :closable="false"
                    show-icon
                  />
                  <div v-if="hasWorkflowFinalResult" class="workflow-final-result">
                    <div class="workflow-final-result-label">{{ t('develop.executionDetail.computedResult') }}</div>
                    <div v-if="workflowFinalResultScalar" class="workflow-final-result-value">
                      {{ formatWorkflowResultValue(workflowFinalResult) }}
                    </div>
                    <pre v-else class="workflow-final-result-json">{{ workflowFinalResultText }}</pre>
                  </div>
                  <section v-if="canReadWorkflowTable" class="workflow-professional-result">
                    <div class="workflow-professional-toolbar">
                      <el-button :loading="professionalLoading" @click="loadProfessionalResult">
                        {{ t('develop.executionDetail.readProfessionalResult') }}
                      </el-button>
                      <el-button v-if="professionalResult && authStore.hasPermission('develop.task.execute')"
                        :loading="workflowExportLoading" @click="workflowExportVisible = true">
                        {{ t('develop.executionDetail.exportProfessionalResult') }}
                      </el-button>
                      <span v-if="professionalResult" class="professional-expiry">
                        {{ t('develop.executionDetail.resultValidUntil', { time: formatTime(professionalResult.plaintext_expires_at) }) }}
                      </span>
                    </div>
                    <el-alert v-if="professionalUnavailable" type="info" show-icon :closable="false"
                      :title="t('develop.executionDetail.professionalUnavailable')" />
                    <template v-if="professionalResult">
                      <div class="workflow-professional-toolbar">
                        <el-select v-model="sumColumn" clearable :aria-label="t('develop.executionDetail.sumColumn')"
                          :placeholder="t('develop.executionDetail.sumColumn')" class="sum-column-select">
                          <el-option v-for="column in numericColumns" :key="column" :label="column" :value="column" />
                        </el-select>
                        <span v-if="sumColumn" class="professional-sum" data-testid="professional-sum">
                          {{ t('develop.executionDetail.columnSum', { column: sumColumn }) }}:
                          {{ professionalSum === null ? t('develop.executionDetail.sumUnavailable') : professionalSum }}
                        </span>
                      </div>
                      <div class="workflow-professional-table">
                        <QueryResult :result="professionalResult" />
                      </div>
                    </template>
                  </section>
                </div>
              </div>

              <!-- 脚本结果: 使用 JSON 展示 -->
              <div v-else>
                <pre class="json-result">{{ JSON.stringify(executionResult, null, 2) }}</pre>
              </div>
            </div>

            <el-empty v-else-if="execution?.status === 'pending'" :description="t('develop.executionDetail.resultQueued')" />
            <el-empty v-else-if="execution?.status === 'running'" :description="t('develop.executionDetail.resultPending')" />
            <el-empty v-else-if="!executionResult" :description="t('develop.executionDetail.noResult')" />
          </div>
        </el-tab-pane>

        <el-tab-pane v-if="execution?.task_type === 'workflow'" :label="t('develop.workflowProcess.tab')" name="process" lazy>
          <div class="tab-content">
            <WorkflowProcessView :process="execution.workflow_process" />
          </div>
        </el-tab-pane>

        <!-- 执行日志 -->
        <el-tab-pane :label="t('develop.executionDetail.tabLogs')" name="logs">
          <div class="tab-content">
            <template v-if="execution?.task_type !== 'query' && executionResult?.traceback">
              <h4>{{ t('develop.executionDetail.stackTrace') }}</h4>
              <pre class="json-result">{{ executionResult.traceback }}</pre>
            </template>
            <el-alert v-if="logsStatus === 'failed'" :title="t('develop.executionDetail.logsLoadFailed')" type="error" :closable="false" />
            <p v-else-if="logsStatus === 'loading'">{{ t('develop.executionDetail.logsLoading') }}</p>
            <el-timeline v-else-if="logs.length > 0">
              <el-timeline-item
                v-for="(log, index) in logs"
                :key="index"
                :timestamp="formatTime(log.timestamp)"
                :type="getLogType(log.level)"
                placement="top"
              >
                <div class="log-item">
                  <el-tag :type="getLogType(log.level)" size="small">
                    {{ log.level }}
                  </el-tag>
                  <span class="log-message">{{ t('develop.executionDetail.logEvents.' + log.event) }}</span>
                  <span v-if="log.event === 'task_progress'">{{ t('develop.executionDetail.logTaskProgress', { task: log.task_id, progress: log.progress }) }}</span>
                </div>
              </el-timeline-item>
            </el-timeline>
            <el-empty v-else-if="logsStatus === 'ready'" :description="t('develop.executionDetail.noLogs')">
              <p class="logs-empty-hint">{{ t('develop.executionDetail.noLogsHint') }}</p>
              <MonitorExecutionsButton
                module="develop"
                :execution-id="executionId"
                :return-to="route.query.return_to"
                scope="execution"
              >
                {{ t('develop.executionDetail.viewMonitorEvents') }}
              </MonitorExecutionsButton>
            </el-empty>
            <el-empty v-else :description="t('develop.executionDetail.logsNotRead')" />
          </div>
        </el-tab-pane>

        <!-- Tab 3: 输入参数 -->
        <el-tab-pane :label="t('develop.executionDetail.tabInputs')" name="inputs">
          <div class="tab-content">
            <pre class="json-result">{{ JSON.stringify(executionInputs, null, 2) }}</pre>
          </div>
        </el-tab-pane>

      </el-tabs>
      <ExportDialog v-model="workflowExportVisible" :formats="['csv']"
        :default-file-name="`workflow_${executionId}.csv`" :exporting="workflowExportLoading"
        :hint="t('develop.executionDetail.exportProfessionalHint')" @confirm="submitWorkflowExport" />
    </div>
  </div>
</template>

<script setup>
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Refresh, Loading } from '@element-plus/icons-vue'
import {
  getExecution,
  getExecutionLogs,
  getQueryResult,
  createQueryExport,
  getQueryExport,
  retryExecution
} from '@/api/execution'
import QueryResult from '@/components/QueryResult.vue'
import WorkflowProcessView from '@/components/workflow/WorkflowProcessView.vue'
import client from '@/api/client'
import { listTaskReleases, runTaskRelease } from '@/api/devTask'
import { navigateDevelopTaskEditor, navigateDevelopRoute } from '@/utils/developNavigation'
import { resolveExecutionDetailRouteState } from '@/utils/executionDetailRouteState'
import { queryResultFromExecution } from '@/utils/queryWorkbench.mjs'
import { createQueryPlaintextRefresh } from '@/utils/queryPlaintextRefresh.mjs'
import { workflowProfessionalResult, workflowNumericColumns, workflowColumnSum } from '@/utils/workflowProfessionalResult.mjs'
import { useAuthStore } from '@/store/auth'
import { ProductionRunActions, createLatestRequestScope, ExportDialog, downloadAuthenticatedExport, waitForExportSession, ExecutionFailure, formatLocatorDisplayPath, listResourceTreeEngines, MonitorExecutionsButton, parseLocatorSafe, useConsolePageDescriptor } from '@addp/common-frontend'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const authStore = useAuthStore()

// 状态管理
const execution = ref(null)
useConsolePageDescriptor(router, 'develop', {
  title: computed(() => t('develop.executionDetail.recentVisitTitle')),
  subject: computed(() => execution.value?.dev_task?.name || execution.value?.execution_id || ''),
  ready: computed(() => Boolean(execution.value?.execution_id))
})
const logs = ref([])
const logsStatus = ref('idle')
let logsReadGeneration = 0
const resourceEngines = ref([])
const activeTab = ref(resolveExecutionDetailRouteState(route.query).tab)
let routeDataReady = false

const executionResult = computed(() => execution.value?.metadata?.result || null)
const executionInputs = computed(() => execution.value?.execution_config?.inputs || {})
const taskOrigin = computed(() => executionInputs.value.task_origin)
const resourceEnginesById = computed(() => Object.fromEntries(
  resourceEngines.value.map(engine => [String(engine.id), engine])
))
const workflowTasksById = computed(() => {
  const definition = execution.value?.dev_task?.content?.workflow_definition
    || execution.value?.execution_config?.content?.workflow_definition
  const tasks = Array.isArray(definition?.tasks) ? definition.tasks : []
  return Object.fromEntries(tasks.map(task => [String(task.id), task]))
})
const workflowOutputRows = computed(() => {
  const result = executionResult.value || {}
  const producedTargets = Array.isArray(result.produced_targets) ? result.produced_targets : []
  const outputEntries = producedTargets.length
    ? producedTargets.map(target => [target.task_id || target.taskId, {
      resource: {
        locator: target.locator,
        type: target.type,
        write_mode: target.write_mode
      }
    }])
    : Object.entries(execution.value?.outputs || {})

  return outputEntries.map(([taskId, output]) => {
    const resource = output?.resource || output || {}
    const locator = String(resource.locator || '')
    let parsed = null
    try {
      parsed = locator ? parseLocatorSafe(locator) : null
    } catch {
      parsed = null
    }
    const engine = parsed ? resourceEnginesById.value[String(parsed.engineId)] : null
    const task = workflowTasksById.value[String(taskId)] || {}
    const path = parsed
      ? formatLocatorDisplayPath(locator, { engineType: engine?.engine_type, resourceType: resource.type || parsed.type })
      : String(resource.path || '')
    return {
      taskId: String(taskId || '-'),
      operatorLabel: task.operator || String(taskId || '-'),
      engineName: engine?.name || (parsed ? t('develop.executionDetail.engineFallback', { id: parsed.engineId }) : '-'),
      path: path || '-',
      writeModeLabel: formatWriteMode(resource.write_mode)
    }
  }).filter(row => row.path !== '-')
})
const workflowHasTransientResult = computed(() => Boolean(executionResult.value?.summary?.has_result))
const workflowResultSize = computed(() => Number(executionResult.value?.summary?.result_size_bytes || 0))
const workflowFinalResult = computed(() => executionResult.value?.final_result)
const hasWorkflowFinalResult = computed(() => workflowFinalResult.value !== undefined && workflowFinalResult.value !== null)
const workflowFinalResultScalar = computed(() => (
  workflowFinalResult.value === null || typeof workflowFinalResult.value !== 'object'
))
const workflowFinalResultText = computed(() => JSON.stringify(workflowFinalResult.value, null, 2))

let refreshTimer = null
let executionReadGeneration = 0
const executionId = computed(() => route.params.execution_id)
const professionalResult = ref(null)
const professionalLoading = ref(false)
const professionalUnavailable = ref(false)
const sumColumn = ref('')
const professionalRequests = createLatestRequestScope()
const workflowExportRequests = createLatestRequestScope()
const workflowExportVisible = ref(false)
const workflowExportLoading = ref(false)
function stopWorkflowExport() {
  workflowExportRequests.invalidate()
  workflowExportVisible.value = false
  workflowExportLoading.value = false
}
async function submitWorkflowExport({ format, fileName }) {
  if (!professionalResult.value || workflowExportLoading.value) return
  const id = executionId.value
  const ticket = workflowExportRequests.invalidate()
  workflowExportLoading.value = true
  try {
    await workflowExportRequests.request(async ({ signal }) => {
      const created = await createQueryExport(id, { format, file_name: fileName }, { signal })
      if (!workflowExportRequests.current(ticket)) return
      if (!created?.id) throw new Error(t('develop.queryResult.exportSessionIdMissing'))
      workflowExportVisible.value = false
      const ready = await waitForExportSession(session => getQueryExport(session, { signal }), created.id, {
        signal, failedMessage: t('develop.queryResult.exportFullFailed'), timeoutMessage: t('develop.queryResult.exportTimeout')
      })
      if (!workflowExportRequests.current(ticket)) return
      await downloadAuthenticatedExport(client, ready, { signal, failedMessage: t('develop.queryResult.exportFullFailed') })
      if (workflowExportRequests.current(ticket)) ElMessage.success(t('develop.queryResult.exportDownloaded'))
    })
  } catch (error) {
    if (workflowExportRequests.current(ticket) && error?.name !== 'AbortError') {
      ElMessage.error(error?.response?.data?.error || error?.message || t('develop.queryResult.exportFullFailed'))
    }
  } finally {
    if (workflowExportRequests.current(ticket)) workflowExportLoading.value = false
  }
}
const numericColumns = computed(() => workflowNumericColumns(professionalResult.value))
const professionalSum = computed(() => workflowColumnSum(professionalResult.value, sumColumn.value))
const canReadWorkflowTable = computed(() => execution.value?.task_type === 'workflow'
  && execution.value?.status === 'success' && workflowOutputRows.value.length === 0
  && ['dataframe', 'geodataframe'].includes(workflowFinalResult.value?.runtime_type)
  && authStore.hasPermission('develop.task.read') && authStore.hasPermission('develop.data_read.execute'))
function clearProfessionalValues() {
  stopWorkflowExport()
  professionalResult.value = null
  sumColumn.value = ''
}
const professionalRefresh = createQueryPlaintextRefresh({
  fetchExecution: id => professionalRequests.request(config => getQueryResult(id, config)),
  normalize: value => workflowProfessionalResult(value, executionId.value),
  onResult: value => { professionalResult.value = value },
  onClear: () => { clearProfessionalValues(); professionalUnavailable.value = true }
})
function stopProfessionalResult() {
  professionalRequests.invalidate()
  professionalRefresh.stop()
  clearProfessionalValues()
  professionalLoading.value = false
  professionalUnavailable.value = false
}
async function loadProfessionalResult() {
  stopProfessionalResult()
  if (!canReadWorkflowTable.value || activeTab.value !== 'result') return
  const id = executionId.value
  const ticket = professionalRequests.invalidate()
  professionalLoading.value = true
  try {
    const value = await professionalRequests.request(config => getQueryResult(id, config))
    if (!professionalRequests.current(ticket)) return
    const result = workflowProfessionalResult(value, id)
    if (Date.parse(result.plaintext_expires_at) <= Date.now()) throw Error('workflow_result_unavailable')
    professionalResult.value = result
    professionalRefresh.schedule(result)
  } catch {
    if (professionalRequests.current(ticket)) {
      clearProfessionalValues()
      professionalUnavailable.value = true
    }
  } finally {
    if (professionalRequests.current(ticket)) professionalLoading.value = false
  }
}

// 加载执行详情
const loadExecution = async (silent = false) => {
  if (!silent) stopProfessionalResult()
  const generation = ++executionReadGeneration
  const id = executionId.value
  try {
    const data = await getExecution(id)
    if (generation !== executionReadGeneration) return
    if (id !== executionId.value || data.execution_id !== id) return
    execution.value = data

  } catch (error) {
    if (generation !== executionReadGeneration) return
    if ([403, 404].includes(error.response?.status)) {
      stopProfessionalResult()
      executionReadGeneration++
      execution.value = null
      logs.value = []
      stopAutoRefresh()
    }
    console.error('加载执行详情失败:', error)
    if (!silent) {
      ElMessage.error(t('develop.executionDetail.loadFailed') + (error.response?.data?.error || error.message))
    }
  }
}

// 加载执行日志
const loadLogs = async () => {
  const generation = ++logsReadGeneration
  const executionGeneration = executionReadGeneration
  const id = executionId.value
  logs.value = []
  if (!execution.value) { logsStatus.value = 'idle'; return }
  logsStatus.value = 'loading'
  const current = () => generation === logsReadGeneration && executionGeneration === executionReadGeneration && Boolean(execution.value)
  try {
    const data = await getExecutionLogs(id)
    if (!current()) return
    if (data.execution_id !== id || !Array.isArray(data.logs) || data.logs.some(log =>
      !log || !Number.isFinite(Date.parse(log.timestamp)) || !['INFO', 'ERROR'].includes(log.level) ||
      !['workflow_started', 'task_progress', 'workflow_succeeded', 'workflow_failed'].includes(log.event) ||
      (log.event === 'task_progress' && (typeof log.task_id !== 'string' || !log.task_id || !Number.isInteger(log.progress) || log.progress < 0 || log.progress > 100))
    )) throw Error('execution_logs_invalid')
    logs.value = data.logs
    logsStatus.value = 'ready'
  } catch {
    if (current()) { logs.value = []; logsStatus.value = 'failed' }
  }
}

const loadResourceEngines = async () => {
  if (resourceEngines.value.length > 0) return
  try {
    resourceEngines.value = await listResourceTreeEngines('/api/v1/meta')
  } catch (error) {
    console.warn('加载资源引擎失败:', error)
    resourceEngines.value = []
  }
}

// 工具函数
const getStatusLabel = (status) => {
  const labels = {
    pending: t('develop.execution.statusPending'),
    running: t('develop.execution.statusRunning'),
    success: t('develop.execution.statusSuccess'),
    failed: t('develop.execution.statusFailed'),
    timeout: t('develop.execution.statusTimeout'),
    cancelled: t('develop.execution.statusCancelled')
  }
  return labels[status] || status
}

const getStatusColor = (status) => {
  const colors = {
    pending: 'info',
    running: 'primary',
    success: 'success',
    failed: 'danger',
    timeout: 'warning',
    cancelled: 'info'
  }
  return colors[status] || 'info'
}

const getLogType = (level) => {
  const types = {
    ERROR: 'danger',
    WARN: 'warning',
    INFO: 'info',
    DEBUG: 'info'
  }
  return types[level] || 'info'
}

const formatTime = (time) => {
  if (!time) return '-'
  return new Date(time).toLocaleString('zh-CN')
}

const formatSQLResult = () => queryResultFromExecution(execution.value)

const formatWriteMode = (mode) => {
  const labels = {
    replace: t('develop.executionDetail.writeModeReplace'),
    append: t('develop.executionDetail.writeModeAppend'),
    fail: t('develop.executionDetail.writeModeFail'),
    create: t('develop.executionDetail.writeModeCreate')
  }
  return labels[String(mode || '').toLowerCase()] || String(mode || '-')
}

const formatBytes = (bytes) => {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

const formatWorkflowResultValue = (value) => {
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  return String(value)
}

async function readLiveRelease(id) {
  const { data } = await listTaskReleases(id)
  const latest = data[0]
  if (!latest || latest.action === 'offline') return null
  if (!['publish', 'rollback'].includes(latest.action)) throw new Error()
  return { number: latest.number, revision: latest.revision_number }
}

// 操作函数
const handleRetry = async () => {
  try {
    const retried = await retryExecution(executionId.value)
    const retriedID = retried?.execution_id
    if (!retriedID) {
      ElMessage.error(t('develop.execution.retryResponseInvalid'))
      return
    }
    ElMessage.success(t('develop.execution.retrySubmitted'))
    await navigateDevelopRoute(router, `/executions/${retriedID}`, { history: 'replace' })
  } catch (error) {
    console.error('重试执行失败:', error)
    ElMessage.error(t('develop.execution.retryFailed') + (error.response?.data?.error || error.message))
  }
}

const handleRefresh = async () => {
  await loadExecution()
  await loadLogs()
}

const handleTabChange = async (tab) => {
  if (tab !== 'result') stopProfessionalResult()
  const routeState = resolveExecutionDetailRouteState({ ...route.query, tab }, execution.value?.task_type)
  const location = { path: route.path, query: routeState.query }
  if (router.resolve(location).fullPath !== route.fullPath) {
    await navigateDevelopRoute(router, location, { history: 'replace' })
  }
}

async function restoreExecutionRoute() {
  const routeState = resolveExecutionDetailRouteState(route.query, execution.value?.task_type)
  activeTab.value = routeState.tab
  if (routeState.changed) {
    await navigateDevelopRoute(router, {
      path: route.path,
      query: routeState.query
    }, { history: 'replace' })
  }
}

// 自动刷新（仅 running 状态）
const startAutoRefresh = () => {
  if (refreshTimer) return
  if (execution.value?.status === 'running') {
    refreshTimer = setInterval(() => {
      if (execution.value?.status === 'running') {
        loadExecution(true).then(loadLogs)
      } else {
        stopAutoRefresh()
      }
    }, 2000) // 每 2 秒刷新一次
  }
}

const stopAutoRefresh = () => {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
}

// 监听执行状态变化
watch(() => execution.value?.status, (newStatus) => {
  if (newStatus !== 'running' && refreshTimer) {
    stopAutoRefresh()
  } else if (newStatus === 'running' && !refreshTimer) {
    startAutoRefresh()
  }
  if (routeDataReady) restoreExecutionRoute()
})

watch(() => route.query, () => {
  if (routeDataReady) restoreExecutionRoute()
})

watch(activeTab, tab => { if (tab !== 'result') stopProfessionalResult() })
watch([executionId, () => JSON.stringify(authStore.authContext)], async ([id], [previousID]) => {
  const taskType = id === previousID ? execution.value?.task_type : undefined
  stopProfessionalResult()
  stopAutoRefresh()
  executionReadGeneration++
  logsReadGeneration++
  execution.value = null
  logs.value = []
  logsStatus.value = 'idle'
  if (!routeDataReady || !executionId.value || !authStore.authContext) return
  if (!authStore.hasPermission('develop.task.read')) return
  if (['query', 'workflow'].includes(taskType) && !authStore.hasPermission('develop.data_read.execute')) return
  if (taskType === 'script' && !authStore.hasPermission('develop.notebook.read')) return
  await loadExecution()
  await loadLogs()
  await restoreExecutionRoute()
  startAutoRefresh()
}, { flush: 'sync' })

// 生命周期
onMounted(async () => {
  routeDataReady = true
  await loadExecution()
  await loadLogs()
  if (execution.value?.task_type === 'workflow') await loadResourceEngines()
  await restoreExecutionRoute()
  startAutoRefresh()
})

onUnmounted(() => {
  executionReadGeneration++
  logsReadGeneration++
  professionalRefresh.dispose()
  professionalRequests.dispose()
  workflowExportRequests.dispose()
  clearProfessionalValues()
  stopAutoRefresh()
})
</script>

<style scoped>
.production-origin { overflow-wrap: anywhere; padding: 12px; background: var(--el-fill-color-light); }
.production-origin summary { cursor: pointer; }
.execution-result-identity { display: flex; flex-wrap: wrap; gap: 16px; color: var(--addp-text-secondary); }

.execution-detail-page {
  display: flex;
  flex-direction: column;
  background: var(--addp-bg-secondary);
}

.toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 12px 20px;
  background: var(--addp-bg-primary);
  border-bottom: 1px solid var(--addp-border-color);
}

.toolbar-left,
.toolbar-right {
  display: flex;
  align-items: center;
  gap: 12px;
}

.toolbar h2 {
  margin: 0;
  font-size: 18px;
  color: var(--addp-text-primary);
  font-weight: 500;
}

.content-area {
  overflow: visible;
  padding: 0 16px 16px 16px;
}

:deep(.el-tabs__content) {
  overflow: visible;
}

.tab-content {
  padding: 16px;
  overflow: visible;
}

.json-result {
  background: var(--addp-bg-secondary);
  color: var(--addp-text-primary);
  padding: 16px;
  border-radius: 4px;
  overflow: auto;
  font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.5;
  border: 1px solid var(--addp-border-color);
}

.workflow-result h3 {
  margin: 0;
  color: var(--addp-text-primary);
}

.workflow-professional-result { margin-top: 16px; min-width: 0; }
.workflow-professional-toolbar { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; margin: 12px 0; }
.workflow-professional-toolbar > .el-button { max-width: 100%; height: auto; min-height: 32px; white-space: normal; }
.workflow-professional-toolbar > .el-button :deep(span) { overflow-wrap: anywhere; }
.sum-column-select { width: 220px; max-width: 100%; }
.professional-expiry { color: var(--addp-text-secondary); overflow-wrap: anywhere; }
.professional-sum { color: var(--addp-text-primary); overflow-wrap: anywhere; }
.workflow-professional-table { height: 440px; min-width: 0; }
.workflow-professional-table :deep(.result-summary) { min-width: 0; overflow: hidden; }
.workflow-professional-table :deep(.result-summary > .el-tag) { max-width: 100%; white-space: normal; height: auto; }
.workflow-professional-table :deep(.result-table) { min-width: 0; }

.workflow-result-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}

.output-operator {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.output-operator strong {
  color: var(--addp-text-primary);
  font-weight: 600;
}

.output-operator span,
.output-resource {
  color: var(--addp-text-secondary);
  overflow-wrap: anywhere;
}

.workflow-final-result {
  margin-top: 16px;
}

.workflow-final-result-label {
  margin-bottom: 6px;
  color: var(--addp-text-secondary);
  font-size: 13px;
  font-weight: 600;
}

.workflow-final-result-value {
  padding: 14px 16px;
  color: var(--addp-text-primary);
  background: var(--addp-bg-secondary);
  border: 1px solid var(--addp-border-color);
  border-radius: 4px;
  font-size: 22px;
  font-weight: 600;
}

.workflow-final-result-json {
  max-height: 320px;
  margin: 0;
  padding: 12px;
  overflow: auto;
  color: var(--addp-text-primary);
  background: var(--addp-bg-secondary);
  border: 1px solid var(--addp-border-color);
  border-radius: 4px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.log-item {
  display: flex;
  align-items: center;
  gap: 12px;
}

.log-message {
  color: var(--addp-text-secondary);
  font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
  font-size: 13px;
}

@keyframes rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.rotating {
  animation: rotate 1s linear infinite;
}
</style>

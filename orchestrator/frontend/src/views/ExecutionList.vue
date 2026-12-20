<template>
  <div class="execution-list">
    <div class="header">
      <h2>{{ t('orchestrator.executionList.title') }}</h2>
      <div class="header-actions">
        <MonitorExecutionsButton
          module="orchestrator"
          task-type="orchestration"
          :source-task-id="route.params.id"
          scope="task"
          type="primary"
          plain
        />
        <el-button @click="handleBack">{{ t('orchestrator.executionList.backBtn') }}</el-button>
      </div>
    </div>

    <el-table :data="executions" style="width: 100%" v-loading="loading">
      <el-table-column prop="execution_id" :label="t('orchestrator.executionList.colExecutionId')" width="260" show-overflow-tooltip></el-table-column>
      <el-table-column :label="t('orchestrator.versions.origin')" width="152">
        <template #default="{ row }">
          <el-tag v-if="row.environment === 'production'" type="success">{{ t('orchestrator.versions.production') }} #{{ row.release_number }} · v{{ row.revision }}</el-tag>
          <span v-else>{{ row.environment === 'development' ? t('orchestrator.versions.draft') : '—' }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="t('orchestrator.executionList.colStatus')" width="120">
        <template #default="scope">
          <el-tag :type="executionStatusType(scope.row.status)">
            {{ getStatusText(scope.row.status, t) }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="current_step" :label="t('orchestrator.executionList.colCurrentStep')" width="150"></el-table-column>
      <el-table-column :label="t('orchestrator.executionList.colStartTime')" width="180">
        <template #default="scope">
          {{ formatTime(scope.row.started_at) }}
        </template>
      </el-table-column>
      <el-table-column :label="t('orchestrator.executionList.colEndTime')" width="180">
        <template #default="scope">
          {{ formatTime(scope.row.completed_at) }}
        </template>
      </el-table-column>
      <el-table-column :label="t('orchestrator.executionList.colError')" show-overflow-tooltip>
        <template #default="scope">
          {{ executionFailureMessage(scope.row, t) || '-' }}
        </template>
      </el-table-column>
      <el-table-column :label="t('orchestrator.executionList.colActions')" width="120">
        <template #default="scope">
          <el-button size="small" @click="handleViewDetail(scope.row)">{{ t('orchestrator.executionList.detailBtn') }}</el-button>
        </template>
      </el-table-column>
    </el-table>

    <div class="pagination">
      <el-pagination
        v-model:current-page="currentPage"
        v-model:page-size="pageSize"
        :total="total"
        @current-change="handlePageChange"
        layout="total, prev, pager, next"
      />
    </div>

    <!-- 执行详情对话框 -->
    <el-dialog
      v-model="detailVisible"
      class="addp-dialog"
      :title="t('orchestrator.executionList.detailDialogTitle')"
      width="min(800px, calc(100vw - 24px))"
      @opened="focusDetailClose"
    >
      <div v-if="currentExecution" ref="detailContentRef" class="execution-detail">
        <div class="detail-actions">
          <el-button size="small" type="primary" @click="openExecutionInMonitor(currentExecution.execution_id)">
            {{ t('orchestrator.executionList.viewMonitorTreeBtn') }}
          </el-button>
        </div>
        <ProductionRunActions
          v-if="detailVisible && currentExecution.environment === 'production' && currentExecution.source_task_id === route.params.id && auth.hasPermission('orchestrator.workflow.read')"
          :key="currentExecution.execution_id" :execution="currentExecution"
          :number="currentExecution.release_number" :revision="currentExecution.revision"
          :can-run="auth.hasPermission('orchestrator.workflow.execute')" :can-edit="auth.hasPermission('orchestrator.workflow.update')"
          :read-live="readLiveRelease" :start="orchestrationAPI.runProduction"
          @edit="id => navigateOrchestratorRoute(router, '/orchestrations/' + id + '/edit')"
        />
        <p v-if="currentExecution.parent_execution_id">{{ t('orchestrator.versions.parent') }} · {{ currentExecution.parent_execution_id }}</p>
        <details v-if="currentExecution.environment === 'production'">
          <summary>{{ t('orchestrator.versions.trace') }} · #{{ currentExecution.release_number }} / V{{ currentExecution.revision }}</summary>
          <p v-if="referenceError">{{ t('orchestrator.versions.checks.unknown') }}</p>
          <ul v-else-if="references">
            <li v-for="step in references.definition.steps" :key="step.id">
              {{ step.name }} · {{ step.provider }}/{{ step.task_type }} #{{ step.task_id }} · #{{ references.pins[step.id].number }} / V{{ references.pins[step.id].revision }}
            </li>
          </ul>
        </details>
        <OrchestrationExecutionResult :current-execution="currentExecution" />
      </div>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, onBeforeUnmount, onMounted, computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import orchestrationAPI from '../api/orchestration'
import OrchestrationExecutionResult from '../components/OrchestrationExecutionResult.vue'
import { executionFailureMessage, executionStatusType, formatTime, getStatusText } from '../utils/executionPresentation'
import { navigateOrchestratorRoute, orchestrationListLocation } from '@/utils/moduleNavigation'
import { useAuthStore } from '../store/auth'
import { ProductionRunActions, MonitorExecutionsButton, openMonitorExecution, useConsolePageDescriptor, focusElement } from '@common-ui'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

async function readLiveRelease(id) {
  const { task, releases } = await orchestrationAPI.versions(id)
  if (!task.online) return null
  const head = releases[0]
  if (String(task.id) !== id || head?.number !== task.release_number || head.action === 'offline') throw new Error()
  return head
}

const executions = ref([])
const orchestration = ref(null)
useConsolePageDescriptor(router, 'orchestrator', {
  title: computed(() => t('orchestrator.executionList.recentVisitTitle')),
  subject: computed(() => orchestration.value?.name || ''),
  ready: computed(() => Boolean(orchestration.value?.name))
})
const loading = ref(false)
const currentPage = ref(1)
const pageSize = ref(20)
const total = ref(0)

const detailContentRef = ref(null)
function focusDetailClose() {
  focusElement(detailContentRef.value?.closest('.el-dialog')?.querySelector('.el-dialog__headerbtn'), { preserveDialogFocus: true })
}

const detailVisible = ref(false)
const currentExecution = ref(null)
let refreshTimer = null

onMounted(() => {
  orchestrationAPI.get(route.params.id).then(data => { orchestration.value = data }).catch(() => {})
  loadExecutions()
  refreshTimer = window.setInterval(() => loadExecutions(false), 5000)
})

onBeforeUnmount(() => {
  if (refreshTimer) {
    window.clearInterval(refreshTimer)
    refreshTimer = null
  }
})

async function loadExecutions(showLoading = true) {
  if (showLoading) {
    loading.value = true
  }
  try {
    const orchId = route.params.id
    const result = await orchestrationAPI.listExecutions(orchId, {
      page: currentPage.value,
      page_size: pageSize.value
    })
    executions.value = result.data || []
    total.value = result.total
  } catch (error) {
    ElMessage.error(t('orchestrator.executionList.loadFailed'))
  } finally {
    if (showLoading) {
      loading.value = false
    }
  }
}

const references = ref(null)
const referenceError = ref(false)
let detailRequest = 0
async function handleViewDetail(row) {
  const request = ++detailRequest
  try {
    const execution = await orchestrationAPI.getExecution(row.id)
    if (request !== detailRequest) return
    references.value = null
    referenceError.value = false
    currentExecution.value = execution
    updateExecutionInList(execution)
    detailVisible.value = true
    if (execution.environment === 'production' && execution.revision) {
      try {
        const version = await orchestrationAPI.version(route.params.id, execution.revision)
        if (request === detailRequest) references.value = version
      } catch {
        if (request === detailRequest) referenceError.value = true
      }
    }
  } catch (error) {
    ElMessage.error(t('orchestrator.executionList.detailLoadFailed'))
  }
}

function updateExecutionInList(execution) {
  const index = executions.value.findIndex(item => item.id === execution.id)
  if (index >= 0) {
    executions.value.splice(index, 1, execution)
  }
}

function handlePageChange() {
  loadExecutions()
}

function handleBack() {
  navigateOrchestratorRoute(router, orchestrationListLocation(route.query), { history: 'replace' })
}

async function openExecutionInMonitor(executionID) {
  if (!executionID) return
  await openMonitorExecution(executionID)
}
</script>

<style scoped>
.execution-list {
  padding: 20px;
}

.header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 20px;
}

.header-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.header-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

h2 {
  margin: 0;
}

.pagination {
  margin-top: 20px;
  display: flex;
  justify-content: center;
}

.detail-actions {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 12px;
}

</style>

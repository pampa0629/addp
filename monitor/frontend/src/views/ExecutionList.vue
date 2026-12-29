<template>
  <div class="execution-list">
    <el-card shadow="hover">
      <template #header>
        <div class="card-header">
          <span>{{ t('monitor.execution.title') }}</span>
        </div>
      </template>

      <!-- 过滤器 -->
      <el-form :inline="true" :model="filters" class="filter-form" @submit.prevent>
        <el-form-item :label="t('monitor.execution.filter.preset')">
          <el-select
            v-model="selectedPreset"
            :placeholder="t('monitor.execution.filter.preset_placeholder')"
            clearable
            style="width: 180px;"
            @change="applyPreset"
          >
            <el-option
              v-for="option in presetOptions"
              :key="option.value || 'all'"
              :label="option.label"
              :value="option.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.module')">
          <el-select
            v-model="filters.module"
            :placeholder="t('monitor.execution.filter.module_placeholder')"
            clearable
            style="width: 150px;"
            @change="handleModuleChange"
          >
            <el-option
              v-for="option in moduleOptions"
              :key="option.value"
              :label="option.label"
              :value="option.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.task_type')">
          <el-select
            v-model="filters.task_type"
            :placeholder="t('monitor.execution.filter.task_type_placeholder')"
            clearable
            :disabled="filters.module && taskTypeOptions.length === 0"
            style="width: 180px;"
            @change="handleTaskTypeChange"
          >
            <el-option
              v-for="option in taskTypeOptions"
              :key="option.value"
              :label="option.label"
              :value="option.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.source_task_id')">
          <el-input
            v-model="filters.source_task_id"
            :placeholder="t('monitor.execution.filter.source_task_id_placeholder')"
            :disabled="!filters.module || !filters.task_type"
            clearable
            style="width: 180px;"
            @input="handleTaskIDInput"
            @keydown.enter="filterInput.enter"
          />
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.task_name')">
          <el-input v-model="filters.task_name" :placeholder="t('monitor.execution.filter.task_name_placeholder')" clearable style="width: 200px;" @input="handleTextFilterInput" @keydown.enter="filterInput.enter" />
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.execution_id')">
          <el-input v-model="filters.execution_id" :placeholder="t('monitor.execution.filter.execution_id_placeholder')" clearable style="width: 280px;" @input="handleTextFilterInput" @keydown.enter="filterInput.enter" />
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.source')">
          <el-select
            v-model="filters.source"
            :placeholder="t('monitor.execution.filter.source_placeholder')"
            clearable
            filterable
            allow-create
            default-first-option
            style="width: 150px;"
            @change="filterInput.submit"
          >
            <el-option
              v-for="option in sourceOptions"
              :key="option.value"
              :label="option.label"
              :value="option.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.status')">
          <el-select v-model="filters.status" :placeholder="t('monitor.execution.filter.status_placeholder')" clearable style="width: 150px;" @change="filterInput.submit">
            <el-option :label="t('monitor.execution.status.pending')" value="pending" />
            <el-option :label="t('monitor.execution.status.running')" value="running" />
            <el-option :label="t('monitor.execution.status.success')" value="success" />
            <el-option :label="t('monitor.execution.status.failed')" value="failed" />
            <el-option :label="t('monitor.execution.status.timeout')" value="timeout" />
            <el-option :label="t('monitor.execution.status.cancelled')" value="cancelled" />
          </el-select>
        </el-form-item>
        <el-form-item :label="t('monitor.execution.filter.trigger_type')">
          <el-select v-model="filters.trigger_type" :placeholder="t('monitor.execution.filter.trigger_placeholder')" clearable style="width: 150px;" @change="filterInput.submit">
            <el-option :label="t('monitor.execution.trigger.manual')" value="manual" />
            <el-option :label="t('monitor.execution.trigger.scheduled')" value="scheduled" />
            <el-option :label="t('monitor.execution.trigger.event')" value="event" />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button @click="handleReset">
            <el-icon><RefreshLeft /></el-icon>
            {{ t('monitor.execution.filter.reset') }}
          </el-button>
        </el-form-item>
      </el-form>

      <el-alert v-if="listLoadFailed" :title="t('monitor.execution.list_read_failed')" :description="listFailureReason === 'list_load_failed' ? t('monitor.execution.load_failed') : (listFailureReason ? t('monitor.execution.detail.' + listFailureReason) : '')" type="warning" :closable="false" show-icon class="execution-list-error">
        <template #default><el-button text type="primary" @click="reloadExecutions">{{ t('monitor.execution.filter.retry') }}</el-button></template>
      </el-alert>

      <!-- 执行记录表格 -->
      <execution-table
        :executions="executions"
        :task-providers="taskProviders"
        @view="handleViewExecution"
        v-loading="loading"
      />

      <!-- 分页 -->
      <div class="pagination">
        <el-pagination
          :current-page="pagination.page"
          :page-size="pagination.page_size"
          :page-sizes="[10, 20, 50, 100]"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @update:page-size="handleSizeChange"
          @update:current-page="handlePageChange"
        />
      </div>
    </el-card>

    <!-- 执行详情对话框 -->
    <el-dialog
      v-model="detailDialogVisible"
      :title="t('monitor.execution.detail.title')"
      width="72%"
      top="4vh"
      :close-on-click-modal="false"
      class="execution-detail-dialog"
    >
      <StatusAnnouncer :message="detailStatusMessage" />
      <div
        v-if="detailLoading" class="detail-loading"
        v-loading="detailLoading"
        :element-loading-text="t('monitor.execution.detail.loading')"
      />
      <el-result
        v-else-if="detailLoadFailed"
        icon="error"
        :title="t('monitor.execution.detail.load_failed')"
        :sub-title="detailFailureReason ? t('monitor.execution.detail.' + detailFailureReason) : ''"
      >
        <template #extra>
          <el-button type="primary" @click="reloadExecutionDetail">
            {{ t('monitor.execution.detail.reload') }}
          </el-button>
        </template>
      </el-result>
      <div v-else-if="currentExecution" class="execution-detail-content">
        <CleanupAdmission :execution="currentExecution" />
        <ExecutionFailure
          :status="currentExecution.status"
          :error-details="currentExecution.error_details"
          :execution-id="currentExecution.execution_id"
        />
        <header class="execution-detail-heading">
          <div>
            <h3>{{ executionDisplayName(currentExecution) }}</h3>
            <div class="execution-detail-subtitle">
              <el-tag :type="getStatusType(currentExecution.status)" size="small">{{ getStatusText(currentExecution.status) }}</el-tag>
              <span>{{ formatTaskType(currentExecution) }}</span>
              <span>{{ currentExecution.module }}</span>
            </div>
          </div>
          <div class="execution-detail-identity">
            <code>{{ currentExecution.execution_id }}</code>
            <el-button text size="small" @click="copyExecutionID">{{ t('monitor.execution.detail.copy_uuid') }}</el-button>
          </div>
        </header>
        <div class="detail-actions">
          <el-button v-if="professionalRoute" type="primary" @click="openConsoleRoute(professionalRoute)">
            {{ t('monitor.execution.detail.open_professional_details') }}
          </el-button>
          <el-button v-if="currentExecution.source_task_id" @click="openOwnerTask(currentExecution)">
            <el-icon><Link /></el-icon>
            {{ t('monitor.execution.detail.open_task_definition') }}
          </el-button>
        </div>

        <h4>{{ t('monitor.execution.detail.overview') }}</h4>
        <el-descriptions :column="2" border>
          <el-descriptions-item :label="t('monitor.execution.detail.module')">
            <el-tag size="small">{{ currentExecution.module }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.source')">
            <el-tag size="small" type="info">{{ currentExecution.source || '-' }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.type')">
            {{ formatTaskType(currentExecution) }}
          </el-descriptions-item>

          <el-descriptions-item :label="t('monitor.execution.detail.source_task_name')">
            {{ currentExecution.source_task_name || '-' }}
          </el-descriptions-item>
          <el-descriptions-item
            v-if="currentExecution.retry_of_execution_id"
            :label="t('monitor.execution.detail.recovered_from_execution')"
          >
            <el-button
              link
              type="primary"
              size="small"
              @click="openRelatedExecution(currentExecution.retry_of_execution_id)"
            >
              {{ currentExecution.retry_of_execution_id }}
            </el-button>
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.status')">
            <el-tag :type="getStatusType(currentExecution.status)">
              {{ getStatusText(currentExecution.status) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="isContinuousExecution(currentExecution) ? t('monitor.execution.detail.runtime_mode') : t('monitor.execution.detail.progress')">
            <el-tag v-if="isContinuousExecution(currentExecution)" size="small" type="info">
              {{ t('monitor.execution.detail.continuous_mode') }}
            </el-tag>
            <template v-else>{{ currentExecution.progress }}%</template>
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.trigger_type')">
            {{ getTriggerText(currentExecution.trigger_type) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.duration')">
            {{ formatDuration(currentExecution.run_duration_ms) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.queue_duration')">
            {{ formatDuration(currentExecution.queue_duration_ms) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.created_at')">
            {{ formatDate(currentExecution.created_at) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.started_at')">
            {{ formatDate(currentExecution.started_at) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.completed_at')">
            {{ formatDate(currentExecution.completed_at) }}
          </el-descriptions-item>
        </el-descriptions>

        <ExecutionLineageSummary
          :metadata="currentExecutionMetadata"
          :execution-result-route="professionalRoute"
        />
        <div v-if="executionTreeData.length" class="execution-tree">
          <h4>{{ t('monitor.execution.detail.execution_tree') }}</h4>
          <el-tree
            :data="executionTreeData"
            :props="executionTreeProps"
            node-key="node_key"
            :current-node-key="currentExecution?.execution_id"
            default-expand-all
            highlight-current
            @node-click="handleExecutionTreeNodeClick"
          >
            <template #default="{ data }">
              <div class="execution-tree-node">
                <div class="execution-tree-node-main">
                  <span class="execution-tree-title">
                    {{ executionDisplayName(data.execution) }}
                  </span>
                  <el-tag size="small" effect="plain">{{ data.execution.module }}</el-tag>
                  <el-tag size="small" type="info" effect="plain">{{ formatTaskType(data.execution) }}</el-tag>
                  <el-tag size="small" :type="getStatusType(data.execution.status)">
                    {{ getStatusText(data.execution.status) }}
                  </el-tag>
                </div>
                <div class="execution-tree-node-meta">
                  <span>{{ t('monitor.execution.detail.duration') }}: {{ formatDuration(data.execution.run_duration_ms) }}</span>
                  <span>{{ t('monitor.execution.detail.source') }}: {{ data.execution.source || '-' }}</span>
                  <span>{{ t('monitor.execution.detail.source_task_id') }}: {{ data.execution.source_task_id || '-' }}</span>
                  <span>{{ t('monitor.execution.detail.uuid') }}: {{ data.execution.execution_id }}</span>
                </div>
              </div>
            </template>
          </el-tree>
        </div>

        <div v-if="hasContinuousObservability" class="detail-section">
          <el-alert
            v-for="signal in continuousSignals"
            :key="signal.code"
            :title="continuousSignalText(signal.code)"
            :description="continuousSignalDescription(signal)"
            :type="continuousSignalAlertType(signal.severity)"
            :closable="false"
            show-icon
            class="continuous-alert"
          />
          <div class="continuous-heading">
            <h4>{{ t('monitor.execution.detail.continuous.title') }}</h4>
            <div class="continuous-heading-tags">
              <el-tag :type="continuousHealthTagType(continuousDiagnostics.health || 'unknown')">
                {{ t('monitor.execution.detail.continuous.retention_health') }}: {{ continuousHealthText(continuousDiagnostics.health || 'unknown') }}
              </el-tag>
              <el-tag :type="continuousHealthTagType(continuousDiagnostics.checkpoint_health || 'unknown')">
                {{ t('monitor.execution.detail.continuous.checkpoint_health') }}: {{ continuousHealthText(continuousDiagnostics.checkpoint_health || 'unknown') }}
              </el-tag>
            </div>
          </div>
          <el-descriptions :column="2" border class="continuous-summary">
            <el-descriptions-item :label="t('monitor.execution.detail.continuous.sampled_at')">
              {{ formatDate(continuousDiagnostics.sampled_at) }}
            </el-descriptions-item>
            <el-descriptions-item :label="t('monitor.execution.detail.continuous.last_committed_at')">
              {{ formatDate(currentExecutionMetadata.continuous?.last_committed_at) }}
            </el-descriptions-item>
            <el-descriptions-item :label="t('monitor.execution.detail.continuous.last_event_at')">
              {{ formatDate(currentExecutionMetadata.continuous?.last_event_at) }}
            </el-descriptions-item>
            <el-descriptions-item :label="t('monitor.execution.detail.continuous.worker')">
              <span class="runtime-identity">{{ currentExecutionMetadata.continuous?.owner_instance_id || '-' }}</span>
            </el-descriptions-item>
            <el-descriptions-item :label="t('monitor.execution.detail.continuous.checkpoint_stale_after')">
              {{ formatContinuousDurationSeconds(continuousDiagnostics.checkpoint_stale_after_seconds) }}
            </el-descriptions-item>
          </el-descriptions>
          <template v-if="hasContinuousCapture">
            <h5 class="continuous-subheading">{{ t('monitor.execution.detail.continuous.capture.title') }}</h5>
            <el-descriptions :column="2" border class="continuous-summary">
              <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.generation')">
                {{ continuousMetric(continuousCapture.generation) }}
              </el-descriptions-item>
              <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.provider')">
                {{ continuousSourceProvider }}
              </el-descriptions-item>
              <template v-if="hasContinuousSourceRecovery">
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.recovery_health')">
                  <el-tag :type="continuousHealthTagType(continuousSourceRecovery.health)" size="small">
                    {{ continuousHealthText(continuousSourceRecovery.health) }}
                  </el-tag>
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.recovery_sampled_at')">
                  {{ formatDate(continuousSourceRecovery.sampled_at) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.capture_position')">
                  {{ continuousMetric(continuousSourceRecovery.capture_position) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.current_position')">
                  {{ continuousMetric(continuousSourceRecovery.current_position) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.earliest_position')">
                  {{ continuousMetric(continuousSourceRecovery.earliest_available_position) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.position_headroom')">
                  {{ continuousMetric(continuousSourceRecovery.position_headroom) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.window')">
                  {{ formatContinuousDurationSeconds(continuousSourceRecovery.window_seconds) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.earliest_available_at')">
                  {{ formatDate(continuousSourceRecovery.earliest_available_at) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.fra_used')">
                  {{ formatPercent(continuousSourceRecovery.fra_used_percent) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.fra_reclaimable')">
                  {{ formatPercent(continuousSourceRecovery.fra_reclaimable_percent) }}
                </el-descriptions-item>
              </template>
              <template v-if="hasContinuousSourceTransactions">
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.transactions_status')">
                  <el-tag :type="continuousSourceTransactions.status === 'available' ? 'success' : 'warning'" size="small">
                    {{ continuousTransactionStatusText(continuousSourceTransactions.status) }}
                  </el-tag>
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.transactions_sampled_at')">
                  {{ formatDate(continuousSourceTransactions.sampled_at) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.active_transactions')">
                  {{ continuousMetric(continuousSourceTransactions.active_count) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.oldest_transaction_position')">
                  {{ continuousMetric(continuousSourceTransactions.oldest_start_position) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.oldest_transaction_duration')">
                  {{ formatContinuousDurationSeconds(continuousSourceTransactions.oldest_duration_seconds) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.used_undo_blocks')">
                  {{ continuousMetric(continuousSourceTransactions.used_undo_blocks) }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('monitor.execution.detail.continuous.capture.used_undo_records')">
                  {{ continuousMetric(continuousSourceTransactions.used_undo_records) }}
                </el-descriptions-item>
              </template>
            </el-descriptions>
          </template>
          <el-table v-if="continuousPartitionRows.length" :data="continuousPartitionRows" border size="small" class="continuous-table">
            <el-table-column prop="partition" :label="t('monitor.execution.detail.continuous.partition')" width="90" />
            <el-table-column :label="t('monitor.execution.detail.continuous.health')" width="110">
              <template #default="{ row }">
                <el-tag :type="continuousHealthTagType(row.health)" size="small">
                  {{ continuousHealthText(row.health) }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.committed')" min-width="120">
              <template #default="{ row }">{{ continuousMetric(row.nextOffset) }}</template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.earliest')" min-width="120">
              <template #default="{ row }">{{ continuousMetric(row.earliestOffset) }}</template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.latest')" min-width="120">
              <template #default="{ row }">{{ continuousMetric(row.latestOffset) }}</template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.lag')" min-width="100">
              <template #default="{ row }">{{ continuousMetric(row.lagRecords) }}</template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.headroom')" min-width="130">
              <template #default="{ row }">{{ continuousMetric(row.recoveryHeadroomRecords) }}</template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.rate')" min-width="110">
              <template #default="{ row }">{{ formatContinuousRate(row.sourceRateRecordsPerSecond) }}</template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.horizon')" min-width="120">
              <template #default="{ row }">{{ formatContinuousDurationSeconds(row.retentionHorizonSeconds) }}</template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.checkpoint_health')" min-width="120">
              <template #default="{ row }">
                <el-tag :type="continuousHealthTagType(row.checkpointHealth)" size="small">
                  {{ continuousHealthText(row.checkpointHealth) }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="t('monitor.execution.detail.continuous.checkpoint_age')" min-width="120">
              <template #default="{ row }">{{ formatContinuousDurationSeconds(row.checkpointAgeSeconds) }}</template>
            </el-table-column>
          </el-table>
        </div>

        <section class="execution-process">
        <ExecutionSteps
          :execution-status="currentExecution.status"
          :steps="currentExecution.steps || []"
          :attempt-unverified="currentExecution.steps_attempt_unverified"
          :current-step="currentExecution.current_step || ''"
          :truncated="currentExecution.steps_truncated || currentExecution.diagnostics_truncated || executionTreeTruncated"
        />



        <ExecutionEvents
          v-if="detailDialogVisible && currentExecution.execution_id"
          :execution-id="currentExecution.execution_id"
          :load-page="loadExecutionEventPage"
          :running="isRunningStatus(currentExecution.status)"
        />

        </section>

        <details class="execution-technical">
          <summary>{{ t('monitor.execution.detail.technical') }}</summary>
          <el-descriptions :column="2" border>
          <el-descriptions-item :label="t('monitor.execution.detail.id')">
            {{ currentExecution.id }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.uuid')">
            {{ currentExecution.execution_id }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.source_task_id')">
            {{ currentExecution.source_task_id || '-' }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.attempt')">
            {{ currentExecution.attempt || 0 }} / {{ currentExecution.max_attempts || '-' }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.lease_state')">
            <el-tag :type="leaseStateTagType(currentExecution.lease_state)" size="small">
              {{ leaseStateText(currentExecution.lease_state) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.lease_owner')">
            <span class="runtime-identity">{{ currentExecution.lease_owner || '-' }}</span>
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.lease_expires_at')">
            {{ formatDate(currentExecution.lease_expires_at) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('monitor.execution.detail.recovery_reason')">
            {{ currentExecution.recovery_reason || '-' }}
          </el-descriptions-item>
          </el-descriptions>
        <ExecutionTraceStages
          v-if="detailDialogVisible"
          :execution-id="currentExecution.execution_id"
          @read-blocked="clearBlockedExecutionDetail"
        />

        <!-- 执行元数据 -->
        <div v-if="metadataSummaryItems.length" class="detail-section">
          <h4>{{ t('monitor.execution.detail.metadata') }}</h4>
          <el-descriptions
            v-if="metadataSummaryItems.length"
            :column="2"
            border
            class="metadata-summary"
          >
            <el-descriptions-item
              v-for="item in metadataSummaryItems"
              :key="item.summaryKey"
              :label="item.label"
            >
              <el-tag v-if="item.tagType" :type="item.tagType" size="small">
                {{ item.value }}
              </el-tag>
              <span v-else>{{ item.value }}</span>
            </el-descriptions-item>
          </el-descriptions>
        </div>

        </details>
      </div>
    </el-dialog>
  </div>
</template>

<script setup>
import { computed, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { CleanupAdmission, parseCleanupAdmission, ExecutionSteps, ExecutionEvents, ExecutionFailure, buildExecutionResultRoute, openConsoleRoute } from '@common-ui'
import { allowsConsoleRoute } from '../../../../common-frontend/basic/src/authorization/consoleRouteAccess.js'
import { useAuthStore } from '@/store/auth'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Link } from '@element-plus/icons-vue'
import {
  buildContinuousPartitionRows,
  buildContinuousSignals,
  buildTaskEditUrlFromProviders,
  continuousHealthTagType,
  continuousSignalTagType,
  createAutoFilter,
  formatContinuousDurationSeconds,
  formatContinuousRate,
  getContinuousCapture,
  getContinuousDiagnostics,
  hasContinuousExecutionMetadata,
  resolveTaskTypeDisplayName,
  StatusAnnouncer,
  useConsolePageDescriptor
} from '@common-ui'
import ExecutionTraceStages from '@/components/ExecutionTraceStages.vue'
import { listExecutions, getExecutionTreeByExecutionID, listTaskProviders, getExecutionEvents } from '@/api/monitor'
import ExecutionLineageSummary from '@/components/ExecutionLineageSummary.vue'
import ExecutionTable from '@/components/ExecutionTable.vue'
import { executionDetailLocation } from '@/utils/executionNavigation'
import { navigateMonitorRoute } from '@/utils/moduleNavigation'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const professionalRoute = computed(() => {
  const execution = currentExecution.value
  if (!execution) return ''
  const destination = buildExecutionResultRoute(execution, '/monitor/executions?' + new URLSearchParams({ ...route.query, execution_id: execution.execution_id }))
  if (!destination) return ''
  const auth = useAuthStore()
  if (!allowsConsoleRoute(destination, auth.contextType, auth.permissions)) return ''
  if (execution.module !== 'develop' || execution.task_type === 'cleanup_executor') return destination
  const permission = execution.task_type === 'script' ? 'develop.notebook.read' : 'develop.data_read.execute'
  return auth.hasPermission(permission) ? destination : ''
})

// 过滤条件
const filters = ref({
  module: '',
  task_type: '',
  source_task_id: '',
  task_name: '',
  execution_id: '',
  source: '',
  status: '',
  trigger_type: ''
})
let appliedFilters = { ...filters.value }

// 分页
const pagination = ref({
  page: 1,
  page_size: 20,
  total: 0
})

// 数据
const executions = ref([])
const taskProviders = ref([])
const selectedPreset = ref('')
const loading = ref(false)
const detailDialogVisible = ref(false)
const detailLoading = ref(false)
const detailLoadFailed = ref(false)
const detailFailureReason = ref('')
const listLoadFailed = ref(false)
const listFailureReason = ref('')
const currentExecution = ref(null)
const pageVisible = ref(!document.hidden)
const filterInput = createAutoFilter({
  apply: applyFilters,
  enabled: () => route.name === 'ExecutionList',
  visible: () => pageVisible.value,
  pause: () => {}
})
useConsolePageDescriptor(router, 'monitor', {
  title: computed(() => t('monitor.execution.recentDetailTitle')),
  subject: computed(() => currentExecution.value?.source_task_name || currentExecution.value?.execution_id || ''),
  ready: computed(() => Boolean(route.query.execution_id && currentExecution.value?.execution_id))
})
const executionTreeData = ref([])
const openedExecutionID = ref('')
const EXECUTION_LIST_REFRESH_INTERVAL_MS = 5000
const EXECUTION_DETAIL_REFRESH_INTERVAL_MS = 1000
let executionListRefreshTimer = null
let executionDetailRefreshTimer = null
let executionListRefreshInFlight = false
let executionDetailRefreshInFlight = false
let pendingListRoutePath = ''
let executionListRequestToken = 0
let detailRequestToken = 0
const executionTreeProps = {
  children: 'children'
}

const providerOptions = computed(() => taskProviders.value
  .filter(provider => hasValue(provider?.module_name))
  .map(provider => ({
    value: provider.module_name,
    label: provider.display_name || provider.module_name,
    provider
  }))
  .sort((a, b) => a.label.localeCompare(b.label)))

const moduleOptions = computed(() => {
  const options = [...providerOptions.value]
  if (!options.some(option => option.value === 'system')) {
    options.unshift({ value: 'system', label: t('monitor.execution.system_module') })
  }
  return options
})
const presetOptions = [
  { label: t('monitor.execution.preset.all'), value: '' },
  { label: t('monitor.execution.preset.cleanup_system'), value: 'cleanup_system' }
]

const sourceOptions = computed(() => {
  const options = new Map()
  for (const option of providerOptions.value) {
    options.set(option.value, option.label)
  }
  for (const execution of executions.value) {
    if (hasValue(execution?.source) && !options.has(execution.source)) {
      options.set(execution.source, execution.source)
    }
  }
  return Array.from(options, ([value, label]) => ({ value, label }))
})

const taskTypeOptions = computed(() => {
  const options = new Map()
  const selectedModule = filters.value.module

  for (const provider of taskProviders.value) {
    if (selectedModule && provider.module_name !== selectedModule) {
      continue
    }
    for (const taskType of parseTaskCapabilities(provider.capabilities)) {
      if (!options.has(taskType.value)) {
        options.set(taskType.value, taskType.label)
      }
    }
  }

  return Array.from(options, ([value, label]) => ({ value, label }))
})

const hasRunningListExecution = computed(() => (
  executions.value.some(execution => isRunningStatus(execution?.status))
))

const hasRunningOpenedExecution = computed(() => (
  detailDialogVisible.value && hasRunningTreeExecution(executionTreeData.value)
))

function hasRunningTreeExecution(nodes) {
  return nodes.some(node => isRunningStatus(node.execution?.status) || hasRunningTreeExecution(node.children || []))
}

const shouldRefreshExecutionList = computed(() => (
  pageVisible.value && hasRunningListExecution.value
))

const shouldRefreshOpenedExecution = computed(() => (
  pageVisible.value && hasRunningOpenedExecution.value
))

const detailStatusMessage = computed(() => {
  if (detailLoading.value) return t('monitor.execution.detail.loading')
  if (detailLoadFailed.value) return t('monitor.execution.detail.load_failed')
  return ''
})

const executionTreeTruncated = computed(() => {
  const hasTruncation = nodes => nodes.some(node => node.truncated || hasTruncation(node.children || []))
  return hasTruncation(executionTreeData.value)
})

const currentExecutionMetadata = computed(() => normalizeObject(currentExecution.value?.metadata))



const metadataSummaryItems = computed(() => buildMetadataSummaryItems(currentExecutionMetadata.value))
const continuousDiagnostics = computed(() => getContinuousDiagnostics(currentExecutionMetadata.value))
const continuousCapture = computed(() => getContinuousCapture(currentExecutionMetadata.value))
const continuousSourceRecovery = computed(() => normalizeObject(continuousCapture.value.source_recovery))
const continuousSourceTransactions = computed(() => normalizeObject(continuousCapture.value.source_transactions))
const continuousSourceProvider = computed(() => continuousSourceRecovery.value.provider || continuousSourceTransactions.value.provider || '-')
const hasContinuousSourceRecovery = computed(() => Object.keys(continuousSourceRecovery.value).length > 0)
const hasContinuousSourceTransactions = computed(() => Object.keys(continuousSourceTransactions.value).length > 0)
const hasContinuousCapture = computed(() => Object.keys(continuousCapture.value).length > 0)
const continuousPartitionRows = computed(() => buildContinuousPartitionRows(currentExecutionMetadata.value))
const continuousSignals = computed(() => buildContinuousSignals(
  currentExecutionMetadata.value,
  currentExecution.value?.status
))
const hasContinuousObservability = computed(() => continuousPartitionRows.value.length > 0 ||
  Object.keys(continuousDiagnostics.value).length > 0 || hasContinuousCapture.value || continuousSignals.value.length > 0)

function isContinuousExecution(execution) {
  return hasContinuousExecutionMetadata(normalizeObject(execution?.metadata))
}

function continuousSignalText(code) {
  if (!code) return '-'
  const key = `monitor.execution.detail.continuous.signals.${code}.title`
  return te(key) ? t(key) : code
}

function continuousSignalDescription(signal) {
  const key = `monitor.execution.detail.continuous.signals.${signal.code}.description`
  const recovery = signal.recovery || {}
  const diagnostics = signal.diagnostics || {}
  return t(key, {
    failures: recovery.consecutiveFailures ?? 0,
    nextAttempt: formatDate(recovery.notBefore),
    threshold: formatContinuousDurationSeconds(diagnostics.checkpoint_stale_after_seconds),
    error: diagnostics.error ? t(`common.executionFailure.${diagnostics.error}`) : '-'
  })
}

function continuousSignalAlertType(severity) {
  return severity === 'critical' ? 'error' : continuousSignalTagType(severity)
}

function continuousTransactionStatusText(status) {
  if (!status) return '-'
  const key = `monitor.execution.detail.continuous.capture.transaction_status_values.${status}`
  return te(key) ? t(key) : status
}

function formatPercent(value) {
  const numeric = Number(value)
  return Number.isFinite(numeric) ? `${numeric.toFixed(2)}%` : '-'
}

function parseTaskCapabilities(capabilities) {
  const parsed = parseCapabilities(capabilities)
  const taskCapabilities = Array.isArray(parsed.task_capabilities) ? parsed.task_capabilities : []
  return taskCapabilities
    .filter(item => hasValue(item?.type) && !item.deprecated)
    .map(item => ({
      value: item.type,
      label: item.display_name || item.type
    }))
}

function parseCapabilities(capabilities) {
  if (!capabilities) return {}
  if (typeof capabilities === 'object') return capabilities
  try {
    return JSON.parse(capabilities)
  } catch {
    return {}
  }
}

function normalizeObject(value) {
  if (!value) return {}
  if (typeof value === 'object' && !Array.isArray(value)) return value
  if (typeof value !== 'string') return {}
  try {
    const parsed = JSON.parse(value)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {}
  } catch {
    return {}
  }
}

function buildMetadataSummaryItems(metadata) {
  const items = []
  appendTileGenerationTargetSummary(items, normalizeObject(metadata.tile_generation_target))
  appendVectorMaterializedViewSummary(items, metadata)
  appendMetadataField(items, 'source_srid', metadata.source_srid)
  appendMetadataField(items, 'target_srid', metadata.target_srid)
  appendMetadataField(items, 'extent_srid', metadata.extent_srid)
  appendMetadataField(items, 'min_zoom', metadata.min_zoom)
  appendMetadataField(items, 'max_zoom', metadata.max_zoom)
  appendMetadataField(items, 'total_tiles', metadata.total_tiles)
  appendMetadataField(items, 'generated_tiles', metadata.generated_tiles)
  appendMetadataField(items, 'cached_tiles', metadata.cached_tiles)
  appendMetadataField(items, 'failed_tiles', metadata.failed_tiles)
  appendMetadataField(items, 'stop_reason', metadata.stop_reason)
  appendMetadataField(items, 'recovered_from_execution_id', metadata.recovered_from_execution_id)
  appendMetadataField(items, 'recovery_attempt', metadata.recovery_attempt)
  for (const key of ['catalog_nodes_scanned', 'items_scanned', 'fields_scanned', 'finding_count', 'quality_score']) {
    appendMetadataField(items, key, metadata[key])
  }
  const runtime = normalizeObject(metadata.runtime_status)
  appendMetadataField(items, 'runtime_status', runtime.status)
  appendMetadataField(items, 'runtime_execution_id', runtime.runtime_execution_id)
  appendMetadataField(items, 'runtime_error_code', runtime.error_code)
  return dedupeMetadataSummaryItems(items)
}

function appendTileGenerationTargetSummary(items, target) {
  if (Object.keys(target).length === 0) return

  const qualifiedName = [target.schema, target.table].filter(hasValue).join('.')
  appendMetadataField(items, 'tile_generation_target', qualifiedName)
  appendMetadataField(items, 'geometry_column', target.geom_column)
  appendMetadataField(items, 'target_srid', target.srid)
  appendMetadataField(items, 'target_kind', target.target_kind, {
    value: formatTargetKind(target.target_kind),
    tagType: targetKindTagType(target.target_kind)
  })
  appendMetadataField(items, 'optimization_recommended', target.optimization_recommended, {
    value: formatBoolean(target.optimization_recommended),
    tagType: target.optimization_recommended ? 'warning' : 'success'
  })
  appendMetadataField(items, 'optimization_recommendation', target.optimization_recommendation)
}

function appendVectorMaterializedViewSummary(items, metadata) {
  if (!hasValue(metadata.target_table) && !hasValue(metadata.target_kind)) return

  const qualifiedName = [metadata.target_schema, metadata.target_table].filter(hasValue).join('.')
  appendMetadataField(items, 'vector_materialized_view_target', qualifiedName)
  appendMetadataField(items, 'target_kind', metadata.target_kind, {
    value: formatTargetKind(metadata.target_kind),
    tagType: targetKindTagType(metadata.target_kind)
  })
  appendMetadataField(items, 'geometry_column', metadata.target_geometry_column)
  appendMetadataField(items, 'row_count_estimate', metadata.row_count_estimate)
  appendMetadataField(items, 'analyze_executed', metadata.analyze_executed, {
    value: formatBoolean(metadata.analyze_executed),
    tagType: metadata.analyze_executed ? 'success' : 'info'
  })
}

function appendMetadataField(items, key, rawValue, options = {}) {
  if (!hasValue(rawValue)) return
  items.push({
    summaryKey: `${key}:${items.length}`,
    key,
    label: t(`monitor.execution.detail.metadata_fields.${key}`),
    value: options.value || formatMetadataValue(rawValue),
    tagType: options.tagType || ''
  })
}

function dedupeMetadataSummaryItems(items) {
  const seen = new Set()
  return items.filter(item => {
    const dedupeKey = `${item.key}:${item.value}`
    if (seen.has(dedupeKey)) return false
    seen.add(dedupeKey)
    return true
  })
}

function formatMetadataValue(value) {
  if (typeof value === 'boolean') return formatBoolean(value)
  if (typeof value === 'number') return String(value)
  if (typeof value === 'string') return value
  return JSON.stringify(value)
}

function formatWorkflowResultValue(value) {
  if (typeof value === 'number') return String(value)
  if (typeof value === 'boolean') return formatBoolean(value)
  return String(value)
}

function formatBoolean(value) {
  return value ? t('monitor.execution.detail.boolean.yes') : t('monitor.execution.detail.boolean.no')
}

function formatTargetKind(targetKind) {
  if (!hasValue(targetKind)) return '-'
  const key = `monitor.execution.detail.target_kind.${targetKind}`
  return te(key) ? t(key) : targetKind
}

function targetKindTagType(targetKind) {
  const tagTypeMap = {
    source_table: 'warning',
    source_schema_materialized_view: 'success',
    external_3857_materialized_view: 'success'
  }
  return tagTypeMap[targetKind] || 'info'
}

// 加载执行记录
async function loadExecutions(options = {}) {
  if (appliedFilters.source_task_id && (!appliedFilters.module || !appliedFilters.task_type)) {
    ElMessage.warning(t('monitor.execution.filter.source_task_id_requires_scope'))
    return
  }

  const requestToken = ++executionListRequestToken
  const silent = options.silent === true
  if (!silent) {
    loading.value = true
  }
  try {
    const params = {
      ...appliedFilters,
      page: pagination.value.page,
      page_size: pagination.value.page_size
    }
    const data = await listExecutions(params)
    if (requestToken !== executionListRequestToken) return
    for (const item of data.executions || []) parseCleanupAdmission(item.cleanup_admission, item)
    executions.value = data.executions || []
    pagination.value.total = data.total || 0
    listLoadFailed.value = false
    listFailureReason.value = ''
  } catch (error) {
    if (requestToken !== executionListRequestToken) return
    const status = error.response?.status
    const ownerUnavailable = status === 503 && error.response?.data?.error_code === 'execution_owner_unavailable'
    if ([401, 403, 404].includes(status) || ownerUnavailable) {
      executions.value = []
      pagination.value.total = 0
    }
    listLoadFailed.value = true
    listFailureReason.value = ownerUnavailable ? 'owner_unavailable' : ([401, 403, 404].includes(status) ? 'read_forbidden' : 'list_load_failed')
    if (!silent) {
      ElMessage.error(t('monitor.execution.load_failed'))
    }
    console.error(error)
  } finally {
    if (requestToken === executionListRequestToken) {
      loading.value = false
    }
  }
}

// 恢复已有地址时保留原查询顺序和显式默认分页，供专业结果页精确返回。
function restoreListRoute(query) {
  filterInput.cancel()
  const nextModule = firstQueryValue(query.module)
  const nextTaskType = firstQueryValue(query.task_type)
  const nextSourceTaskID = firstQueryValue(query.source_task_id)
  const nextSource = firstQueryValue(query.source)
  const nextTriggerType = firstQueryValue(query.trigger_type)
  const nextStatus = firstQueryValue(query.status)
  const nextTaskName = firstQueryValue(query.task_name)
  const nextExecutionID = firstQueryValue(query.execution_id)
  const nextPage = Number(firstQueryValue(query.page))
  const nextPageSize = Number(firstQueryValue(query.page_size))
  filters.value.module = nextModule
  filters.value.task_type = nextTaskType
  filters.value.source_task_id = nextSourceTaskID
  filters.value.task_name = nextTaskName
  filters.value.execution_id = nextExecutionID
  filters.value.source = nextSource
  filters.value.trigger_type = nextTriggerType
  filters.value.status = nextStatus
  pagination.value.page = Number.isSafeInteger(nextPage) && nextPage >= 1 ? nextPage : 1
  pagination.value.page_size = [10, 20, 50, 100].includes(nextPageSize) ? nextPageSize : 20
  commitFilters()
  return loadExecutions()
}

function handleModuleChange() {
  filters.value.task_type = ''
  handleTaskTypeChange()
}

function handleTaskTypeChange() {
  filters.value.source_task_id = ''
  filterInput.submit()
}

function handleTaskIDInput(value) {
  if (value === '') filterInput.submit()
  else filterInput.queue()
}

function handleTextFilterInput(value) {
  if (value === '') filterInput.submit()
  else filterInput.queue()
}

async function loadTaskProviders() {
  try {
    taskProviders.value = await listTaskProviders()
  } catch (error) {
    taskProviders.value = []
    console.error(error)
  }
}

async function ensureTaskProviders() {
  if (taskProviders.value.length === 0) {
    await loadTaskProviders()
  }
}

function syncListRoute() {
  const query = {}
  const { execution_id, ...scope } = appliedFilters
  for (const [key, value] of Object.entries(scope)) {
    if (hasValue(value)) query[key] = String(value).trim()
  }
  if (pagination.value.page !== 1) query.page = String(pagination.value.page)
  if (pagination.value.page_size !== 20) query.page_size = String(pagination.value.page_size)
  if (execution_id) query.execution_id = execution_id
  const location = { path: route.path, query }
  const nextPath = router.resolve(location).fullPath
  if (nextPath === route.fullPath) return
  pendingListRoutePath = nextPath
  void router.replace(location)
}

function commitFilters() {
  appliedFilters = {
    ...filters.value,
    source_task_id: filters.value.source_task_id.trim(),
    task_name: filters.value.task_name.trim(),
    execution_id: filters.value.execution_id.trim()
  }
}

function applyFilters() {
  commitFilters()
  pagination.value.page = 1
  syncListRoute()
  return loadExecutions()
}

// 重置
function handleReset() {
  selectedPreset.value = ''
  filters.value = {
    module: '',
    task_type: '',
    source_task_id: '',
    task_name: '',
    execution_id: '',
    source: '',
    status: '',
    trigger_type: ''
  }
  filterInput.submit()
}

function applyPreset(preset) {
  selectedPreset.value = preset || ''
  filters.value.source_task_id = ''
  filters.value.task_name = ''
  filters.value.execution_id = ''
  if (preset === 'cleanup_system') {
    filters.value.module = 'system'
    filters.value.task_type = 'cleanup'
    filters.value.trigger_type = ''
    filters.value.source = 'system'
  } else {
    filters.value.module = ''
    filters.value.task_type = ''
    filters.value.source = ''
    filters.value.trigger_type = ''
  }
  filterInput.submit()
}

// 分页变化
function handlePageChange(page) {
  if (page === pagination.value.page) return
  pagination.value.page = page
  syncListRoute()
  loadExecutions()
}

function handleSizeChange(size) {
  if (size === pagination.value.page_size) return
  pagination.value.page_size = size
  pagination.value.page = 1
  syncListRoute()
  loadExecutions()
}

function reloadExecutions() {
  return loadExecutions()
}

// 查看执行详情
async function handleViewExecution(row) {
  const location = executionDetailLocation(row)
  if (!location) return
  await navigateMonitorRoute(router, { ...location, query: { ...route.query, ...location.query } })
}

async function openExecutionByExecutionID(executionID) {
  executionID = firstQueryValue(executionID)
  if (!hasValue(executionID) || openedExecutionID.value === executionID) {
    return
  }
  const requestToken = ++detailRequestToken
  detailDialogVisible.value = true
  detailLoading.value = true
  detailLoadFailed.value = false
  detailFailureReason.value = ''
  currentExecution.value = null
  executionTreeData.value = []
  openedExecutionID.value = ''
  try {
    const data = await getExecutionTreeByExecutionID(executionID)
    if (requestToken !== detailRequestToken) return
    openExecutionTree(data, executionID)
  } catch (error) {
    if (requestToken !== detailRequestToken) return
    detailLoadFailed.value = true
    detailFailureReason.value = ({ 403: 'read_forbidden', 404: 'record_unavailable', 503: 'owner_unavailable' })[error.response?.status] || ''
    ElMessage.error(t('monitor.execution.detail_failed'))
    console.error(error)
  } finally {
    if (requestToken === detailRequestToken) {
      detailLoading.value = false
    }
  }
}

function openRelatedExecution(executionID) {
  return openExecutionByExecutionID(executionID)
}

function reloadExecutionDetail() {
  return openExecutionByExecutionID(route.query.execution_id)
}

function openExecutionTree(data, requestedExecutionID = '') {
  const tree = normalizeExecutionTree(data)
  if (!tree) {
    throw new Error('invalid execution tree response')
  }
  const selectedExecutionID = currentExecution.value?.execution_id
  const selectedExecutionNode = findExecutionTreeNodeByID(tree, selectedExecutionID)?.execution || tree.execution
  const requestedExecutionNode = findExecutionTreeNodeByID(tree, requestedExecutionID)?.execution
  executionTreeData.value = [tree]
  currentExecution.value = requestedExecutionNode || selectedExecutionNode
  openedExecutionID.value = tree.execution.execution_id
  detailLoadFailed.value = false
  detailDialogVisible.value = true
}

function normalizeExecutionTree(node) {
  if (!node || !node.execution) {
    return null
  }
  parseCleanupAdmission(node.execution.cleanup_admission, node.execution)
  return {
    ...node,
    node_key: node.execution.execution_id,
    children: (node.children || [])
      .map(normalizeExecutionTree)
      .filter(Boolean)
  }
}

function findExecutionTreeNodeByID(node, executionID) {
  if (!node || !hasValue(executionID)) return null
  if (node.execution?.execution_id === executionID) return node
  for (const child of node.children || []) {
    const matchedNode = findExecutionTreeNodeByID(child, executionID)
    if (matchedNode) return matchedNode
  }
  return null
}

function handleExecutionTreeNodeClick(node) {
  currentExecution.value = node.execution
  // Move the refresh identity with the selected node before the route watcher
  // starts loading the same UUID. This prevents an in-flight parent refresh
  // from replacing the child detail during the handoff.
  openedExecutionID.value = node.execution.execution_id
  detailRequestToken += 1
  void router.replace({
    path: route.path,
    query: { ...route.query, execution_id: node.execution.execution_id }
  })
}

function executionDisplayName(execution) {
  return execution?.source_task_name || execution?.source_task_id || execution?.execution_id || '-'
}

async function copyExecutionID() {
  if (!currentExecution.value?.execution_id || !navigator.clipboard) return
  await navigator.clipboard.writeText(currentExecution.value.execution_id)
  ElMessage.success(t('monitor.execution.detail.uuid_copied'))
}

function formatTaskType(execution) {
  const taskType = execution?.task_type
  if (!taskType) return '-'
  const capabilityName = resolveTaskTypeDisplayName(
    taskProviders.value,
    execution?.module,
    taskType
  )
  if (capabilityName) return capabilityName
  const key = `monitor.execution.task_type_names.${taskType}`
  return te(key) ? t(key) : taskType
}

// 辅助函数
function getStatusType(status) {
  const typeMap = {
    pending: 'info',
    running: 'warning',
    success: 'success',
    failed: 'danger',
    timeout: 'danger',
    cancelled: 'info'
  }
  return typeMap[status] || 'info'
}

function isRunningStatus(status) {
  return status === 'pending' || status === 'running'
}

function getStatusText(status) {
  const textMap = {
    pending: t('monitor.execution.status.pending'),
    running: t('monitor.execution.status.running'),
    success: t('monitor.execution.status.success'),
    failed: t('monitor.execution.status.failed'),
    timeout: t('monitor.execution.status.timeout'),
    cancelled: t('monitor.execution.status.cancelled'),
  }
  return textMap[status] || status
}

function leaseStateText(state) {
  const key = `monitor.execution.detail.lease_states.${state || 'none'}`
  return te(key) ? t(key) : (state || '-')
}

function leaseStateTagType(state) {
  if (state === 'active') return 'success'
  if (state === 'expired' || state === 'missing') return 'danger'
  return 'info'
}

async function refreshOpenedExecution() {
  if (!shouldRefreshOpenedExecution.value || !hasValue(openedExecutionID.value) || executionDetailRefreshInFlight) {
    return
  }
  const executionID = openedExecutionID.value
  const requestToken = detailRequestToken
  executionDetailRefreshInFlight = true
  try {
    const data = await getExecutionTreeByExecutionID(executionID)
    if (!detailDialogVisible.value || openedExecutionID.value !== executionID || requestToken !== detailRequestToken) return
    openExecutionTree(data, executionID)
  } catch (error) {
    if (!detailDialogVisible.value || openedExecutionID.value !== executionID || requestToken !== detailRequestToken) return
    if (isExecutionReadBlocked(error)) clearBlockedExecutionDetail()
    console.error(error)
  } finally {
    executionDetailRefreshInFlight = false
  }
}

function isExecutionReadBlocked(error) {
  return [401, 403, 404].includes(error.response?.status) ||
    (error.response?.status === 503 && error.response?.data?.error_code === 'execution_owner_unavailable')
}

function clearBlockedExecutionDetail() {
  detailRequestToken += 1
  currentExecution.value = null
  executionTreeData.value = []
  openedExecutionID.value = ''
  detailLoading.value = false
  detailLoadFailed.value = true
  stopExecutionDetailAutoRefresh()
}

async function loadExecutionEventPage(executionID, params) {
  const requestToken = detailRequestToken
  try {
    return await getExecutionEvents(executionID, params)
  } catch (error) {
    if (detailDialogVisible.value && requestToken === detailRequestToken &&
        currentExecution.value?.execution_id === executionID && isExecutionReadBlocked(error)) {
      clearBlockedExecutionDetail()
    }
    throw error
  }
}

async function refreshRunningExecutionList() {
  if (!shouldRefreshExecutionList.value || loading.value || filterInput.pending || executionListRefreshInFlight) {
    return
  }
  executionListRefreshInFlight = true
  try {
    await loadExecutions({ silent: true })
  } finally {
    executionListRefreshInFlight = false
  }
}

function startExecutionListAutoRefresh() {
  stopExecutionListAutoRefresh()
  executionListRefreshTimer = window.setInterval(refreshRunningExecutionList, EXECUTION_LIST_REFRESH_INTERVAL_MS)
}

function stopExecutionListAutoRefresh() {
  if (executionListRefreshTimer) {
    window.clearInterval(executionListRefreshTimer)
    executionListRefreshTimer = null
  }
}

function startExecutionDetailAutoRefresh() {
  stopExecutionDetailAutoRefresh()
  executionDetailRefreshTimer = window.setInterval(refreshOpenedExecution, EXECUTION_DETAIL_REFRESH_INTERVAL_MS)
}

function stopExecutionDetailAutoRefresh() {
  if (executionDetailRefreshTimer) {
    window.clearInterval(executionDetailRefreshTimer)
    executionDetailRefreshTimer = null
  }
}

function handleVisibilityChange() {
  pageVisible.value = !document.hidden
  filterInput.visibilityChanged(pageVisible.value)
  if (!pageVisible.value) return
  if (hasRunningListExecution.value) void refreshRunningExecutionList()
  if (hasRunningOpenedExecution.value) void refreshOpenedExecution()
}

function getTriggerText(triggerType) {
  const textMap = {
    manual: t('monitor.execution.trigger.manual'),
    scheduled: t('monitor.execution.trigger.scheduled'),
    event: t('monitor.execution.trigger.event')
  }
  return textMap[triggerType] || triggerType || '-'
}

function hasValue(value) {
  return value !== null && value !== undefined && String(value).trim() !== ''
}

function firstQueryValue(value) {
  if (Array.isArray(value)) {
    return value[0] || ''
  }
  return value || ''
}

function buildOwnerTaskUrl(execution) {
  return buildTaskEditUrlFromProviders(taskProviders.value, execution)
}

async function openOwnerTask(execution) {
  await ensureTaskProviders()
  const url = buildOwnerTaskUrl(execution)
  if (!url) {
    ElMessage.warning(t('monitor.execution.detail.open_task_unavailable'))
    return
  }
  window.open(url, '_blank', 'noopener,noreferrer')
}

function formatDate(date) {
  if (!date) return '-'
  return new Date(date).toLocaleString('zh-CN')
}

function formatDuration(ms) {
  if (ms === null || ms === undefined) return '-'
  if (ms < 1000) return `${ms}ms`
  if (ms < 60000) return `${(ms / 1000).toFixed(2)}s`
  return `${(ms / 60000).toFixed(2)}min`
}

function continuousMetric(value) {
  return value === null || value === undefined ? '-' : value
}

function continuousHealthText(health) {
  if (!health) return '-'
  const key = `monitor.execution.detail.continuous.health_values.${health}`
  return te(key) ? t(key) : health
}

// 初始化
onMounted(async () => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
  pageVisible.value = !document.hidden
  const taskProvidersPromise = loadTaskProviders()
  const executionsPromise = restoreListRoute(route.query)
  const detailPromise = openExecutionByExecutionID(route.query.execution_id)
  await Promise.all([taskProvidersPromise, executionsPromise, detailPromise])
})

onBeforeUnmount(() => {
  filterInput.dispose()
  stopExecutionListAutoRefresh()
  stopExecutionDetailAutoRefresh()
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})

watch(
  () => route.query.execution_id,
  executionID => {
    if (hasValue(firstQueryValue(executionID))) {
      openExecutionByExecutionID(executionID)
      return
    }
    executionTreeData.value = []
    currentExecution.value = null
    openedExecutionID.value = ''
    detailLoading.value = false
    detailLoadFailed.value = false
    detailRequestToken += 1
    detailDialogVisible.value = false
  }
)

watch(
  () => route.query,
  query => {
    const fromList = pendingListRoutePath === route.fullPath
    pendingListRoutePath = ''
    if (!fromList) restoreListRoute(query)
  }
)

watch(shouldRefreshExecutionList, running => {
  if (running) {
    startExecutionListAutoRefresh()
  } else {
    stopExecutionListAutoRefresh()
  }
})

watch(shouldRefreshOpenedExecution, running => {
  if (running) {
    startExecutionDetailAutoRefresh()
  } else {
    stopExecutionDetailAutoRefresh()
  }
})

watch(detailDialogVisible, async visible => {
  if (visible) return
  detailRequestToken += 1
  detailLoading.value = false
  detailLoadFailed.value = false
  openedExecutionID.value = ''
  if (!hasValue(firstQueryValue(route.query.execution_id))) return
  await navigateMonitorRoute(router, {
    path: '/executions',
    query: { ...route.query, execution_id: undefined }
  }, { history: 'replace' })
})
</script>

<style scoped>
.execution-detail-heading h3 { margin: 0 0 12px; }
.execution-detail-heading {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  align-items: flex-start;
  margin-bottom: 16px;
}
.execution-detail-subtitle,
.execution-detail-identity {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  color: var(--addp-text-secondary);
  font-size: 13px;
}
.execution-detail-identity { justify-content: flex-end; }
.execution-detail-identity code { overflow-wrap: anywhere; }
.execution-list-error { margin: 12px 0; }
.execution-technical { margin-top: 20px; border-top: 1px solid var(--addp-border-color); padding-top: 12px; }
.execution-technical > summary { cursor: pointer; font-weight: 600; margin-bottom: 12px; }
.execution-process { margin-top: 20px; }

.execution-list {
  padding: 20px;
  background: var(--addp-bg-secondary);
}

.card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.card-header span {
  color: var(--addp-text-primary);
  font-weight: 500;
  font-size: 16px;
}

.filter-form {
  margin-bottom: 20px;
}

.pagination {
  margin-top: 20px;
  display: flex;
  justify-content: flex-end;
}

.detail-actions {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.detail-loading {
  min-height: 320px;
  background: var(--addp-bg-primary) !important;
}

.execution-detail-content {
  max-height: 82vh;
  overflow-y: auto;
  padding-right: 8px;
}

.execution-tree {
  margin-top: 20px;
}

.detail-section {
  margin-top: 20px;
}

.metadata-summary {
  margin-bottom: 12px;
}

.continuous-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.continuous-heading h4 {
  margin: 0;
}

.continuous-subheading {
  margin: 18px 0 0;
  color: var(--addp-text-primary);
  font-size: 14px;
  font-weight: 600;
}

.continuous-heading-tags {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}

.continuous-summary,
.continuous-alert,
.continuous-table {
  margin-top: 12px;
}

.continuous-summary :deep(.el-descriptions__label) {
  width: 150px;
}

.runtime-identity {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
  font-size: 12px;
  overflow-wrap: anywhere;
}

.metadata-json :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
  font-size: 12px;
}

.execution-tree :deep(.el-tree-node__content) {
  height: auto;
  min-height: 44px;
  align-items: flex-start;
}

.execution-tree-node {
  min-width: 0;
  width: 100%;
  padding: 6px 0;
}

.execution-tree-node-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.execution-tree-title {
  font-weight: 500;
  color: var(--addp-text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.execution-tree-node-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
  margin-top: 4px;
  font-size: 12px;
  color: var(--addp-text-secondary);
}

.execution-tree-node-meta span {
  max-width: 360px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>

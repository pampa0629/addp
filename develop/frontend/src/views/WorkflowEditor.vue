<template>
  <div class="workflow-editor-page">
    <StatusAnnouncer :label="t('develop.workflow.statusLabel')" :message="workflowAnnouncement" />
    <header class="editor-header">
      <div class="editor-identity">
        <el-tooltip :content="t('develop.workflow.toggleOperatorPanel')">
          <el-button
            circle
            text
            :aria-label="t('develop.workflow.toggleOperatorPanel')"
            :disabled="editorBusy"
            @click="leftPanelCollapsed = !leftPanelCollapsed"
          >
            <el-icon><Grid /></el-icon>
          </el-button>
        </el-tooltip>
        <div class="title-block">
          <div class="title-row">
            <h2>{{ currentTaskName || t('develop.workflow.untitled') }}</h2>
            <el-tag size="small" :type="isDirty ? 'warning' : 'success'" effect="plain">
              {{ isDirty ? t('develop.workflow.unsaved') : t('develop.workflow.saved') }}
            </el-tag>
          </div>
          <div class="engine-row">
            <span class="engine-label">{{ t('develop.workflow.workflowEngine') }}</span>
            <el-select
              ref="engineSelectRef"
              :model-value="workflowEngineId"
              :placeholder="t('develop.workflow.selectEngine')"
              :disabled="switchingEngine || editorBusy"
              class="engine-select"
              @change="requestEngineChange"
              @visible-change="handleWorkflowEngineDropdownVisible"
            >
              <el-option
                v-if="workflowEngineUnavailable"
                :label="t('develop.workflow.engineUnavailableOption', { id: workflowEngineId })"
                :value="workflowEngineId"
                disabled
              />
              <el-option
                v-for="engine in workflowEngines"
                :key="engine.id"
                :label="formatEngineOptionLabel(engine)"
                :value="engine.id"
                :disabled="!isEngineSelectable(engine)"
              >
                <div class="engine-option">
                  <span>{{ engine.name }}</span>
                  <el-tag size="small" type="info">{{ getEngineTag(engine) }}</el-tag>
                  <el-tag size="small" :type="isEngineSelectable(engine) ? 'success' : 'danger'">
                    {{ engineStatusLabel(engine) }}
                  </el-tag>
                </div>
              </el-option>
            </el-select>
            <el-tooltip
              v-if="workflowEngineUnavailable"
              :content="t('develop.workflow.engineUnavailableHint')"
              placement="bottom"
            >
              <el-tag class="engine-status-tag" size="small" type="danger" effect="plain">
                {{ t('develop.workflow.engineUnavailable') }}
              </el-tag>
            </el-tooltip>

            <el-button
              v-if="unavailableStorageBindings.length"
              class="storage-binding-status"
              type="danger"
              plain
              size="small"
              :disabled="editorBusy"
              @click="openStorageBindingDialog()"
            >
              <el-icon><WarningFilled /></el-icon>
              {{ t('develop.workflow.storageBindingsUnavailable', { count: unavailableStorageBindings.length }) }}
            </el-button>
            <el-button
              v-else-if="currentTaskId && storageBindingsLoadError"
              class="storage-binding-status"
              type="warning"
              plain
              size="small"
              :disabled="editorBusy"
              @click="loadStorageEngineBindings(currentTaskId)"
            >
              <el-icon><WarningFilled /></el-icon>
              {{ t('develop.workflow.storageBindingsCheckFailed') }}
            </el-button>
            <el-tag
              v-else-if="currentTaskId && storageBindingsLoading"
              class="storage-binding-status"
              size="small"
              type="info"
              effect="plain"
            >
              {{ t('develop.workflow.storageBindingsChecking') }}
            </el-tag>

            <template v-if="needsSparkRuntime()">
              <span class="engine-label">{{ t('develop.workflow.sparkRuntime') }}</span>
              <el-select
                v-model="sparkRuntimeId"
                :placeholder="t('develop.workflow.selectSparkCluster')"
                :disabled="editorBusy || !sparkRuntimes.some(isEngineSelectable)"
                class="engine-select"
                @visible-change="handleSparkRuntimeDropdownVisible"
              >
                <el-option
                  v-for="runtime in sparkRuntimes"
                  :key="runtime.id"
                  :label="formatRuntimeLabel(runtime)"
                  :value="runtime.id"
                  :disabled="!isEngineSelectable(runtime)"
                />
              </el-select>
            </template>
          </div>
          <div class="workflow-output-status" :class="`is-${workflowOutputStatus.state}`">
            <el-icon>
              <CircleCheckFilled v-if="workflowOutputStatus.state === 'persisted'" />
              <WarningFilled v-else-if="workflowOutputStatus.state === 'incomplete'" />
              <Setting v-else />
            </el-icon>
            <span class="workflow-output-label">{{ t('develop.workflow.outputStatusLabel') }}</span>
            <strong>{{ workflowOutputStatus.label }}</strong>
            <span
              v-for="target in workflowOutputStatus.targets"
              :key="target.key"
              class="workflow-output-target"
              :title="target.fullLabel"
            >
              {{ target.fullLabel }}
            </span>
          </div>
        </div>
      </div>

      <div v-if="hasValidationStatus" class="header-validation">
        <el-popover
          v-if="validationIssues.length"
          v-model:visible="validationPopoverVisible"
          placement="bottom"
          :width="420"
          trigger="click"
          popper-class="validation-popover"
        >
          <template #reference>
            <button
              type="button"
              class="validation-summary validation-trigger"
              :class="validationStatusClass"
              :aria-label="t('develop.workflow.viewIssues')"
            >
              <el-icon v-if="validating" class="is-loading"><Loading /></el-icon>
              <el-icon v-else-if="validationErrors.length"><CircleCloseFilled /></el-icon>
              <el-icon v-else><WarningFilled /></el-icon>
              <span class="validation-summary-text">{{ validationSummary }}</span>
              <span class="validation-preview">{{ validationIssues[0].message }}</span>
            </button>
          </template>
          <div class="validation-list">
            <div
              v-for="group in validationIssueGroups"
              :key="group.key"
              class="validation-group"
              role="group"
              :aria-label="group.label"
            >
              <div class="validation-group-title" :title="group.label">{{ group.label }}</div>
              <button
                v-for="issue in group.issues"
                :key="`${issue.severity}:${issue.code}:${issue.path}`"
                type="button"
                class="validation-item"
                :aria-label="issue.message"
                @click="focusValidationIssue(issue)"
              >
                <el-icon v-if="issue.severity === 'error'" class="validation-item-icon is-error">
                  <CircleCloseFilled />
                </el-icon>
                <el-icon v-else class="validation-item-icon is-warning"><WarningFilled /></el-icon>
                <span class="validation-item-content">
                  <span v-if="issue.paramLabel" class="validation-item-param">{{ issue.paramLabel }}</span>
                  <span class="validation-item-message">{{ issue.message }}</span>
                </span>
              </button>
            </div>
          </div>
        </el-popover>

        <div v-else class="validation-summary" :class="validationStatusClass">
          <el-icon v-if="validating" class="is-loading"><Loading /></el-icon>
          <el-icon v-else-if="validationRequestError"><WarningFilled /></el-icon>
          <el-icon v-else><CircleCheckFilled /></el-icon>
          <span>{{ validationSummary }}</span>
        </div>
      </div>

      <div class="primary-actions">
        <EditorVersions v-if="currentTask?.id && currentTask.id === currentTaskId && !editorBusy && authStore.hasPermission('develop.task.read')"
          :key="currentTask.id" :task="currentTask" :dirty="isDirty" />
        <el-button v-if="canSaveTask" type="primary" :disabled="!canSave || editorBusy" :loading="saving" @click="handleSave">
          <el-icon><DocumentAdd /></el-icon>
          {{ t('develop.workflow.save') }}
        </el-button>
        <el-button v-if="authStore.hasPermission('develop.task.execute')" ref="executeTriggerButtonRef" type="success" :disabled="!canExecute" :loading="executionButtonLoading" @click="handleExecute">
          <el-icon><VideoPlay /></el-icon>
          {{ t('develop.workflow.execute') }}
        </el-button>
        <el-dropdown trigger="click" @command="handleMoreCommand">
          <el-button ref="moreActionsButtonRef" :disabled="editorBusy" :loading="importing">
            {{ t('develop.workflow.more') }}
            <el-icon class="el-icon--right"><MoreFilled /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item v-if="authStore.hasPermission('develop.task.create')" command="saveAs" :disabled="!canSave || editorBusy">
                <el-icon><CopyDocument /></el-icon>{{ t('develop.workflow.saveAs') }}
              </el-dropdown-item>
              <el-dropdown-item command="viewJson" :disabled="!hasValidWorkflow">
                <el-icon><Document /></el-icon>{{ t('develop.workflow.viewJson') }}
              </el-dropdown-item>
              <el-dropdown-item command="import">
                <el-icon><Upload /></el-icon>{{ t('develop.workflow.import') }}
              </el-dropdown-item>
              <el-dropdown-item command="export" :disabled="!hasValidWorkflow">
                <el-icon><Download /></el-icon>{{ t('develop.workflow.export') }}
              </el-dropdown-item>
              <el-dropdown-item divided command="clear" :disabled="!hasValidWorkflow">
                <el-icon><Delete /></el-icon>{{ t('develop.workflow.clear') }}
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </header>

    <main class="editor-content" :inert="editorBusy" :aria-busy="editorBusy">
      <aside v-if="!leftPanelCollapsed" class="left-panel">
        <div class="panel-header">
          <span class="panel-title">{{ t('develop.workflow.operatorPanel') }}</span>
          <el-button
            circle
            text
            size="small"
            :aria-label="t('develop.workflow.collapseOperatorPanel')"
            @click="leftPanelCollapsed = true"
          >
            <el-icon><ArrowLeft /></el-icon>
          </el-button>
        </div>
        <div class="panel-body operator-panel-body">
          <template v-if="!workflowEngineUnavailable">
            <el-button v-for="operator in templates" :key="operator" type="primary" plain
              class="segmentation-template" :disabled="editorBusy" @click="addSegmentationTemplate(operator)">
              {{ t(`develop.semantic.add.${operator}`) }}
            </el-button>
          </template>
          <OperatorPalette
            :workflow-engine-id="workflowEngineId"
            :operators="operators"
            :loading="operatorsLoading"
            :load-error="operatorLoadError"
            @operator-click="handleOperatorClick"
          />
        </div>
      </aside>

      <section class="canvas-panel">
        <WorkflowDAGCanvas
          ref="canvasRef"
          :initial-workflow="workflowData"
          :semantic-catalog="catalog"
          :initial-layout="editorLayout"
          :viewport-storage-key="viewportStorageKey"
          :operators="operators"
          :resource-engines-by-id="resourceEnginesById"
          :validation-issues="validationIssues"
          @update:workflow="handleWorkflowUpdate"
          @update:layout="handleLayoutUpdate"
          @node-click="handleNodeClick"
          @node-select="handleNodeSelect"
        />

      </section>

      <aside v-if="selectedNode && !rightPanelCollapsed" class="right-panel">
        <div class="panel-header">
          <div class="panel-title-group">
            <span class="panel-title">{{ selectedNode.displayName || selectedNode.operator }}</span>
            <span
              v-if="hasDistinctText(selectedNode.operator, selectedNode.displayName)"
              class="panel-subtitle"
            >
              {{ selectedNode.operator }}
            </span>
          </div>
          <el-button
            circle
            text
            size="small"
            :aria-label="t('develop.workflow.collapseParamsPanel')"
            @click="rightPanelCollapsed = true"
          >
            <el-icon><ArrowRight /></el-icon>
          </el-button>
        </div>
        <div class="panel-body params-panel-body">
          <OperatorParamsPanel
            ref="paramsPanelRef"
            :semantic-catalog="segmentationOperators.includes(selectedNode.operator) ? catalog : null"
            @refresh-profiles="refreshProfiles"
            :node-id="selectedNode.id"
            :operator="selectedNode.operator"
            :public-parameters="selectedNode.publicParameters"
            :initial-params="selectedNode.params"
            :validation-issues="selectedNodeValidationIssues"
            :input-connections="selectedNode.inputConnections"
            :input-connection-options="selectedNode.inputConnectionOptions"
            :resource-input-operator="selectedNode.operator === 'raster_mosaic' ? rasterLoadOperator : null"
            :resource-engines-by-id="resourceEnginesById"
            @update="handleParamsUpdate"
            @update-connection="handleInputConnectionUpdate"
            @add-resource-inputs="handleResourceInputsAdd"
          />
        </div>
      </aside>

      <el-tooltip v-if="selectedNode && rightPanelCollapsed" :content="t('develop.workflow.openParamsPanel')">
        <el-button
          class="open-inspector"
          circle
          :aria-label="t('develop.workflow.openParamsPanel')"
          @click="canvasRef?.openNodeParams(selectedNode.id)"
        >
          <el-icon><Setting /></el-icon>
        </el-button>
      </el-tooltip>
    </main>

    <el-dialog
      v-model="engineSwitchDialogVisible"
      class="addp-dialog"
      :title="t('develop.workflow.engineSwitchTitle')"
      width="min(520px, calc(100vw - 24px))"
      :close-on-click-modal="false"
      :close-on-press-escape="!switchingEngine && !saving"
      :show-close="!switchingEngine && !saving"
      @opened="focusEngineSwitchCancel"
      @closed="handleEngineSwitchDialogClosed"
    >
      <el-alert
        :title="t('develop.workflow.engineSwitchMessage', { name: pendingWorkflowEngine?.name || '-' })"
        type="warning"
        :closable="false"
        show-icon
      />
      <template #footer>
        <el-button ref="engineSwitchCancelRef" :disabled="switchingEngine || saving" @click="cancelEngineSwitch">
          {{ t('develop.workflow.cancel') }}
        </el-button>
        <el-button type="danger" plain :loading="switchingEngine" :disabled="saving" @click="clearAndSwitchEngine">
          {{ t('develop.workflow.clearAndSwitch') }}
        </el-button>
        <el-button type="primary" :loading="saving" :disabled="switchingEngine" @click="saveAndSwitchEngine">
          {{ t('develop.workflow.saveAndClear') }}
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="storageBindingDialogVisible"
      class="addp-dialog"
      :title="t('develop.workflow.rebindStorageEngineTitle')"
      width="min(620px, calc(100vw - 24px))"
      :close-on-click-modal="!rebindingStorageEngine"
      :close-on-press-escape="!rebindingStorageEngine"
      :show-close="!rebindingStorageEngine"
      @opened="focusStorageBindingTarget"
    >
      <div class="dialog-body-stack">
        <el-alert
          :title="t('develop.workflow.rebindStorageEngineMessage')"
          type="warning"
          :closable="false"
          show-icon
        />
        <el-form class="workflow-dialog-form" label-position="top" :disabled="rebindingStorageEngine">
          <el-form-item :label="t('develop.workflow.sourceStorageEngine')">
            <el-select
              v-if="unavailableStorageBindings.length > 1"
              v-model="rebindSourceEngineId"
              class="storage-engine-select"
              @change="rebindTargetEngineId = null"
            >
              <el-option
                v-for="binding in unavailableStorageBindings"
                :key="binding.engine_id"
                :label="formatStorageBindingLabel(binding)"
                :value="binding.engine_id"
              />
            </el-select>
            <span v-else class="binding-source-value">
              {{ selectedStorageBinding ? formatStorageBindingLabel(selectedStorageBinding) : '-' }}
            </span>
          </el-form-item>
          <el-form-item :label="t('develop.workflow.resourceTypes')">
            <div class="binding-resource-types">
              <el-tag
                v-for="resourceType in selectedStorageBinding?.resource_types || []"
                :key="resourceType"
                size="small"
                type="info"
                effect="plain"
              >
                {{ resourceType }}
              </el-tag>
            </div>
          </el-form-item>
          <el-form-item :label="t('develop.workflow.targetStorageEngine')" required>
            <el-select
              ref="rebindTargetSelectRef"
              v-model="rebindTargetEngineId"
              class="storage-engine-select"
              :placeholder="t('develop.workflow.selectTargetStorageEngine')"
              :disabled="selectableCompatibleStorageEngines.length === 0"
            >
              <el-option
                v-for="engine in compatibleStorageEngines"
                :key="engine.id"
                :label="formatStorageEngineLabel(engine)"
                :value="engine.id"
                :disabled="!isEngineSelectable(engine)"
              />
            </el-select>
          </el-form-item>
        </el-form>
        <el-alert
          v-if="selectedStorageBinding && selectableCompatibleStorageEngines.length === 0"
          :title="t('develop.workflow.noCompatibleStorageEngine')"
          type="error"
          :closable="false"
          show-icon
        />
      </div>
      <template #footer>
        <el-button :disabled="rebindingStorageEngine" @click="storageBindingDialogVisible = false">
          {{ t('develop.workflow.cancel') }}
        </el-button>
        <el-button
          type="primary"
          :loading="rebindingStorageEngine"
          :disabled="!rebindTargetEngineId || selectableCompatibleStorageEngines.length === 0"
          @click="confirmStorageEngineRebind"
        >
          {{ t('develop.workflow.confirmRebindStorageEngine') }}
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="saveDialogVisible"
      class="addp-dialog"
      :title="saveDialogTitle"
      width="min(500px, calc(100vw - 24px))"
      :close-on-click-modal="!saving"
      :close-on-press-escape="!saving"
      :show-close="!saving"
      @opened="focusSaveName"
      @closed="handleSaveDialogClosed"
    >
      <el-form class="workflow-dialog-form" :model="saveForm" label-position="top" :disabled="saving">
        <el-form-item :label="t('develop.workflow.workflowName')" required>
          <el-input ref="saveNameInputRef" v-model="saveForm.name" :placeholder="t('develop.workflow.workflowNamePlaceholder')" />
        </el-form-item>
        <el-form-item :label="t('develop.workflow.displayName')">
          <el-input v-model="saveForm.display_name" :placeholder="t('develop.workflow.optional')" />
        </el-form-item>
        <el-form-item v-if="isLongRecognitionWorkflow" :label="t('develop.semantic.taskTimeout')">
          <el-input-number v-model="saveForm.timeout" :min="1" :max="3600" :precision="0" />
          <small>{{ t('develop.semantic.timeoutHint') }}</small>
        </el-form-item>
        <el-form-item :label="t('develop.workflow.description')">
          <el-input
            v-model="saveForm.description"
            type="textarea"
            :rows="3"
            :placeholder="t('develop.workflow.descriptionPlaceholder')"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="cancelSaveDialog">{{ t('develop.workflow.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" :disabled="saving" @click="confirmSave">
          {{ t('develop.workflow.save') }}
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="executeDialogVisible"
      class="addp-dialog"
      :title="t('develop.workflow.executeDialogTitle')"
      width="min(760px, calc(100vw - 24px))"
      :close-on-click-modal="!executing"
      :close-on-press-escape="!executing"
      :show-close="!executing"
      @opened="focusExecutionParameters"
      @closed="restoreExecuteTriggerFocus"
    >
      <div class="execution-summary">
        <span>{{ t('develop.workflow.operatorCount') }}</span>
        <strong>{{ workflowData?.tasks?.length || 0 }}</strong>
      </div>
      <div v-loading="executionContractLoading">
        <ExecutionParameterForm
          v-if="executionContract"
          ref="executionParameterFormRef"
          v-model="executionParameters"
          :contract="executionContract"
          :disabled="executing"
        />
      </div>
      <template #footer>
        <el-button ref="executeCancelButtonRef" :disabled="executing" @click="executeDialogVisible = false">
          {{ t('develop.workflow.cancel') }}
        </el-button>
        <el-button
          type="primary"
          :loading="executing"
          :disabled="executing || executionContractLoading || !executionContract"
          @click="confirmExecute"
        >
          {{ t('develop.workflow.execute') }}
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="jsonDialogVisible"
      class="addp-dialog"
      :title="t('develop.workflow.jsonDialogTitle')"
      width="min(840px, calc(100vw - 24px))"
      @opened="focusJsonClose"
      @closed="restoreMoreActionsFocus"
    >
      <div class="json-viewer"><pre>{{ workflowJSON }}</pre></div>
      <template #footer>
        <el-button ref="jsonCloseButtonRef" @click="jsonDialogVisible = false">{{ t('develop.workflow.close') }}</el-button>
        <el-button type="primary" @click="copyJSON">{{ t('develop.workflow.copyToClipboard') }}</el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="resourceConfirmationVisible"
      class="addp-dialog"
      :title="t('develop.workflow.confirmInputResources')"
      width="min(760px, calc(100vw - 24px))"
      :close-on-click-modal="!generating"
      :close-on-press-escape="!generating"
      :show-close="!generating"
    >
      <p class="resource-confirmation-hint">{{ t('develop.workflow.confirmInputResourcesHint') }}</p>
      <div class="resource-candidate-list">
        <section
          v-for="group in resourceCandidateGroups"
          :key="group.role"
          class="resource-candidate-group"
        >
          <h3 class="resource-candidate-role">{{ group.role }}</h3>
          <el-radio-group
            v-model="selectedResourceCandidatesByRole[group.role]"
            class="resource-candidate-options"
          >
            <el-radio
              v-for="candidate in group.candidates"
              :key="resourceCandidateKey(candidate)"
              :value="resourceCandidateKey(candidate)"
              :disabled="generating"
              class="resource-candidate"
            >
              <span class="resource-candidate-content">
                <span class="resource-candidate-heading">
                  <span class="resource-candidate-name">{{ resourceCandidateName(candidate) }}</span>
                  <el-tag v-if="candidate.recommended" size="small" type="success" effect="plain">
                    {{ t('develop.workflow.recommendedResource') }}
                  </el-tag>
                </span>
                <span class="resource-candidate-path">{{ candidate.locator }}</span>
                <span v-if="resourceCandidateFacts(candidate)" class="resource-candidate-facts">
                  {{ resourceCandidateFacts(candidate) }}
                </span>
                <span
                  v-if="candidate.recommended && candidate.recommendation_reason"
                  class="resource-candidate-reason"
                >
                  {{ t('develop.workflow.resourceRecommendationReason', { reason: candidate.recommendation_reason }) }}
                </span>
              </span>
            </el-radio>
          </el-radio-group>
        </section>
      </div>
      <template #footer>
        <el-button :disabled="generating" @click="resourceConfirmationVisible = false">
          {{ t('develop.workflow.cancel') }}
        </el-button>
        <el-button
          type="primary"
          :loading="generating"
          :disabled="generating || !resourceSelectionComplete"
          @click="confirmResourceCandidates"
        >
          {{ t('develop.workflow.confirmAndGenerate') }}
        </el-button>
      </template>
    </el-dialog>

    <input ref="fileInputRef" type="file" accept=".json" class="hidden-file-input" @change="handleFileChange" />

    <div class="ai-fab-wrapper">
      <transition name="ai-slide">
        <div v-if="aiDialogOpen" class="ai-inline-panel">
          <div class="ai-panel-header">
            <span class="ai-panel-title">{{ t('develop.workflow.aiTitle') }}</span>
            <el-button
              circle
              text
              size="small"
              :aria-label="t('develop.workflow.close')"
              :disabled="editorBusy"
              @click="aiDialogOpen = false"
            >
              <el-icon><Close /></el-icon>
            </el-button>
          </div>
          <el-input
            ref="aiInputRef"
            v-model="aiQuery"
            type="textarea"
            :rows="4"
            :placeholder="t('develop.workflow.aiPlaceholder')"
            :disabled="editorBusy"
            class="ai-panel-input"
          />
          <div class="ai-panel-footer">
            <el-button type="primary" :loading="generating" :disabled="editorBusy" size="small" @click="generateWorkflow">
              {{ t('develop.workflow.generateWorkflow') }}
            </el-button>
          </div>
        </div>
      </transition>
      <el-tooltip :content="t('develop.workflow.aiTitle')">
        <el-button
          class="ai-fab"
          circle
          type="primary"
          :aria-label="t('develop.workflow.aiTitle')"
          :disabled="editorBusy"
          @click="toggleAiPanel"
        >
          <el-icon><MagicStick /></el-icon>
        </el-button>
      </el-tooltip>
    </div>
  </div>
</template>

<script setup>
import EditorVersions from '@/components/EditorVersions.vue'
import { confirmDraftReload } from '@/utils/taskDraftConflict'
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useUnsavedChangesGuard } from '@common-ui'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ArrowLeft,
  ArrowRight,
  CircleCheckFilled,
  CircleCloseFilled,
  Close,
  CopyDocument,
  Delete,
  Document,
  DocumentAdd,
  Download,
  Grid,
  Loading,
  MagicStick,
  MoreFilled,
  Setting,
  Upload,
  VideoPlay,
  WarningFilled
} from '@element-plus/icons-vue'
import { segmentationOperators, segmentationTemplate, useSemanticWorkflow } from '@/components/workflow/useSemanticWorkflow'
import OperatorPalette from '@/components/workflow/OperatorPalette.vue'
import WorkflowDAGCanvas from '@/components/workflow/WorkflowDAGCanvas.vue'
import OperatorParamsPanel from '@/components/workflow/OperatorParamsPanel.vue'
import {
  getDevTask,
  requireDevTaskExecutionContract,
  getWorkflowStorageEngineBindings,
  rebindWorkflowStorageEngine
} from '@/api/devTask'
import { listOperatorsByWorkflowEngine, validateWorkflowDefinition } from '@/api/operator'
import { generateWorkflowFromNL } from '@/api/copilot'
import { getWorkflowEngines, getSparkRuntimes } from '@/api/engines'
import { executeWorkflowTask, saveWorkflowTask, updateWorkflowTask } from '@/api/workflow'
import {
  buildWorkflowExportPayload,
  isSparkWorkflowEngine,
  isStandardWorkflowDefinition
} from '@/utils/workflowDevTaskPayload'
import { findInvalidOperatorMetadata } from '@/utils/operatorMetadataContract'
import {
  resolveWorkflowGenerationResult
} from '@/utils/workflowGenerationResult.mjs'
import {
  confirmedResources,
  defaultResourceCandidatesByRole,
  groupResourceCandidates,
  hasSelectedResourceForEveryRole,
  engineSelectionState,
  isEngineSelectable,
  resourceCandidateKey
} from '@addp/common-frontend'
import { getResourceBinding } from '@/utils/workflowResourceBindings'
import { workflowExternalParameterSummaries } from '@/utils/workflowParameterPresentation'
import { hasDistinctText } from '@/utils/displayText'
import { groupValidationIssues, validationIssueParamName } from '@/utils/workflowValidationIssues'
import {
  buildDevelopTaskEditorLocation,
  developTaskIDFromRoute
} from '@/utils/developTaskRoute'
import { navigateDevelopTaskEditor } from '@/utils/developNavigation'
import { useAuthStore } from '../store/auth'
import {
  ExecutionParameterForm,
  focusElement,
  listResourceTreeEngines,
  openMonitorExecution,
  StatusAnnouncer,
  tenantUserBrowserPreferenceKey,
  useConsolePageDescriptor
} from '@addp/common-frontend'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const authStore = useAuthStore()
const canSaveTask = computed(() => authStore.hasPermission(currentTaskId.value ? 'develop.task.update' : 'develop.task.create'))

const workflowEngines = ref([])
const workflowEngineId = ref(null)
const selectedEngine = ref(null)
const sparkRuntimes = ref([])
const sparkRuntimeId = ref(null)
const operators = ref([])
const rasterLoadOperator = computed(() => operators.value.find(operator => operator.name === 'raster_load') || null)
const operatorsLoading = ref(false)
const operatorLoadError = ref('')
const resourceEngines = ref([])
const resourceEnginesById = computed(() => Object.fromEntries(
  resourceEngines.value.map(engine => [String(engine.id), engine])
))

const canvasRef = ref(null)
const paramsPanelRef = ref(null)
const fileInputRef = ref(null)
const engineSelectRef = ref(null)
const moreActionsButtonRef = ref(null)
const rebindTargetSelectRef = ref(null)
const engineSwitchCancelRef = ref(null)
const saveNameInputRef = ref(null)
const jsonCloseButtonRef = ref(null)
const executeTriggerButtonRef = ref(null)
const executionParameterFormRef = ref(null)
const executeCancelButtonRef = ref(null)
const workflowData = ref({ tasks: [] })
const editorLayout = ref({})
const selectedNode = ref(null)
const currentTaskId = ref(null)
const viewportStorageKey = computed(() => currentTaskId.value
  ? tenantUserBrowserPreferenceKey(authStore.authContext, 'develop:workflow-viewport', currentTaskId.value) : '')
const currentTaskName = ref('')
useConsolePageDescriptor(router, 'develop', {
  title: computed(() => t('develop.workflow.title')),
  subject: currentTaskName,
  ready: computed(() => Boolean(currentTaskId.value && currentTaskName.value))
})
const currentTask = ref(null)
const savedStateSignature = ref('')

const leftPanelCollapsed = ref(false)
const rightPanelCollapsed = ref(false)
const saveDialogVisible = ref(false)
const saveAsMode = ref(false)
const pendingAction = ref(null)
const saving = ref(false)
const saveForm = reactive({ name: '', display_name: '', description: '', timeout: 300 })
const isLongRecognitionWorkflow = computed(() => catalog.value &&
  workflowData.value.tasks.some(task => ['oriented_object_detect', 'prompt_segment'].includes(task.operator)))
const engineSwitchDialogVisible = ref(false)
const pendingWorkflowEngineId = ref(null)
const switchingEngine = ref(false)
const storageBindings = ref([])
const storageCandidateEngines = ref([])
const storageBindingsLoading = ref(false)
const storageBindingsLoadError = ref('')
const storageBindingDialogVisible = ref(false)
const rebindSourceEngineId = ref(null)
const rebindTargetEngineId = ref(null)
const rebindingStorageEngine = ref(false)
let storageBindingRevision = 0

const executeDialogVisible = ref(false)
const executionContract = ref(null)
const executionContractLoading = ref(false)
const executionParameters = ref({})
const preparingExecution = ref(false)
const executing = ref(false)
const jsonDialogVisible = ref(false)
const workflowJSON = ref('')
const importing = ref(false)

const validating = ref(false)
const validationResult = ref(null)
const validationRequestError = ref('')
const validationPopoverVisible = ref(false)
let validationRevision = 0

const aiDialogOpen = ref(false)
const aiQuery = ref('')
const generating = ref(false)
const aiInputRef = ref(null)
const resourceConfirmationVisible = ref(false)
const resourceCandidates = ref([])
const selectedResourceCandidatesByRole = ref({})
const resourceCandidateGroups = computed(() => groupResourceCandidates(resourceCandidates.value))
const resourceSelectionComplete = computed(() => hasSelectedResourceForEveryRole(
  resourceCandidates.value,
  selectedResourceCandidatesByRole.value
))

const hasValidWorkflow = computed(() => isStandardWorkflowDefinition(workflowData.value))
const isDirty = computed(() => editorStateSignature() !== savedStateSignature.value)
const workflowEngineUnavailable = computed(() => Boolean(
  workflowEngineId.value && !isEngineSelectable(selectedEngine.value)
))
const pendingWorkflowEngine = computed(() => (
  workflowEngines.value.find(engine => engine.id === pendingWorkflowEngineId.value && isEngineSelectable(engine)) || null
))
const unavailableStorageBindings = computed(() => (
  storageBindings.value.filter(binding => !binding.available)
))
const selectedStorageBinding = computed(() => (
  unavailableStorageBindings.value.find(binding => binding.engine_id === rebindSourceEngineId.value) || null
))
const compatibleStorageEngines = computed(() => {
  const compatibleIds = new Set(selectedStorageBinding.value?.compatible_engine_ids || [])
  return storageCandidateEngines.value.filter(engine => compatibleIds.has(engine.id))
})
const selectableCompatibleStorageEngines = computed(() => (
  compatibleStorageEngines.value.filter(isEngineSelectable)
))
const storageBindingsExecutable = computed(() => Boolean(
  !currentTaskId.value || (
    !storageBindingsLoading.value &&
    !storageBindingsLoadError.value &&
    unavailableStorageBindings.value.length === 0
  )
))
const validationErrors = computed(() => validationResult.value?.errors || [])
const validationWarnings = computed(() => validationResult.value?.warnings || [])
const hasValidationStatus = computed(() => Boolean(
  validating.value || validationResult.value || validationRequestError.value
))
const validationIssues = computed(() => [
  ...mapValidationIssues(validationErrors.value, 'error'),
  ...mapValidationIssues(validationWarnings.value, 'warning')
])
const validationIssueGroups = computed(() => groupValidationIssues(validationIssues.value))
const selectedNodeValidationIssues = computed(() => {
  const nodeId = selectedNode.value?.id
  return nodeId ? validationIssues.value.filter(issue => issue.nodeId === nodeId) : []
})
const validationStatusClass = computed(() => {
  if (validationErrors.value.length) return 'is-error'
  if (validationWarnings.value.length) return 'is-warning'
  return validationRequestError.value ? 'is-warning' : 'is-valid'
})
const workflowOutputStatus = computed(() => {
  const tasks = Array.isArray(workflowData.value?.tasks) ? workflowData.value.tasks : []
  const writeTasks = tasks
    .map(task => ({
      task,
      operator: operators.value.find(item => item.name === task.operator || item.id === task.operator)
    }))
    .filter(({ task, operator }) => task.operator === 'save' || operator?.effects?.includes('write'))

  if (writeTasks.length === 0) {
    return {
      state: 'transient',
      label: t('develop.workflow.outputNotPersisted'),
      targets: []
    }
  }

  const targets = writeTasks.map(({ task, operator }) => {
    const resource = workflowExternalParameterSummaries(
      operator?.public_parameters || operator?.publicParameters || [],
      task.params || {},
      resourceEnginesById.value,
      { emptyLabel: t('develop.workflow.notConfigured'), t }
    ).find(summary => summary.kind === 'resource' && summary.key === 'target_resource')
    return {
      key: task.id,
      configured: Boolean(resource?.configured),
      fullLabel: resource?.configured
        ? resource.fullLabel || resource.value
        : t('develop.workflow.outputTargetNotConfigured')
    }
  })
  const configuredCount = targets.filter(target => target.configured).length
  return {
    state: configuredCount === targets.length ? 'persisted' : 'incomplete',
    label: configuredCount === targets.length
      ? t('develop.workflow.outputPersisted')
      : t('develop.workflow.outputPersistenceIncomplete'),
    targets
  }
})
const validationSummary = computed(() => {
  if (validating.value) return t('develop.workflow.validating')
  if (validationErrors.value.length) {
    return t('develop.workflow.validationFailed', { count: validationErrors.value.length })
  }
  if (validationWarnings.value.length) {
    return t('develop.workflow.validationWarnings', { count: validationWarnings.value.length })
  }
  if (validationRequestError.value) return t('develop.workflow.validationUnavailable')
  return t('develop.workflow.validationPassed')
})
const workflowAnnouncement = computed(() => {
  if (validating.value) return validationSummary.value
  if (saving.value) return t('develop.workflow.savingStatus')
  if (executing.value) return t('develop.workflow.submittingExecution')
  if (preparingExecution.value) return t('develop.workflow.preparingExecution')
  return hasValidationStatus.value ? validationSummary.value : ''
})
const editorBusy = computed(() => (
  saving.value ||
  preparingExecution.value ||
  switchingEngine.value ||
  rebindingStorageEngine.value ||
  generating.value ||
  importing.value
))
const executionButtonLoading = computed(() => preparingExecution.value || executing.value)
const canSave = computed(() => Boolean(workflowEngineId.value && hasValidWorkflow.value))
const canExecute = computed(() => Boolean(
  canSave.value &&
  selectedEngine.value &&
  storageBindingsExecutable.value &&
  (!needsSparkRuntime() || sparkRuntimeId.value) &&
  !saving.value &&
  !preparingExecution.value &&
  !executing.value &&
  !validating.value &&
  validationErrors.value.length === 0 &&
  !validationRequestError.value
))
const saveDialogTitle = computed(() => saveAsMode.value
  ? t('develop.workflow.saveAsDialogTitle')
  : t('develop.workflow.saveDialogTitle'))

const { templates, catalog, refresh: refreshProfiles, semanticIssues } =
  useSemanticWorkflow(selectedEngine, operators, workflowData, resetValidationState)

function addSegmentationTemplate(operator) {
  if (!templates.value.includes(operator) || workflowEngineUnavailable.value || editorBusy.value) return
  editorLayout.value = {}
  selectedNode.value = null
  handleWorkflowUpdate(segmentationTemplate(operator))
}

function handleWorkflowUpdate(workflow) {
  workflowData.value = workflow
  if (workflow.tasks.length === 0) editorLayout.value = {}
  resetValidationState()
}

function handleLayoutUpdate(layout) {
  if (workflowData.value.tasks.length === 0) return
  editorLayout.value = layout
}

function handleNodeClick(node) {
  selectedNode.value = node
  if (node) rightPanelCollapsed.value = false
}

function handleNodeSelect(node) {
  selectedNode.value = node
  if (node) rightPanelCollapsed.value = true
}

function handleParamsUpdate(data) {
  canvasRef.value?.updateNodeParams(data.nodeId, data.params, selectedNode.value?.publicParameters)
}

function handleInputConnectionUpdate(connection) {
  canvasRef.value?.updateInputConnection(connection)
}

function handleResourceInputsAdd(batch) {
  canvasRef.value?.addResourceInputs(batch)
}

function handleOperatorClick(operator) {
  canvasRef.value?.addOperator(operator)
}

async function loadStorageEngineBindings(taskId) {
  if (!taskId) {
    resetStorageBindingState()
    return false
  }
  const revision = ++storageBindingRevision
  storageBindingsLoading.value = true
  storageBindingsLoadError.value = ''
  try {
    const result = await getWorkflowStorageEngineBindings(taskId)
    if (revision !== storageBindingRevision) return false
    storageBindings.value = Array.isArray(result?.items) ? result.items : []
    storageCandidateEngines.value = Array.isArray(result?.candidate_engines)
      ? result.candidate_engines
      : []
    return true
  } catch (error) {
    if (revision !== storageBindingRevision) return false
    storageBindings.value = []
    storageCandidateEngines.value = []
    storageBindingsLoadError.value = error.response?.data?.error || error.message
    return false
  } finally {
    if (revision === storageBindingRevision) storageBindingsLoading.value = false
  }
}

function resetStorageBindingState() {
  storageBindingRevision += 1
  storageBindings.value = []
  storageCandidateEngines.value = []
  storageBindingsLoading.value = false
  storageBindingsLoadError.value = ''
  storageBindingDialogVisible.value = false
  rebindSourceEngineId.value = null
  rebindTargetEngineId.value = null
}

async function openStorageBindingDialog(sourceEngineId = null) {
  if (isDirty.value) {
    ElMessage.warning(t('develop.workflow.saveBeforeStorageRebind'))
    return
  }
  if (currentTaskId.value) await loadStorageEngineBindings(currentTaskId.value)
  const binding = unavailableStorageBindings.value.find(item => item.engine_id === sourceEngineId) ||
    unavailableStorageBindings.value[0]
  if (!binding) return
  rebindSourceEngineId.value = binding.engine_id
  rebindTargetEngineId.value = null
  storageBindingDialogVisible.value = true
}

function focusStorageBindingTarget() {
  focusElement(rebindTargetSelectRef.value)
}

function focusEngineSwitchCancel() {
  focusElement(engineSwitchCancelRef.value)
}

async function confirmStorageEngineRebind() {
  if (rebindingStorageEngine.value || !currentTaskId.value || !selectedStorageBinding.value || !rebindTargetEngineId.value) return
  rebindingStorageEngine.value = true
  try {
    const result = await rebindWorkflowStorageEngine(
      currentTaskId.value,
      selectedStorageBinding.value.engine_id,
      rebindTargetEngineId.value,
      currentTask.value.version
    )
    const task = result?.task
    if (!task?.content?.workflow_definition) throw new Error(t('develop.workflow.corruptedConfig'))
    currentTask.value = task
    currentTaskName.value = task.name
    workflowData.value = task.content.workflow_definition
    editorLayout.value = task.editor_layout || {}
    selectedNode.value = null
    await nextTick()
    markSaved()
    resetValidationState()
    storageBindingDialogVisible.value = false
    await loadStorageEngineBindings(task.id)
    ElMessage.success(t('develop.workflow.storageRebindSuccess', {
      count: result.replaced_locator_count
    }))
  } catch (error) {
    if (error.response?.data?.error_code === 'resource_version_conflict') {
      await confirmDraftReload(t, async () => {
        await loadTask(currentTaskId.value)
        storageBindingDialogVisible.value = false
      })
      return
    }
    ElMessage.error(t('develop.workflow.storageRebindFailed') + (error.response?.data?.error || error.message))
  } finally {
    rebindingStorageEngine.value = false
  }
}

function formatStorageBindingLabel(binding) {
  return t('develop.workflow.storageBindingLabel', {
    id: binding.engine_id,
    count: binding.reference_count
  })
}

function formatStorageEngineLabel(engine) {
  return `${engine.name} (${engine.engine_type || '-'}) · ${engineStatusLabel(engine)}`
}

const workflowEngineTypeOrder = new Map([
  'geopython_workflow',
  'model3d_workflow',
  'pointcloud_workflow',
  'supermap_workflow',
  'spark_workflow',
  'document_workflow',
  'ai_workflow'
].map((type, index) => [type, index]))

async function loadWorkflowEngines() {
  try {
    const response = await getWorkflowEngines()
    workflowEngines.value = [...(response.data || response)].sort((a, b) => (
      (workflowEngineTypeOrder.get(a.engine_type) ?? workflowEngineTypeOrder.size) -
      (workflowEngineTypeOrder.get(b.engine_type) ?? workflowEngineTypeOrder.size)
    ))
    if (workflowEngineId.value) {
      selectedEngine.value = workflowEngines.value.find(engine => engine.id === workflowEngineId.value) || null
    }
    if (!workflowEngines.value.some(isEngineSelectable)) ElMessage.warning(t('develop.workflow.noEngineAvailable'))
  } catch (error) {
    ElMessage.error(t('develop.workflow.loadEngineFailed'))
  }
}

async function handleWorkflowEngineDropdownVisible(visible) {
  if (visible) await loadWorkflowEngines()
}

async function loadResourceEngines() {
  try {
    resourceEngines.value = await listResourceTreeEngines('/api/v1/meta')
  } catch {
    resourceEngines.value = []
  }
}

async function loadOperators(engineId) {
  operatorsLoading.value = true
  operatorLoadError.value = ''
  operators.value = []
  if (!workflowEngines.value.some(engine => engine.id === engineId && isEngineSelectable(engine))) {
    operatorsLoading.value = false
    operatorLoadError.value = t('develop.workflow.engineUnavailableHint')
    return false
  }
  try {
    const response = await listOperatorsByWorkflowEngine(engineId)
    if (!Array.isArray(response?.operators)) throw new Error(t('develop.operatorPalette.invalidMetadata'))
    const invalid = findInvalidOperatorMetadata(response.operators)
    if (invalid) throw new Error(t('develop.operatorPalette.invalidOperatorMetadata', { name: invalid.name || '-' }))
    operators.value = response.operators
    return true
  } catch (error) {
    operatorLoadError.value = t('develop.operatorPalette.loadFailed') + (error.response?.data?.error || error.message)
    ElMessage.error(operatorLoadError.value)
    return false
  } finally {
    operatorsLoading.value = false
  }
}

async function loadSparkRuntimes() {
  try {
    const response = await getSparkRuntimes()
    sparkRuntimes.value = response.data || response
  } catch {
    ElMessage.error(t('develop.workflow.loadSparkRuntimeFailed'))
  }
}

async function handleSparkRuntimeDropdownVisible(visible) {
  if (visible) await loadSparkRuntimes()
}

async function selectDefaultEngine() {
  const engine = workflowEngines.value.find(isEngineSelectable)
  if (!engine) return
  workflowEngineId.value = engine.id
  selectedEngine.value = engine
  await loadOperators(workflowEngineId.value)
  if (needsSparkRuntime()) await ensureSparkRuntime()
}

async function requestEngineChange(engineId) {
  engineSelectRef.value?.blur()
  if (editorBusy.value) return
  if (!engineId || engineId === workflowEngineId.value) return
  if (workflowData.value.tasks.length === 0) {
    await applyEngineSwitch(engineId)
    return
  }
  pendingWorkflowEngineId.value = engineId
  engineSwitchDialogVisible.value = true
}

function cancelEngineSwitch() {
  if (switchingEngine.value || saving.value) return
  engineSwitchDialogVisible.value = false
  pendingWorkflowEngineId.value = null
}

function handleEngineSwitchDialogClosed() {
  if (pendingAction.value !== 'switchEngine') {
    pendingWorkflowEngineId.value = null
    nextTick(() => focusElement(engineSelectRef.value))
  }
}

async function saveAndSwitchEngine() {
  if (saving.value || switchingEngine.value) return
  if (!pendingWorkflowEngineId.value) return

  if (!currentTaskId.value) {
    engineSwitchDialogVisible.value = false
    pendingAction.value = 'switchEngine'
    openSaveDialog(false)
    return
  }

  saving.value = true
  try {
    if (await saveCurrentTask()) {
      await applyEngineSwitch(pendingWorkflowEngineId.value, { saved: true })
    }
  } finally {
    saving.value = false
  }
}

async function clearAndSwitchEngine() {
  if (saving.value || switchingEngine.value) return
  if (pendingWorkflowEngineId.value) {
    await applyEngineSwitch(pendingWorkflowEngineId.value)
  }
}

async function applyEngineSwitch(engineId, { saved = false } = {}) {
  const dialogWasVisible = engineSwitchDialogVisible.value
  switchingEngine.value = true
  engineSwitchDialogVisible.value = false
  canvasRef.value?.clearGraph()
  selectedNode.value = null
  resetValidationState()
  currentTaskId.value = null
  currentTaskName.value = ''
  currentTask.value = null
  resetStorageBindingState()
  workflowEngineId.value = engineId
  selectedEngine.value = workflowEngines.value.find(engine => engine.id === engineId) || null
  sparkRuntimeId.value = null

  try {
    await loadOperators(engineId)
    if (needsSparkRuntime()) await ensureSparkRuntime()
    markSaved()
    await clearTaskRouteQuery()
    const messageKey = saved
      ? 'develop.workflow.saveAndSwitchSuccess'
      : 'develop.workflow.engineSwitchSuccess'
    ElMessage.success(t(messageKey, { name: selectedEngine.value?.name || '-' }))
  } finally {
    if (!dialogWasVisible) pendingWorkflowEngineId.value = null
    switchingEngine.value = false
  }
}

async function clearTaskRouteQuery() {
  await navigateDevelopTaskEditor(router, 'workflow', '', { history: 'replace' })
}

async function setTaskRouteQuery(taskId) {
  if (!taskId) return
  const target = buildDevelopTaskEditorLocation('workflow', taskId)
  if (route.fullPath === router.resolve(target).fullPath) return
  await navigateDevelopTaskEditor(router, 'workflow', taskId, { history: 'replace' })
}

async function ensureSparkRuntime() {
  await loadSparkRuntimes()
  if (!sparkRuntimeId.value) sparkRuntimeId.value = sparkRuntimes.value.find(isEngineSelectable)?.id || null
}

function needsSparkRuntime() {
  return isSparkWorkflowEngine(selectedEngine.value)
}

function getEngineTag(engine) {
  return engine?.engine_type || '-'
}

function engineStatusLabel(engine) {
  return t(`common.engineStatus.${engineSelectionState(engine)}`)
}

function formatEngineOptionLabel(engine) {
  return `${engine.name} · ${engineStatusLabel(engine)}`
}

function formatRuntimeLabel(runtime) {
  const connection = runtime.connection_info || {}
  const location = connection.spark_master || [connection.host, connection.port].filter(Boolean).join(':')
  const label = location ? `${runtime.name} (${location})` : runtime.name
  return `${label} · ${engineStatusLabel(runtime)}`
}

async function handleSave() {
  if (editorBusy.value) return
  if (!guardWorkflowSavable()) return
  if (!currentTaskId.value) {
    openSaveDialog(false)
    return
  }
  saving.value = true
  try {
    if (await saveCurrentTask()) await validateAfterSave()
  } finally {
    saving.value = false
  }
}

function openSaveDialog(asCopy) {
  saveAsMode.value = asCopy
  Object.assign(saveForm, {
    timeout: currentTask.value?.timeout || 300,
    name: asCopy && currentTaskName.value
      ? `${currentTaskName.value}${t('develop.workflow.copySuffix')}`
      : currentTaskName.value,
    display_name: currentTask.value?.display_name || '',
    description: currentTask.value?.description || ''
  })
  saveDialogVisible.value = true
}

function cancelSaveDialog() {
  if (saving.value) return
  saveDialogVisible.value = false
  if (pendingAction.value === 'switchEngine') {
    pendingWorkflowEngineId.value = null
  }
  pendingAction.value = null
}

function handleSaveDialogClosed() {
  if (saveAsMode.value && !pendingAction.value) restoreMoreActionsFocus()
}

function focusSaveName() {
  focusElement(saveNameInputRef.value)
}

function restoreExecuteTriggerFocus() {
  nextTick(() => focusElement(executeTriggerButtonRef.value))
}

async function focusExecutionParameters() {
  await nextTick()
  if (executionParameterFormRef.value?.focus?.()) return
  focusElement(executeCancelButtonRef.value)
}

function focusJsonClose() {
  focusElement(jsonCloseButtonRef.value)
}

function restoreMoreActionsFocus() {
  nextTick(() => {
    focusElement(moreActionsButtonRef.value)
  })
}

async function confirmSave() {
  if (saving.value) return
  if (!saveForm.name.trim()) {
    ElMessage.warning(t('develop.workflow.workflowNameRequired'))
    return
  }
  saving.value = true
  try {
    let saved = false
    try {
      const taskData = buildTaskData({
        name: saveForm.name.trim(),
        displayName: saveForm.display_name,
        description: saveForm.description
      })
      const savedSignature = editorStateSignature()
      if (isLongRecognitionWorkflow.value) taskData.timeout = saveForm.timeout || 300
      const task = await saveWorkflowTask(taskData)
      currentTaskId.value = task.id
      currentTaskName.value = task.name
      currentTask.value = task
      saveDialogVisible.value = false
      saveAsMode.value = false
      markSaved(savedSignature)
      await loadStorageEngineBindings(task.id)
      saved = true
    } catch (error) {
      ElMessage.error(t('develop.workflow.saveFailed') + (error.response?.data?.error || error.message))
    }

    if (!saved) return
    const action = pendingAction.value
    pendingAction.value = null
    if (action === 'execute') {
      await setTaskRouteQuery(currentTaskId.value)
      ElMessage.success(t('develop.workflow.saveSuccess'))
      if (!guardStorageBindingsExecutable()) return
      openExecuteDialog()
    } else if (action === 'switchEngine') {
      await applyEngineSwitch(pendingWorkflowEngineId.value, { saved: true })
    } else {
      await setTaskRouteQuery(currentTaskId.value)
      await validateAfterSave()
    }
  } finally {
    saving.value = false
  }
}

async function saveCurrentTask() {
  if (!currentTaskId.value) return false
  try {
    const taskData = buildTaskData({
      name: currentTaskName.value,
      displayName: currentTask.value?.display_name || '',
      description: currentTask.value?.description || ''
    })
    const savedSignature = editorStateSignature()
    const task = await updateWorkflowTask(currentTaskId.value, taskData, currentTask.value.version)
    currentTask.value = task
    currentTaskName.value = task.name
    markSaved(savedSignature)
    await loadStorageEngineBindings(task.id)
    return true
  } catch (error) {
    if (error.response?.data?.error_code === 'resource_version_conflict') {
      await confirmDraftReload(t, async () => {
        await loadTask(currentTaskId.value)
      })
      return false
    }
    ElMessage.error(t('develop.workflow.saveFailed') + (error.response?.data?.error || error.message))
    return false
  }
}

function buildTaskData({ name, displayName, description }) {
  return {
    name,
    displayName,
    description,
    workflow: canvasRef.value?.getWorkflow() || workflowData.value,
    editorLayout: editorLayout.value,
    inputs: currentTask.value?.content?.inputs || {},
    workflowEngineId: workflowEngineId.value,
    sparkRuntimeId: sparkRuntimeId.value,
    requiresSparkRuntime: needsSparkRuntime()
  }
}

async function handleExecute() {
  if (preparingExecution.value || saving.value || executing.value) return
  if (!guardWorkflowExecutable()) return
  preparingExecution.value = true
  try {
    if (catalog.value) await refreshProfiles()
    if (!await validateCurrentWorkflow()) {
      notifyValidationFailure()
      return
    }
    if (!currentTaskId.value) {
      pendingAction.value = 'execute'
      openSaveDialog(false)
      return
    }
    if (isDirty.value) {
      saving.value = true
      try {
        if (!await saveCurrentTask()) return
      } finally {
        saving.value = false
      }
    }
    if (!guardStorageBindingsExecutable()) return
    await openExecuteDialog()
  } finally {
    preparingExecution.value = false
  }
}

async function openExecuteDialog() {
  executionContractLoading.value = true
	executionContract.value = null
  executionParameters.value = {}
  executeDialogVisible.value = true
  try {
    const task = await getDevTask(currentTaskId.value)
    executionContract.value = requireDevTaskExecutionContract(task, t('develop.workflow.executionContractUnavailable'))
    await focusExecutionParameters()
  } catch (error) {
    executeDialogVisible.value = false
    ElMessage.error(t('develop.workflow.executeFailed') + (error.response?.data?.error || error.message))
  } finally {
    executionContractLoading.value = false
  }
}

async function confirmExecute() {
  if (executing.value || !executionContract.value) return

  executing.value = true
  try {
    const execution = await executeWorkflowTask(currentTaskId.value, executionParameters.value)
    executeDialogVisible.value = false
    ElMessage.success(t('develop.workflow.executeSubmitted'))
    await openMonitorExecution(execution.execution_id)
  } catch (error) {
    ElMessage.error(t('develop.workflow.executeFailed') + (error.response?.data?.error || error.message))
  } finally {
    executing.value = false
  }
}

function guardWorkflowReady() {
  if (!workflowEngineId.value) ElMessage.warning(t('develop.workflow.selectEngineFirst'))
  else if (needsSparkRuntime() && !sparkRuntimeId.value) ElMessage.warning(t('develop.workflow.selectSparkRuntimeFirst'))
  else if (!hasValidWorkflow.value) ElMessage.warning(t('develop.workflow.emptyWorkflow'))
  else return true
  return false
}

function guardWorkflowExecutable() {
  if (workflowEngineUnavailable.value) {
    ElMessage.warning(t('develop.workflow.engineUnavailableAction'))
    return false
  }
  if (!guardStorageBindingsExecutable()) return false
  return guardWorkflowReady()
}

function guardStorageBindingsExecutable() {
  if (!currentTaskId.value) return true
  if (storageBindingsLoading.value) {
    ElMessage.warning(t('develop.workflow.storageBindingsChecking'))
    return false
  }
  if (storageBindingsLoadError.value) {
    ElMessage.warning(t('develop.workflow.storageBindingsCheckFailed'))
    return false
  }
  if (unavailableStorageBindings.value.length) {
    ElMessage.warning(t('develop.workflow.storageBindingsUnavailableAction', {
      count: unavailableStorageBindings.value.length
    }))
    return false
  }
  return true
}

function guardWorkflowSavable() {
  if (!workflowEngineId.value) ElMessage.warning(t('develop.workflow.selectEngineFirst'))
  else if (!hasValidWorkflow.value) ElMessage.warning(t('develop.workflow.emptyWorkflow'))
  else return true
  return false
}

async function handleMoreCommand(command) {
  if (editorBusy.value) return
  if (command === 'saveAs') {
    if (guardWorkflowSavable()) openSaveDialog(true)
  } else if (command === 'viewJson') handleViewJSON()
  else if (command === 'import') fileInputRef.value?.click()
  else if (command === 'export') handleExport()
  else if (command === 'clear') await handleClear()
}

async function handleClear() {
  if (editorBusy.value) return
  try {
    await ElMessageBox.confirm(
      t('develop.workflow.clearConfirmMsg'),
      t('develop.workflow.clearConfirmTitle'),
      workflowConfirmOptions({ danger: true })
    )
    canvasRef.value?.clearGraph()
    selectedNode.value = null
    resetValidationState()
    ElMessage.success(t('develop.workflow.clearSuccess'))
  } catch {
    // 用户取消
  }
}

function handleViewJSON() {
  if (!guardWorkflowReady()) return
  workflowJSON.value = JSON.stringify(buildWorkflowExportPayload({
    workflow: canvasRef.value?.getWorkflow() || workflowData.value,
    workflowEngineId: workflowEngineId.value,
    sparkRuntimeId: sparkRuntimeId.value,
    requiresSparkRuntime: needsSparkRuntime()
  }), null, 2)
  jsonDialogVisible.value = true
}

async function copyJSON() {
  try {
    await navigator.clipboard.writeText(workflowJSON.value)
    ElMessage.success(t('develop.workflow.copiedToClipboard'))
  } catch {
    ElMessage.error(t('develop.workflow.copyFailed'))
  }
}

function handleExport() {
  if (!guardWorkflowReady()) return
  const workflow = canvasRef.value?.getWorkflow() || workflowData.value
  const url = URL.createObjectURL(new Blob([JSON.stringify(workflow, null, 2)], { type: 'application/json' }))
  const link = document.createElement('a')
  link.href = url
  link.download = `${currentTaskName.value || 'workflow'}.json`
  link.click()
  URL.revokeObjectURL(url)
  ElMessage.success(t('develop.workflow.exportSuccess'))
}

async function handleFileChange(event) {
  const file = event.target.files[0]
  if (!file) return
  if (editorBusy.value) {
    event.target.value = ''
    return
  }
  importing.value = true
  try {
    const workflow = JSON.parse(await file.text())
    if (!isStandardWorkflowDefinition(workflow)) throw new Error(t('develop.workflow.invalidWorkflowFormat'))
    workflowData.value = workflow
    editorLayout.value = {}
    selectedNode.value = null
    resetValidationState()
    ElMessage.success(t('develop.workflow.importSuccess'))
  } catch (error) {
    ElMessage.error(t('develop.workflow.importFailed') + error.message)
  } finally {
    importing.value = false
    event.target.value = ''
  }
}

function resetValidationState() {
  validationRevision += 1
  validating.value = false
  validationPopoverVisible.value = false
  validationResult.value = null
  validationRequestError.value = ''
}

async function validateCurrentWorkflow() {
  if (!hasValidWorkflow.value || !workflowEngineId.value) return false
  if (workflowEngineUnavailable.value) {
    resetValidationState()
    validationRequestError.value = t('develop.workflow.engineUnavailableAction')
    return false
  }
  const revision = ++validationRevision
  validating.value = true
  validationRequestError.value = ''
  const definition = canvasRef.value?.getWorkflow() || workflowData.value
  const clientErrors = canvasRef.value?.getClientValidationIssues() || []
  clientErrors.push(...semanticIssues(definition))
  if (clientErrors.length) {
    if (revision !== validationRevision) return false
    validationResult.value = {
      valid: false,
      errors: clientErrors,
      warnings: []
    }
    validating.value = false
    return false
  }
  try {
    const result = await validateWorkflowDefinition(workflowEngineId.value, definition)
    if (revision !== validationRevision) return false
    const errors = deduplicateIssues(result.errors || [])
    validationResult.value = {
      ...result,
      valid: errors.length === 0,
      errors
    }
    return errors.length === 0
  } catch (error) {
    if (revision !== validationRevision) return false
    validationRequestError.value = error.response?.data?.error || error.message
    return false
  } finally {
    if (revision === validationRevision) validating.value = false
  }
}

async function validateAfterSave() {
  if (unavailableStorageBindings.value.length) {
    resetValidationState()
    ElMessage.warning(t('develop.workflow.saveSuccessStorageUnavailable', {
      count: unavailableStorageBindings.value.length
    }))
    return false
  }
  if (storageBindingsLoadError.value) {
    resetValidationState()
    ElMessage.warning(t('develop.workflow.saveSuccessStorageCheckFailed'))
    return false
  }
  if (workflowEngineUnavailable.value) {
    resetValidationState()
    ElMessage.warning(t('develop.workflow.saveSuccessEngineUnavailable'))
    return false
  }
  await validateCurrentWorkflow()
  if (validationErrors.value.length) {
    ElMessage.warning(t('develop.workflow.saveSuccessWithIssues', {
      count: validationErrors.value.length
    }))
  } else if (validationRequestError.value) {
    ElMessage.warning(t('develop.workflow.saveSuccessValidationUnavailable'))
  } else if (validationWarnings.value.length) {
    ElMessage.warning(t('develop.workflow.saveSuccessWithWarnings', {
      count: validationWarnings.value.length
    }))
  } else {
    ElMessage.success(t('develop.workflow.saveSuccess'))
  }
}

function notifyValidationFailure() {
  if (validationErrors.value.length) {
    ElMessage.warning(t('develop.workflow.validationFailed', {
      count: validationErrors.value.length
    }))
  } else if (validationRequestError.value) {
    ElMessage.error(t('develop.workflow.validationUnavailable'))
  }
}

function deduplicateIssues(issues) {
  const seen = new Set()
  return issues.filter(issue => {
    const key = `${issue.code}:${issue.path}`
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })
}

function mapValidationIssues(issues, severity) {
  return issues.map(issue => {
    const match = String(issue.path || '').match(/tasks\[(\d+)\]/)
    const index = match ? Number(match[1]) : -1
    const task = index >= 0 ? workflowData.value.tasks[index] : null
    const paramName = validationIssueParamName(issue)
    return {
      ...issue,
      severity,
      paramName,
      paramLabel: validationIssueParamLabel(task, paramName),
      nodeId: task?.id || null,
      nodeLabel: validationIssueNodeLabel(task)
    }
  })
}

function validationIssueNodeLabel(task) {
  if (!task) return t('develop.workflow.workflowLevelIssue')
  const operator = workflowOperatorDefinition(task.operator)
  const displayName = operator?.display_name || operator?.displayName || task.operator
  return `${displayName} · ${task.id}`
}

function validationIssueParamLabel(task, paramName) {
  if (!task || !paramName) return paramName
  const parameters = workflowOperatorDefinition(task.operator)?.public_parameters || []
  const resourceParameter = parameters.find(parameter => {
    if (parameter.ui_type !== 'resource_tree_picker') return false
    const binding = getResourceBinding(parameter) || {}
    return [
      binding.locator_param,
      binding.parent_locator_param,
      binding.name_param,
      binding.type_param,
      binding.geometry_column_param
    ].includes(paramName)
  })
  if (resourceParameter) return formatValidationParamLabel(resourceParameter, paramName)

  const directParameter = parameters.find(parameter => parameter.name === paramName)
  return directParameter ? formatValidationParamLabel(directParameter, paramName) : paramName
}

function formatValidationParamLabel(parameter, paramName) {
  const displayName = parameter.display_name || parameter.displayName || parameter.name
  return hasDistinctText(displayName, paramName) ? `${displayName} (${paramName})` : paramName
}

function workflowOperatorDefinition(operatorName) {
  return operators.value.find(operator => operator.name === operatorName || operator.id === operatorName)
}

async function focusValidationIssue(issue) {
  validationPopoverVisible.value = false
  if (!issue.nodeId) return
  canvasRef.value?.selectNode(issue.nodeId)
  rightPanelCollapsed.value = false
  await nextTick()
  await paramsPanelRef.value?.focusParam(validationIssueParamName(issue))
}

function editorStateSignature() {
  return JSON.stringify({
    workflow: workflowData.value,
    nodePositions: editorLayout.value?.nodes || {},
    workflowEngineId: workflowEngineId.value,
    sparkRuntimeId: sparkRuntimeId.value
  })
}

function markSaved(signature = editorStateSignature()) {
  savedStateSignature.value = signature
}

async function loadTask(taskId) {
  try {
    const task = await getDevTask(taskId)
    currentTaskId.value = task.id
    currentTaskName.value = task.name
    currentTask.value = task

    const config = task.execution_config || {}
    workflowEngineId.value = config.engine_id
    selectedEngine.value = workflowEngines.value.find(engine => engine.id === config.engine_id) || null
    await loadOperators(workflowEngineId.value)
    if (needsSparkRuntime()) {
      await loadSparkRuntimes()
      sparkRuntimeId.value = config.engine_specific?.spark_cluster_id || null
    }

    if (!task.content?.workflow_definition) {
      ElMessage.warning(t('develop.workflow.noWorkflowContent'))
      return
    }
    editorLayout.value = task.editor_layout || {}
    workflowData.value = task.content.workflow_definition
    await nextTick()
    markSaved()
    resetValidationState()
    await loadStorageEngineBindings(task.id)
    if (task.execution_contract_error) ElMessage.warning(task.execution_contract_error.error)
  } catch (error) {
    ElMessage.error(t('develop.workflow.loadTaskFailed') + (error.response?.data?.error || error.message))
  }
}

function toggleAiPanel() {
  if (editorBusy.value) return
  aiDialogOpen.value = !aiDialogOpen.value
  if (aiDialogOpen.value) nextTick(() => aiInputRef.value?.focus())
}

async function generateWorkflow() {
  if (editorBusy.value) return
  if (!aiQuery.value.trim()) {
    ElMessage.warning(t('develop.workflow.describeWorkflow'))
    return
  }
  if (!workflowEngineId.value) {
    ElMessage.warning(t('develop.workflow.selectEngineFirst'))
    return
  }
  if (workflowEngineUnavailable.value) {
    ElMessage.warning(t('develop.workflow.engineUnavailableAction'))
    return
  }

  await submitWorkflowGeneration(collectWorkflowResources())
}

function collectWorkflowResources() {
  const currentWorkflow = canvasRef.value?.getWorkflow() || workflowData.value
  return currentWorkflow.tasks
    .filter(task => task.operator === 'load' && task.params?.locator)
    .map(task => ({ role: task.id, locator: task.params.locator }))
}

async function submitWorkflowGeneration(resources) {
  generating.value = true
  try {
    const result = await generateWorkflowFromNL({
      query: aiQuery.value,
      workflow_engine_id: workflowEngineId.value,
      resources
    })
    const resolved = resolveWorkflowGenerationResult(result)
    if (resolved.clarificationKey) {
      if (resolved.candidates.length) {
        resourceCandidates.value = resolved.candidates
        selectedResourceCandidatesByRole.value = defaultResourceCandidatesByRole(resolved.candidates)
        resourceConfirmationVisible.value = true
        return false
      }
      ElMessage.warning(t(resolved.clarificationKey))
      return false
    }
    workflowData.value = resolved.workflow
    editorLayout.value = {}
    selectedNode.value = null
    aiDialogOpen.value = false
    resourceConfirmationVisible.value = false
    resourceCandidates.value = []
    selectedResourceCandidatesByRole.value = {}
    resetValidationState()
    ElMessage.success(t('develop.workflow.generateSuccess', { count: resolved.workflow.tasks.length }))
    return true
  } catch (error) {
    ElMessage.error(error.response?.data?.detail || error.message || t('develop.workflow.generateFailed'))
    return false
  } finally {
    generating.value = false
  }
}

async function confirmResourceCandidates() {
  const resources = confirmedResources(
    resourceCandidates.value,
    selectedResourceCandidatesByRole.value
  )
  if (!resources.length) return
  await submitWorkflowGeneration(resources)
}

function resourceCandidateName(candidate) {
  return candidate.full_name || candidate.name || candidate.locator
}

function resourceCandidateFacts(candidate) {
  const engine = candidate.engine_name && candidate.engine_id
    ? t('develop.workflow.resourceCandidateEngine', { name: candidate.engine_name, id: candidate.engine_id })
    : candidate.engine_name || (candidate.engine_id
        ? t('develop.workflow.resourceCandidateEngineId', { id: candidate.engine_id })
        : '')
  return [
    engine,
    candidate.asset_type,
    candidate.geometry_column,
    candidate.crs
  ].filter(Boolean).join(' · ')
}

function workflowConfirmOptions({ danger = false } = {}) {
  return {
    type: 'warning',
    customClass: 'addp-message-box',
    confirmButtonText: t('develop.workflow.confirm'),
    cancelButtonText: t('develop.workflow.cancel'),
    ...(danger ? { confirmButtonClass: 'el-button--danger' } : {})
  }
}

useUnsavedChangesGuard({
  router,
  isDirty: () => isDirty.value,
  shouldConfirmUpdate: (to, from) => String(to.query.id || '') !== String(from.query.id || '')
})

const workflowTaskRouteReady = ref(false)
let applyingWorkflowTaskRoute = false

async function resetWorkflowEditorForCreate() {
  if (!currentTaskId.value && workflowData.value.tasks.length === 0) return
  canvasRef.value?.clearGraph()
  workflowData.value = { tasks: [] }
  editorLayout.value = {}
  selectedNode.value = null
  currentTaskId.value = null
  currentTaskName.value = ''
  currentTask.value = null
  sparkRuntimeId.value = null
  resetStorageBindingState()
  resetValidationState()
  await selectDefaultEngine()
  markSaved()
}

async function applyWorkflowTaskRoute({ initializeCreate = false } = {}) {
  if (applyingWorkflowTaskRoute) return
  applyingWorkflowTaskRoute = true
  try {
    const taskId = developTaskIDFromRoute(route)
    const canonicalLocation = buildDevelopTaskEditorLocation('workflow', taskId)
    if (route.fullPath !== router.resolve(canonicalLocation).fullPath) {
      await navigateDevelopTaskEditor(router, 'workflow', taskId, { history: 'replace' })
    }

    if (taskId) {
      if (String(currentTaskId.value || '') !== taskId) await loadTask(taskId)
    } else if (initializeCreate) {
      await selectDefaultEngine()
      markSaved()
    } else {
      await resetWorkflowEditorForCreate()
    }
  } catch (error) {
    ElMessage.error(t('develop.workflow.loadTaskFailed') + error.message)
  } finally {
    applyingWorkflowTaskRoute = false
  }
}

onMounted(async () => {
  await Promise.all([loadWorkflowEngines(), loadResourceEngines()])
  await applyWorkflowTaskRoute({ initializeCreate: true })
  workflowTaskRouteReady.value = true
})

watch(() => route.fullPath, () => {
  if (workflowTaskRouteReady.value) applyWorkflowTaskRoute()
})

</script>

<style scoped>
.workflow-editor-page {
  height: 100%;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--addp-bg-secondary);
}

.editor-header {
  min-height: 72px;
  padding: 10px 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  flex-shrink: 0;
  background: var(--addp-bg-primary);
  border-bottom: 1px solid var(--addp-border-color);
}

.editor-identity,
.title-row,
.engine-row,
.primary-actions,
.engine-option {
  display: flex;
  align-items: center;
}

.editor-identity {
  min-width: 0;
  gap: 10px;
}

.title-block {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.title-row {
  gap: 8px;
}

.title-row h2 {
  max-width: 320px;
  margin: 0;
  overflow: hidden;
  color: var(--addp-text-primary);
  font-size: 16px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.engine-row {
  min-width: 0;
  gap: 8px;
}

.engine-label {
  color: var(--addp-text-tertiary);
  font-size: 12px;
  white-space: nowrap;
}

.engine-select {
  width: 230px;
}

.engine-status-tag {
  flex-shrink: 0;
}

.storage-binding-status {
  flex-shrink: 0;
}

.engine-option {
  justify-content: space-between;
  gap: 12px;
}

.dialog-body-stack {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.workflow-dialog-form :deep(.el-form-item:last-child) {
  margin-bottom: 0;
}

.execution-summary {
  margin-bottom: 16px;
  padding-bottom: 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  color: var(--addp-text-secondary);
  border-bottom: 1px solid var(--addp-border-color-light);
}

.execution-summary strong {
  color: var(--addp-text-primary);
  font-size: 16px;
}

.workflow-output-status {
  min-width: 0;
  padding-top: 6px;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  color: var(--addp-text-secondary);
  font-size: 12px;
  line-height: 1.4;
}

.workflow-output-status > .el-icon {
  color: var(--el-color-info);
}

.workflow-output-status.is-persisted > .el-icon {
  color: var(--el-color-success);
}

.workflow-output-status.is-incomplete > .el-icon {
  color: var(--el-color-warning);
}

.workflow-output-label {
  color: var(--addp-text-tertiary);
}

.workflow-output-status strong {
  color: var(--addp-text-primary);
  font-weight: 600;
}

.workflow-output-target {
  max-width: min(360px, 42vw);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--addp-text-secondary);
}

.storage-engine-select {
  width: 100%;
}

.binding-source-value {
  color: var(--addp-text-primary);
  overflow-wrap: anywhere;
}

.binding-resource-types {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.primary-actions {
  gap: 8px;
  flex-shrink: 0;
}

.editor-content {
  position: relative;
  min-height: 0;
  flex: 1;
  display: flex;
  overflow: hidden;
}

.left-panel,
.right-panel {
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  background: var(--addp-bg-primary);
}

.left-panel {
  width: 270px;
  border-right: 1px solid var(--addp-border-color);
}

.right-panel {
  width: 360px;
  border-left: 1px solid var(--addp-border-color);
}

.canvas-panel {
  min-width: 0;
  min-height: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  background: var(--addp-bg-secondary);
}

.panel-header {
  min-height: 44px;
  padding: 6px 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-shrink: 0;
  border-bottom: 1px solid var(--addp-border-color);
}

.panel-title-group {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.panel-title {
  overflow: hidden;
  color: var(--addp-text-primary);
  font-size: 13px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.panel-subtitle {
  overflow: hidden;
  color: var(--addp-text-tertiary);
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-size: 10px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.panel-body {
  min-height: 0;
  flex: 1;
  overflow: hidden;
}

.operator-panel-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px;
}

.operator-panel-body .segmentation-template {
  margin-left: 0;
}

.params-panel-body {
  overflow: auto;
}

.header-validation {
  min-width: 0;
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
}

.validation-summary {
  min-width: 0;
  max-width: 520px;
  min-height: 32px;
  padding: 6px 10px;
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--addp-text-secondary);
  font-size: 12px;
  letter-spacing: 0;
  background: var(--addp-bg-secondary);
  border: 1px solid var(--addp-border-color);
  border-radius: 4px;
}

.validation-trigger {
  width: 100%;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.validation-summary.is-error {
  color: var(--el-color-danger);
  border-color: var(--el-color-danger);
}

.validation-summary.is-valid {
  color: var(--el-color-success);
  border-color: var(--el-color-success);
}

.validation-summary.is-warning {
  color: var(--el-color-warning);
  border-color: var(--el-color-warning);
}

.validation-summary-text {
  flex-shrink: 0;
  font-weight: 600;
}

.validation-preview {
  min-width: 0;
  padding-left: 8px;
  overflow: hidden;
  color: var(--addp-text-primary);
  text-overflow: ellipsis;
  white-space: nowrap;
  border-left: 1px solid var(--addp-border-color);
}

.validation-list {
  max-height: 280px;
  display: flex;
  flex-direction: column;
  overflow: auto;
}

.validation-group + .validation-group {
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--addp-border-color);
}

.validation-group-title {
  padding: 4px;
  overflow: hidden;
  color: var(--addp-text-secondary);
  font-size: 12px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.validation-item {
  width: 100%;
  padding: 9px 4px;
  display: flex;
  align-items: flex-start;
  gap: 8px;
  color: var(--addp-text-primary);
  font: inherit;
  text-align: left;
  background: transparent;
  border: 0;
  border-bottom: 1px solid var(--addp-border-color-light);
  cursor: pointer;
}

.validation-item:hover {
  background: var(--addp-bg-secondary);
}

.validation-item-icon {
  margin-top: 2px;
  flex-shrink: 0;
}

.validation-item-icon.is-error {
  color: var(--el-color-danger);
}

.validation-item-icon.is-warning {
  color: var(--el-color-warning);
}

.validation-item-content {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.validation-item-param {
  color: var(--addp-text-secondary);
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-size: 11px;
}

.validation-item-message {
  line-height: 1.45;
  overflow-wrap: anywhere;
}

.open-inspector {
  position: absolute;
  top: 54px;
  right: 12px;
  z-index: 20;
}

.json-viewer {
  max-height: 60vh;
  padding: 12px;
  overflow: auto;
  background: var(--addp-bg-secondary);
  border-radius: 4px;
}

.json-viewer pre {
  margin: 0;
  color: var(--addp-text-primary);
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
}

.hidden-file-input {
  display: none;
}

.resource-confirmation-hint {
  margin: 0 0 12px;
  color: var(--addp-text-secondary);
  line-height: 1.5;
}

.resource-candidate-list {
  max-height: min(480px, 55vh);
  overflow-y: auto;
  border-top: 1px solid var(--addp-border-color-light);
}

.resource-candidate-group {
  border-bottom: 1px solid var(--addp-border-color-light);
}

.resource-candidate-role {
  margin: 0;
  padding: 12px 4px 4px;
  color: var(--addp-text-primary);
  font-size: 14px;
  font-weight: 600;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.resource-candidate-options {
  display: flex;
  width: 100%;
  flex-direction: column;
}

.resource-candidate {
  width: 100%;
  height: auto;
  margin-right: 0;
  padding: 12px 4px;
  align-items: flex-start;
  border-top: 1px solid var(--addp-border-color-light);
}

.resource-candidate :deep(.el-radio__label) {
  min-width: 0;
  flex: 1;
  white-space: normal;
}

.resource-candidate-content,
.resource-candidate-heading,
.resource-candidate-name,
.resource-candidate-path,
.resource-candidate-facts,
.resource-candidate-reason {
  display: block;
  min-width: 0;
}

.resource-candidate-heading {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.resource-candidate-name {
  color: var(--addp-text-primary);
  font-weight: 600;
}

.resource-candidate-path,
.resource-candidate-facts,
.resource-candidate-reason {
  margin-top: 4px;
  color: var(--addp-text-secondary);
  font-size: 12px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.resource-candidate-reason {
  color: var(--el-color-success);
}

.resource-candidate-path {
  margin-top: 4px;
  color: var(--addp-text-tertiary);
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-size: 11px;
  overflow-wrap: anywhere;
}

.resource-candidate-facts {
  margin-top: 4px;
  color: var(--addp-text-secondary);
  font-size: 12px;
}

.ai-fab-wrapper {
  position: fixed;
  right: 22px;
  bottom: 48px;
  z-index: 1000;
  display: flex;
  align-items: flex-end;
  gap: 10px;
}

.ai-fab {
  width: 42px;
  height: 42px;
  flex-shrink: 0;
  box-shadow: var(--addp-shadow-hover);
}

.ai-inline-panel {
  width: 320px;
  padding: 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  background: var(--addp-bg-primary);
  border: 1px solid var(--addp-border-color);
  border-radius: 8px;
  box-shadow: var(--addp-shadow-card);
}

.ai-panel-header,
.ai-panel-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.ai-panel-footer {
  justify-content: flex-end;
}

.ai-panel-title {
  color: var(--addp-text-primary);
  font-size: 13px;
  font-weight: 600;
}

.ai-panel-input :deep(.el-textarea__inner) {
  resize: none;
}

.ai-slide-enter-active,
.ai-slide-leave-active {
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.ai-slide-enter-from,
.ai-slide-leave-to {
  opacity: 0;
  transform: translateX(12px);
}

@media (max-width: 1280px) {
  .editor-header {
    align-items: flex-start;
  }

  .engine-select {
    width: 190px;
  }

  .engine-row {
    flex-wrap: wrap;
  }

  .validation-preview {
    max-width: 180px;
  }

  .right-panel {
    position: absolute;
    top: 0;
    right: 0;
    bottom: 0;
    z-index: 30;
    width: min(360px, 88vw);
    box-shadow: var(--addp-shadow-card);
  }
}

@media (max-width: 900px) {
  .editor-header {
    min-height: 104px;
    flex-wrap: wrap;
  }

  .editor-identity {
    width: 100%;
  }

  .engine-row {
    flex-wrap: wrap;
  }

  .primary-actions {
    margin-left: auto;
  }

  .header-validation {
    order: 3;
    width: 100%;
    justify-content: flex-start;
  }

  .validation-summary {
    max-width: 100%;
  }

  .left-panel {
    position: absolute;
    top: 0;
    bottom: 0;
    left: 0;
    z-index: 30;
    width: min(290px, 88vw);
    box-shadow: var(--addp-shadow-card);
  }
}
</style>

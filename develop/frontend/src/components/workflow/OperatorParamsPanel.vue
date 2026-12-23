<template>
  <div ref="panelRef" class="operator-params-panel">
    <div v-if="!operator" class="empty-state">
      <el-empty :description="t('develop.operatorParams.selectNode')" :image-size="100" />
    </div>

    <div v-else class="params-form">
      <el-form :model="formData" label-width="120px" label-position="top">
        <!-- 节点基本信息 -->
        <section class="section">
          <div class="section-heading">
            <h4 class="section-title">{{ t('develop.operatorParams.nodeInfo') }}</h4>
            <el-tag size="small" type="info">{{ t('develop.operatorParams.readOnly') }}</el-tag>
          </div>
          <dl class="node-summary">
            <div class="node-summary-row">
              <dt>{{ t('develop.operatorParams.operator') }}</dt>
              <dd>{{ operator }}</dd>
            </div>
            <div class="node-summary-row">
              <dt>{{ t('develop.operatorParams.nodeId') }}</dt>
              <dd>{{ nodeId }}</dd>
            </div>
          </dl>
        </section>

        <section v-if="inputParameters.length" class="section">
          <div class="section-heading">
            <h4 class="section-title">{{ t('develop.operatorParams.inputConnections') }}</h4>
          </div>
          <el-form-item
            v-for="param in inputParameters"
            :key="param.name"
            :label="param.display_name || param.name"
            class="input-connection-field"
          >
            <template v-if="isWorkflowCollectionInput(param)">
              <ol class="ordered-input-list">
                <li v-for="(connection, index) in collectionInputConnections(param)" :key="connectionKey(connection)">
                  <span class="ordered-input-label">{{ index + 1 }}. {{ inputConnectionOptionLabel(connection) }}</span>
                  <el-button :icon="ArrowUp" :disabled="index === 0"
                    :aria-label="t('develop.operatorParams.moveInputUp', { index: index + 1 })"
                    @click="moveCollectionInput(param, index, -1)" />
                  <el-button :icon="ArrowDown" :disabled="index === collectionInputConnections(param).length - 1"
                    :aria-label="t('develop.operatorParams.moveInputDown', { index: index + 1 })"
                    @click="moveCollectionInput(param, index, 1)" />
                  <el-button :icon="Delete" :aria-label="t('develop.operatorParams.removeInput', { index: index + 1 })"
                    @click="setCollectionInputs(param, collectionInputConnections(param).filter((_, position) => position !== index))" />
                </li>
              </ol>
              <el-select :model-value="''" filterable :placeholder="t('develop.operatorParams.addInput')"
                @change="value => addCollectionInput(param, value)">
                <el-option v-for="option in availableCollectionInputs(param)" :key="option.key"
                  :label="inputConnectionOptionLabel(option)" :value="option.key" :disabled="option.disabled" />
              </el-select>
              <el-button v-if="resourceInputOperator" class="select-input-resources"
                @click="openInputResourcePicker(param)">
                {{ t('develop.operatorParams.selectImages') }}
              </el-button>
            </template>
            <el-select
              v-else
              :model-value="inputConnectionKey(param.name)"
              clearable
              filterable
              :placeholder="inputConnectionPlaceholder(param.name)"
              @change="value => changeInputConnection(param.name, value)"
            >
              <el-option
                v-for="option in inputConnectionOptionsFor(param.name)"
                :key="option.key"
                :label="inputConnectionOptionLabel(option)"
                :value="option.key"
                :disabled="option.disabled"
              />
            </el-select>
            <div v-if="param.description" class="field-hint">{{ param.description }}</div>
          </el-form-item>
        </section>

        <!-- 参数配置 -->
        <section class="section">
          <div class="section-heading">
            <h4 class="section-title">{{ t('develop.operatorParams.paramsConfig') }}</h4>
            <el-tag size="small" type="primary">{{ t('develop.operatorParams.editable') }}</el-tag>
          </div>

          <el-alert
            v-if="effectiveParameters.length === 0"
            type="info"
            :closable="false"
            show-icon
          >
            {{ inputParameters.length
              ? t('develop.operatorParams.noOtherParams')
              : t('develop.operatorParams.noParams') }}
          </el-alert>

          <div v-else>
            <template v-for="param in effectiveParameters" :key="param.name">
              <!-- 特殊处理：资源树选择器 -->
              <template v-if="param.ui_type === 'resource_tree_picker'">
                <div
                  class="data-source-section param-field"
                  :class="{ 'is-validation-target': highlightedParamName === param.name }"
                  :data-param-name="param.name"
                  :aria-invalid="resourceValidationMessages(param).length || highlightedParamName === param.name ? 'true' : undefined"
                >
                  <h4 class="subsection-title">{{ param.display_name || param.name || t('develop.operatorParams.dataSourceSelect') }}</h4>
                  <p v-if="param.description" class="subsection-description">
                    {{ param.description }}
                  </p>

                  <div class="resource-selection-card">
                    <div class="resource-selection-content">
                      <span class="resource-selection-label">{{ t('develop.operatorParams.selectedResource') }}</span>
                      <span
                        v-if="resourcePickerCurrentPresentation(param).configured"
                        class="resource-selection-value"
                        :title="resourcePickerCurrentPresentation(param).fullLabel"
                      >
                        <span class="resource-selection-name">
                          {{ resourcePickerCurrentPresentation(param).path || resourcePickerCurrentPresentation(param).resourceName }}
                        </span>
                        <span class="resource-selection-context">
                          {{ resourcePickerCurrentPresentation(param).engineName }}
                        </span>
                      </span>
                      <span v-else class="resource-selection-value">
                        {{ t('develop.operatorParams.noResourceSelected') }}
                      </span>
                    </div>
                    <el-button type="primary" plain @click="openResourcePicker(param)">
                      {{ resourcePickerCurrentLocator(param) ? t('develop.operatorParams.changeResource') : t('develop.operatorParams.selectResource') }}
                    </el-button>
                  </div>
                  <ul
                    v-if="resourceValidationMessages(param).length"
                    class="resource-validation-errors"
                    role="alert"
                  >
                    <li v-for="message in resourceValidationMessages(param)" :key="message">
                      {{ message }}
                    </li>
                  </ul>

                  <el-form-item
                    v-if="resourceGeometryColumns(param).length > 0"
                    :label="t('develop.operatorParams.geometryColumn')"
                    class="geometry-column-field param-field"
                    :class="{ 'is-validation-target': highlightedParamName === resourceBindingGeometryColumnParam(param) }"
                    :data-param-name="resourceBindingGeometryColumnParam(param)"
                    :aria-invalid="validationMessageFor(resourceBindingGeometryColumnParam(param)) || highlightedParamName === resourceBindingGeometryColumnParam(param) ? 'true' : undefined"
                    :error="validationMessageFor(resourceBindingGeometryColumnParam(param))"
                  >
                    <el-select
                      v-model="formData[resourceBindingGeometryColumnParam(param)]"
                      :disabled="resourceGeometryColumns(param).length === 1"
                    >
                      <el-option
                        v-for="column in resourceGeometryColumns(param)"
                        :key="column"
                        :label="column"
                        :value="column"
                      />
                    </el-select>
                    <div class="field-hint">
                      {{ resourceGeometryColumns(param).length === 1
                        ? t('develop.operatorParams.geometryColumnDetected')
                        : t('develop.operatorParams.geometryColumnMultiple') }}
                    </div>
                  </el-form-item>

                  <el-form-item
                    v-if="isTargetResourcePicker(param)"
                    :label="targetNameLabel(param)"
                    class="target-name-field param-field"
                    :class="{ 'is-validation-target': highlightedParamName === resourceBindingNameParam(param) }"
                    :data-param-name="resourceBindingNameParam(param)"
                    :aria-invalid="validationMessageFor(resourceBindingNameParam(param)) || highlightedParamName === resourceBindingNameParam(param) ? 'true' : undefined"
                    :error="validationMessageFor(resourceBindingNameParam(param))"
                  >
                    <el-input
                      v-model="formData[resourceBindingNameParam(param)]"
                      :placeholder="targetNamePlaceholder(param)"
                    />
                  </el-form-item>

                  <div v-if="param.notes" class="help-text" style="margin-top: 12px">
                    <el-icon style="margin-right: 4px"><InfoFilled /></el-icon>
                    {{ param.notes }}
                  </div>
                </div>
              </template>

              <!-- 常规参数渲染 -->
              <el-form-item
                v-else
                :label="workflowParameterLabel(param, t)"
                :required="param.required"
                class="param-field"
                :class="{ 'is-validation-target': highlightedParamName === param.name }"
                :data-param-name="param.name"
                :aria-invalid="validationMessageFor(param.name) || highlightedParamName === param.name ? 'true' : undefined"
                :error="validationMessageFor(param.name)"
              >
                <template #label>
                  <div class="param-label">
                    <span>{{ workflowParameterLabel(param, t) }}</span>
                    <el-tooltip v-if="param.description" placement="top">
                      <template #content>{{ param.description }}</template>
                      <el-icon class="help-icon"><QuestionFilled /></el-icon>
                    </el-tooltip>
                  </div>
                </template>

                <!-- 根据参数类型渲染不同的输入组件 -->
                <template v-if="semanticCatalog && param.name === 'model_profile_id'">
                  <el-select v-model="formData.model_profile_id" filterable
                    :loading="selection.status === 'loading'" :disabled="!selection.choices.length"
                    :placeholder="t('develop.semantic.choose')">
                    <el-option v-if="formData.model_profile_id && !selection.selected" disabled :value="formData.model_profile_id"
                      :label="t(`develop.semantic.${selection.problem}`)" />
                    <el-option v-for="profile in selection.choices" :key="profile.id"
                      :label="profile.name" :value="profile.id" />
                  </el-select>
                  <span v-if="selection.problem && !formData.model_profile_id" class="field-hint" role="status">
                    {{ t(`develop.semantic.${selection.problem}`) }}
                  </span>
                  <el-button v-if="!['denied', 'loading'].includes(selection.status)"
                    link type="primary" @click="emit('refresh-profiles')">
                    {{ t('develop.semantic.refresh') }}
                  </el-button>
                  <div v-if="operator === 'prompt_segment'" class="field-hint">
                    {{ t(formData.target === 'building_instances' ? 'develop.semantic.buildingInstancesHint' : 'develop.semantic.promptHint') }}
                  </div>
                  <div v-if="operator === 'oriented_object_detect'" class="field-hint">
                    {{ t('develop.semantic.detectionHint') }}
                  </div>
                  <div v-else-if="operator === 'instance_segment'" class="field-hint">
                    {{ t('develop.semantic.instanceHint') }}
                  </div>
                  <div v-else-if="operator === 'building_review'" class="field-hint">
                    {{ t('develop.semantic.reviewHint') }}
                  </div>
                </template>
                <el-select v-else-if="semanticCatalog && param.name === 'target'" v-model="formData.target">
                  <el-option v-for="target in promptTargets(param.enum)" :key="target" :value="target"
                    :label="t(`develop.semantic.targets.${target}`)" />
                </el-select>
                <template v-else-if="semanticCatalog && ['partition_count', 'partition_index'].includes(param.name)">
                  <el-input-number v-model="formData[param.name]" :controls="false" />
                  <div class="field-hint">{{ t(param.name === 'partition_count' ? 'develop.semantic.countHint' : operator === 'oriented_object_detect' ? 'develop.semantic.partHint' : 'develop.semantic.segmentPartHint') }}</div>
                </template>
                <template v-else-if="semanticCatalog && param.name === 'window_m'">
                  <el-input-number v-model="formData.window_m" :controls="false"
                    :placeholder="t('develop.semantic.manualScale')" />
                  <div class="field-hint">{{ t('develop.semantic.windowHint') }}</div>
                </template>
                <span v-else-if="semanticCatalog && param.name === 'scale' && formData.window_m != null">
                  {{ t('develop.semantic.autoScale') }}
                </span>
                <el-select v-else-if="semanticCatalog && param.name === 'scale'"
                  :model-value="formData.scale ?? 1" @update:model-value="formData.scale = $event">
                  <el-option v-for="scale in semanticScales" :key="scale" :value="scale" :label="`${scale}×`" />
                </el-select>
                <template v-else-if="semanticCatalog && param.name === 'multi_view'">
                  <el-switch v-model="formData.multi_view" :aria-label="t('develop.semantic.multi_view')" />
                  <div class="field-hint">{{ t(operator === 'oriented_object_detect' ? 'develop.semantic.detectionMulti' : 'develop.semantic.multiViewHint', {
                    scale: formData.scale ?? 1, coarse: (formData.scale ?? 1) * 2
                  }) }}</div>
                </template>
                <template v-else-if="semanticCatalog && param.name === 'threshold'">
                  <el-input-number v-model="formData.threshold" :controls="false"
                    :placeholder="t('develop.semantic.modelDefault')" />
                  <div v-if="!validationMessageFor(param.name)" class="field-hint">{{ t(operator === 'oriented_object_detect' ? 'develop.semantic.detectionLimit' : 'develop.semantic.invalidThreshold') }}</div>
                </template>
                <component
                  v-else
                  :is="getComponentByType(param)"
                  :model-value="parameterInputValue(param)"
                  @update:model-value="value => { formData[param.name] = value }"
                  v-bind="getComponentProps(param)"
                  :placeholder="getPlaceholder(param)"
                  @change="onParamChange(param.name)"
                >
                  <!-- 渲染 enum 下拉选项 -->
                  <template v-if="param.enum && param.enum.length > 0">
                    <el-option
                      v-for="option in param.enum"
                      :key="option"
                      :label="workflowParameterValueLabel(param, option, t)"
                      :value="option"
                    />
                  </template>
                </component>
              </el-form-item>
            </template>
          </div>
        </section>

        <!-- 草稿操作 -->
        <el-form-item>
          <el-button @click="resetParams">{{ t('develop.operatorParams.reset') }}</el-button>
        </el-form-item>
      </el-form>
    </div>

    <el-dialog
      v-model="resourcePickerDialogVisible"
      :title="resourcePickerDialogTitle"
      width="min(760px, calc(100vw - 24px))"
      append-to-body
      destroy-on-close
      class="addp-dialog workflow-resource-picker-dialog"
      @opened="focusResourcePicker"
    >
      <div v-if="createDirectoriesLoading || createDirectories.length || createDirectoriesFailed" class="create-directory-picker">
        <el-select
          :model-value="selectedCreateDirectory"
          :aria-label="t('develop.operatorParams.createDirectories')"
          :placeholder="t('develop.operatorParams.createDirectories')"
          :loading="createDirectoriesLoading"
          @change="selectCreateDirectory"
        >
          <el-option v-for="entry in createDirectories" :key="entry.locator" :label="entry.label" :value="entry.locator" />
        </el-select>
        <el-alert v-if="createDirectoriesFailed" :title="t('develop.operatorParams.createDirectoriesFailed')" type="warning" :closable="false" />
      </div>
      <ResourceTreePicker
        v-if="resourcePickerDialogVisible && resourcePickerDialogParam"
        ref="resourcePickerRef"
        :multiple="Boolean(resourcePickerInputParam)"
        :api-base-url="resourcePickerDialogParam.ui_config?.api_base_url || '/api/v1/meta'"
        :engine-families="resourcePickerEngineFamilies(resourcePickerDialogParam)"
        :engine-filter="engine => isResourceEngineSupported(resourcePickerDialogParam, engine)"
        :engine-id="resourcePickerEngineId(resourcePickerDialogParam)"
        :mode="resourcePickerMode(resourcePickerDialogParam)"
        :node-filter="node => isResourcePickerVisibleNode(node, resourcePickerDialogParam)"
        :selectable-filter="(node, { engine }) => isResourcePickerNodeSelectable(node, resourcePickerDialogParam, engine)"
        :show-selection-summary="true"
        :engine-multiple="!isTargetResourcePicker(resourcePickerDialogParam)"
        :select-all-engines-by-default="!isTargetResourcePicker(resourcePickerDialogParam)"
        :search-selectable-only="true"
        :show-disabled-label="false"
        :show-count="false"
        tree-height="clamp(240px, 44vh, 420px)"
        :initial-locator="resourcePickerTreeInitialLocator"
        @update:model-value="selectTreeResource"
      />
      <template #footer>
        <el-button @click="resourcePickerDialogVisible = false">{{ t('develop.operatorParams.cancel') }}</el-button>
        <el-button type="primary"
          :disabled="resourcePickerInputParam ? !resourcePickerDraftSelection?.length : !resourcePickerDraftSelection"
          @click="confirmResourceSelection">
          {{ t('develop.operatorParams.confirm') }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, watch, computed, nextTick, onBeforeUnmount } from 'vue'
import { profileField, promptTargets, semanticScales, semanticSelection } from './useSemanticWorkflow'
import { useI18n } from 'vue-i18n'
import { QuestionFilled, InfoFilled, ArrowUp, ArrowDown, Delete } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { geometryColumnFactsFromSelection, parseLocatorSafe, ResourceTreePicker } from '@addp/common-frontend'
import { listMyCreateDirectories } from '@/api/engines'
import { useAuthStore } from '@/store/auth'
import { isWorkflowInputParameter, isWorkflowCollectionInput } from '@/utils/workflowInputBindings'
import { validationMessagesForParams } from '@/utils/workflowValidationIssues'
import { workflowResourcePresentation, workflowParameterLabel, workflowParameterValueLabel } from '@/utils/workflowParameterPresentation'
import {
  applyResourceBindingSelection,
  createDirectoryChoices,
  clearResourceBindingSelection,
  collectResourceBindingParams,
  getResourceBinding,
  isResourceDataTypeSupported,
  isResourceEngineSupported,
  isResourceFormatSupported,
  isTargetResourceBinding,
  resourceBindingInitialLocator,
  resourceBindingGeometryColumnParam,
  resourceBindingNameParam,
  resourceBindingTargetExtension,
  resourceBindingTargetNameKind
} from '@/utils/workflowResourceBindings'

const { t } = useI18n()
const authStore = useAuthStore()

const props = defineProps({
  nodeId: {
    type: String,
    default: ''
  },
  operator: {
    type: String,
    default: ''
  },
  publicParameters: {
    type: Array,
    default: () => []
  },
  initialParams: {
    type: Object,
    default: () => ({})
  },
  validationIssues: {
    type: Array,
    default: () => []
  },
  inputConnections: {
    type: Array,
    default: () => []
  },
  inputConnectionOptions: {
    type: Array,
    default: () => []
  },
  semanticCatalog: { type: Object, default: null },
  resourceInputOperator: {
    type: Object,
    default: null
  },
  resourceEnginesById: {
    type: Object,
    default: () => ({})
  }
})

const emit = defineEmits(['update', 'update-connection', 'add-resource-inputs', 'refresh-profiles'])

const formData = ref({})
const panelRef = ref(null)
const resourcePickerRef = ref(null)
const highlightedParamName = ref('')
const resourcePickerDialogVisible = ref(false)
const resourcePickerDialogParam = ref(null)
const resourcePickerInputParam = ref('')
const resourcePickerDraftSelection = ref(null)
const createDirectories = ref([])
const createDirectoriesLoading = ref(false)
const createDirectoriesFailed = ref(false)
const selectedCreateDirectory = ref('')
let createDirectoryRequest = 0
const resourcePickerDialogTitle = computed(() => {
  if (resourcePickerInputParam.value) return t('develop.operatorParams.selectImages')
  const name = resourcePickerDialogParam.value?.display_name || resourcePickerDialogParam.value?.name
  return name
    ? t('develop.operatorParams.resourceDialogTitle', { name })
    : t('develop.operatorParams.dataSourceSelect')
})
const resourceGeometryColumnsByParam = ref({})
// 节点切换时冻结重置基线；父组件会回写当前参数，不能再把回写值当作基线。
const resetBaseline = ref({})
let syncingFromProps = false
let highlightTimer = null

const inputParameters = computed(() => props.publicParameters.filter(isWorkflowInputParameter))

// 使用工作流引擎返回的结构化参数定义。
const effectiveParameters = computed(() => {
  let params = props.publicParameters

  // 过滤掉由工作流连线自动传递的输入参数。
  params = params.filter(p => !isWorkflowInputParameter(p))
  // ResourceLocator 身份字段由资源选择器维护，不渲染为普通文本框。
  params = params.filter(p => p.param_type !== 'resource')
  const managedParams = new Set(props.publicParameters
    .filter(p => p.ui_type === 'resource_tree_picker')
    .map(resourceBindingGeometryColumnParam)
    .filter(Boolean))
  params = params.filter(p => !managedParams.has(p.name))

  // 根据 show_when 条件过滤参数
  params = params.filter(p => {
    // 没有 show_when 条件的参数继续检查
    if (p.show_when) {
      // 检查 show_when 条件
      for (const [dependParam, expectedValue] of Object.entries(p.show_when)) {
        const currentValue = formData.value[dependParam]

        // 如果期望值是数组，检查当前值是否在数组中
        if (Array.isArray(expectedValue)) {
          if (!expectedValue.includes(currentValue)) {
            return false
          }
        } else {
          // 单个值比较
          if (currentValue !== expectedValue) {
            return false
          }
        }
      }
    }

    return true
  })

  if (props.semanticCatalog) {
    return params.map(param => ['model_profile_id', 'target', 'scale', 'threshold', 'multi_view', 'window_m', 'partition_count', 'partition_index'].includes(param.name)
      ? { ...param, display_name: t(`develop.semantic.${profileField(props.operator, param.name)}`) } : param)
  }
  return params
})

const selection = computed(() => props.semanticCatalog &&
  semanticSelection(props.semanticCatalog, props.operator, formData.value.model_profile_id))

// 构建参数依赖关系映射
const dependencyMap = computed(() => {
  const deps = {}
  effectiveParameters.value.forEach(param => {
    if (param.depends_on) {
      if (!deps[param.depends_on]) {
        deps[param.depends_on] = []
      }
      deps[param.depends_on].push(param.name)
    }
  })
  return deps
})

function inputConnectionOptionsFor(targetParam) {
  return props.inputConnectionOptions.filter(option => option.targetParam === targetParam)
}

function inputConnectionKey(targetParam) {
  const connection = props.inputConnections.find(item => item.targetParam === targetParam)
  return connection ? JSON.stringify([connection.sourceId, connection.sourcePort || 'default']) : ''
}

function connectionKey(connection) {
  return JSON.stringify([connection.sourceId, connection.sourcePort || 'default'])
}

function collectionInputConnections(parameter) {
  return props.inputConnections.filter(item => item.targetParam === parameter.name)
    .sort((a, b) => (a.targetIndex ?? 0) - (b.targetIndex ?? 0))
}

function availableCollectionInputs(parameter) {
  const selected = new Set(collectionInputConnections(parameter).map(connectionKey))
  return inputConnectionOptionsFor(parameter.name).filter(option => !selected.has(connectionKey(option)))
}

function setCollectionInputs(parameter, connections) {
  emit('update-connection', { nodeId: props.nodeId, targetParam: parameter.name,
    connections: connections.map(({ sourceId, sourcePort }) => ({ sourceId, sourcePort })) })
}

function addCollectionInput(parameter, key) {
  const option = availableCollectionInputs(parameter).find(option => option.key === key && !option.disabled)
  if (option) setCollectionInputs(parameter, [...collectionInputConnections(parameter), option])
}

function moveCollectionInput(parameter, index, offset) {
  const connections = collectionInputConnections(parameter)
  const other = index + offset
  if (other < 0 || other >= connections.length) return
  ;[connections[index], connections[other]] = [connections[other], connections[index]]
  setCollectionInputs(parameter, connections)
}

function inputConnectionOptionLabel(option) {
  const nodeLabel = option.sourceLabel === option.sourceId
    ? option.sourceLabel
    : `${option.sourceLabel} (${option.sourceId})`
  return option.sourcePort && option.sourcePort !== 'default'
    ? `${nodeLabel} / ${option.sourcePortLabel || option.sourcePort}`
    : nodeLabel
}

function inputConnectionPlaceholder(targetParam) {
  return inputConnectionOptionsFor(targetParam).length
    ? t('develop.operatorParams.selectInputConnection')
    : t('develop.operatorParams.noCompatibleOutputs')
}

function changeInputConnection(targetParam, optionKey) {
  const option = props.inputConnectionOptions.find(item => item.key === optionKey && item.targetParam === targetParam)
  emit('update-connection', {
    nodeId: props.nodeId,
    targetParam,
    sourceId: option?.sourceId || '',
    sourcePort: option?.sourcePort || 'default'
  })
}

// 监听节点变化，建立新的重置基线。
watch([() => props.operator, () => props.nodeId], () => {
  clearParamHighlight()
  resetBaseline.value = { ...props.initialParams }
  syncingFromProps = true
  formData.value = { ...props.initialParams }
  nextTick(() => {
    syncingFromProps = false
  })
}, { immediate: true })

watch(() => props.nodeId, clearParamHighlight)

watch(formData, () => {
  if (!syncingFromProps) {
    emit('update', {
      nodeId: props.nodeId,
      params: buildDraftParams()
    })
  }
}, { deep: true })

// 根据参数元数据选择组件类型
const getComponentByType = (param) => {
  // 1. 检查 enum (下拉选择)
  if (param.enum && param.enum.length > 0) return 'el-select'

  // 2. 根据 type 选择基础组件
  if (param.type === 'integer' || param.type === 'float' || param.type === 'number') {
    return 'el-input-number'
  }
  if (param.type === 'boolean') return 'el-switch'

  // 3. 默认文本输入
  return 'el-input'
}

// 获取组件的 props
const getComponentProps = (param) => {
  const props = {}

  if (['array', 'object', 'json'].includes(String(param.type || param.data_type || '').trim().toLowerCase())) {
    props.type = 'textarea'
    props.rows = 3
  }

  // enum 类型的下拉选择
  if (param.enum && param.enum.length > 0) {
    // el-select 会在模板中自动渲染 options
  }

  // el-input-number 的 props
  if (param.type === 'integer') {
    props.step = 1
    props.precision = 0
  } else if (param.type === 'float' || param.type === 'number') {
    props.step = 0.01
    props.precision = 2
  }

  // 数值范围
  if (param.min !== undefined) props.min = param.min
  if (param.max !== undefined) props.max = param.max

  return props
}

// 获取 placeholder
const getPlaceholder = (param) => {
  if (param.default !== undefined && param.default !== null) {
    return t('develop.operatorParams.defaultValue', {
      value: param.name === 'write_mode' ? workflowParameterValueLabel(param, param.default, t) : param.default
    })
  }
  return t('develop.operatorParams.inputPlaceholder', { name: workflowParameterLabel(param, t) })
}

// 参数变更处理(级联清空逻辑)
const onParamChange = (paramName) => {
  // 清空所有依赖此参数的子参数
  if (dependencyMap.value[paramName]) {
    dependencyMap.value[paramName].forEach(depParam => {
      formData.value[depParam] = null
    })
  }
}

const resourcePickerMode = (param) => {
  return isTargetResourcePicker(param) ? 'node' : 'item'
}

const resourcePickerEngineFamilies = (param) => {
  if (Array.isArray(param.ui_config?.engine_families)) {
    return param.ui_config.engine_families
  }
  const selectableTypes = [
    ...(param.ui_config?.selectable_node_types || []),
    ...(param.ui_config?.selectable_parent_node_types || [])
  ].map(type => String(type).toLowerCase())
  if (selectableTypes.some(type => ['file', 'object', 'root', 'directory', 'dir', 'bucket', 'prefix'].includes(type))) {
    return ['file', 'object']
  }
  return ['tabular', 'dynamic_schema']
}

const isTargetResourcePicker = (param) => {
  return isTargetResourceBinding(param)
}

const resourcePickerInitialLocator = (param) => {
  return resourceBindingInitialLocator(param, formData.value)
}

const resourcePickerTreeInitialLocator = computed(() => {
  if (resourcePickerInputParam.value || createDirectoriesLoading.value) return ''
  const locator = resourcePickerInitialLocator(resourcePickerDialogParam.value)
  return createDirectories.value.some(entry => entry.locator === locator) ? '' : locator
})

const resourcePickerEngineId = (param) => {
  return null
}

const isResourcePickerNodeSelectable = (node, param, engine) => {
  if (!isResourceEngineSupported(param, engine)) return false
  if (isTargetResourcePicker(param)) {
    const selectableTypes = param.ui_config?.selectable_parent_node_types || ['schema', 'database']
    return selectableTypes.includes(node?.type)
  }
  const selectableTypes = param.ui_config?.selectable_node_types || ['table']
  return selectableTypes.includes(node?.type) && isResourceFormatSupported(param, node) && isResourceDataTypeSupported(param, node)
}

const isResourcePickerVisibleNode = (node, param) => {
  if (isTargetResourcePicker(param)) {
    return ['engine', 'schema', 'database', 'bucket', 'directory', 'dir', 'prefix', 'root', 'service', 'server', 'table', 'object', 'file'].includes(String(node?.type || '').toLowerCase())
  }
  const nodeType = String(node?.type || '').toLowerCase()
  const visible = ['engine', 'schema', 'database', 'bucket', 'directory', 'dir', 'prefix', 'root', 'service', 'server', 'table', 'collection', 'object', 'file'].includes(nodeType)
  return visible && isResourceFormatSupported(param, node) && isResourceDataTypeSupported(param, node)
}

const targetNameLabel = (param) => resourceBindingTargetNameKind(param) === 'dataset'
  ? t('develop.operatorParams.targetDatasetName')
  : resourceBindingTargetNameKind(param) === 'directory'
    ? t('develop.operatorParams.targetDirectoryName')
    : t('develop.operatorParams.targetFileName')

const targetNamePlaceholder = (param) => {
  if (resourceBindingTargetNameKind(param) === 'directory') return t('develop.operatorParams.targetDirectoryNamePlaceholder')
  const extension = resourceBindingTargetExtension(param)
  return extension
    ? t('develop.operatorParams.targetFileNameWithExtensionPlaceholder', { extension })
    : t('develop.operatorParams.targetDatasetNamePlaceholder')
}

const resourcePickerCurrentLocator = (param) => resourcePickerInitialLocator(param)

const resourcePickerCurrentPresentation = (param) => workflowResourcePresentation(
  param,
  formData.value,
  props.resourceEnginesById
)

const resourceGeometryColumns = (param) => {
  const detected = resourceGeometryColumnsByParam.value[param.name] || []
  if (detected.length > 0) return detected
  const geometryParam = resourceBindingGeometryColumnParam(param)
  const savedValue = geometryParam ? formData.value[geometryParam] : ''
  return savedValue ? [savedValue] : []
}

function resetCreateDirectories() {
  createDirectoryRequest++
  selectedCreateDirectory.value = ''
  createDirectories.value = []
  createDirectoriesLoading.value = false
  createDirectoriesFailed.value = false
}

function selectTreeResource(selection) {
  if (!selection && selectedCreateDirectory.value) return
  selectedCreateDirectory.value = ''
  resourcePickerDraftSelection.value = selection
}

function selectCreateDirectory(locator) {
  const directory = createDirectories.value.find(entry => entry.locator === locator)
  if (!directory) return
  selectedCreateDirectory.value = locator
  resourcePickerDraftSelection.value = { identity: { locator }, type: 'directory', display: { label: directory.label } }
}

async function loadCreateDirectories(param) {
  const required = param.ui_config?.create_directory_params
  if (!required || !authStore.hasPermission('develop.data_write.execute') ||
    !Object.entries(required).every(([name, expected]) =>
      (formData.value[name] ?? props.publicParameters.find(parameter => parameter.name === name)?.default) === expected)) return

  const request = createDirectoryRequest
  createDirectoriesLoading.value = true
  try {
    const response = await listMyCreateDirectories()
    if (request !== createDirectoryRequest) return
    createDirectories.value = createDirectoryChoices(response, Date.now())
  } catch {
    if (request === createDirectoryRequest) createDirectoriesFailed.value = true
  } finally {
    if (request === createDirectoryRequest) createDirectoriesLoading.value = false
  }
}

const openResourcePicker = (param) => {
  resetCreateDirectories()
  resourcePickerInputParam.value = ''
  resourcePickerDialogParam.value = param
  resourcePickerDraftSelection.value = null
  resourcePickerDialogVisible.value = true
  void loadCreateDirectories(param)
}

const openInputResourcePicker = (param) => {
  const source = props.resourceInputOperator?.public_parameters?.find(parameter => (
    parameter.ui_type === 'resource_tree_picker' && getResourceBinding(parameter)?.mode === 'existing'
  ))
  if (!source) return
  resetCreateDirectories()
  resourcePickerDialogParam.value = source
  resourcePickerInputParam.value = param.name
  resourcePickerDraftSelection.value = []
  resourcePickerDialogVisible.value = true
}

const focusResourcePicker = () => {
  resourcePickerRef.value?.focus?.()
}

const confirmResourceSelection = () => {
  if (!resourcePickerDialogParam.value || !resourcePickerDraftSelection.value) return
  if (resourcePickerInputParam.value) {
    if (!resourcePickerDraftSelection.value.length) return
    emit('add-resource-inputs', {
      nodeId: props.nodeId,
      targetParam: resourcePickerInputParam.value,
      operator: props.resourceInputOperator,
      selections: resourcePickerDraftSelection.value
    })
    resourcePickerDialogVisible.value = false
    return
  }
  const geometryParam = resourceBindingGeometryColumnParam(resourcePickerDialogParam.value)
  if (geometryParam) {
    const facts = geometryColumnFactsFromSelection(resourcePickerDraftSelection.value)
    resourceGeometryColumnsByParam.value = {
      ...resourceGeometryColumnsByParam.value,
      [resourcePickerDialogParam.value.name]: facts.columns
    }
    formData.value[geometryParam] = facts.selected || null
  }
  resourcePickerDialogVisible.value = false
  handleResourceSelection(resourcePickerDraftSelection.value, resourcePickerDialogParam.value)
}

// 处理资源树选择器的选择结果
const handleResourceSelection = (selection, param) => {
  if (!selection) {
    formData.value = clearResourceBindingSelection(param, formData.value)
    return
  }

  const locator = selection.identity?.locator
  const resourceType = parseLocatorSafe(locator).type || selection.type
  formData.value = applyResourceBindingSelection(param, formData.value, locator, resourceType)

  console.log('[OperatorParamsPanel] 数据源选择:', selection)
  ElMessage.success(t('develop.operatorParams.dataSourceSelected', { name: selection.display?.label || resourceLabelFromLocator(locator) }))
}

const resourceLabelFromLocator = (locator) => {
  const parsed = parseLocatorSafe(locator)
  return parsed.path?.[parsed.path.length - 1] || locator || ''
}

const buildDraftParams = () => {
  const visibleResourceParameters = effectiveParameters.value.filter(param => param.ui_type === 'resource_tree_picker')
  const cleanedParams = {}

  effectiveParameters.value.forEach(param => {
    if (param.type === 'ui' || param.type === 'input' || param.param_type === 'input' || param.param_type === 'resource') {
      return
    }

    const paramName = param.name
    if (props.semanticCatalog && props.operator === 'oriented_object_detect' &&
        paramName === 'scale' && formData.value.window_m != null) return
    const paramValue = formData.value[paramName]

    // 如果有值，使用实际值；否则使用默认值
    if (paramValue !== undefined && paramValue !== null && paramValue !== '') {
      cleanedParams[paramName] = normalizeParamValue(param, paramValue)
    } else if (param.default !== undefined && param.default !== null) {
      cleanedParams[paramName] = param.default
    }
  })

  Object.assign(cleanedParams, collectResourceBindingParams(visibleResourceParameters, formData.value))
  return cleanedParams
}

// 结构化参数以 JSON 文本编辑，提交时还原数据类型。
function parameterInputValue(param) {
  const value = formData.value[param.name]
  const dataType = String(param.type || param.data_type || '').trim().toLowerCase()
  if (['array', 'object', 'json'].includes(dataType) && value !== null && typeof value === 'object') {
    return JSON.stringify(value)
  }
  return value
}

function normalizeParamValue(param, value) {
  const dataType = String(param.type || param.data_type || '').trim().toLowerCase()
  if (!['array', 'object', 'json'].includes(dataType) || typeof value !== 'string') return value

  try {
    const parsed = JSON.parse(value)
    if (dataType === 'array' && !Array.isArray(parsed)) return value
    if (dataType === 'object' && (parsed === null || Array.isArray(parsed) || typeof parsed !== 'object')) return value
    if (dataType === 'json' && (parsed === null || typeof parsed !== 'object')) return value
    return parsed
  } catch {
    return value
  }
}

// 重置参数
const resetParams = () => {
  formData.value = { ...resetBaseline.value }
  ElMessage.info(t('develop.operatorParams.resetSuccess'))
}

async function focusParam(paramName) {
  if (!paramName) return false
  await nextTick()

  let targetName = paramName
  let target = findParamElement(targetName)
  if (!target) {
    const resourceParameter = effectiveParameters.value.find(param => (
      param.ui_type === 'resource_tree_picker' && resourceBindingFieldNames(param).includes(paramName)
    ))
    targetName = resourceParameter?.name || ''
    target = findParamElement(targetName)
  }
  if (!target) return false

  highlightedParamName.value = targetName
  await nextTick()
  target.scrollIntoView({ behavior: 'smooth', block: 'center' })
  const focusable = target.querySelector(
    'input:not([disabled]), textarea:not([disabled]), button:not([disabled]), [tabindex]:not([tabindex="-1"])'
  )
  focusable?.focus({ preventScroll: true })

  clearTimeout(highlightTimer)
  highlightTimer = setTimeout(() => {
    if (highlightedParamName.value === targetName) highlightedParamName.value = ''
  }, 2400)
  return true
}

function findParamElement(paramName) {
  if (!paramName || !panelRef.value) return null
  return [...panelRef.value.querySelectorAll('[data-param-name]')]
    .find(element => element.dataset.paramName === paramName) || null
}

function resourceBindingFieldNames(param) {
  const binding = getResourceBinding(param) || {}
  return [
    binding.locator_param,
    binding.parent_locator_param,
    binding.name_param,
    binding.type_param,
    binding.geometry_column_param
  ].filter(Boolean)
}

function validationMessageFor(paramName) {
  return validationMessagesForParams(props.validationIssues, [paramName])[0] || ''
}

function resourceValidationMessages(param) {
  const binding = getResourceBinding(param) || {}
  const fieldNames = [
    param.name,
    binding.locator_param,
    binding.parent_locator_param,
    binding.type_param
  ]
  if (resourceGeometryColumns(param).length === 0) fieldNames.push(binding.geometry_column_param)
  return validationMessagesForParams(props.validationIssues, fieldNames)
}

function clearParamHighlight() {
  clearTimeout(highlightTimer)
  highlightedParamName.value = ''
}

watch(resourcePickerDialogVisible, visible => {
  if (!visible) resetCreateDirectories()
})
onBeforeUnmount(() => {
  resetCreateDirectories()
  clearParamHighlight()
})

defineExpose({ focusParam })
</script>

<style scoped>
.create-directory-picker {
  display: grid;
  gap: 8px;
  margin-bottom: 12px;
}

.ordered-input-list {
  width: 100%;
  margin: 0 0 8px;
  padding: 0;
  list-style: none;
}
.ordered-input-list li {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 6px;
}
.ordered-input-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ordered-input-list .el-button + .el-button {
  margin-left: 0;
}
.operator-params-panel {
  height: 100%;
  overflow-y: auto;
  padding: 16px;
}

.empty-state {
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
}

.params-form {
  height: 100%;
}

.param-field.is-validation-target {
  outline: 2px solid var(--el-color-danger);
  outline-offset: 3px;
  border-radius: 4px;
}

.resource-validation-errors {
  margin: 8px 0 0;
  padding: 0;
  color: var(--el-color-danger);
  font-size: 12px;
  line-height: 1.5;
  list-style: none;
}

.section {
  margin-bottom: 24px;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--addp-border-color);
}

.section:last-child {
  border-bottom: none;
}

.section-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--addp-text-primary);
  margin: 0;
  display: flex;
  align-items: center;
}

.section-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}

.node-summary {
  margin: 0;
  padding: 12px;
  border: 1px solid var(--addp-border-color);
  border-radius: 6px;
  background: var(--addp-bg-secondary);
}

.node-summary-row {
  display: grid;
  grid-template-columns: 72px minmax(0, 1fr);
  gap: 12px;
  padding: 6px 0;
}

.node-summary-row dt {
  color: var(--addp-text-secondary);
  font-size: 12px;
}

.node-summary-row dd {
  margin: 0;
  overflow: hidden;
  color: var(--addp-text-primary);
  font-size: 13px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.geometry-column-field {
  margin-top: 16px;
}

.geometry-column-field :deep(.el-select) {
  width: 100%;
}

.input-connection-field :deep(.el-select) {
  width: 100%;
}

.field-hint {
  margin-top: 6px;
  color: var(--addp-text-secondary);
  font-size: 12px;
  line-height: 1.5;
}

.section-title::before {
  content: '';
  display: inline-block;
  width: 4px;
  height: 14px;
  background: var(--el-color-primary);
  margin-right: 8px;
  border-radius: 2px;
}

.param-label {
  display: flex;
  align-items: center;
  gap: 6px;
}

.help-icon {
  color: var(--addp-text-tertiary);
  cursor: help;
  font-size: 14px;
}

.help-icon:hover {
  color: var(--el-color-primary);
}

.data-source-section {
  margin-bottom: 24px;
  padding: 16px;
  background: var(--addp-bg-secondary);
  border-radius: 8px;
}

.resource-selection-card {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px;
  border: 1px solid var(--addp-border-color);
  border-radius: 6px;
  background: var(--addp-bg-primary);
}

.resource-selection-content {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.resource-selection-label {
  color: var(--addp-text-secondary);
  font-size: 12px;
}

.resource-selection-value {
  display: grid;
  gap: 2px;
  min-width: 0;
  color: var(--addp-text-primary);
  font-size: 13px;
}

.resource-selection-name {
  overflow: hidden;
  font-weight: 600;
  font-size: 15px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.resource-selection-context {
  color: var(--addp-text-secondary);
  font-size: 12px;
  overflow-wrap: anywhere;
}

.subsection-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--addp-text-primary);
  margin: 0 0 8px 0;
}

.subsection-description {
  font-size: 13px;
  color: var(--addp-text-secondary);
  margin: 0 0 16px 0;
  line-height: 1.5;
}

/* 自定义滚动条 */
.operator-params-panel::-webkit-scrollbar {
  width: 6px;
}

.operator-params-panel::-webkit-scrollbar-track {
  background: var(--addp-bg-secondary);
  border-radius: 3px;
}

.operator-params-panel::-webkit-scrollbar-thumb {
  background: var(--addp-border-secondary);
  border-radius: 3px;
}

.operator-params-panel::-webkit-scrollbar-thumb:hover {
  background: var(--addp-text-tertiary);
}
</style>

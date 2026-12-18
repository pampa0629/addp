<template>
  <ContainerPreview class="grid-container-preview" :children="children" :selected-child-key="selectedName" :selector-label="t('gridPreview.variable')" @child-change="selectVariable">
    <template v-if="$slots['variable-actions']" #child-actions="{ child }">
      <slot name="variable-actions" :child="child" />
    </template>
    <template #child-details="{ child }">
      <slot name="message-preview" :child="child" />
      <div class="grid-details" data-testid="grid-variable-details">
        <el-descriptions border size="small" :column="2">
          <el-descriptions-item :label="t('gridPreview.type')">{{ child.native?.type }}</el-descriptions-item>
          <el-descriptions-item :label="t('gridPreview.dimensions')">{{ child.native?.dimensions?.map(d => `${d.name} [${d.size}]`).join(' × ') }}</el-descriptions-item>
          <el-descriptions-item v-if="child.native?.preview" :label="t('gridPreview.recommendedView')">{{ t(`gridPreview.views.${child.native.preview.view}`) }}</el-descriptions-item>
          <el-descriptions-item v-if="child.native?.preview" :label="t('gridPreview.coordinateRoles')">{{ child.native.preview.axis_roles.map(role => t('gridPreview.roles.' + role)).join(' × ') }}</el-descriptions-item>
          <el-descriptions-item v-if="child.native?.grid" :label="t('gridPreview.grid')"><span data-testid="grid-native-transform">{{ child.native.grid.transform?.join(', ') }}</span></el-descriptions-item>
          <el-descriptions-item v-for="(attribute, key) in child.native?.attributes" :key="key" :label="key">{{ attribute.values?.join(', ') }}</el-descriptions-item>
        </el-descriptions>
      </div>
    </template>
    <template #child-preview="{ child }">
      <slot v-if="alternateChild === child.name" name="alternate-preview" :child="child" />
      <template v-else-if="child.native?.slice_supported">
        <el-form class="grid-controls" inline @submit.prevent="read()">
          <template v-if="sourceVersion && canNameAxes">
            <el-form-item v-for="(axis, side) in axes" :key="side" :label="t(side ? 'gridPreview.columnAxis' : 'gridPreview.rowAxis')">
              <select :aria-label="t(side ? 'gridPreview.columnAxis' : 'gridPreview.rowAxis')" :value="axis" @change="changeAxis(side, $event.target.value)">
                <option v-for="dim in child.native.dimensions" :key="dim.name" :value="dim.name">{{ dim.name }}</option>
              </select>
            </el-form-item>
          </template>
          <el-form-item v-for="(dimension, index) in plane.fixed" :key="dimension.name" :label="dimension.name">
            <el-input-number v-model="indices[index]" :min="0" :max="indexLimit(dimension.size)" :precision="0" @change="save()" :aria-label="dimension.name" />
          </el-form-item>
          <el-form-item v-for="key in ['x', 'y', 'width', 'height']" :key="key" :label="t(`gridPreview.${key}`)">
            <el-input-number v-model="window[key]" :min="key === 'x' || key === 'y' ? 0 : 1" :precision="0" @change="save()" :aria-label="t(`gridPreview.${key}`)" />
          </el-form-item>
          <template v-if="sourceVersion">
            <el-form-item :label="t('gridPreview.palette')">
              <select v-model="palette" :aria-label="t('gridPreview.palette')" @change="save()">
                <option value="sequential">{{ t('gridPreview.sequential') }}</option><option value="diverging">{{ t('gridPreview.diverging') }}</option>
              </select>
            </el-form-item>
            <el-form-item :label="t('gridPreview.opacity')">
              <input v-model.number="opacity" type="range" min="0" max="100" :aria-label="t('gridPreview.opacity')" @change="save()" /> {{ opacity }}%
            </el-form-item>
          </template>
          <el-button type="primary" :disabled="!selectionValid" :loading="loading" data-testid="read-grid-slice" @click="read()">{{ t('gridPreview.read') }}</el-button>
        </el-form>
        <el-alert :title="t(`gridPreview.${valueModeKey}`)" type="info" :closable="false" show-icon />
        <el-alert v-if="error" :title="error" type="error" :closable="false" role="alert" />
        <template v-if="slice">
          <div class="grid-window" data-testid="grid-slice-result">
            <table>
              <thead><tr><th></th><th v-for="(_, x) in slice.values[0]" :key="x">{{ slice.selection.x + x }}</th></tr></thead>
              <tbody><tr v-for="(row, y) in slice.values" :key="y"><th>{{ slice.selection.y + y }}</th>
                <td v-for="(value, x) in row" :key="x" :data-valid="slice.valid[y][x]" :data-raw="value" :style="cellStyle(value, slice.valid[y][x])" :title="value">{{ slice.valid[y][x] ? value : t('gridPreview.missing') }}</td>
              </tr></tbody>
            </table>
          </div>
          <slot v-if="slice.spatial" name="spatial" :spatial="slice.spatial" />
          <el-text v-else-if="!child.native?.map_profile || !$slots['message-preview']" type="info" data-testid="grid-no-location">{{ t(child.native?.grid ? 'gridPreview.noMapPreview' : 'gridPreview.noLocation') }}</el-text>
        </template>
      </template>
      <el-empty v-else :description="t('gridPreview.unsupportedVariable')" />
    </template>
  </ContainerPreview>
</template>

<script setup>
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ContainerPreview from './ContainerPreview.vue'
import { gridColorValues, gridWindowLimit, gridValueModeKey, sliceDimensions, validateGridSelection } from '../../utils/gridSlice.js'
const props = defineProps({ variables: { type: Array, required: true }, loadSlice: { type: Function, required: true }, sourceVersion: String, viewState: Object, alternateChild: String })
const emit = defineEmits(['view-state-change'])
const axes = ref([])
const palette = ref('sequential')
const opacity = ref(100)
const { t } = useI18n()
const selectedName = ref('')
const indices = ref([])
const window = reactive({ x: 0, y: 0, width: 1, height: 1 })
const slice = ref(null)
const error = ref('')
const loading = ref(false)
let request = null
let sequence = 0
const children = computed(() => props.variables.map(variable => ({ key: variable.name, name: variable.name, native: variable })))
const variable = computed(() => props.variables.find(item => item.name === selectedName.value))
const dimensions = computed(() => variable.value?.dimensions || [])
const canNameAxes = computed(() => dimensions.value.length >= 2 && new Set(dimensions.value.map(d => d.name)).size === dimensions.value.length)
const namedAxes = computed(() => props.sourceVersion && canNameAxes.value && axes.value.length === 2 ? axes.value : undefined)
const plane = computed(() => sliceDimensions(dimensions.value, namedAxes.value) || sliceDimensions(dimensions.value))
const selection = computed(() => ({ variable: selectedName.value, indices: [...indices.value], ...(namedAxes.value && { axes: [...namedAxes.value] }), ...window }))
const valueModeKey = computed(() => gridValueModeKey(variable.value?.value_mode))
const selectionValid = computed(() => Boolean(valueModeKey.value) && validateGridSelection(variable.value, selection.value))
const indexLimit = size => Number(BigInt(size) - 1n > BigInt(Number.MAX_SAFE_INTEGER) ? BigInt(Number.MAX_SAFE_INTEGER) : BigInt(size) - 1n)
function clear() { sequence++; request?.abort(); slice.value = null; error.value = ''; loading.value = false }
function resetWindow() {
  clear()
  indices.value = plane.value.fixed.map(() => 0)
  Object.assign(window, { x: 0, y: 0, width: Math.min(64, gridWindowLimit(plane.value.column?.size)), height: Math.min(64, gridWindowLimit(plane.value.row?.size)) })
}
function selectVariable(child, persist = true) {
  selectedName.value = child.name
  const profile = variable.value?.preview
  const horizontal = ['geographic_map', 'mantle_sections'].includes(profile?.view)
  axes.value = horizontal
    ? ['latitude', 'longitude'].map(role => dimensions.value[profile.axis_roles.indexOf(role)].name)
    : dimensions.value.slice(-2).map(d => d.name)
  resetWindow()
  if (persist) save()
}
function changeAxis(side, name) {
  const next = [...axes.value]
  if (next[1 - side] === name) next[1 - side] = next[side]
  next[side] = name
  axes.value = next
  resetWindow()
  save()
}
function save() {
  if (props.sourceVersion && selectionValid.value) emit('view-state-change', {
    source_version: props.sourceVersion, selection: selection.value, palette: palette.value, opacity: opacity.value, show_slice: Boolean(slice.value)
  })
}
watch(() => props.variables, () => {
  const state = props.viewState
  const candidate = props.variables.find(v => v.name === state?.selection?.variable)
  const restore = props.sourceVersion && props.sourceVersion === state?.source_version && validateGridSelection(candidate, state?.selection)
  const globe = props.variables.find(v => v.name === props.alternateChild)
  const initial = globe || (restore && candidate) || props.variables.find(v => v.preview) || props.variables.find(v => v.slice_supported) || props.variables[0]
  selectVariable({ name: initial?.name || '' }, false)
  palette.value = restore && state.palette === 'diverging' ? 'diverging' : 'sequential'
  opacity.value = restore && Number.isInteger(state.opacity) && state.opacity >= 0 && state.opacity <= 100 ? state.opacity : 100
  if (restore && initial === candidate) {
    const { axes: savedAxes, indices: fixed, x, y, width, height } = state.selection
    if (savedAxes) axes.value = [...savedAxes]
    indices.value = [...fixed]
    Object.assign(window, { x, y, width, height })
    if (!globe && state.show_slice === true) read(true)
  }
}, { immediate: true })
// Any changed selection invalidates the visible old slice, including during I/O.
watch(selection, clear, { flush: 'sync' })
async function read(restoring = false) {
  if (!selectionValid.value) return
  clear(); const current = sequence; request = new AbortController(); loading.value = true
  try {
    const result = await props.loadSlice(selection.value, request.signal)
    if (current === sequence) {
      if (result.value_mode !== variable.value?.value_mode) throw new Error(t('gridPreview.failed'))
      slice.value = result
      if (!restoring) save()
    }
  } catch (failure) {
    if (current === sequence && !request.signal.aborted) error.value = failure?.response?.data?.error || failure?.message || t('gridPreview.failed')
  } finally { if (current === sequence) loading.value = false }
}
const colorValues = computed(() => slice.value ? gridColorValues(slice.value.values, slice.value.valid) : [])
const colorRange = computed(() => [Math.min(...colorValues.value), Math.max(...colorValues.value)])
function cellStyle(text, valid) {
  if (!valid || !gridColorValues([[text]], [[true]]).length || !colorValues.value.length) return {}
  const [low, high] = colorRange.value
  const percent = high === low || !Number.isFinite(high - low) ? 20 : 10 + Math.round((Number(text) - low) / (high - low) * 60)
  const value = Number(text)
  const diverging = palette.value === 'diverging'
  const color = diverging && value > 0 ? 'var(--el-color-danger)' : 'var(--el-color-primary)'
  const strength = diverging ? Math.abs(value) / (Math.max(Math.abs(low), Math.abs(high)) || 1) * 70 : percent
  return { background: `color-mix(in srgb, ${color} ${strength * opacity.value / 100}%, var(--el-bg-color))` }
}
onBeforeUnmount(clear)
</script>

<style scoped>
.grid-container-preview :deep(.container-body) { overflow: auto; }
.grid-container-preview :deep(.container-body > *) { flex-shrink: 0; }
.grid-container-preview :deep(.child-preview) { flex: 0 0 auto; overflow: visible; }
.grid-container-preview :deep(.child-preview:has(> :only-child)) { flex-grow: 1; }
.grid-container-preview :deep(.child-preview > *) { flex-shrink: 0; }
.grid-details { margin-bottom: 12px; overflow-wrap: anywhere; }
.grid-controls { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 12px; }
.grid-window { max-height: 480px; overflow: auto; margin: 12px 0; }
table { border-collapse: collapse; font-variant-numeric: tabular-nums; white-space: nowrap; }
th, td { border: 1px solid var(--el-border-color); padding: 6px 10px; color: var(--el-text-color-primary); }
th { background: var(--el-fill-color-light); }
</style>

<template>
  <aside v-loading="loading" class="depth-profile" :aria-label="t('manager.netcdfGlobe.profile')">
    <header>
      <strong>{{ t('manager.netcdfGlobe.profile') }}</strong>
      <span>{{ target.globe.latitude[target.y] }}°, {{ target.globe.longitude[target.x] }}°</span>
    </header>
    <div v-if="failure" class="profile-error">
      <span>{{ failure }}</span>
      <el-button size="small" @click="read">{{ t('manager.netcdfGlobe.profileRetry') }}</el-button>
    </div>
    <template v-else-if="current">
      <output class="profile-readout">
        <span>{{ depthLabel(inspected.depth) }} km</span>
        <strong>{{ valueLabel(inspected) }}</strong>
      </output>
      <div class="profile-chart">
        <div class="depth-axis">
          <span>{{ depthLabel(top) }}</span>
          <span v-for="tick in ticks" :key="tick.value" :style="{ top: tick.offset + '%' }">{{ tick.value }}</span>
          <span>{{ depthLabel(bottom) }}</span>
        </div>
        <div class="profile-plot" role="slider" tabindex="0" aria-orientation="vertical"
          :aria-label="t('manager.netcdfGlobe.profile')" :aria-valuemin="top" :aria-valuemax="bottom"
          :aria-valuenow="current.depth" :aria-valuetext="depthLabel(current.depth) + ' km · ' + valueLabel(current)"
          @pointermove="hover = locate($event)" @pointerleave="hover = null" @click="choose(locate($event))"
          @keydown.up.prevent="choose(layer - direction)" @keydown.down.prevent="choose(layer + direction)"
          @keydown.home.prevent="choose(direction === 1 ? 0 : samples.length - 1)"
          @keydown.end.prevent="choose(direction === 1 ? samples.length - 1 : 0)">
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
            <path v-for="tick in ticks" :key="tick.value" class="grid-line" :d="'M0 ' + tick.offset + 'H100'" />
            <path class="zero" d="M50 0V100" />
            <path class="curve" :d="path" />
          </svg>
          <span class="level" :style="{ top: yAt(current) + '%' }">
            <i v-if="current.value !== null" :style="{ left: xAt(current) + '%' }" />
          </span>
          <span v-if="hover !== null" class="level hover" :style="{ top: yAt(inspected) + '%' }">
            <i v-if="inspected.value !== null" :style="{ left: xAt(inspected) + '%' }" />
          </span>
        </div>
      </div>
      <div class="axes">
        <span>{{ t('gridPreview.globeDepth') }}<br />km ↓</span>
        <div>
          <div class="value-axis"><span>−{{ extent }}</span><span>0</span><span>+{{ extent }}</span></div>
          <footer>{{ t('manager.netcdfGlobe.profileValue') }}</footer>
        </div>
      </div>
    </template>
  </aside>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { nearestCoordinate, readDepthProfile } from '@/utils/netcdfGlobe'

const props = defineProps({
  target: { type: Object, required: true },
  layer: { type: Number, required: true },
  depthLabel: { type: Function, required: true },
  loadSlice: { type: Function, required: true }
})
const emit = defineEmits(['select'])
const { t } = useI18n()
const samples = shallowRef([])
const loading = ref(false)
const failure = ref('')
const hover = ref(null)
const request = new AbortController()
const depths = props.target.globe.depth
const top = Math.min(...depths)
const bottom = Math.max(...depths)
const direction = depths[0] === top ? 1 : -1
const ticks = depthTicks(top, bottom)

function depthTicks(min, max) {
  const span = max - min
  if (span < 0.1) return []
  const unit = 10 ** Math.floor(Math.log10(span / 6))
  const step = unit * [1, 2, 5, 10].find(n => n * unit >= span / 6)
  const result = []
  for (let i = Math.ceil((min + span * 0.1) / step); i * step < max - span * 0.1; i++) {
    result.push({ value: Number((i * step).toPrecision(12)), offset: 100 * (i * step - min) / span })
  }
  return result
}
const current = computed(() => samples.value[props.layer])
const inspected = computed(() => samples.value[hover.value ?? props.layer])
const extent = computed(() => {
  const peak = Math.max(...samples.value.map(sample => Math.abs(Number(sample.value))))
  return peak ? Math.ceil(peak * 10) / 10 : 1
})
const xAt = sample => 50 + 50 * Number(sample.value) / extent.value
const yAt = sample => 100 * (sample.depth - top) / (bottom - top)
const valueLabel = sample => sample.value === null ? t('gridPreview.missing') : sample.value + ' %'
const path = computed(() => samples.value.map((sample, index, rows) => {
  if (sample.value === null) return ''
  const start = index === 0 || rows[index - 1].value === null
  const isolated = start && (index === rows.length - 1 || rows[index + 1].value === null)
  return (start ? 'M' : 'L') + xAt(sample) + ' ' + yAt(sample) + (isolated ? 'h0' : '')
}).join(' '))

function locate(event) {
  const bounds = event.currentTarget.getBoundingClientRect()
  return nearestCoordinate(depths, top + (bottom - top) * (event.clientY - bounds.top) / bounds.height)
}

function choose(index) {
  hover.value = null
  if (index >= 0 && index < samples.value.length) emit('select', index)
}

async function read() {
  failure.value = ''
  loading.value = true
  try {
    samples.value = await readDepthProfile(props.target, props.loadSlice, request.signal)
  } catch (error) {
    if (!request.signal.aborted) failure.value = error.response?.data?.error || t('manager.netcdfGlobe.profileFailed')
  } finally {
    loading.value = false
  }
}

onMounted(read)
onBeforeUnmount(() => request.abort())
</script>

<style scoped>
.depth-profile {
  flex: 0 0 clamp(18rem, 25%, 24rem);
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: .65rem;
  padding: .85rem;
  font-size: .8125rem;
  font-variant-numeric: tabular-nums;
  background: var(--el-fill-color-blank);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: var(--el-border-radius-base);
}
header, output, .value-axis { display: flex; justify-content: space-between; flex-wrap: wrap; gap: .25rem; }
header strong { font-size: .9rem; }
header span, .axes, .depth-axis, footer { color: var(--el-text-color-regular); }
output strong { color: var(--el-color-primary); overflow-wrap: anywhere; }
.profile-error { display: grid; gap: .5rem; margin: auto; overflow-wrap: anywhere; color: var(--el-color-danger); }
.profile-chart { display: flex; flex: 1; min-height: 0; }
.depth-axis { position: relative; width: 4.5rem; display: flex; flex-direction: column; justify-content: space-between; }
.depth-axis span:not(:first-child, :last-child) { position: absolute; transform: translateY(-50%); }
.axes { display: grid; grid-template-columns: 4.5rem 1fr; }
footer { margin-top: .25rem; text-align: center; }
.profile-plot {
  flex: 1;
  position: relative;
  cursor: crosshair;
  border: 1px solid var(--el-border-color);
}
.profile-plot:focus-visible { outline: 2px solid var(--el-color-primary); }
svg { position: absolute; inset: 0; width: 100%; height: 100%; fill: none; }
path { vector-effect: non-scaling-stroke; }
.grid-line { stroke: var(--el-border-color-lighter); }
.zero { stroke: var(--el-text-color-secondary); stroke-dasharray: 4 4; }
.curve { stroke: var(--el-color-primary); stroke-width: 1.7; stroke-linejoin: round; stroke-linecap: round; }
.level { position: absolute; inset-inline: 0; border-top: 1px solid currentColor; color: var(--el-color-warning); }
.hover { color: var(--el-text-color-primary); border-top-style: dashed; }
.level i { position: absolute; width: 8px; height: 8px; background: currentColor; transform: translate(-50%, -50%); border-radius: 50%; }
</style>

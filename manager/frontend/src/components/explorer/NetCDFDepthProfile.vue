<template>
  <aside v-if="target" class="depth-profile" :aria-label="t('manager.netcdfGlobe.profile')">
    <header>
      <strong>{{ t('manager.netcdfGlobe.profile') }}</strong>
      <el-button size="small" :disabled="!current || !!matching || !freeSlot" @click="pin">
        {{ matching ? t('manager.netcdfGlobe.pinnedPoint') : freeSlot ? t('manager.netcdfGlobe.pinPoint') : t('manager.netcdfGlobe.pinsFull') }}
      </el-button>
    </header>
    <div class="coordinates">
      <i class="swatch" :style="{ background: activeColor }" />{{ coordinates(target) }}
    </div>
    <div v-if="column(target)?.failed" class="profile-error">
      <span>{{ t('manager.netcdfGlobe.profileFailed') }}</span>
      <el-button size="small" @click="read(target)">{{ t('manager.netcdfGlobe.profileRetry') }}</el-button>
    </div>
    <div v-else-if="!current" class="pending">{{ t('manager.netcdfGlobe.profileLoading') }}</div>
    <template v-else>
      <output class="profile-readout">
        <span>{{ depthLabel(inspected.depth) }} km</span>
        <strong :style="{ color: activeColor }">{{ valueLabel(inspected) }}</strong>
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
            <path v-for="line in curves" :key="line.key" class="curve" :style="{ stroke: line.color }" :d="line.path" />
          </svg>
          <span v-for="index in levels" :key="index" class="level" :class="{ hover: index !== layer }"
            :style="{ top: yAt(samples[index]) + '%' }">
            <template v-for="line in curves" :key="line.key">
              <i v-if="line.rows[index].value !== null"
                :style="{ left: xAt(line.rows[index]) + '%', background: line.color }" />
            </template>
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
    <div v-if="pins.length" class="comparisons">
      <small>{{ t('manager.netcdfGlobe.difference') }}</small>
      <div v-for="item in pins" :key="item.slot" class="comparison" :style="{ '--series': color(item) }">
        <input type="checkbox" :checked="!item.hidden" :aria-label="t('manager.netcdfGlobe.showPoint', item)"
          @change="toggle(item)" />
        <button type="button" class="location" :aria-label="t('manager.netcdfGlobe.goToPoint', item) + ' · ' + coordinates(item)" @click="emit('locate', item)">
          <b>{{ item.slot }}</b> {{ coordinates(item) }}
        </button>
        <button type="button" class="remove" :aria-label="t('manager.netcdfGlobe.removePoint', item)" @click="remove(item)">×</button>
        <template v-if="!item.hidden">
          <small v-if="item === matching">{{ t('manager.netcdfGlobe.sameCell') }}</small>
          <button type="button" v-else-if="column(item)?.failed" class="retry" @click="read(item)">{{ t('manager.netcdfGlobe.profileRetry') }}</button>
          <output v-else-if="sampleAt(item)" class="comparison-value">
            <span>{{ valueLabel(sampleAt(item)) }}</span>
            <b>{{ profileDifference(sampleAt(item).value, inspected?.value) }}</b>
          </output>
          <small v-else>{{ t('manager.netcdfGlobe.profileLoading') }}</small>
        </template>
      </div>
    </div>
  </aside>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { nearestCoordinate, profileDifference, profileSlots } from '@/utils/netcdfGlobe'
import { cellKey, useNetCDFDepthColumns } from './useNetCDFDepthColumns'

const props = defineProps({
  target: { type: Object, default: null },
  pins: { type: Array, required: true },
  layer: { type: Number, required: true },
  depthLabel: { type: Function, required: true },
  loadSlice: { type: Function, required: true }
})
const emit = defineEmits(['select', 'update:pins', 'locate'])
const { t } = useI18n()
const { column, read } = useNetCDFDepthColumns(props)
const hover = ref(null)
watch(() => props.target, () => { hover.value = null })

const matching = computed(() => props.target && props.pins.find(pin => cellKey(pin) === cellKey(props.target)))
const freeSlot = computed(() => Object.keys(profileSlots).find(slot => !props.pins.some(pin => pin.slot === slot)))
const color = pin => 'var(--el-color-' + profileSlots[pin.slot] + ')'
const activeColor = computed(() => matching.value && !matching.value.hidden ? color(matching.value) : 'var(--el-color-warning)')
function coordinates({ x, y }) {
  const { latitude, longitude } = props.target.globe
  return latitude[y] + '°, ' + longitude[x] + '°'
}

function pin() {
  if (!freeSlot.value || matching.value || !current.value) return
  const { x, y } = props.target
  emit('update:pins', [...props.pins, { slot: freeSlot.value, x, y, hidden: false }])
}
function remove(item) {
  emit('update:pins', props.pins.filter(pin => pin !== item))
}
function toggle(item) {
  emit('update:pins', props.pins.map(pin => pin === item ? { ...pin, hidden: !pin.hidden } : pin))
}

const samples = computed(() => props.target && column(props.target)?.samples)
const current = computed(() => samples.value?.[props.layer])
const sampleAt = item => column(item)?.samples?.[hover.value ?? props.layer]
const inspected = computed(() => props.target && sampleAt(props.target))
const levels = computed(() => hover.value == null || hover.value === props.layer ? [props.layer] : [props.layer, hover.value])
const depths = computed(() => props.target.globe.depth)
const top = computed(() => Math.min(...depths.value))
const bottom = computed(() => Math.max(...depths.value))
const direction = computed(() => depths.value[0] === top.value ? 1 : -1)
const ticks = computed(() => depthTicks(top.value, bottom.value))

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

const series = computed(() => {
  const lines = []
  for (const item of props.pins) {
    if (item.hidden || item === matching.value) continue
    const rows = column(item)?.samples
    if (rows) lines.push({ key: item.slot, rows, color: color(item) })
  }
  if (samples.value) lines.push({ key: 'current', rows: samples.value, color: activeColor.value })
  return lines
})
const extent = computed(() => {
  let peak = 0
  for (const line of series.value) {
    for (const sample of line.rows) peak = Math.max(peak, Math.abs(Number(sample.value)))
  }
  return peak ? Math.ceil(peak * 10) / 10 : 1
})
const curves = computed(() => series.value.map(line => ({ ...line, path: pathFor(line.rows) })))
const xAt = sample => 50 + 50 * Number(sample.value) / extent.value
const yAt = sample => 100 * (sample.depth - top.value) / (bottom.value - top.value)
const valueLabel = sample => sample.value === null ? t('gridPreview.missing') : sample.value + ' %'

function pathFor(rows) {
  return rows.map((sample, index) => {
    if (sample.value === null) return ''
    const start = index === 0 || rows[index - 1].value === null
    const isolated = start && (index === rows.length - 1 || rows[index + 1].value === null)
    return (start ? 'M' : 'L') + xAt(sample) + ' ' + yAt(sample) + (isolated ? 'h0' : '')
  }).join(' ')
}

function locate(event) {
  const bounds = event.currentTarget.getBoundingClientRect()
  return nearestCoordinate(depths.value, top.value + (bottom.value - top.value) * (event.clientY - bounds.top) / bounds.height)
}

function choose(index) {
  hover.value = null
  if (index >= 0 && index < samples.value.length) emit('select', index)
}
</script>

<style scoped>
.depth-profile {
  flex: 0 0 clamp(18rem, 25%, 24rem);
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: .45rem;
  padding: .85rem;
  font-size: .8125rem;
  font-variant-numeric: tabular-nums;
  background: var(--el-fill-color-blank);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: var(--el-border-radius-base);
}
output, .value-axis { display: flex; justify-content: space-between; flex-wrap: wrap; gap: .25rem; }
header { justify-content: space-between; flex-wrap: wrap; }
header strong { font-size: .9rem; }
.coordinates, .axes, .depth-axis, footer { color: var(--el-text-color-regular); }
output strong { overflow-wrap: anywhere; }
.profile-error { display: grid; gap: .5rem; margin: auto; overflow-wrap: anywhere; color: var(--el-color-danger); }
.profile-chart { display: flex; flex: 1; min-height: 9rem; }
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

header, .coordinates { display: flex; align-items: center; gap: .4rem; }
.swatch { width: .8rem; height: .2rem; border-radius: .1rem; }
.comparisons { border-top: 1px solid var(--el-border-color); padding-top: .3rem; }
.comparisons small, .pending { color: var(--el-text-color-regular); font-size: .75rem; }
.comparison {
  display: grid;
  grid-template-columns: auto 1fr auto;
  align-items: center;
  column-gap: .4rem;
  margin-top: .3rem;
}
.comparison input { accent-color: var(--series); cursor: pointer; margin: 0; }
.comparison button { background: transparent; border: 0; color: inherit; font: inherit; text-align: left; padding: 0; cursor: pointer; }
.comparison button:hover { text-decoration: underline; }
.comparison .remove { font-size: 1rem; width: 1.4rem; text-align: center; }
.location b, .comparison-value b { color: var(--series); }
.comparison-value, .comparison small, .retry { grid-column: 2 / -1; overflow-wrap: anywhere; }
.comparison-value { font-size: .75rem; }
</style>

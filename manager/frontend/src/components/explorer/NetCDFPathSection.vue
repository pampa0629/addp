<template>
  <aside class="path-section">
    <header>
      <strong>{{ t('manager.netcdfGlobe.path.title') }}</strong>
      <small>{{ t('manager.netcdfGlobe.path.samples', { count: plan.stations.length, layers: section.layers.length, total: globe.depth.length }) }}</small>
    </header>
    <output class="path-readout">
      <span>{{ distance.toFixed(1) }} km · {{ depthLabel(depth) }} km</span>
      <span>{{ globe.latitude[cell.y] }}°, {{ globe.longitude[cell.x] }}°</span>
      <strong data-testid="netcdf-path-value">{{ raw === undefined ? t('manager.netcdfGlobe.profileLoading') :
        raw === null ? t('gridPreview.missing') : raw + ' %' }}</strong>
    </output>
    <div class="path-view">
      <div class="depth-ticks">
        <small>km ↓</small>
        <span>{{ depthLabel(top) }}</span>
        <span v-for="fraction in [0.25, 0.5, 0.75]" :key="fraction">{{ Number((top + (bottom - top) * fraction).toFixed(2)) }}</span>
        <span>{{ depthLabel(bottom) }}</span>
      </div>
      <div class="path-plot" tabindex="0" role="group" :aria-label="t('manager.netcdfGlobe.path.title')"
        @pointermove="emit('hover', locate($event))" @pointerleave="emit('hover', null)"
        @click="emit('select', locate($event))"
        @keydown.left.prevent="move(-1, 0)" @keydown.right.prevent="move(1, 0)"
        @keydown.up.prevent="move(0, -1)" @keydown.down.prevent="move(0, 1)">
        <canvas ref="canvas" />
        <i v-for="(station, i) in plan.turns" :key="station"
          :style="{ left: percent(plan.distances[station] / plan.length) }">{{ String.fromCharCode(65 + i) }}</i>
        <span v-for="tick in [25, 50, 75]" :key="tick" class="horizontal tick" :style="{ top: tick + '%' }" />
        <span class="horizontal" :style="{ top: percent((depth - top) / (bottom - top)) }" />
        <span class="vertical" :style="{ left: percent(distance / plan.length) }" />
        <b :style="{ left: percent(distance / plan.length), top: percent((depth - top) / (bottom - top)) }" />
      </div>
    </div>
    <footer><span>0</span>{{ t('manager.netcdfGlobe.path.distance') }} (km)<span>{{ plan.length.toFixed(1) }}</span></footer>
    <label>{{ t('gridPreview.globeDepth') }}
      <select :value="cursor.layer" @change="emit('select', { ...cursor, layer: Number($event.target.value) })">
        <option v-for="(d, i) in globe.depth" :key="i" :value="i">{{ depthLabel(d) }} km</option>
      </select>
      <input type="range" min="0" :max="globe.depth.length - 1" :value="cursor.layer"
        :aria-label="t('manager.netcdfGlobe.depthSlider')" :aria-valuetext="depthLabel(depth) + ' km'"
        @change="emit('select', { ...cursor, layer: Number($event.target.value) })" />
    </label>
  </aside>
</template>

<script setup>
import { computed, ref, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { nearestCoordinate, renderGlobeCurtain } from '@/utils/netcdfGlobe'

const props = defineProps({
  plan: Object, section: Object, globe: Object, cursor: Object, palette: String, limit: Number, depthLabel: Function
})
const emit = defineEmits(['hover', 'select'])
const { t } = useI18n()
const canvas = ref(null)
const percent = value => value * 100 + '%'
const top = computed(() => props.section.depths[0])
const bottom = computed(() => props.section.depths.at(-1))
const distance = computed(() => props.plan.distances[props.cursor.station])
const cell = computed(() => props.plan.cells[props.plan.offsets[props.cursor.station]])
const depth = computed(() => props.globe.depth[props.cursor.layer])
const raw = computed(() => props.section.values[props.section.layers.indexOf(props.cursor.layer)]?.[props.cursor.station])

function locate(event) {
  const rect = event.currentTarget.getBoundingClientRect()
  const km = (event.clientX - rect.left) / rect.width * props.plan.length
  const z = top.value + (event.clientY - rect.top) / rect.height * (bottom.value - top.value)
  return { station: nearestCoordinate(props.plan.distances, km), layer: nearestCoordinate(props.globe.depth, z) }
}

function move(dx, dz) {
  const station = props.cursor.station + dx
  const layer = props.cursor.layer + dz * Math.sign(props.globe.depth[1] - props.globe.depth[0])
  if (props.plan.stations[station] && props.globe.depth[layer] != null) emit('select', { station, layer })
}

// Resample only for display, on the physical distance/depth axes. Readouts use the source indices.
function pixelIndices(axis, size) {
  let index = 0
  return Array.from({ length: size }, (_, pixel) => {
    const value = axis[0] + (axis.at(-1) - axis[0]) * (pixel + 0.5) / size
    while (index + 1 < axis.length && value > (axis[index] + axis[index + 1]) / 2) index++
    return index
  })
}
watchEffect(() => {
  if (!canvas.value) return
  const grid = document.createElement('canvas')
  renderGlobeCurtain(props.section, props.palette, props.limit, grid)
  const pixels = new Uint32Array(grid.getContext('2d').getImageData(0, 0, grid.width, grid.height).data.buffer)
  const width = canvas.value.width = 1024
  const height = canvas.value.height = 512
  const ctx = canvas.value.getContext('2d')
  const image = ctx.createImageData(width, height)
  const result = new Uint32Array(image.data.buffer)
  const xs = pixelIndices(props.plan.distances, width)
  const ys = pixelIndices(props.section.depths, height)
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) result[y * width + x] = pixels[ys[y] * grid.width + xs[x]]
  }
  ctx.putImageData(image, 0, 0)
})
</script>

<style scoped>
.path-section { flex: 1.2; min-width: 0; display: flex; flex-direction: column; gap: .6rem;
  border: 1px solid var(--el-border-color-lighter); border-radius: var(--el-border-radius-base);
  padding: .8rem; font-variant-numeric: tabular-nums; }
header, output, footer, label { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: .45rem; }
output strong { color: var(--el-color-primary); overflow-wrap: anywhere; }
small, footer, .depth-ticks { color: var(--el-text-color-secondary); font-size: .8rem; }
.path-view { display: flex; flex: 1; gap: .5rem; margin-top: 1rem; min-height: 8rem; }
.depth-ticks small { position: absolute; top: -1.25rem; white-space: nowrap; }
.depth-ticks { position: relative; display: flex; flex-direction: column; justify-content: space-between; align-items: end; }
.path-plot { flex: 1; position: relative; cursor: crosshair; }
.path-plot > * { position: absolute; pointer-events: none; }
canvas { width: 100%; height: 100%; inset: 0; }
i { top: -1.25rem; transform: translateX(-50%); font-style: normal; font-size: .8rem; }
.horizontal, .vertical { background: var(--el-color-black); opacity: .55; }
.horizontal { left: 0; width: 100%; height: 1px; }
.tick { opacity: .13; }
.vertical { top: 0; height: 100%; width: 1px; }
b { width: .6rem; height: .6rem; border-radius: 50%; background: var(--el-color-warning); border: 1px solid var(--el-color-black); transform: translate(-50%, -50%); }
input { min-width: 5rem; flex: 1; accent-color: var(--el-color-primary); }
</style>

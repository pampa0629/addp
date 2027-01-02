<template>
  <div class="tower">
    <div ref="surface" class="surface" :aria-label="t('manager.gim.diagram')" role="group" @pointerdown="begin" @pointerup="pick">
      <svg width="100%" height="100%" aria-hidden="true">
        <g v-for="key in keys" :key="key" :data-part="key" :stroke="selected === key ? '#ed8428' : colors[key]"
          :opacity="selected && selected !== key ? 0.32 : 1">
          <path :d="paths[key]" fill="none" :stroke-width="selected === key ? 1.7 : 1.1" />
          <path :d="paths[key]" fill="none" stroke="transparent" stroke-width="8" />
        </g>
      </svg>
    </div>
    <div class="legend">
      <button v-for="key in keys" :key="key" :aria-pressed="selected === key" @click="choose(key)">
        <i :style="{ background: colors[key] }"></i>{{ t('manager.gim.' + key) }}
      </button>
      <button @click="reset">{{ t('manager.gim.reset') }}</button>
    </div>
    <div class="readout" aria-live="polite">
      {{ selected ? t('manager.gim.members', { part: t('manager.gim.' + selected), count: parts[selected].length / 6 }) : t('manager.gim.orbit') }}
    </div>
  </div>
</template>

<script setup>
import { onMounted, onBeforeUnmount, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { Box3, Matrix4, OrthographicCamera, Vector3 } from 'three'
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js'

const props = defineProps({ parts: { type: Object, required: true } })
const { t } = useI18n()
const keys = ['body', 'legs', 'feet']
const colors = { body: '#235b92', legs: '#058780', feet: '#7953a9' }
const surface = ref()
const paths = shallowRef({})
const selected = ref('')
const camera = new OrthographicCamera()
const point = new Vector3()
const projection = new Matrix4()
let controls, observer, frame, start
function choose(key) { selected.value = selected.value === key ? '' : key }
function begin(event) { start = [event.clientX, event.clientY] }
function pick(event) {
  if (!start || Math.hypot(event.clientX - start[0], event.clientY - start[1]) > 4) return
  const part = document.elementFromPoint(event.clientX, event.clientY)?.closest('[data-part]')
  if (part && surface.value.contains(part)) choose(part.dataset.part)
}
function reset() {
  controls.reset()
  selected.value = ''
}

// Project the source centre lines directly. SVG keeps short members pickable
// without a WebGL context or a separate artifact request.
function draw() {
  const { clientWidth: w, clientHeight: h } = surface.value
  camera.updateMatrixWorld()
  projection.multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse)
  const result = {}
  for (const key of keys) {
    const data = props.parts[key]
    const commands = []
    for (let i = 0; i < data.length; i += 3) {
      point.fromArray(data, i).applyMatrix4(projection)
      commands.push(i % 6 ? 'L' : 'M', ((1 + point.x) * w / 2).toFixed(2), ' ', ((1 - point.y) * h / 2).toFixed(2))
    }
    result[key] = commands.join('')
  }
  paths.value = result
}
function schedule() {
  if (!frame) frame = requestAnimationFrame(() => { frame = 0; draw() })
}
onMounted(() => {
  const box = new Box3()
  for (const key of keys) {
    const data = props.parts[key]
    for (let i = 0; i < data.length; i += 3) box.expandByPoint(point.fromArray(data, i))
  }
  const center = box.getCenter(new Vector3())
  const size = box.getSize(new Vector3())
  const span = Math.max(size.length(), 1)
  camera.up.set(0, 0, 1)
  camera.position.copy(center).addScaledVector(new Vector3(0.52, -1, 0.12), 2 * span)
  camera.far = 6 * span
  controls = new OrbitControls(camera, surface.value)
  controls.target.copy(center)
  controls.minZoom = 0.5
  controls.maxZoom = 12
  controls.update()
  controls.saveState()
  controls.addEventListener('change', schedule)
  observer = new ResizeObserver(() => {
    const { clientWidth: w, clientHeight: h } = surface.value
    if (!w || !h) return
    const scale = 0.54 * span / Math.min(w, h)
    camera.right = w * scale
    camera.left = -camera.right
    camera.top = h * scale
    camera.bottom = -camera.top
    camera.updateProjectionMatrix()
    schedule()
  })
  observer.observe(surface.value)
})
onBeforeUnmount(() => {
  observer?.disconnect()
  controls?.removeEventListener('change', schedule)
  controls?.dispose()
  cancelAnimationFrame(frame)
})
</script>

<style scoped>
.tower { background: #f5f9fc; border: 1px solid var(--el-border-color-lighter); border-radius: 8px; overflow: hidden; }
.surface { height: clamp(280px, 44vh, 560px); cursor: grab; background: radial-gradient(#dce6ef 0.85px, transparent 1px) 0 0 / 16px 16px; }
.surface:active { cursor: grabbing; }
path { cursor: pointer; }
.legend { display: flex; flex-wrap: wrap; justify-content: center; gap: 4px; padding: 6px; }
button { border: 1px solid transparent; background: transparent; color: #284159; border-radius: 5px; padding: 5px 7px; cursor: pointer; }
button:hover, button[aria-pressed=true] { border-color: #adc7dd; background: white; }
i { display: inline-block; border-radius: 50%; width: 8px; height: 8px; margin-right: 5px; }
.readout { font-size: 12px; color: #52677a; text-align: center; padding: 0 10px 12px; }
</style>

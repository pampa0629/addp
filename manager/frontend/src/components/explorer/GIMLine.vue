<template>
  <section class="overview" :aria-label="tr('line')">
    <div class="bar">
      <strong>{{ tr('coverage', { n: layout.towers.size, total, spans: layout.spans.size }) }}</strong>
      <div class="options">
        <el-checkbox v-model="enlarge" size="small" @change="schedule">{{ tr('enlarge') }}</el-checkbox>
        <el-button size="small" plain @click="reset">{{ tr('reset') }}</el-button>
      </div>
    </div>
    <div ref="surface" class="viewport" @pointerdown="begin" @pointerup="pick">
      <svg width="100%" height="100%" aria-hidden="true">
        <g v-for="span in links" :key="span.key" :data-target="span.key" :class="{ active: focus === span.key }">
          <path :d="span.path" class="connection" />
          <path :d="span.path" class="hit" />
        </g>
        <g v-for="node in nodes" :key="node.id" :data-target="node.id" :class="{ active: highlighted.includes(node.id) }">
          <path v-if="node.path" :d="node.path" class="model" />
          <circle :cx="node.base.x" :cy="node.base.y" r="4" />
          <circle :cx="node.base.x" :cy="node.base.y" r="11" class="hit" />
          <text v-if="node.show || focus === node.id" :x="node.top.x" :y="node.top.y - 10">{{ node.label }}</text>
        </g>
      </svg>
    </div>
    <div class="bar">
      <el-select v-model="focus" filterable :aria-label="tr('locate')" :placeholder="tr('locate')">
        <el-option v-for="opt in choices" :key="opt.value" :value="opt.value" :label="opt.label" />
      </el-select>
      <el-button v-if="tower" type="primary" plain @click="$emit('open', tower)">{{ tr('details') }}</el-button>
      <span v-else>{{ tr('related', { n: records.length }) }}</span>
    </div>
    <div v-if="records.length" class="records">
      <el-button v-for="(wire, index) in records" :key="wire.id" plain size="small"
        :aria-label="recordLabel(wire, index)" :title="recordLabel(wire, index)" @click="$emit('open', wire)">
        {{ index + 1 }} · {{ tr(wire.detail.type || 'wire') }} {{ wire.label }}
      </el-button>
    </div>
    <small>{{ tr('counts', { cross: layout.crossing, same: layout.same, omitted: layout.omitted }) }}</small>
    <small>{{ tr('lineNote') }}</small>
  </section>
</template>

<script setup>
import { computed, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { Box3, Vector3 } from 'three'
import { towerRotation } from './gimLine.js'
import { useGIMProjection, projectMembers } from './useGIMProjection.js'

const props = defineProps({ layout: { type: Object, required: true }, total: { type: Number, required: true } })
defineEmits(['open'])
const { t } = useI18n()
const tr = (key, params) => t('manager.gim.' + key, params || {})
// The parent remounts this viewport on source or section change.
const { towers, spans } = props.layout
const label = id => towers.get(id).label || id
const recordLabel = (wire, i) => [i + 1, [tr(wire.detail.type || 'wire'), wire.label].filter(Boolean).join(' '),
  wire.detail.ends.map(label).join(' → ')].join(' · ')
const choices = computed(() => [
  ...Array.from(towers.keys(), id => ({ value: id, label: label(id) })),
  ...Array.from(spans.values(), span => ({ value: span.key, label: span.ends.map(label).join(' ↔ ') }))
])
const focus = ref(spans.keys().next().value || towers.keys().next().value)
const tower = computed(() => towers.get(focus.value))
const highlighted = computed(() => spans.get(focus.value)?.ends || [focus.value])
const records = computed(() => spans.get(focus.value)?.wires || [])
const surface = ref()
const nodes = shallowRef([])
const links = shallowRef([])
const enlarge = ref(false)
let start
function begin(e) { start = [e.clientX, e.clientY] }
function pick(e) {
  if (!start || Math.hypot(e.clientX - start[0], e.clientY - start[1]) > 4) return
  const target = document.elementFromPoint(e.clientX, e.clientY)?.closest('[data-target]')
  if (target && surface.value.contains(target)) focus.value = target.dataset.target
}

// Models are in local template axes. A connection joins the two base markers,
// never invented suspension points, phase positions or conductor sag.
const box = new Box3()
const vertical = new Vector3(0, 0, 1)
const models = Array.from(towers, ([id, row]) => {
  const base = new Vector3().fromArray(row.detail.offset_dm).multiplyScalar(0.1)
  box.expandByPoint(base)
  const members = Object.values(row.detail.parts || {}).flat()
  const point = new Vector3()
  const angle = towerRotation(row)
  let height = 0
  for (let i = 0; i < members.length; i += 3) {
    point.fromArray(members, i).applyAxisAngle(vertical, angle).toArray(members, i)
    point.multiplyScalar(0.001)
    height = Math.max(height, point.z)
    box.expandByPoint(point.add(base))
  }
  return { id, base, height, members }
})
const size = box.getSize(new Vector3())
const direction = size.x >= size.y ? new Vector3(0.20, -1, 0.46) : new Vector3(1, 0.20, 0.46)
const { reset, schedule } = useGIMProjection(surface, box, screen => {
  const bases = new Map()
  const labels = new Set()
  const factor = enlarge.value ? 3 : 1
  nodes.value = models.map(model => {
    const { id, height, members } = model
    const base = screen(model.base.clone())
    bases.set(id, base)
    const top = screen(model.base.clone().add(new Vector3(0, 0, height * factor)))
    const cell = Math.floor(top.x / 48) + '/' + Math.floor(top.y / 20)
    const show = !labels.has(cell)
    labels.add(cell)
    return { id, base, top, label: label(id).length > 13 ? label(id).slice(0, 10) + '…' : label(id), show, path: projectMembers(members, screen, model.base, 0.001 * factor) }
  })
  links.value = Array.from(spans.values(), ({ key, ends }) => {
    const [a, b] = ends.map(id => bases.get(id))
    return { key, path: 'M' + a.x + ' ' + a.y + 'L' + b.x + ' ' + b.y }
  })
}, direction)
</script>

<style scoped>
.overview { display: flex; flex-direction: column; gap: 10px; min-height: 390px; flex: 1; font-size: 14px; }
.bar, .options, .records { display: flex; align-items: center; gap: 6px 14px; flex-wrap: wrap; }
.bar { justify-content: space-between; }
.el-select { width: min(260px, 75%); }
.viewport { position: relative; min-height: 210px; flex: 1; cursor: grab; border-radius: 8px; border: 1px solid var(--el-border-color-lighter);
  background: radial-gradient(var(--el-border-color-light) 0.85px, transparent 1px) 0 0 / 16px 16px var(--el-fill-color-extra-light); }
.viewport:active { cursor: grabbing; }
svg { display: block; position: absolute; inset: 0; }
g { cursor: pointer; color: var(--el-text-color-regular); }
g.active { color: var(--el-color-primary); }
path { fill: none; stroke: currentColor; }
.connection { stroke-width: 2.5; stroke: var(--el-color-success); }
.active .connection { stroke-width: 4; stroke: currentColor; }
.model { stroke-width: 0.8; }
circle { fill: currentColor; stroke: var(--el-bg-color); stroke-width: 1.5; }
.hit { stroke: transparent; stroke-width: 14; fill: transparent; }
text { text-anchor: middle; font-size: 12px; font-weight: 600; fill: currentColor;
  stroke: var(--el-bg-color); stroke-width: 4px; paint-order: stroke; }
.records { gap: 6px; overflow: auto; max-height: 60px; min-height: 28px; }
.records .el-button { margin: 0; white-space: normal; }
small, .bar span { color: var(--el-text-color-regular); font-size: 13px; line-height: 1.5; }
</style>

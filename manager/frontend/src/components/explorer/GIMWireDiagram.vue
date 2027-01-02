<template>
  <div ref="surface" class="diagram" @pointerdown="begin" @pointerup="pick">
    <svg width="100%" height="100%" aria-hidden="true">
      <path class="members" :d="drawing.members" />
      <path v-for="(path, i) in drawing.lanes" :key="i" :d="path" class="chord" :class="{ selected: lane === i }" />
      <g v-for="end in drawing.ends" :key="end.index" :data-end="end.index">
        <path v-for="(tip, i) in end.tips" :key="i" class="string" :class="{ selected: lane === i }"
          :d="'M' + end.anchor.x + ' ' + end.anchor.y + 'L' + tip.x + ' ' + tip.y" />
        <rect v-if="end.other" :x="end.other.x - 4" :y="end.other.y - 4" width="8" height="8" />
        <circle :cx="end.anchor.x" :cy="end.anchor.y" r="5" class="anchor" />
        <circle v-for="(tip, i) in end.tips" :key="i" :cx="tip.x" :cy="tip.y" :r="lane === i ? 4 : 2.5" />
        <text v-if="!end.hide" :x="end.anchor.x" :y="end.anchor.y - 13">{{ end.label }}</text>
      </g>
    </svg>
  </div>
</template>

<script setup>
import { ref, shallowRef } from 'vue'
import { Box3, Vector3 } from 'three'
import { useGIMProjection, projectMembers } from './useGIMProjection.js'
import { towerRotation } from './gimLine.js'

const props = defineProps({
  ends: { type: Array, required: true }, towers: { type: Array, required: true },
  view: { type: Number, required: true }, lane: { type: Number, required: true }
})
const emit = defineEmits(['focus'])
const surface = ref()
const drawing = shallowRef({})
let start
function begin(e) { start = [e.clientX, e.clientY] }
function pick(e) {
  if (!start || Math.hypot(e.clientX - start[0], e.clientY - start[1]) > 4) return
  const target = document.elementFromPoint(e.clientX, e.clientY)?.closest('[data-end]')
  if (target && surface.value.contains(target)) emit('focus', Number(target.dataset.end))
}

// Align the span with screen X before orbiting. A single-end view stays in
// that tower's own frame and therefore needs no map or neighbour location.
const local = props.view >= 0
const across = !local && props.towers[0].id !== props.towers[1].id
const z = new Vector3(0, 0, 1)
const delta = new Vector3()
if (across) {
  delta.fromArray(props.towers[1].detail.offset_dm).sub(new Vector3().fromArray(props.towers[0].detail.offset_dm))
  delta.multiplyScalar(100)
}
const heading = Math.atan2(delta.y, delta.x)
const members = []
const box = new Box3()
const ends = (local ? [props.view] : [0, 1]).map(index => {
  const row = props.towers[index]
  const origin = index ? delta.clone().applyAxisAngle(z, -heading) : new Vector3()
  const angle = across ? towerRotation(row) - heading : 0
  const place = xyz => new Vector3().fromArray(xyz).applyAxisAngle(z, angle).add(origin)
  const end = props.ends[index]
  const anchor = place(end.anchor_mm)
  const tips = end.tips_mm.map(place)
  const other = end.template_mm?.some((v, n) => v !== end.anchor_mm[n]) ? place(end.template_mm) : null
  for (const point of [anchor, ...tips, other]) if (point) box.expandByPoint(point)
  if (local || across || index === 0) {
    for (const part of Object.values(row.detail?.parts || {})) {
      for (let i = 0; i < part.length; i += 3) {
        const point = new Vector3().fromArray(part, i).applyAxisAngle(z, angle).add(origin)
        members.push(point.x, point.y, point.z)
        if (across) box.expandByPoint(point)
      }
    }
  }
  return { index, anchor, tips, other, label: (row.label || row.id) + ' · ' + end.name }
})
if (!across) box.expandByScalar(450)
const direction = across ? new Vector3(0, -1, 0.20) : new Vector3(0.55, -1, 0.35)
const { reset } = useGIMProjection(surface, box, screen => {
  const points = ends.map(e => ({ ...e, anchor: screen(e.anchor.clone()), tips: e.tips.map(p => screen(p.clone())),
    other: e.other && screen(e.other.clone()) }))
  if (!local && Math.abs(points[0].anchor.x - points[1].anchor.x) < 100 &&
      Math.abs(points[0].anchor.y - points[1].anchor.y) < 16) {
    points[1].hide = true
    if (points[0].label !== points[1].label) points[0].label += ' / ' + points[1].label
  }
  const lanes = local ? [] : points[0].tips.map((a, i) => {
    const b = points[1].tips[i]
    return 'M' + a.x + ' ' + a.y + 'L' + b.x + ' ' + b.y
  })
  drawing.value = { members: projectMembers(members, screen), ends: points, lanes }
}, direction)
defineExpose({ reset })
</script>

<style scoped>
.diagram { height: clamp(190px, 29vh, 430px); cursor: grab; border: 1px solid var(--el-border-color-light);
  border-radius: 8px; background: var(--el-fill-color-extra-light); }
.diagram:active { cursor: grabbing; }
path { fill: none; stroke: var(--el-text-color-secondary); stroke-width: 0.8; }
.members { opacity: 0.45; }
.chord, .string { stroke: var(--el-color-primary); stroke-dasharray: 5 3; }
.string { stroke: var(--el-color-success); stroke-dasharray: none; }
.selected { stroke-width: 2; }
g { cursor: pointer; }
circle, rect { fill: var(--el-color-primary); stroke: var(--el-bg-color); stroke-width: 1.5; }
.anchor { fill: var(--el-color-success); }
rect { fill: var(--el-color-warning); }
text { fill: var(--el-text-color-primary); font-size: 12px; font-weight: 600; text-anchor: middle;
  paint-order: stroke; stroke: var(--el-bg-color); stroke-width: 4px; }
</style>

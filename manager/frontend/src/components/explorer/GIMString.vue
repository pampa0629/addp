<template>
  <section class="assembly" :aria-label="tr('solid')">
    <div ref="surface" class="surface" @pointerdown="begin" @pointerup="pick">
      <canvas ref="canvas" @webglcontextlost.prevent="emit('unavailable')" />
    </div>
    <div class="tools">
      <span v-for="kind in ['insulator', 'fittings']" :key="kind" :class="kind">
        {{ tr(kind) }} {{ parts.filter(part => part.kind === kind).length }}
      </span>
      <el-select v-model="selected" clearable :aria-label="tr('selectPart')" :placeholder="tr('selectPart')" size="small">
        <el-option v-for="(part, i) in parts" :key="i" :label="tr(part.kind) + ' · ' + (i + 1)" :value="i" />
      </el-select>
      <el-checkbox v-model="isolate" size="small" :disabled="!hasSelection">{{ tr('isolate') }}</el-checkbox>
    </div>
  </section>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Box3, BufferAttribute, BufferGeometry, DirectionalLight, DoubleSide, Group, HemisphereLight,
  Matrix4, Mesh, MeshStandardMaterial, Raycaster, Scene, Vector3, WebGLRenderer
} from 'three'
import { useGIMProjection } from './useGIMProjection.js'

const props = defineProps({ end: { type: Object, required: true }, library: { type: Object, required: true } })
const emit = defineEmits(['unavailable'])
const { t } = useI18n()
const tr = key => t('manager.gim.' + key)
const surface = ref()
const canvas = ref()
const selected = ref(null)
const isolate = ref(false)
const hasSelection = computed(() => Number.isInteger(selected.value))
const parts = props.library.assemblies[props.end.assembly]
const geometries = new Map()
const scene = new Scene()
const group = new Group()
let renderer, camera, start
const materials = {
  insulator: new MeshStandardMaterial({ color: 0x369f9c, roughness: 0.36, side: DoubleSide }),
  fittings: new MeshStandardMaterial({ color: 0x8194ac, metalness: 0.26, roughness: 0.52, side: DoubleSide }),
  selected: new MeshStandardMaterial({ color: 0xf39924, side: DoubleSide })
}

function matrix(axes, offset) {
  return new Matrix4().fromArray([axes[0], axes[1], axes[2], 0, axes[3], axes[4], axes[5], 0,
    axes[6], axes[7], axes[8], 0, ...offset, 1])
}
function buffer(text) {
  return Uint8Array.from(atob(text), c => c.charCodeAt(0)).buffer
}
function geometry(key) {
  if (!geometries.has(key)) {
    const data = props.library.meshes[key]
    const mesh = new BufferGeometry()
    mesh.setAttribute('position', new BufferAttribute(new Float32Array(buffer(data.xyz)), 3))
    mesh.setIndex(new BufferAttribute(new Uint16Array(buffer(data.indices)), 1))
    mesh.computeVertexNormals()
    geometries.set(key, mesh)
  }
  return geometries.get(key)
}

// STL positions, component translations and the instance anchor all use mm.
group.matrixAutoUpdate = false
group.matrix.copy(matrix(props.end.basis, props.end.anchor_mm))
for (const part of parts) {
  const mesh = new Mesh(geometry(part.mesh), materials[part.kind])
  mesh.matrixAutoUpdate = false
  mesh.matrix.copy(matrix(part.pose, part.pose.slice(9)))
  group.add(mesh)
}
scene.add(group, new HemisphereLight(0xffffff, 0xc9d4e4, 1.65))
const light = new DirectionalLight(0xffffff, 2.1)
light.position.set(3, -4, 6)
scene.add(light)
group.updateMatrixWorld(true)
const bounds = new Box3().setFromObject(group)
// View a tension string across its long axis so both ends stay visible.
const axis = new Vector3().fromArray(props.end.tips_mm[0]).sub(new Vector3().fromArray(props.end.anchor_mm))
const direction = new Vector3(0.55, -1, 0.25)
if (Math.hypot(axis.x, axis.y) > Math.abs(axis.z)) {
  direction.set(-axis.y, axis.x, 0).normalize().addScaledVector(axis.normalize(), 0.22)
  direction.z = 0.24
}
const { schedule, fit } = useGIMProjection(surface, bounds, (_, current) => {
  if (!renderer) return
  camera = current
  const { clientWidth, clientHeight } = surface.value
  if (canvas.value.width !== clientWidth || canvas.value.height !== clientHeight) {
    renderer.setSize(clientWidth, clientHeight, false)
  }
  renderer.render(scene, camera)
}, direction)

function begin(e) { start = [e.clientX, e.clientY] }
function pick(e) {
  if (!camera || !start || Math.hypot(e.clientX - start[0], e.clientY - start[1]) > 4) return
  const rect = canvas.value.getBoundingClientRect()
  const ray = new Raycaster()
  ray.setFromCamera({ x: (e.clientX - rect.left) / rect.width * 2 - 1, y: 1 - (e.clientY - rect.top) / rect.height * 2 }, camera)
  const hit = ray.intersectObjects(group.children.filter(m => m.visible), false)[0]
  selected.value = hit ? group.children.indexOf(hit.object) : null
}
watch([selected, isolate], ([index, single], [, wasSingle]) => {
  if (!hasSelection.value) isolate.value = false
  group.children.forEach((mesh, i) => {
    mesh.visible = !single || !hasSelection.value || index === i
    mesh.material = materials[index === i ? 'selected' : parts[i].kind]
  })
  if (single || wasSingle) fit(single && hasSelection.value ? new Box3().setFromObject(group.children[index]) : bounds)
  schedule()
})
function reset() {
  selected.value = null
  isolate.value = false
  fit(bounds)
}
defineExpose({ reset })
onMounted(() => {
  try {
    renderer = new WebGLRenderer({ canvas: canvas.value, antialias: true, alpha: true })
    schedule()
  } catch {
    emit('unavailable')
  }
})
onBeforeUnmount(() => {
  for (const mesh of geometries.values()) mesh.dispose()
  for (const material of Object.values(materials)) material.dispose()
  renderer?.dispose()
  renderer?.forceContextLoss()
})
</script>

<style scoped>
.surface { height: clamp(250px, 38vh, 510px); background: var(--el-fill-color-extra-light);
  border: 1px solid var(--el-border-color-light); border-radius: 8px; cursor: grab; }
.surface:active { cursor: grabbing; }
canvas { display: block; width: 100%; height: 100%; }
.tools { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 14px; margin-top: 8px; font-size: 13px; }
.tools span::before { content: ''; display: inline-block; width: 9px; height: 9px; margin-right: 6px;
  background: #369f9c; border-radius: 50%; }
.tools .fittings::before { background: #8194ac; }
.el-select { width: min(100%, 184px); margin-left: auto; }
</style>

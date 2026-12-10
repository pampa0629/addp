<template>
  <section class="netcdf-globe" v-loading="loading">
    <el-form inline class="controls" @submit.prevent="readPoint">
      <el-form-item :label="t('gridPreview.globeDepth')">
        <select v-model.number="layer" :aria-label="t('gridPreview.globeDepth')" :disabled="loading || !overview" @change="load">
          <option v-for="(depth, index) in overview?.globe.depth" :key="index" :value="index">
            {{ depthLabel(depth) }} km
          </option>
        </select>
      </el-form-item>
      <el-form-item :label="t('gridPreview.globeLatitude')">
        <el-input-number v-model="latitude" :min="-90" :max="90" :precision="2" :aria-label="t('gridPreview.globeLatitude')" />
      </el-form-item>
      <el-form-item :label="t('gridPreview.globeLongitude')">
        <el-input-number v-model="longitude" :min="-180" :max="360" :precision="2" :aria-label="t('gridPreview.globeLongitude')" />
      </el-form-item>
      <el-button native-type="submit" :disabled="!overview || loading || latitude == null || longitude == null" :loading="reading">{{ t('gridPreview.globeReadPoint') }}</el-button>
    </el-form>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <div ref="surface" class="surface" :aria-label="t('gridPreview.globe')" />
    <div v-if="overview" class="legend">
      <span>{{ -limit }}%</span><span class="scale" /><span>0%</span><span class="scale warm" /><span>{{ limit }}%</span>
    </div>
    <output v-if="point" class="point">
      {{ point.latitude }}°, {{ point.longitude }}° · {{ depthLabel(point.depth) }} km ·
      <strong data-testid="netcdf-globe-point">{{ point.value === null ? t('gridPreview.missing') : point.value + ' %' }}</strong>
    </output>
  </section>
</template>

<script setup>
import { onMounted, onBeforeUnmount, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { CanvasTexture, Mesh, MeshBasicMaterial, PerspectiveCamera, Raycaster, RepeatWrapping, Scene, SphereGeometry, SRGBColorSpace, Vector2, WebGLRenderer } from 'three'
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js'
import { globeSliceSelection, nearestCoordinate, globeTexture } from '@/utils/netcdfGlobe'

const props = defineProps({
  variable: { type: Object, required: true },
  loadSlice: { type: Function, required: true },
  initialLayer: { type: Number, default: 0 }
})
const emit = defineEmits(['layer-change'])
const { t } = useI18n()
const surface = ref(null)
const overview = shallowRef(null)
const layer = ref(props.initialLayer)
const latitude = ref(30)
const longitude = ref(45)
const limit = ref(1)
const point = shallowRef(null)
const error = ref('')
const loading = ref(false)
const reading = ref(false)
let globeRequest, pointRequest, renderer, observer, controls, sphere
let pointerDown, render

function depthLabel(depth) {
  const label = depth.toFixed(2)
  return overview.value?.globe.depth.some(other => other !== depth && other.toFixed(2) === label)
    ? String(depth)
    : label
}

function report(errorValue) {
  error.value = errorValue?.response?.data?.error || errorValue?.message || t('gridPreview.failed')
}

async function load() {
  pointRequest?.abort()
  reading.value = false
  point.value = null
  loading.value = true
  error.value = ''
  globeRequest?.abort()
  const request = new AbortController()
  globeRequest = request
  try {
    const result = await props.loadSlice(globeSliceSelection(props.variable, layer.value), request.signal)
    if (request.signal.aborted) return
    const pixels = globeTexture(result)
    const texture = new CanvasTexture(pixels.canvas)
    texture.colorSpace = SRGBColorSpace
    texture.wrapS = RepeatWrapping
    sphere.material.map?.dispose()
    sphere.material.map = texture
    sphere.material.needsUpdate = true
    sphere.scale.setScalar(1 - result.globe.depth[layer.value] / 6371)
    limit.value = pixels.limit
    overview.value = result
    emit('layer-change', layer.value)
  } catch (failure) {
    if (!request.signal.aborted) {
      overview.value = null
      sphere.visible = false
      report(failure)
    }
  } finally {
    if (!request.signal.aborted) {
      sphere.visible = Boolean(overview.value)
      loading.value = false
      render()
    }
  }
}

async function readPoint() {
  if (!overview.value || loading.value || latitude.value == null || longitude.value == null) return
  const { globe, selection } = overview.value
  const y = nearestCoordinate(globe.latitude, latitude.value)
  const x = nearestCoordinate(globe.longitude, longitude.value, true)
  const depth = globe.depth[layer.value]
  pointRequest?.abort()
  const request = new AbortController()
  pointRequest = request
  point.value = null
  error.value = ''
  reading.value = true
  try {
    const { strides, ...plane } = selection
    const cell = await props.loadSlice({ ...plane, x, y, width: 1, height: 1 }, request.signal)
    if (!request.signal.aborted) {
      point.value = { latitude: globe.latitude[y], longitude: globe.longitude[x], depth, value: cell.valid[0][0] ? cell.values[0][0] : null }
    }
  } catch (failure) {
    if (!request.signal.aborted) report(failure)
  } finally {
    if (!request.signal.aborted) reading.value = false
  }
}

onMounted(() => {
  try {
    renderer = new WebGLRenderer({ antialias: true, alpha: true })
  } catch {
    error.value = t('gridPreview.globeWebGL')
    return
  }
  const scene = new Scene()
  const camera = new PerspectiveCamera(40, 1, 0.01, 50)
  camera.position.set(2.5, 1.5, -2.5)
  sphere = new Mesh(new SphereGeometry(1, 100, 60), new MeshBasicMaterial({ transparent: true }))
  sphere.visible = false
  scene.add(sphere)
  surface.value.appendChild(renderer.domElement)
  renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
  controls = new OrbitControls(camera, renderer.domElement)
  controls.minDistance = 1.2
  controls.maxDistance = 7
  controls.enablePan = false
  render = () => renderer.render(scene, camera)
  controls.addEventListener('change', render)
  const resize = () => {
    const { clientWidth, clientHeight } = surface.value
    if (!clientWidth || !clientHeight) return
    renderer.setSize(clientWidth, clientHeight)
    camera.aspect = clientWidth / clientHeight
    camera.updateProjectionMatrix()
    render()
  }
  observer = new ResizeObserver(resize)
  observer.observe(surface.value)
  renderer.domElement.onpointerdown = event => { pointerDown = [event.clientX, event.clientY] }
  renderer.domElement.onpointerup = event => {
    if (!overview.value || loading.value || !pointerDown ||
        Math.hypot(event.clientX - pointerDown[0], event.clientY - pointerDown[1]) > 4) return
    const rect = renderer.domElement.getBoundingClientRect()
    const raycaster = new Raycaster()
    raycaster.setFromCamera(new Vector2(
      2 * (event.clientX - rect.left) / rect.width - 1,
      1 - 2 * (event.clientY - rect.top) / rect.height
    ), camera)
    const hit = raycaster.intersectObject(sphere)[0]
    if (!hit) return
    const vector = hit.point.normalize()
    latitude.value = Number((Math.asin(vector.y) * 180 / Math.PI).toFixed(2))
    longitude.value = Number((Math.atan2(-vector.z, vector.x) * 180 / Math.PI).toFixed(2))
    readPoint()
  }
  load()
})

onBeforeUnmount(() => {
  globeRequest?.abort()
  pointRequest?.abort()
  observer?.disconnect()
  controls?.dispose()
  sphere?.material.map?.dispose()
  sphere?.material.dispose()
  sphere?.geometry.dispose()
  renderer?.dispose()
  renderer?.domElement.remove()
  renderer = null
})
</script>

<style scoped>
.netcdf-globe { margin-block: 12px; }
.controls { display: flex; flex-wrap: wrap; }
.surface { height: clamp(280px, 48vh, 640px); background: var(--el-fill-color-dark); border-radius: var(--el-border-radius-base); overflow: hidden; }
.legend { display: flex; justify-content: center; gap: .5em; align-items: center; margin: .65rem 0; font-variant-numeric: tabular-nums; }
.scale { width: 6rem; height: .55rem; background: linear-gradient(90deg, #2166ac, #f7f7f7); }
.scale.warm { background: linear-gradient(90deg, #f7f7f7, #b2182b); }
.point { display: block; text-align: center; min-height: 1.5rem; font-variant-numeric: tabular-nums; }
</style>

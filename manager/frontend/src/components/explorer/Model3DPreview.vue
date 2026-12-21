<template>
  <div class="three-preview model-preview">
    <div ref="viewportRef" class="three-viewport" />
    <div v-if="loading" class="three-status">{{ loadingText }}</div>
    <div v-else-if="errorMessage" class="three-status is-error">{{ errorMessage }}</div>
    <div v-if="summaryItems.length" class="three-summary">
      <span v-for="item in summaryItems" :key="item.label">{{ item.label }}: {{ item.value }}</span>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import * as THREE from 'three'
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js'
import { FBXLoader } from 'three/examples/jsm/loaders/FBXLoader.js'
import { GLTFLoader } from 'three/examples/jsm/loaders/GLTFLoader.js'
import { OBJLoader } from 'three/examples/jsm/loaders/OBJLoader.js'
import { PLYLoader } from 'three/examples/jsm/loaders/PLYLoader.js'
import { STLLoader } from 'three/examples/jsm/loaders/STLLoader.js'
import { createAuthenticatedFetch, useAddpI18n } from '@common-ui'
import { useAuthStore } from '@/store/auth'
import { cameraFitDistanceForBox } from '@/utils/scene3dCamera.js'
import { fetchOfflineModel } from '@/utils/offlineModel.js'
import { fetchModel3DSource } from '@/utils/model3DSource.js'

const props = defineProps({
  offlineUrl: { type: String, default: '' },
  data: {
    type: Object,
    required: true
  },
  loading: {
    type: Boolean,
    default: false
  },
  viewState: {
    type: Object,
    default: () => ({})
  }
})

const emit = defineEmits(['view-state-change'])
const { locale, t } = useAddpI18n()

const viewportRef = ref(null)
const loading = ref(false)
const errorMessage = ref('')
const loadingText = '正在加载三维模型...'

let renderer = null
let scene = null
let camera = null
let controls = null
let animationFrame = 0
let resizeObserver = null
let activeObject = null
let modelLoadGeneration = 0
let managedModelRequest = null
const authenticatedFetch = createAuthenticatedFetch(() => useAuthStore(), { moduleName: 'Manager' })
let modelBoundingRadius = 1
let modelBoundingCenter = new THREE.Vector3()

const MIN_CAMERA_DISTANCE = 0.01
const MIN_NEAR_PLANE = 0.001

const objectData = computed(() => props.data?.object || {})
const content = computed(() => objectData.value?.content || {})
const metadata = computed(() => content.value?.metadata || {})
const modelInfo = computed(() => metadata.value?.model_3d || {})

const modelURL = computed(() => {
  return content.value?.url || objectData.value?.url || ''
})

const sourceURL = computed(() => props.offlineUrl || modelURL.value)
const modelSourceFormat = computed(() => String(
  modelInfo.value?.format ||
  metadata.value?.format ||
  metadata.value?.source_format ||
  objectData.value?.format ||
  ''
).trim().toLowerCase())
const modelLoadFormat = computed(() => {
  if (props.offlineUrl) return 'glb'
  const renderSource = String(metadata.value?.render_source || content.value?.render_source || '').trim()
  const artifactFormat = String(modelInfo.value?.artifact_format || metadata.value?.artifact_format || '').trim().toLowerCase()
  const contentType = String(objectData.value?.content_type || content.value?.content_type || '').trim().toLowerCase()
  if (renderSource === 'model_3d_glb' || artifactFormat === 'glb' || contentType === 'model/gltf-binary') {
    return 'glb'
  }
  return String(
    metadata.value?.format ||
    metadata.value?.source_format ||
    modelInfo.value?.format ||
    objectData.value?.format ||
    ''
  ).trim().toLowerCase()
})

const summaryItems = computed(() => {
  const info = modelInfo.value || {}
  const items = []
  if (info.model_kind) items.push({ label: 'Kind', value: info.model_kind })
  if (info.vertex_count) items.push({ label: 'Vertices', value: Number(info.vertex_count).toLocaleString() })
  if (info.triangle_count) items.push({ label: 'Triangles', value: Number(info.triangle_count).toLocaleString() })
  return items
})

function ensureScene() {
  const el = viewportRef.value
  if (!el || renderer) return
  scene = new THREE.Scene()
  scene.background = null

  camera = new THREE.PerspectiveCamera(45, 1, 0.1, 100000)
  camera.position.set(4, 3, 6)

  renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, logarithmicDepthBuffer: true })
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2))
  renderer.outputColorSpace = THREE.SRGBColorSpace
  renderer.setClearColor(0x000000, 0)
  el.appendChild(renderer.domElement)

  controls = new OrbitControls(camera, renderer.domElement)
  controls.enableDamping = !props.offlineUrl
  controls.dampingFactor = 0.08
  controls.minDistance = MIN_CAMERA_DISTANCE
  controls.addEventListener('end', emitCameraViewState)
  if (props.offlineUrl) controls.addEventListener('change', requestFrame)

  scene.add(new THREE.HemisphereLight(0xffffff, 0x4b5563, 1.7))
  const keyLight = new THREE.DirectionalLight(0xffffff, 1.8)
  keyLight.position.set(5, 8, 6)
  scene.add(keyLight)
  const fillLight = new THREE.DirectionalLight(0x8fd3ff, 0.6)
  fillLight.position.set(-6, 3, -4)
  scene.add(fillLight)

  const grid = new THREE.GridHelper(10, 20, 0x7c8aa0, 0xd0d7e2)
  grid.material.opacity = 0.22
  grid.material.transparent = true
  scene.add(grid)

  resizeObserver = new ResizeObserver(resize)
  resizeObserver.observe(el)
  resize()
}

function requestFrame() {
  if (!animationFrame) animationFrame = window.requestAnimationFrame(animate)
}

function animate() {
  animationFrame = 0
  if (!renderer || !scene || !camera) return
  controls?.update()
  updateCameraClipPlanes()
  camera.updateMatrixWorld()
  renderer.render(scene, camera)
  // Offline scenes redraw only on a camera change, resize or new model.
  if (!props.offlineUrl) requestFrame()
}

function resize() {
  const el = viewportRef.value
  if (!el || !renderer || !camera) return
  const width = Math.max(1, el.clientWidth)
  const height = Math.max(1, el.clientHeight)
  renderer.setSize(width, height, false)
  camera.aspect = width / height
  camera.updateProjectionMatrix()
  requestFrame()
}

function clearModel() {
  if (!scene || !activeObject) return
  scene.remove(activeObject)
  disposeModelObject(activeObject)
  activeObject = null
  modelBoundingRadius = 1
  modelBoundingCenter.set(0, 0, 0)
}

function disposeModelObject(object) {
  object?.traverse?.((node) => {
    node.geometry?.dispose?.()
    if (Array.isArray(node.material)) {
      node.material.forEach((material) => material?.dispose?.())
    } else {
      node.material?.dispose?.()
    }
  })
}

function updateModelBounds(object) {
  if (!object) return null
  const box = new THREE.Box3().setFromObject(object)
  if (box.isEmpty()) return null
  const center = box.getCenter(new THREE.Vector3())
  const size = box.getSize(new THREE.Vector3())
  const maxDim = Math.max(size.x, size.y, size.z, 1)
  modelBoundingRadius = Math.max(size.length() / 2, maxDim / 2, 1)
  modelBoundingCenter.copy(center)
  return { box, center, size }
}

function fitCamera(object) {
  if (!object || !camera || !controls) return
  resize()
  const bounds = updateModelBounds(object)
  if (!bounds) return
  const { box, center, size } = bounds
  const terrainView = shouldUseTerrainCamera(size)
  const offset = terrainView
    ? new THREE.Vector3(0.85, 0.34, 1.15)
    : new THREE.Vector3(0.75, 0.55, 1.15)
  const target = terrainView
    ? terrainCameraTarget(center, size, offset)
    : center
  const distance = cameraFitDistanceForBox(box, offset, new THREE.Vector3(0, 1, 0), camera.fov, camera.aspect, 1.12, target)
  if (!distance) return
  camera.up.set(0, 1, 0)
  camera.position.copy(target).addScaledVector(offset.normalize(), distance)
  controls.minDistance = MIN_CAMERA_DISTANCE
  controls.maxDistance = Infinity
  controls.target.copy(target)
  controls.update()
  updateCameraClipPlanes(true)
}

function finiteVector(values) {
  if (!Array.isArray(values) || values.length < 3) return null
  const vector = values.slice(0, 3).map((value) => Number(value))
  return vector.every(Number.isFinite) ? vector : null
}

function applyCameraViewState(state) {
  if (!camera || !controls || !state || typeof state !== 'object') return false
  const position = finiteVector(state.position)
  const target = finiteVector(state.target)
  const up = finiteVector(state.up)
  if (!position || !target) return false
  camera.position.set(position[0], position[1], position[2])
  if (up) {
    camera.up.set(up[0], up[1], up[2])
  }
  controls.target.set(target[0], target[1], target[2])
  controls.update()
  updateCameraClipPlanes(true)
  return true
}

function emitCameraViewState() {
  if (!camera || !controls) return
  emit('view-state-change', {
    position: camera.position.toArray(),
    target: controls.target.toArray(),
    up: camera.up.toArray()
  })
}

function shouldUseTerrainCamera(size) {
  if (modelSourceFormat.value === 'osgb') return true
  const dimensions = [Math.abs(size.x), Math.abs(size.y), Math.abs(size.z)].sort((a, b) => a - b)
  const maxDim = Math.max(dimensions[2], 1)
  return dimensions[0] / maxDim < 0.18 && dimensions[1] / maxDim > 0.25
}

function terrainCameraTarget(center, size, offset) {
  const target = center.clone()
  target.y -= Math.abs(size.y) * 0.03
  target.x -= Math.sign(offset.x || 1) * Math.abs(size.x) * 0.04
  target.z -= Math.sign(offset.z || 1) * Math.abs(size.z) * 0.04
  return target
}

function updateCameraClipPlanes(force = false) {
  if (!camera || !controls) return
  const distance = Math.max(camera.position.distanceTo(controls.target), MIN_CAMERA_DISTANCE)
  const radius = Math.max(modelBoundingRadius, 1)
  const distanceToCenter = Math.max(camera.position.distanceTo(modelBoundingCenter), MIN_CAMERA_DISTANCE)
  const distanceToModelSurface = distanceToCenter - radius
  const inspectNear = Math.max(Math.min(distance / 5000, radius / 100000), MIN_NEAR_PLANE)
  const stableNear = Math.max(distanceToModelSurface * 0.35, radius / 10000, MIN_NEAR_PLANE)
  const near = distanceToModelSurface > radius * 0.02 ? stableNear : inspectNear
  const far = Math.max(distanceToCenter + radius * 4, distance + radius * 4, 100)
  const nearBase = Math.max(Math.abs(camera.near), near, MIN_NEAR_PLANE)
  const farBase = Math.max(Math.abs(camera.far), far, 1)
  if (
    force ||
    Math.abs(camera.near - near) / nearBase > 0.1 ||
    Math.abs(camera.far - far) / farBase > 0.1
  ) {
    camera.near = near
    camera.far = far
    camera.updateProjectionMatrix()
  }
}

function stabilizeLineMeshDepth(object) {
  let hasLine = false
  let hasMesh = false
  object.traverse?.((node) => {
    hasLine ||= Boolean(node.isLine || node.isLineSegments || node.isLineLoop)
    hasMesh ||= Boolean(node.isMesh)
  })
  if (!hasLine || !hasMesh) return

  object.traverse?.((node) => {
    if (node.isMesh) {
      node.material = mapMaterials(node.material, (material) => {
        const next = material.clone()
        next.polygonOffset = true
        next.polygonOffsetFactor = 1
        next.polygonOffsetUnits = 1
        return next
      })
    }
    if (node.isLine || node.isLineSegments || node.isLineLoop) {
      node.material = mapMaterials(node.material, (material) => {
        const next = material.clone()
        next.depthWrite = false
        return next
      })
    }
  })
}

function mapMaterials(material, mapper) {
  if (Array.isArray(material)) return material.map((item) => item ? mapper(item) : item)
  return material ? mapper(material) : material
}

async function loadModel(url) {
  const generation = ++modelLoadGeneration
  managedModelRequest?.abort()
  managedModelRequest = null
  loading.value = true
  errorMessage.value = ''
  await nextTick()
  if (generation !== modelLoadGeneration) return
  ensureScene()
  clearModel()
  if (!url) {
    errorMessage.value = '缺少三维模型预览地址'
    loading.value = false
    return
  }
  if (modelLoadFormat.value === 'stl') {
    loadSTLModel(url, generation)
    return
  }
  if (modelLoadFormat.value === 'obj') {
    loadOBJModel(url, generation)
    return
  }
  if (modelLoadFormat.value === 'fbx') {
    loadFBXModel(url, generation)
    return
  }
  if (modelLoadFormat.value === 'ply') {
    loadPLYModel(url, generation)
    return
  }
  loadGLTFModel(url, generation)
}

function applyLoadedObject(object, generation) {
  if (generation !== modelLoadGeneration || !scene) {
    disposeModelObject(object)
    return
  }
  clearModel()
  activeObject = object
  if (!activeObject) {
    errorMessage.value = '模型内容为空'
  } else {
    stabilizeLineMeshDepth(activeObject)
    scene.add(activeObject)
    updateModelBounds(activeObject)
    if (!applyCameraViewState(props.viewState)) {
      fitCamera(activeObject)
    }
    requestFrame()
  }
  loading.value = false
}

function handleModelLoadError(error, generation) {
  if (generation !== modelLoadGeneration) return
  errorMessage.value = props.offlineUrl ? t('manager.explorer.embeddedFailed') : (error?.message || '三维模型加载失败')
  loading.value = false
}

async function loadSourceBytes(url, generation, parse) {
  const controller = new AbortController()
  managedModelRequest = controller
  try {
    const fetchBytes = props.offlineUrl ? fetchOfflineModel : fetchModel3DSource
    const bytes = await fetchBytes(url, authenticatedFetch, {
      origin: window.location.origin, signal: controller.signal, language: locale.value
    })
    if (generation !== modelLoadGeneration || !scene) return
    const object = await parse(bytes)
    if (generation !== modelLoadGeneration || !scene) { disposeModelObject(object); return }
    applyLoadedObject(object, generation)
  } catch (error) {
    if (generation === modelLoadGeneration && !controller.signal.aborted) handleModelLoadError(error, generation)
  } finally {
    if (managedModelRequest === controller) managedModelRequest = null
  }
}

function loadGLTFModel(url, generation) {
  return loadSourceBytes(url, generation, async bytes => {
    const manager = props.offlineUrl ? new THREE.LoadingManager() : undefined
    manager?.setURLModifier(resource => {
      if (!resource.startsWith('blob:')) throw new Error()
      return resource
    })
    const gltf = await new GLTFLoader(manager).parseAsync(bytes, '')
    return gltf.scene || gltf.scenes?.[0]
  })
}

function loadMeshSource(url, generation, loader, parameters) {
  return loadSourceBytes(url, generation, bytes => {
    const geometry = loader.parse(bytes)
    geometry.computeVertexNormals()
    return new THREE.Mesh(geometry, new THREE.MeshStandardMaterial(parameters))
  })
}

function loadSTLModel(url, generation) {
  return loadMeshSource(url, generation, new STLLoader(), { color: 0xa7abb2, metalness: 0.06, roughness: 0.58 })
}

function loadPLYModel(url, generation) {
  return loadMeshSource(url, generation, new PLYLoader(), { color: 0xa7abb2, metalness: 0.04, roughness: 0.62 })
}

function loadOBJModel(url, generation) {
  return loadSourceBytes(url, generation, bytes => {
    const object = new OBJLoader().parse(new TextDecoder().decode(bytes))
    applyFallbackMaterial(object)
    return object
  })
}

function loadFBXModel(url, generation) {
  return loadSourceBytes(url, generation, bytes => {
    const object = new FBXLoader().parse(bytes, '')
    applyFallbackMaterial(object)
    return object
  })
}

function applyFallbackMaterial(object) {
  object?.traverse?.((node) => {
    if (!node.isMesh || node.material) return
    node.material = new THREE.MeshStandardMaterial({
      color: 0xa7abb2,
      metalness: 0.04,
      roughness: 0.62
    })
  })
}

function disposeScene() {
  modelLoadGeneration++
  managedModelRequest?.abort()
  managedModelRequest = null
  window.cancelAnimationFrame(animationFrame)
  resizeObserver?.disconnect()
  resizeObserver = null
  clearModel()
  controls?.removeEventListener?.('end', emitCameraViewState)
  controls?.removeEventListener?.('change', requestFrame)
  controls?.dispose()
  renderer?.dispose()
  renderer?.domElement?.remove()
  renderer = null
  scene = null
  camera = null
  controls = null
}

watch(sourceURL, (url) => loadModel(url), { immediate: true })
onBeforeUnmount(disposeScene)
</script>

<style scoped>
.three-preview {
  position: relative;
  flex: 1;
  min-height: 0;
  overflow: hidden;
  background:
    linear-gradient(180deg, color-mix(in srgb, var(--addp-bg-secondary) 78%, transparent), var(--addp-bg-primary));
  border: 1px solid var(--addp-border-color-light);
}

.three-viewport {
  width: 100%;
  height: 100%;
}

.three-viewport :deep(canvas) {
  display: block;
  width: 100%;
  height: 100%;
}

.three-status {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  padding: 24px;
  color: var(--addp-text-secondary);
  background: color-mix(in srgb, var(--addp-bg-primary) 70%, transparent);
}

.three-status.is-error {
  color: var(--el-color-danger);
}

.three-summary {
  position: absolute;
  left: 12px;
  bottom: 12px;
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  max-width: calc(100% - 24px);
}

.three-summary span {
  padding: 4px 8px;
  border-radius: 4px;
  color: var(--addp-text-secondary);
  background: color-mix(in srgb, var(--addp-bg-primary) 84%, transparent);
  border: 1px solid var(--addp-border-color-light);
  font-size: 12px;
}
</style>

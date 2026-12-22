<template>
  <section ref="host" class="netcdf-globe">
    <el-form v-if="normal" inline size="small" class="controls" @submit.prevent="readPoint">
      <el-form-item :label="t('gridPreview.globeDepth')">
        <select :value="layer" :aria-label="t('gridPreview.globeDepth')" :disabled="!overview" @change="seek(Number($event.target.value))">
          <option v-for="(depth, index) in overview?.globe.depth" :key="index" :value="index">
            {{ depthLabel(depth) }} km
          </option>
        </select>
        <input v-if="lastLayer > 0" class="depth-slider" type="range" min="0" :max="lastLayer" step="1"
          :value="layer" :aria-label="t('manager.netcdfGlobe.depthSlider')" :aria-valuetext="depthLabel(overview.globe.depth[layer]) + ' km'"
          @input="scrub" @change="seek(Number($event.target.value))" />
        <el-button v-if="lastLayer > 0" native-type="button" :disabled="loading && !playing" @click="playing ? pause() : play()">
          {{ t(playing ? 'manager.netcdfGlobe.pause' : 'manager.netcdfGlobe.play') }}
        </el-button>
      </el-form-item>
      <el-form-item :label="t('gridPreview.globeLatitude')">
        <el-input-number v-model="latitude" :min="-90" :max="90" :precision="2" :aria-label="t('gridPreview.globeLatitude')" />
      </el-form-item>
      <el-form-item :label="t('gridPreview.globeLongitude')">
        <el-input-number v-model="longitude" :min="-180" :max="360" :precision="2" :aria-label="t('gridPreview.globeLongitude')" />
      </el-form-item>
      <el-button native-type="submit" :disabled="!overview || (loading && !playing) || latitude == null || longitude == null" :loading="reading">
        {{ t('gridPreview.globeReadPoint') }}
      </el-button>
    </el-form>
    <div class="display-controls">
      <label>{{ t('gridPreview.palette') }}
        <select v-model="palette"><option value="blueRed">{{ t('manager.netcdfGlobe.blueRed') }}</option>
          <option value="violetOrange">{{ t('manager.netcdfGlobe.violetOrange') }}</option>
        </select>
      </label>
      <label>{{ t('manager.netcdfGlobe.range') }}
        <select v-model.number="limit">
          <option v-for="step in [1, 2, 4, 8]" :key="step" :value="step">±{{ step }}%</option>
        </select>
      </label>
      <label>{{ t('gridPreview.opacity') }}
        <input v-model.number="opacity" type="range" min="10" max="100" /> <output>{{ opacity }}%</output>
      </label>
      <label>{{ t('manager.netcdfGlobe.depthScale') }}
        <input v-model.number="depthScale" type="range" min="50" :max="depthScaleMax" step="5" /> <output>{{ depthScale }}%</output>
      </label>
      <label v-if="normal"><input v-model="showSections" type="checkbox" :disabled="!overview" />
        {{ t('manager.netcdfGlobe.sections') }}
      </label>
      <el-button v-if="!path.active" size="small" :disabled="!overview" @click="switchRegion">
        {{ t(cut.active ? 'manager.netcdfGlobe.region.leave' : 'manager.netcdfGlobe.region.open') }}
      </el-button>
      <el-button v-if="!cut.active" size="small" :disabled="!overview" @click="switchPath">
        {{ t(path.active ? 'manager.netcdfGlobe.region.leave' : 'manager.netcdfGlobe.path.open') }}
      </el-button>
      <el-button size="small" :disabled="!overview" @click="resetCamera">{{ t('manager.netcdfGlobe.resetCamera') }}</el-button>
      <el-button class="fullscreen-toggle" size="small" :disabled="fullscreenPending" @click="toggleFullscreen">
        {{ t(isFullscreen ? 'manager.netcdfGlobe.exitFullscreen' : 'manager.netcdfGlobe.fullscreen') }}
      </el-button>
    </div>
    <div v-if="path.active" class="display-controls path-controls">
      <template v-if="!path.ready">
        <el-button size="small" :disabled="!path.vertices.length" @click="path.vertices = path.vertices.slice(0, -1); error = ''">
          {{ t('manager.netcdfGlobe.region.undo') }}
        </el-button>
        <el-button size="small" type="primary" :disabled="path.vertices.length < 2" @click="finishPath">
          {{ t('manager.netcdfGlobe.path.build') }}
        </el-button>
        <span class="region-hint">{{ t('manager.netcdfGlobe.path.draw') }}</span>
      </template>
      <el-button size="small" :disabled="!path.vertices.length" @click="clearPath(); error = ''">{{ t('manager.netcdfGlobe.path.clear') }}</el-button>
      <output>{{ t('manager.netcdfGlobe.region.vertices', { count: path.vertices.length }) }}</output>
      <span v-if="plan">{{ plan.length.toFixed(1) }} km</span>
      <span v-if="path.failed" role="alert">{{ t('manager.netcdfGlobe.path.failed') }}</span>
      <el-button v-if="path.failed" size="small" @click="retry">{{ t('manager.netcdfGlobe.profileRetry') }}</el-button>
      <span v-else-if="path.ready && !section">{{ t('manager.netcdfGlobe.profileLoading') }}</span>
    </div>
    <div v-if="cut.active" class="region-controls">
      <div class="display-controls">
        <el-button size="small" :disabled="cut.closed || !cut.vertices.length" @click="undoRegion">
          {{ t('manager.netcdfGlobe.region.undo') }}
        </el-button>
        <el-button size="small" :disabled="cut.closed || cut.vertices.length < 3" @click="closeRegion">
          {{ t('manager.netcdfGlobe.region.close') }}
        </el-button>
        <el-button size="small" :disabled="!cut.vertices.length" @click="beginRegion">{{ t('manager.netcdfGlobe.region.clear') }}</el-button>
        <output>{{ t('manager.netcdfGlobe.region.vertices', { count: cut.vertices.length }) }}</output>
        <span v-if="!cut.closed" class="region-hint">{{ t('manager.netcdfGlobe.region.draw') }}</span>
      </div>
      <div class="display-controls">
        <label>{{ t('manager.netcdfGlobe.region.top') }}
          <select v-model.number="cut.top">
            <option v-for="entry in regionLayers" :key="entry.index" :value="entry.index" :disabled="entry.depth >= regionDepth(cut.bottom)">
              {{ depthLabel(entry.depth) }} km
            </option>
          </select>
        </label>
        <label>{{ t('manager.netcdfGlobe.region.bottom') }}
          <select v-model.number="cut.bottom">
            <option v-for="entry in regionLayers" :key="entry.index" :value="entry.index" :disabled="entry.depth <= regionDepth(cut.top)">
              {{ depthLabel(entry.depth) }} km
            </option>
          </select>
        </label>
        <label>{{ t('manager.netcdfGlobe.region.keep') }}
          <select v-model="cut.keep">
            <option value="inside">{{ t('manager.netcdfGlobe.region.inside') }}</option>
            <option value="outside">{{ t('manager.netcdfGlobe.region.outside') }}</option>
          </select>
        </label>
        <label>{{ t('manager.netcdfGlobe.region.faces') }}
          <select v-model="cut.faces">
            <option v-for="face in ['all', 'openTop', 'bottomOnly']" :key="face" :value="face">
              {{ t('manager.netcdfGlobe.region.' + face) }}
            </option>
          </select>
        </label>
      </div>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <div class="globe-workspace">
      <div class="surface" v-loading="(loading && !playing) || cut.loading">
        <div ref="surface" class="viewport" :class="{ drawing: (cut.active && !cut.closed) || (path.active && !path.ready) }" :aria-label="t('gridPreview.globe')" />
        <span v-for="badge in badges" :key="badge.slot" class="pin-badge" aria-hidden="true"
          :style="{ left: badge.left, top: badge.top, backgroundColor: badge.color }">{{ badge.slot }}</span>
        <output v-if="point && normal" class="point">
          {{ point.latitude }}°, {{ point.longitude }}° · {{ depthLabel(point.depth) }} km ·
          <strong data-testid="netcdf-globe-point">{{ point.value === null ? t('gridPreview.missing') : point.value + ' %' }}</strong>
        </output>
      </div>
      <NetCDFPathSection v-if="cursor" :plan="plan" :section="section" :globe="overview.globe"
        :cursor="cursor" :depth-label="depthLabel" :palette="palette" :limit="limit"
        @hover="hover = $event" @select="select" />
      <NetCDFDepthProfile v-if="overview && normal" :target="profile" :pins="pins"
        @update:pins="updatePins" @locate="locatePin"
        :layer="overview.selection.indices[0]" :depth-label="depthLabel" :load-slice="loadSlice" @select="seek" />
    </div>
    <div v-if="overview" class="legend">
      <span>{{ -limit }}%</span><span class="scale" :style="{ background: legendGradient }" /><span>{{ limit }}%</span>
    </div>
    <div v-if="sectionsVisible" class="sections" v-loading="sectionsLoading">
      <figure v-for="(section, index) in sections" :key="section.axis">
        <figcaption>
          {{ t(section.title) }} · {{ sectionResults[index]?.coordinate ?? '—' }}°
        </figcaption>
        <div class="section-body">
          <div v-if="sectionResults[index]" class="section-depth">
            <span>{{ depthLabel(sectionResults[index].range[0]) }} km</span>
            <span>{{ depthLabel(sectionResults[index].range[1]) }} km</span>
          </div>
          <div class="section-plot">
            <canvas v-show="sectionResults[index]" :ref="element => { sectionCanvases[index] = element }" :aria-label="t(section.title)" @click="selectSection($event, index)" />
            <span v-if="markers[index]" class="section-marker" :style="{ top: markers[index].top, left: markers[index].left }" />
          </div>
        </div>
        <footer v-if="sectionResults[index]">
          <span>{{ index === 0 ? '−180°' : '−90°' }}</span>
          <span>{{ t(index === 0 ? 'gridPreview.globeLongitude' : 'gridPreview.globeLatitude') }}</span>
          <span>{{ index === 0 ? '180°' : '90°' }}</span>
        </footer>
      </figure>
    </div>
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, onBeforeUnmount, reactive, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useElementFullscreen } from '@addp/common-frontend'
import {
  AmbientLight, BufferGeometry, CanvasTexture, Color, DirectionalLight, DoubleSide, Float32BufferAttribute, Group,
  Line, LineBasicMaterial, LinearFilter, Mesh, MeshBasicMaterial, MeshLambertMaterial, PerspectiveCamera,
  Raycaster, RepeatWrapping, Scene, Sphere, SphereGeometry, SRGBColorSpace, Vector2, Vector3, WebGLRenderer
} from 'three'
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js'
import { globeCoordinate, globeGradient, globePosition as position, globeSliceSelection, nearestCoordinate, profilePins, profileSlots, readGlobeLayer, readGlobePoint, readSliceBatch, renderGlobeSlice } from '@/utils/netcdfGlobe'
import { curtainWall, globeRegion, globeRegionLine, globeRegionMesh, maxRegionVertices, regionCurtain } from '@/utils/netcdfGlobeRegion'
import { sections, sectionPlan, regionWindows, prepareGlobe, startRestore } from '@/utils/netcdfGlobeRestore'
import coastlines from './netcdf-coastlines.json'
import { earthRadius, pathDirections } from '@/utils/netcdfGlobePath'
import { useNetCDFPath } from './useNetCDFPath'
import NetCDFPathSection from './NetCDFPathSection.vue'
import NetCDFDepthProfile from './NetCDFDepthProfile.vue'

const props = defineProps({
  variable: { type: Object, required: true },
  loadSlice: { type: Function, required: true },
  takePrepared: Function,
  initialView: { type: Object, default: () => ({}) }
})
const emit = defineEmits(['change-view'])
const { t } = useI18n()
const host = ref(null)
const { isFullscreen, pending: fullscreenPending, toggleFullscreen } = useElementFullscreen(host, {
  onError: () => { error.value = t('manager.netcdfGlobe.fullscreenFailed') }
})
const surface = ref(null)
const overview = shallowRef(null)
const initial = props.initialView
const layer = ref(initial.layer ?? 0)
const lastLayer = computed(() => (overview.value?.globe.depth.length ?? 0) - 1)
const playing = ref(false)
let playbackTimer
let trackPoint = false
const latitude = ref(initial.latitude ?? 30)
const longitude = ref(initial.longitude ?? 45)
const palette = ref(initial.palette === 'violetOrange' ? 'violetOrange' : 'blueRed')
const limit = ref([1, 2, 4, 8].includes(initial.limit) ? initial.limit : 4)
const opacity = ref(initial.opacity ?? 84)
const depthScale = ref(initial.depth_scale ?? 100)
const showSections = ref(initial.sections === true)
const legendGradient = computed(() => globeGradient(palette.value))
const point = shallowRef(null)
const profile = shallowRef(null)
const pins = shallowRef([])
const badges = shallowRef([])
const error = ref('')
const loading = ref(false)
const reading = ref(false)
const sectionsLoading = ref(false)
const sectionResults = shallowRef([])
const sectionCanvases = []
let restore
function loadGlobeSlice(selection, signal) {
  return (restore?.load ?? props.loadSlice)(selection, signal)
}

const priorRegion = initial.region
const savedPolygon = globeRegion(priorRegion?.vertices)
const cut = reactive({
  active: priorRegion?.active === true,
  vertices: savedPolygon ? priorRegion.vertices.slice() : [],
  closed: Boolean(savedPolygon),
  top: priorRegion?.top,
  bottom: priorRegion?.bottom,
  keep: priorRegion?.keep === 'outside' ? 'outside' : 'inside',
  faces: ['openTop', 'bottomOnly'].includes(priorRegion?.faces) ? priorRegion.faces : 'all',
  loading: false
})
const { path, plan, section, settings, cursor, hover, select, clear: clearPath, retry } = useNetCDFPath(props, overview, layer)
const normal = computed(() => !cut.active && !path.active)
const sectionsVisible = computed(() => showSections.value && normal.value)
const polygon = computed(() => cut.closed ? globeRegion(cut.vertices) : null)
const cutPlan = computed(() => {
  const axes = overview.value?.globe
  if (!cut.active || !polygon.value || !axes || !(axes.depth[cut.top] < axes.depth[cut.bottom])) return null
  return regionCurtain(props.variable, axes, polygon.value, cut.top, cut.bottom)
})
const regionLayers = computed(() => (overview.value?.globe.depth || [])
  .map((depth, index) => ({ depth, index })).sort((a, b) => a.depth - b.depth))
let pathWall
let globeRequest, pointRequest, sectionRequest, renderer, observer, controls, sphere, reference, marker, camera
let walls = []
let pointerDown, render
let repaintFrame, renderFrame
let cutRequest, cutBundle, cutMesh, cutRim

// Resolve rounded label collisions once per axis, not once per option per frame.
const ambiguousLabels = computed(() => {
  const seen = new Set()
  const duplicates = new Set()
  for (const depth of overview.value?.globe.depth || []) {
    const label = depth.toFixed(2)
    if (seen.has(label)) duplicates.add(label)
    seen.add(label)
  }
  return duplicates
})

function depthLabel(depth) {
  const label = depth.toFixed(2)
  return ambiguousLabels.value.has(label) ? String(depth) : label
}

function report(errorValue) {
  error.value = errorValue?.response?.data?.error || errorValue?.message || t('gridPreview.failed')
}

function radiusAt(depth) {
  return 1 - depth / earthRadius * (depthScale.value / 100)
}

const depthScaleMax = computed(() => {
  const depths = overview.value?.globe.depth
  return depths ? Math.max(100, Math.min(150, 5 * Math.floor(0.99 * earthRadius / Math.max(...depths) * 20))) : 150
})

const selectedDepth = computed(() => overview.value?.globe.depth[overview.value.selection.indices[0]])
const markers = computed(() => sectionResults.value.map((result, index) => {
  const [top, bottom] = result.range
  const depth = selectedDepth.value
  if (depth == null || depth < top || depth > bottom || bottom === top) return null
  const value = index === 0 ? longitude.value : latitude.value
  if (value == null) return null
  const normalised = index === 0 ? ((value + 180) % 360 + 360) % 360 - 180 : value
  const span = index === 0 ? 180 : 90
  return { left: `${(normalised + span) / (2 * span) * 100}%`, top: `${(depth - top) / (bottom - top) * 100}%` }
}))

function stopPlayback() {
  if (!playing.value) return
  playing.value = false
  clearTimeout(playbackTimer)
  globeRequest?.abort()
  loading.value = false
  saveView()
}

function pause() {
  stopPlayback()
  if (trackPoint) readPoint()
}

function play() {
  playing.value = true
  advance()
}

async function advance() {
  const next = layer.value === lastLayer.value ? 0 : layer.value + 1
  if (!await load(next) || !playing.value) return
  if (next === lastLayer.value) return pause()
  playbackTimer = setTimeout(advance, 600)
}

function onVisibilityChange() {
  if (document.hidden) stopPlayback()
}

// Preview the depth label while dragging. Only request a slice on commit.
function scrub(event) {
  stopPlayback()
  globeRequest?.abort()
  loading.value = false
  layer.value = Number(event.target.value)
}

async function seek(index) {
  stopPlayback()
  layer.value = index
  const tracked = normal.value && trackPoint ? profile.value : null
  if (await load(index, tracked) && trackPoint && !point.value) await readPoint()
}

async function load(index, tracked) {
  pointRequest?.abort()
  reading.value = false
  point.value = null
  loading.value = true
  error.value = ''
  globeRequest?.abort()
  const request = new AbortController()
  globeRequest = request
  try {
    const plane = globeSliceSelection(props.variable, index)
    const early = !overview.value && (props.takePrepared?.() ||
      prepareGlobe(props.variable, initial, props.loadSlice))
    const read = early?.load || props.loadSlice
    const loadingPlane = readGlobeLayer(plane, read, request.signal, tracked)
    if (!overview.value) {
      restore = startRestore(props.variable, initial, plane, read)
      early?.clear()
    }
    const { layer: result, point: sample } = await loadingPlane
    if (request.signal.aborted) return
    const firstLayer = !overview.value
    const expectedVersion = overview.value?.source_version || initial.source_version
    if (expectedVersion && result.source_version !== expectedVersion) {
      throw new Error(t('manager.explorer.previewFailure.sourceRefresh.title'))
    }
    if (result.globe.batch_supported !== true) restore?.clear()
    layer.value = index
    overview.value = result
    // Editing coordinates invalidates the tracked column while the layer is in flight.
    if (sample && profile.value === tracked) point.value = sample
    if (firstLayer && initial.pins?.length) pins.value = profilePins(initial.pins, result.globe)
    const shallowest = regionLayers.value[0], deepest = regionLayers.value.at(-1)
    if (!(regionDepth(cut.top) < regionDepth(cut.bottom))) {
      cut.top = regionDepth(layer.value) < deepest.depth ? layer.value : shallowest.index
      cut.bottom = deepest.index
    }
    depthScale.value = Math.min(depthScale.value, depthScaleMax.value)
    paintGlobe()
    if (firstLayer && ((cut.active && polygon.value) || (path.active && plan.value))) resetCamera()
    if (!playing.value) saveView()
    return true
  } catch (failure) {
    if (!request.signal.aborted) {
      if (overview.value) layer.value = overview.value.selection.indices[0]
      profile.value = null
      stopPlayback()
      report(failure)
    }
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

function paintGlobe() {
  if (!sphere || !overview.value) return
  const texture = sphere.material.map || new CanvasTexture(document.createElement('canvas'))
  renderGlobeSlice(overview.value, ['latitude', 'longitude'], palette.value, limit.value, texture.image, [360, 180])
  if (!sphere.material.map) {
    texture.colorSpace = SRGBColorSpace
    texture.wrapS = RepeatWrapping
    texture.minFilter = LinearFilter
    sphere.material.map = texture
    sphere.material.needsUpdate = true
  }
  texture.needsUpdate = true
  updatePresentation()
}

function updatePresentation() {
  if (!overview.value || !sphere) return
  sphere.visible = !(cut.active && cutMesh) && !pathWall
  sphere.scale.setScalar(radiusAt(selectedDepth.value))
  sphere.material.opacity = opacity.value / 100
  sphere.material.depthWrite = opacity.value === 100
  marker.visible = Boolean(cursor.value || (normal.value && point.value))
  if (cursor.value) {
    marker.position.copy(plan.value.stations[cursor.value.station]).multiplyScalar(radiusAt(regionDepth(cursor.value.layer)))
  } else if (point.value) {
    marker.position.copy(position(point.value.longitude, point.value.latitude, radiusAt(point.value.depth) + 0.006))
  }
  render()
}

async function readPoint() {
  stopPlayback()
  if (!overview.value || loading.value || latitude.value == null || longitude.value == null) return
  trackPoint = true
  const { globe, selection } = overview.value
  const y = nearestCoordinate(globe.latitude, latitude.value)
  const x = nearestCoordinate(globe.longitude, longitude.value, true)
  const depth = selectedDepth.value
  pointRequest?.abort()
  const request = new AbortController()
  pointRequest = request
  point.value = null
  error.value = ''
  reading.value = true
  try {
    const target = { globe, x, y, variable: props.variable, version: overview.value.source_version }
    const { value, samples } = await readGlobePoint(target, selection, loadGlobeSlice, request.signal,
      !profile.value && !pins.value.length && normal.value)
    if (!request.signal.aborted) {
      point.value = { latitude: globe.latitude[y], longitude: globe.longitude[x], depth, value }
      if (!profile.value) profile.value = { ...target, samples }
      updatePresentation()
    }
  } catch (failure) {
    if (!request.signal.aborted) {
      profile.value = null
      report(failure)
    }
  } finally {
    if (!request.signal.aborted) reading.value = false
  }
}

function updatePins(next) {
  pins.value = next
  saveView()
}

function locatePin({ x, y }) {
  stopPlayback()
  latitude.value = overview.value.globe.latitude[y]
  const lon = overview.value.globe.longitude[x]
  longitude.value = lon > 180 ? lon - 360 : lon
  camera.position.copy(position(lon, latitude.value, camera.position.length()))
  controls.update()
  render()
  readPoint()
}

// Project after the camera matrices update. Hide labels behind the visible shell.
function projectPins() {
  if (plan.value) {
    badges.value = plan.value.turns.map((station, i) => {
      const vertex = plan.value.stations[station].clone().multiplyScalar(1.05).project(camera)
      return { slot: String.fromCharCode(65 + i), left: (vertex.x + 1) * 50 + '%',
        top: (1 - vertex.y) * 50 + '%', color: 'var(--el-color-primary)' }
    })
    return
  }
  if (!pins.value.length || !overview.value || !normal.value || !profile.value) {
    if (badges.value.length) badges.value = []
    return
  }
  const { longitude, latitude } = overview.value.globe
  const radius = radiusAt(selectedDepth.value)
  const visible = []
  for (const { x, y, slot, hidden } of pins.value) {
    if (hidden) continue
    const vertex = position(longitude[x], latitude[y], radius)
    if (vertex.dot(camera.position) <= radius * radius) continue
    vertex.project(camera)
    visible.push({ slot, left: (vertex.x + 1) * 50 + '%', top: (1 - vertex.y) * 50 + '%',
      color: 'var(--el-color-' + profileSlots[slot] + ')' })
  }
  badges.value = visible
}

function saveView() {
  if (!overview.value || latitude.value == null || longitude.value == null) return
  emit('change-view', {
    layer: overview.value.selection.indices[0],
    latitude: latitude.value,
    cell: overview.value.globe.batch_supported ? sectionIndices.value.split(',').map(Number) : undefined,
    longitude: longitude.value,
    palette: palette.value,
    limit: limit.value,
    opacity: opacity.value,
    depth_scale: depthScale.value,
    sections: showSections.value,
    pins: pins.value,
    path: settings.value,
    region: cut.closed ? { active: cut.active, vertices: cut.vertices, top: cut.top, bottom: cut.bottom,
      keep: cut.keep, faces: cut.faces,
      columns: overview.value.globe.batch_supported ? cutPlan.value?.selection.curtain.columns : undefined } : (cut.active ? { active: true } : null)
  })
}

watch([latitude, longitude, palette, limit, opacity, depthScale, showSections], saveView)
watch([pins, profile], projectPins)
watch(settings, saveView)

async function selectSection(event, index) {
  const section = sectionResults.value[index]
  if (!section || sectionsLoading.value) return
  stopPlayback()
  const { left, top, width, height } = event.currentTarget.getBoundingClientRect()
  const span = index === 0 ? 180 : 90
  const coordinate = span * (2 * (event.clientX - left) / width - 1)
  if (index === 0) longitude.value = Number(coordinate.toFixed(2))
  else latitude.value = Number(coordinate.toFixed(2))
  const depth = section.range[0] + (section.range[1] - section.range[0]) * (event.clientY - top) / height
  const nextLayer = nearestCoordinate(overview.value.globe.depth, depth)
  if (nextLayer !== layer.value) {
    layer.value = nextLayer
    if (!await load(nextLayer)) return
  }
  if (layer.value === nextLayer) await readPoint()
}

const sectionIndices = computed(() => {
  const axes = overview.value?.globe
  if (!axes || latitude.value == null || longitude.value == null) return ''
  return [nearestCoordinate(axes.latitude, latitude.value), nearestCoordinate(axes.longitude, longitude.value, true)].join(',')
})

watch(sectionIndices, () => {
  pointRequest?.abort()
  reading.value = false
  point.value = null
  profile.value = null
}, { flush: 'sync' })

function loadWindows(windows, signal) {
  const { globe, source_version: version } = overview.value
  return readSliceBatch(windows, loadGlobeSlice, signal, { globe, version })
}

async function loadSections(fixed, signal) {
  const { windows, plans } = sectionPlan(props.variable, fixed, lastLayer.value)
  const slices = await loadWindows(windows, signal)
  return plans.map(({ axis, index, tail }, i) => {
    const slice = slices[index]
    const coordinate = slice.globe[axis][fixed[i]]
    return { slice: tail ? { ...slice, lastRow: slices[index + 1] } : slice, coordinate }
  })
}

watch([sectionsVisible, sectionIndices], async ([visible, indices]) => {
  sectionRequest?.abort()
  if (!visible || !indices) {
    clearWalls()
    sectionResults.value = []
    sectionsLoading.value = false
    render?.()
    return
  }

  const fixed = indices.split(',').map(Number)
  const request = new AbortController()
  sectionRequest = request
  sectionsLoading.value = true
  error.value = ''
  try {
    const results = await loadSections(fixed, request.signal)
    if (request.signal.aborted) return
    sectionResults.value = results.map(({ slice, coordinate }, index) => {
      const { rowRange } = renderGlobeSlice(slice, ['depth', sections[index].column], palette.value, limit.value, sectionCanvases[index], [360, 160])
      return { slice, coordinate, range: rowRange }
    })
    paintWalls()
  } catch (failure) {
    if (!request.signal.aborted) {
      sectionResults.value = []
      clearWalls()
      render()
      report(failure)
    }
  } finally {
    if (!request.signal.aborted) sectionsLoading.value = false
  }
}, { flush: 'post' })

function clearWalls() {
  for (const wall of walls) {
    wall.removeFromParent()
    wall.geometry.dispose()
    wall.material.map.dispose()
    wall.material.dispose()
  }
  walls = []
}

function paintWalls() {
  clearWalls()
  walls = sectionResults.value.map(({ coordinate, range }, index) => {
    const span = index === 0 ? 180 : 90
    const [top, bottom] = range.map(radiusAt)
    const positions = [], uv = [], triangles = []
    const steps = 120
    for (let step = 0; step <= steps; step++) {
      const progress = step / steps
      const angle = -span + 2 * span * progress
      const [lon, lat] = index === 0 ? [angle, coordinate] : [coordinate, angle]
      positions.push(...position(lon, lat, top), ...position(lon, lat, bottom))
      uv.push(progress, 1, progress, 0)
      const offset = step * 2
      if (step < steps) triangles.push(offset, offset + 1, offset + 2, offset + 1, offset + 3, offset + 2)
    }
    const geometry = new BufferGeometry()
    geometry.setAttribute('position', new Float32BufferAttribute(positions, 3))
    geometry.setAttribute('uv', new Float32BufferAttribute(uv, 2))
    geometry.setIndex(triangles)
    const texture = new CanvasTexture(sectionCanvases[index])
    texture.colorSpace = SRGBColorSpace
    const wall = new Mesh(geometry, new MeshBasicMaterial({ map: texture, side: DoubleSide, alphaTest: 0.5 }))
    sphere.parent.add(wall)
    return wall
  })
  render()
}

watch([palette, limit], () => {
  cancelAnimationFrame(repaintFrame)
  repaintFrame = requestAnimationFrame(() => {
    paintGlobe()
    sectionResults.value.forEach(({ slice }, index) => {
      renderGlobeSlice(slice, ['depth', sections[index].column], palette.value, limit.value, sectionCanvases[index], [360, 160])
      walls[index].material.map.needsUpdate = true
    })
    paintRegion()
    paintPath()
    render?.()
  })
})

watch([opacity, point], () => {
  for (const mesh of pathWall ? [pathWall] : cutMesh?.group.children ?? []) {
    mesh.material.opacity = opacity.value / 100
    mesh.material.depthWrite = opacity.value === 100
  }
  updatePresentation()
})
watch(depthScale, () => {
  updatePresentation()
  if (walls.length) paintWalls()
  if (cutMesh) paintRegion()
  if (pathWall) paintPath()
})

function resetCamera() {
  controls.target.set(0, 0, 0)
  if (path.active && plan.value) {
    const { stations, distances, length } = plan.value
    const mid = nearestCoordinate(distances, length / 2)
    const centre = stations[mid]
    const side = centre.clone().cross(stations[mid + 1] ?? stations[mid - 1]).normalize()
    // Look slightly up from the shallow edge, so depth increases down the screen.
    if (side.y > 0) side.negate()
    camera.position.copy(centre).addScaledVector(side, 0.85).normalize().multiplyScalar(3.8)
  } else if (cut.active && polygon.value && cut.keep === 'inside') {
    const { centre, east, north, directions } = polygon.value
    const topRadius = radiusAt(regionDepth(cut.top)), bottomRadius = radiusAt(regionDepth(cut.bottom))
    const middle = (topRadius + bottomRadius) / 2
    controls.target.copy(centre).multiplyScalar(middle)
    const extent = Math.max(topRadius - bottomRadius, ...directions.map(point => point.distanceTo(centre) * topRadius))
    const distance = Math.max(1.4, Math.min(4, extent * 3.6))
    const direction = centre.clone().addScaledVector(east, 1).addScaledVector(north, 0.4).normalize()
    camera.position.copy(controls.target).addScaledVector(direction, distance)
  } else {
    camera.position.copy(position(74, 28, 3.8))
  }
  controls.update()
  render()
}

function regionDepth(index) {
  return overview.value?.globe.depth[index]
}

function switchRegion() {
  stopPlayback()
  cut.active = !cut.active
  error.value = ''
  resetCamera()
}

function beginRegion() {
  cut.closed = false
  cut.vertices = []
  error.value = ''
}

function undoRegion() {
  cut.vertices = cut.vertices.slice(0, -1)
  error.value = ''
}

function closeRegion() {
  if (!globeRegion(cut.vertices)) {
    error.value = t('manager.netcdfGlobe.region.invalid')
    return
  }
  cut.closed = true
  resetCamera()
}

function switchPath() {
  stopPlayback()
  path.active = !path.active
  error.value = ''
  resetCamera()
  if (!path.active && !point.value && trackPoint) readPoint()
}

function finishPath() {
  if (!pathDirections(path.vertices)) {
    error.value = t('manager.netcdfGlobe.path.invalid')
    return
  }
  error.value = ''
  path.layer = overview.value.selection.indices[0]
  path.ready = true
  resetCamera()
}

function clearPathWall() {
  if (!pathWall) return
  pathWall.removeFromParent()
  pathWall.geometry.dispose()
  pathWall.material.map.dispose()
  pathWall.material.dispose()
  pathWall = null
}

function paintPath() {
  clearPathWall()
  if (section.value && path.active) {
    pathWall = curtainWall(section.value, section.value, radiusAt, palette.value, limit.value, opacity.value / 100, false)
    sphere.parent.add(pathWall)
  }
  updatePresentation()
}
watch(section, paintPath)
watch(cursor, updatePresentation)

function addVertex(direction) {
  const drawing = path.active ? path : cut
  if (path.active ? path.ready : cut.closed) return
  if (drawing.vertices.length === maxRegionVertices) {
    error.value = t(path.active ? 'manager.netcdfGlobe.path.limit' : 'manager.netcdfGlobe.region.limit', { count: maxRegionVertices })
    return
  }
  const vertex = globeCoordinate(direction).map(value => Number(value.toFixed(4)))
  const previous = drawing.vertices.at(-1)
  if (previous && direction.angleTo(position(...previous)) < 0.001) return
  drawing.vertices = [...drawing.vertices, vertex]
  error.value = ''
}

function disposeRegionOutline() {
  if (!cutRim) return
  cutRim.removeFromParent()
  for (const part of cutRim.children) {
    part.geometry.dispose()
    part.material.dispose()
  }
  cutRim = null
}

function paintRegionOutline() {
  disposeRegionOutline()
  const vertices = path.active ? path.vertices : cut.vertices
  if (sphere && !normal.value && vertices.length) {
    cutRim = globeRegionLine(vertices, cut.active && cut.closed, marker.material.color)
    sphere.parent.add(cutRim)
  }
  render?.()
}

watch([() => path.active, () => path.vertices], () => {
  paintRegionOutline()
  updatePresentation()
})
watch([() => cut.active, () => cut.vertices, () => cut.closed], () => {
  paintRegionOutline()
  saveView()
})

watch(cutPlan, async plan => {
  cutRequest?.abort()
  clearRegionMesh()
  cutBundle = null
  cut.loading = false
  updatePresentation()
  if (!plan) return

  const request = new AbortController()
  cutRequest = request
  cut.loading = true
  error.value = ''
  try {
    const windows = regionWindows(props.variable, cut.top, cut.bottom, plan.selection)
    const [topSlice, bottomSlice, curtainSlice] = await loadWindows(windows, request.signal)
    if (request.signal.aborted) return
    cutBundle = { topSlice, bottomSlice, curtainSlice, plan }
    paintRegion()
    saveView()
  } catch (failure) {
    if (!request.signal.aborted) report(failure)
  } finally {
    if (!request.signal.aborted) cut.loading = false
  }
})

function clearRegionMesh() {
  if (!cutMesh) return
  cutMesh.group.removeFromParent()
  for (const mesh of cutMesh.group.children) {
    mesh.geometry.dispose()
    mesh.material.map.dispose()
    mesh.material.dispose()
  }
  cutMesh = null
}

function paintRegion() {
  clearRegionMesh()
  if (!cut.active || !cutBundle || !polygon.value) return
  cutMesh = globeRegionMesh(polygon.value, cutBundle, radiusAt, {
    keep: cut.keep, palette: palette.value, limit: limit.value, opacity: opacity.value / 100
  })
  sphere.parent.add(cutMesh.group)
  applyRegionFaces()
}

function applyRegionFaces() {
  if (!cutMesh) return
  cutMesh.top.visible = cut.faces === 'all'
  cutMesh.wall.visible = cut.faces !== 'bottomOnly'
  updatePresentation()
}

watch(() => cut.keep, () => {
  if (cut.active && polygon.value) resetCamera()
  paintRegion()
  saveView()
})
watch(() => cut.faces, () => {
  applyRegionFaces()
  saveView()
})

function drawReference(scene, colour) {
  const referenceMaterial = opacity => {
    const material = new LineBasicMaterial({ color: colour, transparent: true, opacity, depthWrite: false })
    material.onBeforeCompile = shader => {
      shader.vertexShader = shader.vertexShader.replace('#include <common>', '#include <common>\nvarying vec3 earthPosition;')
        .replace('#include <begin_vertex>', '#include <begin_vertex>\nearthPosition = position;')
      shader.fragmentShader = shader.fragmentShader.replace('#include <common>', '#include <common>\nvarying vec3 earthPosition;')
        .replace('#include <alphatest_fragment>', `#include <alphatest_fragment>
          float horizon = dot(normalize(earthPosition), normalize(cameraPosition - earthPosition));
          diffuseColor.a *= mix(0.16, 1.0, smoothstep(-0.16, 0.16, horizon));
        `)
    }
    return material
  }
  const outline = referenceMaterial(0.72)
  const grid = referenceMaterial(0.22)
  const group = new Group()
  const add = (points, material) => {
    const line = new Line(new BufferGeometry().setFromPoints(points), material)
    line.renderOrder = 2
    group.add(line)
  }
  for (let lon = -180; lon < 180; lon += 30) {
    add(Array.from({ length: 91 }, (_, i) => position(lon, i * 2 - 90, 1.003)), grid)
  }
  for (let lat = -60; lat <= 60; lat += 30) {
    add(Array.from({ length: 181 }, (_, i) => position(i * 2 - 180, lat, 1.003)), grid)
  }
  for (const line of coastlines) add(line.map(([lon, lat]) => position(lon, lat, 1.005)), outline)
  scene.add(group)
  return group
}

onMounted(async () => {
  document.addEventListener('visibilitychange', onVisibilityChange)
  try {
    renderer = new WebGLRenderer({ antialias: true, alpha: true })
  } catch {
    error.value = t('gridPreview.globeWebGL')
    return
  }
  const firstLoad = load(layer.value)
  const scene = new Scene()
  camera = new PerspectiveCamera(36, 1, 0.01, 50)
  sphere = new Mesh(new SphereGeometry(1, 144, 72), new MeshLambertMaterial({ transparent: true, depthWrite: false }))
  sphere.visible = false
  sphere.renderOrder = 1
  scene.add(sphere, new AmbientLight(0xffffff, 1.9))
  const light = new DirectionalLight(0xffffff, 0.9)
  light.position.copy(position(55, 55, 3))
  scene.add(light)
  const styles = getComputedStyle(surface.value)
  const border = new Color(styles.color)
  reference = drawReference(scene, border)
  marker = new Mesh(new SphereGeometry(0.015, 16, 12), new MeshBasicMaterial({
    color: new Color(styles.getPropertyValue('--el-color-warning').trim()), depthTest: false
  }))
  marker.material.transparent = true
  marker.renderOrder = 6
  marker.visible = false
  scene.add(marker)
  surface.value.appendChild(renderer.domElement)
  renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
  controls = new OrbitControls(camera, renderer.domElement)
  controls.minDistance = 1.3
  controls.maxDistance = 7
  controls.enablePan = false
  // The first non-empty resize draws the latest scene at the actual viewport size.
  let sized = false
  const draw = () => {
    renderFrame = undefined
    renderer.render(scene, camera)
    projectPins()
  }
  render = () => {
    // Overview, sections and point can resolve in separate microtasks of one frame.
    if (sized) renderFrame ??= requestAnimationFrame(draw)
  }
  controls.addEventListener('change', render)
  camera.position.copy(position(74, 28, 3.8))
  controls.update()
  paintRegionOutline()
  observer = new ResizeObserver(() => {
    const { clientWidth, clientHeight } = surface.value
    if (!clientWidth || !clientHeight) return
    sized = true
    renderer.setSize(clientWidth, clientHeight)
    camera.aspect = clientWidth / clientHeight
    camera.updateProjectionMatrix()
    // Resizing clears the canvas. Repaint before the browser presents it.
    cancelAnimationFrame(renderFrame)
    draw()
  })
  observer.observe(surface.value)
  renderer.domElement.onpointerdown = event => { pointerDown = [event.clientX, event.clientY] }
  renderer.domElement.onpointerup = event => {
    if (!overview.value || (loading.value && !playing.value) || !pointerDown ||
        Math.hypot(event.clientX - pointerDown[0], event.clientY - pointerDown[1]) > 4) return
    const rect = renderer.domElement.getBoundingClientRect()
    const raycaster = new Raycaster()
    raycaster.setFromCamera(new Vector2(
      2 * (event.clientX - rect.left) / rect.width - 1,
      1 - 2 * (event.clientY - rect.top) / rect.height
    ), camera)
    if (!normal.value) {
      const hit = raycaster.ray.intersectSphere(new Sphere(new Vector3(), 1), new Vector3())
      if (hit) addVertex(hit.normalize())
      return
    }
    const hit = raycaster.intersectObject(sphere)[0]
    if (!hit) return
    const [lon, lat] = globeCoordinate(hit.point.normalize())
    latitude.value = Number(lat.toFixed(2))
    longitude.value = Number(lon.toFixed(2))
    readPoint()
  }
  if (await firstLoad) {
    if (normal.value && initial.layer != null && initial.latitude != null && initial.longitude != null) {
      void readPoint()
    }
    // Allow the section and curtain watchers to claim their requests.
    await nextTick()
  }
  restore?.clear()
  restore = null
})

onBeforeUnmount(() => {
  restore?.clear()
  document.removeEventListener('visibilitychange', onVisibilityChange)
  clearTimeout(playbackTimer)
  globeRequest?.abort()
  pointRequest?.abort()
  sectionRequest?.abort()
  cutRequest?.abort()
  clearPathWall()
  clearRegionMesh()
  disposeRegionOutline()
  cancelAnimationFrame(repaintFrame)
  cancelAnimationFrame(renderFrame)
  observer?.disconnect()
  controls?.dispose()
  clearWalls()
  const lineMaterials = new Set()
  reference?.traverse(line => {
    if (!line.isLine) return
    line.geometry.dispose()
    lineMaterials.add(line.material)
  })
  lineMaterials.forEach(material => material.dispose())
  marker?.material.dispose()
  marker?.geometry.dispose()
  sphere?.material.map?.dispose()
  sphere?.material.dispose()
  sphere?.geometry.dispose()
  renderer?.dispose()
  renderer?.domElement.remove()
})
</script>

<style scoped>
.netcdf-globe { display: flex; flex-direction: column; flex-grow: 1; container-type: inline-size; margin-block: 12px; background: var(--el-bg-color); color: var(--el-text-color-primary); }
.netcdf-globe:fullscreen {
  margin: 0;
  padding: 1rem;
  overflow: auto;
}
.netcdf-globe:fullscreen > * { flex-shrink: 0; }
.netcdf-globe:fullscreen .globe-workspace { flex: 1 0 20rem; height: auto; }
.globe-workspace { display: flex; gap: .75rem; flex: 1 0 auto; height: clamp(320px, 56vh, 700px); }
.globe-workspace:has(.comparisons) { min-height: 31rem; }
@container (max-width: 44rem) {
  .globe-workspace:has(.depth-profile, .path-section) { flex-direction: column; height: auto; min-height: 42rem; }
  .globe-workspace .depth-profile, .globe-workspace .path-section { flex-basis: 22rem; }
  .globe-workspace .depth-profile:has(.comparisons) { flex-basis: 32rem; }
  .globe-workspace .surface { min-height: 18rem; }
}
.depth-slider { width: clamp(6rem, 14vw, 15rem); margin-inline: .6rem; accent-color: var(--el-color-primary); }
.controls, .display-controls { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem 1rem; margin-bottom: .75rem; }
.controls .el-form-item, .display-controls .el-button { margin: 0; }
.display-controls .fullscreen-toggle { margin-left: auto; }
.display-controls label { display: inline-flex; max-width: 100%; flex-wrap: wrap; gap: .4rem; align-items: center; }
.display-controls input { max-width: 5rem; accent-color: var(--el-color-primary); }
.display-controls output { min-width: 3.2ch; }
.surface {
  position: relative;
  flex: 1;
  min-width: 0;
  background: radial-gradient(ellipse at 50% 40%, var(--el-fill-color), var(--el-bg-color));
  border: 1px solid var(--el-border-color-lighter);
  border-radius: var(--el-border-radius-base);
  overflow: hidden;
}
.viewport { position: absolute; inset: 0; color: var(--el-text-color-regular); }
.viewport.drawing { cursor: crosshair; }
.region-controls { margin-bottom: .75rem; }
.region-controls .display-controls:last-child { margin-bottom: 0; }
.region-hint { color: var(--el-text-color-secondary); }
.legend { display: flex; justify-content: center; gap: .6rem; align-items: center; margin: .75rem 0; font-variant-numeric: tabular-nums; }
.scale { width: min(36%, 18rem); height: .6rem; border-radius: 2px; }
.pin-badge {
  position: absolute;
  transform: translate(-50%, -50%);
  display: grid;
  place-items: center;
  width: 1.35rem;
  height: 1.35rem;
  border: 2px solid var(--el-bg-color);
  border-radius: 50%;
  color: var(--el-color-white);
  font-weight: 700;
  pointer-events: none;
}
.point {
  position: absolute;
  inset-inline-start: .7rem;
  inset-block-end: .7rem;
  padding: .4rem .6rem;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  font-variant-numeric: tabular-nums;
  pointer-events: none;
}
.sections { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 17rem), 1fr)); gap: .75rem; }
.sections figure { margin: 0; min-width: 0; }
.sections figcaption { margin-bottom: .4rem; font-weight: 600; }
.section-body { display: flex; gap: .5rem; }
.section-depth { flex: 0 0 auto; display: flex; flex-direction: column; justify-content: space-between; color: var(--el-text-color-secondary); }
.section-plot { position: relative; flex: 1; min-height: 6.25rem; border: 1px solid var(--el-border-color); }
.sections canvas { display: block; width: 100%; height: clamp(100px, 16vh, 220px); cursor: crosshair; }
.section-marker { position: absolute; width: 9px; height: 9px; transform: translate(-50%, -50%);
  border-radius: 50%; border: 1px solid var(--el-text-color-primary); background: var(--el-color-warning); }
.sections footer { display: flex; justify-content: space-between; gap: .5rem; color: var(--el-text-color-secondary); }
</style>

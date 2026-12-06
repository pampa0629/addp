<template>
  <div ref="target" class="wms-map" tabindex="0" :aria-label="title" />
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import Map from 'ol/Map'
import View from 'ol/View'
import Projection from 'ol/proj/Projection'
import ImageLayer from 'ol/layer/Image'
import ImageSource from 'ol/source/Image'
import { getHeight, getWidth } from 'ol/extent'
import 'ol/ol.css'
import client from '../api/client'

const props = defineProps({
  url: { type: String, required: true },
  extent: { type: Array, required: true },
  srs: { type: String, required: true },
  title: { type: String, required: true }
})
const emit = defineEmits(['failed'])
const target = ref(null)
const lifetime = new AbortController()
let map
let latest = 0

async function loadViewport(extent, resolution) {
  const request = ++latest
  // The published WMS accepts at most 2048 pixels per dimension.
  const scale = Math.max(resolution, getWidth(extent) / 2048, getHeight(extent) / 2048)
  const width = Math.max(1, Math.round(getWidth(extent) / scale))
  const height = Math.max(1, Math.round(getHeight(extent) / scale))
  try {
    const blob = await client.get(props.url, {
      params: {
        SERVICE: 'WMS', VERSION: '1.1.1', REQUEST: 'GetMap', LAYERS: 'map',
        STYLES: '', SRS: props.srs, BBOX: extent.join(','),
        WIDTH: width, HEIGHT: height, FORMAT: 'image/png'
      },
      responseType: 'blob', signal: lifetime.signal
    })
    const image = await createImageBitmap(blob)
    return { image, extent, resolution: [getWidth(extent) / width, getHeight(extent) / height], pixelRatio: 1 }
  } catch (error) {
    if (!lifetime.signal.aborted && request === latest) emit('failed', error)
    throw error
  }
}

onMounted(() => {
  const projection = props.srs === 'EPSG:0'
    ? new Projection({ code: props.srs, units: 'm', extent: props.extent })
    : props.srs
  const view = new View({ projection, extent: props.extent, showFullExtent: true, enableRotation: false })
  map = new Map({
    target: target.value, view, pixelRatio: 1,
    layers: [new ImageLayer({ extent: props.extent, source: new ImageSource({ projection, loader: loadViewport }) })]
  })
  view.fit(props.extent, { size: map.getSize() })
})
onBeforeUnmount(() => {
  lifetime.abort()
  map?.dispose()
})
</script>

<style scoped>
.wms-map { width: 100%; height: clamp(200px, 60vh, 600px); }
</style>

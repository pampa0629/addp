import { computed, reactive, shallowRef, watch } from 'vue'
import { nearestCoordinate, readDepthColumns } from '@/utils/netcdfGlobe'
import { pathDirections, pathPlan, pathSection } from '@/utils/netcdfGlobePath'

export function useNetCDFPath(props, overview, layer) {
  const saved = props.initialView.path
  const valid = pathDirections(saved?.vertices)
  const path = reactive({
    active: saved?.active === true && !props.initialView.region?.active,
    vertices: valid ? saved.vertices.slice() : [],
    ready: Boolean(valid),
    distance: valid && Number.isFinite(saved.distance) ? saved.distance : 0,
    layer: valid && Number.isInteger(saved.layer) ? saved.layer : null,
    failed: false
  })
  const plan = computed(() => {
    const points = path.active && path.ready && pathDirections(path.vertices)
    if (points && overview.value) return pathPlan(points, overview.value.globe)
    return null
  })
  const section = shallowRef(null)
  const hover = shallowRef(null)
  const cursor = computed(() => {
    if (!path.active || !plan.value || !section.value) return null
    return hover.value ?? { station: nearestCoordinate(plan.value.distances, path.distance), layer: path.layer }
  })
  const settings = computed(() => {
    if (!path.ready) return path.active ? { active: true } : null
    return { active: path.active, vertices: path.vertices.map(point => [...point]),
      distance: path.distance, layer: path.layer }
  })
  function select({ station, layer }) {
    hover.value = null
    path.distance = plan.value.distances[station]
    path.layer = layer
  }
  function clear() {
    path.ready = false
    path.vertices = []
    path.distance = 0
    path.layer = null
  }
  const revision = shallowRef(0)
  watch([plan, revision], async ([route], _, onCleanup) => {
    section.value = null
    hover.value = null
    path.failed = false
    if (!route) return
    const { globe, source_version: version } = overview.value
    if (globe.depth[path.layer] == null) path.layer = layer.value
    path.distance = route.distances[nearestCoordinate(route.distances, path.distance)]
    const request = new AbortController()
    onCleanup(() => request.abort())
    try {
      const columns = await readDepthColumns({ globe, version, variable: props.variable }, route.cells,
        props.loadSlice, request.signal, {
          layer: path.layer,
          preview: (partial, indices) => { section.value = pathSection(route, globe.depth, partial, indices) }
        })
      if (!request.signal.aborted) section.value = pathSection(route, globe.depth, columns, globe.depth.map((_, i) => i))
    } catch {
      if (request.signal.aborted) return
      section.value = null
      path.failed = true
    }
  })
  return { path, plan, section, cursor, hover, settings, select, clear, retry: () => revision.value++ }
}

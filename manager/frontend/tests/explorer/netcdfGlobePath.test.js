import { expect, it, vi } from 'vitest'
import { depthBands, readDepthColumns } from '../../src/utils/netcdfGlobe.js'
import { pathDirections, pathPlan, pathSection } from '../../src/utils/netcdfGlobePath.js'

const globe = {
  batch_supported: true,
  latitude: Array.from({ length: 181 }, (_, i) => i - 90),
  longitude: Array.from({ length: 360 }, (_, i) => i - 180),
  depth: Array.from({ length: 303 }, (_, i) => i * 10)
}
globe.depth[41] = 400.010009765625

it('follows short arcs at the dateline, keeps turns and reads repeated cells once', () => {
  const seam = pathPlan(pathDirections([[165, 32], [179, 36], [-166, 32]]), globe)
  expect(seam.length).toBeCloseTo(2814.27, 2)
  expect(seam.cells.every(cell => cell.x < 20 || cell.x > 340)).toBe(true)
  expect(seam.stations[0].distanceTo(seam.stations.at(-1))).toBeGreaterThan(0.1)
  const route = pathPlan(pathDirections([[45, 30], [75, 30], [45, 30]]), globe)
  expect(route.turns).toEqual([0, 52, 104])
  expect(route.distances.every((d, i) => !i || d > route.distances[i - 1])).toBe(true)
  expect(route.cells).toHaveLength(31)
  expect(route.offsets).toEqual(route.offsets.slice().reverse())
  expect(pathDirections([[1, 2], [1, 2]])).toBeNull()
  expect(pathDirections([[0, 0], [180, 0]])).toBeNull()
  expect(pathDirections([[1, 2], [1, 91]])).toBeNull()
  const long = pathPlan(pathDirections([[0, 0], [170, 45], [-30, 70], [60, -70]]), globe)
  expect(long.cells.length).toBeLessThanOrEqual(96)
  expect(long.turns).toHaveLength(4)
})

it('progressively fills a complete path without repeating depths or losing close layers', async () => {
  const plan = pathPlan(pathDirections([[88, 32], [104, 30], [113, 23], [141, 21]]), globe)
  expect(plan.stations).toHaveLength(103)
  expect(plan.cells).toHaveLength(59)
  const requests = []
  const target = { variable: { name: '/v' }, globe, version: 'file' }
  const read = selection => {
    const { columns, depth_indices } = selection.curtain
    requests.push(depth_indices)
    return { selection, source_version: 'file',
      values: depth_indices.map(z => columns.map((_, i) => String(z * 100 + i))),
      valid: depth_indices.map(z => columns.map(() => z !== 42)) }
  }
  const calls = []
  const load = (request, change = {}) => {
    calls.push(request.batch?.length ?? 1)
    const member = selection => ({ ...read(selection), ...change })
    return request.batch ? { format: 'netcdf', schema_version: 'gdal.netcdf.batch/v1',
      source_version: 'file', slices: request.batch.map(member) } : member(request)
  }
  let first
  const rows = await readDepthColumns(target, plan.cells, request => load(request), new AbortController().signal, {
    layer: 41, preview: (columns, indices) => {
      expect(calls).toEqual([1])
      first = pathSection(plan, globe.depth, columns, indices)
    }
  })
  expect(calls).toEqual([1, 3, 1])
  expect(requests.map(b => b.length)).toEqual([69, 58, 59, 58, 59])
  expect(first.layers).toEqual(expect.arrayContaining([0, 40, 41, 42, 302]))
  expect(first.values[first.layers.indexOf(42)][0]).toBeNull()
  expect(requests.flat().sort((a, b) => a - b)).toEqual(globe.depth.map((_, i) => i))
  const complete = pathSection(plan, globe.depth, rows, requests.flat())
  expect(complete.values[41][0]).toEqual('4100')
  expect(complete.values[41].at(-1)).toEqual('4158')
  for (const bad of [{ source_version: 'new' }, { selection: {} }, { values: [] }]) {
    await expect(readDepthColumns(target, plan.cells, request => load(request, bad),
      new AbortController().signal)).rejects.toThrow()
  }
})

it('balances one-layer tails and maps descending depth indices to physical depth', () => {
  for (const width of [3, 4, 32, 59, 96]) {
    const size = Math.min(128, Math.floor(4096 / width))
    for (const n of [2, size + 1, size * 2 + 1, 303]) {
      const depth = Array.from({ length: n }, (_, i) => n - i)
      for (const layer of [undefined, n - 1]) {
        const bands = depthBands(depth, width, layer)
        expect(bands.every(b => b.length >= 2 && b.length <= size)).toBe(true)
        expect(bands.flat().sort((a, b) => a - b)).toEqual(depth.map((_, i) => i))
      }
    }
  }
  const section = pathSection({ offsets: [0, 0] }, [400.01, 400], [[{ value: '8' }, { value: null }]], [0, 1])
  expect(section.layers).toEqual([1, 0])
  expect(section.values).toEqual([[null, null], ['8', '8']])
})

it('aborts a partial path on exit and drops the preview if a later band has a different version', async () => {
  const { effectScope, nextTick, shallowRef } = await import('vue')
  const { useNetCDFPath } = await import('../../src/components/explorer/useNetCDFPath.js')
  const scope = effectScope()
  const initialView = { path: { vertices: [[88, 32], [104, 30], [113, 23]], active: true, layer: 41, distance: 0 } }
  const overview = shallowRef(null)
  const pending = []
  const loadSlice = (selection, signal) => new Promise(resolve => pending.push({ selection, signal, resolve }))
  function respond(i, version) {
    const { selection: request, resolve } = pending[i]
    function build(selection) {
      const { depth_indices, columns } = selection.curtain
      return { selection, source_version: version, values: depth_indices.map(() => columns.map(() => '1')),
        valid: depth_indices.map(() => columns.map(() => true)) }
    }
    resolve(request.batch ? { format: 'netcdf', schema_version: 'gdal.netcdf.batch/v1',
      source_version: 'v1', slices: request.batch.map(build) } : build(request))
  }
  try {
    const { section, path, settings, cursor, retry } = scope.run(() => useNetCDFPath({
      initialView, variable: { name: '/v' }, loadSlice
    }, overview, shallowRef(0)))
    overview.value = { globe, source_version: 'v1' }
    await nextTick()
    respond(0, 'v1')
    await vi.waitFor(() => expect(cursor.value?.layer).toBe(41))
    expect(settings.value).toEqual(initialView.path)
    path.active = false
    await nextTick()
    expect(pending[1].signal.aborted).toBe(true)
    respond(1, 'v1')
    path.active = true
    await nextTick()
    expect(section.value).toBeNull()
    respond(2, 'v1')
    await vi.waitFor(() => expect(section.value).not.toBeNull())
    respond(3, 'v2')
    await vi.waitFor(() => expect(path.failed).toBe(true))
    expect(section.value).toBeNull()
    retry()
    await nextTick()
    expect(path.failed).toBe(false)
  } finally {
    scope.stop()
  }
  expect(pending.at(-1).signal.aborted).toBe(true)
})

import { expect, it, vi } from 'vitest'
import { globeSliceSelection, readGlobePoint, readSliceBatch } from '../../src/utils/netcdfGlobe.js'
import { prepareGlobe, regionWindows, sectionPlan, startRestore } from '../../src/utils/netcdfGlobeRestore.js'
import { globeRegion, regionCurtain } from '../../src/utils/netcdfGlobeRegion.js'

const variable = {
  name: '/v', preview: { axis_roles: ['depth', 'longitude', 'latitude'] },
  dimensions: [{ name: '/z', size: '303' }, { name: '/lon', size: '360' }, { name: '/lat', size: '181' }]
}
const globe = { batch_supported: true, depth: Array.from({ length: 303 }, (_, i) => i),
  longitude: Array.from({ length: 360 }, (_, i) => i - 180), latitude: Array.from({ length: 181 }, (_, i) => i - 90) }
const saved = { source_version: 'v1', variable: '/v', layer: 44, latitude: 30, longitude: 45, cell: [120, 225], sections: true }
const plane = globeSliceSelection(variable, 44)
const target = { variable, version: 'v1', x: 225, y: 120, globe }

it('starts no speculative reads for missing, invalid, unrelated or path state', () => {
  const load = vi.fn()
  for (const change of [{ cell: undefined }, { cell: [181, 0] }, { cell: [22, -1] },
    { cell: [0, 2.5] }, { cell: [0, 360] }, { path: { active: true } }, { variable: '/other' },
    { source_version: '' }, { layer: 43 }, { region: { active: true } }]) {
    startRestore(variable, { ...saved, ...change }, plane, load)
  }
  expect(load).not.toHaveBeenCalled()
})

it('uses one exact selection once, aborts discarded sections and never retries errors or changed versions', async () => {
  for (const changed of [false, true]) {
    const load = vi.fn(async () => {
      if (!changed) throw new Error('denied')
      return { source_version: 'v2' }
    })
    const restore = startRestore(variable, saved, plane, load)
    const request = new AbortController()
    await expect(readGlobePoint(target, plane, restore.load, request.signal, true))
      .rejects.toThrow(changed ? 'Mismatched' : 'denied')
    expect(load).toHaveBeenCalledTimes(2)
    restore.clear()
    expect(load.mock.calls[1][1].aborted).toBe(true)
    expect(load.mock.calls[0][1].aborted).toBe(false)
    request.abort()
    expect(load.mock.calls[0][1].aborted).toBe(true)
    await expect(readGlobePoint(target, plane, restore.load, request.signal, true)).rejects.toThrow()
    expect(load).toHaveBeenCalledTimes(2)
  }
})

it('uses the verified grid for stale indices and keeps the last depth row', async () => {
  const load = vi.fn(async request => request)
  const restore = startRestore(variable, { ...saved, cell: [42, 0] }, plane, load)
  const { windows } = sectionPlan(variable, saved.cell, 302)
  expect(windows.map(w => [w.indices[0], w.y])).toEqual([[120, 0], [120, 302], [225, 0], [225, 302]])
  expect(await restore.load({ batch: windows }, new AbortController().signal)).toEqual({ batch: windows })
  restore.clear()
  expect(load.mock.calls.map(([, signal]) => signal.aborted)).toEqual([true, true, false])
})

it('matches the complete five-vertex curtain and both faces, without fetching the point or sections', async () => {
  const vertices = [[88, 28], [114, 20], [135, 41], [125, 61], [79, 46]]
  const { selection } = regionCurtain(variable, globe, globeRegion(vertices), 50, 302)
  const region = { active: true, top: 50, bottom: 302, vertices, columns: selection.curtain.columns }
  const load = vi.fn(async ({ batch }) => ({ format: 'netcdf', schema_version: 'gdal.netcdf.batch/v1',
    source_version: 'v1', slices: batch.map(selection => ({ selection, source_version: 'v1' })) }))
  const restore = startRestore(variable, { ...saved, region }, plane, load)
  expect(load).toHaveBeenCalledTimes(1)
  const windows = regionWindows(variable, 50, 302, selection)
  const slices = await readSliceBatch(windows, restore.load, new AbortController().signal, target)
  expect(slices.map(slice => slice.selection)).toEqual(windows)
  expect(load).toHaveBeenCalledTimes(1)
  restore.clear()
  expect(load.mock.calls[0][1].aborted).toBe(false)
})

const mantle = { ...variable, preview: { ...variable.preview, view: 'mantle_sections' } }

function restored({ batch }) {
  return { format: 'netcdf', schema_version: 'gdal.netcdf.batch/v1', source_version: 'v1',
    slices: batch.map(selection => ({
      selection, source_version: 'v1', globe: selection.strides ? globe : undefined,
      values: Array.from({ length: selection.height }, () => Array(selection.width).fill('1')),
      valid: Array.from({ length: selection.height }, () => Array(selection.width).fill(true))
    })) }
}

it('only joins complete restore groups for a mantle variable within byte and cell budgets', () => {
  const large = { ...mantle, dimensions: mantle.dimensions.map(d => ({ ...d, size: '64' })) }
  const long = { ...mantle, name: '深'.repeat(150) }
  for (const [v, state, sizes] of [
    [mantle, saved, [9]], [mantle, { ...saved, sections: false }, [5]],
    [variable, saved, [1, 4, 4]], [mantle, { ...saved, pins: [{}] }, [1, 1, 4]],
    [large, { ...saved, cell: [12, 22] }, [1, 2, 2]],
    [long, { ...saved, variable: long.name }, [1, 4, 4]]
  ]) {
    const load = vi.fn(async () => ({}))
    prepareGlobe(v, state, load).clear()
    expect(load.mock.calls.map(([request]) => request.batch?.length ?? 1)).toEqual(sizes)
    expect(load.mock.calls.every(([, signal]) => signal.aborted)).toBe(true)
  }
})

it('shares a single restore read, discards unclaimed windows and binds the recomputed cell', async () => {
  const load = vi.fn(async request => restored(request))
  const early = prepareGlobe(mantle, saved, load)
  const signal = new AbortController().signal
  const overview = early.load(plane, signal)
  const restore = startRestore(mantle, saved, plane, early.load)
  early.clear()
  expect((await overview).selection).toEqual(plane)
  expect((await readGlobePoint(target, plane, restore.load, signal, true)).samples).toHaveLength(303)
  const { windows } = sectionPlan(variable, saved.cell, 302)
  expect(await readSliceBatch(windows, restore.load, signal, target)).toHaveLength(4)
  expect(load).toHaveBeenCalledTimes(1)
  restore.clear()
  await readGlobePoint({ ...target, x: 0 }, plane, restore.load, signal, true)
  expect(load.mock.calls[1][0].batch[0].x).toBe(0)
})

it('rejects a malformed or cancelled restore before returning even the overview', async () => {
  for (const change of [
    slices => slices.pop(),
    slices => slices.reverse(),
    slices => { slices[4].source_version = 'other' },
    slices => { slices[1].values[0][0] = '2' },
    slices => { slices[8].valid[0].pop() },
    (_, controller) => controller.abort()
  ]) {
    const request = new AbortController()
    const load = vi.fn(async selection => {
      const response = restored(selection)
      change(response.slices, request)
      return response
    })
    const early = prepareGlobe(mantle, saved, load)
    await expect(early.load(plane, request.signal)).rejects.toThrow()
    early.clear()
    expect(load).toHaveBeenCalledTimes(1)
  }
})

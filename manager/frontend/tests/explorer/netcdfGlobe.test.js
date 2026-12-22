import { expect, it, vi } from 'vitest'
import { effectScope, nextTick, shallowReactive } from 'vue'
import { useNetCDFDepthColumns } from '../../src/components/explorer/useNetCDFDepthColumns.js'
import { profileDifference, profilePins, readDepthProfile, readGlobeLayer, readGlobePoint, readSliceBatch, renderGlobeSlice } from '../../src/utils/netcdfGlobe.js'

const target = {
  variable: {
    name: '/vs', preview: { axis_roles: ['longitude', 'latitude', 'depth'] },
    dimensions: [{ name: '/lon', size: '360' }, { name: '/lat', size: '181' }, { name: '/z', size: '303' }]
  },
  x: 225, y: 120, version: 'original',
  globe: { batch_supported: true, depth: Array.from({ length: 303 }, (_, i) => 302 - i) }
}

function column({ height, y }) {
  return {
    source_version: target.version,
    values: Array.from({ length: height }, (_, i) => [String(y + i)]),
    valid: Array.from({ length: height }, (_, i) => [y + i !== 128])
  }
}

function respond({ batch }, build = column) {
  return { format: 'netcdf', schema_version: 'gdal.netcdf.batch/v1', source_version: target.version,
    slices: batch.map(selection => ({ selection, ...build(selection) })) }
}

it('splits on cell, window and UTF-8 limits, rejects truncated batches with invalid lengths', async () => {
  const signal = new AbortController().signal
  for (const [width, variable, lengths] of [[64, '/v', [3, 2]], [1, '/v', [4, 1]], [1, '深'.repeat(330), [3, 2]]]) {
    const windows = Array.from({ length: 5 }, (_, y) => ({ variable, width, height: 64, x: 0, y, indices: [0] }))
    const calls = []
    const slices = await readSliceBatch(windows, request => {
      calls.push(request.batch?.length ?? 1)
      expect(new TextEncoder().encode(JSON.stringify(request)).length).toBeLessThanOrEqual(4096)
      return request.batch ? respond(request) : column(request)
    }, signal, target)
    expect(calls).toEqual(lengths)
    expect(slices.map(slice => slice.values[0][0])).toEqual(['0', '1', '2', '3', '4'])
    await expect(readSliceBatch(windows, () => respond({ batch: [] }), signal, target)).rejects.toThrow()
  }
})

const plane = { variable: '/vs', axes: ['/lat', '/lon'], indices: [44], strides: [3, 6] }

function exactColumn(selection) {
  if (selection.axes[0] === '/z') return column(selection)
  return { ...column(selection), values: [[String(selection.indices[0])]], valid: [[selection.indices[0] !== 128]] }
}

const layer = { ...plane, x: 0, y: 0, width: 60, height: 61 }
const tracked = { ...target, globe: { ...target.globe, latitude: { 120: 30 }, longitude: { 225: 45 } } }

function layerResponse(request) {
  return respond(request, selection => selection.strides ? {
    source_version: target.version, globe: tracked.globe,
    values: Array.from({ length: 61 }, () => Array(60).fill('0')),
    valid: Array.from({ length: 61 }, () => Array(60).fill(true))
  } : exactColumn(selection))
}

it('reads a tracked layer and unstrided cell together, including a missing sample', async () => {
  for (const index of [43, 44, 128]) {
    const load = vi.fn(layerResponse)
    const selection = { ...layer, indices: [index] }
    const signal = new AbortController().signal
    const result = await readGlobeLayer(selection, load, signal, tracked)
    expect(load).toHaveBeenCalledExactlyOnceWith({ batch: [selection, {
      variable: '/vs', axes: plane.axes, indices: [index], x: 225, y: 120, width: 1, height: 1
    }] }, signal)
    expect(result.layer.selection).toEqual(selection)
    expect(result.point).toEqual({ latitude: 30, longitude: 45, depth: 302 - index, value: index === 128 ? null : String(index) })
  }
})

it('leaves the layer independent without a tracked point, batch support or UTF-8 budget', async () => {
  const longNames = { ...layer, variable: '深'.repeat(330), axes: ['纬'.repeat(250), '经'.repeat(250)] }
  for (const [input, selection] of [[null, layer], [{ ...target, globe: {} }, layer], [tracked, longNames]]) {
    const load = vi.fn(() => ({ selection }))
    const signal = new AbortController().signal
    expect(await readGlobeLayer(selection, load, signal, input)).toEqual({ layer: { selection } })
    expect(load).toHaveBeenCalledExactlyOnceWith(selection, signal)
  }
})

it('discards both windows after a stale, malformed, inconsistent or cancelled layer read', async () => {
  for (const change of [
    slices => slices.reverse(),
    slices => { slices[1].source_version = 'other' },
    slices => { slices[0].valid[0].pop() },
    slices => { slices[1].values[0][0] = '43' },
    slices => { slices[0].globe = { ...tracked.globe, latitude: { 120: -30 } } },
    (_, controller) => controller.abort()
  ]) {
    const controller = new AbortController()
    await expect(readGlobeLayer(layer, request => {
      const result = layerResponse(request)
      change(result.slices, controller)
      return result
    }, controller.signal, { ...tracked, samples: { 44: { value: '44' } } })).rejects.toThrow()
  }
})

it('combines an exact cell and a complete raw column, preserving missing values by layer index', async () => {
  for (const index of [44, 128, 302]) {
    const load = vi.fn(request => respond(request, exactColumn))
    const { value, samples } = await readGlobePoint(target, { ...plane, indices: [index] }, load, new AbortController().signal, true)
    expect(load).toHaveBeenCalledTimes(1)
    const { batch } = load.mock.calls[0][0]
    expect(batch[0]).toEqual({ variable: '/vs', axes: plane.axes, indices: [index], x: 225, y: 120, width: 1, height: 1 })
    expect(batch.slice(1).map(w => [w.y, w.height])).toEqual([[0, 128], [128, 128], [256, 47]])
    expect(samples).toHaveLength(303)
    expect(value).toBe(index === 128 ? null : String(index))
    expect(samples[index].value).toBe(value)
  }
})

it('keeps a single cell for cached or pinned profiles, legacy servers and columns over budget', async () => {
  for (const [globe, include, name] of [[target.globe, false, '/vs'], [{ depth: [400] }, true, '/vs'],
    [{ ...target.globe, depth: Array(385) }, true, '/vs'], [target.globe, true, '深'.repeat(330)]]) {
    const load = vi.fn(selection => ({ selection, ...exactColumn(selection) }))
    const input = { ...target, globe, variable: { ...target.variable, name } }
    const result = await readGlobePoint(input, { ...plane, variable: name, indices: [0] }, load, new AbortController().signal, include)
    expect(result).toEqual({ value: '0' })
    expect(load).toHaveBeenCalledTimes(1)
    expect(load.mock.calls[0][0]).toMatchObject({ width: 1, height: 1 })
  }
})

it('rejects reordered, mismatched, stale or aborted point batches without publishing a partial column', async () => {
  for (const change of [
    slices => slices.reverse(),
    slices => { slices[0].values[0][0] = '45' },
    slices => { slices[1].values[0].push('0') },
    slices => { slices[2].source_version = 'other' },
    (_, controller) => controller.abort()
  ]) {
    const controller = new AbortController()
    await expect(readGlobePoint(target, plane, request => {
      const result = respond(request, exactColumn)
      change(result.slices, controller)
      return result
    }, controller.signal, true)).rejects.toThrow()
  }
})

it('loads one raw source column in exact bounded windows including missing data and the final layer', async () => {
  const requests = []
  const samples = await readDepthProfile(target, selection => {
    requests.push(selection)
    return respond(selection)
  }, new AbortController().signal)
  expect(requests).toHaveLength(1)
  expect(requests[0].batch).toEqual([[0, 128], [128, 128], [256, 47]].map(([y, height]) => ({
    variable: '/vs', axes: ['/z', '/lon'], indices: [120], x: 225, width: 1, y, height
  })))
  expect(samples).toHaveLength(303)
  expect(samples[128]).toEqual({ depth: 174, value: null })
  expect(samples.at(-1)).toEqual({ depth: 0, value: '302' })
})

it('keeps single requests when the initial globe does not advertise batch support', async () => {
  const legacy = { ...target, globe: { depth: target.globe.depth } }
  const load = vi.fn(column)
  const samples = await readDepthProfile(legacy, load, new AbortController().signal)
  expect(load).toHaveBeenCalledTimes(3)
  expect(samples[302].value).toBe('302')
})

it('discards a partial profile if the source changes, a window is incomplete or the user moves', async () => {
  const controller = new AbortController()
  for (const changed of [{ source_version: 'other' }, { valid: [] }, { values: [] }]) {
    await expect(readDepthProfile(target, request => respond(request, selection => ({
      ...column(selection), ...(selection.y ? changed : {})
    })), controller.signal)).rejects.toThrow()
  }
  let calls = 0
  await expect(readDepthProfile(target, selection => {
    calls++
    controller.abort()
    return respond(selection)
  }, controller.signal)).rejects.toMatchObject({ name: 'AbortError' })
  expect(calls).toBe(1)
})

function raster(values, valid) {
  let data
  const canvas = {
    getContext: () => ({
      createImageData: (width, height) => ({ data: new Uint8ClampedArray(width * height * 4) }),
      putImageData: image => { data = Array.from(image.data) }
    })
  }
  renderGlobeSlice({
    globe: { latitude: [-90, 90], longitude: [135, 45, -45, -135] },
    selection: { x: 0, y: 0, strides: [1, 1] },
    values: [values, values],
    valid: [valid, valid]
  }, ['latitude', 'longitude'], 'blueRed', 4, canvas, [8, 1])
  return data
}

it('interpolates across both sides of the antimeridian on a descending source axis', () => {
  const pixels = raster([4, 0, 0, 4], [true, true, true, true])
  expect(pixels.slice(0, 4)).toEqual([178, 24, 43, 255])
  expect(pixels.slice(-4)).toEqual(pixels.slice(0, 4))
  expect(pixels.slice(12, 16)).toEqual([247, 247, 247, 255])
  expect(pixels.slice(4, 8)).not.toEqual(pixels.slice(0, 4))
})

it('keeps raw strings intact and uses the current mask when repainting a slice', () => {
  const values = Object.freeze(['4.000', '0', '-2.5e-1', '4'])
  const valid = [true, true, true, false]
  expect(raster(values, valid).slice(0, 4)).toEqual([0, 0, 0, 0])
  valid[3] = true
  expect(raster(values, valid)).toEqual(raster([4, 0, -0.25, 4], valid))
})

it('leaves pixels transparent when their interpolation depends on a missing value', () => {
  const pixels = raster([4, 0, 0, 4], [true, true, true, false])
  expect(pixels.slice(0, 4)).toEqual([0, 0, 0, 0])
  expect(pixels.slice(-4)).toEqual([0, 0, 0, 0])
  expect(pixels.slice(12, 16)).toEqual([247, 247, 247, 255])
})

it('interpolates to the actual last depth between regular stride positions', () => {
  let pixels
  const canvas = {
    getContext: () => ({
      createImageData: (width, height) => ({ data: new Uint8ClampedArray(width * height * 4) }),
      putImageData: image => { pixels = image.data }
    })
  }
  const result = renderGlobeSlice({
    globe: { depth: [0, 1, 2, 4], latitude: [-90, 90] },
    selection: { x: 0, y: 0, strides: [2, 1] },
    values: [[0, 0], [0, 0]], valid: [[true, true], [true, true]],
    lastRow: { selection: { y: 3 }, values: [[4, 4]], valid: [[true, true]] }
  }, ['depth', 'latitude'], 'blueRed', 4, canvas, [1, 2])
  expect(result.rowRange).toEqual([0, 4])
  // Pixel centres are at depths 1 and 3. Only the second blends with the last row.
  expect([...pixels]).toEqual([247, 247, 247, 255, 212, 136, 145, 255])
})

it('restores only unique comparison slots and in-bounds grid cells, without saved values', () => {
  const globe = { latitude: [30, 31], longitude: [0, 90] }
  const a = { slot: 'A', x: 0, y: 1 }
  const b = { slot: 'B', x: 1, y: 0 }
  expect(profilePins(null, globe)).toEqual([])
  expect(profilePins([
    null, { ...a, x: 2 }, { ...a, y: -1 }, { ...a, slot: 'constructor' }, { ...a, y: 0.5 },
    { ...a, hidden: 'true', samples: ['99'] }, { ...a, slot: 'B' }, { ...b, slot: 'A' },
    { ...b, hidden: true }, { slot: 'C', x: 0, y: 0 }, { slot: 'D', x: 1, y: 1 }
  ], globe)).toEqual([{ ...a, hidden: false }, { ...b, hidden: true }, { slot: 'C', x: 0, y: 0, hidden: false }])
})

it('reports pinned minus current in percentage points without substituting zero for missing values', () => {
  expect(profileDifference('0.042215000838041306', '0.04221000149846077')).toBe('+0.00000499934')
  expect(profileDifference('-1', '0.5')).toBe('-1.5')
  expect(profileDifference('0', '0')).toBe('0')
  expect(profileDifference(null, '1')).toBe('—')
  expect(profileDifference('1', undefined)).toBe('—')
})

it('cancels detached columns and isolates a stale pinned response from the active point', async () => {
  const scope = effectScope()
  const pending = []
  const pin = { slot: 'A', x: 12, y: 3, hidden: false }
  const props = shallowReactive({
    target: { ...target, globe: { depth: [400, 400.01] } },
    pins: [],
    loadSlice: (selection, signal) => new Promise(resolve => pending.push({ selection, signal, resolve }))
  })
  try {
    const { column: result, read } = scope.run(() => useNetCDFDepthColumns(props))
    await vi.waitFor(() => expect(pending).toHaveLength(1))
    props.target = { ...props.target, x: 5 }
    props.pins = [pin]
    await nextTick()
    expect(pending[0].signal.aborted).toBe(true)
    pending[0].resolve(column(pending[0].selection))
    await vi.waitFor(() => expect(pending).toHaveLength(2))
    pending[1].resolve(column(pending[1].selection))
    await vi.waitFor(() => expect(pending).toHaveLength(3))
    pending[2].resolve({ ...column(pending[2].selection), source_version: 'changed' })
    await vi.waitFor(() => expect(result(pin)?.failed).toBe(true))
    expect(result(target)).toBeUndefined()
    expect(result(props.target).samples).toHaveLength(2)
    read(pin)
    await vi.waitFor(() => expect(pending).toHaveLength(4))
    props.pins = []
    await nextTick()
    expect(pending[3].signal.aborted).toBe(true)
    expect(result(pin)).toBeUndefined()
    expect(result(props.target).samples).toHaveLength(2)
  } finally {
    scope.stop()
  }
})

it('restores four different columns in one request and keeps their source indices and missing samples', async () => {
  const requests = []
  const pins = [1, 2, 3].map(x => ({ x, y: 4 }))
  const scope = effectScope()
  try {
    const { column: result } = scope.run(() => useNetCDFDepthColumns({
      target, pins, loadSlice: request => {
        requests.push(request)
        return respond(request, selection => {
          const { columns, depth_indices } = selection.curtain
          return { selection, source_version: target.version,
            values: depth_indices.map(z => columns.map(([, x]) => String(z * 1000 + x))),
            valid: depth_indices.map(z => columns.map(([, x]) => x !== 2 || z !== 128)) }
        })
      }
    }))
    await vi.waitFor(() => expect(result(target)?.samples).toHaveLength(303))
    expect(requests).toHaveLength(1)
    expect(requests[0].batch).toHaveLength(3)
    expect(requests[0].batch.flatMap(s => s.curtain.depth_indices)).toEqual(target.globe.depth.map((_, i) => i))
    expect(requests[0].batch[0].curtain.columns).toEqual([[120, 225], [4, 1], [4, 2], [4, 3]])
    expect(result(pins[1]).samples[128]).toEqual({ depth: 174, value: null })
    expect(result(pins[2]).samples[302].value).toBe('302003')
  } finally {
    scope.stop()
  }
})

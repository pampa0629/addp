import { expect, it, vi } from 'vitest'
import { effectScope, nextTick, shallowReactive } from 'vue'
import { useNetCDFDepthColumns } from '../../src/components/explorer/useNetCDFDepthColumns.js'
import { profileDifference, profilePins, readDepthProfile, renderGlobeSlice } from '../../src/utils/netcdfGlobe.js'

const target = {
  variable: {
    name: '/vs', preview: { axis_roles: ['longitude', 'latitude', 'depth'] },
    dimensions: [{ name: '/lon', size: '360' }, { name: '/lat', size: '181' }, { name: '/z', size: '303' }]
  },
  x: 225, y: 120, version: 'original',
  globe: { depth: Array.from({ length: 303 }, (_, i) => 302 - i) }
}

function column({ height, y }) {
  return {
    source_version: target.version,
    values: Array.from({ length: height }, (_, i) => [String(y + i)]),
    valid: Array.from({ length: height }, (_, i) => [y + i !== 128])
  }
}

it('loads one raw source column in exact bounded windows including missing data and the final layer', async () => {
  const requests = []
  const samples = await readDepthProfile(target, selection => {
    requests.push(selection)
    return column(selection)
  }, new AbortController().signal)
  expect(requests).toEqual([[0, 128], [128, 128], [256, 47]].map(([y, height]) => ({
    variable: '/vs', axes: ['/z', '/lon'], indices: [120], x: 225, width: 1, y, height
  })))
  expect(samples).toHaveLength(303)
  expect(samples[128]).toEqual({ depth: 174, value: null })
  expect(samples.at(-1)).toEqual({ depth: 0, value: '302' })
})

it('discards a partial profile if the source changes, a window is incomplete or the user moves', async () => {
  const controller = new AbortController()
  for (const changed of [{ source_version: 'other' }, { valid: [] }, { values: [] }]) {
    await expect(readDepthProfile(target, selection => ({
      ...column(selection), ...(selection.y ? changed : {})
    }), controller.signal)).rejects.toThrow()
  }
  let calls = 0
  await expect(readDepthProfile(target, selection => {
    calls++
    controller.abort()
    return column(selection)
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

it('restores four different columns in three requests and keeps their source indices and missing samples', async () => {
  const requests = []
  const pins = [1, 2, 3].map(x => ({ x, y: 4 }))
  const scope = effectScope()
  try {
    const { column: result } = scope.run(() => useNetCDFDepthColumns({
      target, pins, loadSlice: selection => {
        requests.push(selection)
        const { columns, depth_indices } = selection.curtain
        return { selection, source_version: target.version,
          values: depth_indices.map(z => columns.map(([, x]) => String(z * 1000 + x))),
          valid: depth_indices.map(z => columns.map(([, x]) => x !== 2 || z !== 128)) }
      }
    }))
    await vi.waitFor(() => expect(result(target)?.samples).toHaveLength(303))
    expect(requests).toHaveLength(3)
    expect(requests.flatMap(s => s.curtain.depth_indices)).toEqual(target.globe.depth.map((_, i) => i))
    expect(requests[0].curtain.columns).toEqual([[120, 225], [4, 1], [4, 2], [4, 3]])
    expect(result(pins[1]).samples[128]).toEqual({ depth: 174, value: null })
    expect(result(pins[2]).samples[302].value).toBe('302003')
  } finally {
    scope.stop()
  }
})

import { expect, it } from 'vitest'
import { readDepthProfile, renderGlobeSlice } from '../../src/utils/netcdfGlobe.js'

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

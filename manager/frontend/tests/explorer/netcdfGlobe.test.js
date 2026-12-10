import { expect, it } from 'vitest'
import { renderGlobeSlice } from '../../src/utils/netcdfGlobe.js'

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

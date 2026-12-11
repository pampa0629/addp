import { expect, it } from 'vitest'
import { globeRegion, regionCurtain, regionOutline } from '../../src/utils/netcdfGlobeRegion.js'

it('closes a concave region over the antimeridian along short great-circle arcs', () => {
  const vertices = [[172, -15], [-174, -14], [179, 0], [-175, 12], [171, 14]]
  const region = globeRegion(vertices)
  expect(region).not.toBeNull()
  const outline = regionOutline(vertices, true)
  expect(outline[0].distanceTo(outline.at(-1))).toBeLessThan(1e-12)
  expect(outline.every(vector => vector.x < -0.8)).toBe(true)
  const axes = {
    latitude: Array.from({ length: 181 }, (_, i) => i - 90),
    longitude: Array.from({ length: 360 }, (_, i) => i - 180),
    depth: Array.from({ length: 303 }, (_, i) => 2891 - 9.5 * i)
  }
  const wall = regionCurtain({ name: '/v' }, axes, region, 302, 0)
  const { columns, depth_indices: layers } = wall.selection.curtain
  expect(columns.some(([, lon]) => lon < 10)).toBe(true)
  expect(columns.some(([, lon]) => lon > 350)).toBe(true)
  expect(columns.length * layers.length).toBeLessThanOrEqual(4096)
  expect(layers[0]).toBe(302)
  expect(layers.at(-1)).toBe(0)
  expect(wall.depths.at(-1)).toBe(2891)
})

it('rejects intersecting, repeated and larger-than-hemisphere polygons', () => {
  expect(globeRegion([[-10, -12], [12, 12], [-10, 12], [12, -12]])).toBeNull()
  expect(globeRegion([[-10, -12], [-10, -12], [10, 12], [12, -12]])).toBeNull()
  expect(globeRegion([[0, 5], [120, -10], [-120, 5]])).toBeNull()
})

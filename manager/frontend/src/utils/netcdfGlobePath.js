import { globeCoordinate, nearestCoordinate } from './netcdfGlobe.js'
import { alongArc, vertexDirections } from './netcdfGlobeRegion.js'

export const earthRadius = 6371

export function pathDirections(vertices) {
  const points = vertexDirections(vertices, 2)
  if (!points) return null
  for (let i = 1; i < points.length; i++) {
    const angle = points[i - 1].angleTo(points[i])
    if (angle < 1e-7 || Math.PI - angle < 1e-6) return null
  }
  return points
}

// Keep the ordered stations (including turns), but read each source column only once.
export function pathPlan(points, globe) {
  const angles = points.slice(1).map((point, i) => point.angleTo(points[i]))
  const total = angles.reduce((sum, arc) => sum + arc, 0)
  const step = Math.min(Math.abs(globe.latitude[1] - globe.latitude[0]),
    Math.abs(globe.longitude[1] - globe.longitude[0])) * Math.PI / 360
  function sample(budget) {
    const stations = [], distances = [], turns = [0], cells = [], offsets = []
    const lookup = new Map()
    const interval = Math.max(step, total / (budget - points.length))
    function add(point, distance) {
      const [lon, lat] = globeCoordinate(point)
      const x = nearestCoordinate(globe.longitude, lon, true)
      const y = nearestCoordinate(globe.latitude, lat)
      const key = y + ',' + x
      if (!lookup.has(key)) {
        lookup.set(key, cells.length)
        cells.push({ x, y })
      }
      offsets.push(lookup.get(key))
      stations.push(point)
      distances.push(distance)
    }
    add(points[0], 0)
    let distance = 0
    angles.forEach((angle, i) => {
      const n = Math.max(1, Math.ceil(angle / interval - 1e-10))
      for (let j = 1; j <= n; j++) {
        add(j === n ? points[i + 1] : alongArc(points[i], points[i + 1], j / n),
          (distance + angle * j / n) * earthRadius)
      }
      distance += angle
      turns.push(stations.length - 1)
    })
    return { stations, distances, turns, cells, offsets, length: distances.at(-1) }
  }
  const plan = sample(256)
  return plan.cells.length > 96 ? sample(96) : plan
}

export function pathSection(plan, depth, columns, indices) {
  const layers = [...indices].sort((a, b) => depth[a] - depth[b])
  const values = layers.map(z => plan.offsets.map(i => columns[i][z].value))
  return { stations: plan.stations, depths: layers.map(z => depth[z]), layers,
    values, valid: values.map(row => row.map(value => value !== null)) }
}

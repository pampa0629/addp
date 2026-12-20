import {
  BufferGeometry, CanvasTexture, DoubleSide, Float32BufferAttribute, Group, Line, LineBasicMaterial,
  LinearFilter, Mesh, MeshLambertMaterial, Points, PointsMaterial, RepeatWrapping, SphereGeometry, SRGBColorSpace, Vector2, Vector3
} from 'three'
import { globeCoordinate, globePosition, nearestCoordinate, renderGlobeCurtain, renderGlobeSlice } from './netcdfGlobe.js'

export const maxRegionVertices = 16
const tolerance = 1e-8

function orientation(a, b, c) {
  return (b.x - a.x) * (c.y - a.y) - (b.y - a.y) * (c.x - a.x)
}
function segmentsIntersect(a, b, c, d) {
  const side = (x, y, z) => {
    const signed = orientation(x, y, z)
    return Math.abs(signed) <= tolerance ? 0 : Math.sign(signed)
  }
  const within = (x, y, z) => z.x >= Math.min(x.x, y.x) - tolerance && z.x <= Math.max(x.x, y.x) + tolerance &&
    z.y >= Math.min(x.y, y.y) - tolerance && z.y <= Math.max(x.y, y.y) + tolerance
  const abC = side(a, b, c), abD = side(a, b, d), cdA = side(c, d, a), cdB = side(c, d, b)
  return abC * abD < 0 && cdA * cdB < 0 ||
    abC === 0 && within(a, b, c) || abD === 0 && within(a, b, d) ||
    cdA === 0 && within(c, d, a) || cdB === 0 && within(c, d, b)
}

export function vertexDirections(vertices, minimum) {
  if (!Array.isArray(vertices) || vertices.length < minimum || vertices.length > maxRegionVertices) return null
  if (vertices.some(point => !Array.isArray(point) || point.length !== 2 ||
    !point.every(Number.isFinite) || Math.abs(point[0]) > 180 || Math.abs(point[1]) > 90)) return null
  return vertices.map(([lon, lat]) => globePosition(lon, lat))
}

export function globeRegion(vertices) {
  const directions = vertexDirections(vertices, 3)
  if (!directions) return null
  const centre = directions.reduce((sum, vector) => sum.add(vector), new Vector3()).normalize()
  if (directions.some(vector => vector.dot(centre) <= 0.05)) return null
  const reference = Math.abs(centre.y) > 0.95 ? new Vector3(1, 0, 0) : new Vector3(0, 1, 0)
  const east = reference.cross(centre).normalize()
  const north = centre.clone().cross(east).normalize()
  const plane = directions.map(vector => new Vector2(vector.dot(east), vector.dot(north)).divideScalar(vector.dot(centre)))

  const count = plane.length
  let twiceArea = 0
  for (let index = 0; index < count; index++) {
    const a = plane[index], b = plane[(index + 1) % count]
    if (a.distanceToSquared(b) <= tolerance) return null
    twiceArea += a.x * b.y - b.x * a.y
    for (let other = index + 2; other < count; other++) {
      if ((other + 1) % count === index) continue
      if (segmentsIntersect(a, b, plane[other], plane[(other + 1) % count])) return null
    }
  }
  if (Math.abs(twiceArea) <= tolerance) return null
  return { directions, centre, east, north, plane }
}

export function alongArc(a, b, fraction) {
  const angle = a.angleTo(b)
  if (angle < tolerance) return a.clone()
  return a.clone().multiplyScalar(Math.sin((1 - fraction) * angle) / Math.sin(angle))
    .addScaledVector(b, Math.sin(fraction * angle) / Math.sin(angle)).normalize()
}

export function regionOutline(vertices, closed) {
  const directions = vertices.map(([lon, lat]) => globePosition(lon, lat))
  if (directions.length === 0) return directions
  const path = []
  for (let edge = 0; edge < directions.length - (closed ? 0 : 1); edge++) {
    const start = directions[edge], end = directions[(edge + 1) % directions.length]
    const segments = Math.max(1, Math.ceil(start.angleTo(end) * 30))
    for (let part = 0; part < segments; part++) path.push(alongArc(start, end, part / segments))
  }
  path.push(closed ? directions[0] : directions.at(-1))
  return path
}

export function regionCurtain(variable, globe, region, top, bottom) {
  const segmentsPerEdge = Math.floor(96 / region.directions.length)
  const stations = region.directions.flatMap((start, index, directions) => {
    const end = directions[(index + 1) % directions.length]
    const segments = Math.max(2, Math.min(segmentsPerEdge, Math.ceil(start.angleTo(end) * 28)))
    return Array.from({ length: segments }, (_, part) => alongArc(start, end, part / segments))
  })
  const columns = stations.map(station => {
    const [lon, lat] = globeCoordinate(station)
    return [nearestCoordinate(globe.latitude, lat), nearestCoordinate(globe.longitude, lon, true)]
  })
  const selection = curtainSelection(variable, columns, top, bottom)
  return { selection, stations, depths: selection.curtain.depth_indices.map(index => globe.depth[index]) }
}

export function curtainSelection(variable, columns, top, bottom) {
  const layerCount = Math.min(128, Math.floor(4096 / columns.length), Math.abs(bottom - top) + 1)
  const depth_indices = Array.from({ length: layerCount }, (_, i) => Math.round(top + (bottom - top) * i / (layerCount - 1)))
  return { variable: variable.name, curtain: { depth_indices, columns } }
}

function materialFor(canvas, opacity) {
  const texture = new CanvasTexture(canvas)
  texture.colorSpace = SRGBColorSpace
  texture.minFilter = LinearFilter
  texture.wrapS = RepeatWrapping
  return new MeshLambertMaterial({ map: texture, side: DoubleSide, alphaTest: 0.01, transparent: true,
    opacity, depthWrite: opacity === 1 })
}

function regionCap(region, slice, radius, keep, palette, limit, opacity) {
  const canvas = document.createElement('canvas')
  renderGlobeSlice(slice, ['latitude', 'longitude'], palette, limit, canvas, [360, 180])
  const material = materialFor(canvas, opacity)
  material.onBeforeCompile = shader => {
    Object.assign(shader.uniforms, {
      regionCentre: { value: region.centre }, regionEast: { value: region.east }, regionNorth: { value: region.north },
      vertices: { value: Array.from({ length: maxRegionVertices }, (_, i) => region.plane[i] ?? new Vector2()) },
      vertexCount: { value: region.plane.length }, keepInside: { value: keep === 'inside' }
    })
    shader.vertexShader = shader.vertexShader.replace('#include <common>', '#include <common>\nvarying vec3 regionDirection;')
      .replace('#include <begin_vertex>', '#include <begin_vertex>\nregionDirection = position;')
    shader.fragmentShader = shader.fragmentShader.replace('#include <common>', `#include <common>
      varying vec3 regionDirection;
      uniform vec3 regionCentre, regionEast, regionNorth;
      uniform vec2 vertices[${maxRegionVertices}];
      uniform int vertexCount;
      uniform bool keepInside;
    `).replace('#include <alphatest_fragment>', `#include <alphatest_fragment>
      float horizon = dot(regionDirection, regionCentre);
      bool inside = false;
      if (horizon > 0.0) {
        vec2 p = vec2(dot(regionDirection, regionEast), dot(regionDirection, regionNorth)) / horizon;
        for (int i = 0; i < ${maxRegionVertices}; i++) {
          if (i >= vertexCount) break;
          vec2 a = vertices[i];
          vec2 b = vertices[(i + 1 == vertexCount) ? 0 : i + 1];
          if ((a.y > p.y) != (b.y > p.y)) {
            if (p.x < a.x + (b.x - a.x) * (p.y - a.y) / (b.y - a.y)) inside = !inside;
          }
        }
      }
      if (inside != keepInside) discard;
    `)
  }
  const mesh = new Mesh(new SphereGeometry(1, 144, 72), material)
  mesh.scale.setScalar(radius)
  return mesh
}

export function curtainWall({ stations, depths }, curtain, radiusAt, palette, limit, opacity, closed) {
  const canvas = document.createElement('canvas')
  renderGlobeCurtain(curtain, palette, limit, canvas)
  const points = [], uv = [], triangles = []
  const width = stations.length + Number(closed)
  for (let row = 0; row < depths.length; row++) {
    for (let column = 0; column < width; column++) {
      points.push(...stations[column % stations.length].clone().multiplyScalar(radiusAt(depths[row])))
      uv.push((column + 0.5) / stations.length, 1 - (row + 0.5) / depths.length)
      if (row + 1 === depths.length || column + 1 === width) continue
      const offset = row * width + column
      triangles.push(offset, offset + 1, offset + width, offset + 1, offset + width + 1, offset + width)
    }
  }
  const geometry = new BufferGeometry()
  geometry.setAttribute('position', new Float32BufferAttribute(points, 3))
  geometry.setAttribute('uv', new Float32BufferAttribute(uv, 2))
  geometry.setIndex(triangles)
  geometry.computeVertexNormals()
  return new Mesh(geometry, materialFor(canvas, opacity))
}

export function globeRegionMesh(region, bundle, radiusAt, { keep, palette, limit, opacity }) {
  const { topSlice, bottomSlice, curtainSlice, plan } = bundle
  const group = new Group()
  const top = regionCap(region, topSlice, radiusAt(plan.depths[0]), keep, palette, limit, opacity)
  const bottom = regionCap(region, bottomSlice, radiusAt(plan.depths.at(-1)), keep, palette, limit, opacity)
  const wall = curtainWall(plan, curtainSlice, radiusAt, palette, limit, opacity, true)
  group.add(top, bottom, wall)
  return { group, top, bottom, wall }
}

export function globeRegionLine(vertices, closed, colour) {
  const points = regionOutline(vertices, closed).map(vector => vector.multiplyScalar(1.009))
  const line = new Line(new BufferGeometry().setFromPoints(points),
    new LineBasicMaterial({ color: colour, depthTest: false }))
  const markers = new Points(new BufferGeometry().setFromPoints(
    vertices.map(([lon, lat]) => globePosition(lon, lat, 1.013))
  ), new PointsMaterial({ color: colour, size: 6, sizeAttenuation: false, depthTest: false }))
  line.renderOrder = 4
  markers.renderOrder = 5
  return new Group().add(line, markers)
}

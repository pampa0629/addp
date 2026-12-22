import { Vector3 } from "three"

export function globeSliceSelection(variable, index, roles = ['latitude', 'longitude']) {
  const coordinates = roles.map(role => variable.dimensions[variable.preview.axis_roles.indexOf(role)])
  const strides = coordinates.map(axis => Math.ceil(Number(axis.size) / 64))
  return {
    variable: variable.name,
    axes: coordinates.map(axis => axis.name),
    indices: [index],
    x: 0, y: 0,
    width: Math.ceil(Number(coordinates[1].size) / strides[1]),
    height: Math.ceil(Number(coordinates[0].size) / strides[0]),
    strides
  }
}

// Keep the same limits as Manager grid_slice. A singleton uses the original wire format.
const maxBatchWindows = 4
const profileRows = 128

function* sliceRequests(windows, batchSupported, limit = maxBatchWindows) {
  const encoder = new TextEncoder()
  let batch = [], cells = 0
  for (const window of windows) {
    const { curtain, width, height } = window
    const count = curtain ? curtain.depth_indices.length * curtain.columns.length : width * height
    if (batch.length && (!batchSupported || batch.length === limit || cells + count > 12288 ||
        encoder.encode(JSON.stringify({ batch: [...batch, window] })).length > 4096)) {
      yield batch
      batch = []
      cells = 0
    }
    if (encoder.encode(JSON.stringify(window)).length > 4096) throw new Error('Oversized NetCDF selection')
    batch.push(window)
    cells += count
  }
  if (batch.length) yield batch
}

export async function readSliceBatch(windows, loadSlice, signal, { globe, version }) {
  const slices = []
  for (const batch of sliceRequests(windows, globe.batch_supported === true)) {
    signal.throwIfAborted()
    const single = batch.length === 1
    const result = await loadSlice(single ? batch[0] : { batch }, signal)
    signal.throwIfAborted()
    if (single) {
      if (!version || result.source_version !== version) throw new Error('Mismatched NetCDF batch')
      slices.push(result)
    } else {
      slices.push(...batchSlices(result, batch.length, version))
    }
  }
  return slices
}

export function batchSlices(result, count, version) {
  if (!version || result.source_version !== version || result.format !== 'netcdf' ||
      result.schema_version !== 'gdal.netcdf.batch/v1' || !Array.isArray(result.slices) ||
      result.slices.length !== count || result.slices.some(slice => slice.source_version !== version)) {
    throw new Error('Mismatched NetCDF batch')
  }
  return result.slices
}

// Read a single source column in bounded windows, without globe display strides.
function depthWindows({ variable, x, y }, depthCount) {
  const { axes } = globeSliceSelection(variable, y, ['depth', 'longitude'])
  const windows = []
  for (let offset = 0; offset < depthCount; offset += profileRows) {
    const height = Math.min(profileRows, depthCount - offset)
    windows.push({ variable: variable.name, axes, indices: [y], x, y: offset, width: 1, height })
  }
  return windows
}

export async function readDepthProfile(target, loadSlice, signal) {
  const windows = depthWindows(target, target.globe.depth.length)
  const slices = await readSliceBatch(windows, loadSlice, signal, target)
  return profileSamples(target.globe, windows, slices)
}

function profileSamples(globe, windows, slices) {
  const samples = []
  for (const [i, slice] of slices.entries()) {
    const { y: offset, height } = windows[i]
    if (slice.values.length !== height || slice.valid.length !== height) {
      throw new Error('Incomplete NetCDF profile')
    }
    for (let row = 0; row < height; row++) {
      samples.push(sampleAt(slice, row, 0, globe.depth[offset + row]))
    }
  }
  return samples
}

// Only attach a full column when it fits beside the exact cell in one request.
// Never hold the point behind a second batch or sample the overview texture.
export function pointWindows(target, plane, depthCount, includeProfile) {
  const { variable, axes, indices } = plane
  const point = { variable, axes, indices, x: target.x, y: target.y, width: 1, height: 1 }
  if (includeProfile && depthCount <= (maxBatchWindows - 1) * profileRows) {
    const combined = [point, ...depthWindows(target, depthCount)]
    if (fitsOneBatch(combined)) return combined
  }
  return [point]
}

export function fitsOneBatch(windows, limit = maxBatchWindows) {
  return new TextEncoder().encode(JSON.stringify({ batch: windows })).length <= 4096 &&
    sliceRequests(windows, true, limit).next().value.length === windows.length
}

async function readMatchedWindows(windows, loadSlice, signal, target) {
  const slices = await readSliceBatch(windows, loadSlice, signal, target)
  for (const [i, slice] of slices.entries()) {
    const expected = windows[i]
    const actual = slice.selection
    if (!actual || Object.keys(actual).length !== Object.keys(expected).length ||
        Object.keys(expected).some(key => JSON.stringify(actual[key]) !== JSON.stringify(expected[key])) ||
        [slice.values, slice.valid].some(rows => !Array.isArray(rows) || rows.length !== expected.height ||
          rows.some(row => !Array.isArray(row) || row.length !== expected.width))) {
      throw new Error('Unexpected NetCDF window')
    }
  }
  return slices
}

// A manual seek keeps the same source column. Request its exact cell alongside
// the sampled layer only when both can be delivered in a single batch.
export async function readGlobeLayer(plane, loadSlice, signal, tracked) {
  if (tracked?.globe.batch_supported === true) {
    const { globe, x, y } = tracked
    const windows = [plane, ...pointWindows(tracked, plane, globe.depth.length, false)]
    if (fitsOneBatch(windows)) {
      const [layer, cell] = await readMatchedWindows(windows, loadSlice, signal, tracked)
      const index = plane.indices[0]
      const depth = globe.depth[index]
      const { value } = sampleAt(cell, 0, 0, depth)
      if (layer.globe?.depth[index] !== depth || layer.globe.latitude[y] !== globe.latitude[y] ||
          layer.globe.longitude[x] !== globe.longitude[x] || (tracked.samples && tracked.samples[index].value !== value)) {
        throw new Error('Inconsistent NetCDF layer and point')
      }
      return { layer, point: { latitude: globe.latitude[y], longitude: globe.longitude[x], depth, value } }
    }
  }
  return { layer: await loadSlice(plane, signal) }
}

export async function readGlobePoint(target, plane, loadSlice, signal, includeProfile) {
  const { globe } = target
  const { indices } = plane
  const windows = pointWindows(target, plane, globe.depth.length, includeProfile && globe.batch_supported === true)
  const slices = await readMatchedWindows(windows, loadSlice, signal, target)
  const value = sampleAt(slices[0], 0, 0, globe.depth[indices[0]]).value
  if (windows.length === 1) return { value }
  const samples = profileSamples(globe, windows.slice(1), slices.slice(1))
  if (samples[indices[0]].value !== value) throw new Error('Inconsistent NetCDF point and profile')
  return { value, samples }
}

export function nearestCoordinate(axis, value, circular = false) {
  let closest = 0
  let distance = Infinity
  for (let index = 0; index < axis.length; index++) {
    const offset = Math.abs(axis[index] - value)
    const step = circular ? Math.min(offset % 360, 360 - offset % 360) : offset
    if (step < distance) {
      distance = step
      closest = index
    }
  }
  return closest
}

// Scientific colour scales. These map data to pixels and are independent of UI theme colours.
export const globePalettes = {
  blueRed: [[33, 102, 172], [247, 247, 247], [178, 24, 43]],
  violetOrange: [[94, 60, 153], [247, 247, 247], [230, 97, 1]]
}

export function globeGradient(palette) {
  return `linear-gradient(90deg, ${globePalettes[palette].map(colour => `rgb(${colour.join(', ')})`).join(', ')})`
}

// Remember each source index when sorting coordinates. Wrap the longitude interval at the
// sampled end points so the antimeridian is interpolated like any other grid interval.
function coordinateLookup(coordinates, circular) {
  const ordered = coordinates.map((coord, index) => ({ coord: circular ? ((coord % 360) + 360) % 360 : coord, index }))
    .sort((a, b) => a.coord - b.coord)
  if (circular) {
    ordered.unshift({ ...ordered.at(-1), coord: ordered.at(-1).coord - 360 })
    ordered.push({ ...ordered[1], coord: ordered[1].coord + 360 })
  }
  return value => {
    if (circular) value = ((value % 360) + 360) % 360
    const first = ordered[0], last = ordered.at(-1)
    if (value <= first.coord) return [[first.index, 1]]
    if (value >= last.coord) return [[last.index, 1]]
    const right = ordered.findIndex(entry => entry.coord > value)
    const a = ordered[right - 1], b = ordered[right]
    const fraction = (value - a.coord) / (b.coord - a.coord)
    return fraction === 0 ? [[a.index, 1]] : [[a.index, 1 - fraction], [b.index, fraction]]
  }
}

export function renderGlobeSlice({ globe, selection, values, valid, lastRow }, roles, palette, limit, canvas, size) {
  const [rowRole, columnRole] = roles
  const [rowStride, colStride] = selection.strides
  const rows = values.map((_, i) => globe[rowRole][selection.y + i * rowStride])
  if (lastRow) {
    rows.push(globe[rowRole][lastRow.selection.y])
    values = values.concat(lastRow.values)
    valid = valid.concat(lastRow.valid)
  }
  const columns = values[0].map((_, i) => globe[columnRole][selection.x + i * colStride])
  const geographic = columnRole === 'longitude'
  const columnRange = geographic ? [-180, 180] : [-90, 90]
  const rowRange = rowRole === 'latitude' ? [90, -90] : [Math.min(...rows), Math.max(...rows)]
  const lookupRows = coordinateLookup(rows, false)
  const lookupColumns = coordinateLookup(columns, geographic)
  const [width, height] = size
  const sample = (range, i, count) => range[0] + (range[1] - range[0]) * (i + 0.5) / count
  const rasterRows = Array.from({ length: height }, (_, y) => lookupRows(sample(rowRange, y, height)))
  const rasterColumns = Array.from({ length: width }, (_, x) => lookupColumns(sample(columnRange, x, width)))
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  const pixels = context.createImageData(width, height)
  const paint = palettePixel(pixels.data, palette, limit)
  // Convert each source cell once. NaN keeps every pixel using a masked neighbour transparent.
  const samples = values.map((row, y) => row.map((cell, x) => valid[y][x] ? Number(cell) : NaN))
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      let value = 0
      for (const [row, rowWeight] of rasterRows[y]) {
        for (const [column, columnWeight] of rasterColumns[x]) {
          value += samples[row][column] * rowWeight * columnWeight
        }
      }
      if (!Number.isFinite(value)) continue
      paint(4 * (width * y + x), value)
    }
  }
  context.putImageData(pixels, 0, 0)
  return { rowRange, columnRange }
}

function palettePixel(pixels, palette, limit) {
  const [negative, centre, positive] = globePalettes[palette]
  return (offset, value) => {
    const mix = Math.min(1, Math.abs(value) / limit)
    const endpoint = value < 0 ? negative : positive
    for (let channel = 0; channel < 3; channel++) {
      pixels[offset + channel] = centre[channel] + mix * (endpoint[channel] - centre[channel])
    }
    pixels[offset + 3] = 255
  }
}

export function renderGlobeCurtain({ values, valid }, palette, limit, canvas) {
  canvas.width = values[0].length
  canvas.height = values.length
  const context = canvas.getContext('2d')
  const pixels = context.createImageData(canvas.width, canvas.height)
  const paint = palettePixel(pixels.data, palette, limit)
  values.forEach((row, y) => row.forEach((value, x) => {
    if (valid[y][x]) paint(4 * (canvas.width * y + x), Number(value))
  }))
  context.putImageData(pixels, 0, 0)
}

const radians = Math.PI / 180
export function globePosition(lon, lat, radius = 1) {
  const cosLat = Math.cos(lat * radians)
  return new Vector3(radius * cosLat * Math.cos(lon * radians), radius * Math.sin(lat * radians),
    -radius * cosLat * Math.sin(lon * radians))
}

export function globeCoordinate(vector) {
  return [Math.atan2(-vector.z, vector.x) / radians, Math.asin(Math.min(1, Math.max(-1, vector.y))) / radians]
}

// Slots keep their colour and label when another point is removed.
export const profileSlots = { A: 'primary', B: 'success', C: 'danger' }

export function profilePins(saved, globe) {
  if (!Array.isArray(saved)) return []
  const pins = []
  for (const entry of saved) {
    const { x, y, slot, hidden } = entry ?? {}
    if (typeof slot !== 'string' || !Object.hasOwn(profileSlots, slot) ||
        !Number.isInteger(x) || x < 0 || x >= globe.longitude.length ||
        !Number.isInteger(y) || y < 0 || y >= globe.latitude.length ||
        pins.some(pin => pin.slot === slot || (pin.x === x && pin.y === y))) continue
    pins.push({ x, y, slot, hidden: hidden === true })
    if (pins.length === Object.keys(profileSlots).length) break
  }
  return pins
}

export function profileDifference(fixed, current) {
  if (fixed == null || current == null) return '—'
  const delta = Number(fixed) - Number(current)
  return (delta > 0 ? '+' : '') + Number(delta.toPrecision(6))
}

function sampleAt(slice, row, column, depth) {
  const raw = slice.values[row][column]
  const valid = slice.valid[row][column]
  if (typeof valid !== 'boolean' || (valid && (typeof raw !== 'string' || !raw.trim() || !Number.isFinite(Number(raw))))) {
    throw new Error('Invalid NetCDF profile sample')
  }
  return { depth, value: valid ? raw : null }
}

// Fill the widest physical gaps first. Preserve close neighbours by index.
function firstBand(depth, layer, size) {
  const indices = new Set([0, depth.length - 1, layer])
  if (layer > 0) indices.add(layer - 1)
  if (layer + 1 < depth.length) indices.add(layer + 1)
  while (indices.size < size) {
    const ordered = [...indices].sort((a, b) => a - b)
    let gap = -1, next
    for (let i = 1; i < ordered.length; i++) {
      const a = ordered[i - 1], b = ordered[i]
      const span = Math.abs(depth[b] - depth[a])
      if (b - a <= 1 || span <= gap) continue
      gap = span
      const mid = (depth[a] + depth[b]) / 2
      next = a + 1
      for (let j = a + 2; j < b; j++) {
        if (Math.abs(depth[j] - mid) < Math.abs(depth[next] - mid)) next = j
      }
    }
    indices.add(next)
  }
  return indices
}

export function depthBands(depth, width, layer) {
  const size = Math.min(128, Math.floor(4096 / width))
  const bands = []
  let rest = depth.map((_, i) => i)
  if (layer != null && rest.length > size) {
    const first = firstBand(depth, layer, rest.length === size + 1 ? size - 1 : size)
    bands.push(rest.filter(i => first.has(i)))
    rest = rest.filter(i => !first.has(i))
  }
  // Balance the tail so that no curtain contains just one depth index.
  const count = Math.ceil(rest.length / size)
  for (let n = 0; n < count; n++) {
    bands.push(rest.slice(Math.floor(n * rest.length / count), Math.floor((n + 1) * rest.length / count)))
  }
  return bands
}

// Cells are distinct and in caller order. A curtain needs at least three columns.
export async function readDepthColumns(target, cells, loadSlice, signal, progress) {
  if (cells.length < 3) {
    const profiles = []
    for (const { x, y } of cells) profiles.push(await readDepthProfile({ ...target, x, y }, loadSlice, signal))
    return profiles
  }
  const { variable, globe } = target
  const columns = cells.map(({ x, y }) => [y, x])
  const samples = columns.map(() => [])
  const bands = depthBands(globe.depth, columns.length, progress?.layer)
  const windows = bands.map(indices => ({ variable: variable.name, curtain: { columns, depth_indices: indices } }))
  // Publish the sparse path preview before waiting for any refinement bands.
  const groups = progress && windows.length > 1 ? [windows.slice(0, 1), windows.slice(1)] : [windows]
  for (const group of groups) {
    const slices = await readSliceBatch(group, loadSlice, signal, target)
    signal.throwIfAborted()
    slices.forEach((slice, i) => append(slice, group[i].curtain.depth_indices))
    if (progress && group === groups[0] && groups.length > 1) progress.preview(samples, bands[0])
  }
  return samples

  function append(slice, indices) {
    const returned = slice.selection?.curtain
    if (slice.selection?.variable !== variable.name ||
        JSON.stringify(returned?.columns) !== JSON.stringify(columns) ||
        JSON.stringify(returned?.depth_indices) !== JSON.stringify(indices) ||
        slice.values.length !== indices.length || slice.valid.length !== indices.length) {
      throw new Error('Mismatched NetCDF curtain')
    }
    indices.forEach((index, row) => {
      if (slice.values[row].length !== columns.length || slice.valid[row].length !== columns.length) {
        throw new Error('Incomplete NetCDF curtain')
      }
      samples.forEach((column, i) => { column[index] = sampleAt(slice, row, i, globe.depth[index]) })
    })
  }
}

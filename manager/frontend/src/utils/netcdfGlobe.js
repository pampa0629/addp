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

// Read a single source column in bounded windows, without globe display strides.
export async function readDepthProfile({ variable, globe, x, y, version }, loadSlice, signal) {
  const { axes } = globeSliceSelection(variable, y, ['depth', 'longitude'])
  const samples = []
  const windowSize = 128
  for (let offset = 0; offset < globe.depth.length; offset += windowSize) {
    signal.throwIfAborted()
    const height = Math.min(windowSize, globe.depth.length - offset)
    const slice = await loadSlice({ variable: variable.name, axes, indices: [y], x, y: offset, width: 1, height }, signal)
    signal.throwIfAborted()
    if (!version || slice.source_version !== version || slice.values.length !== height || slice.valid.length !== height) {
      throw new Error('Incomplete NetCDF profile')
    }
    for (let row = 0; row < height; row++) {
      const raw = slice.values[row][0]
      const valid = slice.valid[row][0]
      if (typeof valid !== 'boolean' || (valid && (typeof raw !== 'string' || !raw.trim() || !Number.isFinite(Number(raw))))) {
        throw new Error('Invalid NetCDF profile sample')
      }
      samples.push({ depth: globe.depth[offset + row], value: valid ? raw : null })
    }
  }
  return samples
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
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      let value = 0
      for (const [row, rowWeight] of rasterRows[y]) {
        for (const [column, columnWeight] of rasterColumns[x]) {
          value += valid[row][column] ? Number(values[row][column]) * rowWeight * columnWeight : NaN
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

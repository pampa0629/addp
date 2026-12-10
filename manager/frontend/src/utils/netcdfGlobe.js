export function globeSliceSelection(variable, layer) {
  const coordinates = ['latitude', 'longitude'].map(role => variable.dimensions[variable.preview.axis_roles.indexOf(role)])
  const strides = coordinates.map(axis => Math.ceil(Number(axis.size) / 64))
  return {
    variable: variable.name,
    axes: coordinates.map(axis => axis.name),
    indices: [layer],
    x: 0, y: 0,
    width: Math.ceil(Number(coordinates[1].size) / strides[1]),
    height: Math.ceil(Number(coordinates[0].size) / strides[0]),
    strides
  }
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

export function globeTexture({ globe, selection, values, valid }) {
  const canvas = document.createElement('canvas')
  canvas.width = 360
  canvas.height = 180
  const context = canvas.getContext('2d')
  const pixels = context.createImageData(canvas.width, canvas.height)
  const depths = values.flatMap((row, y) => row.filter((_, x) => valid[y][x]).map(value => Math.abs(Number(value))))
  const limit = Math.max(1, Math.ceil(Math.max(...depths)))
  const lat = values.map((_, i) => globe.latitude[selection.y + i * selection.strides[0]])
  const lon = values[0].map((_, i) => globe.longitude[selection.x + i * selection.strides[1]])
  const rows = Array.from({ length: canvas.height }, (_, y) => nearestCoordinate(lat, 89.5 - y))
  const columns = Array.from({ length: canvas.width }, (_, x) => nearestCoordinate(lon, x - 179.5, true))
  for (let y = 0; y < canvas.height; y++) {
    for (let x = 0; x < canvas.width; x++) {
      const row = rows[y], column = columns[x]
      if (!valid[row][column]) continue
      const value = Number(values[row][column])
      const t = Math.min(1, Math.abs(value) / limit)
      const endpoint = value < 0 ? [33, 102, 172] : [178, 24, 43]
      const offset = 4 * (canvas.width * y + x)
      for (let channel = 0; channel < 3; channel++) {
        pixels.data[offset + channel] = 247 + t * (endpoint[channel] - 247)
      }
      pixels.data[offset + 3] = 255
    }
  }
  context.putImageData(pixels, 0, 0)
  return { canvas, limit }
}

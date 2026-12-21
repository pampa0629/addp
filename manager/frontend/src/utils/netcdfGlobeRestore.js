import { batchSlices, fitsOneBatch, globeSliceSelection, pointWindows } from './netcdfGlobe.js'
import { curtainSelection, globeRegion } from './netcdfGlobeRegion.js'

export const sections = [
  { axis: 'latitude', column: 'longitude', title: 'manager.netcdfGlobe.latitudeSection' },
  { axis: 'longitude', column: 'latitude', title: 'manager.netcdfGlobe.longitudeSection' }
]

export function sectionPlan(variable, fixed, last) {
  const windows = []
  const plans = sections.map(({ axis, column }, i) => {
    const selection = globeSliceSelection(variable, fixed[i], ['depth', column])
    const index = windows.length
    windows.push(selection)
    // Include the original last depth when the uniform stride stops short.
    const tail = (selection.height - 1) * selection.strides[0] !== last
    if (tail) windows.push({ ...selection, y: last, height: 1 })
    return { axis, index, tail }
  })
  return { windows, plans }
}

export function regionWindows(variable, top, bottom, curtain) {
  return [globeSliceSelection(variable, top), globeSliceSelection(variable, bottom), curtain]
}

// These are user selections, never a source of coordinates or a saved request.
function restoreGroups(variable, saved, plane) {
  const { cell, region, layer } = saved
  const size = role => Number(variable.dimensions[variable.preview.axis_roles.indexOf(role)].size)
  const depth = size('depth'), rows = size('latitude'), cols = size('longitude')
  const inside = (n, limit) => Number.isInteger(n) && n >= 0 && n < limit
  const validCell = pair => Array.isArray(pair) && pair.length === 2 &&
    inside(pair[0], rows) && inside(pair[1], cols)
  if (!saved.source_version || saved.variable !== plane.variable || !inside(layer, depth) ||
      layer !== plane.indices[0] || ![depth, rows, cols].every(n => Number.isInteger(n) && n >= 2 && n <= 4096)) return []
  if (region?.active) {
    if (!inside(region.top, depth) || !inside(region.bottom, depth) || region.top === region.bottom ||
        !Array.isArray(region.columns) || region.columns.length < 3 || region.columns.length > 96 ||
        !region.columns.every(validCell) || !globeRegion(region.vertices)) return []
    const curtain = curtainSelection(variable, region.columns, region.top, region.bottom)
    return [regionWindows(variable, region.top, region.bottom, curtain)]
  }
  if (saved.path?.active || !validCell(cell) || !Number.isFinite(saved.latitude) || !Number.isFinite(saved.longitude)) return []
  const [y, x] = cell
  const groups = [pointWindows({ variable, x, y }, plane, depth, !saved.pins?.length)]
  if (saved.sections === true) groups.push(sectionPlan(variable, cell, depth - 1).windows)
  return groups
}

// Only the first render can claim each request, by its full selection as
// recomputed from the fresh overview. Unclaimed reads never survive that render.
export function startRestore(variable, saved, plane, loadSlice) {
  return prepareWindows(restoreGroups(variable, saved, plane), loadSlice)
}

export function prepareGlobe(variable, saved, loadSlice) {
  const plane = globeSliceSelection(variable, saved.layer)
  const groups = restoreGroups(variable, saved, plane)
  if (!groups.length) return
  const windows = [plane, ...groups.flat()]
  // Only the saved, verified layer + point + full column (+ both sections)
  // can share the larger budget. Keep ordinary requests independent.
  if (variable.preview.view === 'mantle_sections' &&
      !saved.region?.active && groups[0].length > 1 && windows.length > 4 &&
      fitsOneBatch(windows, 9)) {
    return prepareRestoreBatch(windows, groups, saved.source_version, loadSlice)
  }
  return prepareWindows([[plane], ...groups], loadSlice)
}

// The overview owns cancellation. Other consumers can only claim their exact
// selection after recomputing it from the freshly returned axes.
function prepareRestoreBatch(windows, groups, version, loadSlice) {
  const controller = new AbortController()
  const overviewKey = JSON.stringify(windows[0])
  const pending = new Map([[overviewKey, 0]])
  let offset = 1
  for (const group of groups) {
    pending.set(JSON.stringify({ batch: group }), offset)
    offset += group.length
  }
  const result = loadSlice({ batch: windows }, controller.signal).then(response => {
    const slices = batchSlices(response, windows.length, version)
    for (const [i, slice] of slices.entries()) {
      const expected = windows[i]
      const actual = slice.selection
      if (!actual || Object.keys(actual).length !== Object.keys(expected).length ||
          Object.keys(expected).some(key => JSON.stringify(actual[key]) !== JSON.stringify(expected[key])) ||
          [slice.values, slice.valid].some(rows => !Array.isArray(rows) || rows.length !== expected.height ||
            rows.some(row => !Array.isArray(row) || row.length !== expected.width))) {
        throw new Error('Unexpected NetCDF restore window')
      }
    }
    const [plane, point] = slices
    const index = plane.selection.indices[0]
    const segment = slices[2 + Math.floor(index / 128)]
    const row = index - segment.selection.y
    if (plane.globe?.batch_supported !== true || point.valid[0][0] !== segment.valid[row][0] ||
        point.values[0][0] !== segment.values[row][0]) {
      throw new Error('Inconsistent NetCDF restore point')
    }
    return response
  })
  result.catch(() => {})
  return {
    load(request, signal) {
      const key = JSON.stringify(request)
      const start = pending.get(key)
      if (start === undefined) return loadSlice(request, signal)
      pending.delete(key)
      if (start === 0) signal.addEventListener('abort', () => controller.abort(), { once: true })
      return result.then(response => {
        signal.throwIfAborted()
        return start === 0 ? response.slices[0] :
          { ...response, slices: response.slices.slice(start, start + request.batch.length) }
      })
    },
    clear() {
      if (pending.has(overviewKey)) controller.abort()
      pending.clear()
    }
  }
}

function prepareWindows(groups, loadSlice) {
  const pending = new Map()
  for (const windows of groups) {
    if (!fitsOneBatch(windows)) continue
    const request = windows.length === 1 ? windows[0] : { batch: windows }
    const controller = new AbortController()
    const result = loadSlice(request, controller.signal)
    result.catch(() => {}) // A failure can arrive before the overview. Propagate it on claim.
    pending.set(JSON.stringify(request), { controller, result })
  }
  return {
    load(request, signal) {
      const key = JSON.stringify(request)
      const entry = pending.get(key)
      if (!entry) return loadSlice(request, signal)
      pending.delete(key)
      signal.addEventListener('abort', () => entry.controller.abort(), { once: true })
      return entry.result
    },
    clear() {
      for (const entry of pending.values()) entry.controller.abort()
      pending.clear()
    }
  }
}

import { onScopeDispose, shallowReactive, watch } from 'vue'
import { readDepthColumns } from '@/utils/netcdfGlobe'

export const cellKey = ({ x, y }) => y + ',' + x

// The parent scopes this component to one file revision and variable.
// Keep completed columns for pinned points, never values from detached requests.
export function useNetCDFDepthColumns(props) {
  const columns = shallowReactive(new Map())
  let queue = Promise.resolve()

  function enqueue(cells) {
    const keys = cells.map(cellKey)
    const target = props.target
    const controller = new AbortController()
    const { signal } = controller
    keys.forEach(key => columns.set(key, { controller }))
    queue = queue.then(async () => {
      if (signal.aborted) return
      try {
        const samples = await readDepthColumns(target, cells, props.loadSlice, signal)
        if (!signal.aborted) keys.forEach((key, i) => columns.set(key, { samples: samples[i] }))
      } catch {
        if (!signal.aborted) keys.forEach(key => columns.set(key, { failed: true }))
      }
    })
  }

  watch([() => props.target, () => props.pins], ([target, pins]) => {
    if (target?.samples && !columns.has(cellKey(target))) {
      columns.set(cellKey(target), { samples: target.samples })
    }
    const wanted = new Set(pins.map(cellKey))
    const visible = target ? [target, ...pins.filter(pin => !pin.hidden)] : []
    const required = new Set(visible.map(cellKey))
    for (const [key, column] of columns) {
      if (!required.has(key) && (!wanted.has(key) || !column.samples)) {
        column.controller?.abort()
        columns.delete(key)
      }
    }
    // Removing one pending cell cancels its whole batch. Requeue only still-visible gaps.
    const missing = [...new Map(visible.map(cell => [cellKey(cell), cell]))]
      .filter(([key]) => !columns.has(key) || columns.get(key).controller?.signal.aborted)
      .map(([, cell]) => cell)
    if (missing.length >= 3) enqueue(missing)
    else missing.forEach(cell => enqueue([cell]))
  }, { immediate: true })

  onScopeDispose(() => {
    for (const column of columns.values()) column.controller?.abort()
    columns.clear()
  })

  return { column: cell => columns.get(cellKey(cell)), read: cell => enqueue([cell]) }
}

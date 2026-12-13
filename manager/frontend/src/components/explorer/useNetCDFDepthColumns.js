import { onScopeDispose, shallowReactive, watch } from 'vue'
import { readDepthProfile } from '@/utils/netcdfGlobe'

export const cellKey = ({ x, y }) => y + ',' + x

// The parent scopes this component to one file revision and variable.
// Keep completed columns for pinned points, never values from detached requests.
export function useNetCDFDepthColumns(props) {
  const columns = shallowReactive(new Map())
  let queue = Promise.resolve()

  function read(cell) {
    const key = cellKey(cell)
    const controller = new AbortController()
    const { signal } = controller
    const target = { ...props.target, x: cell.x, y: cell.y }
    columns.set(key, { controller })
    queue = queue.then(async () => {
      if (signal.aborted) return
      try {
        const samples = await readDepthProfile(target, props.loadSlice, signal)
        if (!signal.aborted) columns.set(key, { samples })
      } catch {
        if (!signal.aborted) columns.set(key, { failed: true })
      }
    })
  }

  watch([() => props.target, () => props.pins], ([target, pins]) => {
    const wanted = new Set(pins.map(cellKey))
    const visible = target ? [target, ...pins.filter(pin => !pin.hidden)] : []
    const required = new Set(visible.map(cellKey))
    for (const [key, column] of columns) {
      if (!required.has(key) && (!wanted.has(key) || !column.samples)) {
        column.controller?.abort()
        columns.delete(key)
      }
    }
    for (const cell of visible) {
      if (!columns.has(cellKey(cell))) read(cell)
    }
  }, { immediate: true })

  onScopeDispose(() => {
    for (const column of columns.values()) column.controller?.abort()
    columns.clear()
  })

  return { column: cell => columns.get(cellKey(cell)), read }
}

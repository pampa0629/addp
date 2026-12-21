import { buildLocator, getResourceItemByCatalogPath } from '@addp/common-frontend'
import client from '@/api/client'
import { quickViewAPI } from '@/api/quickView'
import { dataExplorerAPI } from '@/api/dataExplorer'
import { useAuthStore } from '@/store/auth'

// A URL can contain an obsolete item ID. Check the exact visible path before
// requesting anything from Manager. Only the visible tree can publish it.
export function prepareLocatedFile(store, locator, loc, enginesReady, locating) {
  if (loc.type !== 'file' || !loc.itemId || !/\.(nc4?|cdf)$/i.test(loc.path.at(-1)) ||
      buildLocator(loc) !== locator || loc.path.some(part => part.includes('/'))) return
  const auth = useAuthStore()
  const user = auth.user?.id
  // A refreshed context can have the same IDs, including after a tenant round trip.
  const context = auth.authContext
  const tenant = context?.context?.tenant_id
  if (!user || !tenant) return
  const controller = new AbortController()
  const { signal } = controller
  const current = () => !signal.aborted && user === auth.user?.id &&
    context === auth.authContext && tenant === context.context?.tenant_id &&
    store.isEngineAvailable(loc.engineId) &&
    store.engineById(loc.engineId)?.engine_type === 'nfs'
  const requireCurrent = value => {
    if (!current()) throw new DOMException('', 'AbortError')
    return value
  }
  const pageSize = store.pagination.pageSize
  let preview, state, globe, saved, denial
  const discard = () => {
    controller.abort()
    globe?.clear()
  }

  async function begin() {
    await enginesReady
    if (!locating() || !current()) return
    const path = loc.path.join('/')
    let item
    try {
      item = await getResourceItemByCatalogPath('/api/v1/meta', { engine_id: loc.engineId, catalog_path: path })
    } catch (error) {
      if ([401, 403, 404].includes(error.response?.status)) denial = error
      return
    }
    if (!locating() || !current() || item?.engine_id !== loc.engineId || item.id !== loc.itemId ||
        item.full_name !== path || item.item_type !== 'file' ||
        item.attributes?.item?.format !== 'netcdf' || item.attributes.item.layout !== 'single') return

    preview = client.get('/manager/preview', { params: { locator, page: 1, page_size: pageSize }, signal })
      .then(result => {
        if (result?.metadata?.locator !== locator) throw new Error('Preview target changed')
        return requireCurrent(result)
      })
    state = quickViewAPI.getPreviewStateByLocator(locator, signal).then(requireCurrent)
    const [result, settings] = await Promise.all([preview, state])
    if (!locating() || !current()) return
    saved = settings?.view_state?.basic_preview?.grid?.globe
    const attrs = result.data?.object?.attributes
    if (result.preview_type !== 'object' || !saved?.open || !saved.source_version || saved.source_version !== attrs?.format_info?.netcdf?.source_version) return
    const child = attrs.type_info?.container?.children?.find(c => c.name === saved.variable)
    if (child?.native?.preview?.view !== 'mantle_sections') return
    const { prepareGlobe } = await import('./netcdfGlobeRestore')
    if (locating() && current()) globe = prepareGlobe({ ...child.native, name: child.name }, saved,
      (selection, requestSignal) => dataExplorerAPI.readGridSlice(locator, selection, requestSignal))
  }

  // Preview and state errors must reach their original owners on claim.
  begin().catch(() => {})
  return {
    discard,
    take(target) {
      if (target !== locator || !locating() || !current() || store.pagination.pageSize !== pageSize) return
      if (denial) throw denial
      if (!preview) return
      return {
        discard,
        takePreview(params) {
          if (!current() || params.locator !== locator || params.page !== 1 || params.page_size !== pageSize ||
              Object.keys(params).length !== 3) return
          const result = preview
          preview = null
          return result
        },
        takeState(key) {
          if (!current() || key !== locator) return
          const result = state
          state = null
          return result
        },
        takeGlobe(key, version, variable) {
          if (!globe || !current() || key !== locator || saved.source_version !== version || saved.variable !== variable) return
          const { load, clear } = globe
          globe = null
          return {
            clear,
            async load(selection, requestSignal) {
              requireCurrent()
              return requireCurrent(await load(selection, requestSignal))
            }
          }
        }
      }
    }
  }
}

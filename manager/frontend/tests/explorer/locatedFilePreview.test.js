import { beforeEach, expect, it, vi } from 'vitest'
import { prepareLocatedFile } from '../../src/utils/locatedFilePreview'
import { globeSliceSelection } from '../../src/utils/netcdfGlobe'

const api = vi.hoisted(() => ({
  auth: { user: { id: 7 } }, lookup: vi.fn(), preview: vi.fn(), settings: vi.fn(), slice: vi.fn()
}))
vi.mock('@/store/auth', () => ({ useAuthStore: () => api.auth }))
vi.mock('@/api/client', () => ({ default: { get: api.preview } }))
vi.mock('@/api/quickView', () => ({ quickViewAPI: { getPreviewStateByLocator: api.settings } }))
vi.mock('@/api/dataExplorer', () => ({ dataExplorerAPI: { readGridSlice: api.slice } }))
vi.mock('@addp/common-frontend', async () => ({
  ...await import('@common-ui/types/resourceLocator.js'),
  getResourceItemByCatalogPath: api.lookup
}))

const locator = 'addp://engine/14/path/mantle.nc?type=file&item_id=31'
const loc = { engineId: 14, path: ['mantle.nc'], type: 'file', itemId: 31 }
const store = {
  pagination: { pageSize: 50 }, isEngineAvailable: () => true, engineById: () => ({ engine_type: 'nfs' })
}
const params = { locator, page: 1, page_size: 50 }
const item = {
  engine_id: 14, full_name: 'mantle.nc', id: 31, item_type: 'file',
  attributes: { item: { format: 'netcdf', layout: 'single' } }
}
const setContext = tenant => { api.auth.authContext = { context: { tenant_id: tenant } } }
const prepare = engines => prepareLocatedFile(store, locator, loc, engines, () => true)
const settle = () => new Promise(resolve => setImmediate(resolve))

beforeEach(() => {
  vi.resetAllMocks()
  setContext(1)
  api.lookup.mockResolvedValue(item)
  api.preview.mockResolvedValue({ metadata: { locator } })
  api.settings.mockResolvedValue({})
})

it('does not resume a pending lookup after leaving and returning to the original tenant', async () => {
  const engines = Promise.withResolvers()
  const task = prepare(engines.promise)
  setContext(2)
  setContext(1)
  engines.resolve()
  await settle()
  expect(api.lookup).not.toHaveBeenCalled()
  expect(task.take(locator)).toBeUndefined()

  const next = prepare()
  await settle()
  await expect(next.take(locator).takePreview(params)).resolves.toEqual({ metadata: { locator } })
  expect(api.preview).toHaveBeenCalledTimes(1)
})

it('ignores a late path confirmation after a same-tenant authorization refresh', async () => {
  const lookup = Promise.withResolvers()
  api.lookup.mockReturnValueOnce(lookup.promise)
  const task = prepare()
  await settle()
  expect(api.lookup).toHaveBeenCalledOnce()
  setContext(1)
  lookup.resolve(item)
  await settle()
  expect(api.preview).not.toHaveBeenCalled()
  expect(api.settings).not.toHaveBeenCalled()
  expect(task.take(locator)).toBeUndefined()
})

it('does not reuse completed responses or an old denial in the replacement context', async () => {
  const ready = prepare()
  await settle()
  const file = ready.take(locator)
  api.lookup.mockRejectedValueOnce({ response: { status: 403 } })
  const denied = prepare()
  await settle()
  setContext(1)
  expect(file.takePreview(params)).toBeUndefined()
  expect(file.takeState(locator)).toBeUndefined()
  expect(denied.take(locator)).toBeUndefined()
})

it('invalidates both pending responses even after the visible tree claims the file', async () => {
  const preview = Promise.withResolvers(), settings = Promise.withResolvers()
  api.preview.mockReturnValueOnce(preview.promise)
  api.settings.mockReturnValueOnce(settings.promise)
  const task = prepare()
  await settle()
  const file = task.take(locator)
  const results = Promise.allSettled([file.takePreview(params), file.takeState(locator)])
  setContext(1)
  preview.resolve({ metadata: { locator } })
  settings.resolve({})
  expect(await results).toMatchObject([
    { status: 'rejected', reason: { name: 'AbortError' } },
    { status: 'rejected', reason: { name: 'AbortError' } }
  ])
  expect(api.slice).not.toHaveBeenCalled()
})

it('guards pending, buffered and fallback reads after handing the globe to the page', async () => {
  const axes = ['depth', 'latitude', 'longitude']
  const variable = {
    name: '/v', preview: { view: 'mantle_sections', axis_roles: axes },
    dimensions: axes.map(name => ({ name: '/' + name, size: 10 }))
  }
  const attributes = {
    format_info: { netcdf: { source_version: 'v1' } },
    type_info: { container: { children: [{ name: '/v', native: variable }] } }
  }
  const globe = { open: true, source_version: 'v1', variable: '/v', layer: 1, cell: [0, 0], latitude: 0, longitude: 0 }
  api.preview.mockResolvedValue({ preview_type: 'object', metadata: { locator }, data: { object: { attributes } } })
  api.settings.mockResolvedValue({ view_state: { basic_preview: { grid: { globe } } } })
  const plane = Promise.withResolvers()
  api.slice.mockReturnValueOnce(plane.promise).mockResolvedValue({})
  const task = prepare()
  await vi.waitFor(() => expect(api.slice).toHaveBeenCalledTimes(2))
  const file = task.take(locator)
  const { load, clear } = file.takeGlobe(locator, 'v1', '/v')
  const { signal } = new AbortController()
  const pending = load(globeSliceSelection(variable, 1), signal)
  setContext(1)
  plane.resolve({})
  await expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  await expect(load(api.slice.mock.calls[1][1], signal)).rejects.toMatchObject({ name: 'AbortError' })
  await expect(load(globeSliceSelection(variable, 2), signal)).rejects.toMatchObject({ name: 'AbortError' })
  expect(api.slice).toHaveBeenCalledTimes(2)
  clear()
})

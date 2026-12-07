import { readFileSync } from 'node:fs'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useExplorerStore } from '../../src/stores/explorer'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/api/client', () => ({ default: { get: mocks.get } }))

const locator = 'addp://engine/2/path/example/first?type=table&item_id=8'
const otherLocator = 'addp://engine/2/path/example/second?type=table&item_id=10'
const preview = { mode: 'table', columns: ['id'], rows: [{ id: 1 }], total: 1 }
const failure = status => ({ response: { status, data: { error: 'request refused' } } })

describe('explorer preview failure state', () => {
  it('uses one preview failure renderer for resource location and content preview', () => {
    const consumers = ['views/DataExplorer.vue', 'components/explorer/PreviewPanel.vue']
    for (const path of consumers) {
      const source = readFileSync(new URL(`../../src/${path}`, import.meta.url), 'utf8')
      expect(source).toMatch(/import PreviewFailure from ['"][^'"]*PreviewFailure.vue['"]/)
      expect(source).toContain('<PreviewFailure ')
      expect(source).not.toContain('const previewFailureKind =')
      expect(source).not.toContain('const previewFailureText =')
    }
  })

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('keeps network pages on the same DataItem and drops rows when access is withdrawn', async () => {
    const store = useExplorerStore()
    mocks.get.mockResolvedValueOnce({ ...preview, dataset_part: 'edges' })
    await store.loadPreview(locator)
    mocks.get.mockResolvedValueOnce({ ...preview, dataset_part: 'nodes' })
    await store.selectDatasetPart('nodes')
    expect(mocks.get.mock.lastCall[1].params).toMatchObject({ locator, page: 1, dataset_part: 'nodes' })
    expect(mocks.get.mock.lastCall[1].params).not.toHaveProperty('child_name')
    mocks.get.mockRejectedValueOnce(failure(403))
    await expect(store.loadPreview(locator, 2)).rejects.toBeDefined()
    expect(mocks.get.mock.lastCall[1].params).toMatchObject({ locator, page: 2, dataset_part: 'nodes' })
    expect(store.previewData).toBeNull()
    mocks.get.mockResolvedValueOnce(preview)
    await store.loadPreview(otherLocator)
    expect(mocks.get.mock.lastCall[1].params).not.toHaveProperty('dataset_part')
  })

  it.each([403, 404, 500, 503])('keeps HTTP %s distinct from an empty preview and clears old data', async status => {
    const store = useExplorerStore()
    store.previewData = preview
    mocks.get.mockRejectedValueOnce(failure(status))
    await expect(store.loadPreview(locator)).rejects.toMatchObject({ response: { status } })
    expect(store.previewError).toEqual({ status, code: '' })
    expect(store.previewData).toBeNull()
    expect(store.previewLoading).toBe(false)
  })

  it('retains the protection error code without retaining response details', async () => {
    const store = useExplorerStore()
    mocks.get.mockRejectedValueOnce({ response: { status: 403, data: {
      error_code: 'security_protection_required', error: 'private response detail'
    } } })
    await expect(store.loadPreview(locator)).rejects.toBeDefined()
    expect(store.previewError).toEqual({ status: 403, code: 'security_protection_required' })
    mocks.get.mockResolvedValueOnce(preview)
    await store.loadPreview(otherLocator)
    expect(store.previewError).toBeNull()
  })

  it.each([null, 17, { code: 'security_protection_required' }])('ignores a non-string error code %j', async code => {
    const store = useExplorerStore()
    mocks.get.mockRejectedValueOnce({ response: { status: 403, data: { error_code: code } } })
    await expect(store.loadPreview(locator)).rejects.toBeDefined()
    expect(store.previewError).toEqual({ status: 403, code: '' })
  })

  it('clears the failure when a new request starts, including successful empty results', async () => {
    const store = useExplorerStore()
    mocks.get.mockRejectedValueOnce(failure(403))
    await expect(store.loadPreview(locator)).rejects.toBeDefined()
    let complete
    mocks.get.mockImplementationOnce(() => new Promise(resolve => { complete = resolve }))
    const request = store.loadPreview(locator)
    expect(store.previewError).toBeNull()
    complete({ mode: 'table', columns: ['id'], rows: [], total: 0 })
    await request
    expect(store.previewError).toBeNull()
    expect(store.previewData.rows).toEqual([])
  })

  it('does not let a stale rejection overwrite the current successful preview', async () => {
    const store = useExplorerStore()
    let rejectOld
    mocks.get.mockImplementationOnce(() => new Promise((resolve, reject) => { rejectOld = reject }))
    const oldRequest = store.loadPreview(locator)
    const oldResult = expect(oldRequest).resolves.toBeNull()
    mocks.get.mockResolvedValueOnce(preview)
    await store.loadPreview(otherLocator)
    rejectOld(failure(403))
    await oldResult
    expect(store.previewError).toBeNull()
    expect(store.previewData).toEqual(preview)
  })

  it('tracks child failure without displaying the previous child content', async () => {
    const store = useExplorerStore()
    store.previewData = { object: { content: { kind: 'container', json: { children: [] } } } }
    store.activeChildPreviewData = preview
    mocks.get.mockRejectedValueOnce(failure(403))
    await expect(store.loadPreview(locator, 1, 'child')).rejects.toBeDefined()
    expect(store.previewError).toEqual({ status: 403, code: '' })
    expect(store.activeChildPreviewData).toBeNull()
    expect(store.childPreviewLoading).toBe(false)
    store.clearPreview()
    expect(store.previewError).toBeNull()
  })

  it('reloads the container index and retains the selected child, reference and page', async () => {
    const store = useExplorerStore()
    const container = { object: { content: { kind: 'container', json: {
      default_child: 'Cities', children: [{ key: 'Cities' }, { key: 'Readings' }]
    } } } }
    store.previewData = container
    mocks.get.mockResolvedValueOnce(preview)
    await store.loadPreview(locator, 2, 'Readings', 'measurements.csv', 'nested', 'Readings')
    const refreshed = { object: { content: { kind: 'container', json: {
      ...container.object.content.json, summary: { child_count: 2 }
    } } } }
    mocks.get.mockResolvedValueOnce(refreshed).mockResolvedValueOnce(preview)
    await store.reloadPreview()
    expect(mocks.get.mock.calls.slice(-2).map(([, { params }]) => params)).toEqual([
      { locator, page: 2, page_size: 20 },
      { locator, page: 2, page_size: 20, child_name: 'Readings', ref_path: 'measurements.csv', nested_child_path: 'nested' }
    ])
    expect(store.previewData).toEqual(refreshed)
    expect(store.activeChildPreviewData).toEqual(preview)
    expect(store.selectedChildKey).toBe('Readings')
    expect(store.pagination.page).toBe(2)
  })

  it('selects the new default first page when the refreshed index no longer contains the selected child', async () => {
    const store = useExplorerStore()
    mocks.get.mockResolvedValueOnce(preview)
    await store.loadPreview(locator, 3, 'Removed')
    mocks.get.mockResolvedValueOnce({ object: { content: { kind: 'container', json: {
      default_child: 'New', children: [{ key: 'New' }]
    } } } }).mockResolvedValueOnce(preview)
    await store.reloadPreview()
    expect(mocks.get.mock.lastCall[1].params).toEqual({ locator, page: 1, page_size: 20, child_name: 'New' })
    expect(store.selectedChildKey).toBe('New')
    expect(store.pagination.page).toBe(1)
  })

  it('does not restore the old child when another child is selected during a container reload', async () => {
    const store = useExplorerStore()
    mocks.get.mockResolvedValueOnce(preview)
    await store.loadPreview(locator, 2, 'Cities')
    let complete
    mocks.get.mockImplementationOnce(() => new Promise(resolve => { complete = resolve }))
    const reload = store.reloadPreview()
    mocks.get.mockResolvedValueOnce(preview)
    await store.loadPreview(locator, 1, 'Readings')
    complete({ object: { content: { kind: 'container', json: {
      default_child: 'Cities', children: [{ key: 'Cities' }, { key: 'Readings' }]
    } } } })
    await expect(reload).resolves.toBeNull()
    expect(store.selectedChildKey).toBe('Readings')
    expect(store.activeChildPreviewData).toEqual(preview)
    expect(mocks.get).toHaveBeenCalledTimes(3)
  })

  it('reloads a standalone table on its current page without requesting a child', async () => {
    const store = useExplorerStore()
    mocks.get.mockResolvedValue(preview)
    await store.loadPreview(locator, 2)
    await store.reloadPreview()
    expect(mocks.get.mock.lastCall[1].params).toEqual({ locator, page: 2, page_size: 20 })
    expect(store.selectedChildKey).toBe('')
  })
  it.each(['', 'default_child', 'active_child'])('keeps an array index passive with %s selection until a grid is requested', async field => {
    const store = useExplorerStore()
    const index = { children: [{ name: '/temperature', key: '/temperature', child_kind: 'array' }] }
    if (field) index[field] = '/temperature'
    const container = { object: { content: { kind: 'container', json: index } } }
    mocks.get.mockImplementation((_, { params }) => params.child_name
      ? Promise.reject(failure(400))
      : Promise.resolve(container))
    await expect(store.loadPreview(locator)).resolves.toEqual(container)
    expect(store.selectedChildName).toBe('')
    expect(store.activeChildPreviewData).toBeNull()
    expect(mocks.get).toHaveBeenCalledTimes(1)
    await expect(store.reloadPreview()).resolves.toEqual(container)
    expect(mocks.get).toHaveBeenCalledTimes(2)
    expect(mocks.get.mock.calls.every(([, { params }]) => !params.child_name)).toBe(true)
  })

  it.each(['', 'child'])('ignores a late successful %s preview after the current protection refusal', async child => {
    const store = useExplorerStore()
    let resolveOld
    mocks.get.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const old = store.loadPreview(locator, 1, child)
    mocks.get.mockRejectedValueOnce({ response: { status: 403, data: { error_code: 'security_protection_required' } } })
    await expect(store.loadPreview(locator, 1, child)).rejects.toBeDefined()
    resolveOld(preview)
    await expect(old).resolves.toBeNull()
    expect(store.previewError).toEqual({ status: 403, code: 'security_protection_required' })
    expect(store.previewData).toBeNull()
    expect(store.activeChildPreviewData).toBeNull()
    expect(store.previewLoading).toBe(false)
    expect(store.childPreviewLoading).toBe(false)
  })

  it.each(['', 'child'])('does not revive a cleared in-flight %s preview', async child => {
    const store = useExplorerStore()
    let resolveOld
    mocks.get.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const old = store.loadPreview(locator, 1, child)
    store.clearPreview()
    resolveOld(preview)
    await expect(old).resolves.toBeNull()
    expect(store.previewError).toBeNull()
    expect(store.previewData).toBeNull()
    expect(store.activeChildPreviewData).toBeNull()
    expect(store.previewLoading).toBe(false)
    expect(store.childPreviewLoading).toBe(false)
  })

  it('keeps the current protection reason when an older same-resource request fails', async () => {
    const store = useExplorerStore()
    let rejectOld
    mocks.get.mockImplementationOnce(() => new Promise((resolve, reject) => { rejectOld = reject }))
    const old = store.loadPreview(locator)
    mocks.get.mockRejectedValueOnce({ response: { status: 403, data: { error_code: 'security_protection_required' } } })
    await expect(store.loadPreview(locator)).rejects.toBeDefined()
    rejectOld(failure(500))
    await expect(old).resolves.toBeNull()
    expect(store.previewError).toEqual({ status: 403, code: 'security_protection_required' })
  })

})

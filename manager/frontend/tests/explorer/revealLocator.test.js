import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useExplorerStore } from '../../src/stores/explorer'

const mocks = vi.hoisted(() => ({
  getTree: vi.fn(),
  getNodeChildren: vi.fn(),
  getTreeAncestors: vi.fn(),
  refreshNode: vi.fn(),
  searchNodes: vi.fn()
}))

vi.mock('@/api/client', () => ({
  default: {}
}))

vi.mock('@/api/dataExplorer', () => ({
  dataExplorerAPI: {
    getTree: mocks.getTree,
    getNodeChildren: mocks.getNodeChildren,
    getTreeAncestors: mocks.getTreeAncestors,
    refreshNode: mocks.refreshNode,
    searchNodes: mocks.searchNodes
  }
}))

describe('explorer revealLocator', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('preserves leaf expansion facts when normalizing PostgreSQL visible item counts', () => {
    const store = useExplorerStore()
    const table = { type: 'table', hasChildren: false, children: [], metadata: { item_count: 1, has_children: false } }
    const schema = { type: 'schema', hasChildren: true, children: [table], metadata: { item_count: 1 } }
    store.normalizeResourceSubtree(schema)
    expect(schema.hasChildren).toBe(true)
    expect(table.hasChildren).toBe(false)
  })

  it('keeps a newer node reload when an older child response arrives last', async () => {
    const store = useExplorerStore()
    const root = 'addp://engine/25/path/?type=server&node_id=250'
    const schema = 'addp://engine/25/path/business?type=schema&node_id=251'
    const node = (locator, label, children = []) => ({ id: locator, locator, label, type: 'schema', hasChildren: true, children })
    store.engineTrees[25] = node(root, 'root', [node(schema, 'business')])
    let resolveOld
    mocks.getNodeChildren.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const first = store.loadNodeChildren(schema)
    await vi.waitFor(() => expect(resolveOld).toBeTypeOf('function'))
    mocks.getTreeAncestors.mockResolvedValue({ ancestors: [node(root, 'root'), node(schema, 'business')], target_locator: schema })
    const fresh = node('addp://engine/25/path/business/new?type=table&item_id=253', 'new')
    mocks.getNodeChildren.mockResolvedValueOnce(node(schema, 'business', [fresh]))
    await store.loadNodeChildren(schema, true)
    resolveOld(node(schema, 'business', [node('addp://engine/25/path/business/old?type=table&item_id=252', 'old')]))
    await first
    expect(store.engineTrees[25].children[0].children.map(child => child.label)).toEqual(['new'])
    expect(store.nodeChildrenCache[schema].children.map(child => child.label)).toEqual(['new'])
  })

  it('shares child loads across Pinia action proxies and applies cached children to the current tree', async () => {
    const store = useExplorerStore()
    const locator = 'addp://engine/25/path/?type=server&node_id=250'
    store.engineTrees[25] = { id: locator, locator, type: 'server', children: [] }
    let resolveChildren
    const pending = new Promise(resolve => { resolveChildren = resolve })
    mocks.getNodeChildren.mockReturnValue(pending)
    const first = store.loadNodeChildren.call(new Proxy(store, {}), locator)
    const second = store.loadNodeChildren.call(new Proxy(store, {}), locator)
    await vi.waitFor(() => expect(resolveChildren).toBeTypeOf('function'))
    const child = { id: 'child', locator: 'child', type: 'table', label: 'child', children: [] }
    resolveChildren({ locator, children: [child] })
    await Promise.all([first, second])
    expect(mocks.getNodeChildren).toHaveBeenCalledTimes(1)
    store.engineTrees[25] = { id: locator, locator, type: 'server', children: [] }
    await store.loadNodeChildren(locator)
    expect(mocks.getNodeChildren).toHaveBeenCalledTimes(1)
    expect(store.engineTrees[25].children.map(child => child.label)).toEqual(['child'])
  })

  it('does not let a delayed locator reveal replace a newer selected resource', async () => {
    const store = useExplorerStore()
    const root = 'addp://engine/25/path/?type=server&node_id=250'
    const target = 'addp://engine/25/path/business?type=schema&node_id=251'
    const later = 'addp://engine/29/path/?type=server&node_id=290'
    const node = locator => ({ id: locator, locator, label: locator, type: 'schema', hasChildren: true, children: [] })
    store.engineTrees[25] = node(root)
    let resolveAncestors
    mocks.getTreeAncestors.mockImplementationOnce(() => new Promise(resolve => { resolveAncestors = resolve }))
    mocks.getNodeChildren.mockResolvedValue({ children: [node(target)] })
    const pending = store.revealLocator(target)
    await vi.waitFor(() => expect(resolveAncestors).toBeTypeOf('function'))
    store.selectNodeContext(node(later), later)
    resolveAncestors({ ancestors: [node(root), node(target)], target_locator: target })
    await pending
    expect(store.selectedLocator).toBe(later)
    expect([...store.expandedLocators]).toEqual([])
  })

  it('discards a completed ancestor chain when the route leaves before engine initialization', async () => {
    const store = useExplorerStore()
    const locator = 'addp://engine/14/path/mantle.nc?type=file&item_id=31'
    const root = 'addp://engine/14/path/?type=server&node_id=1'
    const item = { locator, id: locator, type: 'file' }
    const engines = Promise.withResolvers()
    const controller = new AbortController()
    const { signal } = controller
    mocks.getTreeAncestors.mockResolvedValueOnce({
      target_locator: locator,
      ancestors: [{ locator: root, id: root, type: 'server', children: [item] }, item]
    })
    const result = store.revealLocator(locator, { enginesReady: engines.promise, signal })
    expect(mocks.getTreeAncestors).toHaveBeenCalledWith(14, locator, { includeChildren: true })
    await Promise.resolve()
    expect(store.engineTrees[14]).toBeUndefined()
    controller.abort()
    engines.resolve()
    expect(await result).toBeNull()
    expect(store.engineTrees[14]).toBeUndefined()
    expect(store.selectedLocator).toBeNull()
    expect([...store.expandedLocators]).toEqual([])
  })

  it('discards a failed locator reveal after the user has selected another resource', async () => {
    const store = useExplorerStore()
    const root = 'addp://engine/25/path/?type=server&node_id=250'
    const target = 'addp://engine/25/path/business?type=schema&node_id=251'
    store.engineTrees[25] = { id: root, locator: root, type: 'server', children: [] }
    let rejectAncestors
    mocks.getTreeAncestors.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectAncestors = reject }))
    const pending = store.revealLocator(target)
    await vi.waitFor(() => expect(rejectAncestors).toBeTypeOf('function'))
    store.selectNode('later-selection')
    rejectAncestors(new Error('stale failure'))
    await expect(pending).resolves.toBeNull()
    expect(store.selectedLocator).toBe('later-selection')
  })

  it.each(['ancestors', 'tree'])('keeps a newer selection when cold %s preparation completes late', async stage => {
    const store = useExplorerStore()
    const rootLocator = 'addp://engine/9/path/?type=root&node_id=2'
    const locator = 'addp://engine/9/path/images/private.tif?type=file&item_id=1'
    const root = { id: rootLocator, locator: rootLocator, type: 'root', children: [] }
    const target = { id: locator, locator, type: 'file', children: [] }
    const facts = { ancestors: [root, target], target_locator: locator }
    let release
    const delayed = new Promise(resolve => { release = resolve })
    mocks.getTreeAncestors.mockReturnValue(stage === 'ancestors' ? delayed : Promise.resolve(facts))
    mocks.getTree.mockReturnValue(stage === 'tree' ? delayed : Promise.resolve(root))
    const pending = store.revealLocator(locator)
    await vi.waitFor(() => expect(stage === 'tree' ? mocks.getTree : mocks.getTreeAncestors).toHaveBeenCalledTimes(1))

    store.selectNode('later-selection')
    release(stage === 'ancestors' ? facts : root)

    await expect(pending).resolves.toBeNull()
    expect(store.selectedLocator).toBe('later-selection')
    expect([...store.expandedLocators]).toEqual([])
    expect(mocks.getNodeChildren).not.toHaveBeenCalled()
    if (stage === 'ancestors') expect(mocks.getTree).not.toHaveBeenCalled()
  })

  it('never lets an older deeper root response replace a newer root snapshot', async () => {
    const store = useExplorerStore()
    let resolveOld
    mocks.getTree.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const first = store.loadTree(25, 2)
    const root = 'addp://engine/25/path/?type=server&node_id=250'
    mocks.getTree.mockResolvedValueOnce({ id: root, locator: root, type: 'server', label: 'new', children: [] })
    await store.loadTree(25, 1, true)
    resolveOld({ id: root, locator: root, type: 'server', label: 'old', children: [] })
    await first
    expect(store.engineTrees[25].label).toBe('new')
    expect(store.engineTreeDepths[25]).toBe(1)
  })

  it('collapses only the exact subtree, preserving similarly named siblings and other engines', () => {
    const store = useExplorerStore()
    const root = 'addp://engine/12/path/?type=service&node_id=1'
    const folder = 'addp://engine/12/path/data?type=prefix&node_id=2'
    const child = 'addp://engine/12/path/data/child?type=prefix&node_id=3'
    const sibling = 'addp://engine/12/path/database?type=prefix&node_id=4'
    const other = 'addp://engine/13/path/data?type=prefix&node_id=5'
    store.expandedLocators = new Set([root, folder, child, sibling, other])
    store.collapseNode(folder)
    expect([...store.expandedLocators]).toEqual([root, sibling, other])
    store.collapseNode(root)
    expect([...store.expandedLocators]).toEqual([other])
  })

  it('reloads authoritative ancestor statistics after upload without losing siblings or selection', async () => {
    const store = useExplorerStore()
    const root = 'addp://engine/12/path/?type=service&node_id=268'
    const bucket = 'addp://engine/12/path/addp?type=bucket&node_id=277'
    const doc = 'addp://engine/12/path/addp/doc?type=prefix&node_id=290'
    const sibling = 'addp://engine/12/path/addp/images?type=prefix&node_id=291'
    const file = 'addp://engine/12/path/addp/doc/new.md?type=object&item_id=500'
    const node = (locator, type, count, children = []) => ({
      id: locator, locator, type, loaded: true, hasChildren: true, children,
      metadata: { item_count: count, total_size_bytes: count * 10, scanned_at: '2026-09-15T10:39:00Z' }
    })
    store.engineTrees[12] = node(root, 'service', 20, [
      node(bucket, 'bucket', 15, [node(doc, 'prefix', 1), node(sibling, 'prefix', 14)])
    ])
    store.selectedLocator = doc
    store.expandedLocators = new Set([root, bucket, doc, sibling])
    for (const locator of [root, bucket, doc, sibling]) {
      store.nodeChildrenCache[locator] = { children: [], timestamp: Date.now() }
    }
    mocks.getTreeAncestors.mockResolvedValue({ ancestors: [
      node(root, 'service', 21), node(bucket, 'bucket', 16), node(doc, 'prefix', 2)
    ] })
    mocks.getNodeChildren.mockResolvedValue(node(doc, 'prefix', 2, [{ locator: file, type: 'object' }]))

    await store.loadNodeChildren(doc, true)

    expect(mocks.getTreeAncestors).toHaveBeenCalledWith(12, doc)
    expect(mocks.getTree).not.toHaveBeenCalled()
    expect(mocks.refreshNode).not.toHaveBeenCalled()
    expect(store.engineTrees[12].metadata.item_count).toBe(21)
    expect(store.engineTrees[12].children[0].metadata.item_count).toBe(16)
    expect(store.engineTrees[12].children[0].children[1].locator).toBe(sibling)
    expect(store.selectedNode.metadata).toEqual(node(doc, 'prefix', 2).metadata)
    expect(store.selectedNode.children.map(child => child.locator)).toEqual([file])
    expect([...store.expandedLocators]).toEqual([root, bucket, doc, sibling])
    expect(store.nodeChildrenCache[root]).toBeUndefined()
    expect(store.nodeChildrenCache[bucket]).toBeUndefined()
    expect(store.nodeChildrenCache[sibling]).toBeDefined()
    expect(store.nodeChildrenCache[doc].children[0].locator).toBe(file)
  })

  it('opens a deep NetCDF item with one visible snapshot and refreshes all path siblings on reopen', async () => {
    const store = useExplorerStore()
    const node = (path, id, children = []) => {
      const type = !path ? 'root' : path.endsWith('.nc') ? 'file' : 'directory'
      const locator = `addp://engine/14/path/${path}?type=${type}&${type === 'file' ? 'item' : 'node'}_id=${id}`
      return { id: locator, locator, type, label: path, children, hasChildren: type !== 'file' }
    }
    const root = node('', 1)
    const samples = node('format-samples', 2)
    const dir = node('format-samples/netcdf', 3)
    const file = node('format-samples/netcdf/S40RTS_dvs.nc', 4)
    const sibling = node('format-samples/netcdf/other.nc', 5)
    const other = node('other', 6)
    const snapshot = peers => ({
      target_locator: file.locator, ancestors: [
        { ...root, children: [samples, other] }, { ...samples, children: [dir] },
        { ...dir, children: peers }, file
      ]
    })
    mocks.getTreeAncestors.mockResolvedValueOnce(snapshot([file, sibling])).mockResolvedValueOnce(snapshot([file]))
    const stale = file.locator.replace('item_id=4', 'item_id=404')
    const opened = await store.revealLocator(stale)
    expect(mocks.getTreeAncestors).toHaveBeenCalledWith(14, stale, { includeChildren: true })
    expect(opened.locator).toBe(file.locator)
    expect(opened.path.slice(0, -1).every(parent => parent.loaded)).toBe(true)
    expect([...store.expandedLocators]).toEqual([root.locator, samples.locator, dir.locator])
    expect(store.engineTrees[14].children[1].loaded).toBeFalsy()
    expect(store.nodeChildrenCache[dir.locator].children.map(n => n.locator)).toEqual([file.locator, sibling.locator])
    await store.revealLocator(file.locator)
    expect(mocks.getTreeAncestors).toHaveBeenCalledTimes(2)
    expect(store.engineTrees[14].children[0].children[0].children.map(n => n.locator)).toEqual([file.locator])
    expect(store.nodeChildrenCache[dir.locator].children).toHaveLength(1)
    expect(mocks.getTree).not.toHaveBeenCalled()
    expect(mocks.getNodeChildren).not.toHaveBeenCalled()
  })

  it.each([true, false])('keeps the latest visible list across overlapping requests, reveal first=%s', async revealFirst => {
    const store = useExplorerStore()
    const root = { locator: 'addp://engine/14/path/?type=root&node_id=1', type: 'root', hasChildren: true }
    const file = { locator: 'addp://engine/14/path/test.nc?type=file&item_id=2', type: 'file' }
    const old = { ...file, label: 'old' }
    const fresh = { ...file, label: 'fresh' }
    store.engineTrees[14] = { ...root, children: [] }
    const snapshot = item => ({ target_locator: item.locator, ancestors: [{ ...root, children: [item] }, item] })
    let release
    const pending = new Promise(resolve => { release = resolve })
    mocks.getTreeAncestors.mockReturnValueOnce(revealFirst ? pending : Promise.resolve(snapshot(fresh)))
    mocks.getNodeChildren.mockReturnValueOnce(revealFirst ? Promise.resolve({ children: [fresh] }) : pending)
    const reveal = () => store.revealLocator(file.locator)
    const read = () => store.loadNodeChildren(root.locator)
    const first = revealFirst ? reveal() : read()
    await (revealFirst ? read() : reveal())
    release(revealFirst ? snapshot(old) : { children: [old] })
    await first
    expect(store.engineTrees[14].children[0].label).toBe('fresh')
    expect(store.nodeChildrenCache[root.locator].children[0].label).toBe('fresh')
  })

  it('rejects a partial expanded path before changing tree state', async () => {
    const store = useExplorerStore()
    const folder = { locator: 'addp://engine/14/path/data?type=directory&node_id=2', type: 'directory', children: [] }
    const root = { locator: 'addp://engine/14/path/?type=root&node_id=1', type: 'root', children: [folder] }
    const file = { locator: 'addp://engine/14/path/data/test.nc?type=file&item_id=3', type: 'file' }
    mocks.getTreeAncestors.mockResolvedValueOnce({ target_locator: file.locator, ancestors: [root, folder, file] })
    await expect(store.revealLocator(file.locator)).rejects.toThrow('incomplete resource tree path')
    expect(store.engineTrees[14]).toBeUndefined()
    expect(store.nodeChildrenCache).toEqual({})
    expect(store.selectedLocator).toBeNull()
  })

  it('loads sibling lists concurrently and keeps a completed child when the parent arrives last', async () => {
    const store = useExplorerStore()
    const root = 'addp://engine/14/path/?type=server&node_id=11'
    const folder = 'addp://engine/14/path/data?type=directory&node_id=12'
    const file = 'addp://engine/14/path/data/test.nc?type=file&item_id=13'
    const other = 'addp://engine/14/path/data/other.nc?type=file&item_id=14'
    const node = (locator, type) => ({ id: locator, locator, type, children: [], hasChildren: type !== 'file' })
    store.engineTrees[14] = node(root, 'server')
    mocks.getTreeAncestors.mockResolvedValue({
      ancestors: [node(root, 'server'), node(folder, 'directory'), node(file, 'file')], target_locator: file
    })
    let release
    const parent = new Promise(resolve => { release = resolve })
    mocks.getNodeChildren.mockImplementation(async (_, locator) => locator === root
      ? parent : { children: [node(other, 'file'), node(file, 'file')] })
    const pending = store.revealLocator(file)
    await vi.waitFor(() => expect(store.nodeChildrenCache[folder]?.children).toHaveLength(2))
    expect(store.selectedLocator).toBeFalsy()
    release({ children: [node(folder, 'directory')] })
    expect((await pending).locator).toBe(file)
    expect(store.engineTrees[14].children[0].children.map(n => n.locator)).toEqual([other, file])
  })

  it.each([true, false])('loads authoritative ancestors before preparing the tree, with engine listed=%s', async listed => {
    const rootLocator = 'addp://engine/2/path/?type=server&node_id=10'
    const schemaLocator = 'addp://engine/2/path/outdoor?type=schema&node_id=11'
    const targetLocator = 'addp://engine/2/path/outdoor/ods_outdoor_persons?type=table&item_id=52899'
    const siblingLocator = 'addp://engine/2/path/outdoor/ods_outdoor_events?type=table&item_id=52898'
    const root = {
      id: rootLocator,
      locator: rootLocator,
      label: 'Business PostgreSQL',
      type: 'server',
      hasChildren: true,
      children: [{
        id: schemaLocator,
        locator: schemaLocator,
        label: 'outdoor',
        type: 'schema',
        hasChildren: true,
        loaded: false,
        children: []
      }]
    }
    const chain = [
      { id: rootLocator, locator: rootLocator, label: 'Business PostgreSQL', type: 'server', hasChildren: true },
      { id: schemaLocator, locator: schemaLocator, label: 'outdoor', type: 'schema', hasChildren: true },
      { id: targetLocator, locator: targetLocator, label: 'ods_outdoor_persons', type: 'table', hasChildren: false }
    ]
    const schemaChildren = [
      { id: siblingLocator, locator: siblingLocator, label: 'ods_outdoor_events', type: 'table', hasChildren: false },
      { id: targetLocator, locator: targetLocator, label: 'ods_outdoor_persons', type: 'table', hasChildren: false }
    ]

    mocks.getTree.mockResolvedValue(root)
    mocks.getTreeAncestors.mockResolvedValue({
      target_locator: targetLocator,
      ancestors: chain
    })
    mocks.getNodeChildren.mockImplementation(async (_engineId, locator) => locator === rootLocator
      ? { ...root, children: [...root.children] }
      : { parent_locator: schemaLocator, children: schemaChildren })

    const store = useExplorerStore()
    store.engines = listed ? [{ id: 2, name: 'Business PostgreSQL', engine_type: 'postgresql', connection_status: 'online' }] : []

    const revealed = await store.revealLocator(targetLocator)

    expect(mocks.getTree).toHaveBeenCalledWith(2, 1)
    expect(mocks.getTreeAncestors.mock.invocationCallOrder[0]).toBeLessThan(mocks.getTree.mock.invocationCallOrder[0])
    expect(mocks.getNodeChildren).toHaveBeenCalledTimes(2)
    expect(mocks.getNodeChildren).toHaveBeenCalledWith(2, rootLocator)
    expect(mocks.getNodeChildren).toHaveBeenCalledWith(2, schemaLocator)
    expect(store.engineTrees[2].children[0].children.map(node => node.locator)).toEqual([
      siblingLocator,
      targetLocator
    ])
    expect(revealed.node.locator).toBe(targetLocator)
    expect(store.selectedLocator).toBe(targetLocator)
  })

  it.each([[], [{ id: 12, name: 'Other MinIO', engine_type: 'minio' }]])('preserves the target denial before tree preparation with engines=%j', async engines => {
    const store = useExplorerStore()
    store.engines = engines
    const locator = 'addp://engine/9/path/images/private.tif?type=file&item_id=1'
    const targetDenial = { response: { status: 404, data: { error: 'hidden target' } } }
    mocks.getTreeAncestors.mockRejectedValue(targetDenial)
    mocks.getTree.mockRejectedValue({ response: { status: 404, data: { error: 'hidden root' } } })

    await expect(store.revealLocator(locator)).rejects.toBe(targetDenial)

    expect(mocks.getTreeAncestors).toHaveBeenCalledWith(9, locator, { includeChildren: true })
    expect(mocks.getTree).not.toHaveBeenCalled()
    expect(mocks.getNodeChildren).not.toHaveBeenCalled()
    expect(store.selectedLocator).toBeNull()
    expect(store.engineTrees[9]).toBeUndefined()
  })

  it('restores one Redis keyspace dataset without registering content keys', async () => {
    const rootLocator = 'addp://engine/24/path/?type=server&node_id=10'
    const locator = 'addp://engine/24/path/keyspace?type=keyspace&item_id=900'
    const keys = [{ id: locator, locator, label: 'keyspace', type: 'keyspace', hasChildren: false, children: [] }]
    const root = { id: rootLocator, locator: rootLocator, label: 'Redis', type: 'server',
      hasChildren: true, children: [] }
    const target = keys.at(-1)
    mocks.getTree.mockResolvedValue(root)
    mocks.getTreeAncestors.mockResolvedValue({ target_locator: target.locator, ancestors: [root, target] })
    mocks.getNodeChildren.mockResolvedValue({ ...root, children: keys })
    const store = useExplorerStore()
    store.engines = [{ id: 24, name: 'Redis', engine_type: 'redis', connection_status: 'online' }]

    const revealed = await store.revealLocator(target.locator)

    expect(store.engineTrees[24].children.map(node => node.locator)).toEqual(keys.map(node => node.locator))
    expect(mocks.getNodeChildren).toHaveBeenCalledWith(24, rootLocator)
    expect([...store.expandedLocators]).toContain(rootLocator)
    expect(revealed.node.locator).toBe(target.locator)
    expect(store.selectedLocator).toBe(target.locator)
    expect(mocks.refreshNode).not.toHaveBeenCalled()
  })

  it('preserves loaded descendant siblings when filling the root child list', async () => {
    const store = useExplorerStore()
    const root = 'addp://engine/2/path/?type=server&node_id=10'
    const schema = 'addp://engine/2/path/public?type=schema&node_id=11'
    const other = 'addp://engine/2/path/other?type=schema&node_id=12'
    const item = name => ({ locator: `addp://engine/2/path/${name === 'other' ? 'other' : 'public'}/${name}?type=table&item_id=${{ target: 1, sibling: 2, other: 3 }[name]}`,
      type: 'table', label: name, hasChildren: false, children: [] })
    const target = item('target')
    const siblings = [target, item('sibling')]
    const node = (locator, type, children = []) => ({ id: locator, locator, type, hasChildren: true, children, loaded: true })
    store.engines = [{ id: 2, name: 'PostgreSQL', engine_type: 'postgresql', connection_status: 'online' }]
    store.engineTrees[2] = node(root, 'server', [node(schema, 'schema', siblings), node(other, 'schema', [item('other')])])
    store.nodeChildrenCache[schema] = { children: siblings, timestamp: Date.now() }
    mocks.getTreeAncestors.mockResolvedValue({ target_locator: target.locator,
      ancestors: [node(root, 'server'), node(schema, 'schema'), target] })
    mocks.getNodeChildren.mockResolvedValue({ ...node(root, 'server'),
      children: [{ ...node(schema, 'schema'), loaded: false }, { ...node(other, 'schema'), loaded: false }] })

    await store.revealLocator(target.locator)

    expect(store.engineTrees[2].children[0].children.map(child => child.locator)).toEqual(siblings.map(child => child.locator))
    expect(store.engineTrees[2].children[1].children).toHaveLength(1)
    expect(store.selectedNode.locator).toBe(target.locator)
    expect(mocks.getNodeChildren).toHaveBeenCalledTimes(1)
    expect(mocks.refreshNode).not.toHaveBeenCalled()
  })
})

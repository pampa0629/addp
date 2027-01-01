import { createHash } from 'node:crypto'
import { describe, expect, it, vi } from 'vitest'
import { approvalTargetFromSelection, approvalTargetsEqual, createApprovalCatalogAdapter, isApprovalSelection, createApprovalNodeCatalogAdapter, isApprovalNode, createMixedApprovalCatalogAdapter, approvalScopeContains, isGrantNodePath } from '../src/utils/engineApprovalCatalog'
const grantRoot = term => ({ version: 'catalog.path/v1', engine_id: 2, segments: [{ term, kind: term, name: '' }] })
const engine = { id: '2', name: 'NFS', engine_type: 'nfs', node_grant_root: grantRoot('root') }
const fingerprint = name => createHash('sha256').update(`2:${name}`).digest('hex')
const ancestors = [{ id: '1', name: 'NFS', node_type: 'root' }, { id: '2', name: 'exports', node_type: 'dir' }]
const item = { engine_id: 2, item_fingerprint: fingerprint('exports/test.gdb'), name: 'test.gdb', full_name: 'exports/test.gdb', item_type: 'file', ancestors: [...ancestors, { id: '3', name: 'test.gdb', node_type: 'dir' }] }
const path = { engine_id: 2, version: 'catalog.path/v1', segments: [{ term: 'root', kind: 'root', name: '' }, { term: 'directory', kind: 'directory', name: 'exports' }, { term: 'directory', kind: 'directory', name: 'test.gdb' }] }
const facts = { schema_version: 'meta.data_item_authorization_facts/v1', engine_id: 2, item_fingerprint: item.item_fingerprint, full_name: item.full_name, item_type: 'file', basis_state: 'complete', boundary_hash: 'a'.repeat(64), boundary: { layout: 'whole', scope: { format: 'filegdb', rule_version: 1, root: path } } }
const selection = node => ({ raw: { node } })
const page = data => ({ data, total: data.length, page: 1, page_size: 100, total_pages: data.length ? 1 : 0 })
function filteredPage(rows, query) {
  let filtered = rows
  if (query.parent) {
    const parent = JSON.parse(query.parent).segments.slice(1).map(part => part.name)
    filtered = rows.filter(row => {
      const chain = row.ancestors.slice(1).map(part => part.name)
      return parent.every((name, i) => chain[i] === name) && (chain.length === parent.length ||
        (chain.length === parent.length + 1 && chain.at(-1) === row.name && chain.join('/') === row.full_name))
    })
  }
  if (query.search) filtered = filtered.filter(row => row.full_name.toLowerCase().includes(query.search.toLowerCase()))
  return { data: filtered.slice((query.page - 1) * query.page_size, query.page * query.page_size), total: filtered.length, page: query.page, page_size: query.page_size, total_pages: Math.ceil(filtered.length / query.page_size) }
}
function fixture(rows = [item]) {
  const list = vi.fn(async () => page(rows)), read = vi.fn(async () => structuredClone(facts))
  return { list, read, adapter: createApprovalCatalogAdapter(engine, list, read) }
}
describe('Meta DataItem authorization picker', () => {
  it('renders whole FileGDB once and resolves its owner boundary, with no native directory or fragments', async () => {
    const { adapter, list, read } = fixture()
    const root = await adapter.getTreeRoot(), directory = root.children[0], leaf = directory.children[0]
    expect(directory.label).toBe('exports')
    expect(leaf.label).toBe('test.gdb')
    expect(leaf.hasChildren).toBe(false)
    expect(leaf.children).toEqual([])
    expect(leaf.locator).toBe('addp://engine/2/path/exports/test.gdb?type=file')
    expect(read).not.toHaveBeenCalled()
    expect(await approvalTargetFromSelection(selection(structuredClone(leaf)), '2', adapter)).toEqual({ ...path, engine_id: '2' })
    expect(read).toHaveBeenCalledWith('2', item.item_fingerprint)
    expect(list.mock.calls).toEqual([['2', { page: 1, page_size: 100 }]])
    expect(isApprovalSelection(root)).toBe(true)
  })
  it('declares a complete identity snapshot and still rejects incomplete authorization facts', async () => {
    const { adapter, read } = fixture()
    expect(adapter.completeTree).toBe(true)
    const root = await adapter.getTreeRoot(), leaf = root.children[0].children[0]
    expect(read).not.toHaveBeenCalled()
    read.mockResolvedValue({ ...facts, basis_state: 'needs_refresh', boundary: null, boundary_hash: null })
    await expect(adapter.resolveTarget(leaf)).rejects.toThrow('invalidDataItemBoundary')
  })
  it('rejects cross-engine, malformed ancestry and incomplete pages instead of exposing a partial tree', async () => {
    for (const rows of [[{ ...item, engine_id: 3 }], [{ ...item, ancestors: [...ancestors, ancestors[0]] }]]) {
      await expect(fixture(rows).adapter.getTreeRoot()).rejects.toThrow()
    }
    const { adapter, list } = fixture()
    list.mockResolvedValue({ ...page([{ ...item, ancestors: [{ id: '1', name: '', node_type: 'server' }, { id: '2', name: 'a.b/x', node_type: 'schema' }] }]), total: 101 })
    await expect(adapter.getTreeRoot()).rejects.toThrow('incompletePermissionTree')
    list.mockResolvedValue({ ...page(Array(100).fill(item)), total: 20001 })
    await expect(adapter.getTreeRoot()).rejects.toThrow('permissionTreeCapacity')
  })
  it('refreshes identities and keeps searches read-only without fetching authorization facts', async () => {
    const { adapter, read, list } = fixture()
    const found = await adapter.search('2', 'test.gdb')
    expect(found.map(node => node.label)).toEqual(['test.gdb'])
    expect(read).not.toHaveBeenCalled()
    await expect(adapter.search('3', 'test')).rejects.toThrow()
    await expect(adapter.search('2', 'test', { limit: 0 })).rejects.toThrow()
    adapter.invalidate(); list.mockResolvedValue(page([]))
    expect(await adapter.search('2', 'test')).toEqual([])
    await expect(adapter.resolveTarget(found[0])).rejects.toThrow()
  })
  it('never installs a stale identity snapshot after refresh', async () => {
    const { adapter, list } = fixture()
    let release
    list.mockImplementationOnce(() => new Promise(resolve => { release = resolve }))
    const old = adapter.getTreeRoot()
    const rejection = expect(old).rejects.toThrow('stalePermissionTree')
    adapter.invalidate()
    list.mockResolvedValue(page([]))
    expect((await adapter.getTreeRoot()).children).toEqual([])
    release(page([item])); await rejection
    expect(await adapter.search('2','test')).toEqual([])
    expect(list).toHaveBeenCalledTimes(2)
  })
  it('selects the exact Iceberg table with an escaped nested namespace and current UUID', async () => {
    const tableUUID = 'd1347968-9698-4dad-bfa2-da902f9be027'
    const parts = [['server',''], ['namespace','a.b'], ['namespace','team/data'], ['table','表']]
    const native = { ...path, segments: parts.map(([term,name]) => ({ term, kind:term, name })) }
    const fullName = 'a.b/team%2Fdata/%E8%A1%A8'
    const row = { ...item, name:'表', full_name:fullName, item_fingerprint:fingerprint(fullName), item_type:'table',
      ancestors:parts.slice(0,-1).map(([node_type,name],i)=>({id:String(i+1),name:name || 'Polaris',node_type})) }
    const {adapter,read} = fixture([row])
    const fact = { ...facts, item_fingerprint:row.item_fingerprint, item_type:'table', full_name:fullName, table_uuid:tableUUID, boundary:{layout:'single',native_target:native} }
    read.mockResolvedValue(fact)
    const [leaf] = await adapter.search('2','表')
    expect(await adapter.resolveTarget(leaf)).toEqual({...native,engine_id:'2'})
    read.mockResolvedValue({...fact,table_uuid:undefined})
    await expect(adapter.resolveTarget(leaf)).rejects.toThrow()
  })
  it('preserves schema and table names with separators, using Meta facts for the typed path', async () => {
    const tablePath = { ...path, segments: [{ term: 'server', kind: 'server', name: '' }, { term: 'schema', kind: 'namespace', name: 'a.b' }, { term: 'table', kind: 'table', name: 'x/y' }] }
    const row = { ...item, item_type: 'table', name: 'x/y', full_name: 'a.b.x/y', item_fingerprint: fingerprint('a.b.x/y'), ancestors: [{ id: '1', name: 'PG', node_type: 'database' }, { id: '2', name: 'a.b', node_type: 'schema' }] }
    const { adapter, read } = fixture([row])
    read.mockResolvedValue({ ...facts, item_fingerprint: row.item_fingerprint, item_type: 'table', full_name: row.full_name, boundary: { layout: 'single', native_target: tablePath } })
    const leaf = (await adapter.getTreeRoot()).children[0].children[0]
    expect(leaf.locator).toBe('addp://engine/2/path/a.b/x%2Fy?type=table')
    expect(await adapter.resolveTarget(leaf)).toEqual({ ...tablePath, engine_id: '2' })
    expect(approvalTargetsEqual({ ...tablePath, engine_id: '2' }, tablePath)).toBe(true)
    expect(approvalTargetsEqual({ ...tablePath, engine_id: '3' }, tablePath)).toBe(false)
  })
})


describe('persistent PG node candidates', () => {
 it('browses node identities by pages without loading any DataItem', async () => {
  const pg = { id: '2', name: 'PG', engine_type: 'postgresql', node_grant_root: grantRoot('server') }, root = { version: 'catalog.path/v1', engine_id: 2, segments: [{term:'server',kind:'server',name:''}] }
  const fact = target => ({ tenant_id: 7, target, exists: true })
  const schemas = Array.from({length:205}, (_,i) => fact({...root,segments:[...root.segments,{term:'schema',kind:'namespace',name:`schema.${i}/ `}]}))
  const read = vi.fn(async (id,q) => {
   expect(id).toBe('2'); expect(q.target).toEqual(root)
   return {parent:fact(root),nodes:schemas.slice((q.page-1)*100,q.page*100),total:schemas.length,page:q.page,page_size:100}
  })
  const adapter = createApprovalNodeCatalogAdapter(pg,read), tree = await adapter.getTreeRoot()
  expect(adapter.completeTree).toBe(true)
  expect(isApprovalNode(tree)).toBe(true);expect(read).toHaveBeenCalledTimes(1)
  const children = await adapter.getNodeChildren(tree)
  expect(children).toHaveLength(205);expect(read).toHaveBeenCalledTimes(3)
  expect(children.every(isApprovalNode)).toBe(true)
  expect(await adapter.resolveTarget(children[0])).toEqual(schemas[0].target)
  expect(await adapter.getNodeChildren(children[0])).toEqual([])
  expect(read).toHaveBeenCalledTimes(3)
  expect((await adapter.search('2','schema.204'))).toHaveLength(1)
  expect(() => createApprovalNodeCatalogAdapter({ ...engine, engine_type: 'mysql', node_grant_root: undefined },read)).toThrow()
 })
 it('rejects changed page totals and duplicate or foreign node identities', async () => {
  const pg={id:'2',name:'PG',engine_type:'postgresql', node_grant_root: grantRoot('server')},root={version:'catalog.path/v1',engine_id:2,segments:[{term:'server',kind:'server',name:''}]}
  const child={tenant_id:7,target:{...root,segments:[...root.segments,{term:'schema',kind:'namespace',name:'public'}]},exists:true}
  for(const nodes of [[{...child,target:{...child.target,engine_id:3}}],[child,child]]){
   const adapter=createApprovalNodeCatalogAdapter(pg,async()=>({parent:{tenant_id:7,target:root,exists:true},nodes,total:nodes.length,page:1,page_size:100}))
   await expect(adapter.getNodeChildren(await adapter.getTreeRoot())).rejects.toThrow()
  }
 })
})

describe('persistent Git node candidates', () => {
  it('accepts Git namespace, repository, ref and directory identities while rejecting file leaves', () => {
    const root = grantRoot('service')
    const namespace = { ...root, segments: [...root.segments, { term: 'namespace', kind: 'namespace', name: 'pampa0629' }] }
    const repository = { ...namespace, segments: [...namespace.segments, { term: 'repository', kind: 'repository', name: 'gischain' }] }
    const ref = { ...repository, segments: [...repository.segments, { term: 'ref', kind: 'branch', name: 'feature/api' }] }
    const directory = { ...ref, segments: [...ref.segments, { term: 'directory', kind: 'directory', name: 'docs' }] }
    const file = { ...directory, segments: [...directory.segments, { term: 'file', kind: 'file', name: 'README.md' }] }
    expect(isGrantNodePath(root, '2')).toBe(true)
    expect(isGrantNodePath(namespace, '2')).toBe(true)
    expect(isGrantNodePath(repository, '2')).toBe(true)
    expect(isGrantNodePath(ref, '2')).toBe(true)
    expect(isGrantNodePath(directory, '2')).toBe(true)
    expect(isGrantNodePath(file, '2')).toBe(false)
  })
})

// The combined picker retains typed identity owners and never enumerates items
// just to select a scope. Pagination/capacity remain the existing item contract.
describe('mixed PG authorization tree', () => {
  const pg = { id: '2', name: 'PG', engine_type: 'postgresql', node_grant_root: grantRoot('server') }
  const rootPath = { version: 'catalog.path/v1', engine_id: 2, segments: [{ term: 'server', kind: 'server', name: '' }] }
  const schemaPath = name => ({ ...rootPath, segments: [...rootPath.segments, { term: 'schema', kind: 'namespace', name }] })
  const fact = target => ({ tenant_id: 7, target, exists: true })
  function mixedFixture() {
    const schema = 'a.b/x', table = 't/x'
    const row = { ...item, item_type: 'table', name: table, full_name: `${schema}.${table}`, item_fingerprint: fingerprint(`${schema}.${table}`), ancestors: [{ id: '1', name: '', node_type: 'server' }, { id: '2', name: schema, node_type: 'schema' }] }
    const target = { ...schemaPath(schema), segments: [...schemaPath(schema).segments, { term: 'table', kind: 'table', name: table }] }
    const list = vi.fn(async (_, query) => filteredPage([row], query))
    const read = vi.fn(async () => ({ ...facts, item_type: 'table', item_fingerprint: row.item_fingerprint, full_name: row.full_name, boundary: { layout: 'single', native_target: target } }))
    const nodes = vi.fn(async (_, query) => ({ parent: fact(query.target), nodes: query.target.segments.length === 1 ? [fact(schemaPath(schema)), fact(schemaPath('empty'))] : [], total: query.target.segments.length === 1 ? 2 : 0, page: 1, page_size: 100 }))
    return { list, read, nodes, target, adapter: createMixedApprovalCatalogAdapter(pg, list, read, nodes) }
  }
  it('selects true root and empty schema without loading items; expands a schema into exact items', async () => {
    const { adapter, list, read, target } = mixedFixture()
    expect(adapter.completeTree).toBe(true)
    const root = await adapter.getTreeRoot(), schemas = await adapter.getNodeChildren(root)
    expect(schemas.map(node => node.label)).toEqual(['a.b/x', 'empty'])
    expect(await adapter.resolveTarget(schemas[1])).toEqual(schemaPath('empty'))
    expect(list).not.toHaveBeenCalled(); expect(read).not.toHaveBeenCalled()
    const leaves = await adapter.getNodeChildren(schemas[0])
    expect(leaves.map(node => node.label)).toEqual(['t/x'])
    expect(isApprovalNode(leaves[0])).toBe(false)
    expect(await adapter.resolveTarget(leaves[0])).toEqual({ ...target, engine_id: '2' })
    expect(await adapter.getNodeChildren(schemas[1])).toEqual([])
    expect(list).toHaveBeenCalledTimes(2)
    expect(read).toHaveBeenCalledTimes(1)
  })
  it('searches both kinds while keeping whole non-PG containers as a single item', async () => {
    const { adapter, read } = mixedFixture()
    const results = await adapter.search('2', 'a.b/x')
    expect(results.filter(isApprovalNode)).toHaveLength(1)
    expect(results.filter(node => node.metadata.data_item)).toHaveLength(1)
    expect(read).not.toHaveBeenCalled()
    const nonPG = createMixedApprovalCatalogAdapter({ ...engine, engine_type: 'ftp', node_grant_root: undefined }, async () => page([item]), async () => facts, () => { throw new Error('node permission must not expand') })
    expect(nonPG.completeTree).toBe(true)
    expect((await nonPG.getTreeRoot()).children[0].children).toHaveLength(1)
  })
  it('fails an incomplete item snapshot without losing independently proven scopes', async () => {
    const { adapter, list, read } = mixedFixture()
    const schemas = await adapter.getNodeChildren(await adapter.getTreeRoot())
    list.mockResolvedValue({ ...page([{ ...item, ancestors: [{ id: '1', name: '', node_type: 'server' }, { id: '2', name: 'a.b/x', node_type: 'schema' }] }]), total: 101 })
    await expect(adapter.getNodeChildren(schemas[0])).rejects.toThrow('incompletePermissionTree')
    expect(await adapter.resolveTarget(schemas[1])).toEqual(schemaPath('empty'))
    expect(read).not.toHaveBeenCalled()
    adapter.invalidate()
    await expect(adapter.resolveTarget(schemas[1])).rejects.toThrow()
  })
  it('does not return a mixed snapshot completing after refresh', async () => {
    const { adapter, list } = mixedFixture()
    const schemas = await adapter.getNodeChildren(await adapter.getTreeRoot())
    let release
    list.mockImplementationOnce(() => new Promise(resolve => { release = resolve }))
    const result = adapter.getNodeChildren(schemas[0])
    const rejection = expect(result).rejects.toThrow('stalePermissionTree')
    await vi.waitFor(() => expect(release).toBeTypeOf('function'))
    adapter.invalidate(); release(page([])); await rejection
  })
  it('detects only actual typed scope overlap, respecting per-node recursion', () => {
    const schema = schemaPath('public'), leaf = { ...schema, segments: [...schema.segments, { term: 'table', kind: 'table', name: 'a' }] }
    expect(approvalScopeContains(rootPath, leaf, false)).toBe(false)
    expect(approvalScopeContains(rootPath, leaf, true)).toBe(true)
    expect(approvalScopeContains(rootPath, schema, false)).toBe(false)
    expect(approvalScopeContains(schema, leaf, false)).toBe(true)
    expect(approvalScopeContains(schema, { ...leaf, engine_id: 3 }, true)).toBe(false)
    expect(approvalScopeContains(schemaPath('pub'), leaf, true)).toBe(false)
  })
})


describe('Git node scopes keep DataItem enumeration below refs', () => {
  it('queries files only at ref or directory owners', async () => {
    const root = { version: 'catalog.path/v1', engine_id: 49, segments: [{ term: 'service', kind: 'service', name: '' }] }
    const namespace = { ...root, segments: [...root.segments, { term: 'namespace', kind: 'namespace', name: 'pampa0629' }] }
    const repository = { ...namespace, segments: [...namespace.segments, { term: 'repository', kind: 'repository', name: 'gischain' }] }
    const ref = { ...repository, segments: [...repository.segments, { term: 'ref', kind: 'branch', name: 'main' }] }
    const directory = { ...ref, segments: [...ref.segments, { term: 'directory', kind: 'directory', name: 'docs' }] }
    const fact = target => ({ tenant_id: 7, target, exists: true })
    const nodes = vi.fn(async (_, query) => {
      const target = query.target
      const children = target.segments.length === 1 ? [fact(namespace)]
        : target.segments.length === 2 ? [fact(repository)]
          : target.segments.length === 3 ? [fact(ref)]
            : target.segments.length === 4 ? [fact(directory)] : []
      return { parent: fact(target), nodes: children, total: children.length, page: 1, page_size: 100 }
    })
    const full_name = 'pampa0629/gischain/branch:main/README.md'
    const file = { ...ref, segments: [...ref.segments, { term: 'file', kind: 'file', name: 'README.md' }] }
    const row = { engine_id: 49, name: 'README.md', full_name, item_type: 'file',
      item_fingerprint: createHash('sha256').update('49:' + full_name).digest('hex'),
      ancestors: ref.segments.map((p, i) => ({ id: String(i + 1), node_type: p.term, name: i === 3 ? 'branch:main' : p.name })) }
    const list = vi.fn(async (_, query) => {
      const data = query.search === row.name || JSON.parse(query.parent).segments.length === 4 ? [row] : []
      return { data, total: data.length, page: query.page, page_size: query.page_size, total_pages: data.length }
    })
    const read = vi.fn(async () => ({ ...facts, ...row, boundary: { layout: 'single', native_target: file } }))
    const adapter = createMixedApprovalCatalogAdapter({ id: '49', name: 'Git', engine_type: 'git', node_grant_root: root }, list, read, nodes)
    const tree = await adapter.getTreeRoot()
    const namespaceNode = (await adapter.getNodeChildren(tree))[0]
    const repositoryNode = (await adapter.getNodeChildren(namespaceNode))[0]
    const refNode = (await adapter.getNodeChildren(repositoryNode))[0]
    const [directoryNode, leaf] = await adapter.getNodeChildren(refNode)
    expect(await adapter.resolveTarget(leaf)).toEqual({ ...file, engine_id: '49' })
    expect(await adapter.getNodeChildren(directoryNode)).toEqual([])
    expect(nodes).toHaveBeenCalledTimes(5)
    expect(list).toHaveBeenCalledTimes(2)
    expect(list.mock.calls.map(([, query]) => JSON.parse(query.parent))).toEqual([ref, directory])
    const [hit] = await adapter.search('49', row.name)
    expect(await adapter.resolveTarget(hit)).toEqual({ ...file, engine_id: '49' })
    expect(hit.locator).toBe(leaf.locator)
  })
})


describe('NFS ordinary nodes and exact whole items share one picker', () => {
  it('lazily proves ordinary directories and keeps a whole FileGDB as one leaf', async () => {
    const root = { ...path, segments: path.segments.slice(0, 1) }
    const exports = { ...path, segments: path.segments.slice(0, 2) }
    const empty = { ...exports, segments: [...exports.segments, { term: 'directory', kind: 'directory', name: ' empty ' }] }
    const fact = target => ({ tenant_id: 7, target, exists: true })
    const list = vi.fn(async (_, query) => filteredPage([item], query))
    const read = vi.fn(async () => structuredClone(facts))
    const nodes = vi.fn(async (_, query) => {
      const children = query.target.segments.length === 1 ? [fact(exports)] : query.target.segments.length === 2 ? [fact(empty)] : []
      return { parent: fact(query.target), nodes: children, total: children.length, page: 1, page_size: 100 }
    })
    const adapter = createMixedApprovalCatalogAdapter(engine, list, read, nodes)
    const tree = await adapter.getTreeRoot()
    expect(isApprovalNode(tree)).toBe(true)
    expect(list).not.toHaveBeenCalled()
    const [dir] = await adapter.getNodeChildren(tree)
    expect(isApprovalNode(dir)).toBe(true)
    const children = await adapter.getNodeChildren(dir)
    expect(children.map(child => child.label)).toEqual([' empty ', 'test.gdb'])
    expect(isApprovalNode(children[0])).toBe(true)
    expect(isApprovalNode(children[1])).toBe(false)
    expect(children[1].hasChildren).toBe(false)
    expect(await adapter.resolveTarget(children[1])).toEqual({ ...path, engine_id: '2' })
    expect(await adapter.resolveTarget(children[0])).toEqual(empty)
    expect(await adapter.getNodeChildren(children[0])).toEqual([])
    expect(list).toHaveBeenCalledTimes(3)
    expect(read).toHaveBeenCalledTimes(1)
    expect(approvalScopeContains(exports, path, false, false)).toBe(true)
    expect(approvalScopeContains(exports, empty, false, true)).toBe(false)
    adapter.invalidate()
    await expect(adapter.resolveTarget(children[0])).rejects.toThrow()
  })
})


describe('bounded authorization identity discovery', () => {
  it('never downloads the 5234-item inventory to expand a single NFS directory', async () => {
    const root = { ...path, segments: path.segments.slice(0, 1) }, directory = { ...path, segments: path.segments.slice(0, 2) }
    const fact = target => ({ tenant_id: 7, target, exists: true })
    const outside = Array.from({ length: 5233 }, (_, i) => ({ ...item, item_fingerprint: fingerprint(`elsewhere/${i}`), name: `${i}.csv`, full_name: `elsewhere/${i}.csv`, ancestors: [ancestors[0], { id: '99', name: 'elsewhere', node_type: 'dir' }] }))
    const list = vi.fn(async (_, query) => {
      if (!query.parent && !query.search) throw new Error('whole-engine inventory forbidden')
      return filteredPage([item, ...outside].sort((a,b) => a.item_fingerprint.localeCompare(b.item_fingerprint)), query)
    })
    const nodes = vi.fn(async (_, query) => ({ parent: fact(query.target), nodes: query.target.segments.length === 1 ? [fact(directory)] : [], total: query.target.segments.length === 1 ? 1 : 0, page: query.page, page_size: query.page_size }))
    const adapter = createMixedApprovalCatalogAdapter(engine, list, async () => facts, nodes)
    const tree = await adapter.getTreeRoot(), [dir] = await adapter.getNodeChildren(tree)
    expect(list.mock.calls.map(([,q]) => JSON.parse(q.parent))).toEqual([root])
    const children = await adapter.getNodeChildren(dir)
    expect(children.map(node => node.label)).toEqual(['test.gdb'])
    expect(list).toHaveBeenCalledTimes(2)
    expect(JSON.parse(list.mock.calls[1][1].parent)).toEqual(directory)
    await adapter.getNodeChildren(dir)
    expect(list).toHaveBeenCalledTimes(2)
    expect(await adapter.search('2', 'test.gdb')).toHaveLength(1)
    expect(list).toHaveBeenLastCalledWith('2', { search: 'test.gdb', page: 1, page_size: 20 })
  })
  it('returns only one server-filtered search page even when more than 20000 items match', async () => {
    const list = vi.fn(async (_, query) => ({ data: [], total: 0, page: query.page, page_size: query.page_size, total_pages: 0 }))
    const pg = { ...engine, engine_type: 'postgresql', node_grant_root: grantRoot('server') }, root = { version: 'catalog.path/v1', engine_id: 2, segments: [{ term: 'server', kind: 'server', name: '' }] }
    const nodes = async (_, query) => ({ parent: { tenant_id: 7, target: query.target, exists: true }, nodes: [], total: 0, page: query.page, page_size: query.page_size })
    const adapter = createMixedApprovalCatalogAdapter(pg, list, () => { throw new Error('facts not requested') }, nodes)
    const rows = Array.from({length:20},(_,i)=>({ ...item, item_fingerprint: i.toString(16).padStart(64,'0'), name:`table${i}`,full_name:`s.table${i}`,item_type:'table',ancestors:[{id:'1',name:'',node_type:'server'},{id:'2',name:'s',node_type:'schema'}] }))
    list.mockResolvedValue({data:rows,total:30000,page:1,page_size:20,total_pages:1500})
    expect(await adapter.search('2','table')).toHaveLength(20)
    expect(list).toHaveBeenCalledExactlyOnceWith('2',{search:'table',page:1,page_size:20})
  })
})


describe('MinIO continuous bucket/prefix selection',()=>{
 it('loads scopes without an item inventory and treats whole containers as one item',async()=>{
  const root={version:'catalog.path/v1',engine_id:2,segments:[{term:'service',kind:'service',name:''}]}
  const bucket={...root,segments:[...root.segments,{term:'bucket',kind:'bucket',name:'bucket'}]}
  const prefix={...root,segments:[...bucket.segments,{term:'prefix',kind:'prefix',name:' exact.prefix '}]}
  const fact=target=>({tenant_id:7,target,exists:true})
  const nodes=vi.fn(async(_,q)=>{const child=q.target.segments.length===1?[fact(bucket)]:q.target.segments.length===2?[fact(prefix)]:[];return {parent:fact(q.target),nodes:child,total:child.length,page:q.page,page_size:q.page_size}})
  const row={...item,name:'whole.parquet',full_name:'bucket/ exact.prefix /whole.parquet',item_type:'object',ancestors:[{id:'1',name:'',node_type:'service'},{id:'2',name:'bucket',node_type:'bucket'},{id:'3',name:' exact.prefix ',node_type:'prefix'},{id:'4',name:'whole.parquet',node_type:'prefix'}]}
  const list=vi.fn(async(_,q)=>filteredPage([row],q)),read=vi.fn()
  const adapter=createMixedApprovalCatalogAdapter({...engine,engine_type:'minio', node_grant_root: grantRoot('service')},list,read,nodes)
  const tree=await adapter.getTreeRoot(),[b]=await adapter.getNodeChildren(tree)
  expect(list.mock.calls).toHaveLength(1)
  expect(await adapter.resolveTarget(b)).toEqual(bucket)
  expect(list).toHaveBeenCalledTimes(1)
  const [p]=await adapter.getNodeChildren(b)
  expect(await adapter.resolveTarget(p)).toEqual(prefix)
  const leaves=await adapter.getNodeChildren(p)
  expect(leaves.map(n=>n.label)).toEqual(['whole.parquet'])
  expect(leaves[0].hasChildren).toBe(false)
  expect(read).not.toHaveBeenCalled()
  expect(approvalScopeContains(bucket,prefix,true,true)).toBe(true)
  expect(approvalScopeContains(bucket,prefix,false,true)).toBe(false)
 })
})

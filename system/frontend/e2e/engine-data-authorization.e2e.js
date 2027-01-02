import { browserTestOrigin } from '../../../common-frontend/basic/src/utils/browserTestIsolation.mjs'
import { createHash } from 'node:crypto'
import { expect, test } from '@playwright/test'

const permissions = ['system.engine.read', 'system.engine_catalog.read', 'system.engine_access_grant.create', 'system.engine_access_grant.read']
const rootPath = { engine_id: 2, version: 'catalog.path/v1', segments: [{ term: 'server', kind: 'server', name: '' }] }
const schemaPath = { ...rootPath, segments: [...rootPath.segments, { term: 'schema', kind: 'namespace', name: 'outdoor' }] }
const tablePath = { ...rootPath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name: 'activities' }] }
const databasePath = { ...rootPath, segments: [...rootPath.segments, { term: 'database', kind: 'namespace', name: 'Outdoor' }] }
const collectionPath = { ...rootPath, segments: [...databasePath.segments, { term: 'collection', kind: 'collection', name: 'Persons' }] }
const ftpRootPath = { engine_id: 2, version: 'catalog.path/v1', segments: [{ term: 'root', kind: 'root', name: '' }] }
const ftpDirectoryPath = { ...ftpRootPath, segments: [...ftpRootPath.segments, { term: 'directory', kind: 'directory', name: 'Models' }] }
const ftpFilePath = name => ({ ...ftpRootPath, segments: [...ftpDirectoryPath.segments, { term: 'file', kind: 'file', name }] })
const gdbPath = name => ({ ...ftpRootPath, segments: [...ftpDirectoryPath.segments, { term: 'directory', kind: 'directory', name }] })
const minioRootPath = { engine_id: 2, version: 'catalog.path/v1', segments: [{ term: 'service', kind: 'service', name: '' }] }
const minioBucketPath = { ...minioRootPath, segments: [...minioRootPath.segments, { term: 'bucket', kind: 'bucket', name: 'Models' }] }
const minioObjectPath = name => ({ ...minioRootPath, segments: [...minioBucketPath.segments, { term: 'object', kind: 'object', name }] })
function filterGrants(items, query) {
  const search = query.get('table_search')?.toLowerCase(), kind = query.get('recipient_type'), recipient = query.get('recipient_id')
  const exact = query.get('catalog_path') && JSON.parse(query.get('catalog_path')), state = query.get('state')
  return items.filter(item => (!exact || JSON.stringify(item.catalog_path) === JSON.stringify(exact)) && (!search || item.catalog_path.segments.map(segment => segment.name).join(' / ').toLowerCase().includes(search)) &&
    (!kind || item.recipient_type === kind) && (!recipient || String(item.recipient_id) === recipient) &&
    (!state || state === (item.revocation ? 'revoked' : item.expires_at && new Date(item.expires_at) <= new Date() ? 'expired' : 'active')))
}

test('all records state filter applies before pagination and survives current view round trips', async ({ page }) => {
  const active = Array.from({ length: 23 }, (_, i) => ({ ...historicalGrant(), request_id: `active-${i}` }))
  const expired = { ...historicalGrant(), request_id: 'expired', expires_at: '2020-01-01T00:00:00Z' }
  const revoked = { ...expired, request_id: 'revoked-and-expired', revocation: { revoked_at: '2020-01-01T00:00:00Z' } }
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, history: [...active, expired, revoked] })
  await page.goto('/engines/2?tab=data-authorization')
  const tabs = page.getByTestId('authorization-workspace-tabs'), list = page.getByTestId('source-grant-list')
  await tabs.getByText('全部授权记录', { exact: true }).click()
  await selectAccountFilter(page)
  await page.getByTestId('source-grant-table-filter').fill('activities')
  const status = page.getByTestId('source-grant-state-filter')
  await expect(status).toContainText('全部状态')
  for (const [label, state, count] of [['有效', 'active', 23], ['已撤销', 'revoked', 1], ['已到期', 'expired', 1]]) {
    await status.click(); await page.getByRole('option', { name: label, exact: true }).click()
    await expect(page.getByTestId('engine-source-grants').locator('.el-pagination')).toContainText(`共 ${count} 条`)
    const query = new URL(reads.filter(url => url.includes('/access_grants/history')).at(-1)).searchParams
    expect(Object.fromEntries(query)).toMatchObject({ state, recipient_type: 'user', recipient_id: '33', table_search: 'activities', page: '1' })
    if (state === 'active') {
      await list.locator('..').locator('.el-pager').getByText('2', { exact: true }).click()
      await expect(list).toContainText('active-20')
    } else await expect(list).not.toContainText('active-')
  }
  await expect(list).not.toContainText('revoked-and-expired')
  await tabs.getByText('当前授权', { exact: true }).click()
  await expect(status).toHaveCount(0)
  await expect(list.getByTestId('account-grant-expand')).toHaveCount(1)
  expect(new URL(reads.filter(url => /\/access_grants\?/.test(url)).at(-1)).searchParams.has('state')).toBe(false)
  await tabs.getByText('全部授权记录', { exact: true }).click()
  await expect(status).toContainText('已到期')
  await expect(list).toContainText('expired')
  await status.click(); await page.getByRole('option', { name: '全部状态', exact: true }).click()
  await expect(page.getByTestId('engine-source-grants').locator('.el-pagination')).toContainText('共 25 条')
  expect(writes).toEqual([])
})
async function fixture(page, { allowed = permissions, conflict = false, denied = false, identityRows = null, grantFailure = false, grantDuplicate = false, secondTable = false, history = [], memberStatus = 'active', identityFailure = false, language = 'zh-cn', inspectionReason = 'grant', inspectionDenied = false, organizationMember = false, factsState = 'complete', ftp = '', sourceType = 'ftp', factsTarget = null, metadataOnly = false, wholeMetadata = false,
  collection = false, factsHash = 'b'.repeat(64), grantBasisConflict = false } = {}) {
  const namespaceTerm = (collection || ['mysql','tidb','oceanbase','mongodb'].includes(sourceType)) ? 'database' : 'schema'
  const schemaPath = { ...rootPath, segments: [...rootPath.segments, { term: namespaceTerm, kind: 'namespace', name: collection ? 'Outdoor' : 'outdoor' }] }
  const tablePath = { ...rootPath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name: 'activities' }] }
  const objectSource = ['minio','rustfs'].includes(sourceType)
  const modelRoot = objectSource ? minioRootPath : ftpRootPath
  const modelBranch = objectSource ? minioBucketPath : ftpDirectoryPath
  const modelPath = wholeMetadata ? objectSource ? name => ({...minioObjectPath(name),segments:[...minioBucketPath.segments,{term:'prefix',kind:'prefix',name}]}) : gdbPath : ftp === 'gdb' ? gdbPath : objectSource ? minioObjectPath : ftpFilePath
  const modelKind = objectSource ? 'object' : 'file'
  const writes = [], reads = []
  const fingerprintOf = target => createHash('sha256').update(`2:${target.segments.filter(s => s.name).map(s => s.name).join(ftp ? '/' : '.')}`).digest('hex')
  const rowFor = target => ({ engine_id: '2', item_fingerprint: fingerprintOf(target), full_name: target.segments.filter(s => s.name).map(s => s.name).join(ftp ? '/' : '.'), name: target.segments.at(-1).name, item_type: ftp ? modelKind : collection ? 'collection' : 'table' })
  const nativeItems = collection ? [collectionPath] : [tablePath, ...(secondTable ? [{ ...tablePath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name: 'persons' }] }] : [])]
  const items = ftp ? [modelPath(`model.${ftp}`)] : nativeItems
  let rows = (identityRows || items.map(rowFor)).map(row => ({ ...row, ancestors: row.ancestors || (ftp ? [{ id: '1', name: '', node_type: objectSource ? 'service' : 'root' }, { id: '2', name: 'Models', node_type: objectSource ? 'bucket' : 'dir' }, ...(ftp === 'gdb' || wholeMetadata ? [{ id: '3', name: `model.${ftp}`, node_type: objectSource ? 'prefix' : 'dir' }] : [])] : [{ id: '1', name: '', node_type: 'server' }, { id: '2', name: collection ? 'Outdoor' : 'outdoor', node_type: collection ? 'database' : namespaceTerm }]) })).sort((a, b) => a.item_fingerprint.localeCompare(b.item_fingerprint))
  let grants = [...history], failedGrant = false
  await page.addInitScript(language => localStorage.setItem('addp-lang', language), language)
  await page.route('**/module-health/**', route => route.fulfill({ json: { status: 'ready' } }))
  await page.route('**/api/v1/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    const headers = { 'access-control-allow-origin': request.headers().origin || browserTestOrigin('system'), 'access-control-allow-credentials': 'true',
      'access-control-allow-headers': 'authorization,content-type', 'access-control-allow-methods': 'GET,POST,PUT,OPTIONS' }
    const reply = (json, status = 200) => route.fulfill({ json, status, headers })
    if (request.method() === 'OPTIONS') return route.fulfill({ status: 204, headers })
    if (path.endsWith('/refresh')) return reply({ access_token: 'configuration-fixture', expires_in: 3600 })
    if (path.endsWith('/users/me')) return reply({ id: '1', display_name: 'Administrator' })
    if (path.endsWith('/auth/context')) return reply({ principal: { id: '1', principal_type: 'user' }, context: { type: 'tenant', tenant_id: '2', tenant_membership_id: '4' },
      authorization: { role_assignments: [{ scope: { type: 'tenant', tenant_id: '2' }, permissions: allowed }] } })
    if (path.endsWith('/tenant/memberships') || path.endsWith('/tenant/departments') || path.endsWith('/tenant/project_groups')) {
      reads.push(request.url())
      if (identityFailure) return reply({ error: 'Name lookup unavailable' }, 503)
      if (path.endsWith('/tenant/memberships')) return reply({ data: [{ id: '34', principal_id: '33', principal_type: 'user', display_name: 'Outdoor reader', username: 'outdoor', status: memberStatus, principal_status: memberStatus }], total_pages: 1 })
      const department = path.endsWith('/tenant/departments')
      return reply({ data: [{ id: '33', name: department ? 'Outdoor department' : 'Outdoor team', code: department ? 'outdoor_dept' : 'outdoor_stat', status: 'active' }], total_pages: 1 })
    }
    if (path.endsWith('/authorization-nodes/query')) {
      reads.push(request.url())
      const query=request.postDataJSON(), root={version:'catalog.path/v1',engine_id:2,segments:[{term:'server',kind:'server',name:''}]}
      if (['kafka', 'elasticsearch', 'git'].includes(sourceType) || sourceType === 'redis') return reply({parent:{tenant_id:2,target:query.target,exists:true},nodes:[],total:0,page:query.page,page_size:query.page_size})
      if (sourceType === 'iceberg_rest') {
        const depth = query.target.segments.length
        const child = rows[0].ancestors[depth]
        const nodes = child ? [{tenant_id:2,exists:true,target:{...root,segments:[...query.target.segments,{term:'namespace',kind:'namespace',name:child.name}]}}] : []
        return reply({parent:{tenant_id:2,target:query.target,exists:true},nodes,total:nodes.length,page:query.page,page_size:query.page_size})
      }
      const nodes=query.target.segments.length===1 ? ftp ? [{tenant_id:2,target:modelBranch,exists:true}] : [{tenant_id:2,target:schemaPath,exists:true},{tenant_id:2,target:{...schemaPath,segments:[...root.segments,{term:namespaceTerm,kind:'namespace',name:'public'}]},exists:true}] : []
      return reply({parent:{tenant_id:2,target:query.target,exists:true},nodes,total:nodes.length,page:query.page,page_size:query.page_size})
    }
    if (path.endsWith('/authorization-facts')) {
      reads.push(request.url())
      const fingerprint = path.split('/').at(-2)
      if (ftp) {
        const format = { nc: 'netcdf', gpkg: 'geopackage', grb2: 'grib', tif: 'tiff' }[ftp] || ftp
        const tiff = format === 'tiff'
        const tableFile = ['ftp', 'hdfs'].includes(sourceType) && ['csv', 'json', 'parquet'].includes(format)
        const model = ['glb', 'obj', 'gltf', '3ds', 'dae', 'ifc', 'stl', 'fbx', 'gim'].includes(format)
        const primary = modelPath(`model.${ftp}`), candidate = createHash('sha256').update(`2:Models/model.${ftp}`).digest('hex')
        if (fingerprint !== candidate) return reply({ error: 'Not a model DataItem', error_code: 'authorization_target_not_found' }, 404)
        return reply({ schema_version: 'meta.data_item_authorization_facts/v1', engine_id: 2, item_fingerprint: fingerprint, item_type: modelKind,
          full_name: `Models/model.${ftp}`, basis_state: factsState, boundary_hash: factsState === 'complete' ? 'c'.repeat(64) : null,
          ...(tableFile && factsState === 'complete' ? { single_file_read: {
            item_fingerprint: fingerprint, boundary_hash: 'd'.repeat(64), file_composition: {
              format, refs: [{ target: primary, role: 'main', required: true, primary: true }]
            }
          } } : {}),
          boundary: factsState === 'complete' ? metadataOnly ? { layout: wholeMetadata ? 'whole' : 'single', metadata_target: {target:primary,layout:wholeMetadata ? 'whole' : 'single',data_type:tableFile ? 'table' : model ? 'model_3d' : 'container',format,composition_digest:'a'.repeat(64)} } : sourceType === 'rustfs' && ftp === 'csv' ? {layout:'single',native_target:primary} : ftp === 'gdb' ? { layout: 'whole', scope: { format: 'filegdb', rule_version: 1, root: primary } } : { layout: tiff ? 'multi' : 'single', file_composition: { format, ...(tiff ? {source_layout:'multi'} : {}), refs: [
            ...(ftp === 'obj' ? [{ target: modelPath('model.mtl'), role: 'material_library', required: true, primary: false }] : []),
            ...(['3ds', 'dae', 'obj'].includes(ftp) ? [{ target: modelPath('TEST.PNG'), role: 'texture', required: true, primary: false }] : []),
            { target: primary, role: { html: 'main', jpeg: 'image', geojson: 'data', kml: 'container', kmz: 'container', netcdf: 'container', geopackage: 'container', grib: 'container', tiff: 'image' }[format] || 'model', required: true, primary: true },
            ...(tiff ? [{ target: modelPath('model.tif.msk'), role: 'mask', required: false, primary: false }] : [])
          ] } } : null })
      }
      const candidates = collection ? nativeItems : [tablePath, { ...tablePath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name: 'persons' }] }]
      const native = candidates.find(p => createHash('sha256').update(`2:${p.segments[1].name}.${p.segments[2].name}`).digest('hex') === fingerprint)
      if (!native || factsState === 'missing') return reply({ error: 'Missing DataItem', error_code: 'authorization_target_not_found' }, 404)
      if (factsState === 'failed') return reply({ error: 'Facts unavailable', error_code: 'authorization_facts_unavailable' }, 503)
      if (factsState === 'forbidden') return reply({ error: 'Forbidden', error_code: 'forbidden' }, 403)
      if (factsState === 'unknown404') return reply({ error: 'Endpoint not found' }, 404)
      return reply({schema_version:'meta.data_item_authorization_facts/v1',engine_id:2,item_fingerprint:fingerprint,item_type:collection ? 'collection' : 'table',
      full_name:`${native.segments[1].name}.${native.segments[2].name}`,basis_state:factsState,observed_at:new Date().toISOString(),
      boundary_hash:factsState === 'complete' ? factsHash : null,boundary:factsState === 'complete' ? collection && metadataOnly
        ? {layout:'single',metadata_target:{target:factsTarget || native,layout:'single',data_type:'collection',format:'mongodb',composition_digest:'a'.repeat(64)}}
        : {layout:'single',native_target:factsTarget || native} : null})
    }
    if (path.endsWith('/access_delegations')) {
      reads.push(path)
      return reply({ data: [], total: 0, page: 1, page_size: 10, total_pages: 1 })
    }
    if (path.endsWith('/access_grants/history')) {
      reads.push(request.url())
      const query = new URL(request.url()).searchParams, page = Number(query.get('page') || 1), size = Number(query.get('page_size') || 20)
      const filtered = filterGrants(grants, query)
      return reply({ data: filtered.slice((page - 1) * size, page * size), total: filtered.length, page, page_size: size, total_pages: Math.ceil(filtered.length / size) })
    }
    if (path.endsWith('/access_grants')) {
      reads.push(request.url())
      if (request.method() === 'GET') {
        const grouped = new Map()
        for (const grant of grants.filter(item => !item.revocation && (!item.expires_at || new Date(item.expires_at) > new Date()))) {
          const key = grant.approval_mode === 'table_creator' ? grant.request_id :
            JSON.stringify([grant.catalog_path, grant.recipient_type, grant.recipient_id, grant.action])
          const previous = grouped.get(key)
          grouped.set(key, { ...grant, grant_count: (previous?.grant_count || 0) + 1 })
        }
        const current = [...grouped.values()], query = new URL(request.url()).searchParams, page = Number(query.get('page') || 1), size = Number(query.get('page_size') || 20)
        let filtered
        if (query.get('recipient_type') === 'user' && query.get('recipient_id')) {
          if (inspectionDenied) return reply({ error: '本引擎管理资格不足', error_code: 'forbidden' }, 403)
          const account = query.get('recipient_id'), expanded = new Map()
          const candidates = current.filter(item => String(item.recipient_id) === account && (item.recipient_type === 'user' || organizationMember))
          for (const source of candidates) {
            const key = JSON.stringify([source.catalog_path, source.action]), target = expanded.get(key) || { ...source, recipient_type: 'user', recipient_id: account, grant_count: 0, inspection: { account_id: account, catalog_path: source.catalog_path, observed_at: '2026-10-09T08:00:00Z', rule_covered: inspectionReason === 'grant', reason: inspectionReason, sources: [] } }

            {
              if (['grant', 'target_unavailable'].includes(inspectionReason)) target.inspection.sources.push(source)
              target.grant_count += source.grant_count
            }
            expanded.set(key,target)
          }
          const searchQuery = new URLSearchParams(query); searchQuery.delete('recipient_type'); searchQuery.delete('recipient_id')
          filtered = filterGrants([...expanded.values()], searchQuery)
        } else filtered = filterGrants(current, query)
        return reply({ data: filtered.slice((page - 1) * size, page * size), total: filtered.length, page, page_size: size, total_pages: Math.ceil(filtered.length / size) })
      }
      const body = request.postDataJSON(); writes.push({ path, body })
      if (grantBasisConflict) return reply({ error: '数据项边界已变化，请重新核对' }, 409)
      if (grantDuplicate) return reply({ error: '该接收方已有此数据的有效读取授权，未重复发放', error_code: 'engine_access_grant_relation_exists' }, 409)
      if (conflict) return reply({ error: '本表已有批准安排，不能覆盖' }, 409)
      if (grantFailure && !failedGrant) { failedGrant = true; return reply({ error: '签发结果未知，请按原命令核对' }, 503) }
      const grant = { ...body, approval_mode: 'independent', engine_id: '2', granted_at: '2026-10-07T00:00:00Z', revocation: null }
      grants.push(grant)
      return reply(grant, 201)
    }
    if (path.includes('/access_grants/') && path.endsWith('/revoke')) {
      const body = request.postDataJSON(); writes.push({ path, body })
      const id = path.split('/').at(-2), anchor = grants.find(item => item.request_id === id)
      const same = item => item.approval_mode === 'table_creator' || anchor.approval_mode === 'table_creator'
        ? item.request_id === id : JSON.stringify([item.catalog_path, item.recipient_type, item.recipient_id, item.action]) === JSON.stringify([anchor.catalog_path, anchor.recipient_type, anchor.recipient_id, anchor.action])
      const ids = grants.filter(item => same(item) && !item.revocation).map(item => item.request_id)
      const revocation = { request_id: id, revoked_at: '2026-10-07T01:00:00Z', reason: body.reason, revoked_request_ids: ids }
      grants = grants.map(item => same(item) && !item.revocation ? { ...item, revocation: { ...revocation, request_id: item.request_id } } : item)
      return reply(revocation)
    }
    if (path.endsWith('/catalog/entries')) return reply({ data: [], total: 0 })
    if (path.endsWith('/data-items')) {
      reads.push(request.url())
      const query = new URL(request.url()).searchParams, page = Number(query.get('page')), size = Number(query.get('page_size'))
      const data = rows.filter(row => {
        const rawParent = query.get('parent'), search = query.get('search')
        if (search && !`${row.name} ${row.full_name}`.toLowerCase().includes(search.toLowerCase())) return false
        if (!rawParent) return true
        const parent = JSON.parse(rawParent).segments.slice(1).map(part => part.name), chain = row.ancestors.slice(1).map(part => part.name)
        return parent.every((name,i) => chain[i] === name) && (chain.length === parent.length || (chain.length === parent.length+1 && chain.at(-1) === row.name && chain.join('/') === row.full_name))
      }).map(({ engine_id, item_fingerprint, name, full_name, item_type, ancestors }) => ({ engine_id, item_fingerprint, name, full_name, item_type, ancestors }))
      return reply({ data: data.slice((page-1)*size,page*size), total:data.length,page,page_size:size,total_pages:Math.ceil(data.length/size) })
    }
    const engine = { id: '2', name: collection ? '授权验证 MongoDB' : '授权验证 PostgreSQL', engine_type: ftp ? sourceType : collection ? 'mongodb' : ['gaussdb','highgo','mysql','tidb','oceanbase','mongodb','redis'].includes(sourceType) ? sourceType : 'postgresql', node_grant_root: ftp ? modelRoot : rootPath, engine_origin: 'general', lifecycle_state: 'active', connection_status: 'online', is_builtin: false, capabilities: { schema_version: 'engine.capabilities/v1', storage: {} } }
    if (sourceType === 'redis') engine.capabilities.storage.catalog_model = {
      path_version: 'catalog.path/v1', root_term: 'server', levels: [{ term: 'keyspace', role: 'leaf', kinds: ['keyspace'] }]
    }
    if (['kafka', 'elasticsearch', 'git'].includes(sourceType)) Object.assign(engine, {engine_type:sourceType, node_grant_root:minioRootPath})
    if (sourceType === 'iceberg_rest') {
      Object.assign(engine, { engine_type: sourceType, name: 'Polaris' })
    }
    if (path.endsWith('/engine-types')) return reply([])
    if (path.endsWith('/engines/2')) return reply(engine)
    if (path.endsWith('/engines')) return reply([engine])
    throw new Error(`Unexpected configuration fixture request: ${request.method()} ${path}`)
  })
  return { writes, reads, setFactsState: value => { factsState = value } }
}

async function openNewAuthorization(page) {
 await page.getByTestId('authorization-new').click()
}
function resourceOption(tree, name) {
  return tree.getByRole('checkbox', { name, exact: true }).locator('..').or(
    tree.locator('.search-result').filter({ has: tree.page().getByText(name, { exact: true }) }))
}
async function expandSchema(tree, name = 'outdoor') {
  await tree.getByRole('treeitem', { name, exact: true }).locator(':scope > .el-tree-node__content .el-tree-node__expand-icon').click()
}
async function selectAccountFilter(page) {
  await page.getByTestId('source-grant-type-filter').click()
  await page.getByRole('option', { name: '账号', exact: true }).click()
  await page.getByTestId('source-grant-recipient-filter').locator('.el-select').click()
  await page.getByRole('option').filter({ hasText: 'Outdoor reader' }).click()
}
test('authorization actions share one row and resource tree precisely filters current and history', async ({ page }, testInfo) => {
  const similarPath = { ...tablePath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name: 'activities_copy' }] }
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant(), { ...historicalGrant(), request_id: 'similar', catalog_path: similarPath }] })
  await page.goto('/engines/2?tab=data-authorization')
  const toolbar = page.getByTestId('authorization-workspace-toolbar')
  await expect.poll(async () => {
    const positions = await Promise.all(['新增授权', '当前授权', '全部授权记录', '服务来源授权'].map(name => toolbar.locator('.el-radio-button__inner').filter({ hasText: name }).boundingBox()))
    return Math.max(...positions.map(box => box.y + box.height / 2)) - Math.min(...positions.map(box => box.y + box.height / 2))
  }).toBeLessThan(3)
  await selectAccountFilter(page)
  await page.locator('.resource-tree-select__toggle').click()
  const dialog = page.locator('.resource-tree-select__panel')
  const namespace = dialog.getByRole('treeitem', { name: 'outdoor', exact: true })
  await namespace.locator('.el-tree-node__expand-icon').first().click()
  await dialog.getByRole('treeitem', { name: 'activities', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByTestId('source-grant-exact-filter')).toBeVisible()
  await expect(page.getByTestId('source-grant-table-filter')).toHaveValue('outdoor / activities')
  await expect(page.getByTestId('source-grant-list').getByTestId('account-grant-expand')).toHaveCount(1)
  await expect(page.getByTestId('source-grant-table-filter')).toBeFocused()
  await page.screenshot({ path: testInfo.outputPath('authorization-integrated-filter.png'), fullPage: true })
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await expect(page.getByTestId('source-grant-list')).not.toContainText('similar')
  const query = new URL(reads.filter(url => url.includes('/access_grants/history')).at(-1)).searchParams
  expect(JSON.parse(query.get('catalog_path'))).toEqual(tablePath)
  expect(query.get('recipient_id')).toBe('33')
  expect(query.has('table_search')).toBe(false)
  await page.getByTestId('authorization-workspace-tabs').getByText('当前授权', { exact: true }).click()
  await expect(page.getByTestId('source-grant-exact-filter')).toBeVisible()
  await expect(page.getByTestId('source-grant-list').getByTestId('account-grant-expand')).toHaveCount(1)
  await expect(page.getByTestId('source-grant-table-filter')).toHaveValue('outdoor / activities')
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await page.getByTestId('source-grant-table-filter').fill('activities')
  await expect(page.getByTestId('source-grant-exact-filter')).toHaveCount(0)
  await expect(page.getByTestId('source-grant-list')).toContainText('similar')
  expect(new URL(reads.filter(url => url.includes('/access_grants/history')).at(-1)).searchParams.has('catalog_path')).toBe(false)
  await page.getByTestId('source-grant-table-filter').fill('')
  await expect.poll(() => new URL(reads.filter(url => url.includes('/access_grants/history')).at(-1)).searchParams.has('table_search')).toBe(false)
  expect(writes).toHaveLength(0)
})

test('integrated table filter closes its tree without closing the authorization workspace', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant()] })
  await page.goto('/engines/2?tab=data-authorization')
  const input = page.getByTestId('source-grant-table-filter')
  await input.click(); await input.fill('activ')
  await expect(page.locator('.resource-tree-select__panel')).toHaveCount(0)
  await expect(page.getByTestId('source-grant-list')).toContainText('activities')
  await input.press('ArrowDown')
  await expect(page.locator('.resource-tree-select__panel')).toBeVisible()
  await input.press('Escape')
  await expect(page.locator('.resource-tree-select__panel')).toBeHidden()
  await expect(page.getByTestId('authorization-workspace-tabs')).toBeVisible()
  await page.locator('.resource-tree-select__toggle').click()
  await expect(page.locator('.resource-tree-select__panel')).toBeVisible()
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await expect(page.locator('.resource-tree-select__panel')).toHaveCount(0)
  await expect(input).toHaveValue('activ')
  expect(writes).toEqual([])
})

test('Meta identity tree and text filtering do not require native catalog permission', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions.filter(key => key !== 'system.engine_catalog.read'), history: [historicalGrant()] })
  await page.goto('/engines/2?tab=data-authorization')
  await page.getByRole('button', { name: '资源树选择', exact: true }).click()
  await expect(page.locator('.resource-tree-select__panel')).toBeVisible()
  await expect.poll(() => reads.some(url => /\/data-items\?/.test(url))).toBe(true)
  await page.getByTestId('source-grant-table-filter').press('Escape')
  await page.getByTestId('source-grant-table-filter').fill('not-found')
  await expect.poll(() => reads.some(url => url.includes('table_search=not-found'))).toBe(true)
  expect(reads.some(url => url.endsWith('/catalog/children'))).toBe(false)
  expect(writes).toHaveLength(0)
})
test('current authorization automatically includes personal department and project sources for a selected account', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: [...grantPermissions, 'iam.department.read', 'iam.project_group.read'], organizationMember: true,
    history: ['user','department','project_group'].map(kind => historicalGrant(kind)) })
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  const list = page.getByTestId('source-grant-list')
  await expect(list.getByTestId('account-grant-status')).toContainText('源规则覆盖')
  await expect(list.locator('.el-table__body > tbody > tr.el-table__row')).toHaveCount(1)
  await expect(list.getByTestId('account-grant-expand')).toHaveText('查看来源（3）')
  await list.getByTestId('account-grant-expand').click()
  const sources = page.getByTestId('account-grant-sources')
  await expect(sources).toContainText('Outdoor reader')
  await expect(sources).toContainText('Outdoor department')
  await expect(sources).toContainText('Outdoor team')
  await page.screenshot({ path: '/tmp/addp-unified-current-account-sources.png', fullPage: true })
  await sources.getByRole('row').filter({ hasText: 'Outdoor department' }).getByTestId('source-grant-revoke').click()
  const organizationDialog = page.getByRole('dialog', { name: '撤销授权', exact: true })
  await expect(organizationDialog).toContainText('所有依赖此来源的成员')
  await organizationDialog.getByRole('button', { name: '取消', exact: true }).click()
  await sources.getByRole('row').filter({ hasText:'Outdoor reader' }).getByTestId('source-grant-revoke').click()
  const dialog = page.getByRole('dialog', { name:'撤销授权', exact:true })
  await dialog.getByTestId('source-grant-revoke-reason').fill('Remove personal source only')
  await dialog.getByTestId('source-grant-revoke-confirm').click()
  await expect(dialog).toBeHidden()
  await expect(list.getByTestId('account-grant-status')).toContainText('源规则覆盖')
  await list.locator('.el-table__expand-icon').click()
  await expect(page.getByTestId('account-grant-sources')).not.toContainText('Outdoor reader')
  await expect(page.getByTestId('account-grant-sources')).toContainText('Outdoor department')
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact:true }).click()
  await expect(list).toContainText('已撤销')
  await expect(list).not.toContainText('Outdoor department')
  expect(writes).toHaveLength(1)
})
test('authorization table keeps current account sources and history isolated across round trips', async ({ page }) => {
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => {
    if (message.text().includes('system.engine.dataAuthorization.modes.undefined')) errors.push(message.text())
  })
  const { writes } = await fixture(page, { allowed: grantPermissions, history: [
    historicalGrant(),
    { ...historicalGrant(), request_id: 'expired-history', expires_at: '2020-01-01T00:00:00Z' }
  ] })
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  const list = page.getByTestId('source-grant-list')
  const mode = page.getByTestId('authorization-workspace-tabs')
  for (let round = 0; round < 2; round++) {
    await expect(list.getByTestId('account-grant-expand')).toHaveText('查看来源（1）')
    await list.getByTestId('account-grant-expand').click()
    await expect(page.getByTestId('account-grant-sources')).toContainText('Outdoor reader')
    await mode.getByText('全部授权记录', { exact: true }).click()
    await expect(list).toContainText('expired-history')
    await expect(list).toContainText('已到期')
    await expect(list.getByTestId('account-grant-expand')).toHaveCount(0)
    await mode.getByText('当前授权', { exact: true }).click()
    await expect(list.getByTestId('account-grant-expand')).toHaveText('查看来源（1）')
    await expect(list).not.toContainText('expired-history')
  }
  expect(errors).toEqual([])
  expect(writes).toEqual([])
})
for (const reason of ['source_unavailable','target_unavailable']) {
  test(`current account authorization reports ${reason} without granting access`, async ({page}) => {
    const {writes} = await fixture(page,{allowed:grantPermissions,history:[historicalGrant()],inspectionReason:reason})
    await page.goto('/engines/2?tab=data-authorization')
    await selectAccountFilter(page)
    await expect(page.getByTestId('account-grant-status')).toContainText(reason==='source_unavailable'?'账号或租户成员关系当前无效':'引擎当前不可用')
    expect(writes).toEqual([])
  })
}
test('current account query denial stays in the authorization window', async ({page}) => {
  await fixture(page,{allowed:grantPermissions,history:[historicalGrant()],inspectionDenied:true})
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  await expect(page.getByTestId('engine-source-grants')).toContainText('本引擎管理资格不足')
  await expect(page).toHaveURL(/engines\/2\?tab=data-authorization$/)
})

test('explicit source prohibition is retired without hiding Grant withdrawal',async({page})=>{
 const {writes}=await fixture(page,{allowed:grantPermissions,history:[historicalGrant()]})
 await page.goto('/engines/2?tab=data-authorization');await selectAccountFilter(page)
 await expect(page.getByTestId('source-deny-create')).toHaveCount(0)
 await expect(page.getByTestId('source-deny-release')).toHaveCount(0)
 await page.getByTestId('account-grant-expand').click()
 await expect(page.getByTestId('source-grant-revoke')).toHaveCount(1)
 expect(writes).toEqual([])
})

test('revoke dialog opening animation preserves the reason input focus', async ({ page }) => {
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.clock.install()
  const { writes } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant()] })
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  await page.getByTestId('account-grant-expand').click()
  await page.addStyleTag({ content: '.dialog-fade-enter-active { animation: none !important; transition: opacity 10s linear !important; }' })
  await page.getByTestId('source-grant-revoke').click()
  const dialog = page.getByRole('dialog', { name: '撤销授权', exact: true })
  const reason = dialog.getByTestId('source-grant-revoke-reason')
  await reason.fill('Do not interrupt this input')
  await page.clock.runFor(11000)
  await expect(reason).toBeFocused()
  await expect(reason).toHaveValue('Do not interrupt this input')
  await dialog.getByRole('button', { name: '取消', exact: true }).click()
  expect(writes).toEqual([])
  expect(errors).toEqual([])
})

test('list authorization action opens a separate window with permission-specific sections and survives reload', async ({ page }) => {
  const { writes, reads } = await fixture(page, { allowed: [...permissions, 'system.engine_access_delegation.read'] })
  await page.goto('/engines')
  const row = page.getByRole('row').filter({ hasText: '授权验证 PostgreSQL' })
  await row.getByTestId('engine-authorization-open').click()
  await expect(page).toHaveURL(`${browserTestOrigin('system')}/engines/2?tab=data-authorization`)
  const dialog = page.getByRole('dialog', { name: '引擎授权 - 授权验证 PostgreSQL', exact: true })
  await expect(dialog).toBeVisible()
  await expect(dialog.getByRole('tab', { name: '数据授权', exact: true })).toBeVisible()
  await expect(dialog.getByRole('tab', { name: '委托授权', exact: true })).toBeVisible()
  await expect(dialog.getByRole('tab', { name: '基本信息', exact: true })).toHaveCount(0)
  await expect(page.getByTestId('engine-access-delegations')).toHaveCount(0)
  expect(reads.some(path => path.endsWith('/access_delegations'))).toBe(false)
  await dialog.getByRole('tab', { name: '委托授权', exact: true }).click()
  await expect(page).toHaveURL(`${browserTestOrigin('system')}/engines/2?tab=delegations`)
  await expect(page.getByTestId('engine-access-delegations')).toBeVisible()
  await expect(page.getByTestId('engine-data-authorization')).toHaveCount(0)
  await page.reload()
  await expect(page.getByRole('dialog', { name: '引擎授权 - 授权验证 PostgreSQL', exact: true })).toBeVisible()
  await expect(page.getByTestId('engine-access-delegations')).toBeVisible()
  await page.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(page).toHaveURL(`${browserTestOrigin('system')}/engines`)
  await row.getByRole('button', { name: '详情', exact: true }).click()
  await expect(page.getByRole('dialog', { name: '引擎详情 - 授权验证 PostgreSQL', exact: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: '基本信息', exact: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: '数据授权', exact: true })).toHaveCount(0)
  await expect(page.getByRole('tab', { name: '委托授权', exact: true })).toHaveCount(0)
  expect(writes).toEqual([])
})

test('only data authorization permission exposes the authorization action but not handlers', async ({ page }) => {
  const { writes, reads } = await fixture(page)
  await page.goto('/engines')
  await page.getByTestId('engine-authorization-open').click()
  await expect(page.getByTestId('engine-data-authorization')).toBeVisible()
  await expect(page.getByRole('tab', { name: '委托授权', exact: true })).toHaveCount(0)
  expect(reads.some(path => path.endsWith('/access_delegations'))).toBe(false)
  expect(writes).toEqual([])
})


const grantPermissions = [...permissions, 'system.engine_access_grant.create', 'system.engine_access_grant.read', 'system.engine_access_grant.revoke', 'iam.tenant_membership.read']

function historicalGrant(kind = 'user') {
  return { action: 'read', request_id: `history-${kind}`, engine_id: '2', catalog_path: tablePath, recipient_type: kind, recipient_id: '33',
    item_fingerprint: createHash('sha256').update('2:outdoor.activities').digest('hex'),
    approval_mode: 'independent', expiry_mode: 'until_revoked', granted_at: '2026-10-07T00:00:00Z', revocation: null }
}
test('table writes display distinctly without enabling issuance or changing data', async ({ page }) => {
  const history = ['create', 'insert', 'update', 'delete', 'overwrite', 'alter_schema', 'drop'].map(action => ({
    ...historicalGrant(), action, request_id: action,
    ...(action === 'create' ? { catalog_path: rootPath, node_recursive: true, item_fingerprint: '' } : {})
  }))
  const { writes } = await fixture(page, { allowed: grantPermissions, history })
  await page.goto('/engines/2?tab=data-authorization')
  const list = page.getByTestId('source-grant-list')
  for (const label of ['新建表', '插入记录', '更新记录', '删除记录', '覆盖内容', '修改表结构', '删除整张表']) {
    await expect(list).toContainText(label)
  }
  await selectData(page)
  await expect(page.getByTestId('source-grant-action')).toBeVisible()
  await expect(page.getByTestId('table-grant-actions')).toHaveCount(0)
  expect(writes).toEqual([])
})

test('grant history resolves inactive account names without opening a grant form', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant()], memberStatus: 'suspended' })
  await page.goto('/engines/2?tab=data-authorization')
  const history = page.getByTestId('engine-source-grants')
  await expect(history).toContainText('Outdoor reader')
  await expect(history).toContainText('outdoor')
  await expect(history).not.toContainText('账号 · 33')
  await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
  const requests = reads.filter(path => path.includes('/tenant/memberships'))
  expect(requests).toHaveLength(1)
  expect(new URL(requests[0]).searchParams.has('status')).toBe(false)
  await history.getByTestId('grant-recipient').hover()
  await expect(page.getByRole('tooltip')).toContainText('账号编号：33')
  expect(writes).toEqual([])
})
test('grant history keeps account department and project group identities distinct', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: [...grantPermissions, 'iam.department.read', 'iam.project_group.read'],
    history: ['user', 'user', 'department', 'project_group'].map(historicalGrant) })
  await page.goto('/engines/2?tab=data-authorization')
  const history = page.getByTestId('engine-source-grants')
  await expect(history).toContainText('Outdoor reader')
  await expect(history).toContainText('Outdoor department')
  await expect(history).toContainText('outdoor_dept')
  await expect(history).toContainText('Outdoor team')
  await expect(history).toContainText('outdoor_stat')
  for (const kind of ['memberships', 'departments', 'project_groups']) expect(reads.filter(path => path.includes(`/tenant/${kind}`))).toHaveLength(1)
  expect(writes).toEqual([])
})
test('grant history remains visible without permission to query recipient names', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions.filter(permission => permission !== 'iam.tenant_membership.read'), history: [historicalGrant()] })
  await page.goto('/engines/2?tab=data-authorization')
  const history = page.getByTestId('engine-source-grants')
  await expect(history).toContainText('无接收方名称查看权限')
  await expect(history).toContainText('账号编号：33')
  await expect(history).toContainText('已签发')
  expect(reads.some(path => path.includes('/tenant/memberships'))).toBe(false)
  expect(writes).toEqual([])
})
test('failed recipient name lookup does not erase grant history or imply deletion', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant()], identityFailure: true })
  await page.goto('/engines/2?tab=data-authorization')
  const history = page.getByTestId('engine-source-grants')
  await expect(history).toContainText('接收方名称查询失败，请刷新重试')
  await expect(history).toContainText('账号编号：33')
  await expect(history).toContainText('已签发')
  expect(writes).toEqual([])
})
async function selectData(page, schema = false, incomplete = false) {
  const panel = page.getByTestId('engine-data-authorization')
  await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  if (schema) {
    await expandSchema(tree)
    await expect(tree.getByRole('checkbox', { name: 'activities', exact: true })).toBeEnabled()
    // The child checkbox can be enabled while the expanding parent still clips it.
    await expect(tree.locator('.el-collapse-transition-enter-active')).toHaveCount(0)
    for (const name of ['activities', 'persons']) {
      await resourceOption(tree, name).click()
      await expect(tree.getByRole('checkbox', { name, exact: true })).toBeChecked()
    }
    await expect(tree.getByRole('checkbox', { name: 'outdoor', exact: true })).not.toBeChecked()
  } else {
    await tree.getByRole('textbox').fill('activities')
    await resourceOption(tree, 'activities').click()
  }
  if (!incomplete) await expect(page.getByTestId('approval-targets')).toBeVisible()
  return panel
}
test('new authorization filters Meta identities and selects only explicit checkboxes without writes', async ({ page }, testInfo) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, secondTable: true })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree'), input = tree.getByRole('textbox')
  await input.fill('arbitrary table')
  await expect(page.getByTestId('approval-targets')).toHaveCount(0)
  await input.fill(' outdoor.activities ')
  await resourceOption(tree, 'activities').click()
  await expect(page.getByTestId('approval-targets')).toContainText('outdoor / activities')
  await input.fill('persons')
  await resourceOption(tree, 'persons').click()
  await expect(page.getByTestId('approval-targets').getByTestId('approval-basis-status')).toHaveCount(2)
  await resourceOption(tree, 'persons').click()
  await expect(page.getByTestId('approval-targets').getByTestId('approval-basis-status')).toHaveCount(1)
  await expect(page.getByRole('tab', { name: '直接授权许可', exact: true })).toHaveCount(0)
  expect(reads.some(url => url.includes('direct-permission'))).toBe(false)
  expect(writes).toEqual([])
  await page.screenshot({ path: testInfo.outputPath('new-authorization-multi-tree.png'), fullPage: true })
})
test('mixed tree keeps node and item selection independent and warns about overlapping scopes', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, secondTable: true })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree'), targets = page.getByTestId('approval-targets')
  await expect(page.getByTestId('authorization-target-mode')).toHaveCount(0)
  const node = tree.getByRole('checkbox', { name: 'outdoor', exact: true })
  await expandSchema(tree)
  await expect(node).not.toBeChecked()
  await expect(targets).toHaveCount(0)
  await resourceOption(tree, 'activities').click()
  await expect(node).not.toBeChecked()
  await node.locator('..').click()
  await expect(targets.getByTestId('approval-basis-status')).toHaveCount(2)
  await expect(targets.getByTestId('authorization-scope-overlap')).toHaveCount(2)
  await expect(targets).not.toContainText('persons')
  await resourceOption(tree, 'activities').click()
  await expect(node).toBeChecked()
  await expect(targets.getByTestId('approval-basis-status')).toHaveCount(1)
  await node.locator('..').click()
  await expect(targets).toHaveCount(0)
  expect(writes).toEqual([])
})
test('mixed picker preserves an existing node when item boundary validation fails', async ({ page }) => {
  const { writes, setFactsState } = await fixture(page, { allowed: grantPermissions, secondTable: true })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await resourceOption(tree, 'outdoor').click()
  await expandSchema(tree)
  setFactsState('incomplete')
  await resourceOption(tree, 'persons').click()
  await expect(page.getByTestId('engine-data-authorization')).toContainText('本次未加入任何数据项')
  await expect(page.getByTestId('approval-targets').getByTestId('approval-basis-status')).toHaveCount(1)
  await expect(tree.getByRole('checkbox', { name: 'outdoor', exact: true })).toBeChecked()
  await expect(tree.getByRole('checkbox', { name: 'persons', exact: true })).not.toBeChecked()
  expect(writes).toEqual([])
})

test('leaving during shared picker boundary validation discards the late selection', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  let release, started
  const pending = new Promise(resolve => { release = resolve }), observed = new Promise(resolve => { started = resolve })
  await page.route('**/authorization-facts', async route => { started(); await pending; await route.fallback() })
  try {
    const tree = page.getByTestId('approval-resource-tree')
    await tree.getByRole('textbox').fill('activities')
    await resourceOption(tree, 'activities').click()
    await observed
    await expect(resourceOption(tree, 'activities')).toBeDisabled()
    await page.goto('/engines')
    release()
    await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
    await expect(page.getByTestId('approval-targets')).toHaveCount(0)
    expect(writes).toEqual([])
  } finally { release() }
})

test('shared picker exposes no selectable partial tree when the second identity page fails', async ({ page }) => {
  const identityRows = Array.from({ length: 101 }, (_, i) => ({ engine_id: '2', name: `t${i}`, full_name: `outdoor.t${i}`, item_type: 'table', item_fingerprint: createHash('sha256').update(`2:outdoor.t${i}`).digest('hex') }))
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, identityRows })
  await page.route('**/system/engines/2/data-items?**', route => {
    if (new URL(route.request().url()).searchParams.get('page') === '2') return route.fulfill({ status: 503, json: { error: 'Identity page unavailable' } })
    return route.fallback()
  })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const panel = page.getByTestId('engine-data-authorization'), tree = page.getByTestId('approval-resource-tree')
  await expandSchema(tree)
  await expect(panel).toContainText('Identity page unavailable')
  await expect(tree.getByRole('checkbox', { name: 't0', exact: true })).toHaveCount(0)
  await expect(tree.getByRole('checkbox', { name: 'outdoor', exact: true })).toBeEnabled()
  await expect(page.getByTestId('approval-targets')).toHaveCount(0)
  expect(reads.filter(path => path.includes('/authorization-facts'))).toEqual([])
  expect(writes).toEqual([])
})

test('a persistent node with over 200 items stays one target without item or facts requests', async ({ page }) => {
  const identityRows = Array.from({ length: 201 }, (_, i) => ({ engine_id: '2', name: `t${i}`, full_name: `outdoor.t${i}`, item_type: 'table', item_fingerprint: createHash('sha256').update(`2:outdoor.t${i}`).digest('hex') }))
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, identityRows })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  await resourceOption(page.getByTestId('approval-resource-tree'), 'outdoor').click()
  await expect(page.getByTestId('approval-targets').getByTestId('approval-basis-status')).toHaveCount(1)
  expect(reads.filter(url => /\/data-items(?:\?|$)|authorization-facts/.test(url))).toEqual([])
  expect(writes).toEqual([])
})
test('new authorization tree fits a narrow viewport', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.setViewportSize({ width: 760, height: 720 })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await expect(tree).toBeVisible()
  const box = await tree.boundingBox()
  expect(box.x).toBeGreaterThanOrEqual(0)
  expect(box.x + box.width).toBeLessThanOrEqual(760)
  expect(writes).toEqual([])
})
// An opening popper can move between pointer down and up. Select only the
// requested active option and verify the field before moving focus.
async function selectGrantOption(page, field, label, selected = label) {
  const input = field.getByRole('combobox')
  await input.press('ArrowDown')
  await expect(input).toHaveAttribute('aria-expanded', 'true')
  const list = page.locator('#' + await input.getAttribute('aria-controls'))
  const option = list.getByRole('option', { name: label, exact: true })
  await expect(option).toBeVisible()
  const id = await option.getAttribute('id')
  for (let remaining = await list.getByRole('option').count(); remaining > 0; remaining--) {
    await input.press('ArrowDown')
    if (await input.getAttribute('aria-activedescendant') === id) break
  }
  await expect(input).toHaveAttribute('aria-activedescendant', id)
  await input.press('Enter')
  await expect(input).toHaveAttribute('aria-expanded', 'false')
  await expect(field).toContainText(selected)
}
async function grantDraft(page, action = '读取数据（含元数据）') {
  const form = page.getByTestId('source-grant-form')
  await expect(form).toBeVisible()
  await selectGrantOption(page, form.getByTestId('source-grant-action'), action)
  await selectGrantOption(page, form.locator('.iam-member-select__member'), 'Outdoor reader 用户账号 outdoor', 'Outdoor reader (outdoor)')
  await selectGrantOption(page, form.getByTestId('source-grant-expiry'), '长期有效，直到撤销')
  await page.getByTestId('source-grant-reason').fill('Explicit read permission')
}
test('native dataset can issue one exact Grant for the complete DataItem', async ({ page }) => {
  const name = 'railway_network_demo', fullName = `outdoor.${name}`
  const target = { ...tablePath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name }] }
  const fingerprint = createHash('sha256').update(`2:${fullName}`).digest('hex')
  const { writes } = await fixture(page, { allowed: grantPermissions, identityRows: [
    { engine_id: '2', name, full_name: fullName, item_type: 'table', item_fingerprint: fingerprint }
  ] })
  await page.route('**/authorization-facts', async route => {
    expect(new URL(route.request().url()).pathname.split('/').at(-2)).toBe(fingerprint)
    await route.fulfill({ json: {
      schema_version: 'meta.data_item_authorization_facts/v1', engine_id: 2, item_type: 'table',
      full_name: fullName, item_fingerprint: fingerprint, basis_state: 'complete', boundary_hash: 'c'.repeat(64),
      boundary: { layout: 'whole', scope: { format: 'native_dataset', rule_version: 1, root: target } }
    } })
  })
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await expandSchema(tree)
  await resourceOption(tree, name).click()
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
  await grantDraft(page)
  await page.getByTestId('source-grant-confirm').click()
  const confirmation = page.locator('.el-message-box')
  await expect(confirmation).toContainText('当前和以后新增的专属组成成员')
  await confirmation.getByRole('button', { name: '确定', exact: true }).click()
  await expect(page.getByTestId('engine-source-grants')).toContainText('访问授权已签发')
  expect(writes).toHaveLength(1)
  expect(writes[0].body).toMatchObject({ catalog_path: target, item_fingerprint: fingerprint,
    expected_boundary_hash: 'c'.repeat(64), action: 'read' })
  expect(writes[0].body).not.toHaveProperty('node_recursive')
  expect(writes[0].body).not.toHaveProperty('scope')
})
async function icebergFixture(page) {
  const parts = [['server',''], ['namespace','a.b'], ['namespace','team/data'], ['table','表']]
  const target = {...rootPath, segments:parts.map(([term,name]) => ({term,kind:term,name}))}
  const fullName = 'a.b/team%2Fdata/%E8%A1%A8'
  const fingerprint = createHash('sha256').update('2:' + fullName).digest('hex')
  const identityRows = [{engine_id:'2',name:'表',full_name:fullName,item_type:'table',item_fingerprint:fingerprint,
    ancestors:parts.slice(0,-1).map(([node_type,name],i)=>({id:String(i+1),node_type,name}))}]
  const {writes} = await fixture(page,{sourceType:'iceberg_rest',allowed:grantPermissions,identityRows})
  return {writes,target,fingerprint,fullName}
}
test('Iceberg nested namespace signs its own direct scope without a table binding', async ({ page }) => {
  const {writes,target} = await icebergFixture(page)
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await expandSchema(tree,'a.b')
  await expect(tree.getByRole('treeitem', {name:'team/data',exact:true})).toBeVisible()
  await expect(tree.locator('.el-collapse-transition-enter-active')).toHaveCount(0)
  await resourceOption(tree,'team/data').click()
  await expect(page.getByTestId('authorization-node-recursive').locator('input')).not.toBeChecked()
  await grantDraft(page,'读取数据（含元数据）')
  await confirmGrant(page)
  expect(writes).toHaveLength(1)
  expect(writes[0].body).toMatchObject({catalog_path:{...target,segments:target.segments.slice(0,-1)},node_recursive:false,action:'read'})
  expect(writes[0].body).not.toHaveProperty('item_fingerprint')
})
test('Iceberg table grant binds the current UUID and preserves native namespace segments', async ({ page }) => {
  const {writes,target,fingerprint,fullName} = await icebergFixture(page)
  await page.route('**/authorization-facts', async route => {
    expect(new URL(route.request().url()).pathname.split('/').at(-2)).toBe(fingerprint)
    await route.fulfill({json:{schema_version:'meta.data_item_authorization_facts/v1',engine_id:2,item_type:'table',
      full_name:fullName,item_fingerprint:fingerprint,table_uuid:'dde411fb-82fa-468f-991c-c524eeeabf25',
      basis_state:'complete',boundary_hash:'b'.repeat(64),boundary:{layout:'single',native_target:target}}})
  })
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await expandSchema(tree,'a.b')
  // Mounted rows can still be clipped while the parent namespace expands.
  const expanding = tree.locator('.el-collapse-transition-enter-active')
  await expect(tree.getByRole('treeitem', { name: 'team/data', exact: true })).toBeVisible()
  await expect(expanding).toHaveCount(0)
  await expandSchema(tree,'team/data')
  const tableCheckbox = tree.getByRole('checkbox', { name: '表', exact: true })
  await expect(tableCheckbox).toBeEnabled()
  await expect(expanding).toHaveCount(0)
  await resourceOption(tree,'表').click()
  await expect(tableCheckbox).toBeChecked()
  await grantDraft(page,'读取数据（含元数据）')
  await confirmGrant(page)
  await expect(page.getByTestId('engine-source-grants')).toContainText('访问授权已签发')
  expect(writes).toHaveLength(1)
  expect(writes[0].body).toMatchObject({catalog_path:target,item_fingerprint:fingerprint,expected_boundary_hash:'b'.repeat(64),action:'read'})
  expect(writes[0].body).not.toHaveProperty('node_recursive')
})
const collectionFingerprint = createHash('sha256').update('2:Outdoor.Persons').digest('hex')
async function selectCollection(page) {
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  // A mounted child can still be clipped by either expanding ancestor.
  const expanding = tree.locator('.el-collapse-transition-enter-active')
  const database = tree.getByRole('checkbox', { name: 'Outdoor', exact: true })
  await expect(database).toBeEnabled()
  await expect(expanding).toHaveCount(0)
  await expandSchema(tree, 'Outdoor')
  await expect(tree.getByRole('checkbox', { name: 'Persons', exact: true })).toBeEnabled()
  await expect(expanding).toHaveCount(0)
  await resourceOption(tree, 'Persons').click()
  await expect(database).not.toBeChecked()
}
for (const [action, label] of [['read', '读取数据（含元数据）'], ['metadata_read', '仅查看元数据']]) {
  test(`MongoDB exact collection ${action} uses the actual grant form and one bound command`, async ({ page }, testInfo) => {
    const { reads, writes } = await fixture(page, { allowed: grantPermissions, collection: true })
    await selectCollection(page); await grantDraft(page, label)
    await expect(page.getByTestId('approval-targets')).toContainText('Outdoor / Persons')
    expect(writes).toEqual([])
    await confirmGrant(page)
    await expect(page.getByTestId('engine-source-grants')).toContainText('访问授权已签发')
    expect(writes).toHaveLength(1)
    expect(writes[0].body).toMatchObject({ catalog_path: collectionPath,
      item_fingerprint: collectionFingerprint, expected_boundary_hash: 'b'.repeat(64),
      recipient_type: 'user', recipient_id: '33', action, expiry_mode: 'until_revoked', expires_at: null })
    expect(writes[0].body).not.toHaveProperty('node_recursive')
    expect(writes[0].body).not.toHaveProperty('native_target')
    expect(reads.some(url => url.includes('/authorization-facts'))).toBe(true)
    await page.screenshot({ path: testInfo.outputPath(`mongodb-exact-${action}.png`), fullPage: true })
  })
}
for (const [name, options] of [
  ['wrong database', { factsTarget: { ...collectionPath, segments: collectionPath.segments.map((p, i) => i === 1 ? { ...p, name: 'Other' } : p) } }],
  ['wrong collection', { factsTarget: { ...collectionPath, segments: collectionPath.segments.map((p, i) => i === 2 ? { ...p, name: 'Other' } : p) } }],
  ['wrong kind', { factsTarget: { ...collectionPath, segments: collectionPath.segments.map((p, i) => i === 2 ? { ...p, kind: 'table' } : p) } }],
  ['wrong engine', { factsTarget: { ...collectionPath, engine_id: 3 } }],
  ['malformed hash', { factsHash: 'not-a-hash' }],
  ['missing binding', { factsState: 'incomplete' }]
]) test(`MongoDB exact collection rejects ${name} before Grant POST`, async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, collection: true, ...options })
  await selectCollection(page)
  await expect(page.getByTestId('engine-data-authorization').locator('.el-alert--error')).toBeVisible()
  expect(reads.filter(url => url.includes('/authorization-facts')).map(url => new URL(url).pathname))
    .toEqual([`/api/v1/system/engines/2/data-items/${collectionFingerprint}/authorization-facts`])
  await expect(page.getByTestId('approval-targets')).toHaveCount(0)
  await expect(page.getByTestId('source-grant-confirm')).toHaveCount(0)
  expect(writes).toEqual([])
})
test('MongoDB exact collection keeps metadata-only facts from content elevation', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, collection: true, metadataOnly: true })
  await selectCollection(page)
  await page.getByTestId('source-grant-action').click()
  await expect(page.getByRole('option', { name: '读取数据（含元数据）', exact: true })).toHaveAttribute('aria-disabled', 'true')
  expect(writes).toEqual([])
})
test('MongoDB exact collection refuses a server-side boundary conflict without automatic retry', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, collection: true, grantBasisConflict: true })
  await selectCollection(page); await grantDraft(page); await confirmGrant(page)
  await expect(page.getByTestId('source-grant-outcomes')).toContainText('数据项边界已变化，请重新核对')
  await expect(page.getByTestId('engine-source-grants')).not.toContainText('访问授权已签发')
  expect(writes).toHaveLength(1)
  expect(writes[0].body.expected_boundary_hash).toBe('b'.repeat(64))
})
test('MongoDB exact collection expired date cannot submit a Grant', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, collection: true })
  await selectCollection(page); await grantDraft(page)
  await page.getByTestId('source-grant-expiry').click()
  await page.getByRole('option', { name: '指定到期时间', exact: true }).click()
  const date = page.getByTestId('source-grant-form').locator('.el-date-editor input')
  await date.fill('2020-01-01 00:00:00'); await date.press('Enter'); await date.press('Tab')
  await page.getByTestId('source-grant-confirm').click()
  await expect(page.getByTestId('source-grant-form').locator('.el-alert--error')).toBeVisible()
  await expect(page.getByRole('dialog').filter({ hasText: '即将授予 Outdoor reader' })).toHaveCount(0)
  expect(writes).toEqual([])
})
async function confirmGrant(page, cancel = false) {
  await page.getByTestId('source-grant-confirm').click()
  const confirm = page.getByRole('dialog').filter({ hasText: '即将授予 Outdoor reader' })
  await expect(confirm).toBeVisible()
  await confirm.getByRole('button', { name: cancel ? '取消' : '确定', exact: true }).click()
  await expect(confirm).toBeHidden()
}
async function selectFTPModel(page, format) {
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await tree.getByRole('textbox').fill(`model.${format}`)
  await resourceOption(tree, `model.${format}`).click()
}
for (const [sourceType, format] of [['ftp','tif'], ['ftp','jpeg'], ['ftp','geojson'], ['ftp','ifc'], ['ftp','3ds'], ['ftp','dae'], ['minio','ifc'], ['minio','3ds'], ['minio','dae'], ['ftp','obj'], ['minio','obj'], ['ftp','stl'], ['nfs','stl'], ['minio','stl'], ['ftp','glb'], ['nfs','glb'], ['minio','glb'], ['ftp','fbx'], ['nfs','fbx'], ['minio','fbx'], ['nfs','gdb'], ['nfs','html'], ['nfs','gim'], ['minio','gim'], ['nfs','kml'], ['nfs','kmz'], ['nfs','nc'], ['nfs','gpkg'], ['nfs','grb2'], ['minio','grb2'], ['nfs','tif'], ['minio','tif']]) test(`${sourceType} ${format} uses one full DataItem Grant, confirms constituents and supports exact filtering and revocation`, async ({ page }, testInfo) => {
  const { reads, writes } = await fixture(page, { allowed: [...grantPermissions, 'catalog.entry.read'], ftp: format, sourceType })
  const expectedPath = format === 'gdb' ? gdbPath : sourceType === 'minio' ? minioObjectPath : ftpFilePath
  await selectFTPModel(page, format)
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
  await grantDraft(page)
  await page.getByTestId('source-grant-confirm').click()
  const confirmation = page.locator('.el-message-box')
  await expect(confirmation).toContainText(format === 'gdb' ? '当前和以后新增的专属组成成员' : '完整文件组成')
  await expect(confirmation).toContainText(`Models / model.${format}`)
  if (['stl', 'glb', 'fbx', 'html', 'gim', 'kml', 'kmz', 'nc'].includes(format)) {
    await expect(confirmation).not.toContainText('TEST.PNG')
    await expect(confirmation).not.toContainText('model.mtl')
  }
  if (format === 'tif') await expect(confirmation).toContainText('Models / model.tif.msk')
  await expect(page.getByTestId('approval-read-reason')).toHaveCount(0)
  if (format === 'obj') await expect(confirmation).toContainText('Models / model.mtl')
  if (['3ds', 'dae', 'obj'].includes(format)) await expect(confirmation).toContainText('Models / TEST.PNG')
  await confirmation.getByRole('button', { name: '取消', exact: true }).click()
  expect(writes).toEqual([])
  await confirmGrant(page)
  await expect(page.getByTestId('engine-source-grants')).toContainText('访问授权已签发')
  expect(writes).toHaveLength(1)
  expect(writes[0].body).toMatchObject({ catalog_path: expectedPath(`model.${format}`), item_fingerprint: createHash('sha256').update(`2:Models/model.${format}`).digest('hex'), expected_boundary_hash: 'c'.repeat(64), action: 'read', recipient_id: '33' })
  expect(writes[0].body.file_composition).toBeUndefined()
  expect(writes[0].body.scope).toBeUndefined()
  expect(writes[0].body.scope_boundary).toBeUndefined()
  const filter = page.getByTestId('source-grant-table-filter')
  await filter.press('ArrowDown')
  const picker = page.locator('.resource-tree-select__panel')
  await picker.getByRole('treeitem', { name: 'Models', exact: true }).locator(':scope > .el-tree-node__content .el-tree-node__expand-icon').click()
  await picker.getByRole('treeitem', { name: `model.${format}`, exact: true }).click()
  await expect(page.getByTestId('source-grant-exact-filter')).toBeVisible()
  await expect.poll(() => reads.filter(url => url.includes('catalog_path=')).length).toBeGreaterThan(0)
  expect(JSON.parse(new URL(reads.filter(url => url.includes('catalog_path=')).at(-1)).searchParams.get('catalog_path'))).toEqual(expectedPath(`model.${format}`))
  await page.getByTestId('account-grant-expand').click()
  await page.getByTestId('source-grant-revoke').click()
  await page.getByTestId('source-grant-revoke-reason').fill('Fixture verification complete')
  await page.getByTestId('source-grant-revoke-confirm').click()
  await expect(page.getByTestId('source-grant-list')).toContainText('当前筛选下没有授权记录')
  expect(writes).toHaveLength(2)
  expect(writes[1].path).toMatch(/\/access_grants\/[^/]+\/revoke$/)
  await page.screenshot({ path: testInfo.outputPath(`${sourceType}-${format}-revoked.png`), fullPage: true })
})
for (const sourceType of ['ftp', 'minio']) test(`${sourceType} Meta tree excludes composition fragments and node selection alone never writes`, async ({ page }) => {
  const { writes, reads } = await fixture(page, { allowed: grantPermissions, ftp: '3ds', sourceType })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const picker = page.getByTestId('approval-resource-tree'), directory = picker.getByRole('treeitem', { name: 'Models', exact: true })
  await directory.locator(':scope > .el-tree-node__content .el-tree-node__expand-icon').click()
  await expect(picker.getByRole('treeitem', { name: 'TEST.PNG', exact: true })).toHaveCount(0)
  await expect(picker.getByRole('treeitem', { name: 'model.3ds', exact: true })).toBeVisible()
  await directory.locator(':scope > .el-tree-node__content').getByText('Models', { exact: true }).click()
  await expect(picker.getByRole('checkbox', { name: 'Models', exact: true })).toBeEnabled()
  expect(reads.some(url=>url.includes('/catalog/children'))).toBe(false)
  expect(writes).toEqual([])
})
for (const factsState of ['incomplete', 'needs_refresh']) test(`FTP ${factsState} cannot issue a whole-model Grant`, async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, ftp: '3ds', factsState })
  await selectFTPModel(page, '3ds')
  await expect(page.getByTestId('engine-data-authorization').locator('.el-alert--error')).toBeVisible()
  await expect(page.getByTestId('approval-targets')).toHaveCount(0)
  await expect(page.getByTestId('source-grant-confirm')).toHaveCount(0)
  expect(writes).toEqual([])
})
for (const [factsState, label] of [
  ['missing', '未找到数据项'], ['incomplete', '基础识别不完整'], ['needs_refresh', '边界需要刷新'],
  ['unsupported', '当前类型暂不支持'], ['failed', '核对失败'], ['forbidden', '无数据项核对权限'], ['unknown404', '核对失败']
]) {
  test(`Meta identity selection cannot issue without complete DataItem facts: ${factsState}`, async ({ page }) => {
    const { reads, writes } = await fixture(page, { allowed: grantPermissions, factsState })
    await page.goto('/engines/2?tab=data-authorization')
    await selectData(page, false, true)
    await expect(page.getByTestId('engine-data-authorization').locator('.el-alert--error')).toBeVisible()
    await expect(page.getByTestId('approval-targets')).toHaveCount(0)
    await expect(page.getByTestId('source-grant-confirm')).toHaveCount(0)
    expect(reads.some(url => url.includes('/authorization-facts'))).toBe(true)
    expect(writes).toEqual([])
  })
}
test('DataItem basis identity ignores PostgreSQL jsonb object key ordering', async ({ page }) => {
  // jsonb reorders object keys; native catalog candidates retain Go field order.
  // Object key order and an exactly representable Engine ID representation are
  // not a different target, but ordered segment values still are.
  const reorderedPath = { version: tablePath.version, segments: tablePath.segments.map(({ term, kind, name }) => ({ kind, name, term })), engine_id: '2' }
  const { reads, writes, setFactsState } = await fixture(page, { allowed: grantPermissions, factsTarget: reorderedPath })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page); await grantDraft(page)
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
  await expect(page.getByTestId('source-grant-confirm')).toBeEnabled()
  setFactsState('incomplete')
  await page.getByTestId('approval-basis-refresh').click()
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别不完整')
  await expect(page.getByTestId('source-grant-confirm')).toBeDisabled()
  setFactsState('complete')
  await page.getByTestId('approval-basis-refresh').click()
  await expect(page.getByTestId('source-grant-confirm')).toBeEnabled()
  await confirmGrant(page)
  await expect(page.getByTestId('source-grant-list')).toContainText('outdoor / activities')
  expect(writes).toHaveLength(1)
  expect(writes[0].body.catalog_path).toEqual(tablePath)
  expect(writes[0].body.item_fingerprint).toBe(createHash('sha256').update('2:outdoor.activities').digest('hex'))
  expect(writes[0].body.expected_boundary_hash).toBe('b'.repeat(64))
  expect(reads.filter(url => url.includes('/authorization-facts'))).toHaveLength(5)
})
test('DataItem basis recheck refreshes only facts and preserves the grant draft', async ({ page }) => {
  const { reads, writes, setFactsState } = await fixture(page, { allowed: grantPermissions, factsState: 'complete' })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page); await grantDraft(page)
  setFactsState('missing')
  await page.getByTestId('approval-basis-refresh').click()
  await expect(page.getByTestId('approval-basis-status')).toContainText('未找到数据项')
  setFactsState('complete')
  const before = reads.filter(url => url.includes('/authorization-facts')).length
  await page.getByTestId('approval-basis-refresh').click()
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
  await expect(page.getByTestId('source-grant-confirm')).toBeEnabled()
  await expect(page.getByTestId('source-grant-reason')).toHaveValue('Explicit read permission')
  expect(reads.filter(url => url.includes('/authorization-facts'))).toHaveLength(before + 1)
  expect(writes).toEqual([])
})
test('DataItem facts observation is skipped without its function permission', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: permissions.filter(permission => permission !== 'system.engine_access_grant.read') })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  await expect(page.getByTestId('approval-resource-input')).toHaveCount(0)
  await expect(page.getByTestId('engine-data-authorization')).toContainText('源数据授权读取权限')
  expect(reads.some(url => url.includes('/authorization-facts'))).toBe(false)
  expect(writes).toEqual([])
})
test('complete DataItem display cannot replace fresh facts verification at signing', async ({ page }) => {
  const { reads, writes, setFactsState } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page); await grantDraft(page)
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
  setFactsState('incomplete')
  await page.getByTestId('source-grant-confirm').click()
  await expect(page.getByTestId('source-grant-form').locator('.el-alert--error')).toBeVisible()
  await expect(page.getByTestId('source-grant-reason')).toHaveValue('Explicit read permission')
  expect(reads.filter(url => url.includes('/authorization-facts'))).toHaveLength(3)
  expect(writes).toEqual([])
  await page.getByTestId('approval-basis-refresh').click()
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别不完整')
  await expect(page.getByTestId('source-grant-confirm')).toBeDisabled()
})
test('late DataItem basis responses cannot overwrite a removed and re-added target', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page)
  await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
  let release, started, hold = true
  const pending = new Promise(resolve => { release = resolve }), observed = new Promise(resolve => { started = resolve })
  await page.route('**/authorization-facts', async route => {
    if (!hold) return route.fallback()
    hold = false; started(); await pending
    await route.fulfill({ status: 503, json: { error: 'Delayed facts failure' } })
  })
  try {
    await page.getByTestId('approval-basis-refresh').click(); await observed
    await expect(page.getByTestId('approval-basis-status')).toContainText('正在核对')
    await page.getByTestId('approval-targets').getByRole('button', { name: '移除', exact: true }).click()
    await resourceOption(page.getByTestId('approval-resource-tree'), 'activities').click()
    await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
    const response = page.waitForResponse(item => item.url().includes('/authorization-facts') && item.status() === 503)
    release(); await response
    await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
    expect(writes).toEqual([])
  } finally { release() }
})
async function refreshSameAuthorization(page) {
  await page.evaluate(async () => (await import('/src/store/auth.js')).useAuthStore().fetchAuthContext())
}
test('authorization workspace separates current history and creation without writes on navigation', async ({ page }, testInfo) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant()] })
  await page.goto('/engines/2?tab=data-authorization')
  const list = page.getByTestId('source-grant-list')
  await expect(list).toContainText('Outdoor reader')
  await expect(page.getByTestId('source-grant-inspection')).toHaveCount(0)
  await expect(page.getByTestId('approval-add-selection')).toHaveCount(0)
  await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
  const navigation = page.getByTestId('authorization-workspace-tabs')
  await expect(navigation.getByRole('radio', { checked: true })).toHaveCount(1)
  await expect(navigation.getByRole('radio', { name: '当前授权', exact: true })).toBeChecked()
  await navigation.getByText('全部授权记录', { exact: true }).click()
  await expect(navigation.getByRole('radio', { checked: true })).toHaveCount(1)
  await expect(list).toContainText('history-user')
  await expect(page.getByTestId('source-grant-revoke')).toHaveCount(0)
  await expect(page.getByTestId('engine-source-grants')).toContainText('全部签发记录：当前有效（已签发）、已撤销和已到期')
  await selectData(page); await grantDraft(page)
  await expect(list).toHaveCount(0)
  await expect(navigation).toBeVisible()
  await expect(navigation.getByRole('radio', { checked: true })).toHaveCount(1)
  await expect(navigation.getByRole('radio', { name: '新增授权', exact: true })).toBeChecked()
  await expect(page.getByTestId('authorization-back')).toHaveCount(0)
  await expect(navigation).toBeInViewport()
  await page.screenshot({ path: testInfo.outputPath('authorization-create-navigation.png'), fullPage: true })
  await expect(page.getByTestId('source-grant-inspection')).toHaveCount(0)
  await page.getByTestId('source-grant-form').getByRole('button', { name: '取消', exact: true }).click()
  await expect(list).toContainText('Outdoor reader')
  await expect(navigation.getByRole('radio', { name: '当前授权', exact: true })).toBeFocused()
  await expect(navigation.getByRole('radio', { checked: true })).toHaveCount(1)
  await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
  await page.screenshot({ path: testInfo.outputPath('authorization-current.png'), fullPage: true })
  expect(writes).toEqual([])
})

test('successful new authorization returns to current grants and locates the issued relation', async ({ page }) => {
  const { writes, reads } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant('department')] })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page); await grantDraft(page); await confirmGrant(page)
  const list = page.getByTestId('source-grant-list')
  await expect(list).toContainText('Outdoor reader')
  await expect(list.getByRole('row').filter({ has: page.getByTestId('grant-recipient') })).toHaveCount(1)
  await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
  await expect(page.getByTestId('approval-add-selection')).toHaveCount(0)
  await expect(page.getByTestId('source-grant-table-filter')).toHaveValue('outdoor / activities')
  const query = new URL(reads.filter(url => url.includes('/access_grants?')).at(-1)).searchParams
  expect(Object.fromEntries(query)).toMatchObject({ recipient_type: 'user', recipient_id: '33', table_search: 'outdoor / activities' })
  // Creation replaces the form with a new table instance. The source action
  // must use that instance, including after a refresh replaces its row data.
  const sources = page.getByTestId('account-grant-sources')
  for (let round = 0; round < 2; round++) {
    await list.getByTestId('account-grant-expand').click()
    await expect(sources).toContainText('Outdoor reader')
    await list.getByTestId('account-grant-expand').click()
    await expect(sources).toHaveCount(0)
    if (round === 0) {
      const response = page.waitForResponse(response => response.request().method() === 'GET' && response.url().includes('/access_grants?'))
      await page.getByTestId('engine-source-grants').getByRole('button', { name: '刷新', exact: true }).click()
      await response
      await expect(list.getByTestId('account-grant-expand')).toBeVisible()
    }
  }
  expect(writes).toHaveLength(1)
})

test('English authorization workspace actions fit a narrow viewport', async ({ page }, testInfo) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, language: 'en', history: [historicalGrant()] })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/engines/2?tab=data-authorization')
  const toolbar = page.getByTestId('authorization-workspace-toolbar')
  await expect(toolbar.getByRole('radio', { name: 'New authorization', exact: true })).toBeVisible()
  for (const action of ['authorization-new']) {
    const bounds = await page.getByTestId(action).boundingBox()
    expect(bounds.x).toBeGreaterThanOrEqual(0)
    expect(bounds.x + bounds.width).toBeLessThanOrEqual(390)
  }
  await page.screenshot({ path: testInfo.outputPath('authorization-workspace-mobile-en.png'), fullPage: true })
  expect(writes).toEqual([])
})
test('qualified direct authorization issues without a per-DataItem permit', async ({ page }, testInfo) => {
  const { writes, reads } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page); await grantDraft(page)
  expect(writes).toEqual([])
  await page.screenshot({ path: testInfo.outputPath('first-direct-authorization.png') })
  await confirmGrant(page)
  await expect(page.getByTestId('engine-source-grants')).toContainText('访问授权已签发')
  expect(writes).toHaveLength(1)
  expect(writes[0].path).toMatch(/access_grants$/)
  expect(writes[0].body).toMatchObject({ catalog_path: tablePath,
    recipient_id: '33', recipient_type: 'user', action: 'read', expiry_mode: 'until_revoked', expires_at: null })
  expect(reads.every(path => new URL(path, browserTestOrigin('system')).pathname.startsWith('/api/v1/system/'))).toBe(true)
  await selectData(page)
  await expect(page.getByTestId('approval-mode')).toHaveCount(0)
  await grantDraft(page); await confirmGrant(page)
  expect(writes).toHaveLength(2)
  expect(writes[1].body).not.toHaveProperty('direct_permission_source')
})
test('schema expands current ordinary tables, permits removal, and never grants the parent or view', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, secondTable: true })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page, true)
  const targets = page.getByTestId('approval-targets')
  await expect(targets).toContainText('activities'); await expect(targets).toContainText('persons')
  await expect(targets).not.toContainText('activities_view')
  await targets.getByRole('row').filter({ hasText: 'persons' }).getByRole('button', { name: '移除' }).click()
   await grantDraft(page); await confirmGrant(page)
  expect(writes).toHaveLength(1); expect(writes[0].body.catalog_path).toEqual(tablePath)
})
test('partial batch keeps immutable commands and retries only failed tables', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, secondTable: true, grantFailure: true })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page, true); await grantDraft(page); await confirmGrant(page)
  await expect(page.getByTestId('source-grant-outcomes')).toContainText('签发结果未知')
  expect(writes).toHaveLength(2)
  await expect(page.getByTestId('approval-resource-tree').getByRole('checkbox', { name: 'outdoor', exact: true })).toBeDisabled()
  await expect(page.getByTestId('authorization-workspace-tabs').getByRole('radio', { name: '当前授权', exact: true })).toBeDisabled()
  await expect(page.getByTestId('source-grant-list')).toHaveCount(0)
  await confirmGrant(page)
  await expect(page.getByTestId('engine-source-grants')).toContainText('已找回原命令的签发历史')
  expect(writes).toHaveLength(3); expect(writes[2].body).toEqual(writes[0].body)
  expect(writes[1].body.request_id).not.toBe(writes[0].body.request_id)
})
test('qualified operator grants and revokes an exact recipient', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page); await grantDraft(page); await confirmGrant(page)
  const history = page.getByTestId('engine-source-grants')
  await expect(history).toContainText('Outdoor reader')
  await expect(history).toContainText('outdoor')
  await expect(history).not.toContainText('账号 · 33')
  expect(writes).toHaveLength(1); expect(writes[0].body).not.toHaveProperty('direct_permission_source')
  await page.getByTestId('source-grant-list').locator('.el-table__expand-icon').click()
  await page.getByTestId('source-grant-revoke').click()
  await expect(page.getByRole('dialog', { name: '撤销授权', exact: true })).toContainText('Outdoor reader')
  await page.getByTestId('source-grant-revoke-reason').fill('Read access no longer needed')
  await page.getByTestId('source-grant-revoke-confirm').click()
  await expect(page.getByRole('dialog', { name: '撤销授权', exact: true })).toBeHidden()
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await expect(history).toContainText('已撤销')
  expect(writes).toHaveLength(2)
})
test('unchanged engine and authorization refresh preserve the draft; losing permission clears it', async ({ page }, testInfo) => {
  const navigation = []
  let phase = 'initial-load'
  const protocol = await page.context().newCDPSession(page)
  await protocol.send('Page.enable')
  for (const event of ['Page.frameRequestedNavigation', 'Page.frameNavigated', 'Page.navigatedWithinDocument']) {
    protocol.on(event, detail => navigation.push({ phase, event, detail }))
  }
  try {
    await page.clock.install()
    const { writes } = await fixture(page, { allowed: grantPermissions })
    await page.goto('/engines/2?tab=data-authorization'); await selectData(page); await grantDraft(page)
    // Hold the existing store before triggering the permission change synchronously.
    const authStore = await page.evaluateHandle(async () => (await import('/src/store/auth.js')).useAuthStore())
    const document = await page.evaluateHandle(() => window.document)
    const originalURL = page.url()
    phase = 'engine-status-refresh'
    const response = page.waitForResponse(response => new URL(response.url()).pathname.endsWith('/engines'))
    await page.clock.runFor(10000); await response
    await expect(page.getByTestId('source-grant-reason')).toHaveValue('Explicit read permission')
    phase = 'same-authorization-refresh'
    await refreshSameAuthorization(page)
    await expect(page.getByTestId('source-grant-reason')).toHaveValue('Explicit read permission')
    expect(await page.evaluate(original => window.document === original, document)).toBe(true)
    phase = 'permission-loss'
    await authStore.evaluate(store => {
      const context = JSON.parse(JSON.stringify(store.authContext))
      context.authorization.role_assignments[0].permissions = context.authorization.role_assignments[0].permissions.filter(permission => permission !== 'system.engine_access_grant.create')
      store.authContext = context
    })
    await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
    await expect(page.getByTestId('approval-targets')).toHaveCount(0)
    expect(writes).toEqual([])
    expect(await page.evaluate(original => window.document === original, document)).toBe(true)
    await expect(page).toHaveURL(originalURL)
    await authStore.dispose()
  } finally {
    await testInfo.attach('authorization-draft-navigation', {
      body: Buffer.from(JSON.stringify(navigation, null, 2)),
      contentType: 'application/json'
    })
  }
})
for (const permit of ['deployment_default', 'allowed']) test(`opaque token rotation preserves the ${permit} grant draft`, async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, permit })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page)
  await grantDraft(page)
  let release, requested
  const held = new Promise(resolve => { release = resolve })
  const arrived = new Promise(resolve => { requested = resolve })
  await page.route('**/api/v1/system/auth/context', async route => {
    requested(); await held
    await route.fulfill({ json: { principal: { id: '1', principal_type: 'user' }, context: { type: 'tenant', tenant_id: '2', tenant_membership_id: '4' },
      authorization: { role_assignments: [{ scope: { type: 'tenant', tenant_id: '2' }, permissions: grantPermissions }] } } })
  })
  await page.evaluate(async () => (await import('/src/store/auth.js')).useAuthStore().setToken('rotated-opaque-fixture', 3600))
  await arrived
  try {
    // Pending authority must not permit interaction, but it must not destroy
    // the in-memory component that owns the unsubmitted draft either.
    await expect(page.getByTestId('engine-data-authorization')).toHaveCount(1)
    await expect(page.getByTestId('source-grant-confirm')).not.toBeVisible()
    expect(writes).toEqual([])
  } finally { release() }
  await expect(page.getByTestId('source-grant-reason')).toHaveValue('Explicit read permission')
  await expect(page.getByTestId('source-grant-expiry')).toContainText('长期有效，直到撤销')
  await expect(page.getByTestId('source-grant-form')).toContainText('Outdoor reader')
  await expect(page.getByTestId('approval-targets')).toContainText('activities')
  expect(writes).toEqual([])
})
for (const change of ['permission', 'membership', 'failure']) test(`token rotation never restores a draft after ${change} changes`, async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page); await grantDraft(page)
  await page.route('**/api/v1/system/auth/context', async route => {
    if (change === 'failure') return route.fulfill({ status: 503, json: { error: 'Unavailable' } })
    await route.fulfill({ json: { principal: { id: '1', principal_type: 'user' }, context: { type: 'tenant', tenant_id: '2', tenant_membership_id: change === 'membership' ? '5' : '4' },
      authorization: { role_assignments: [{ scope: { type: 'tenant', tenant_id: '2' }, permissions: change === 'permission' ? grantPermissions.filter(permission => permission !== 'system.engine_access_grant.create') : grantPermissions }] } } })
  })
  await page.evaluate(async () => (await import('/src/store/auth.js')).useAuthStore().setToken('rotated-restricted-fixture', 3600))
  await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
  await expect(page.getByTestId('approval-targets')).toHaveCount(0)
  expect(writes).toEqual([])
})
test('authorization version change clears the selected snapshot', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization')
  await expect(page.getByTestId('authorization-workspace-toolbar')).toBeVisible()
  // Resolve the existing store before selecting data. The version mutation is
  // synchronous, and a real document navigation still invalidates this handle.
  const store = await page.evaluateHandle(async () => (await import('/src/store/auth.js')).useAuthStore())
  await selectData(page)
  await store.evaluate(store => {
    store.authContext = { ...store.authContext, authorization: { ...store.authContext.authorization, authorization_version: '2' } }
  })
  await expect(page.getByTestId('approval-targets')).toHaveCount(0)
  await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
  expect(await store.evaluate(store => store.authContext.authorization.authorization_version)).toBe('2')
  expect(writes).toEqual([])
  await store.dispose()
})
test('rotation cancels an open grant confirmation without submitting or losing its draft', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page); await grantDraft(page)
  await page.getByTestId('source-grant-confirm').click()
  const confirmation = page.getByRole('dialog').filter({ hasText: '即将授予 Outdoor reader' })
  await expect(confirmation).toBeVisible()
  await page.evaluate(async () => (await import('/src/store/auth.js')).useAuthStore().setToken('rotate-during-confirmation', 3600))
  await expect(confirmation).toBeHidden()
  await expect(page.getByTestId('source-grant-reason')).toHaveValue('Explicit read permission')
  expect(writes).toEqual([])
})
test('new grants select Meta identities without native catalog permission', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions.filter(permission => permission !== 'system.engine_catalog.read') })
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  await expect(page.getByTestId('approval-resource-tree')).toBeVisible()
  await expect.poll(() => reads.some(url => url.includes('/authorization-nodes/query'))).toBe(true)
  expect(reads.some(path => path.includes('/catalog/'))).toBe(false); expect(writes).toEqual([])
})
test('conflicting grant observation retains the original command and does not fall back', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, conflict: true })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page); await grantDraft(page); await confirmGrant(page)
  await expect(page.getByTestId('source-grant-outcomes')).toContainText('不能覆盖')
  expect(writes).toHaveLength(1); expect(writes[0].body).not.toHaveProperty('direct_permission_source')
})
test('cancelled confirmation does not write; unknown result requires an explicit same-command retry', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, grantFailure: true })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page); await grantDraft(page)
  await confirmGrant(page, true); expect(writes).toEqual([])
  await confirmGrant(page)
  await expect(page.getByTestId('source-grant-outcomes')).toContainText('签发结果未知')
  expect(writes).toHaveLength(1)
  await confirmGrant(page)
  await expect(page.getByTestId('engine-source-grants')).toContainText('已找回原命令的签发历史')
  expect(writes).toHaveLength(2); expect(writes[1].body).toEqual(writes[0].body)
})
test('without authorization permission the route restores to basic details', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: ['system.engine.read'] })
  await page.goto('/engines/2?tab=data-authorization')
  await expect(page).toHaveURL(`${browserTestOrigin('system')}/engines/2`)
  await expect(page.getByTestId('engine-data-authorization')).toHaveCount(0)
  await expect(page.getByTestId('engine-authorization-open')).toHaveCount(0)
  expect(reads).toEqual([]); expect(writes).toEqual([])
})
test('definite duplicate rejection does not keep an automatic original-command retry', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, grantDuplicate: true, history: [historicalGrant()] })
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page); await grantDraft(page); await confirmGrant(page)
  await expect(page.getByTestId('authorization-workspace-tabs').getByRole('radio', { name: '当前授权', exact: true })).toBeChecked()
  const panel = page.getByTestId('engine-source-grants')
  await expect(panel.getByRole('alert').filter({ hasText: '已有有效授权，未重复签发' })).toBeVisible()
  const relation = panel.getByRole('row').filter({ hasText: 'Outdoor reader' }).filter({ hasText: 'outdoor / activities' })
  await expect(relation).toHaveCount(1)
  await expect(relation.getByRole('button', { name: '查看来源（1）' })).toBeVisible()
  await expect(page.getByTestId('source-grant-form')).toHaveCount(0)
  await selectData(page)
  await expect(page.getByTestId('source-grant-confirm')).toHaveText('授予访问权限')
  expect(writes).toHaveLength(1)
})

test('current relations collapse duplicates and withdraw every personal grant, not organization grants', async ({ page }) => {
  const personal = [1, 2].map(index => ({ ...historicalGrant(), request_id: `personal-${index}` }))
  const { writes } = await fixture(page, { allowed: [...grantPermissions, 'iam.department.read'], history: [...personal, historicalGrant('department')] })
  await page.goto('/engines/2?tab=data-authorization')
  const panel = page.getByTestId('engine-source-grants')
  await expect(panel.getByRole('row').filter({ hasText: 'Outdoor reader' })).toHaveCount(1)
  await expect(panel.getByRole('row').filter({ hasText: 'Outdoor reader' })).toContainText('2')
  await panel.getByRole('row').filter({ hasText: 'Outdoor reader' }).getByTestId('source-grant-revoke').click()
  const dialog = page.getByRole('dialog', { name: '撤销授权', exact: true })
  await expect(dialog).toContainText('全部有效授权')
  await expect(dialog).toContainText('部门或项目组')
  await dialog.getByTestId('source-grant-revoke-reason').fill('Withdraw the complete personal relation')
  await dialog.getByTestId('source-grant-revoke-confirm').click()
  await expect(dialog).toBeHidden()
  await expect(panel.getByRole('row').filter({ hasText: 'Outdoor reader' })).toHaveCount(0)
  await expect(panel.getByRole('row').filter({ hasText: 'Outdoor department' })).toHaveCount(1)
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await expect(panel.getByRole('row').filter({ hasText: '已撤销' })).toHaveCount(2)
  await expect(panel.getByTestId('source-grant-revoke')).toHaveCount(0)
  expect(writes).toHaveLength(1)
})

test('authorization history page two stays selected while loading', async ({ page }) => {
  const history = Array.from({ length: 25 }, (_, index) => ({ ...historicalGrant(), request_id: `page-${index}` }))
  const { reads } = await fixture(page, { allowed: grantPermissions, history })
  await page.goto('/engines/2?tab=data-authorization')
  const panel = page.getByTestId('engine-source-grants')
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await expect(panel).toContainText('page-19')
  await panel.locator('.el-pager').getByText('2', { exact: true }).click()
  await expect(panel).toContainText('page-24')
  await expect(panel).not.toContainText('page-0')
  const historyReads = reads.filter(url => url.includes('/access_grants/history'))
  expect(new URL(historyReads.at(-1)).searchParams.get('page')).toBe('2')
})

test('automatic table and recipient filters cover all pages, persist across list modes and clear independently', async ({ page }) => {
  const history = Array.from({ length: 25 }, (_, index) => ({ ...historicalGrant(), request_id: `filter-${index}`,
    catalog_path: { ...tablePath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name: `filter_${index}` }] } }))
  history.push({ ...history[0], request_id: 'other-account', recipient_id: '34' },
    { ...history[0], request_id: 'organization-source', recipient_type: 'department' },
    { ...history[0], request_id: 'revoked-filter', revocation: { revoked_at: '2026-10-08T00:00:00Z' } })
  const { reads, writes } = await fixture(page, { allowed: [...grantPermissions, 'iam.department.read'], history, memberStatus: 'suspended' })
  await page.goto('/engines/2?tab=data-authorization')
  const panel = page.getByTestId('engine-source-grants'), list = panel.getByTestId('source-grant-list')
  const search = panel.getByTestId('source-grant-table-filter')
  await expect(panel.getByTestId('source-grant-filter-query')).toHaveCount(0)
  await expect(panel.getByTestId('source-grant-filter-reset')).toHaveCount(0)
  await expect(panel.locator('.el-pagination')).toContainText('27')
  await search.fill(' filter_24 ')
  await expect(list.getByRole('row').filter({ hasText: 'filter_24' })).toHaveCount(1)
  await expect(panel.locator('.el-pagination')).toContainText('1')
  await search.fill('filter_')
  await panel.getByTestId('source-grant-type-filter').click()
  await page.getByRole('option', { name: '账号', exact: true }).click()
  await panel.getByTestId('source-grant-recipient-filter').locator('.el-select').click()
  await page.getByRole('option').filter({ hasText: 'Outdoor reader' }).click()
  await search.fill('')
  await expect(panel.locator('.el-pagination')).toContainText('25')
  const accountOnly = new URL(reads.filter(url => /\/access_grants(?:\?|$)/.test(url)).at(-1)).searchParams
  expect(accountOnly.get('recipient_type')).toBe('user')
  expect(accountOnly.get('recipient_id')).toBe('33')
  expect(accountOnly.has('table_search')).toBe(false)
  await search.fill('filter_')
  await expect.poll(() => new URL(reads.filter(url => /\/access_grants(?:\?|$)/.test(url)).at(-1)).searchParams.get('table_search')).toBe('filter_')
  await expect(panel.locator('.el-pagination')).toContainText('25')
  await expect(list).not.toContainText('Outdoor department')
  await panel.locator('.el-pager').getByText('2', { exact: true }).click()
  await expect(list).toContainText('filter_24')
  // Paging retains the automatically applied conditions.
  let last = new URL(reads.filter(url => /\/access_grants(?:\?|$)/.test(url)).at(-1)).searchParams
  expect(last.get('table_search')).toBe('filter_')
  expect(last.get('recipient_type')).toBe('user')
  expect(last.get('recipient_id')).toBe('33')
  expect(last.get('page')).toBe('2')
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await expect(panel.locator('.el-pagination')).toContainText('26')
  last = new URL(reads.filter(url => url.includes('/access_grants/history')).at(-1)).searchParams
  expect(last.get('table_search')).toBe('filter_')
  expect(last.get('recipient_type')).toBe('user')
  expect(last.get('recipient_id')).toBe('33')
  expect(last.get('page')).toBe('1')
  await search.fill('')
  await expect(panel.locator('.el-pagination')).toContainText('26')
  const recipient = panel.getByTestId('source-grant-recipient-filter')
  await recipient.hover()
  await recipient.locator('.el-select__clear').click()
  await expect(panel.locator('.el-pagination')).toContainText('27')
  const type = panel.getByTestId('source-grant-type-filter')
  await type.hover()
  await type.locator('.el-select__clear').click()
  await expect(panel.locator('.el-pagination')).toContainText('28')
  last = new URL(reads.filter(url => url.includes('/access_grants/history')).at(-1)).searchParams
  expect(last.has('table_search')).toBe(false)
  expect(last.has('recipient_type')).toBe(false)
  expect(last.has('recipient_id')).toBe(false)
  expect(last.get('page')).toBe('1')
  await search.fill('missing-table')
  await expect(panel.locator('.el-pagination')).toContainText('0')
  await expect(list.getByRole('row')).toHaveCount(1)
  await search.hover()
  await search.locator('..').locator('.el-input__clear').click()
  await expect(panel.locator('.el-pagination')).toContainText('28')
  expect(writes).toEqual([])
})

test('organization filters use type and searchable identity without expanding members', async ({ page }) => {
  const history = ['user', 'department', 'project_group'].map(recipient_type => ({ ...historicalGrant(), recipient_type, request_id: `${recipient_type}-grant` }))
  history.push({ ...historicalGrant(), recipient_type: 'department', recipient_id: '34', request_id: 'other-department' },
    { ...history[1], request_id: 'department-revoked', revocation: { revoked_at: '2026-10-08T00:00:00Z' } })
  const { reads, writes } = await fixture(page, { allowed: [...grantPermissions, 'iam.department.read', 'iam.project_group.read'], history })
  await page.goto('/engines/2?tab=data-authorization')
  const panel = page.getByTestId('engine-source-grants'), list = panel.getByTestId('source-grant-list')
  const type = panel.getByTestId('source-grant-type-filter')
  for (const [label, kind, name, code] of [['部门', 'department', 'Outdoor department', 'outdoor_dept'], ['项目组', 'project_group', 'Outdoor team', 'outdoor_stat']]) {
    await type.click()
    await page.getByRole('option', { name: label, exact: true }).click()
    await expect(panel.locator('.el-pagination')).toContainText(kind === 'department' ? '2' : '1')
    let last = new URL(reads.filter(url => /\/access_grants(?:\?|$)/.test(url)).at(-1)).searchParams
    expect(last.get('recipient_type')).toBe(kind)
    expect(last.has('recipient_id')).toBe(false)
    const recipient = panel.getByTestId('source-grant-recipient-filter')
    await recipient.click()
    await recipient.getByRole('combobox').fill(code)
    await page.getByRole('option', { name: `${name} · ${code}`, exact: true }).click()
    await expect.poll(() => new URL(reads.filter(url => /\/access_grants(?:\?|$)/.test(url)).at(-1)).searchParams.get('recipient_id')).toBe('33')
    await panel.getByTestId('source-grant-table-filter').fill('activities')
    await expect.poll(() => new URL(reads.filter(url => /\/access_grants(?:\?|$)/.test(url)).at(-1)).searchParams.get('table_search')).toBe('activities')
    await expect(list.getByRole('row').filter({ hasText: name })).toHaveCount(1)
    await expect(list).not.toContainText('Outdoor reader')
    last = new URL(reads.filter(url => /\/access_grants(?:\?|$)/.test(url)).at(-1)).searchParams
    expect(last.get('recipient_type')).toBe(kind)
    expect(last.get('recipient_id')).toBe('33')
    expect(last.get('table_search')).toBe('activities')
  }
  await type.click()
  await page.getByRole('option', { name: '部门', exact: true }).click()
  await panel.getByTestId('source-grant-recipient-filter').click()
  await page.getByRole('option', { name: 'Outdoor department · outdoor_dept', exact: true }).click()
  await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
  await expect(panel.locator('.el-pagination')).toContainText('2')
  await expect(list).toContainText('已撤销')
  const last = new URL(reads.filter(url => url.includes('/access_grants/history')).at(-1)).searchParams
  expect(last.get('recipient_type')).toBe('department')
  expect(last.get('recipient_id')).toBe('33')
  await panel.getByTestId('source-grant-table-filter').fill('')
  await type.hover()
  await type.locator('.el-select__clear').click()
  await expect(panel.locator('.el-pagination')).toContainText('5')
  expect(writes).toEqual([])
})

test('organization filter respects independent identity-read permission', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, history: [{ ...historicalGrant(), recipient_type: 'department' }] })
  await page.goto('/engines/2?tab=data-authorization')
  const panel = page.getByTestId('engine-source-grants')
  await panel.getByTestId('source-grant-type-filter').click()
  await page.getByRole('option', { name: '部门', exact: true }).click()
  await expect(panel.getByTestId('source-grant-recipient-filter').locator('.el-select__wrapper')).toHaveClass(/is-disabled/)
  await expect(panel).toContainText('无接收方名称查看权限')
  await expect(panel.getByTestId('source-grant-list')).toContainText('部门')
  expect(reads.some(url => url.includes('/tenant/departments'))).toBe(false)
  expect(writes).toEqual([])
})

test('automatic text filtering debounces typing and isolates old responses before the next query', async ({ page }) => {
  const clockStart = new Date('2030-01-01T00:00:00Z')
  await page.clock.install({ time: clockStart })
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, history: [historicalGrant()] })
  let release, started
  const blocked = new Promise(resolve => { release = resolve })
  const requested = new Promise(resolve => { started = resolve })
  await page.route('**/access_grants?**', async route => {
    if (new URL(route.request().url()).searchParams.get('table_search') !== 'old') return route.fallback()
    started(); await blocked
    await route.fulfill({ json: { data: [{ ...historicalGrant(), grant_count: 1,
      catalog_path: { ...tablePath, segments: [...schemaPath.segments, { term: 'table', kind: 'table', name: 'old_response' }] } }], total: 1 } })
  })
  await page.goto('/engines/2?tab=data-authorization')
  const panel = page.getByTestId('engine-source-grants'), list = panel.getByTestId('source-grant-list')
  const input = panel.getByTestId('source-grant-table-filter')
  await expect(list).toContainText('Outdoor reader')
  await page.clock.pauseAt(new Date(clockStart.getTime() + 60_000))
  try {
    await input.fill('old')
    await page.clock.runFor(300)
    await requested
    await input.fill('missing')
    const finished = page.waitForResponse(response => new URL(response.url()).searchParams.get('table_search') === 'old')
    release(); await finished
    await page.clock.runFor(100)
    await expect(list).not.toContainText('old_response')
    await input.fill('activities')
    await page.clock.runFor(299)
    expect(reads.some(url => new URL(url, browserTestOrigin('system')).searchParams.has('table_search'))).toBe(false)
    await page.clock.runFor(1)
    await expect(list).toContainText('activities')
    expect(reads.filter(url => new URL(url, browserTestOrigin('system')).searchParams.has('table_search'))).toHaveLength(1)
    // Switching views flushes pending text once instead of querying an old filter.
    await input.fill('missing')
    await page.getByTestId('authorization-workspace-tabs').getByText('全部授权记录', { exact: true }).click()
    await expect(panel.locator('.el-pagination')).toContainText('0')
    await page.clock.runFor(400)
    const historyReads = reads.filter(url => url.includes('/access_grants/history'))
    expect(historyReads).toHaveLength(1)
    expect(new URL(historyReads[0]).searchParams.get('table_search')).toBe('missing')
    expect(writes).toEqual([])
  } finally { release() }
})

test('unauthorized recipient type never loads candidates or issues grants', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page)
  await page.getByTestId('source-grant-recipient-type').click()
  await page.getByRole('option', { name: '部门', exact: true }).click()
  await expect(page.getByTestId('source-grant-form')).toContainText('读取此类接收方候选需要')
  await expect(page.getByTestId('source-grant-confirm')).toBeDisabled()
  expect(writes).toEqual([])
})

test('late signing facts cannot reopen confirmation after leaving the authorization workspace', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization'); await selectData(page); await grantDraft(page)
  let release, started
  const held = new Promise(resolve => { release = resolve }), arrived = new Promise(resolve => { started = resolve })
  await page.route('**/authorization-facts', async route => { started(); await held; await route.fallback() })
  try {
    await page.getByTestId('source-grant-confirm').click(); await arrived
    await page.evaluate(async () => (await import('/src/router/index.js')).default.push('/engines'))
    const response = page.waitForResponse(item => item.url().includes('/authorization-facts'))
    release(); await response
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    await expect(page.locator('.el-message-box')).toBeHidden()
    expect(writes).toEqual([])
  } finally { release() }
})


test('metadata withdrawal preserves the independent content Grant', async ({ page }) => {
  const metadata = { ...historicalGrant(), action: 'metadata_read', request_id: 'metadata-command' }
  const { writes } = await fixture(page, { allowed: grantPermissions, history: [metadata, historicalGrant()] })
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  const list = page.getByTestId('source-grant-list')
  await expect(list.getByTestId('account-grant-expand')).toHaveCount(2)
  const row = list.locator('.el-table__body tr').filter({ hasText: '仅查看元数据' }).first()
  await row.getByTestId('account-grant-expand').click()
  await page.getByTestId('account-grant-sources').getByTestId('source-grant-revoke').click()
  const revoke = page.getByRole('dialog', { name: '撤销授权', exact: true })
  await expect(revoke).toContainText('仅查看元数据')
  await revoke.getByTestId('source-grant-revoke-reason').fill('Withdraw only metadata')
  await revoke.getByTestId('source-grant-revoke-confirm').click()
  await expect(revoke).toBeHidden()
  expect(writes).toHaveLength(1)
  expect(writes[0].path).toContain('/metadata-command/revoke')
  await expect(list).toContainText('读取数据（含元数据）')
})

test('new PG authorization requires an explicit action and freezes metadata across retries', async ({ page }) => {
 const { writes } = await fixture(page, { allowed: grantPermissions, grantFailure: true })
 await page.goto('/engines/2?tab=data-authorization'); await selectData(page)
 const action = page.getByTestId('source-grant-action')
 await expect(action).toContainText('请选择权限类型')
 await page.getByTestId('source-grant-confirm').click()
 await expect(page.getByTestId('source-grant-form')).toContainText('请选择有效接收方和权限类型')
 expect(writes).toEqual([])
 await grantDraft(page, '仅查看元数据')
 await confirmGrant(page)
 await expect(page.getByTestId('source-grant-outcomes')).toContainText('仅查看元数据')
 expect(writes).toHaveLength(1)
 expect(writes[0].body.action).toBe('metadata_read')
 await confirmGrant(page)
 expect(writes).toHaveLength(2)
 expect(writes[1].body).toEqual(writes[0].body)
 await expect(page.getByTestId('engine-source-grants')).toContainText('已找回原命令的签发历史')
})


for(const [sourceType,term] of [['postgresql','schema'],['highgo','schema'],['mysql','database'],['tidb','database'],['oceanbase','database'],['mongodb','database']]) for(const recursive of [false,true]) test(`persistent ${sourceType} ${term} scope is explicit, recursive=${recursive} and never reads item identities`,async({page})=>{
 const {reads,writes}=await fixture(page,{allowed:grantPermissions,sourceType})
 await page.goto('/engines/2?tab=data-authorization')
 await openNewAuthorization(page)
 const picker=page.getByTestId('approval-resource-tree')
 await expect(picker.getByRole('treeitem',{name:'outdoor',exact:true})).toBeVisible()
 await picker.getByRole('treeitem',{name:'outdoor',exact:true}).getByRole('checkbox').locator('..').click()
 if(recursive) await page.getByTestId('authorization-node-recursive').getByRole('checkbox').locator('..').click()
 await expect(page.getByTestId('approval-basis-status')).toContainText('节点存在')
 await grantDraft(page)
 await page.getByTestId('source-grant-confirm').click()
 const confirmation=page.locator('.el-message-box')
 await expect(confirmation).toContainText('持续节点范围')
 await expect(confirmation).toContainText('以后新识别的数据项自动进入范围')
 await confirmation.getByRole('button',{name:'确定',exact:true}).click()
 await expect(page.getByTestId('source-grant-form')).toBeHidden()
 expect(writes).toHaveLength(1)
 expect(writes[0].body).toMatchObject({catalog_path:{...schemaPath,segments:[...rootPath.segments,{...schemaPath.segments[1],term}]},node_recursive:recursive,action:'read'})
 expect(writes[0].body).not.toHaveProperty('item_fingerprint')
 expect(writes[0].body).not.toHaveProperty('expected_boundary_hash')
 expect(reads.some(url=>/\/data-items(?:\?|$)|authorization-facts/.test(url))).toBe(false)
 expect(reads.some(url=>url.includes('/authorization-nodes/query'))).toBe(true)
 await expect(page.getByTestId('source-grant-list')).toContainText(recursive?'节点及后代数据项':'节点直属数据项')
})


for (const [sourceType, extension, format, reason, metadataOnly = true] of [
  ['nfs', 'gpkg', 'GeoPackage', '深度扫描'],
  ['minio', 'gpkg', 'GeoPackage', '仅支持 NFS 文件'],
  ['nfs', 'nc', 'NetCDF', '深度扫描'],
  ['nfs', 'gim', 'GIM', '深度扫描'],
  ['minio', 'gim', 'GIM', '仅支持 NFS 文件'],
  ['minio', 'glb', 'GLB', '深度扫描'],
  ['ftp', 'obj', 'OBJ', '配套文件'],
  ['ftp', 'glb', 'GLB', '不支持的扩展'],
  ['ftp', 'nc', 'NetCDF', '暂不支持此格式', false]
]) test(`${sourceType} ${format} metadata authorization cannot select content read`, async ({page}) => {
 const {writes}=await fixture(page,{allowed:grantPermissions,sourceType,ftp:extension,metadataOnly})
 await selectFTPModel(page,extension)
 await expect(page.getByTestId('approval-read-reason')).toContainText(reason)
 await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
 await expect(page.getByTestId('approval-basis-status')).toContainText('仅可授权查看元数据')
 await expect(page.getByTestId('source-grant-read-limit')).toContainText('所选数据项尚未确认可读取的内容范围')
 await page.getByTestId('source-grant-action').click()
 await expect(page.getByRole('option',{name:'读取数据（含元数据）',exact:true})).toHaveClass(/is-disabled/)
 await page.getByRole('option',{name:'仅查看元数据',exact:true}).click()
 await grantDraft(page,'仅查看元数据')
 await confirmGrant(page)
 expect(writes).toHaveLength(1)
 expect(writes[0].body.action).toBe('metadata_read')
 expect(writes[0].body.catalog_path.segments.at(-1).name).toBe(`model.${extension}`)
 expect(writes[0].body.metadata_target).toBeUndefined()
})


for (const sourceType of ['nfs','minio']) test(`${sourceType} whole Parquet metadata binds the DataItem root without content access`,async({page})=>{
 const {writes}=await fixture(page,{allowed:grantPermissions,sourceType,ftp:'parquet',metadataOnly:true,wholeMetadata:true})
 await selectFTPModel(page,'parquet')
 await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
 await grantDraft(page,'仅查看元数据');await confirmGrant(page)
 expect(writes).toHaveLength(1)
 expect(writes[0].body.action).toBe('metadata_read')
 expect(writes[0].body.catalog_path.segments.at(-1).term).toBe(sourceType==='minio'?'prefix':'directory')
 expect(writes[0].body.node_recursive).toBeUndefined()
})


test('one batch freezes item and two independent node recursion choices; cancelling writes nothing', async ({ page }, testInfo) => {
 const {writes}=await fixture(page,{allowed:grantPermissions})
 await page.goto('/engines/2?tab=data-authorization');await openNewAuthorization(page)
 const tree=page.getByTestId('approval-resource-tree'), targets=page.getByTestId('approval-targets')
 await resourceOption(tree,'outdoor').click()
 await resourceOption(tree,'授权验证 PostgreSQL').click()
 const rootRow=targets.getByRole('row').filter({hasText:'授权验证 PostgreSQL'})
 await expect(rootRow.getByRole('checkbox')).toBeDisabled()
 await expandSchema(tree)
 await resourceOption(tree,'activities').click()
 await expect(targets.getByTestId('approval-basis-status')).toHaveCount(3)
 await expect(targets.getByTestId('authorization-node-recursive')).toHaveCount(2)
 const schemaRow=targets.getByRole('row').filter({hasText:'outdoor'}).filter({has:page.getByTestId('authorization-node-recursive')})
 await expect(schemaRow.getByRole('checkbox')).not.toBeChecked()
 await expect(rootRow.getByRole('checkbox')).toBeChecked()
 await grantDraft(page);await confirmGrant(page,true)
 expect(writes).toEqual([])
 await page.screenshot({path:testInfo.outputPath('mixed-authorization-tree.png'),fullPage:true})
 await confirmGrant(page)
 expect(writes).toHaveLength(3)
 expect(writes.map(row=>row.body.catalog_path)).toEqual([schemaPath,rootPath,tablePath])
 expect(writes.map(row=>row.body.node_recursive)).toEqual([false,true,undefined])
 expect(writes[0].body.item_fingerprint).toBeUndefined()
 expect(writes[1].body.item_fingerprint).toBeUndefined()
 expect(writes[2].body.item_fingerprint).toMatch(/^[a-f0-9]{64}$/)
})


test('NFS authorization expands one directory without loading its 5234-item engine inventory', async ({ page }, testInfo) => {
  const hash = name => createHash('sha256').update(`2:${name}`).digest('hex')
  const rows = [{ engine_id: 2, item_fingerprint: hash('Models/model.gdb'), name: 'model.gdb', full_name: 'Models/model.gdb', item_type: 'file', ancestors: [{id:'1',name:'',node_type:'root'},{id:'2',name:'Models',node_type:'dir'},{id:'3',name:'model.gdb',node_type:'dir'}] },
    ...Array.from({length:5233},(_,i)=>({ engine_id:2,item_fingerprint:hash(`Other/${i}.csv`),name:`${i}.csv`,full_name:`Other/${i}.csv`,item_type:'file',ancestors:[{id:'1',name:'',node_type:'root'},{id:'99',name:'Other',node_type:'dir'}] }))]
  const { reads, writes } = await fixture(page,{allowed:grantPermissions,sourceType:'nfs',ftp:'gdb',identityRows:rows})
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await expect(resourceOption(tree,'Models')).toBeVisible()
  await expandSchema(tree,'Models')
  await expect(resourceOption(tree,'model.gdb')).toBeVisible()
  await expect(tree.getByRole('checkbox',{name:'model.gdb',exact:true})).toHaveCount(1)
  const queries = reads.filter(value=>new URL(value).pathname.endsWith('/data-items')).map(value=>new URL(value).searchParams)
  expect(queries).toHaveLength(2)
  expect(queries.map(q=>JSON.parse(q.get('parent')).segments.map(part=>part.name))).toEqual([[''],['','Models']])
  expect(queries.every(q=>q.get('page')==='1')).toBe(true)
  expect(writes).toEqual([])
  await page.screenshot({path:testInfo.outputPath('nfs-lazy-authorization-tree.png'),fullPage:true})
})


for (const sourceType of ['postgresql','nfs','minio']) test(`${sourceType} engine status polling does not reload the authorization tree`, async ({ page }) => {
  await page.clock.install()
  const { reads, writes } = await fixture(page, { allowed: grantPermissions, ...(sourceType === 'postgresql' ? {} : {sourceType, ftp:'glb'}) })
  let polls = 0
  page.on('request', request => { if (request.method() === 'GET' && new URL(request.url()).pathname.endsWith('/engines')) polls++ })
  await page.goto('/engines/2?tab=data-authorization'); await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree'), label = sourceType === 'postgresql' ? 'outdoor' : 'Models'
  await resourceOption(tree,label).click()
  await expect(tree.getByRole('checkbox',{name:label,exact:true})).toBeChecked()
  await expect(page.getByTestId('approval-basis-status')).toHaveCount(1)
  await expect(page.getByTestId('approval-basis-status')).toContainText('节点')
  const identityReads = () => reads.filter(url => /data-items|authorization-nodes|authorization-facts/.test(url))
  const baseline = identityReads().length, initialPolls = polls
  for (let round = 0; round < 2; round++) {
    const response = page.waitForResponse(response => new URL(response.url()).pathname.endsWith('/engines'))
    await page.clock.runFor(10000); await response
    await page.clock.runFor(1000)
    await expect(tree.getByRole('checkbox',{name:label,exact:true})).toBeChecked()
    expect(identityReads()).toHaveLength(baseline)
  }
  expect(polls).toBeGreaterThanOrEqual(initialPolls+2)
  expect(writes).toEqual([])
})


for (const [sourceType, root] of [['postgresql', rootPath], ['gaussdb', rootPath], ['highgo', rootPath], ['mysql', rootPath], ['tidb', rootPath], ['oceanbase', rootPath], ['mongodb', rootPath], ['nfs', ftpRootPath], ['ftp', ftpRootPath], ['hdfs', ftpRootPath], ['redis', rootPath], ['kafka', minioRootPath], ['elasticsearch', minioRootPath], ['minio', minioRootPath], ['rustfs', minioRootPath]]) {
  for (const [action, label] of [['metadata_read','仅查看元数据'],['read','读取数据（含元数据）']]) test(`entire engine issues one recursive ${action} node Grant for ${sourceType}`, async ({ page }) => {
    const { reads, writes } = await fixture(page, { allowed: grantPermissions, sourceType, ftp: ['postgresql','gaussdb','highgo','mysql','tidb','oceanbase','mongodb','redis'].includes(sourceType) ? '' : 'gpkg' })
    await page.goto('/engines/2?tab=data-authorization')
    await openNewAuthorization(page)
    await resourceOption(page.getByTestId('approval-resource-tree'), '授权验证 PostgreSQL').click()
    const targets = page.getByTestId('approval-targets')
    await expect(targets).toContainText('整个引擎（含以后新增的数据项）')
    await expect(targets.getByRole('checkbox')).toBeChecked()
    await expect(targets.getByRole('checkbox')).toBeDisabled()
    await grantDraft(page, label)
    await confirmGrant(page)
    expect(writes).toHaveLength(1)
    expect(writes[0].body).toMatchObject({catalog_path: root, node_recursive: true, action})
    expect(writes[0].body.item_fingerprint).toBeUndefined()
    await expect(page.getByTestId('source-grant-table-filter')).toHaveValue('')
    await expect(page.getByTestId('source-grant-list').getByTestId('account-grant-expand')).toHaveCount(1)
    expect(reads.filter(url => url.includes('/authorization-facts'))).toEqual([])
  })
}

for (const recursive of [false,true]) for (const action of ['metadata_read','read']) test(`MinIO one bucket Grant ${action} recursive=${recursive} does not expand into items`,async({page})=>{
 const {reads,writes}=await fixture(page,{allowed:grantPermissions,sourceType:'minio',ftp:'gpkg',metadataOnly:true})
 await page.goto('/engines/2?tab=data-authorization');await openNewAuthorization(page)
 const tree=page.getByTestId('approval-resource-tree'), targets=page.getByTestId('approval-targets')
 await resourceOption(tree,'Models').click()
 await expect(targets.locator('.el-table__body tr.el-table__row')).toHaveCount(1)
 await expect(targets).toContainText('持续节点范围')
 if(recursive) await targets.getByTestId('authorization-node-recursive').check()
 expect(reads.filter(url=>url.includes('/authorization-facts'))).toEqual([])
 const itemQueries=reads.filter(url=>new URL(url).pathname.endsWith('/data-items')).map(url=>new URL(url).searchParams)
 expect(itemQueries).toHaveLength(1)
 expect(JSON.parse(itemQueries[0].get('parent'))).toEqual(minioRootPath)
 expect(itemQueries[0].get('page')).toBe('1')
 await page.getByTestId('source-grant-action').click()
 await expect(page.getByRole('option',{name:'读取数据（含元数据）',exact:true})).not.toHaveClass(/is-disabled/)
 await page.getByRole('option',{name:action==='read'?'读取数据（含元数据）':'仅查看元数据',exact:true}).click()
 await grantDraft(page,action==='read'?'读取数据（含元数据）':'仅查看元数据');await confirmGrant(page)
 expect(writes).toHaveLength(1)
 expect(writes[0].body.catalog_path).toEqual(minioBucketPath)
 expect(writes[0].body.node_recursive).toBe(recursive)
 expect(writes[0].body.action).toBe(action)
 expect(writes[0].body.item_fingerprint).toBeUndefined()
 expect(writes[0].body.expected_boundary_hash).toBeUndefined()
})


test('MinIO prefix and exact item can share a batch without upgrading metadata-only items',async({page})=>{
 const {writes}=await fixture(page,{allowed:grantPermissions,sourceType:'minio',ftp:'gpkg',metadataOnly:true})
 const prefix={...minioBucketPath,segments:[...minioBucketPath.segments,{term:'prefix',kind:'prefix',name:'sub'}]}
 await page.route('**/system/engines/2/authorization-nodes/query',route=>{
  const q=route.request().postDataJSON(),children=q.target.segments.length===1?[minioBucketPath]:q.target.segments.length===2?[prefix]:[]
  return route.fulfill({json:{parent:{tenant_id:2,target:q.target,exists:true},nodes:children.map(target=>({tenant_id:2,target,exists:true})),total:children.length,page:q.page,page_size:q.page_size}})
 })
 await page.goto('/engines/2?tab=data-authorization');await openNewAuthorization(page)
 const tree=page.getByTestId('approval-resource-tree')
 // Lazy rows can be mounted while an ancestor still clips them during expansion.
 await expect(tree.locator('.el-collapse-transition-enter-active')).toHaveCount(0)
 await expandSchema(tree,'Models')
 const prefixCheckbox=tree.getByRole('checkbox',{name:'sub',exact:true})
 const prefixLabel=tree.locator('label.el-checkbox[aria-label="sub"]')
 await expect(prefixLabel).toBeVisible()
 await expect(tree.locator('.el-collapse-transition-enter-active')).toHaveCount(0)
 await prefixLabel.click()
 await expect(prefixCheckbox).toBeChecked()
 await expect(page.getByTestId('approval-targets').locator('.el-table__body tr.el-table__row')).toHaveCount(1)
 await page.getByTestId('source-grant-action').click()
 await expect(page.getByRole('option',{name:'读取数据（含元数据）',exact:true})).not.toHaveClass(/is-disabled/)
 await page.getByRole('option',{name:'读取数据（含元数据）',exact:true}).click()
 // An explicitly added metadata-only item still constrains a mixed batch.
 await tree.getByRole('textbox').fill('model.gpkg');await resourceOption(tree,'model.gpkg').click()
 await expect(page.getByTestId('approval-targets').locator('.el-table__body tr.el-table__row')).toHaveCount(2)
 const targets = page.getByTestId('approval-targets')
 const limited = targets.getByRole('row').filter({hasText:'model.gpkg'})
 await expect(limited).toContainText('仅可授权查看元数据')
 await expect(targets.getByRole('row').filter({hasText:'sub'})).not.toContainText('仅可授权查看元数据')
 await expect(page.getByTestId('source-grant-read-limit')).toContainText('请先移除标记为“仅可授权查看元数据”的 1 项')
 await expect(page.getByTestId('source-grant-action')).not.toContainText('读取数据（含元数据）')
 await page.getByTestId('source-grant-action').click()
 await expect(page.getByRole('option',{name:'读取数据（含元数据）',exact:true})).toHaveClass(/is-disabled/)
 await page.getByRole('option',{name:'仅查看元数据',exact:true}).click()
 await limited.getByRole('button',{name:'移除'}).click()
 await expect(targets.getByRole('row').filter({hasText:'sub'})).toHaveCount(1)
 await expect(page.getByTestId('source-grant-read-limit')).toHaveCount(0)
 await selectGrantOption(page, page.getByTestId('source-grant-action'), '读取数据（含元数据）')
 expect(writes).toEqual([])
})

test('English metadata-only notice explains why read is disabled on a narrow screen', async ({page}) => {
  const {writes} = await fixture(page,{allowed:grantPermissions,ftp:'nc',sourceType:'nfs',metadataOnly:true,language:'en'})
  await page.setViewportSize({width:390,height:844})
  await selectFTPModel(page,'nc')
  await expect(page.getByTestId('approval-basis-status')).toContainText('Metadata grants only')
  await expect(page.getByTestId('approval-read-reason')).toContainText('Run a deep scan')
  const notice = page.getByTestId('source-grant-read-limit')
  await expect(notice).toContainText('The scope of readable content has not been confirmed')
  const bounds = await notice.boundingBox()
  expect(bounds.x).toBeGreaterThanOrEqual(0)
  expect(bounds.x + bounds.width).toBeLessThanOrEqual(390)
  expect(await notice.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
  expect(writes).toEqual([])
})

for (const format of ['csv','geojson']) test(`RustFS ${format} allows an explicit exact object read without a bucket scope`,async({page})=>{
 const {writes}=await fixture(page,{allowed:grantPermissions,ftp:format,sourceType:'rustfs'})
 await selectFTPModel(page,format)
 await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
 await grantDraft(page)
 await confirmGrant(page)
 await expect(page.getByTestId('engine-source-grants')).toContainText('访问授权已签发')
 expect(writes).toHaveLength(1)
 expect(writes[0].body).toMatchObject({catalog_path:minioObjectPath(`model.${format}`),action:'read',expected_boundary_hash:'c'.repeat(64),recipient_id:'33'})
 expect(writes[0].body.node_recursive).toBeUndefined()
 expect(writes[0].body.file_composition).toBeUndefined()
})
test('RustFS metadata-only object cannot elevate to content read',async({page})=>{
 const {writes}=await fixture(page,{allowed:grantPermissions,ftp:'csv',sourceType:'rustfs',metadataOnly:true})
 await selectFTPModel(page,'csv')
 await page.getByTestId('source-grant-action').click()
 await expect(page.getByRole('option',{name:'读取数据（含元数据）',exact:true})).toHaveAttribute('aria-disabled','true')
 expect(writes).toEqual([])
})

test('NFS create issues only a time-bound personal direct directory Grant', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, sourceType: 'nfs', ftp: 'gpkg' })
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  await resourceOption(page.getByTestId('approval-resource-tree'), 'Models').click()
  const action = page.getByTestId('source-grant-action')
  const create = page.getByRole('option', { name: '新建文件（仅直属目录，不含读取）', exact: true })
  const recursive = page.getByTestId('authorization-node-recursive')
  await recursive.check()
  await action.click()
  await expect(page.getByRole('option', { name: '仅查看元数据', exact: true })).toBeVisible()
  await expect(create).toHaveCount(0)
  await page.keyboard.press('Escape')
  await recursive.uncheck()
  await action.click()
  await create.click()
  await expect(page.getByTestId('source-grant-expiry')).toContainText('指定到期时间')
  const form = page.getByTestId('source-grant-form')
  await form.locator('.iam-member-select__member').click()
  await page.getByRole('option').filter({ hasText: 'Outdoor reader' }).click()
  const date = form.locator('.el-date-editor input')
  await date.fill('2099-01-01 00:00:00')
  await date.press('Enter')
  await date.press('Tab')
  await page.getByTestId('source-grant-reason').fill('Create new workflow results')
  await confirmGrant(page)
  expect(writes).toHaveLength(1)
  expect(writes[0].body).toMatchObject({ action: 'create', recipient_type: 'user', expiry_mode: 'at_time',
    catalog_path: ftpDirectoryPath, node_recursive: false, expires_at: expect.any(String) })
})

for (const [action, label, digest] of [['read', '读取数据（含元数据）', 'd'], ['metadata_read', '仅查看元数据', 'c']]) {
  test(`Redis keyspace issues the confirmed ${action} boundary`, async ({ page }) => {
    const name = 'keyspace', fingerprint = createHash('sha256').update('2:' + name).digest('hex')
    const target = { ...rootPath, segments: [...rootPath.segments, {term:'keyspace',kind:'keyspace',name}] }
    const {writes} = await fixture(page, {allowed:grantPermissions, sourceType:'redis', identityRows:[
      {engine_id:'2',item_type:'keyspace',name,full_name:name,item_fingerprint:fingerprint,ancestors:[{id:'1',name:'',node_type:'server'}]}
    ]})
    await page.route('**/authorization-facts', async route => {
      expect(new URL(route.request().url()).pathname.split('/').at(-2)).toBe(fingerprint)
      await route.fulfill({ json: {schema_version:'meta.data_item_authorization_facts/v1', engine_id:2, item_type:'keyspace',
        full_name:name,item_fingerprint:fingerprint,basis_state:'complete',boundary_hash:'c'.repeat(64),
        boundary:{layout:'single',metadata_target:{target,layout:'single',data_type:'key_value',format:'',composition_digest:'a'.repeat(64)}},
        keyspace_read:{item_fingerprint:fingerprint,boundary_hash:'d'.repeat(64),native_target:target}} })
    })
    await page.goto('/engines/2?tab=data-authorization')
    await openNewAuthorization(page)
    await resourceOption(page.getByTestId('approval-resource-tree'),name).click()
    await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
    await grantDraft(page,label)
    await confirmGrant(page)
    expect(writes).toHaveLength(1)
    expect(writes[0].body).toMatchObject({catalog_path:target,item_fingerprint:fingerprint,action,expected_boundary_hash:digest.repeat(64)})
    expect(writes[0].body.node_recursive).toBeUndefined()
  })
  for (const [sourceType, term, dataType] of [['elasticsearch', 'index', 'table'], ['kafka', 'topic', 'unknown']]) {
    test(`${sourceType} dotted ${term} issues the confirmed ${action} boundary`, async ({ page }) => {
      const name = 'orders.v1', fingerprint = createHash('sha256').update('2:' + name).digest('hex')
      const target = { ...minioRootPath, segments: [...minioRootPath.segments, {term,kind:term,name}] }
      const {writes} = await fixture(page, {allowed:grantPermissions, sourceType, identityRows:[
        {engine_id:'2',item_type:term,name,full_name:name,item_fingerprint:fingerprint,ancestors:[{id:'1',name:'',node_type:'service'}]}
      ]})
      await page.route('**/authorization-facts', async route => {
        expect(new URL(route.request().url()).pathname.split('/').at(-2)).toBe(fingerprint)
        await route.fulfill({ json: {schema_version:'meta.data_item_authorization_facts/v1', engine_id:2, item_type:term,
          full_name:name,item_fingerprint:fingerprint,basis_state:'complete',boundary_hash:'c'.repeat(64),
          boundary:{layout:'single',metadata_target:{target,layout:'single',data_type:dataType,format:'',composition_digest:'a'.repeat(64)}},
          [term + '_read']:{item_fingerprint:fingerprint,boundary_hash:'d'.repeat(64),native_target:target}} })
      })
      await page.goto('/engines/2?tab=data-authorization')
      await openNewAuthorization(page)
      await resourceOption(page.getByTestId('approval-resource-tree'),name).click()
      await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
      await grantDraft(page,label)
      await confirmGrant(page)
      expect(writes).toHaveLength(1)
      expect(writes[0].body).toMatchObject({catalog_path:target,item_fingerprint:fingerprint,action,expected_boundary_hash:digest.repeat(64)})
      expect(writes[0].body.node_recursive).toBeUndefined()
    })
  }
  for (const [sourceType, format] of [['hdfs','csv'], ['ftp','csv'], ['ftp','json'], ['ftp','parquet']]) test(`${sourceType} ${format} exact file uses the confirmed ${action} boundary`, async ({ page }) => {
    const { writes } = await fixture(page, { allowed: grantPermissions, ftp: format, sourceType, metadataOnly: true })
    await selectFTPModel(page, format)
    await expect(page.getByTestId('approval-basis-status')).toContainText('基础识别完整')
    await grantDraft(page, label)
    await confirmGrant(page)
    await expect(page.getByTestId('engine-source-grants')).toContainText('访问授权已签发')
    expect(writes).toHaveLength(1)
    expect(writes[0].body).toMatchObject({ catalog_path: ftpFilePath(`model.${format}`), action, expected_boundary_hash: digest.repeat(64) })
    expect(writes[0].body.node_recursive).toBeUndefined()
  })
}


const writePermissions = [...grantPermissions, 'system.engine_access_grant.approve', 'iam.department.read']
async function tableDraft(page, choices, department = false) {
  const form = page.getByTestId('source-grant-form')
  const options = form.getByTestId('table-grant-actions')
  await expect(options.getByRole('checkbox')).toHaveCount(4)
  for (const choice of choices) {
    await options.getByText(choice, { exact: true }).click()
    await expect(options.getByRole('checkbox', { name: choice, exact: true })).toBeChecked()
  }
  if (department) {
    await selectGrantOption(page, form.getByTestId('source-grant-recipient-type'), '部门')
    await selectGrantOption(page, form.getByTestId('source-grant-recipient'), 'Outdoor department · 33')
  } else {
    await selectGrantOption(page, form.locator('.iam-member-select__member'), 'Outdoor reader 用户账号 outdoor', 'Outdoor reader (outdoor)')
  }
  await selectGrantOption(page, form.getByTestId('source-grant-expiry'), '长期有效，直到撤销')
  await page.getByTestId('source-grant-reason').fill('Table maintenance')
}

test('table grants confirm drop of others’ tables before issuing any selected action', async ({page}) => {
  const {writes}=await fixture(page,{allowed:writePermissions})
  await page.goto('/engines/2?tab=data-authorization')
  await selectData(page)
  await tableDraft(page,['查看元数据','读取','创建','修改'])
  const dialog=page.getByRole('dialog', { name: '授予访问权限' }).filter({ hasText: '他人创建的表' })
  await page.getByTestId('source-grant-confirm').click()
  await expect(dialog).toContainText('删除整张表')
  await expect(dialog).not.toContainText('新建表')
  await dialog.getByRole('button',{name:'取消'}).click()
  expect(writes).toEqual([])
  await page.getByTestId('source-grant-confirm').click()
  await dialog.getByRole('button',{name:'确认授予删表权限'}).click()
  await expect.poll(()=>writes.length).toBe(7)
  expect(writes.map(w=>w.body.action)).toEqual(['read','insert','update','delete','overwrite','alter_schema','drop'])
  expect(new Set(writes.map(w=>w.body.request_id)).size).toBe(7)
  for (const {body} of writes) {
    expect(body.catalog_path).toEqual(tablePath)
    expect(body.confirm_drop_grant).toBe(body.action==='drop'?true:undefined)
  }
})

test('table grants on MySQL database permit department structure changes and retry only unresolved actions', async ({page})=>{
  const {writes}=await fixture(page,{allowed:writePermissions,sourceType:'mysql',grantFailure:true})
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  await resourceOption(page.getByTestId('approval-resource-tree'),'outdoor').click()
  await tableDraft(page,['创建'],true)
  for (const n of [3,4]) {
    await page.getByTestId('source-grant-confirm').click()
    const dialog=page.getByRole('dialog', { name: '授予访问权限' }).filter({ hasText: '他人创建的表' })
    await expect(dialog).toContainText('新建表')
    await dialog.getByRole('button',{name:'确认授予删表权限'}).click()
    await expect.poll(()=>writes.length).toBe(n)
    if(n===3) await expect(page.getByTestId('source-grant-confirm')).toContainText('重试')
  }
  expect(writes.map(w=>w.body.action)).toEqual(['create','alter_schema','drop','create'])
  expect(writes[0].body).toEqual(writes[3].body)
  for (const {body} of writes) expect(body).toMatchObject({recipient_type:'department',node_recursive:true,expiry_mode:'until_revoked'})
})

test('table grants write alone does not allow dropping tables', async ({page})=>{
  const {writes}=await fixture(page,{allowed:writePermissions})
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  await resourceOption(page.getByTestId('approval-resource-tree'),'授权验证 PostgreSQL').click()
  await tableDraft(page,['修改'])
  await confirmGrant(page)
  await expect.poll(()=>writes.length).toBe(4)
  expect(writes.map(w=>w.body.action)).toEqual(['insert','update','delete','overwrite'])
  for(const {body} of writes) expect(body).toMatchObject({catalog_path:rootPath,node_recursive:true})
})

test('table grants check a precise user target and retain other sources after withdrawal',async ({page})=>{
  const history=['user','department'].map(type=>({...historicalGrant(type),action:'drop'}))
  const {reads,writes}=await fixture(page,{allowed:writePermissions,history,organizationMember:true})
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  await page.locator('.resource-tree-select__toggle').click()
  const panel=page.locator('.resource-tree-select__panel')
  await panel.getByRole('treeitem',{name:'outdoor',exact:true}).locator('.el-tree-node__expand-icon').first().click()
  await panel.getByRole('treeitem',{name:'activities',exact:true}).click()
  await page.getByTestId('inspect-writes').click()
  await expect(page.getByTestId('effective-result')).toContainText('有效创建和修改')
  const last=()=>reads.filter(url=>url.includes('effective_write=true')).at(-1)
  expect(JSON.parse(new URL(last()).searchParams.get('catalog_path'))).toEqual(tablePath)
  await page.getByTestId('account-grant-expand').click()
  await page.getByTestId('source-grant-revoke').first().click()
  await expect(page.getByTestId('remaining-write-sources')).toContainText('1 个其他来源')
  await page.getByTestId('source-grant-revoke-reason').fill('Revoke personal permission')
  await page.getByTestId('source-grant-revoke-confirm').click()
  await expect.poll(()=>reads.filter(url=>url.includes('effective_write=true')).length).toBe(2)
  await expect(page.getByTestId('source-grant-list')).toContainText('删除整张表')
  expect(writes).toHaveLength(1)
})

test('table grants withdraw creator maintenance without withdrawing the same manual permission', async ({ page }) => {
  const history = [
    { ...historicalGrant(), action: 'drop', request_id: 'creator', approval_mode: 'table_creator' },
    { ...historicalGrant(), action: 'drop', request_id: 'manual', approval_mode: 'independent' }
  ]
  const { reads, writes } = await fixture(page, { allowed: writePermissions, history })
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  await page.locator('.resource-tree-select__toggle').click()
  const panel = page.locator('.resource-tree-select__panel')
  await panel.getByRole('treeitem', { name: 'outdoor', exact: true }).locator('.el-tree-node__expand-icon').first().click()
  await panel.getByRole('treeitem', { name: 'activities', exact: true }).click()
  await page.getByTestId('inspect-writes').click()
  await page.getByTestId('account-grant-expand').click()
  const sources = page.getByTestId('account-grant-sources')
  await sources.getByRole('row').filter({ hasText: '建表人自动授权' }).getByTestId('source-grant-revoke').click()
  await expect(page.getByTestId('remaining-write-sources')).toContainText('1 个其他来源')
  await page.getByTestId('source-grant-revoke-reason').fill('Withdraw creator maintenance only')
  await page.getByTestId('source-grant-revoke-confirm').click()
  await expect.poll(() => reads.filter(url => url.includes('effective_write=true')).length).toBe(2)
  expect(writes).toHaveLength(1)
  expect(writes[0].path).toContain('/creator/revoke')
  await expect(page.getByTestId('source-grant-list')).toContainText('删除整张表')
})

test('table grants distinguish failed scope inspection from an empty result without issuing commands', async ({ page }) => {
  const { reads, writes } = await fixture(page, { allowed: grantPermissions })
  await page.goto('/engines/2?tab=data-authorization')
  await selectAccountFilter(page)
  await page.locator('.resource-tree-select__toggle').click()
  await page.locator('.resource-tree-select__panel').getByRole('treeitem', { name: 'outdoor', exact: true }).click()
  await page.route('**/access_grants?*effective_write=true*', route => route.fulfill({
    status: 503, json: { error: '目标暂不可用' }
  }), { times: 1 })
  await page.getByTestId('inspect-writes').click()
  const result = page.getByTestId('effective-result')
  await expect(result).toContainText('暂时无法核验')
  await expect(page.getByTestId('source-grant-list')).not.toContainText('未匹配有效')
  await page.getByTestId('engine-source-grants').getByRole('button', { name: '刷新', exact: true }).click()
  await expect(result).toContainText('未匹配有效')
  const query = new URL(reads.find(url => url.includes('effective_write=true'))).searchParams
  expect(JSON.parse(query.get('catalog_path'))).toEqual(schemaPath)
  expect(writes).toEqual([])
})

test('service source grants revoke only the confirmed revision and preserve the other service', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: [...permissions, 'system.engine_access_grant.revoke', 'service.definition.read', 'meta.catalog.read'] })
  const revision = '68d7a5a0-32c8-43fc-bb12-2f5aee8e687c'
  const fingerprint = createHash('sha256').update('2:outdoor.activities').digest('hex')
  const base = { engine_id: 2, item_id: 53, source_name: 'outdoor.activities', item_fingerprint: fingerprint,
    service_id: 13, revision, issuer_id: '31', issued_at: '2026-01-01T00:00:00Z', service_type: 'map' }
  const endpoint = '**/api/v1/system/engines/2/access_grants/service-sources'
  const requests = []
  await page.route('**/api/v1/meta/items/by-catalog-path?**', route => {
    expect(new URL(route.request().url()).searchParams.get('catalog_path')).toBe('outdoor.activities')
    return route.fulfill({ json: { engine_id: 2, id: 53, fingerprint } })
  })
  await page.route(endpoint + '?item_id=53', route => route.fulfill({ json: [
    base, { ...base, revoked_at: null, reason: null, revoked_by: null, revision: revision.replace('68d7', '78d7'), service_type: 'query' },
    { ...base, revoked_at: null, reason: null, revoked_by: null, revision: revision.replace('68d7', '88d7'), expires_at: '2026-01-02T00:00:00Z' }
  ] }))
  await page.route('**/api/v1/service/management/map/13', route => route.fulfill({ json: { initial_principal: '32' } }))
  await page.route(endpoint + '/' + revision + '/revoke', route => {
    requests.push([route.request().method(), route.request().postDataJSON()])
    Object.assign(base, { revoked_at: '2026-01-02T00:00:00Z', revoked_by: '3', reason: '原版本停用' })
    return route.fulfill({ status: 204 })
  })
  await page.goto('/engines/2?tab=data-authorization')
  await page.getByTestId('service-source-tab').click()
  const panel = page.getByTestId('service-sources')
  await panel.locator('.resource-tree-select__toggle').click()
  const tree = page.locator('.resource-tree-select__panel')
  await tree.getByRole('treeitem', { name: 'outdoor', exact: true }).locator('.el-tree-node__expand-icon').first().click()
  await tree.getByRole('treeitem', { name: 'activities', exact: true }).click()
  const first = panel.locator('tbody tr').filter({ hasText: revision }).first()
  await expect(first).toContainText('地图服务')
  await first.getByText('查看当前负责人').click()
  await expect(first).toContainText('账号 ID 32')
  await expect(panel.getByText('已到期')).toBeVisible()
  await first.getByText('撤销', { exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '撤销来源授权' })
  await expect(dialog).toContainText(revision)
  const confirm = dialog.getByRole('button', { name: '撤销来源授权' })
  await expect(confirm).toBeDisabled()
  await dialog.locator('textarea').fill(' 原版本停用 ')
  await confirm.click()
  await expect(first).toContainText('已撤销')
  await expect(panel.getByText('已签发', { exact: true })).toHaveCount(1)
  await expect(panel.locator('tbody tr').filter({ hasText: '查询服务' })).toContainText('已签发')
  await expect(first).toContainText('原版本停用')
  await expect(first.getByRole('button', { name: '撤销', exact: true })).toHaveCount(0)
  expect(requests).toEqual([['POST', { reason: '原版本停用' }]])
  expect(writes).toEqual([])
})

test('service source grants ignore stale item responses and require separate revocation permission', async ({ page }) => {
  await fixture(page)
  let finish, received
  const pending = new Promise(resolve => { finish = resolve })
  const started = new Promise(resolve => { received = resolve })
  await page.route('**/api/v1/system/engines/2/access_grants/service-sources?**', async route => {
    const id = Number(new URL(route.request().url()).searchParams.get('item_id'))
    if (id === 53) { received(); await pending }
    return route.fulfill({ json: [{ engine_id: 2, item_id: id, service_type: 'map', service_id: id, issuer_id: '31',
      revision: '68d7a5a0-32c8-43fc-bb12-2f5aee8e687c', issued_at: '2026-01-01T00:00:00Z', source_name: 'table_' + id }] })
  })
  await page.goto('/engines/2?tab=data-authorization')
  await page.getByTestId('service-source-tab').click()
  const panel = page.getByTestId('service-sources')
  const item = panel.getByTestId('service-source-item')
  await item.fill('53'); await item.press('Enter')
  await started
  await item.fill('54'); await item.press('Enter')
  await expect(panel).toContainText('table_54')
  const done = page.waitForResponse(r => r.url().endsWith('service-sources?item_id=53'))
  finish()
  await (await done).finished()
  await expect(panel).not.toContainText('table_53')
  await expect(panel.getByRole('button', { name: '撤销', exact: true })).toHaveCount(0)
})

test('NFS service source grants reject a mismatched workspace identity before listing revisions', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: [...permissions, 'meta.catalog.read'], sourceType: 'nfs', ftp: 'smwu' })
  const fingerprint = createHash('sha256').update('2:Models/model.smwu').digest('hex')
  let match = false
  const reads = []
  await page.route('**/api/v1/meta/items/by-catalog-path?**', route => {
    expect(new URL(route.request().url()).searchParams.get('catalog_path')).toBe('Models/model.smwu')
    return route.fulfill({ json: { id: 49580, engine_id: 2, fingerprint: match ? fingerprint : 'a'.repeat(64) } })
  })
  await page.route('**/api/v1/system/engines/2/access_grants/service-sources?**', route => {
    reads.push(new URL(route.request().url()).search)
    return route.fulfill({ json: [] })
  })
  await page.goto('/engines/2?tab=data-authorization')
  await page.getByTestId('service-source-tab').click()
  const panel = page.getByTestId('service-sources')
  await expect(panel).toContainText('SMWU 工作空间')
  await panel.locator('.resource-tree-select__toggle').click()
  const tree = page.locator('.resource-tree-select__panel')
  await tree.getByRole('treeitem', { name: 'Models', exact: true }).locator('.el-tree-node__expand-icon').first().click()
  await tree.getByRole('treeitem', { name: 'model.smwu', exact: true }).click()
  await expect(panel).toContainText('无法核对所选数据项')
  expect(reads).toEqual([])
  match = true
  await panel.getByRole('button', { name: '查询', exact: true }).click()
  await expect(panel).toContainText('此数据项没有服务来源授权记录')
  expect(reads).toEqual(['?item_id=49580'])
  expect(writes).toEqual([])
})

test('Git version scope defaults to current and requires explicit history selection', async ({ page }) => {
  const { writes } = await fixture(page, { allowed: grantPermissions, sourceType: 'git', identityRows: [] })
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  await resourceOption(page.getByTestId('approval-resource-tree'), '授权验证 PostgreSQL').click()
  await grantDraft(page)
  const controls = page.getByTestId('source-grant-version')
  await expect(controls.getByRole('radio', { name: '仅当前版本' })).toBeChecked()
  await controls.getByText('当前及历史版本').click()
  await page.getByTestId('source-grant-confirm').click()
  const dialog = page.getByRole('dialog').filter({ hasText: '即将授予 Outdoor reader' })
  await expect(dialog).toContainText('当前及历史版本')
  await dialog.getByRole('button', { name: '确定', exact: true }).click()
  await expect.poll(() => writes.length).toBe(1)
  expect(writes[0].body).toMatchObject({ version_scope: 'history', action: 'read', node_recursive: true, catalog_path: minioRootPath })
  await expect(page.getByTestId('source-grant-list')).toContainText('当前及历史版本')
})

test('Git history grant locates the issued branch and excludes a same-name tag', async ({ page }) => {
  const branch = { ...minioRootPath, segments: [...minioRootPath.segments,
    { term: 'namespace', kind: 'namespace', name: 'team' },
    { term: 'repository', kind: 'repository', name: 'repo' },
    { term: 'ref', kind: 'branch', name: 'main' }] }
  const tag = { ...branch, segments: [...branch.segments.slice(0, -1), { term: 'ref', kind: 'tag', name: 'main' }] }
  const { writes, reads } = await fixture(page, { allowed: grantPermissions, sourceType: 'git', identityRows: [],
    history: [{ ...historicalGrant(), catalog_path: tag, node_recursive: false }] })
  await page.route('**/authorization-nodes/query', async route => {
    const { target, page, page_size } = route.request().postDataJSON()
    const fact = path => ({ tenant_id: 2, target: path, exists: true })
    const depth = target.segments.length
    const nodes = depth < branch.segments.length ? [fact({ ...branch, segments: branch.segments.slice(0, depth + 1) })] : []
    await route.fulfill({ json: { parent: fact(target), nodes, total: nodes.length, page, page_size } })
  })
  await page.goto('/engines/2?tab=data-authorization')
  await openNewAuthorization(page)
  const tree = page.getByTestId('approval-resource-tree')
  await expandSchema(tree, 'team')
  await expandSchema(tree, 'repo')
  await resourceOption(tree, 'branch:main').click()
  await grantDraft(page)
  await page.getByTestId('source-grant-version').getByText('当前及历史版本').click()
  await confirmGrant(page)
  expect(writes[0].body).toMatchObject({ version_scope: 'history', node_recursive: false, catalog_path: branch })
  const list = page.getByTestId('source-grant-list')
  await expect(list).toContainText('当前及历史版本', { timeout: 4000 })
  await expect(list).toContainText('team / repo / branch:main')
  await expect(list).not.toContainText('tag:main')
  const query = new URL(reads.filter(url => url.includes('/access_grants?')).at(-1)).searchParams
  expect(JSON.parse(query.get('catalog_path'))).toEqual(branch)
  expect(query.has('table_search')).toBe(false)
})

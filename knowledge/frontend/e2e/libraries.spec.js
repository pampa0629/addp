import { test, expect } from '@playwright/test'

const root = '/api/v1/knowledge/libraries'
const source = root + '/9007199254740993/engines/4/items/7'
const textSource = root + '/9007199254740993/engines/4/items/9'
const revision = '748b7c09-a521-4412-b21a-b3ecd4822f24'
const secondRevision = '1f7b2c3d-4e5f-4678-9abc-def012345678'
const textRevision = '2f7b2c3d-4e5f-4678-9abc-def012345678'
const generation = source + '/generations/' + revision
const textGeneration = textSource + '/text-generations/' + textRevision
const read = 'knowledge.library.read', create = 'knowledge.library.create', meta = 'meta.catalog.read'
const button = (page, name) => {
  const buttons = page.getByRole('button', { name, exact: true })
  return name === '检索' ? buttons.last() : buttons
}

async function visit(page, permissions, lang = 'zh-cn', format = 'pdf', membership = '23') {
  const state = { unexpected: [], calls: [], searchPayloads: [], previewRefs: [], sourceRequests: [], denied: false, previewDenied: false, previewBareDenied: false, previewUnavailable: false, searchDenied: false, sourceDenied: false, down: false, engineDown: false }
  const context = { type: 'tenant', tenant_id: '3', tenant_membership_id: membership }
  const rows = [{ id: '2', name: '水利工程档案' }]
  let linked = false
  state.setLinked = value => { linked = value }
  const locator = 'addp://engine/4/path/business/manual.pdf?type=object&item_id=7'
  const textLocator = 'addp://engine/4/path/business/manual.md?type=object&item_id=9'
  const plainTextLocator = 'addp://engine/4/path/business/manual.txt?type=object&item_id=9'
  const secondLocator = 'addp://engine/4/path/business/design.pdf?type=object&item_id=8'
  const minioLocator = 'addp://engine/5/path/business/minio.pdf?type=object&item_id=17'
  const nfsLocator = 'addp://engine/6/path/business/nfs.pdf?type=file&item_id=27'
  const s3Locator = 'addp://engine/9/path/business/s3.pdf?type=object&item_id=37'
  const hdfsLocator = 'addp://engine/10/path/business/hdfs.pdf?type=file&item_id=47'
  const ftpLocator = 'addp://engine/11/path/business/ftp.pdf?type=file&item_id=57'
  const tree = 'addp://engine/4/path/?type=root&node_id=2'
  const minioTree = 'addp://engine/5/path/?type=bucket&node_id=5'
  const nfsTree = 'addp://engine/6/path/?type=root&node_id=6'
  const s3Tree = 'addp://engine/9/path/?type=bucket&node_id=9'
  const hdfsTree = 'addp://engine/10/path/?type=root&node_id=10'
  const ftpTree = 'addp://engine/11/path/?type=root&node_id=11'
  const objectCapabilities = {
    schema_version: 'engine.capabilities/v1', engine_family: 'object',
    storage: {
      catalog_model: { path_version: 'catalog.path/v1', root_term: 'bucket' },
      catalog: { supported: true, real_time: true },
      store: { stream_read: true, range_read: true },
      semantics: ['bucket', 'object', 'stream_read', 'range_read']
    }
  }
  const fileCapabilities = {
    schema_version: 'engine.capabilities/v1', engine_family: 'file',
    storage: {
      catalog_model: { path_version: 'catalog.path/v1', root_term: 'root' },
      catalog: { supported: true, real_time: true },
      store: { stream_read: true, range_read: true },
      semantics: ['root', 'file', 'stream_read', 'range_read']
    }
  }
  const tabularCapabilities = {
    schema_version: 'engine.capabilities/v1', engine_family: 'tabular',
    storage: { catalog: { supported: true, real_time: true }, store: { stream_read: true }, semantics: ['stream_read'] }
  }
  const documentMetadata = (item_id, format, extraction = {}) => ({
    item_id, format, data_type: 'document', layout: 'single', capabilities: {
      extraction: { status: 'completed', extractor_available: true, text_extracted: true, text_truncated: false, ...extraction }
    }
  })
  await page.addInitScript(value => localStorage.setItem('addp-lang', value), lang)
  await page.route('**/api/v1/**', route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, method = req.method()
    const reply = (json, status = 200) => route.fulfill({ json, status })
    if (path === '/api/v1/system/refresh') return reply({ access_token: 'isolated-knowledge', expires_in: 300 })
    if (path === '/api/v1/system/users/me') return reply({ id: '32', display_name: 'Fixture' })
    if (path === '/api/v1/system/auth/context') return reply({ context, authorization: { role_assignments: [{ scope: context, permissions }] } })
    if (req.headers().authorization !== 'Bearer isolated-knowledge') state.unexpected.push('missing authorization: ' + path)
    state.calls.push(method + ' ' + path)
    if (path === root && method === 'GET' && url.searchParams.get('page') === '1' && url.searchParams.get('page_size') === '10') {
      return state.down ? reply({}, 503) : reply({ data: rows, page: 1, page_size: 10, total: rows.length, total_pages: 1 })
    }
    if (path === root && method === 'POST') {
      rows.unshift({ id: '9007199254740993', name: req.postDataJSON().name })
      return reply(rows[0], 201)
    }
    if (method === 'GET' && /^\/api\/v1\/knowledge\/libraries\/[^/]+\/documents$/.test(path)) {
      if (state.catalogDenied) return reply({}, 403)
      return reply({ data: linked ? [
        format === 'markdown'
          ? { engine_id: 4, item_id: 9, name: 'manual.md', locator: textLocator, format, status: 'active', generation: state.gitGeneration || textRevision, git_source: !!state.gitGeneration }
          : format === 'text'
            ? { engine_id: 4, item_id: 9, name: 'manual.txt', locator: plainTextLocator, format, status: 'active', generation: textRevision }
          : { engine_id: 4, item_id: 7, name: 'manual.pdf', locator, format: 'pdf', status: 'active', generation: revision },
        { engine_id: 4, item_id: 8, name: 'design.pdf', locator: secondLocator, status: 'active', generation: secondRevision }
      ] : [], page: { limit: 20, has_more: false, next_cursor: null }, service_version: 'fixture' })
    }
    if (method === 'GET' && path.endsWith('/background-indexing')) {
      return reply(state.background || { enabled: false, pdf: false })
    }
    if (method === 'GET' && path.endsWith('/members')) {
      return reply([{ membership: '23', role: 'owner' }, { membership: '24', role: 'viewer' }, { membership: '25', role: 'editor' }])
    }
    if (method === 'GET' && path.endsWith('/directories')) {
      return reply([{ id: '5', name: '运行手册', parent: null }])
    }
    if (path === '/api/v1/system/knowledge/source-stream' && method === 'GET') {
      if (state.previewConflict) return reply({ error_code: 'authorization_boundary_changed' }, 409)
      if (state.previewBareDenied) return reply({}, 403)
      if (state.previewDenied) return reply({ error_code: 'source_authorization_required' }, 403)
      if (state.previewUnavailable) return reply({ error_code: 'source_unavailable' }, 503)
      state.previewRefs.push(url.searchParams.get('storage_ref'))
      const format = url.searchParams.get('storage_ref')?.endsWith('.md') ? 'markdown' :
        url.searchParams.get('storage_ref')?.endsWith('.txt') ? 'text' : 'pdf'
      if (format === 'pdf') return route.fulfill({ contentType: 'application/pdf', body: '%PDF-1.4\n%%EOF' })
      return route.fulfill({ contentType: 'text/plain; charset=utf-8', body: format === 'markdown' ? '# 预览\n\nMarkdown 文档。' : 'TXT 文档。' })
    }
    if (path === '/api/v1/system/source-read-requests' && method === 'POST') {
      state.sourceRequests.push({ method, body: req.postDataJSON() })
      return reply({ request_id: 'request-1', status: 'pending' }, 201)
    }
    if (path === '/api/v1/system/source-read-requests/request-1' && method === 'GET') {
      state.sourceRequests.push({ method })
      return reply({ request_id: 'request-1', status: 'pending' })
    }
    if (path === '/api/v1/system/source-read-requests/request-1' && method === 'DELETE') {
      state.sourceRequests.push({ method })
      return reply({ request_id: 'request-1', status: 'cancelled' })
    }
    if (path === '/api/v1/meta/engines') {
      if (state.engineDown) return reply({}, 500)
      return reply({ data: [
      { id: 4, name: 'RustFS 文档', engine_type: 'rustfs', lifecycle_state: 'active', connection_status: 'online', capabilities: objectCapabilities },
      { id: 5, name: 'MinIO 文档', engine_type: 'minio', lifecycle_state: 'active', connection_status: 'online', capabilities: objectCapabilities },
      { id: 6, name: 'NFS 文档', engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online', capabilities: fileCapabilities },
      { id: 9, name: 'S3 文档', engine_type: 's3', lifecycle_state: 'active', connection_status: 'online', capabilities: objectCapabilities },
      { id: 10, name: 'HDFS 文档', engine_type: 'hdfs', lifecycle_state: 'active', connection_status: 'online', capabilities: fileCapabilities },
      { id: 11, name: 'FTP 文档', engine_type: 'ftp', lifecycle_state: 'active', connection_status: 'online', capabilities: fileCapabilities },
      { id: 7, name: '离线文档', engine_type: 'rustfs', lifecycle_state: 'active', connection_status: 'offline', capabilities: objectCapabilities },
      { id: 8, name: '业务数据库', engine_type: 'postgres', lifecycle_state: 'active', connection_status: 'online', capabilities: tabularCapabilities }
      ] })
    }
    const trees = {
      4: { id: tree, locator: tree, label: 'RustFS 文档', type: 'root', hasChildren: true, loaded: true, children: [
        { id: locator, locator, type: 'object', label: 'manual.pdf', path: 'business/manual.pdf', metadata: documentMetadata(7, 'pdf'), children: [] }
        , { id: textLocator, locator: textLocator, type: 'object', label: 'manual.md', path: 'business/manual.md', metadata: documentMetadata(9, 'markdown'), children: [] }
        , { id: plainTextLocator, locator: plainTextLocator, type: 'object', label: 'manual.txt', path: 'business/manual.txt', metadata: documentMetadata(9, 'text'), children: [] }
        , { id: 'addp://engine/4/path/business/manual.csv?type=object&item_id=10', locator: 'addp://engine/4/path/business/manual.csv?type=object&item_id=10', type: 'object', label: 'manual.csv', path: 'business/manual.csv', metadata: documentMetadata(10, 'csv', { status: 'unsupported', extractor_available: false, text_extracted: false }), children: [] }
      ] },
      5: { id: minioTree, locator: minioTree, label: 'MinIO 文档', type: 'bucket', hasChildren: true, loaded: true, children: [
        { id: minioLocator, locator: minioLocator, type: 'object', label: 'minio.pdf', path: 'business/minio.pdf', metadata: documentMetadata(17, 'pdf'), children: [] }
      ] },
      6: { id: nfsTree, locator: nfsTree, label: 'NFS 文档', type: 'root', hasChildren: true, loaded: true, children: [
        { id: nfsLocator, locator: nfsLocator, type: 'file', label: 'nfs.pdf', path: 'business/nfs.pdf', metadata: documentMetadata(27, 'pdf'), children: [] }
      ] },
      9: { id: s3Tree, locator: s3Tree, label: 'S3 文档', type: 'bucket', hasChildren: true, loaded: true, children: [
        { id: s3Locator, locator: s3Locator, type: 'object', label: 's3.pdf', path: 'business/s3.pdf', metadata: documentMetadata(37, 'pdf'), children: [] }
      ] },
      10: { id: hdfsTree, locator: hdfsTree, label: 'HDFS 文档', type: 'root', hasChildren: true, loaded: true, children: [
        { id: hdfsLocator, locator: hdfsLocator, type: 'file', label: 'hdfs.pdf', path: 'business/hdfs.pdf', metadata: documentMetadata(47, 'pdf'), children: [] }
      ] },
      11: { id: ftpTree, locator: ftpTree, label: 'FTP 文档', type: 'root', hasChildren: true, loaded: true, children: [
        { id: ftpLocator, locator: ftpLocator, type: 'file', label: 'ftp.pdf', path: 'business/ftp.pdf', metadata: documentMetadata(57, 'pdf'), children: [] }
      ] }
    }
    const treeMatch = path.match(/^\/api\/v1\/meta\/resource-tree\/(4|5|6|9|10|11)(?:\/node)?$/)
    if (treeMatch) return reply(trees[treeMatch[1]])
    if (method === 'POST' && [source, generation + '/refresh', textSource + '/text-link', textGeneration + '/refresh'].includes(path)) {
      linked = true
      return reply({
        generation: ['text', 'markdown'].includes(format) ? textRevision : revision
      })
    }
    if (method === 'POST' && /^\/api\/v1\/knowledge\/libraries\/[^/]+\/search\/page$/.test(path) && req.postDataJSON().query === '巡检') {
      state.searchPayloads.push({ path, body: req.postDataJSON() })
      if (state.searchDenied || state.sourceDenied) return reply({}, 403)
      if (state.staleContinuation && req.postDataJSON().cursor) {
        return reply({ data: [], page: { stale_index: true, has_more: false, next_cursor: null } })
      }
      if (state.pageFailure && req.postDataJSON().cursor) {
        return reply({ error_code: state.pageFailure.code }, state.pageFailure.status)
      }
      if (!linked && path.includes('/9007199254740993/')) return reply([])
      return reply({ data: [
        { generation: revision, part: 0, page: 2, text: '汛期应增加巡检频次，发现渗漏及时记录水位并上报。', engine_id: 4, item_id: 7 },
        { generation: secondRevision, part: 0, page: 3, text: '设计阶段应保留巡检记录和风险处置说明。', engine_id: 4, item_id: 8 }
      ], page: { limit: 20, has_more: !!(state.pageFailure || state.staleContinuation), next_cursor: state.pageFailure || state.staleContinuation ? 'next-library' : null } })
    }
    if (method === 'POST' && /^\/api\/v1\/knowledge\/libraries\/[^/]+\/search\/page$/.test(path) && req.postDataJSON().query === 'Markdown') {
      return format === 'markdown' && linked ? reply({ data: [
        { generation: textRevision, part: 0, line_start: 1, line_end: 2, text: 'Markdown 文档中的巡检说明。', engine_id: 4, item_id: 9, format: 'markdown' }
      ], page: { stale_index: state.stale, limit: 20, has_more: false, next_cursor: null } }) : reply({ data: [], page: { limit: 20, has_more: false, next_cursor: null } })
    }
    if (method === 'POST' && /^\/api\/v1\/knowledge\/libraries\/[^/]+\/search\/page$/.test(path) && req.postDataJSON().query === 'Text') {
      return format === 'text' && linked ? reply({ data: [
        { generation: textRevision, part: 0, line_start: 1, line_end: 2, text: 'TXT 文档中的巡检说明。', engine_id: 4, item_id: 9, format: 'text' }
      ], page: { limit: 20, has_more: false, next_cursor: null } }) : reply({ data: [], page: { limit: 20, has_more: false, next_cursor: null } })
    }
    if (method === 'GET' && path.endsWith('/text-generations/' + textRevision + '/citations/0')) {
      if (state.denied) return reply({}, 403)
      if (state.changed) return reply({ error_code: 'source_version_changed' }, 409)
      const citationText = format === 'text' ? 'TXT 文档中的巡检说明。' : 'Markdown 文档中的巡检说明。'
      return reply({ generation: textRevision, part: 0, line_start: 1, line_end: 2, text: citationText })
    }
    if (method === 'GET' && path.endsWith('/citations/0')) {
      if (state.denied) return reply({}, 403)
      return route.fulfill({ contentType: 'application/pdf', body: '%PDF-1.4\n%%EOF' })
    }
    if (method === 'DELETE' && [generation, textGeneration].includes(path)) {
      linked = false
      return route.fulfill({ status: 204 })
    }
    state.unexpected.push(method + ' ' + path)
    return reply({}, 403)
  })
  await page.goto('/module-ui/knowledge/libraries')
  return state
}

async function choose(page, name = 'manual.pdf') {
  await button(page, '选择文档').click()
  await page.locator('.el-tree-node').filter({ hasText: 'RustFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await page.getByText(name, { exact: true }).first().click()
  await page.keyboard.press('Escape')
  await button(page, '选用文档').click()
}

async function confirm(page, action) {
  await button(page, action).click()
  await button(page.getByRole('dialog'), action).click()
}

test('maintainer creates, selects a Meta item, indexes, searches, opens, refreshes and unlinks', async ({ page }) => {
  const state = await visit(page, [create, read, 'knowledge.library.update', meta])
  await button(page, '新建知识库').click()
  await page.getByRole('dialog').getByRole('textbox').fill(' 水库运行手册 ')
  await button(page, '创建').click()
  await expect(page.getByRole('heading', { name: '水库运行手册' })).toBeVisible()
  await choose(page)
  await confirm(page, '关联文档')
  await expect(page.getByText(/索引已建立/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'manual.pdf' })).toBeVisible()
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill(' 巡检 ')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  await expect(page.getByText(/设计阶段应保留巡检/)).toBeVisible()
  await expect(page.locator('small.hit-source', { hasText: 'manual.pdf' })).toBeVisible()
  await expect(page.locator('small.hit-source', { hasText: 'design.pdf' })).toBeVisible()
  await button(page, '回看原文').first().click()
  const frame = page.locator('iframe')
  await expect(frame).toHaveAttribute('src', /^blob:.*#page=2$/)
  const blob = (await frame.getAttribute('src')).split('#')[0]
  await page.keyboard.press('Escape')
  await expect(frame).toHaveCount(0)
  expect(await page.evaluate(url => fetch(url).then(() => true, () => false), blob)).toBe(false)
  await confirm(page, '刷新索引')
  await expect(page.getByRole('article')).toHaveCount(0)
  await confirm(page, '解除关联')
  await expect(page.getByText('当前没有可见的关联文档。')).toBeVisible()
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/当前知识库中没有可用的匹配片段/)).toBeVisible()
  await button(page, '水利工程档案').click()
  await expect(page.getByRole('heading', { name: '从元数据目录选择文档' })).toBeVisible()
  await expect(page.getByText('manual.pdf')).toHaveCount(0)
  expect(state.calls.filter(call => call.includes('/engines/4/items/'))).toEqual([
    'POST ' + source, 'GET ' + generation + '/citations/0',
    'POST ' + generation + '/refresh', 'DELETE ' + generation
  ])
  expect(state.calls).toContain('POST /api/v1/knowledge/libraries/9007199254740993/search/page')
  expect(state.unexpected).toEqual([])
})

async function pickFolder(page, nestedResponse) {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  const calls = []
  const node = (label, path, type, id, count) => {
    const folder = count !== undefined
    const locator = 'addp://engine/4/path/business/' + path + '?type=' + type +
      (folder ? '&node_id=' : '&item_id=') + id
    return { id: locator, locator, label, type, hasChildren: folder, children: [],
      metadata: folder ? { node_id: id, item_count: count }
        : { item_id: id, layout: 'single', format: 'markdown', data_type: 'document' } }
  }
  const folder = node('资料', 'docs', 'prefix', 12, 3)
  const sub = node('历史', 'docs/older', 'prefix', 13, 1)
  const pdf = node('说明.pdf', 'docs/a.pdf', 'object', 7)
  pdf.metadata.format = 'pdf'
  const unsupported = node('其他.pdf', 'docs/b.pdf', 'object', 8)
  unsupported.metadata.format = 'csv'
  const md = node('历史.md', 'docs/older/archive.md', 'object', 9)
  await page.route('**/api/v1/meta/resource-tree/4**', route => {
    const url = new URL(route.request().url())
    const target = url.searchParams.get('locator')
    if (route.request().headers().authorization !== 'Bearer isolated-knowledge') state.unexpected.push('missing auth')
    if (!target) return route.fulfill({ json: { id: 'root', locator: 'addp://engine/4/path/?type=root',
      label: 'RustFS 文档', type: 'root', hasChildren: true, children: [folder] } })
    if (target === folder.locator) {
      calls.push('docs')
      return route.fulfill({ json: { ...folder, children: [pdf, unsupported, sub] } })
    }
    if (target === sub.locator) {
      calls.push('older')
      const reply = { json: { ...sub, children: [md] } }
      return nestedResponse ? nestedResponse(route, reply) : route.fulfill(reply)
    }
    state.unexpected.push(target)
    return route.fulfill({ status: 404 })
  })
  await button(page, '从文件夹关联').click()
  const picker = page.getByRole('dialog', { name: '从文件夹关联' })
  await expect(button(picker, '核对文件夹文档')).toBeDisabled()
  await picker.locator('.el-tree-node').filter({ hasText: 'RustFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await expect(picker.getByText('说明.pdf', { exact: true })).toHaveCount(0)
  await picker.getByText('资料', { exact: true }).click()
  await expect(button(picker, '核对文件夹文档')).toBeEnabled()
  expect(calls).toEqual([])
  await button(picker, '核对文件夹文档').click()
  return { state, picker, calls }
}

test('folder review preserves navigation through a non-selectable NFS root', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  const rootLocator = 'addp://engine/6/path/share?type=root&node_id=42'
  const dirLocator = 'addp://engine/6/path/share/reports?type=dir&node_id=43'
  const share = { id: rootLocator, locator: rootLocator, type: 'root', label: '共享根', hasChildren: true, metadata: { item_count: 0 } }
  const reports = { id: dirLocator, locator: dirLocator, type: 'dir', label: '周报', children: [], metadata: { item_count: 0 } }
  const calls = []
  await page.route('**/api/v1/meta/resource-tree/6**', route => {
    const target = new URL(route.request().url()).searchParams.get('locator')
    if (!target) return route.fulfill({ json: { id: 'engine', locator: 'addp://engine/6/path/?type=root',
      label: 'NFS 文档', type: 'root', children: [share], hasChildren: true } })
    calls.push(target)
    if (target === rootLocator) return route.fulfill({ json: { ...share, children: [reports] } })
    return route.fulfill({ json: reports })
  })
  await button(page, '从文件夹关联').click()
  const picker = page.getByRole('dialog', { name: '从文件夹关联' })
  const expand = name => picker.locator('.el-tree-node__content').filter({ has: page.getByText(name, { exact: true }) })
    .locator('.el-tree-node__expand-icon').click()
  await expand('NFS 文档')
  await picker.getByText('共享根', { exact: true }).click()
  await expect(button(picker, '核对文件夹文档')).toBeDisabled()
  await expand('共享根')
  await picker.getByText('周报', { exact: true }).click()
  expect(calls).toEqual([rootLocator])
  await button(picker, '核对文件夹文档').click()
  await expect(picker).toContainText('没有可见且支持的文档')
  expect(calls).toEqual([rootLocator, dirLocator])
  expect(state.calls.filter(call => call.startsWith('POST'))).toEqual([])
  expect(state.previewRefs).toEqual([])
  expect(state.unexpected).toEqual([])
})

test('folder review enumerates only after explicit action and links only after confirmation', async ({ page }) => {
  const writes = []
  const { state, calls } = await pickFolder(page)
  const review = page.getByRole('region', { name: '批量关联' })
  await expect(review.getByText('历史.md', { exact: true })).toBeVisible()
  await expect(review.getByText('其他.pdf', { exact: true })).toHaveCount(0)
  expect(calls).toEqual(['docs', 'older'])
  expect(state.previewRefs).toEqual([])
  expect(state.calls.filter(call => call.startsWith('POST'))).toEqual([])
  await button(review, '文档预览').last().click()
  await expect(page.getByRole('dialog', { name: '历史.md' })).toBeVisible()
  await expect.poll(() => state.previewRefs).toEqual(['business/docs/older/archive.md'])
  await page.keyboard.press('Escape')
  await page.route('**/api/v1/knowledge/libraries/2/engines/**', route => {
    writes.push(route.request().method() + ' ' + new URL(route.request().url()).pathname)
    return route.fulfill({ status: 201, json: { generation: revision } })
  })
  await button(review, '确认关联（2）').click()
  await expect(review.getByText('关联成功')).toHaveCount(2)
  expect(writes).toEqual(['POST ' + root + '/2/engines/4/items/7', 'POST ' + root + '/2/engines/4/items/9/text-link'])
  expect(state.unexpected).toEqual([])
})

test('folder review drops the entire draft when a subfolder loses metadata visibility', async ({ page }) => {
  const { state, picker } = await pickFolder(page, route => route.fulfill({ status: 403, json: {} }))
  await expect(picker).toHaveCount(0)
  await expect(page.getByText(/无法核对完整清单/)).toBeVisible()
  await expect(page.getByRole('region', { name: '批量关联' })).toHaveCount(0)
  await expect(button(page, '申请原件读取权限')).toHaveCount(0)
  expect(state.previewRefs).toEqual([])
  expect(state.calls.filter(call => call.startsWith('POST'))).toEqual([])
  expect(state.unexpected).toEqual([])
})

test('cancelling a pending folder review cannot resurrect a checklist', async ({ page }) => {
  const pending = Promise.withResolvers()
  const { state, picker } = await pickFolder(page, (route, reply) => pending.resolve({ route, reply }))
  const { route, reply } = await pending.promise
  await button(picker, '取消').click()
  await expect(picker).toHaveCount(0)
  await route.fulfill(reply)
  await button(page, '从文件夹关联').click()
  await expect(button(picker, '核对文件夹文档')).toBeDisabled()
  await expect(picker).not.toContainText('无法核对完整清单')
  await expect(page.getByRole('region', { name: '批量关联' })).toHaveCount(0)
  expect(state.previewRefs).toEqual([])
  expect(state.calls.filter(call => call.startsWith('POST'))).toEqual([])
  expect(state.unexpected).toEqual([])
})

async function reviewDocuments(page, labels) {
  await button(page, '批量关联').click()
  const picker = page.getByRole('dialog', { name: '批量关联' })
  await picker.locator('.el-tree-node').filter({ hasText: 'RustFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await expect(picker.getByRole('checkbox', { name: 'manual.csv' })).toHaveCount(0)
  if (labels.includes('nfs.pdf')) {
    await picker.locator('.el-tree-node').filter({ hasText: 'NFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  }
  for (const name of labels) {
    await picker.getByText(name, { exact: true }).click()
    await expect(picker.getByRole('checkbox', { name, exact: true })).toBeChecked()
  }
  await button(picker, '核对文档（' + labels.length + '）').click()
  const review = page.getByRole('region', { name: '批量关联' })
  await expect(review).toBeVisible()
  return review
}

function completedBatch(batch) {
  return {
    batch, library: 2, state: 'succeeded', cancel_requested: false, unknown_remote_writes: false,
    plan: { entries: [{ idempotency_key: '9:version', relative_path: 'manual.md' }] },
    item_states: { '9:version': 'succeeded' }
  }
}

test('background indexing requires a second confirmation and sends only unlinked sources once', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  state.setLinked(true)
  await button(page, '刷新文档').click()
  await expect(page.getByText('manual.pdf', { exact: true })).toBeVisible()
  state.background = { enabled: true, pdf: false }
  const review = await reviewDocuments(page, ['manual.pdf', 'manual.md'])
  await expect(review.getByText('已关联、处理中或重复，已跳过')).toBeVisible()
  await button(review, '提交后台索引').click()
  await expect(review).toContainText('将 1 份文档关联到知识库 2 的根目录')
  await button(review, '返回核对').click()
  await expect(button(review, '确认关联（1）')).toBeEnabled()
  await button(review, '提交后台索引').click()
  expect(state.calls.filter(call => call.startsWith('POST'))).toEqual([])
  const endpoint = root + '/2/background-indexing'
  const waiting = Promise.withResolvers()
  const requests = []
  await page.route('**' + endpoint, route => {
    requests.push(route.request().postDataJSON())
    waiting.resolve(route)
  })
  await button(review, '确认提交后台索引').click()
  const route = await waiting.promise
  await expect(review).toContainText('正在核对原件和权限')
  await expect(button(review, '确认提交后台索引')).toHaveCount(0)
  const batch = requests[0].batch
  expect(batch).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
  expect(requests).toEqual([{ batch, entries: [{ engine_id: 4, item: 9, relative_path: 'manual.md' }] }])
  await route.fulfill({ status: 202, json: { batch, execution_id: revision } })
  await expect(review).toContainText('批次 ' + batch + ' 已提交')
  await expect(review.getByText('关联成功')).toHaveCount(0)
  const lookups = []
  await page.route('**' + root + '/2/batches**', route => {
    lookups.push(route.request().method() + ' ' + new URL(route.request().url()).pathname)
    return route.fulfill({ json: completedBatch(batch) })
  })
  await button(review, '查看本批次').click()
  const dialog = page.getByRole('dialog', { name: '导入批次' })
  await expect(dialog.getByText('已处理 1 / 1')).toBeVisible()
  await expect(dialog.getByText(batch)).toBeVisible()
  await expect(button(dialog, '取消批次')).toHaveCount(0)
  expect(lookups).toEqual(['GET ' + root + '/2/batches/' + batch])
  expect(requests).toHaveLength(1)
  expect(state.previewRefs).toEqual([])
  expect(state.unexpected).toEqual([])
})

test('a batch needing a PDF reader stays online when only text background indexing is enabled', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  state.background = { enabled: true, pdf: false }
  const review = await reviewDocuments(page, ['manual.md', 'manual.pdf'])
  await expect.poll(() => state.calls.filter(call => call.endsWith('/background-indexing')).length).toBe(1)
  await expect(button(review, '提交后台索引')).toHaveCount(0)
  await expect(button(review, '确认关联（2）')).toBeEnabled()
  expect(state.unexpected).toEqual([])
})

for (const status of [202, 401]) {
  test('background indexing does not replay a mismatched receipt or rejection ' + status, async ({ page }) => {
    const state = await visit(page, [read, meta, 'knowledge.library.update'])
    state.background = { enabled: true, pdf: true }
    const review = await reviewDocuments(page, ['manual.pdf'])
    await button(review, '提交后台索引').click()
    let requests = 0, submitted
    await page.route('**' + root + '/2/background-indexing', route => {
      requests++
      submitted = route.request().postDataJSON().batch
      return route.fulfill({ status, json: { batch: secondRevision, execution_id: revision } })
    })
    await button(review, '确认提交后台索引').click()
    await expect(review).toContainText(status === 401 ? '请求被拒绝' : '请先查看“导入批次”')
    await expect(button(review, '提交后台索引')).toHaveCount(0)
    await expect(button(review, '确认关联（1）')).toHaveCount(0)
    if (status === 401) {
      await expect(button(review, '查看本批次')).toHaveCount(0)
    } else {
      const reads = []
      await page.route('**' + root + '/2/batches**', route => {
        reads.push(route.request().method() + ' ' + new URL(route.request().url()).pathname)
        return route.fulfill({ status: 403, json: {} })
      })
      await button(review, '查看本批次').click()
      const dialog = page.getByRole('dialog', { name: '导入批次' })
      await expect(dialog.getByText(/操作未获授权/)).toBeVisible()
      await expect(button(dialog, '取消批次')).toHaveCount(0)
      expect(reads).toEqual(['GET ' + root + '/2/batches/' + submitted])
    }
    expect(requests).toBe(1)
    expect(state.unexpected).toEqual([])
  })
}

test('batch link confirms exact targets, previews on demand and continues past individual read denials', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  const requests = []
  const current = root + '/2/engines/4/items/'
  const first = Promise.withResolvers()
  await page.route('**' + current + '**', route => {
    const request = route.request()
    requests.push([request.method(), new URL(request.url()).pathname])
    if (requests.length === 1) return first.resolve(route)
    return route.fulfill({ json: { generation: textRevision }, status: 201 })
  })
  const review = await reviewDocuments(page, ['manual.pdf', 'manual.md'])
  expect(state.previewRefs).toEqual([])
  await button(review, '文档预览').last().click()
  await expect(page.getByRole('dialog', { name: 'manual.md' })).toBeVisible()
  await page.keyboard.press('Escape')
  expect(state.previewRefs).toEqual(['business/manual.md'])
  expect(requests).toEqual([])
  await button(review, '确认关联（2）').click()
  const pending = await first.promise
  await expect(review.getByText('处理中')).toBeVisible()
  await expect(button(review, '确认关联（2）')).toHaveCount(0)
  expect(requests).toEqual([['POST', current + '7']])
  await pending.fulfill({ status: 403, json: { error_code: 'source_authorization_required' } })
  await expect(review.getByText('关联成功')).toBeVisible()
  await expect(review.getByText('关联失败')).toBeVisible()
  await expect(review.getByText('已处理 2 / 2')).toBeVisible()
  await button(review, '申请原件读取权限').click()
  await expect(review.getByText(/读取权限申请已提交/)).toBeVisible()
  expect(state.sourceRequests.map(request => request.body.item_id)).toEqual(['7'])
  expect(requests).toEqual([['POST', current + '7'], ['POST', current + '9/text-link']])
  await expect.poll(() => state.calls.filter(call => call.endsWith('/2/documents')).length).toBe(2)
  await button(review, '重试此文档').click()
  await expect(review.getByText('关联成功')).toHaveCount(2)
  await expect(button(review, '重试此文档')).toHaveCount(0)
  await expect(button(review, '申请原件读取权限')).toHaveCount(0)
  expect(requests).toEqual([['POST', current + '7'], ['POST', current + '9/text-link'], ['POST', current + '7']])
  await button(review, '关闭结果').click()
  await expect(button(page, '选择文档')).toBeEnabled()
  expect(state.unexpected).toEqual([])
})

test('batch link skips visible active items and aliases, and cancelling review writes nothing', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  state.setLinked(true)
  await expect(page.getByRole('button', { name: 'manual.pdf' })).toBeVisible()
  const review = await reviewDocuments(page, ['manual.pdf', 'manual.txt', 'manual.md'])
  await expect(review.getByText(/已跳过/)).toHaveCount(2)
  await expect(button(review, '确认关联（1）')).toBeEnabled()
  await button(review, '取消').click()
  await expect(review).toHaveCount(0)
  expect(state.calls.filter(call => call.startsWith('POST '))).toEqual([])
  expect(state.unexpected).toEqual([])
})

test('batch link stops on library denial and never issues the remaining links', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  const requests = []
  await page.route('**' + root + '/2/engines/**', route => {
    requests.push(new URL(route.request().url()).pathname)
    return route.fulfill({ status: 403, json: { error_code: 'forbidden' } })
  })
  const review = await reviewDocuments(page, ['manual.txt', 'manual.pdf'])
  await button(review, '确认关联（2）').click()
  await expect(review.getByText('未提交')).toBeVisible()
  await expect(review.getByText(/操作未获授权/)).toBeVisible()
  await expect(button(review, '申请原件读取权限')).toHaveCount(0)
  await expect(button(review, '重试此文档')).toHaveCount(0)
  await expect(button(review, '继续关联（1）')).toHaveCount(0)
  expect(requests).toEqual([root + '/2/engines/4/items/9/text-link'])
  expect(state.unexpected).toEqual([])
})

test('batch link across engines stops after the in-flight document without retrying', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  const requests = []
  const pending = Promise.withResolvers()
  await page.route('**' + root + '/2/engines/**', route => {
    requests.push(new URL(route.request().url()).pathname)
    if (requests.length === 1) return route.fulfill({ status: 201, json: { generation: revision } })
    if (requests.length === 3) return route.fulfill({ status: 201, json: { generation: textRevision } })
    return pending.resolve(route)
  })
  const review = await reviewDocuments(page, ['manual.pdf', 'nfs.pdf', 'manual.md'])
  await button(review, '确认关联（3）').click()
  const second = await pending.promise
  await button(review, '停止后续关联').click()
  await second.fulfill({ status: 409, json: { error_code: 'conflict' } })
  await expect(review.getByText('关联成功')).toBeVisible()
  await expect(review.getByText(/已有索引或正在处理/)).toBeVisible()
  await expect(review.getByText('未提交')).toBeVisible()
  expect(requests).toEqual([root + '/2/engines/4/items/7', root + '/2/engines/6/items/27'])
  await expect(button(review, '重试此文档')).toHaveCount(0)
  await button(review, '继续关联（1）').click()
  await expect(review.getByText('关联成功')).toHaveCount(2)
  await expect(button(review, '继续关联（1）')).toHaveCount(0)
  expect(requests).toEqual([
    root + '/2/engines/4/items/7', root + '/2/engines/6/items/27', root + '/2/engines/4/items/9/text-link'
  ])
  expect(state.unexpected).toEqual([])
})

test('batch link never retries an unconfirmed delivery', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  let calls = 0
  await page.route('**' + root + '/2/engines/**', route => {
    calls++
    return route.abort()
  })
  const review = await reviewDocuments(page, ['manual.pdf'])
  await button(review, '确认关联（1）').click()
  await expect(review.getByText('结果未确认，请刷新文档列表')).toBeVisible()
  await expect(button(review, '重试此文档')).toHaveCount(0)
  await expect(button(review, '继续关联（1）')).toHaveCount(0)
  expect(calls).toBe(1)
  expect(state.unexpected).toEqual([])
})

test('batch link stops when switching libraries with a write in flight', async ({ page }) => {
  const state = await visit(page, [read, meta, create, 'knowledge.library.update'])
  await button(page, '新建知识库').click()
  await page.getByRole('dialog').getByRole('textbox').fill('批量关联测试库')
  await button(page, '创建').click()
  await expect(page.getByRole('heading', { name: '批量关联测试库' })).toBeVisible()
  const requests = []
  const first = Promise.withResolvers()
  await page.route('**' + root + '/*/engines/**', route => {
    requests.push(new URL(route.request().url()).pathname)
    return first.resolve(route)
  })
  const review = await reviewDocuments(page, ['manual.pdf', 'manual.md'])
  await button(review, '确认关联（2）').click()
  const pending = await first.promise
  await button(page, '水利工程档案').click()
  await expect(review).toHaveCount(0)
  await pending.fulfill({ status: 201, json: { generation: revision } })
  await expect(page.getByRole('heading', { name: '水利工程档案' })).toBeVisible()
  await expect(button(page, '选择文档')).toBeEnabled()
  expect(requests).toEqual([source])
  expect(state.unexpected).toEqual([])
})

test('metadata catalog permission hides the resource picker and does not enumerate sources', async ({ page }) => {
  const state = await visit(page, [read])
  await button(page, '水利工程档案').click()
  await expect(page.getByText('选择文档需要元数据目录读取权限。')).toBeVisible()
  await expect(button(page, '导入批次')).toHaveCount(0)
  await expect(page.getByRole('heading', { name: '从元数据目录选择文档' })).toHaveCount(0)
  expect(state.calls.filter(call => call.includes('/api/v1/meta/'))).toEqual([])
  expect(state.unexpected).toEqual([])
})

test('reader cannot index and a denied citation discards prior passages', async ({ page }) => {
  const state = await visit(page, [read, meta])
  await choose(page)
  await expect(button(page, '关联文档')).toHaveCount(0)
  await expect(button(page, '批量关联')).toHaveCount(0)
  await expect(button(page, '从文件夹关联')).toHaveCount(0)
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  state.denied = true
  await button(page, '回看原文').first().click()
  await expect(page.getByText(/操作未获授权/)).toBeVisible()
  await expect(page.locator('article, iframe')).toHaveCount(0)
  expect(state.unexpected).toEqual([])
})

test('source read denial exposes a pending request that can be refreshed and withdrawn', async ({ page }) => {
  const state = await visit(page, [read, meta])
  const sourceLocator = 'addp://engine/4/path/business/manual.pdf?type=object&item_id=7'
  state.setLinked(true)
  state.previewDenied = true
  await expect(page.getByRole('button', { name: 'manual.pdf' })).toBeVisible()
  await page.getByRole('button', { name: 'manual.pdf' }).click()
  const dialog = page.getByRole('dialog', { name: 'manual.pdf' })
  await expect(dialog).toContainText('当前账号没有原件读取权限，请向数据授权管理员申请。')
  await dialog.getByRole('button', { name: '申请原件读取权限' }).click()
  await expect(dialog).toContainText('读取权限申请已提交，等待数据授权管理员审批。')
  await dialog.getByRole('button', { name: '刷新申请状态' }).click()
  await expect(dialog).toContainText('读取权限申请已提交，等待数据授权管理员审批。')
  await dialog.getByRole('button', { name: '撤回申请' }).click()
  await expect(dialog).toContainText('读取权限申请已撤回。')
  expect(state.sourceRequests).toEqual([
    { method: 'POST', body: {
      engine_id: '4', item_id: '7', locator: sourceLocator,
      library_id: '2', purpose: 'knowledge.read', reason: '用于知识库2中的文档预览、关联和检索：manual.pdf'
    } },
    { method: 'GET' },
    { method: 'DELETE' }
  ])
  expect(state.unexpected).toEqual([])
})

test('library hits keep maintenance on the selected document generation', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  state.setLinked(true)
  const expected = root + '/2/engines/4/items/8/generations/' + secondRevision + '/refresh'
  await page.route('**' + expected, route => route.fulfill({ json: { generation: secondRevision } }))
  await page.getByRole('button', { name: 'design.pdf' }).click()
  await expect(page.getByRole('dialog', { name: 'design.pdf' })).toBeVisible()
  await page.keyboard.press('Escape')
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByRole('article')).toHaveCount(2)
  const request = page.waitForRequest(req => req.url().endsWith('/refresh'))
  await confirm(page, '刷新索引')
  expect(new URL((await request).url()).pathname).toBe(expected)
  expect(state.unexpected).toEqual([])
})

test('library hits never mark a different unlinked document as indexed', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  await choose(page, 'manual.md')
  await expect(button(page, '关联文档')).toBeVisible()
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByRole('article')).toHaveCount(2)
  await expect(button(page, '解除关联')).toHaveCount(0)
  await expect(button(page, '关联文档')).toBeVisible()
  expect(state.unexpected).toEqual([])
})

test('a cancelled picker preview cannot retarget the selected document access request', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'])
  await choose(page)
  await page.route('**' + root + '/2/engines/4/items/7', route =>
    route.fulfill({ status: 403, json: { error_code: 'source_authorization_required' } }))
  await confirm(page, '关联文档')
  await expect(button(page, '申请原件读取权限')).toBeVisible()
  await button(page, '选择文档').click()
  const picker = page.getByRole('dialog', { name: '选择文档' })
  await picker.locator('.el-tree-node').filter({ hasText: 'RustFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await picker.getByText('manual.md', { exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'manual.md' })).toBeVisible()
  await page.keyboard.press('Escape')
  await button(picker, '取消').click()
  await button(page, '申请原件读取权限').click()
  await expect(page.getByText(/读取权限申请已提交/)).toBeVisible()
  expect(state.sourceRequests.map(request => request.body.item_id)).toEqual(['7'])
  expect(state.unexpected).toEqual([])
})

test('a delayed source request never exposes withdrawal on another document', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  state.previewDenied = true
  await page.getByRole('button', { name: 'manual.pdf' }).click()
  const endpoint = '/api/v1/system/source-read-requests'
  const pending = Promise.withResolvers()
  await page.route('**' + endpoint, route => pending.resolve(route))
  await button(page, '申请原件读取权限').click()
  const route = await pending.promise
  expect(route.request().postDataJSON().item_id).toBe('7')
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'design.pdf' }).click()
  const dialog = page.getByRole('dialog', { name: 'design.pdf' })
  await expect(dialog).toContainText('当前账号没有原件读取权限')
  const done = page.waitForResponse(response => response.url().endsWith(endpoint))
  await route.fulfill({ status: 201, json: { request_id: 'request-1', status: 'pending' } })
  await (await done).finished()
  await expect(button(dialog, '申请原件读取权限')).toBeEnabled()
  await expect(button(dialog, '撤回申请')).toHaveCount(0)
  await expect(button(dialog, '刷新申请状态')).toHaveCount(0)
  expect(state.unexpected).toEqual([])
})

test('revoked library membership clears prior search results', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  state.searchDenied = true
  await button(page, '检索').click()
  await expect(page.getByText('操作未获授权。')).toBeVisible()
  await expect(page.locator('article')).toHaveCount(0)
  expect(state.calls.filter(call => call === 'POST /api/v1/knowledge/libraries/2/search/page')).toHaveLength(2)
  expect(state.unexpected).toEqual([])
})

test('revoked source read clears prior library search results', async ({ page }) => {
  const state = await visit(page, [read, meta], 'zh-cn', 'pdf', '24')
  state.setLinked(true)
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  state.sourceDenied = true
  await button(page, '检索').click()
  await expect(page.getByText('操作未获授权。')).toBeVisible()
  await expect(page.locator('article')).toHaveCount(0)
  expect(state.calls.filter(call => call === 'POST /api/v1/knowledge/libraries/2/search/page')).toHaveLength(2)
  expect(state.unexpected).toEqual([])
})

for (const [status, code, message] of [
  [403, 'forbidden', '操作未获授权。'],
  [403, 'source_authorization_required', '请在库内文档中点击需要的文件，申请该文件的原件读取权限。'],
  [409, 'conflict', '检索范围已变化，请重新检索。'],
  [410, 'expired', '检索已过期，请重新检索']
]) {
  test(`library continuation clears prior passages and cursor on ${code}`, async ({ page }) => {
    const state = await visit(page, [read, meta])
    state.setLinked(true)
    state.pageFailure = { status, code }
    await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
    await button(page, '检索').click()
    await expect(page.locator('article')).toHaveCount(2)
    await button(page, '加载更多检索结果').click()
    await expect(page.getByText(message, { exact: true })).toBeVisible()
    await expect(page.locator('article')).toHaveCount(0)
    await expect(button(page, '加载更多检索结果')).toHaveCount(0)
    await expect(button(page, '申请原件读取权限')).toHaveCount(0)
    expect(state.searchPayloads.at(-1).body.cursor).toBe('next-library')
    expect(state.unexpected).toEqual([])
  })
}

test('a stale continuation clears previously displayed library passages', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.staleContinuation = true
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.locator('article')).toHaveCount(2)
  await button(page, '加载更多检索结果').click()
  await expect(page.getByText(/部分文档的索引已过期/)).toBeVisible()
  await expect(page.locator('article')).toHaveCount(0)
  expect(state.unexpected).toEqual([])
})

test('library search covers all active documents without selecting one', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  await expect(page.getByRole('heading', { name: '水利工程档案' })).toBeVisible()
  await expect(page.getByRole('button', { name: '选择文档' })).toBeVisible()
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  await expect(page.getByText(/设计阶段应保留巡检/)).toBeVisible()
  await expect(page.locator('small.hit-source', { hasText: 'manual.pdf' })).toBeVisible()
  await expect(page.locator('small.hit-source', { hasText: 'design.pdf' })).toBeVisible()
  expect(state.calls).toContain('POST /api/v1/knowledge/libraries/2/search/page')
  expect(state.calls.some(call => call.includes('/engines/4/items/'))).toBe(false)
  expect(state.unexpected).toEqual([])
})

test('library search stays library-scoped after selecting one document', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  await expect(page.getByRole('button', { name: 'manual.pdf' })).toBeVisible()
  await page.getByRole('button', { name: 'manual.pdf' }).click()
  await page.keyboard.press('Escape')
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  await expect(page.getByText(/设计阶段应保留巡检/)).toBeVisible()
  expect(state.calls).toContain('POST /api/v1/knowledge/libraries/2/search/page')
  expect(state.calls.some(call => call.includes('/engines/4/items/'))).toBe(false)
  expect(state.unexpected).toEqual([])
})

for (const denied of [false, true]) {
  test(`refresh clears stale document selection and hits on ${denied ? 'catalog denial' : 'item withdrawal'}`, async ({ page }) => {
    const state = await visit(page, [read, meta], 'zh-cn', 'pdf', '24')
    state.setLinked(true)
    state.previewDenied = true
    await page.getByRole('button', { name: 'manual.pdf' }).click()
    await expect(page.getByRole('dialog', { name: 'manual.pdf' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('heading', { name: 'manual.pdf', level: 3 })).toBeVisible()
    await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
    await button(page, '检索').click()
    await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()

    state.catalogDenied = denied
    state.setLinked(false)
    await button(page, '刷新文档').click()
    await expect(page.getByText(denied ? '库内文档加载失败，请刷新重试。' : '当前没有可见的关联文档。')).toBeVisible()
    await expect(page.getByText(/manual\.pdf|design\.pdf/)).toHaveCount(0)
    await expect(page.locator('article')).toHaveCount(0)
    await expect(button(page, '回看原文')).toHaveCount(0)
    await expect(button(page, '加载更多检索结果')).toHaveCount(0)
    expect(state.unexpected).toEqual([])
  })
}

test('a library member can search every linked document without selecting one', async ({ page }) => {
  const state = await visit(page, [read, meta], 'zh-cn', 'pdf', '24')
  state.setLinked(true)
  await expect(page.getByRole('heading', { name: '水利工程档案' })).toBeVisible()
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  await expect(page.getByText(/设计阶段应保留巡检/)).toBeVisible()
  expect(state.calls).toContain('POST /api/v1/knowledge/libraries/2/search/page')
  expect(state.calls.some(call => call.includes('/engines/4/items/'))).toBe(false)
  expect(state.unexpected).toEqual([])
})

test('library search sends format, status and lazily loaded directory filters', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  const form = page.locator('.panel form.search')
  await form.locator('.el-select').nth(0).locator('.el-select__wrapper').click()
  await page.getByRole('option', { name: 'Markdown', exact: true }).click()
  await form.locator('.el-select').nth(1).locator('.el-select__wrapper').click()
  await page.getByRole('option', { name: '已生效', exact: true }).click()
  await form.locator('.el-select').nth(2).locator('.el-select__wrapper').click()
  await page.getByRole('treeitem', { name: '运行手册', exact: true }).click()
  await form.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await form.getByRole('button', { name: '检索', exact: true }).click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  expect(state.searchPayloads.at(-1)).toEqual({
    path: '/api/v1/knowledge/libraries/2/search/page',
    body: { query: '巡检', format: 'markdown', status: 'active', directory: 5, limit: 20 }
  })
  expect(state.calls.filter(call => call === 'GET /api/v1/knowledge/libraries/2/directories')).toHaveLength(1)
  expect(state.unexpected).toEqual([])
})

test('document picker defers engine roots until the user expands one', async ({ page }) => {
  const state = await visit(page, [read, meta])
  await button(page, '选择文档').click()
  await expect(page.locator('.resource-tree-picker .el-select')).toHaveCount(0)
  await expect(page.getByText('RustFS 文档', { exact: true })).toBeVisible()
  await expect(page.getByText('MinIO 文档', { exact: true })).toBeVisible()
  await expect(page.getByText('NFS 文档', { exact: true })).toBeVisible()
  await expect(page.getByText('S3 文档', { exact: true })).toBeVisible()
  await expect(page.getByText('HDFS 文档', { exact: true })).toBeVisible()
  await expect(page.getByText('FTP 文档', { exact: true })).toBeVisible()
  await page.locator('.el-tree-node').filter({ hasText: 'RustFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await expect(page.getByText('manual.pdf', { exact: true })).toBeVisible()
  await expect(page.getByText('manual.csv', { exact: true })).toHaveCount(0)
  await page.locator('.el-tree-node').filter({ hasText: 'NFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await page.getByText('nfs.pdf', { exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'nfs.pdf' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(button(page, '选用文档')).toBeEnabled()
  expect(state.calls).toContain('GET /api/v1/meta/resource-tree/4')
  expect(state.calls).toContain('GET /api/v1/meta/resource-tree/6')
  for (const engineId of [5, 9, 10, 11]) {
    expect(state.calls.some(call => call === `GET /api/v1/meta/resource-tree/${engineId}`)).toBe(false)
  }
  expect(state.calls.some(call => call.includes('/api/v1/meta/resource-tree/7'))).toBe(false)
  expect(state.calls.some(call => call.includes('/api/v1/meta/resource-tree/8'))).toBe(false)
  expect(state.unexpected).toEqual([])
})

test('switching libraries clears the previous editor role even when membership lookup fails', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'], 'zh-cn', 'markdown', '25')
  await page.route('**' + root + '?*', route => route.fulfill({ json: {
    data: [{ id: '2', name: '水利工程档案' }, { id: '3', name: '只读档案' }],
    page: 1, page_size: 10, total: 2, total_pages: 1
  } }))
  await page.route('**' + root + '/3/members', route => route.fulfill({ status: 503, json: {} }))
  await button(page, '刷新列表').click()
  await expect(button(page, '只读档案')).toBeVisible()
  await expect(button(page, '重命名知识库')).toBeEnabled()
  await expect(button(page, '批量关联')).toBeEnabled()
  const lookup = page.waitForResponse(response => response.url().endsWith('/3/members'))
  await button(page, '只读档案').click()
  expect((await lookup).status()).toBe(503)
  await expect(button(page, '重命名知识库')).toHaveCount(0)
  await expect(button(page, '批量关联')).toHaveCount(0)
  await expect(button(page, '选择文档')).toBeEnabled()
  await button(page, '水利工程档案').click()
  await expect(button(page, '批量关联')).toBeEnabled()
  expect(state.unexpected).toEqual([])
})

for (const membership of ['24', '25']) {
  test(`listed Git file without maintenance version stays read-only after a citation hit for member ${membership}`, async ({ page }) => {
    const state = await visit(page, [read, meta, 'knowledge.library.update'], 'zh-cn', 'markdown', membership)
    state.setLinked(true)
    await page.route('**' + root + '/2/documents?*', route => route.fulfill({ json: {
      data: [{ engine_id: 4, item_id: 9, name: 'manual.md', status: 'active', format: 'markdown',
        git_source: true, generation: null, locator: 'addp://engine/4/path/business/manual.md?type=object&item_id=9' }],
      page: { limit: 20, has_more: false, next_cursor: null }
    } }))
    await button(page, '刷新文档').click()
    await page.getByRole('button', { name: /manual.md/ }).click()
    await expect(page.getByRole('dialog', { name: 'manual.md' })).toBeVisible()
    await page.keyboard.press('Escape')
    if (membership === '24') {
      await expect(button(page, '批量关联')).toHaveCount(0)
      await expect(button(page, '重命名知识库')).toHaveCount(0)
    } else {
      await expect(button(page, '批量关联')).toBeEnabled()
    }
    await expect(button(page, '关联文档')).toHaveCount(0)
    await expect(button(page, '设置目录')).toHaveCount(0)
    await page.getByPlaceholder('输入关键词，检索当前知识库').fill('Markdown')
    await button(page, '检索').click()
    await expect(page.getByText('Markdown 文档中的巡检说明。')).toBeVisible()
    await expect(button(page, '刷新索引')).toHaveCount(0)
    await expect(button(page, '解除关联')).toHaveCount(0)
    await expect(button(page, '跟随 Git 更新')).toHaveCount(0)
    await button(page, '回看原文').click()
    await expect(page.getByRole('dialog')).toContainText('Markdown 文档中的巡检说明。')
    expect(state.unexpected).toEqual([])
  })
}

test('Git editor follows only the confirmed version, switches generation and stops on denial', async ({ page }) => {
  const state = await visit(page, [read, meta, 'knowledge.library.update'], 'zh-cn', 'markdown', '25')
  state.setLinked(true)
  state.gitGeneration = textRevision
  const checks = []
  const base = root + '/2/engines/4/items/9/text-generations/'
  await page.route('**' + base + '**', route => {
    const request = route.request()
    const url = new URL(request.url())
    checks.push(request.method() + ' ' + url.pathname + url.search)
    if (checks.length === 3) return route.fulfill({ status: 403, json: {} })
    if (checks.length === 2) state.gitGeneration = secondRevision
    return route.fulfill({ json: { generation: state.gitGeneration } })
  })
  await button(page, '刷新文档').click()
  await page.getByRole('button', { name: /manual.md/ }).click()
  await expect(page.getByRole('dialog', { name: 'manual.md' })).toBeVisible()
  await page.keyboard.press('Escape')
  await button(page, '刷新索引').click()
  await expect(page.getByRole('dialog')).toContainText('新版通过核验后切换索引')
  await button(page.getByRole('dialog'), '取消').click()
  await button(page, '跟随 Git 更新').click()
  await expect(page.getByRole('dialog')).toContainText('原件变化后旧内容不再显示')
  await button(page.getByRole('dialog'), '取消').click()
  expect(checks).toEqual([])
  await confirm(page, '跟随 Git 更新')
  await expect(page.getByText(/Git 原件未变化/)).toBeVisible()
  const check = id => 'POST ' + base + id + '/refresh?if_git_changed=true'
  expect(checks).toEqual([check(textRevision)])
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  await button(page, '检索').click()
  await expect(page.getByText('操作未获授权。')).toBeVisible()
  await expect(page.locator('article')).toHaveCount(0)
  await expect(button(page, '跟随 Git 更新')).toBeEnabled()
  expect(checks).toEqual([check(textRevision), check(textRevision), check(secondRevision)])
  expect(state.searchPayloads).toHaveLength(1)
  await confirm(page, '跟随 Git 更新')
  await expect(button(page, '停止跟随 Git 更新')).toBeEnabled()
  await page.getByRole('button', { name: /design.pdf/ }).click()
  await expect(page.getByRole('dialog', { name: 'design.pdf' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(button(page, '停止跟随 Git 更新')).toHaveCount(0)
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText(/汛期应增加巡检/)).toBeVisible()
  expect(checks).toHaveLength(4)
  expect(state.unexpected).toEqual([])
})

test('maintainer links and cites a Markdown document with line locations', async ({ page }) => {
  const state = await visit(page, [create, read, 'knowledge.library.update', meta], 'zh-cn', 'markdown')
  await button(page, '新建知识库').click()
  await page.getByRole('dialog').getByRole('textbox').fill('Markdown 手册')
  await button(page, '创建').click()
  await expect(page.getByRole('heading', { name: 'Markdown 手册' })).toBeVisible()
  await button(page, '选择文档').click()
  await page.locator('.el-tree-node').filter({ hasText: 'RustFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await page.getByText('manual.md', { exact: true }).first().click()
  await expect(page.getByRole('dialog', { name: 'manual.md' })).toContainText('# 预览')
  await expect(page.getByRole('dialog', { name: 'manual.md' })).toContainText('Markdown 文档。')
  await page.keyboard.press('Escape')
  await button(page, '选用文档').click()
  await confirm(page, '关联文档')
  await expect(page.getByText(/索引已建立/)).toBeVisible()
  state.stale = true
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('Markdown')
  await button(page, '检索').click()
  await expect(page.getByText('Markdown 文档中的巡检说明。')).toBeVisible()
  await expect(page.getByText(/部分文档的索引已过期/)).toBeVisible()
  await expect(page.getByText('第 1-2 行')).toBeVisible()
  await button(page, '回看原文').click()
  await expect(page.getByRole('dialog')).toContainText('Markdown 文档中的巡检说明。')
  await page.keyboard.press('Escape')
  state.changed = true
  await button(page, '回看原文').click()
  await expect(page.getByText(/原件或引用版本已变化/)).toBeVisible()
  await expect(page.getByText('Markdown 文档中的巡检说明。')).toHaveCount(0)
  await expect(button(page, '申请读取权限')).toHaveCount(0)
  await confirm(page, '刷新索引')
  await confirm(page, '解除关联')
  expect(state.calls).toContain('POST ' + textSource + '/text-link')
  expect(state.calls).toContain('GET ' + textGeneration + '/citations/0')
  expect(state.calls).toContain('POST ' + textGeneration + '/refresh')
  expect(state.calls).toContain('DELETE ' + textGeneration)
  expect(state.unexpected).toEqual([])
})

test('maintainer links and cites a TXT document with line locations', async ({ page }) => {
  const state = await visit(page, [create, read, 'knowledge.library.update', meta], 'zh-cn', 'text')
  await button(page, '新建知识库').click()
  await page.getByRole('dialog').getByRole('textbox').fill('TXT 手册')
  await button(page, '创建').click()
  await expect(page.getByRole('heading', { name: 'TXT 手册' })).toBeVisible()
  await choose(page, 'manual.txt')
  await confirm(page, '关联文档')
  await expect(page.getByText(/索引已建立/)).toBeVisible()
  await page.getByPlaceholder('输入关键词，检索当前知识库').fill('Text')
  await button(page, '检索').click()
  await expect(page.getByText('TXT 文档中的巡检说明。')).toBeVisible()
  await expect(page.getByText('第 1-2 行')).toBeVisible()
  await button(page, '回看原文').click()
  await expect(page.getByRole('dialog')).toContainText('TXT 文档中的巡检说明。')
  await page.keyboard.press('Escape')
  await confirm(page, '刷新索引')
  await confirm(page, '解除关联')
  expect(state.calls).toContain('POST ' + textSource + '/text-link')
  expect(state.calls).toContain('GET ' + textGeneration + '/citations/0')
  expect(state.calls).toContain('POST ' + textGeneration + '/refresh')
  expect(state.calls).toContain('DELETE ' + textGeneration)
  expect(state.unexpected).toEqual([])
})

test('engine selection fails closed when Meta engine catalog is unavailable', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.engineDown = true
  await button(page, '选择文档').click()
  await expect(page.locator('.resource-tree-picker .el-select')).toHaveCount(0)
  await expect(page.getByText('manual.pdf', { exact: true })).toHaveCount(0)
  expect(state.calls.filter(call => call.includes('/api/v1/meta/engines'))).toHaveLength(1)
  expect(state.calls.some(call => call.includes('/api/v1/meta/resource-tree/'))).toBe(false)
  expect(state.unexpected).toEqual([])
})

test('source permission revocation fails closed for document preview', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  await expect(page.getByRole('button', { name: 'manual.pdf' })).toBeVisible()
  state.previewDenied = true
  await page.getByRole('button', { name: 'manual.pdf' }).click()
  await expect(page.getByRole('dialog', { name: 'manual.pdf' })).toContainText('当前账号没有原件读取权限，请向数据授权管理员申请。')
  await expect(page.locator('iframe, article')).toHaveCount(0)
  expect(state.calls).toContain('GET /api/v1/system/knowledge/source-stream')
  expect(state.unexpected).toEqual([])
})

test('bare source 403 still offers the source-read request', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  await expect(page.getByRole('button', { name: 'manual.pdf' })).toBeVisible()
  state.previewBareDenied = true
  await page.getByRole('button', { name: 'manual.pdf' }).click()
  const dialog = page.getByRole('dialog', { name: 'manual.pdf' })
  await expect(dialog).toContainText('当前账号没有原件读取权限，请向数据授权管理员申请。')
  await expect(dialog.getByRole('button', { name: '申请原件读取权限' })).toBeVisible()
  expect(state.unexpected).toEqual([])
})

test('a source identity conflict does not suggest a grant or empty document', async ({ page }) => {
  const state = await visit(page, [read, meta], 'zh-cn', 'markdown')
  state.setLinked(true)
  state.previewConflict = true
  await page.getByRole('button', { name: 'manual.md' }).click()
  const dialog = page.getByRole('dialog', { name: 'manual.md' })
  await expect(dialog).toContainText('无法核对原件与目录中的文档是否一致，请刷新文档列表后重试。')
  await expect(dialog).not.toContainText('读取权限')
  await expect(dialog).not.toContainText('暂无可预览内容')
  expect(state.unexpected).toEqual([])
})

test('source provider unavailability does not offer a permission request', async ({ page }) => {
  const state = await visit(page, [read, meta])
  state.setLinked(true)
  await expect(page.getByRole('button', { name: 'manual.pdf' })).toBeVisible()
  state.previewUnavailable = true
  await page.getByRole('button', { name: 'manual.pdf' }).click()
  await expect(page.getByRole('dialog', { name: 'manual.pdf' })).toContainText('文档来源暂不可用，请检查存储引擎连接后重试。')
  await expect(page.getByRole('dialog', { name: 'manual.pdf' }).getByRole('button', { name: '申请原件读取权限' })).toHaveCount(0)
  await expect(page.locator('iframe, article')).toHaveCount(0)
  expect(state.calls).toContain('GET /api/v1/system/knowledge/source-stream')
  expect(state.unexpected).toEqual([])
})

test('Markdown source preview uses the shared text renderer', async ({ page }) => {
  const state = await visit(page, [create, read, meta])
  await button(page, '新建知识库').click()
  await page.getByRole('dialog').getByRole('textbox').fill('Markdown 预览')
  await button(page, '创建').click()
  await expect(page.getByRole('heading', { name: 'Markdown 预览' })).toBeVisible()
  await button(page, '选择文档').click()
  await page.locator('.el-tree-node').filter({ hasText: 'RustFS 文档' }).first().locator('.el-tree-node__expand-icon').click()
  await page.getByText('manual.md', { exact: true }).first().click()
  const dialog = page.getByRole('dialog', { name: 'manual.md' })
  await expect(dialog).toContainText('# 预览')
  await expect(dialog.locator('pre.text-content')).toContainText('Markdown 文档。')
  expect(state.previewRefs).toContain('business/manual.md')
  expect(state.unexpected).toEqual([])
})

test('create-only user never fetches the library list', async ({ page }) => {
  const state = await visit(page, [create], 'en')
  await button(page, 'New library').click()
  await page.getByRole('dialog').getByRole('textbox').fill('<b>example</b>')
  await button(page, 'Create').click()
  await expect(page.getByText(/Created “<b>example/)).toBeVisible()
  expect(state.calls).toEqual(['POST ' + root])
})

test('no permission does not read libraries or metadata', async ({ page }) => {
  const state = await visit(page, [])
  await expect(page.getByText('无权访问此页面')).toBeVisible()
  expect(state.calls).toEqual([])
})

test('library details expose members and directory tree through existing APIs', async ({ page }) => {
  const state = await visit(page, [read])
  await button(page, '成员与角色').click()
  await expect(page.getByRole('dialog')).toContainText('维护者')
  await page.keyboard.press('Escape')
  await button(page, '目录树').click()
  await expect(page.getByRole('dialog')).toContainText('运行手册')
  expect(state.unexpected).toEqual([])
})

test('list errors remove old rows and retry without Meta access', async ({ page }) => {
  const state = await visit(page, [read])
  await expect(page.getByText(/需要元数据目录读取权限/)).toBeVisible()
  state.down = true
  await button(page, '刷新列表').click()
  await expect(page.getByText(/列表加载失败/)).toBeVisible()
  await expect(page.getByText('水利工程档案')).toHaveCount(0)
  state.down = false
  await button(page, '刷新列表').click()
  await expect(page.getByRole('heading', { name: '水利工程档案' })).toBeVisible()
  expect(state.unexpected).toEqual([])
})

test('an exact batch lookup bypasses the recent limit and never shows a different library', async ({ page }) => {
  const state = await visit(page, [read, meta])
  const requests = []
  await page.route('**' + root + '/2/batches**', route => {
    const req = route.request(), url = new URL(req.url())
    requests.push(req.method() + ' ' + url.pathname + url.search)
    if (url.search) return route.fulfill({ json: { data: [], limit: 20 } })
    const result = completedBatch(revision)
    if (requests.length === 2) result.library = 3
    return route.fulfill({ json: result })
  })
  await button(page, '导入批次').click()
  const dialog = page.getByRole('dialog', { name: '导入批次' })
  await expect(dialog.getByText('暂无可见的已保存批次')).toBeVisible()
  const input = dialog.getByRole('textbox', { name: '输入完整批次号' })
  await input.fill('../' + revision)
  await expect(button(dialog, '按批次号查询')).toBeDisabled()
  await input.press('Enter')
  await input.fill(' ' + revision.toUpperCase() + ' ')
  await button(dialog, '按批次号查询').click()
  await expect(dialog.getByRole('alert')).toBeVisible()
  await expect(dialog.getByText('manual.md')).toHaveCount(0)
  await button(dialog, '刷新批次').click()
  await expect(dialog.getByText('manual.md')).toBeVisible()
  await expect(dialog.getByText(revision)).toBeVisible()
  await button(dialog, '返回批次列表').click()
  await expect(input).toHaveValue('')
  const list = 'GET ' + root + '/2/batches?limit=20'
  const detail = 'GET ' + root + '/2/batches/' + revision
  expect(requests).toEqual([list, detail, detail, list])
  expect(state.unexpected).toEqual([])
})

async function savedBatch(page, edit = false, membership = '23') {
  const state = await visit(page, edit ? [read, meta, 'knowledge.library.update'] : [read, meta], 'zh-cn', 'pdf', membership)
  const record = {
    batch: revision, library: 2, state: 'running', updated_at: '2027-01-01T09:00:00Z',
    cancel_requested: false, unknown_remote_writes: false,
    plan: { entries: [
      { idempotency_key: '7:version', relative_path: '目录/手册.pdf' },
      { idempotency_key: '8:version', relative_path: '目录/草案.md' }
    ] },
    item_states: { '7:version': 'building', '8:version': 'pending' }
  }
  const base = root + '/2/batches'
  const requests = []
  await page.route('**/api/v1/knowledge/libraries/2/batches**', route => {
    const req = route.request(), url = new URL(req.url())
    const call = req.method() + ' ' + url.pathname.slice(base.length) + url.search
    requests.push(call)
    if (req.headers().authorization !== 'Bearer isolated-knowledge') state.unexpected.push('missing auth')
    if (call === 'GET ?limit=20') return route.fulfill({ json: { data: [record], limit: 20 } })
    if (call === 'GET /' + revision) return route.fulfill({ json: record })
    if (call === 'POST /' + revision + '/cancel' && edit) {
      record.item_states['8:version'] = 'canceled'
      return route.fulfill({ json: { ...record, cancel_requested: true, unknown_remote_writes: true } })
    }
    state.unexpected.push(call)
    return route.fulfill({ status: 403, json: {} })
  })
  await expect(button(page, '导入批次')).toBeVisible()
  expect(requests).toEqual([])
  await button(page, '导入批次').click()
  const dialog = page.getByRole('dialog', { name: '导入批次' })
  await expect(dialog.getByText('已处理 0 / 2')).toBeVisible()
  await button(dialog, '查看明细').click()
  await expect(dialog.getByText('目录/手册.pdf')).toBeVisible()
  return { dialog, requests, state, record }
}

test('saved batch progress filters by state locally and reconciles a fresh snapshot', async ({ page }) => {
  const { dialog, requests, state, record } = await savedBatch(page)
  const filters = dialog.getByRole('group', { name: '按文档状态筛选' })
  await button(filters, '索引构建中（1）').click()
  await expect(dialog.getByText('目录/草案.md')).toHaveCount(0)
  await expect(dialog.getByText('目录/手册.pdf')).toBeVisible()
  expect(requests).toEqual(['GET ?limit=20', 'GET /' + revision])

  record.item_states['8:version'] = 'failed'
  await button(dialog, '刷新批次').click()
  await expect(button(filters, '索引构建中（1）')).toHaveAttribute('aria-pressed', 'true')
  await expect(dialog.getByText('已处理 1 / 2')).toBeVisible()
  await button(filters, '失败（1）').click()
  await expect(dialog.getByText('目录/草案.md')).toBeVisible()
  await expect(dialog.getByText('目录/手册.pdf')).toHaveCount(0)
  await button(filters, '索引构建中（1）').click()
  record.item_states['7:version'] = 'succeeded'
  record.state = 'partial_failed'
  await button(dialog, '刷新批次').click()
  await expect(button(filters, '全部状态（2）')).toHaveAttribute('aria-pressed', 'true')
  await expect(dialog.getByText('部分失败')).toBeVisible()
  await expect(dialog.getByRole('listitem')).toHaveCount(2)
  await expect(dialog.getByText('已处理 2 / 2')).toBeVisible()
  expect(requests).toEqual(['GET ?limit=20', ...Array(3).fill('GET /' + revision)])
  expect(state.unexpected).toEqual([])
})

test('saved batch cancellation confirms once and keeps unresolved writes visible', async ({ page }) => {
  const { dialog, requests, state } = await savedBatch(page, true)
  await button(dialog, '索引构建中（1）').click()
  await expect(dialog.getByText('目录/草案.md')).toHaveCount(0)
  await button(dialog, '取消批次').click()
  await expect(dialog.getByText('目录/草案.md')).toBeVisible()
  await expect(button(dialog, '索引构建中（1）')).toBeDisabled()
  await button(dialog, '保留批次').click()
  expect(requests).toEqual(['GET ?limit=20', 'GET /' + revision])
  await button(dialog, '取消批次').click()
  await button(dialog, '确认取消批次').click()
  await expect(dialog.getByText('已处理 1 / 2')).toBeVisible()
  await expect(dialog.getByText('索引构建中', { exact: true })).toBeVisible()
  await expect(dialog.getByText('已取消', { exact: true })).toBeVisible()
  await expect(dialog.getByText(/已请求取消/)).toBeVisible()
  await expect(dialog.getByText(/索引写入结果尚未核实/)).toBeVisible()
  await expect(button(dialog, '取消批次')).toHaveCount(0)
  expect(requests).toEqual(['GET ?limit=20', 'GET /' + revision, 'POST /' + revision + '/cancel'])
  expect(state.unexpected).toEqual([])
})

test('saved batch viewer cannot cancel and permission loss clears all paths', async ({ page }) => {
  const { dialog, state } = await savedBatch(page)
  await expect(button(dialog, '取消批次')).toHaveCount(0)
  await button(dialog, '待处理（1）').click()
  await page.route('**/batches/' + revision, route => route.fulfill({ status: 403, json: {} }))
  await button(dialog, '刷新批次').click()
  await expect(dialog.getByText(/操作未获授权/)).toBeVisible()
  await expect(dialog.getByText(/目录\//)).toHaveCount(0)
  await expect(dialog.getByText(revision)).toHaveCount(0)
  await expect(dialog.getByRole('group', { name: '按文档状态筛选' })).toHaveCount(0)
  expect(state.unexpected).toEqual([])
})

test('saved batch conflict never replays cancellation or offers a stale action', async ({ page }) => {
  const { dialog, state } = await savedBatch(page, true)
  let attempts = 0
  await page.route('**/batches/' + revision + '/cancel', route => {
    attempts++
    return route.fulfill({ status: 409, json: {} })
  })
  await button(dialog, '取消批次').click()
  await button(dialog, '确认取消批次').click()
  await expect(dialog.getByText(/批次状态已变化/)).toBeVisible()
  await expect(button(dialog, '确认取消批次')).toHaveCount(0)
  await button(dialog, '刷新批次').click()
  await expect(button(dialog, '查看明细')).toBeVisible()
  expect(attempts).toBe(1)
  expect(state.unexpected).toEqual([])
})

test('saved batch hides cancellation from library viewers with module update permission', async ({ page }) => {
  const { dialog, state } = await savedBatch(page, true, '24')
  await expect(button(dialog, '取消批次')).toHaveCount(0)
  await button(dialog, '返回批次列表').click()
  await expect(button(dialog, '查看明细')).toBeVisible()
  expect(state.unexpected).toEqual([])
})

async function openGitDocument(page, membership) {
  const state = await visit(page, [read, meta, 'knowledge.library.update'], 'zh-cn', 'markdown', membership)
  state.setLinked(true)
  state.gitGeneration = textRevision
  await button(page, '刷新文档').click()
  await page.getByRole('button', { name: /manual.md/ }).click()
  await expect(page.getByRole('dialog', { name: 'manual.md' })).toBeVisible()
  await page.keyboard.press('Escape')
  return state
}

test('Git background sync separates publication, approval, worker and scoped history', async ({ page }) => {
  const state = await openGitDocument(page, '25')
  const doc = root + '/2/engines/4/items/9'
  const base = doc + '/git-publication'
  let publication = null, approval = 403, enabled = false, items = null
  const mutations = []
  await page.route('**' + doc + '/**', route => {
    const { pathname } = new URL(route.request().url())
    const method = route.request().method()
    if (pathname === base && method === 'GET') return route.fulfill({ body: JSON.stringify(publication), contentType: 'application/json' })
    if (pathname === base + '/' + revision + '/check' && method === 'POST') return route.fulfill({ status: approval })
    if (pathname === base + '/' + revision + '/executions' && method === 'GET') {
      if (state.stopped) return route.fulfill({ status: 409, json: {} })
      return route.fulfill({ json: { enabled, items } })
    }
    mutations.push(method + ' ' + pathname)
    if (pathname === doc + '/generations/' + textRevision + '/git-publication' && method === 'POST') {
      publication = { revision, engine_id: 4, item_id: 9, initial_generation: textRevision, source_format: 'markdown', item_fingerprint: 'a'.repeat(64) }
      return route.fulfill({ status: 201, json: publication })
    }
    if (pathname === base + '/' + revision && method === 'DELETE') {
      publication = null
      return route.fulfill({ status: 204 })
    }
    return route.fallback()
  })
  await button(page, 'Git 后台同步').click()
  const panel = page.getByRole('dialog', { name: /Git 后台同步/ })
  await expect(panel).toContainText('尚未发布')
  await button(panel, '发布配置').click()
  await button(panel, '取消').click()
  expect(mutations).toEqual([])
  await button(panel, '发布配置').click()
  await button(panel, '确认发布').click()
  await expect(panel).toContainText(revision)
  await panel.getByText('来源许可核对信息').click()
  await expect(panel.getByText(textRevision)).toBeVisible()
  await expect(panel.getByText('2 / 4 / 9 · markdown')).toBeVisible()
  await expect(panel).toContainText('核验未通过')
  await expect(panel).toContainText('未开启')
  await expect(panel).toContainText('未安装执行记录查询功能')
  approval = 204
  enabled = true
  items = [{ execution_id: secondRevision, started_at: '2027-01-01T00:00:00Z', trigger_type: 'event',
    duration_ms: 278, status: 'success', result: 'published' }]
  await button(panel, '刷新状态').click()
  await expect(panel).toContainText('核验通过')
  await expect(panel).toContainText('已开启')
  await expect(panel).toContainText('Meta 扫描')
  await expect(panel).toContainText('已更新索引')
  state.stopped = true
  await button(panel, '刷新状态').click()
  await expect(panel).toContainText('配置或原件已变化')
  await expect(panel).not.toContainText('已更新索引')
  await expect(button(panel, '停用配置')).toHaveCount(0)
  state.stopped = false
  approval = 503
  items = []
  await button(panel, '刷新状态').click()
  await expect(panel).toContainText('暂时无法核验')
  await expect(panel).toContainText('尚无执行记录')
  await expect(panel).not.toContainText('已更新索引')
  await button(panel, '停用配置').click()
  await button(panel, '确认停用').click()
  await expect(panel).toContainText('尚未发布')
  expect(mutations).toEqual(['POST ' + doc + '/generations/' + textRevision + '/git-publication', 'DELETE ' + base + '/' + revision])
  expect(state.unexpected).toEqual([])
})

test('Git background sync controls stay hidden for viewers', async ({ page }) => {
  await openGitDocument(page, '24')
  await expect(button(page, 'Git 后台同步')).toHaveCount(0)
})

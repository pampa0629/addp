import { expect, test } from '@playwright/test'
import { mockHostNodesAPI } from './host-nodes.fixture'

const path = '/format-plugins'
const tenantEndpoint = '/api/v1/system/tenant/format-activations'
const platformEndpoint = '/api/v1/system/platform/format-releases'
const hostsEndpoint = `${platformEndpoint}/hosts`
const formatID = 'well_log_las'
const pluginID = 'geology.well-log-las'
const digest = 'sha256:' + 'a'.repeat(64)
const evidence = { plugin_id: pluginID, version: '1.0.0', protocol: 'addp.format.table/v1', manifest_digest: digest }
const discovered = {
  protocol: evidence.protocol, descriptor: {
    id: 'field.sample', version: '1', format: 'field_sample', identification: { extensions: ['.field'] }, data_type: 'table', layouts: ['single']
  }
}
const core = method => ({ method, runtime_required: false })
const host = (method, status = 'available') => ({ method, runtime_required: true, status })
const tableOperations = {
  identify: core('candidate'), metadata: host('inspect'), read: host('rows'), preview: host('sample'), write: core('undeclared')
}
const release = {
  operations: { ...tableOperations, identify: host('probe'), write: core('unsupported') },
  plugin_id: pluginID,
  format_id: formatID,
  release_version: '1.0.0',
  manifest_digest: digest,
  extensions: ['.las'],
  approved: true,
  runtime_status: 'available',
  runtime_available: true,
  runtime_hosts: [{ engine_id: 6, engine_name: 'GeoPython', status: 'online', available: true }]
}

async function fixture(page, scope, permissions, initialChoice, extraCatalog = [], extraChoices = []) {
  await mockHostNodesAPI(page, { scope, permissions })
  await page.route('**/api/v1/system/auth/context', route => route.fulfill({
    json: {
      principal: { id: '1', type: 'user' },
      context: { type: scope, ...(scope === 'tenant' ? { tenant_id: '3', tenant_membership_id: '4' } : {}) },
      authorization: { role_assignments: [{ scope: { type: scope, ...(scope === 'tenant' ? { tenant_id: '3' } : {}) }, permissions }] }
    }
  }))
  const { runtime_hosts, ...tenantRelease } = release
  let choice = { ...tenantRelease, engine_id: 6, engine_name: 'GeoPython', ...initialChoice }
  let platformRelease = null
  const capability = {
    format_id: 'feather',
    operations: tableOperations,
    descriptor: { id: 'builtin-feather', data_type: 'table', layouts: ['single'], identification: { extensions: ['.feather', '.arrow'] } },
    runtime_bound: true,
    runtime_capabilities: ['table'],
    runtime_status: 'available',
    runtime_available: true,
    runtime_hosts: [{ engine_id: 6, engine_name: 'GeoPython', status: 'online', available: true }],
    external_table_override: false
  }
  const builtinCapability = {
    format_id: 'csv',
    operations: {
      identify: core('candidate'), metadata: core('inspect'), read: core('rows'), preview: core('sample'), write: core('rows')
    },
    descriptor: { id: 'builtin-csv', identification: { extensions: ['.csv'] }, data_type: 'table', layouts: ['single'] },
    origin: 'system',
    management_kind: 'builtin',
    runtime_required: false,
    registration_scope: 'core',
    runtime_bound: false,
    runtime_capabilities: [],
    runtime_status: 'not_required',
    runtime_available: true,
    runtime_hosts,
    external_table_override: false
  }
  capability.origin = 'system'
  capability.management_kind = 'format_plugin'
  capability.runtime_required = true
  capability.registration_scope = 'system'
  const requests = []
  await page.route('**/api/v1/system/**/format-**', route => {
    const request = route.request()
    const url = new URL(request.url())
    const method = request.method()
    requests.push({ method, path: url.pathname, query: Object.fromEntries(url.searchParams), body: request.postDataJSON() })
    if (url.pathname === hostsEndpoint && method === 'GET') {
      return route.fulfill({ json: [
        { id: 6, name: 'GeoPython', connection_status: 'online', releases: [evidence] },
        { id: 17, name: 'Independent', engine_type: 'format_runtime', origin: 'https://formats.example.org:443', connection_status: 'online', releases: [
          { ...evidence, plugin_id: 'field.sample', version: '1', manifest: discovered }
        ] }
      ] })
    }
    if (url.pathname.endsWith('/format-releases/capabilities') || url.pathname.endsWith('/format-activations/capabilities')) {
      return route.fulfill({ json: [builtinCapability, capability, ...extraCatalog] })
    }
    if (url.pathname.startsWith(tenantEndpoint)) {
      if (method === 'PUT') choice = { ...choice, selected: true }
      if (method === 'DELETE') choice = { ...choice, selected: false, available: true }
    } else {
      if (method === 'PUT') platformRelease = release
      if (method === 'DELETE') platformRelease = { ...release, approved: false }
    }
    if (method !== 'GET') return route.fulfill({ status: 204 })
    const query = (url.searchParams.get('search') || '').toLowerCase()
    const records = url.pathname === tenantEndpoint ? [choice, ...extraChoices] : [platformRelease]
    const data = records.map(row => {
      if (!row?.operations) return row
      const status = url.pathname === tenantEndpoint
        ? !row.selected ? 'not_enabled' : row.available ? 'enabled' : 'offline'
        : row.approved ? 'approved' : 'withdrawn'
      const operations = Object.fromEntries(Object.entries(row.operations).map(([key, op]) =>
        [key, op.runtime_required ? { ...op, status } : op]))
      return { ...row, operations }
    }).filter(row =>
      row && [row.format_id, row.plugin_id, row.release_version].some(value => value.toLowerCase().includes(query))
    )
    const current = Number(url.searchParams.get('page') || 1)
    const size = Number(url.searchParams.get('page_size') || 20)
    return route.fulfill({ json: {
      data: data.slice((current - 1) * size, current * size), total: data.length,
      page: current, page_size: size, total_pages: Math.ceil(data.length / size)
    } })
  })
  return requests
}

test('tenant can pause an unavailable saved choice and start a current deployment', async ({ page }) => {
  const requests = await fixture(page, 'tenant', ['system.format_activation.update'], { selected: true, available: false })
  await page.goto(path)
  await expect(page.getByRole('heading', { name: '格式插件', exact: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: /内置格式/ })).toBeVisible()
  await page.getByRole('tab', { name: /系统插件/ }).click()
  await expect(page.getByRole('region', { name: '系统插件', exact: true }).getByText('能力范围', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /内置格式/ }).click()
  await expect(page.getByRole('region', { name: '内置格式', exact: true }).getByText('csv', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /系统插件/ }).click()
  await expect(page.getByRole('region', { name: '系统插件', exact: true }).getByText('GeoPython (#6)', { exact: true })).toBeVisible()
  await page.getByRole('region', { name: '系统插件', exact: true }).getByRole('button', { name: '查看详情', exact: true }).click()
  const details = page.locator('.el-drawer').filter({ visible: true })
  await expect(details.getByText('格式详情 · feather', { exact: true })).toBeVisible()
  await expect(details.getByText('表格读取', { exact: true })).toBeVisible()
  await expect(details.getByText('GeoPython (#6)', { exact: true })).toBeVisible()
  await details.getByRole('button', { name: '关闭此对话框' }).click()
  await page.getByRole('tab', { name: /用户插件/ }).click()
  await expect(page.getByText('已选择，暂不可用')).toBeVisible()
  await expect(page.getByText('.las', { exact: true })).toBeVisible()
  await page.getByRole('region', { name: '用户插件', exact: true }).getByRole('button', { name: '查看详情', exact: true }).click()
  const releaseDetails = page.locator('.el-drawer').filter({ visible: true })
  await expect(releaseDetails.getByText('格式详情 · well_log_las', { exact: true })).toBeVisible()
  await expect(releaseDetails.getByText(pluginID, { exact: true })).toBeVisible()
  await expect(releaseDetails.getByText('.las', { exact: true })).toBeVisible()
  await releaseDetails.getByRole('button', { name: '关闭此对话框' }).click()
  await expect(page.getByRole('button', { name: '核准发布' })).toHaveCount(0)
  await page.getByRole('button', { name: '暂停', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '暂停', exact: true }).click()
  await expect(page.getByText('可启用', { exact: true })).toBeVisible()
  await expect(page.getByRole('tabpanel').getByText('未启用', { exact: true })).toHaveCount(4)
  await page.getByRole('button', { name: '启动', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '启动', exact: true }).click()
  await expect(page.getByRole('region', { name: '用户插件', exact: true }).getByText('已启用', { exact: true })).toBeVisible()
  expect(requests.filter(item => item.method !== 'GET')).toEqual([
    { method: 'DELETE', path: `${tenantEndpoint}/${formatID}`, query: {}, body: null },
    { method: 'PUT', path: `${tenantEndpoint}/${formatID}`, query: {}, body: { engine_id: 6, plugin_id: pluginID } }
  ])
  expect(requests[0]).toMatchObject({ method: 'GET', path: tenantEndpoint, query: { page: '1', page_size: '20' } })
})

test('format plugin list searches by plugin identity', async ({ page }) => {
  const requests = await fixture(page, 'tenant', ['system.format_activation.update'])
  await page.goto(path)
  const search = page.getByLabel('搜索格式、插件或版本')
  await search.fill('well-log')
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  await page.getByRole('tab', { name: /用户插件/ }).click()
  await expect(page.getByText(pluginID)).toBeVisible()
  expect(requests.some(item => item.method === 'GET' && item.query.search === 'well-log')).toBe(true)
})

test('unified search filters every format tab', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'])
  await page.goto(path)
  const search = page.getByLabel('搜索格式、插件或版本')
  await search.fill('well-log')
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  await page.getByRole('tab', { name: /用户插件/ }).click()
  await expect(page.getByText(pluginID, { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /内置格式/ }).click()
  await expect(page.getByRole('region', { name: '内置格式', exact: true }).getByText('csv', { exact: true })).toHaveCount(0)
  await page.getByRole('tab', { name: /系统插件/ }).click()
  await expect(page.getByRole('region', { name: '系统插件', exact: true }).getByText('feather', { exact: true })).toHaveCount(0)
})

test('all tabs share the same columns, format details and action placement', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'], { selected: true, available: true })
  await page.goto(path)
  let firstLayout
  for (const [name, id, extensions, runtime, state] of [
    ['内置格式', 'csv', '.csv', 'ADDP 核心', '已登记'],
    ['系统插件', 'feather', '.feather, .arrow', 'GeoPython (#6)', '全部可用'],
    ['用户插件', formatID, '.las', 'GeoPython (#6)', '已启用']
  ]) {
    await page.getByRole('tab', { name }).click()
    const panel = page.getByRole('tabpanel')
    await expect(panel.getByRole('columnheader')).toHaveText([
      '格式 ID', '扩展名', '能力范围', '运行环境', '状态', '操作', '识别', '元数据提取', '读取', '预览', '写入'
    ])
    const row = panel.getByRole('row').filter({ has: page.getByText(id, { exact: true }) })
    for (const text of [extensions, '表格 · 单文件', runtime, state]) {
      await expect(row.getByText(text, { exact: true })).toBeVisible()
    }
    const operations = row.getByRole('cell').filter({ has: page.locator('[title].format-plugins__method') })
    const expected = {
      csv: ['规则匹配', '可提取', '连续行', '样本', '表格'],
      feather: ['规则匹配', '可提取Runtime', '连续行Runtime', '样本Runtime', '未声明'],
      well_log_las: ['内容探测Runtime', '可提取Runtime', '连续行Runtime', '样本Runtime', '不支持']
    }
    await expect(operations).toHaveText(expected[id])
    await expect(row.getByRole('button', { name: /启动|暂停|撤回/ })).toHaveCount(name === '用户插件' ? 1 : 0)
    const measure = () => row.getByRole('cell').evaluateAll(cells => cells.map(cell => {
      const { x, width, height } = cell.getBoundingClientRect()
      return [x, width, height]
    }))
    firstLayout ??= await measure()
    expect(firstLayout).toHaveLength(10)
    await expect.poll(measure).toEqual(firstLayout)
    await row.getByRole('button', { name: '查看详情' }).click()
    const drawer = page.getByRole('dialog')
    await expect(drawer.getByText('格式详情 · ' + id)).toBeVisible()
    await expect(drawer.getByText(extensions, { exact: true })).toBeVisible()
    await expect(drawer.getByText(runtime, { exact: true })).toBeVisible()
    const summary = drawer.getByRole('region', { name: '格式处理能力' })
    await expect(summary.getByRole('term')).toHaveText(['识别', '元数据提取', '读取', '预览', '写入'])
    await expect(summary.getByText(name === '用户插件' ? '绑定生效' : '可用', { exact: true })).toHaveCount({ csv: 0, feather: 3, well_log_las: 4 }[id])
    if (name === '内置格式') await expect(drawer.getByText(/GeoPython/)).toHaveCount(0)
    await drawer.getByRole('button', { name: '关闭此对话框' }).click()
    await expect(drawer).toBeHidden()
  }
})

test('local pagination survives tab switches and search resets the page', async ({ page }) => {
  const extra = Array.from({ length: 20 }, (_, index) => ({
    format_id: 'item_' + index, management_kind: 'builtin', descriptor: { data_type: 'media', layouts: ['single'] }
  }))
  const requests = await fixture(page, 'tenant', ['system.format_activation.update'], {}, extra)
  await page.goto(path)
  const panel = page.getByRole('tabpanel')
  await panel.locator('.btn-next').click()
  await expect(panel.getByText('item_19')).toBeVisible()
  await page.getByRole('tab', { name: /系统插件/ }).click()
  await expect(panel.getByText('feather', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /内置格式/ }).click()
  await expect(panel.getByText('item_19')).toBeVisible()
  expect(requests.filter(item => item.path === tenantEndpoint)).toHaveLength(1)
  await page.getByLabel('搜索格式、插件或版本').fill('CSV')
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  await expect(panel.getByText('csv', { exact: true })).toBeVisible()
  await expect(page.getByText('共匹配 1 条格式记录')).toBeVisible()
  await expect(panel.getByText('item_19')).toHaveCount(0)
})

test('user plugins keep server pagination and reset to the first search page', async ({ page }) => {
  const choices = Array.from({ length: 20 }, (_, index) => ({
    ...release, format_id: 'custom_' + index, engine_id: 6, engine_name: 'GeoPython'
  }))
  const requests = await fixture(page, 'tenant', ['system.format_activation.update'], {}, [], choices)
  await page.goto(path)
  await page.getByRole('tab', { name: /用户插件/ }).click()
  const panel = page.getByRole('tabpanel')
  await panel.locator('.btn-next').click()
  await expect(panel.getByText('custom_19', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /内置格式/ }).click()
  await page.getByRole('tab', { name: /用户插件/ }).click()
  await expect(panel.getByText('custom_19', { exact: true })).toBeVisible()
  await page.getByLabel('搜索格式、插件或版本').fill(formatID)
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  await expect(panel.getByText(formatID, { exact: true })).toBeVisible()
  expect(requests.filter(item => item.path === tenantEndpoint).map(item => item.query.page)).toEqual(['1', '2', '1'])
})

test('system plugin without a host stays listed and cannot be activated', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'], {}, [{
    operations: { ...tableOperations, metadata: host('inspect', 'missing'), read: host('slice', 'missing'), preview: host('slice', 'missing') },
    format_id: 'netcdf', origin: 'system', management_kind: 'format_plugin', runtime_required: true,
    descriptor: { id: 'builtin-netcdf', data_type: 'container', layouts: ['single'] },
    runtime_hosts: [], runtime_available: false, runtime_status: 'unavailable', runtime_capabilities: ['container_slice']
  }])
  await page.goto(path)
  await page.getByRole('tab', { name: /系统插件/ }).click()
  const panel = page.getByRole('tabpanel')
  await panel.getByText('全部 Runtime 状态').click()
  await page.getByRole('option', { name: '暂不可用' }).click()
  const row = panel.getByRole('row').filter({ hasText: 'netcdf' })
  await expect(row.getByText('暂无可用宿主')).toBeVisible()
  await expect(row.getByText('暂不可用')).toBeVisible()
  await expect(row.getByRole('button')).toHaveCount(1)
  await expect(row.getByRole('button', { name: '查看详情' })).toBeVisible()
  await expect(panel.getByText('feather', { exact: true })).toHaveCount(0)
  await row.getByRole('button', { name: '查看详情' }).click()
  const summary = page.getByRole('region', { name: '格式处理能力' })
  await expect(summary.getByText('切片', { exact: true })).toHaveCount(2)
  await expect(summary.getByText('没有承载 Runtime', { exact: true })).toHaveCount(3)
  await expect(summary.getByText('ADDP 核心', { exact: true })).toHaveCount(1)
})

test('a missing deployment does not inherit table operations from the extension or version', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'], {
    operations: null, selected: true, available: false, runtime_available: false, runtime_status: 'missing'
  })
  await page.goto(path)
  await page.getByRole('tab', { name: /用户插件/ }).click()
  const panel = page.getByRole('tabpanel')
  await expect(panel.getByText('未知', { exact: true })).toHaveCount(5)
  await expect(panel.getByText('表格 · 单文件')).toHaveCount(0)
  await expect(panel.getByRole('button', { name: '暂停' })).toBeVisible()
  await panel.getByRole('button', { name: '查看详情' }).click()
  const drawer = page.getByRole('dialog')
  await expect(drawer.getByText('未知', { exact: true })).toHaveCount(5)
  await expect(drawer.getByText('识别与只读访问')).toHaveCount(0)
})

test('system plugins can be narrowed by capability', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'])
  await page.goto(path)
  await page.getByRole('tab', { name: /系统插件/ }).click()
  await expect(page.getByText('显示 1 / 1 个格式', { exact: true })).toBeVisible()
  const capabilityFilters = page.getByRole('group', { name: 'Runtime 格式筛选' })
  await capabilityFilters.getByText('按能力筛选', { exact: true }).click()
  await page.getByRole('option', { name: '表格读取', exact: true }).click()
  await expect(page.getByText('显示 1 / 1 个格式', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '重置', exact: true }).last().click()
  await expect(capabilityFilters.getByRole('combobox').first()).toBeVisible()
})

test('platform approval submits the verified image digest and withdrawal uses the exact version', async ({ page }) => {
  const requests = await fixture(page, 'platform', ['system.format_release.update'])
  const manifest = { protocol: 'addp.format.table/v1', descriptor: { id: pluginID, version: release.release_version, format: formatID } }
  await page.goto(path)
  await page.getByRole('tab', { name: /用户插件/ }).click()
  await page.getByRole('button', { name: '核准发布' }).click()
  const dialog = page.getByRole('dialog')
  await expect(page.getByRole('button', { name: '登记 Runtime' })).toHaveCount(0)
  await dialog.locator('.el-select').click()
  await page.getByText('GeoPython (#6) · online', { exact: true }).click()
  await dialog.getByLabel('部署制品摘要').fill(digest)
  await dialog.getByLabel('插件清单（JSON）').fill('{invalid')
  const approve = dialog.getByRole('button', { name: '核准发布' })
  await expect(approve).toBeDisabled()
  await dialog.getByText('已核对实际部署的制品与此摘要一致').click()
  await approve.click()
  await expect(dialog.getByText('请输入有效的 JSON 对象。')).toBeVisible()
  expect(requests.filter(item => item.method === 'PUT')).toHaveLength(0)
  await dialog.getByLabel('插件清单（JSON）').fill(JSON.stringify(manifest))
  await expect(approve).toBeDisabled()
  await dialog.getByText('已核对实际部署的制品与此摘要一致').click()
  await approve.click()
  await expect(page.getByText('已核准', { exact: true })).toBeVisible()
  await expect(page.getByRole('tabpanel').getByText('不支持', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '撤回', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '撤回', exact: true }).click()
  await expect(page.getByText('已撤回', { exact: true })).toBeVisible()
  await expect(page.getByRole('tabpanel').getByText('发布已撤回', { exact: true })).toHaveCount(4)
  expect(requests.filter(item => item.method !== 'GET')).toEqual([
    { method: 'PUT', path: platformEndpoint, query: {}, body: { engine_id: 6, manifest_digest: digest, manifest } },
    { method: 'DELETE', path: `${platformEndpoint}/${pluginID}`, query: { version: '1.0.0' }, body: null }
  ])
})

test('an ordinary tenant user cannot open the page or read either management list', async ({ page }) => {
  const requests = await fixture(page, 'tenant', ['system.engine.read'])
  await page.goto(path)
  await expect(page).not.toHaveURL(/format-plugins$/)
  await expect(page.getByRole('heading', { name: '格式插件', exact: true })).toHaveCount(0)
  expect(requests).toEqual([])
})

test('partial system plugin shows per-host gaps without disabling core writes', async ({ page }) => {
  const read = {
    ...host('child_rows', 'unavailable'),
    required_operators: ['vector_dataset.read_open', 'vector_dataset.read_batch', 'vector_dataset.read_close'],
    hosts: [
      { engine_id: 6, status: 'missing_operators', missing_operators: ['vector_dataset.read_close'] },
      { engine_id: 8, status: 'workflow_only', workflow_only: ['vector_dataset.read_batch'] }
    ]
  }
  await fixture(page, 'tenant', ['system.format_activation.update'], {}, [{
    format_id: 'kml', origin: 'system', management_kind: 'format_plugin', runtime_required: true,
    operations: {
      identify: core('candidate'), metadata: { ...host('inspect'), required_operators: ['vector_dataset.inspect'],
        hosts: [{ engine_id: 6, status: 'available' }, { engine_id: 8, status: 'discovery_failed' }] },
      read, preview: { ...read, method: 'child_sample' }, write: core('rows')
    },
    descriptor: { id: 'builtin-kml', data_type: 'table', layouts: ['single'] },
    runtime_hosts: [...release.runtime_hosts, { engine_id: 8, engine_name: 'Runtime B', status: 'online', available: true }],
    runtime_available: false, runtime_status: 'partial', runtime_capabilities: ['scope_table_read']
  }])
  await page.goto(path)
  await page.getByRole('tab', { name: /系统插件/ }).click()
  const panel = page.getByRole('tabpanel')
  await panel.getByText('全部 Runtime 状态').click()
  await page.getByRole('option', { name: '部分可用' }).click()
  await expect(panel.getByText('feather', { exact: true })).toHaveCount(0)
  const row = panel.getByRole('row').filter({ hasText: 'kml' })
  await expect(row.getByText('部分可用', { exact: true })).toBeVisible()
  await expect(row.locator('.format-plugins__method')).toHaveText(['规则匹配', '可提取Runtime', '子表 / 图层暂不可用', '子表样本暂不可用', '表格'])
  await row.getByRole('button', { name: '查看详情' }).click()
  const summary = page.getByRole('region', { name: '格式处理能力' })
  await expect(summary.getByText('GeoPython · #6 · 缺少算子 · vector_dataset.read_close')).toHaveCount(2)
  await expect(summary.getByText('Runtime B · #8 · 仅限工作流 · vector_dataset.read_batch')).toHaveCount(2)
  await expect(summary.getByText('Runtime B · #8 · 算子核验失败')).toBeVisible()
  await expect(summary.getByText('ADDP 核心', { exact: true })).toHaveCount(2)
})

test('platform registers an independent reader and approves only a separately verified release', async ({ page }) => {
  const requests = await fixture(page, 'platform', ['system.format_release.update', 'platform.engine_deployment.create'])
  await page.goto(path)
  await page.getByRole('button', { name: '登记 Runtime' }).click()
  const form = page.getByRole('dialog', { name: '登记 Runtime' })
  await form.getByLabel('Runtime 名称').fill('Independent')
  await form.getByLabel('HTTPS 地址').fill('http://formats.example.org')
  const register = form.getByRole('button', { name: '登记并发现格式' })
  await expect(register).toBeDisabled()
  await form.getByLabel('HTTPS 地址').fill('https://formats.example.org')
  await register.click()
  const dialog = page.getByRole('dialog', { name: '核准发布' })
  const select = dialog.locator('.el-select').first()
  await select.click()
  await page.getByText('Independent (#17) · online', { exact: true }).click()
  await expect(dialog.getByText('https://formats.example.org:443')).toBeVisible()
  await expect(dialog.getByText('.field', { exact: true })).toBeVisible()
  await expect(dialog.getByRole('textbox', { name: '插件清单（JSON）' })).toHaveCount(0)
  const input = dialog.getByLabel('部署制品摘要')
  await expect(input).toHaveValue('')
  await input.fill('sha256:' + 'b'.repeat(64))
  await dialog.getByText('已核对实际部署的制品与此摘要一致').click()
  const approve = dialog.getByRole('button', { name: '核准发布' })
  await expect(approve).toBeDisabled()
  await expect(dialog.getByText('与 Runtime 报告的摘要不一致。')).toBeVisible()
  await select.click()
  await page.getByText('GeoPython (#6) · online', { exact: true }).click()
  await expect(input).toHaveValue('')
  await expect(dialog.getByRole('checkbox')).not.toBeChecked()
  await select.click()
  await page.getByText('Independent (#17) · online', { exact: true }).click()
  await input.fill(digest)
  await dialog.getByText('已核对实际部署的制品与此摘要一致').click()
  await approve.click()
  await expect(dialog).toBeHidden()
  expect(requests.filter(item => item.method !== 'GET')).toEqual([
    { method: 'POST', path: hostsEndpoint, query: {}, body: { name: 'Independent', origin: 'https://formats.example.org' } },
    { method: 'PUT', path: platformEndpoint, query: {}, body: { engine_id: 17, manifest_digest: digest, manifest: discovered } }
  ])
})

test('GIM stays searchable under Model3D without a registered host', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'], {}, [{
    operations: {
      identify: { ...host('probe', 'missing'), required_operators: ['gim_probe'] },
      metadata: { ...host('inspect', 'missing'), required_operators: ['gim_inspect'] },
      read: { ...host('inventory', 'missing'), required_operators: ['gim_inventory'] },
      preview: { ...host('inventory', 'missing'), required_operators: ['gim_inventory'] }, write: core('undeclared')
    },
    format_id: 'gim', origin: 'system', management_kind: 'format_plugin', runtime_required: true,
    descriptor: { id: 'builtin-gim', data_type: 'model_3d', layouts: ['single'], identification: { extensions: ['.gim'] } },
    runtime_hosts: [], runtime_available: false, runtime_status: 'missing', runtime_capabilities: ['format_detection', 'model_3d_info']
  }])
  await page.goto(path)
  await page.getByRole('tab', { name: /系统插件/ }).click()
  await page.getByLabel('搜索格式、插件或版本').fill('Model3D')
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  const panel = page.getByRole('tabpanel')
  await expect(panel.getByText('feather', { exact: true })).toHaveCount(0)
  const row = panel.getByRole('row').filter({ hasText: '.gim' })
  await expect(row.getByText('未注册 Model3D')).toBeVisible()
  await row.getByRole('button', { name: '查看详情' }).click()
  const summary = page.getByRole('region', { name: '格式处理能力' })
  await expect(summary.getByText('gim_probe')).toBeVisible()
  await expect(summary.getByText('gim_inspect')).toBeVisible()
  await expect(summary.getByText('工程清册', { exact: true })).toHaveCount(2)
  await expect(summary.getByText('未声明', { exact: true })).toHaveCount(1)
})

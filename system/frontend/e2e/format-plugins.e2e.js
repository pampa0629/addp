import { expect, test } from '@playwright/test'
import { mockHostNodesAPI } from './host-nodes.fixture'

const path = '/format-plugins'
const tenantEndpoint = '/api/v1/system/tenant/format-activations'
const platformEndpoint = '/api/v1/system/platform/format-releases'
const hostsEndpoint = `${platformEndpoint}/hosts`
const formatID = 'well_log_las'
const pluginID = 'geology.well-log-las'
const digest = 'sha256:' + 'a'.repeat(64)
const release = {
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

async function fixture(page, scope, permissions, initialChoice) {
  await mockHostNodesAPI(page, { scope, permissions })
  await page.route('**/api/v1/system/auth/context', route => route.fulfill({
    json: {
      principal: { id: '1', type: 'user' },
      context: { type: scope, ...(scope === 'tenant' ? { tenant_id: '3', tenant_membership_id: '4' } : {}) },
      authorization: { role_assignments: [{ scope: { type: scope, ...(scope === 'tenant' ? { tenant_id: '3' } : {}) }, permissions }] }
    }
  }))
  let choice = { ...release, engine_id: 6, engine_name: 'GeoPython', ...initialChoice }
  let platformRelease = null
  const capability = {
    format_id: formatID,
    descriptor: { i18n_key: 'formats.well_log_las' },
    runtime_bound: true,
    runtime_capabilities: ['table'],
    runtime_status: 'available',
    runtime_available: true,
    runtime_hosts: [{ engine_id: 6, engine_name: 'GeoPython', status: 'online', available: true }],
    external_table_override: false
  }
  const builtinCapability = {
    format_id: 'csv',
    descriptor: { i18n_key: 'formats.csv', data_type: 'table', layouts: ['single'] },
    origin: 'system',
    management_kind: 'builtin',
    runtime_required: false,
    registration_scope: 'core',
    runtime_bound: false,
    runtime_capabilities: ['table'],
    runtime_status: 'not_required',
    runtime_available: true,
    runtime_hosts: [],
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
      return route.fulfill({ json: [{ id: 6, name: 'GeoPython', connection_status: 'online' }] })
    }
    if (url.pathname.endsWith('/format-releases/capabilities') || url.pathname.endsWith('/format-activations/capabilities')) {
      return route.fulfill({ json: [builtinCapability, capability] })
    }
    if (url.pathname.startsWith(tenantEndpoint)) {
      if (method === 'PUT') choice = { ...choice, selected: true }
      if (method === 'DELETE') choice = { ...choice, selected: false, available: true }
    } else {
      if (method === 'PUT') platformRelease = release
      if (method === 'DELETE') platformRelease = { ...release, approved: false }
    }
    if (method !== 'GET') return route.fulfill({ status: 204 })
    const data = url.pathname === tenantEndpoint ? [choice] : (platformRelease ? [platformRelease] : [])
    return route.fulfill({ json: { data, total: data.length, page: 1, page_size: 20, total_pages: Math.ceil(data.length / 20) } })
  })
  return requests
}

test('tenant can pause an unavailable saved choice and start a current deployment', async ({ page }) => {
  const requests = await fixture(page, 'tenant', ['system.format_activation.update'], { selected: true, available: false })
  await page.goto(path)
  await expect(page.getByRole('heading', { name: '格式插件', exact: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: /内置格式/ })).toBeVisible()
  await page.getByRole('tab', { name: /系统格式插件/ }).click()
  await expect(page.locator('section[aria-labelledby="system-format-plugins-title"]').getByText('能力范围', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /内置格式/ }).click()
  await expect(page.locator('section[aria-labelledby="builtin-formats-title"]').getByText('csv', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /系统格式插件/ }).click()
  await expect(page.locator('section[aria-labelledby="system-format-plugins-title"]').getByText('GeoPython (#6)', { exact: true })).toBeVisible()
  await page.locator('section[aria-labelledby="system-format-plugins-title"]').getByRole('button', { name: '查看详情', exact: true }).click()
  const details = page.locator('.el-drawer').filter({ visible: true })
  await expect(details.getByText('Runtime 能力详情 · well_log_las', { exact: true })).toBeVisible()
  await expect(details.getByText('单文件表格', { exact: true })).toBeVisible()
  await expect(details.getByText('GeoPython (#6)', { exact: true })).toBeVisible()
  await details.getByRole('button', { name: '关闭此对话框' }).click()
  await page.getByRole('tab', { name: /用户 \/ 第三方格式插件/ }).click()
  await expect(page.getByText('已选择，暂不可用')).toBeVisible()
  await expect(page.getByText('.las', { exact: true })).toBeVisible()
  await page.locator('section[aria-labelledby="external-formats-title"]').getByRole('button', { name: '查看详情', exact: true }).click()
  const releaseDetails = page.locator('.el-drawer').filter({ visible: true })
  await expect(releaseDetails.getByText('插件发布详情 · well_log_las', { exact: true })).toBeVisible()
  await expect(releaseDetails.getByText(pluginID, { exact: true })).toBeVisible()
  await expect(releaseDetails.getByText('.las', { exact: true })).toBeVisible()
  await releaseDetails.getByRole('button', { name: '关闭此对话框' }).click()
  await expect(page.getByRole('button', { name: '核准发布' })).toHaveCount(0)
  await page.getByRole('button', { name: '暂停', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '暂停', exact: true }).click()
  await expect(page.getByText('可启用', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '启动', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '启动', exact: true }).click()
  await expect(page.locator('section[aria-labelledby="external-formats-title"]').getByText('已启用', { exact: true })).toBeVisible()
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
  await page.getByRole('tab', { name: /用户 \/ 第三方格式插件/ }).click()
  await expect(page.getByText(pluginID)).toBeVisible()
  expect(requests.some(item => item.method === 'GET' && item.query.search === 'well-log')).toBe(true)
})

test('unified search filters every format tab', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'])
  await page.goto(path)
  const search = page.getByLabel('搜索格式、插件或版本')
  await search.fill('well-log')
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  await page.getByRole('tab', { name: /用户 \/ 第三方格式插件/ }).click()
  await expect(page.getByText(pluginID, { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: /内置格式/ }).click()
  await expect(page.locator('section[aria-labelledby="builtin-formats-title"]').getByText('csv', { exact: true })).toHaveCount(0)
  await page.getByRole('tab', { name: /系统格式插件/ }).click()
  await expect(page.locator('section[aria-labelledby="system-format-plugins-title"]').getByText(formatID, { exact: true })).toHaveCount(0)
})

test('runtime-bound formats can be narrowed by capability', async ({ page }) => {
  await fixture(page, 'tenant', ['system.format_activation.update'])
  await page.goto(path)
  await page.getByRole('tab', { name: /系统格式插件/ }).click()
  await expect(page.getByText('显示 1 / 1 个格式', { exact: true })).toBeVisible()
  const capabilityFilters = page.getByRole('group', { name: 'Runtime 格式筛选' })
  await capabilityFilters.getByText('按能力筛选', { exact: true }).click()
  await page.getByRole('option', { name: '单文件表格', exact: true }).click()
  await expect(page.getByText('显示 1 / 1 个格式', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '重置', exact: true }).last().click()
  await expect(capabilityFilters.getByRole('combobox').first()).toBeVisible()
})

test('platform approval submits the verified image digest and withdrawal uses the exact version', async ({ page }) => {
  const requests = await fixture(page, 'platform', ['system.format_release.update'])
  const manifest = { protocol: 'addp.format.table/v1', descriptor: { id: pluginID, version: release.release_version, format: formatID } }
  await page.goto(path)
  await page.getByRole('tab', { name: /用户 \/ 第三方格式插件/ }).click()
  await page.getByRole('button', { name: '核准发布' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.locator('.el-select').click()
  await page.getByText('GeoPython (#6) · online', { exact: true }).click()
  await dialog.getByLabel('OCI 镜像摘要').fill(digest)
  await dialog.getByLabel('插件清单（JSON）').fill('{invalid')
  const approve = dialog.getByRole('button', { name: '核准发布' })
  await expect(approve).toBeDisabled()
  await dialog.getByText('已核对宿主实际运行的镜像与此摘要一致').click()
  await approve.click()
  await expect(dialog.getByText('请输入有效的 JSON 对象。')).toBeVisible()
  expect(requests.filter(item => item.method === 'PUT')).toHaveLength(0)
  await dialog.getByLabel('插件清单（JSON）').fill(JSON.stringify(manifest))
  await approve.click()
  await expect(page.getByText('已核准', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '撤回', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '撤回', exact: true }).click()
  await expect(page.getByText('已撤回', { exact: true })).toBeVisible()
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

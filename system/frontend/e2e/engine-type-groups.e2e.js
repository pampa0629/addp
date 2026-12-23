import { resolve } from 'node:path'
import { expect, test } from '@playwright/test'
import { browserTestOrigin } from '../../../common-frontend/basic/src/utils/browserTestIsolation.mjs'

test.use({ timezoneId: 'Asia/Shanghai' })

const descriptor = (type, displayName, family, port = 5432) => ({
  type, display_name: displayName, origin: 'general', registration_group: family,
  capabilities: { schema_version: 'engine.capabilities/v1', engine_type: type, engine_family: family },
  connection_spec: { schema_version: 'engine.connection/v1', fields: [
    { key: 'host', label_key: 'storageEngine.host', input: 'text', default: 'localhost', required: true },
    { key: 'port', label_key: 'storageEngine.port', input: 'number', default: port }
  ] }
})
const sparkDescriptor = {
  ...descriptor('spark', 'Apache Spark', 'compute', 7077),
  connection_spec: { schema_version: 'engine.connection/v1', fields: [
    { key: 'host', label_key: 'storageEngine.host', input: 'text', default: 'localhost', required: true, identity: true },
    { key: 'port', label_key: 'storageEngine.sparkMasterPort', input: 'number', default: 7077, required: true, identity: true },
    { key: 'web_ui_url', label_key: 'storageEngine.sparkMasterWebUI', input: 'text', required: true }
  ] }
}
const s3Descriptor = {
  ...descriptor('s3', 'Amazon S3', 'object', 443),
  connection_spec: { schema_version: 'engine.connection/v1', default_port: 443, fields: [
    { key: 'endpoint', label_key: 'storageEngine.endpoint', input: 'text', default: 's3.amazonaws.com', required: true, identity: true },
    { key: 'access_key', label_key: 'storageEngine.accessKey', input: 'password', required: true, sensitive: true },
    { key: 'secret_key', label_key: 'storageEngine.secretKey', input: 'password', required: true, sensitive: true },
    { key: 'session_token', label_key: 'storageEngine.s3SessionToken', input: 'password', sensitive: true },
    { key: 'region', label_key: 'storageEngine.s3Region', input: 'text' },
    { key: 'bucket', label_key: 'storageEngine.bucket', input: 'text' },
    { key: 'use_ssl', label_key: 'storageEngine.useSsl', input: 'boolean', default: true }
  ] }
}
const descriptors = [
  descriptor('clickhouse', 'ClickHouse', 'tabular', 9000),
  descriptor('postgresql', 'PostgreSQL', 'tabular'),
  descriptor('oracle', 'Oracle', 'tabular', 1521),
  sparkDescriptor,
  { ...descriptor('vendor_compute', 'Another compute engine', 'query_runtime', 1235), registration_group: 'compute' },
  descriptor('futuredb', 'Newly compiled database', 'tabular', 1234),
  descriptor('mongodb', 'MongoDB', 'dynamic_schema', 27017),
  descriptor('elasticsearch', 'Elasticsearch', 'dynamic_schema', 9200),
  descriptor('redis', 'Redis', 'key_value', 6379),
  descriptor('neo4j', 'Neo4j', 'graph', 7687),
  descriptor('minio', 'MinIO', 'object', 9000),
  s3Descriptor,
  descriptor('hdfs', 'HDFS', 'file', 8020),
  descriptor('nfs', 'NFS', 'file', 2049),
  descriptor('kafka', 'Apache Kafka', 'event_stream', 9092)
]

async function fixture(page, language = 'zh-cn', typeDescriptors = descriptors, engineFacts = {}, extraPermissions = [], entry = '/engines') {
  const writes = []
  // List refreshes also update the open detail projection: both endpoints must
  // describe the same immutable engine type and current instance facts.
  const existingEngine = { id: '2', name: 'Existing PostgreSQL',
    engine_type: 'postgresql', engine_origin: 'general', lifecycle_state: 'active',
    connection_status: 'online', is_builtin: false, capabilities: { schema_version: 'engine.capabilities/v1', storage: {} },
    connection_info: { host: 'existing-host', port: 5432 }, ...engineFacts }
  await page.addInitScript(language => localStorage.setItem('addp-lang', language), language)
  await page.route('**/module-health/**', route => route.fulfill({ json: { status: 'ready' } }))
  await page.route('**/api/v1/system/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    const headers = { 'access-control-allow-origin': request.headers().origin || browserTestOrigin('system'),
      'access-control-allow-credentials': 'true', 'access-control-allow-headers': 'authorization,content-type',
      'access-control-allow-methods': 'GET,POST,PUT,OPTIONS' }
    const reply = json => route.fulfill({ json, headers })
    if (request.method() === 'OPTIONS') return route.fulfill({ status: 204, headers })
    if (path.endsWith('/refresh')) return reply({ access_token: 'engine-types-fixture', expires_in: 3600 })
    if (path.endsWith('/users/me')) return reply({ id: '1', display_name: 'Administrator' })
    if (path.endsWith('/auth/context')) return reply({ principal: { id: '1', principal_type: 'user' },
      context: { type: 'tenant', tenant_id: '2', tenant_membership_id: '4' },
      authorization: { role_assignments: [{ scope: { type: 'tenant', tenant_id: '2' },
        permissions: ['system.engine.read', 'system.engine.create', 'system.engine.update', ...extraPermissions] }] } })
    if (request.method() !== 'GET') writes.push({ path, body: request.postDataJSON() })
    if (path.endsWith('/engine-types')) return reply(typeDescriptors)
    if (path.endsWith('/engines') && request.method() === 'POST') {
      const submitted = request.postDataJSON()
      return reply({ ...submitted, id: '3', engine_origin: 'general', lifecycle_state: 'active',
        capabilities: typeDescriptors.find(item => item.type === submitted.engine_type)?.capabilities })
    }
    if (path.endsWith('/engines/2')) return reply(existingEngine)
    if (path.endsWith('/engines')) return reply([existingEngine])
    throw new Error(`Unexpected engine types fixture request: ${request.method()} ${path}`)
  })
  await page.goto(entry)
  return writes
}

const sidebar = dialog => dialog.locator('.engine-type-sidebar')
const group = (dialog, title) => sidebar(dialog).locator('.el-collapse-item').filter({ hasText: title })

test('registration groups plugin types, searches across collapsed groups and preserves the connection draft', async ({ page }, testInfo) => {
  const writes = await fixture(page)
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  const groups = sidebar(dialog).locator('.engine-type-group-title')
  await expect(groups).toHaveText(['关系型数据库', '计算引擎', '文档与搜索', '键值存储', '图数据库', '对象存储', '文件存储', '事件流'])
  await expect(sidebar(dialog).locator('.engine-type-group-count')).toHaveCount(8)
  await group(dialog, '计算引擎').getByRole('button', { name: /计算引擎/ }).click()
  await expect(group(dialog, '关系型数据库').locator('.engine-type-group-count')).toHaveText('4')
  await expect(group(dialog, '关系型数据库').locator('.engine-type-name')).toHaveText(['PostgreSQL', 'Oracle', 'ClickHouse', 'Newly compiled database'])
  await expect(group(dialog, '计算引擎').locator('.engine-type-group-count')).toHaveText('2')
  await expect(group(dialog, '计算引擎').getByRole('button', { name: 'Apache Spark', exact: true })).toBeVisible()
  await expect(group(dialog, '关系型数据库').getByRole('button', { name: 'Apache Spark', exact: true })).toHaveCount(0)
  await expect(group(dialog, '关系型数据库').getByRole('button', { name: 'Oracle', exact: true })).toBeVisible()
  await expect(sidebar(dialog).getByRole('button', { name: 'Oracle Database', exact: true })).toHaveCount(0)
  await expect(sidebar(dialog).getByRole('button', { name: 'ClickHouse', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(sidebar(dialog).getByRole('button', { name: 'MongoDB', exact: true })).not.toBeVisible()
  await group(dialog, '文档与搜索').getByRole('button', { name: /文档与搜索/ }).click()
  await expect(sidebar(dialog).getByRole('button', { name: 'MongoDB', exact: true })).toBeVisible()
  await sidebar(dialog).getByRole('button', { name: 'Newly compiled database', exact: true }).click()
  await expect(dialog.getByRole('spinbutton')).toHaveValue('1234')
  const name = dialog.locator('.el-form-item').filter({ hasText: /^名称/ }).getByRole('textbox')
  await name.fill('Connection draft')
  const host = dialog.locator('.el-form-item').filter({ hasText: /^主机地址/ }).getByRole('textbox')
  await host.fill('draft-host')
  const search = dialog.getByRole('textbox', { name: '搜索引擎名称或类型' })
  await search.fill('  ReDiS  ')
  await expect(groups).toHaveText(['键值存储'])
  await expect(group(dialog, '键值存储').locator('.engine-type-group-count')).toHaveText('1')
  const redis = sidebar(dialog).getByRole('button', { name: 'Redis', exact: true })
  await expect(redis).toBeVisible()
  await expect(host).toHaveValue('draft-host')
  await redis.focus(); await page.keyboard.press('Enter')
  await expect(redis).toHaveAttribute('aria-pressed', 'true')
  await expect(dialog.getByRole('spinbutton')).toHaveValue('6379')
  await expect(name).toHaveValue('Connection draft')
  await search.fill('not-a-supported-engine')
  await expect(sidebar(dialog)).toContainText('没有匹配的引擎类型')
  await expect(name).toHaveValue('Connection draft')
  await search.fill('')
  await expect(groups).toHaveCount(8)
  await expect(redis).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('engine-type-groups.png') })
  await dialog.getByRole('button', { name: '取消', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  await expect(search).toHaveValue('')
  await expect(sidebar(dialog).getByRole('button', { name: 'ClickHouse', exact: true })).toHaveAttribute('aria-pressed', 'true')
  expect(writes).toEqual([])
})

test('English groups and search fit a narrow dark dialog', async ({ page }, testInfo) => {
  await fixture(page, 'en')
  await page.setViewportSize({ width: 640, height: 800 })
  await page.evaluate(() => document.documentElement.classList.add('dark'))
  await page.getByRole('button', { name: 'Register General Engine', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'New General Engine', exact: true })
  await expect(sidebar(dialog).locator('.engine-type-group-title')).toHaveText([
    'Relational databases', 'Compute engines', 'Documents & search', 'Key-value stores', 'Graph databases', 'Object storage', 'File storage', 'Event streams'
  ])
  await dialog.getByRole('textbox', { name: 'Search engine name or type' }).fill('Amazon')
  await sidebar(dialog).getByRole('button', { name: 'Amazon S3', exact: true }).click()
  await expect(dialog.locator('.el-form-item').filter({ hasText: /^Endpoint/ }).locator('input')).toHaveValue('s3.amazonaws.com')
  await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeVisible()
  expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath('engine-type-groups-narrow-dark.png') })
})

test('Amazon S3 registration submits a masked STS field with the configured bucket and region', async ({ page }) => {
  const writes = await fixture(page, 'zh-cn', [s3Descriptor])
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  await sidebar(dialog).getByRole('button', { name: 'Amazon S3', exact: true }).click()
  const input = label => dialog.locator('.el-form-item').filter({ hasText: label }).locator('input')
  await input(/^名称/).fill('Scoped warehouse')
  await input(/^Access Key/).fill('fixture-access')
  await input(/^Secret Key/).fill('fixture-secret')
  const token = input(/^STS 会话令牌/)
  await expect(token).toHaveAttribute('type', 'password')
  await token.fill('fixture-session')
  await input(/^AWS 区域/).fill('eu-west-1')
  await input(/^Bucket/).fill('warehouse')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  expect(writes).toHaveLength(1)
  expect(writes[0]).toMatchObject({
    path: '/api/v1/system/engines',
    body: { engine_type: 's3', connection_info: { bucket: 'warehouse', region: 'eu-west-1', session_token: 'fixture-session' } }
  })
})

test('editing displays only the locked current engine type', async ({ page }) => {
  const writes = await fixture(page)
  await page.getByRole('button', { name: '编辑', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '编辑引擎', exact: true })
  await expect(sidebar(dialog).locator('.engine-type-group-title')).toHaveText(['关系型数据库'])
  await expect(sidebar(dialog).locator('.engine-type-item')).toHaveCount(1)
  await expect(sidebar(dialog).getByRole('button', { name: 'PostgreSQL', exact: true })).toBeDisabled()
  await expect(dialog.getByRole('textbox', { name: '搜索引擎名称或类型' })).toHaveCount(0)
  expect(writes).toEqual([])
})

for (const [name, type] of [['GeoServer', 'geoserver'], ['MapServer', 'mapserver']]) {
  test(`${name} edit imports only the delegation file for the current engine and source`, async ({ page }) => {
    const servingEngine = descriptor(type, name, 'serving')
    servingEngine.connection_spec.fields.push(
      { key: 'source_engine_id', label_key: type === 'mapserver' ? 'system.engine.mapServerFields.sourceEngine' : 'storageEngine.geoServerSourceEngine', input: 'text', required: true },
      { key: 'provision_user', label_key: 'storageEngine.geoServerProvisionUser', input: 'text' },
      { key: 'provision_password', label_key: 'storageEngine.geoServerProvisionPassword', input: 'password', sensitive: true }
    )
    const writes = await fixture(page, 'zh-cn', [servingEngine], {
      name, engine_type: type, version: 7,
      capabilities: { ...servingEngine.capabilities, serving: {} },
      connection_info: { host: 'existing-host', port: 5432, source_engine_id: '14' }
    })
    await page.getByRole('button', { name: '编辑', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: '编辑引擎', exact: true })
    await expect(dialog.getByText('待接入', { exact: true })).toBeVisible()
    await expect(dialog.getByText('PostgreSQL 专用授权账号')).toHaveCount(0)
    await expect(dialog.getByText('PostgreSQL 专用授权密码')).toHaveCount(0)
    const secret = { provision_user: 'addp_gs_delegate_' + 'b'.repeat(24), provision_password: 'q'.repeat(56) }
    const setFile = sourceID => dialog.locator('input[type=file]').setInputFiles({
      name: 'setup.json', mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({ engine_id: 2, source_engine_id: sourceID, ...secret }))
    })
    await setFile(15)
    await expect(page.getByText('授权配置无效，或与当前服务引擎和数据源不匹配。')).toBeVisible()
    expect(writes).toEqual([])
    await setFile(14)
    await expect(dialog.getByText('已导入，待保存')).toBeVisible()
    expect(writes).toEqual([])
    await dialog.getByRole('button', { name: '保存', exact: true }).click()
    await expect(dialog).not.toBeVisible()
    expect(writes).toHaveLength(1)
    expect(writes[0]).toMatchObject({
      path: '/api/v1/system/engines/2',
      body: { version: 7, connection_info: { source_engine_id: '14', ...secret } }
    })
  })
}

test('compute registration uses the plugin group and retains the declared connection form', async ({ page }) => {
  const writes = await fixture(page)
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  const search = dialog.getByRole('textbox', { name: '搜索引擎名称或类型' })
  await search.fill('spark')
  await expect(sidebar(dialog).locator('.engine-type-group-title')).toHaveText(['计算引擎'])
  await sidebar(dialog).getByRole('button', { name: 'Apache Spark', exact: true }).click()
  await expect(dialog.getByRole('spinbutton')).toHaveValue('7077')
  await search.fill('vendor_compute')
  await expect(sidebar(dialog).locator('.engine-type-group-title')).toHaveText(['计算引擎'])
  await sidebar(dialog).getByRole('button', { name: 'Another compute engine', exact: true }).click()
  await expect(dialog.getByRole('spinbutton')).toHaveValue('1235')
  expect(writes).toEqual([])
})

test('incomplete registration metadata renders neither a banner nor an unnamed group', async ({ page }) => {
  await fixture(page, 'zh-cn', descriptors.map(({ registration_group, ...rest }) => rest))
  await expect(page.getByRole('button', { name: '注册通用引擎', exact: true })).toBeDisabled()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(page.locator('.engine-type-group-title')).toHaveCount(0)
})

test('engine icons match product types on the same row while group headings and counts stay visible', async ({ page }, testInfo) => {
  const writes = await fixture(page, 'zh-cn', descriptors.filter(item => !['futuredb', 'vendor_compute'].includes(item.type)))
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  await expect(sidebar(dialog).locator('.engine-type-group-title')).toHaveText(['关系型数据库', '计算引擎', '文档与搜索', '键值存储', '图数据库', '对象存储', '文件存储', '事件流'])
  await expect(sidebar(dialog).locator('.engine-type-group-count')).toHaveCount(8)
  const postgres = sidebar(dialog).getByRole('button', { name: 'PostgreSQL', exact: true })
  const clickhouse = sidebar(dialog).getByRole('button', { name: 'ClickHouse', exact: true })
  await expect(postgres.locator('svg path')).toHaveCount(1)
  expect(await postgres.locator('svg path').getAttribute('d')).not.toBe(await clickhouse.locator('svg path').getAttribute('d'))
  const layout = await postgres.evaluate(el => {
    const icon = el.querySelector('.engine-type-icon').getBoundingClientRect()
    const text = el.querySelector('.engine-type-name').getBoundingClientRect()
    return { width: icon.width, beforeText: icon.right <= text.left, centers: Math.abs((icon.top + icon.bottom - text.top - text.bottom) / 2) }
  })
  expect(layout.width).toBe(18)
  expect(layout.beforeText).toBe(true)
  expect(layout.centers).toBeLessThan(2)
  await group(dialog, '计算引擎').getByRole('button', { name: /^计算引擎/ }).click()
  await expect(group(dialog, '计算引擎').getByRole('button', { name: 'Apache Spark', exact: true }).locator('.engine-type-icon')).toHaveAttribute('data-engine-type', 'spark')
  await dialog.getByRole('textbox', { name: '搜索引擎名称或类型' }).fill('oracle')
  await expect(sidebar(dialog).getByRole('button', { name: 'Oracle', exact: true }).locator('.engine-type-icon')).toHaveText('OR')
  await dialog.getByRole('textbox', { name: '搜索引擎名称或类型' }).fill('')
  const bounds = await dialog.evaluate(el => ({
    sidebarBottom: el.querySelector('.engine-type-sidebar').getBoundingClientRect().bottom,
    bodyBottom: el.querySelector('.el-dialog__body').getBoundingClientRect().bottom,
    listBottom: el.querySelector('.engine-type-list').getBoundingClientRect().bottom,
    lastHeadingBottom: [...el.querySelectorAll('.engine-type-group-title')].at(-1).getBoundingClientRect().bottom
  }))
  expect(bounds.sidebarBottom).toBeLessThanOrEqual(bounds.bodyBottom)
  expect(bounds.lastHeadingBottom).toBeLessThanOrEqual(bounds.listBottom)
  const screenshot = testInfo.outputPath('engine-type-icons-grouped.png')
  await page.screenshot({ path: screenshot, animations: 'disabled' })
  await testInfo.attach('engine-type-icons-grouped', { path: screenshot, contentType: 'image/png' })
  expect(writes).toEqual([])
})

test('group counts and popularity order follow the current search results', async ({ page }) => {
  const writes = await fixture(page)
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  const objects = group(dialog, '对象存储')
  await objects.getByRole('button', { name: /^对象存储/ }).click()
  await expect(objects.locator('.engine-type-group-count')).toHaveText('2')
  await expect(objects.locator('.engine-type-name')).toHaveText(['Amazon S3', 'MinIO'])
  const documents = group(dialog, '文档与搜索')
  await documents.getByRole('button', { name: /^文档与搜索/ }).click()
  await expect(documents.locator('.engine-type-name')).toHaveText(['MongoDB', 'Elasticsearch'])
  const search = dialog.getByRole('textbox', { name: '搜索引擎名称或类型' })
  await search.fill('post')
  await expect(sidebar(dialog).locator('.engine-type-group-count')).toHaveText(['1'])
  await expect(sidebar(dialog).locator('.engine-type-name')).toHaveText(['PostgreSQL'])
  await search.fill('')
  await expect(group(dialog, '关系型数据库').locator('.engine-type-group-count')).toHaveText('4')
  await expect(group(dialog, '关系型数据库').locator('.engine-type-name')).toHaveText(['PostgreSQL', 'Oracle', 'ClickHouse', 'Newly compiled database'])
  expect(writes).toEqual([])
})

for (const [language, typeName, versionLabel, timeLabel] of [
  ['zh-cn', '瀚高（HighGo）', '实例版本', '版本探测时间'],
  ['en', 'HighGo', 'Server version', 'Version observed at']
]) {
  test(`native product version is a read-only instance fact in ${language}`, async ({ page }) => {
    const version = 'HighGo Database Management System 4.5 on aarch64,build on 20250227'
    const writes = await fixture(page, language, [descriptor('highgo', 'HighGo', 'tabular', 5866)], {
      name: 'Existing HighGo', engine_type: 'highgo', connection_info: {},
      server_version: version, server_version_checked_at: '2026-10-16T08:00:00Z',
      last_check_at: '2026-10-16T09:00:00Z', connection_status: 'offline'
    })
    await page.goto('/engines/2')
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByText(typeName, { exact: true })).toBeVisible()
    await expect(dialog.getByText(versionLabel, { exact: true })).toBeVisible()
    await expect(dialog.getByText(version, { exact: true })).toBeVisible()
    await expect(dialog.getByText(timeLabel, { exact: true })).toBeVisible()
    // The version timestamp is independent of the later failed connectivity check.
    const versionTime = dialog.locator('tr').filter({ hasText: timeLabel })
    await expect(versionTime).toContainText('16:00:00')
    await expect(dialog.locator('input')).toHaveCount(0)
    expect(writes).toEqual([])
  })
}

test('an engine without a successful version probe does not infer a version from its type', async ({ page }) => {
  const writes = await fixture(page, 'zh-cn', [descriptor('highgo', 'HighGo', 'tabular', 5866)], {
    name: 'Existing HighGo', engine_type: 'highgo', connection_info: {}
  })
  await page.goto('/engines/2')
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('瀚高（HighGo）', { exact: true })).toBeVisible()
  await expect(dialog.getByText('实例版本', { exact: true })).toHaveCount(0)
  await expect(dialog.getByText('版本探测时间', { exact: true })).toHaveCount(0)
  expect(writes).toEqual([])
})


const catalogDescriptor = type => ({
  ...descriptor(type, 'Catalog source', 'tabular'),
  capabilities: {
    engine_family: 'tabular', storage: { catalog_model: {}, catalog: { supported: true, real_time: true } }
  }
})

async function scanFixture(page, permissions, { failLoad = false, type = 'postgresql' } = {}) {
  const source = catalogDescriptor(type)
  const shared = resolve(__dirname, '../../../common-frontend/basic/src')
  const requests = []
  await page.exposeFunction('recordScan', payload => requests.push(payload))
  await page.route('**/scan-harness', route => route.fulfill({
    contentType: 'text/html',
    body: `<script type="module">
      import { createIframeAuthCoordinator } from '/@fs${shared}/auth/authSession.js'
      import { registerConsoleBridgeHandler } from '/@fs${shared}/utils/consoleBridge.js'
      createIframeAuthCoordinator({
        allowedOrigins: [location.origin], getToken: () => 'engine-types-fixture',
        getExpiresAt: () => Date.now() + 300000, refreshToken: async () => 'engine-types-fixture', logout: () => {}
      })
      registerConsoleBridgeHandler('engine-scan-policy', async payload => {
        await window.recordScan(payload)
        if (payload.action === 'load' && ${failLoad}) throw new Error('Plan unavailable')
        return { scanConfig: null }
      })
      const frame = document.createElement('iframe')
      frame.style = 'width: 100%; height: 850px'
      frame.src = '/engines'
      document.body.appendChild(frame)
    </script>`
  }))
  const writes = await fixture(page, 'zh-cn', [source], { engine_type: type, capabilities: source.capabilities }, permissions, '/scan-harness')
  return { writes, requests, frame: page.frameLocator('iframe') }
}

const scanPermissions = ['meta.scan_task.read', 'meta.scan_task.update', 'meta.scan_task.execute']

for (const [scenario, edit, permissions, options] of [
  ['engine-only registration', false, [], {}],
  ['engine-only edit', true, [], {}],
  ['edit without read', true, ['meta.scan_task.update', 'meta.scan_task.execute'], {}],
  ['failed plan load', true, scanPermissions, { failLoad: true }],
  ['non-PG without delete', false, scanPermissions, { type: 'catalog_vendor' }]
]) {
  test(`saves the engine without overwriting the scan policy on ${scenario}`, async ({ page }) => {
    const { frame, writes, requests } = await scanFixture(page, permissions, options)
    await frame.getByRole('button', { name: edit ? '编辑' : '注册通用引擎', exact: true }).click()
    const dialog = frame.getByRole('dialog', { name: edit ? '编辑引擎' : '新建通用引擎', exact: true })
    await expect(dialog.getByText('元数据扫描配置（可选）', { exact: true })).toHaveCount(0)
    await expect(dialog.getByText(options.failLoad ? /未能读取现有扫描计划/ : /保存引擎不会更改扫描计划或触发扫描/)).toBeVisible()
    await dialog.getByRole('textbox', { name: /^\*?\s*名称$/ }).fill('Catalog only')
    await dialog.getByRole('button', { name: '保存', exact: true }).click()
    await expect(dialog).not.toBeVisible()
    expect(writes).toHaveLength(1)
    expect(writes[0].body).not.toHaveProperty('scan_config')
    expect(requests.map(request => request.action)).toEqual(options.failLoad ? ['load'] : [])
    await expect(frame.getByText(/元数据扫描编排失败/)).toHaveCount(0)
  })
}

for (const execute of [true, false]) {
  test(`PostgreSQL scan policy respects immediate execution permission (${execute})`, async ({ page }) => {
    const { frame, requests } = await scanFixture(page, execute ? scanPermissions : ['meta.scan_task.update'])
    await frame.getByRole('button', { name: '注册通用引擎', exact: true }).click()
    const dialog = frame.getByRole('dialog', { name: '新建通用引擎', exact: true })
    await dialog.getByText('元数据扫描配置（可选）', { exact: true }).click()
    await expect(dialog.getByText('定时自动扫描', { exact: true })).toBeVisible()
    await expect(dialog.getByText('注册后立即扫描', { exact: true })).toHaveCount(execute ? 1 : 0)
    if (!execute) {
      await dialog.locator('.el-form-item').filter({ has: frame.getByText('定时自动扫描', { exact: true }) }).locator('.el-switch').click()
      await expect(dialog.getByText('基础扫描', { exact: true })).toBeVisible()
    }
    await dialog.getByRole('textbox', { name: /^\*?\s*名称$/ }).fill('Catalog source')
    await dialog.getByRole('button', { name: '保存', exact: true }).click()
    await expect(dialog).not.toBeVisible()
    expect(requests).toMatchObject([{
      action: 'sync', triggerImmediate: execute, scanConfig: { immediate_scan: execute, scheduled_scan: !execute, scan_depth: 'basic' }
    }])
  })
}

test('compute registration uses Master fields and never offers a metadata scan', async ({ page }) => {
  const writes = await fixture(page, 'zh-cn', [catalogDescriptor('catalog_vendor'), sparkDescriptor], {},
    ['meta.scan_task.update', 'meta.scan_task.delete', 'meta.scan_task.execute'])
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  await expect(dialog.getByText('元数据扫描配置（可选）', { exact: true })).toBeVisible()
  await group(dialog, '计算引擎').getByRole('button', { name: /^计算引擎/ }).click()
  await sidebar(dialog).getByRole('button', { name: 'Apache Spark', exact: true }).click()
  await expect(dialog.getByText('元数据扫描配置（可选）', { exact: true })).toHaveCount(0)
  await expect(dialog.getByText('Master 计算端口', { exact: true })).toBeVisible()
  await expect(dialog.getByText('Master Web UI 地址', { exact: true })).toBeVisible()
  await expect(dialog.getByRole('spinbutton')).toHaveValue('7077')
  await dialog.getByRole('textbox', { name: /^\*?\s*名称$/ }).fill('Master compute cluster')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog.locator('.el-form-item__error')).toContainText(['请输入Master Web UI 地址'])
  expect(writes).toEqual([])
  await dialog.getByRole('textbox', { name: /^\*?\s*Master Web UI 地址$/ }).fill('http://localhost:18088')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  expect(writes).toHaveLength(1)
  expect(writes[0].body.connection_info).toEqual({ host: 'localhost', port: 7077, web_ui_url: 'http://localhost:18088' })
  expect(writes[0].body).not.toHaveProperty('scan_config')
  await expect(page.getByText(/扫描计划同步失败/)).toHaveCount(0)
})

test('Iceberg warehouse registration selects the named storage engine and submits its numeric ID', async ({ page }) => {
  const catalog = { ...descriptor('iceberg_rest', 'Iceberg REST Catalog', 'tabular'), connection_spec: {
    fields: [{ key: 'storage_engine_id', label_key: 'storageEngine.icebergStorageEngine', input: 'storage_engine', required: true }]
  } }
  const writes = await fixture(page, 'zh-cn', [catalog], { engine_type: 'minio', name: '科研对象存储' },
    ['system.engine_access_delegation.create'])
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  await sidebar(dialog).getByRole('button', { name: 'Iceberg REST Catalog' }).click()
  await dialog.locator('.el-form-item').filter({ hasText: /^名称/ }).getByRole('textbox').fill('实验湖仓')
  await dialog.locator('.el-form-item').filter({ hasText: '底层存储引擎' }).locator('.el-select__wrapper').click()
  await page.getByRole('option', { name: '科研对象存储' }).click()
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect.poll(() => writes.find(w => w.path.endsWith('/engines'))?.body.connection_info.storage_engine_id).toBe(2)
})

const geoServerFields = [
  { key: 'workspace', labelKey: 'geoServerWorkspace', zh: 'GeoServer 工作区', en: 'GeoServer workspace' },
  { key: 'datastore', labelKey: 'geoServerStore', zh: 'GeoServer PostGIS 存储', en: 'GeoServer PostGIS store' },
  { key: 'source_engine_id', labelKey: 'geoServerSourceEngine', zh: '对应的 ADDP PostgreSQL 引擎 ID', en: 'Bound ADDP PostgreSQL engine ID' },
  { key: 'datastore_host', labelKey: 'geoServerStoreHost', zh: 'GeoServer 存储的数据库主机', en: 'Database host used by GeoServer' },
  { key: 'datastore_port', labelKey: 'geoServerStorePort', zh: 'GeoServer 存储的数据库端口', en: 'Database port used by GeoServer' }
]

for (const [language, label, register, title] of [
  ['zh-cn', 'zh', '注册通用引擎', '新建通用引擎'],
  ['en', 'en', 'Register General Engine', 'New General Engine']
]) {
  test(`GeoServer connection field labels use the selected language (${language})`, async ({ page }) => {
    const geoServer = {
      ...descriptor('geoserver', 'GeoServer', 'serving'),
      connection_spec: { schema_version: 'engine.connection/v1', fields: [
        { key: 'base_url', label_key: 'storageEngine.endpoint', input: 'text', required: true, identity: true },
        { key: 'user', label_key: 'storageEngine.username', input: 'text', required: true },
        { key: 'password', label_key: 'storageEngine.password', input: 'password', required: true, sensitive: true },
        ...geoServerFields.map(({ key, labelKey }) => ({
          key, label_key: `storageEngine.${labelKey}`, input: 'text', required: true,
          ...(key === 'workspace' || key === 'datastore' ? { identity: true } : {})
        }))
      ] }
    }
    const writes = await fixture(page, language, [...descriptors, geoServer])
    await page.getByRole('button', { name: register, exact: true }).click()
    const dialog = page.getByRole('dialog', { name: title, exact: true })
    await sidebar(dialog).getByRole('button', { name: language === 'en' ? 'Serving' : '服务引擎' }).click()
    await sidebar(dialog).getByRole('button', { name: 'GeoServer', exact: true }).click()
    for (const field of geoServerFields) {
      const control = dialog.locator('.el-form-item').filter({ has: page.getByText(field[label], { exact: true }) })
      await expect(control.getByRole('textbox')).toBeVisible()
    }
    expect(writes).toEqual([])
  })
}

test('project iServer registration submits the dedicated account and role with its service endpoint', async ({ page }) => {
  const iserver = {
    ...descriptor('supermap_iserver', 'SuperMap iServer', 'serving'),
    connection_spec: { fields: [
      { key: 'base_url', label_key: 'storageEngine.endpoint', input: 'text', required: true },
      { key: 'user', label_key: 'storageEngine.username', input: 'text', required: true },
      { key: 'password', label_key: 'storageEngine.password', input: 'password', required: true, sensitive: true },
      { key: 'publication_role', label_key: 'storageEngine.iServerPublicationRole', input: 'text', required: true }
    ] }
  }
  const writes = await fixture(page, 'zh-cn', [iserver])
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎', exact: true })
  await group(dialog, '服务引擎').getByRole('button', { name: 'SuperMap iServer', exact: true }).click()
  await dialog.getByRole('textbox', { name: /^\*?\s*名称$/ }).fill('项目地图')
  await dialog.getByRole('textbox', { name: /端点地址/ }).fill('https://gis.example/iserver')
  await dialog.getByRole('textbox', { name: /用户名/ }).fill('map-publisher')
  await dialog.locator('input[type=password]').fill('fixture-only')
  await dialog.getByRole('textbox', { name: /专用发布角色/ }).fill('project-maps')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  expect(writes.map(write => write.body.connection_info)).toEqual([{
    base_url: 'https://gis.example/iserver', user: 'map-publisher', password: 'fixture-only', publication_role: 'project-maps'
  }])
})

const doris = descriptor('doris', 'Apache Doris', 'tabular', 9030)
doris.connection_spec.fields.push(
  { key: 'database', label_key: 'storageEngine.database', input: 'text', required: true, identity: true },
  { key: 'user', label_key: 'storageEngine.username', input: 'text', default: 'root', required: true }
)
const openDorisForm = async page => {
  await page.getByRole('button', { name: '注册通用引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建通用引擎' })
  await dialog.locator('.el-form-item').filter({ hasText: /^名称/ }).getByRole('textbox').fill('Doris source')
  await dialog.locator('.el-form-item').filter({ hasText: /^数据库名/ }).getByRole('textbox').fill('business')
  return dialog
}

test('Doris 原库和副本只提交一次，切换模式清除副本草稿', async ({ page }) => {
  const writes = await fixture(page, 'zh-cn', [doris], {}, ['system.engine_access_delegation.create'])
  const dialog = await openDorisForm(page)
  const name = dialog.locator('.el-form-item').filter({ hasText: /^名称/ }).getByRole('textbox')
  const panel = dialog.getByTestId('doris-replica')
  await panel.getByText('同时登记新副本').click()
  await name.last().fill('discard')
  await panel.getByText('不新增关联').click()
  await panel.getByText('同时登记新副本').click()
  await expect(name.last()).toHaveValue('')
  await name.last().fill('Doris reader')
  await expect(panel.locator('.el-form-item').filter({ hasText: /^数据库名/ }).getByRole('textbox')).toHaveValue('business')
  await panel.locator('.el-form-item').filter({ hasText: /^用户名/ }).getByRole('textbox').fill('reader')
  await panel.locator('.el-form-item').filter({ hasText: /^主机地址/ }).getByRole('textbox').fill('sealed-host')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  expect(writes).toHaveLength(1)
  expect(writes[0].body).toMatchObject({ name: 'Doris source', engine_type: 'doris',
    doris_replica: { name: 'Doris reader', connection_info: { host: 'sealed-host', database: 'business', user: 'reader' } } })
})

test('Doris 关联已有副本只传 ID 和版本', async ({ page }) => {
  const writes = await fixture(page, 'zh-cn', [doris], {
    name: 'Pending', engine_type: 'doris', doris_source_id: 0, version: 4,
    connection_info: { database: 'business', host: 'replica-host' }
  }, ['system.engine_access_delegation.create'])
  const dialog = await openDorisForm(page)
  const panel = dialog.getByTestId('doris-replica')
  await panel.getByText('关联已有副本').click()
  await panel.locator('.el-select').click()
  await page.getByRole('option', { name: 'Pending · #2' }).click()
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  expect(writes).toHaveLength(1)
  expect(writes[0].body.doris_replica).toEqual({ engine_id: 2, version: 4 })
})

test('仅有引擎编辑权限时不提供副本绑定', async ({ page }) => {
  await fixture(page, 'zh-cn', [doris])
  const dialog = await openDorisForm(page)
  await expect(dialog.getByText('同时登记新副本')).toHaveCount(0)
  await expect(dialog.getByText('关联已有副本')).toHaveCount(0)
})

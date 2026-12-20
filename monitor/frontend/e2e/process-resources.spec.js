import { expect, test } from '@playwright/test'
import { identity, setIdentity, resourceTotal } from './monitoring-targets.fixture'

import { backend, permissions as processPermissions } from './process-resources.fixture'

const boundHostID = '10000000-0000-4000-8000-000000000001'
const boundInstances = () => [{ id: 1, node_id: boundHostID, host_node_name: 'old-deployment-alias' }, { id: 2, node_id: boundHostID, host_node_name: 'old-deployment-alias' }, { id: 3, node_id: '', host_node_name: 'Current managed host' }]
const hostPermissions = [...processPermissions, 'platform.host_node.read']

test('service resource totals are global and disclose per-metric sample coverage', async ({ page }) => {
  const backendTotal = resourceTotal({ expected: 1, cpu: { value: 1, valid: 1 }, rss: { value: 1024 ** 3, valid: 1 } })
  const frontend = resourceTotal({ expected: 1, container_expected: 1, cpu: { value: 0.5, valid: 1 }, working_set: { value: 512 * 2 ** 20, valid: 1 } })
  const worker = resourceTotal({ expected: 1 })
  const total = resourceTotal({ expected: 3, container_expected: 1, cpu: { value: 1.5, valid: 2 }, rss: backendTotal.rss, working_set: frontend.working_set })
  const totals = {
    total, roles: { backend: backendTotal, frontend, worker }, unknown_frontend_nodes: 1,
    modules: [{ module_name: 'meta', ...resourceTotal({ ...total, expected: 2 }) }, { module_name: 'asset', ...worker }]
  }
  await backend(page, { totals, instances: [{ id: 1, module_name: 'meta', role: 'worker' }] })
  const requests = []
  page.on('request', request => {
    const url = new URL(request.url())
    if (url.pathname.endsWith('/process_resource_totals')) requests.push(url.search)
  })
  await page.goto('/service-resources?module_name=meta&refresh=off')
  const card = page.getByTestId('process-totals')
  await expect(card.getByTestId('process-total-cpu')).toHaveText(/1\.50/)
  await expect(card.getByTestId('process-total-rss')).toHaveText('1.00 GiB')
  await expect(card).toContainText('有效采样 2/3')
  await expect(card).toContainText('有效采样 1/2')
  await expect(card.getByTestId('process-total-working_set')).toHaveText('512.00 MiB')
  await expect(card).toContainText('1 个前端节点覆盖未知')
  await expect(card.getByRole('row', { name: /任务进程/ })).toContainText('缺样 1 个')
  await card.getByText('按模块查看').click()
  await expect(card.getByRole('row', { name: /asset/ })).toContainText('有效采样 0/1')
  expect(requests).toEqual([''])
})

test('online coverage distinguishes configured, valid and missing collection on the current page', async ({ page }) => {
  const fixture = await backend(page, { instances: [
    { id: 1, module_name: 'meta', role: 'worker' },
    { id: 2, module_name: 'meta', role: 'worker' },
    { id: 3, module_name: 'asset', role: 'backend', process_metrics_declared: false }
  ] })
  fixture.setMode('failed')
  await page.goto('/service-resources?refresh=off')
  await page.getByRole('button', { name: '查看采集覆盖' }).click()
  const overview = page.getByTestId('process-coverage')
  await expect(overview.getByRole('row', { name: /meta/ }).getByRole('cell')).toHaveText(['meta', '任务进程', '2', '2', '1'])
  await expect(overview.getByRole('row', { name: /asset/ }).getByRole('cell')).toHaveText(['asset', '后端服务', '1', '0', '0'])
  const filter = page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: '当前页采样状态' }) })
  await filter.click()
  await page.getByRole('option', { name: '未接入采集', exact: true }).click()
  const list = page.getByTestId('process-list')
  await expect(list.getByTestId('process-module-card').filter({ has: page.getByRole('heading', { name: 'asset', exact: true }) })).toBeVisible()
  await expect(list.getByTestId('process-module-card').filter({ has: page.getByRole('heading', { name: 'meta', exact: true }) })).toHaveCount(0)
  await filter.click()
  await page.getByRole('option', { name: '采集失败', exact: true }).click()
  await list.locator('.module-summary').click()
  await expect(list.getByRole('article', { name: 'mac-process-2' })).toBeVisible()
  await expect(list.getByRole('article', { name: 'mac-process-1' })).toBeVisible()
  expect(fixture.listCalls.at(-1)).toMatchObject({ status: 'up' })
  expect(fixture.listCalls.at(-1)).not.toHaveProperty('process_metrics_declared')
})

test('module choices come from System definitions and cards retain separate instance metrics', async ({ page }) => {
  const state = await backend(page, { modules: ['asset', 'meta', 'monitor'], instances: [
    { id: 1, module_name: 'meta', role: 'backend' },
    { id: 2, module_name: 'monitor', role: 'backend' },
    { id: 3, module_name: 'meta', role: 'worker' }
  ] })
  await page.goto('/service-resources?refresh=off')
  const cards = page.getByTestId('process-module-card')
  const meta = page.locator('.module-group[data-module="meta"]')
  await expect(cards).toHaveCount(2)
  await meta.locator('.module-summary').click()
  await expect(meta.getByTestId('process-instance')).toHaveCount(2)
  await expect(meta.getByRole('article', { name: 'mac-process-1' })).toContainText('1.50 核')
  await expect(meta.getByRole('article', { name: 'mac-process-3' })).toContainText('0.00 核')

  state.hold()
  await page.getByTestId('back-to-modules').click()
  const filter = page.getByRole('combobox', { name: '模块名称', exact: true })
  await filter.fill('ass')
  const asset = page.getByRole('option', { name: 'asset', exact: true })
  await expect(asset).toBeVisible()
  state.release()
  await expect(page.locator('.process-resources')).toHaveAttribute('aria-busy', 'false')
  await expect(filter).toBeFocused()
  await asset.click()
  await expect(page).toHaveURL(url => url.searchParams.get('module_name') === 'asset')
  await expect(page.getByTestId('process-list')).toContainText('暂无符合条件的服务实例')
  expect(state.listCalls.at(-1).module_name).toBe('asset')
  await page.reload()
  await expect(page.locator('.process-filters .el-select').filter({ has: filter })).toContainText('asset')
  await page.getByRole('button', { name: '重置', exact: true }).click()
  await expect(cards).toHaveCount(2)
})

test('a confirmed backend startup failure is visible without a registered instance and clears on refresh', async ({ page }) => {
  const startupFailures = [{ module_name: 'transfer', failed_at: '2026-10-10T00:00:00Z', reason: 'readiness_timeout' }]
  await backend(page, { instances: [], startupFailures })
  await page.goto('/service-resources?refresh=off')
  const failure = page.getByTestId('process-startup-failures')
  await expect(failure).toContainText('transfer')
  await expect(failure).toContainText('等待就绪超时')
  startupFailures.pop()
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(failure).toHaveCount(0)
})

test('without System module read permission the service page never requests startup failures', async ({ page }) => {
  const reads = []
  page.on('request', request => { if (request.url().endsWith('/platform/module_startup_failures')) reads.push(request.url()) })
  await backend(page, { identity: identity(['monitor.resource_observation.read']) })
  await page.goto('/service-resources?refresh=off')
  await expect(page.getByText('无权访问此页面', { exact: true })).toBeVisible()
  await expect(page.getByTestId('process-startup-failures')).toHaveCount(0)
  expect(reads).toEqual([])
})

for (const locale of ['zh-cn', 'en']) test(`service endpoints show registered addresses and never infer a Worker listener (${locale})`, async ({ page }, testInfo) => {
  await backend(page, { locale, instances: [
    { id: 1, role: 'backend', module_url: 'http://service.internal:8180/api?private=value#fragment' },
    { id: 2, role: 'backend', module_url: 'http://[2001:db8::7]:8190/api' },
    { id: 3, role: 'backend', module_url: 'https://service.example.test/api' },
    { id: 4, health_check_url: 'http://health.internal:8090/ready' },
    { id: 5, registered_host: '192.0.2.4', runtime_hostname: 'worker-container', host_node_name: 'deployment-alias' }
  ] })
  await page.goto('/service-resources?refresh=off')
  await expect(page.getByTestId('process-endpoint')).toHaveText(['service.internal:8180', '[2001:db8::7]:8190', 'service.example.test:443', 'health.internal:8090', locale === 'en' ? 'No registered listener' : '未登记监听端点'])
  await expect(page.getByTestId('process-list')).not.toContainText('private=value')
  await expect(page.getByTestId('process-endpoint').nth(4)).not.toContainText('192.0.2.4')
  await page.screenshot({ path: testInfo.outputPath(`service-endpoints-${locale}.png`), fullPage: true })
})

for (const [locale, labels, dark] of [['zh-cn', ['UP · 在线', 'UP · 在线', 'DOWN · 离线'], false], ['en', ['UP · Online', 'UP · Online', 'DOWN · Offline'], true]]) {
  test(`lease status badges remain distinct from collection failure (${locale})`, async ({ page }, testInfo) => {
    const state = await backend(page, { locale, instances: [{ id: 1 }, { id: 2 }, { id: 3, status: 'down' }] })
    state.setMode('failed')
    await page.addInitScript(dark => localStorage.setItem('theme-mode', dark ? 'dark' : 'light'), dark)
    await page.goto('/service-resources?status=all&refresh=off')
    await expect(page.getByTestId('process-list')).toContainText('1.50')
    await expect(page.getByTestId('process-online')).toHaveText(labels)
    await expect(page.getByTestId('process-online').nth(0)).toHaveClass(/el-tag--success/)
    await expect(page.getByTestId('process-online').nth(1)).toHaveClass(/el-tag--success/)
    await expect(page.getByTestId('process-online').nth(2)).toHaveClass(/el-tag--danger/)
    await expect(page.getByTestId('process-list')).toContainText(locale === 'en' ? 'Collection failed' : '采集失败')
    await page.locator('.module-summary').click()
    for (const tag of await page.getByTestId('process-online').all()) {
      expect(await tag.evaluate(el => {
        const header = el.closest('.module-instance-header')
        return el.getBoundingClientRect().right <= header.getBoundingClientRect().right + 1
      })).toBe(true)
    }
    if (dark) await expect(page.locator('html')).toHaveClass(/dark/)
    else await expect(page.locator('html')).not.toHaveClass(/dark/)
    await page.screenshot({ path: testInfo.outputPath(`service-status-${locale}.png`), fullPage: true })
  })
}

test('bound services resolve one current managed name and discard names when its read fails', async ({ page }) => {
  const hosts = [{ node_id: boundHostID, display_name: 'Current managed host', enabled: true, version: 1 }]
  const state = await backend(page, { instances: boundInstances(), hosts, identity: identity(hostPermissions) })
  await page.goto('/service-resources?refresh=off')
  const list = page.getByTestId('process-list')
  await list.locator('.module-summary').click()
  await expect(list.getByRole('button', { name: 'Current managed host', exact: true })).toHaveCount(2)
  await expect(list).not.toContainText('old-deployment-alias')
  await expect(page.getByTestId('process-host').nth(2)).toHaveText('未关联主机')
  expect(state.hostReads.at(-1)).toBe(boundHostID)
  const hostReadsBeforeRefresh = state.hostReads.length
  hosts[0].display_name = 'Renamed managed host'
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(list.getByRole('button', { name: 'Renamed managed host', exact: true })).toHaveCount(2)
  await expect(list).not.toContainText('Current managed host')
  expect(state.hostReads.slice(hostReadsBeforeRefresh)).toEqual([boundHostID])
  await page.route(`**/api/v1/system/platform/host_nodes/${boundHostID}`, route => route.fulfill({ status: 403, json: { error_code: 'permission_denied' } }))
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(list).toContainText('1.50 核')
  await expect(list).not.toContainText('Renamed managed host')
  await expect(page.getByTestId('process-host').first()).toHaveText(boundHostID)
  await expect(page.getByTestId('process-host').getByRole('button')).toHaveCount(0)
})

test('host names are never read without host permission and a late name cannot survive its removal', async ({ page }) => {
  const state = await backend(page, { instances: boundInstances(), hosts: [{ node_id: boundHostID, display_name: 'Late host name' }], holdHosts: true, identity: identity(hostPermissions) })
  await page.goto('/service-resources?refresh=off')
  await expect(page.getByTestId('process-list')).toContainText('1.50 核')
  await expect.poll(() => state.hostReads.length).toBe(1)
  await setIdentity(page, identity(processPermissions))
  await expect(page.getByRole('button', { name: '刷新', exact: true })).toBeEnabled()
  state.releaseHosts()
  await expect(page.getByTestId('process-host').getByRole('button')).toHaveCount(0)
  await expect(page.getByTestId('process-list')).not.toContainText('Late host name')
  expect(state.hostReads).toEqual([boundHostID])
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect.poll(() => state.calls.length).toBe(3)
  expect(state.hostReads).toEqual([boundHostID])
})

async function visibility(page, hidden) {
  await page.evaluate(hidden => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: hidden })
    document.dispatchEvent(new Event('visibilitychange'))
  }, hidden)
}

test('text filters debounce the latest value and selections commit immediately without Search', async ({ page }) => {
  const state = await backend(page)
  await page.clock.install()
  await page.goto('/service-resources?role=worker&refresh=off')
  await expect(page.getByTestId('process-list')).toContainText('1.50 核')
  const input = page.getByRole('textbox', { name: '登记主机名或 IP（精确匹配）', exact: true })
  await input.fill('m'); await input.fill('me'); await input.fill('meta')
  expect(state.listCalls).toHaveLength(1)
  await page.clock.fastForward(301)
  await expect(page).toHaveURL(url => url.searchParams.get('registered_host') === 'meta')
  await expect.poll(() => state.listCalls.length).toBe(2)
  expect(state.listCalls.at(-1)).toMatchObject({ registered_host: 'meta', role: 'worker' })
  await page.locator('.process-filters .el-select:has(input[aria-label="在线状态"])').click()
  await page.getByRole('option', { name: '离线', exact: true }).click()
  await expect(page).toHaveURL(url => url.searchParams.get('status') === 'down')
  await expect.poll(() => state.listCalls.length).toBe(3)
  await expect(page.getByRole('button', { name: '搜索', exact: true })).toHaveCount(0)
})

test('one automatic service cycle advances its selected trend and closing the dialog stops trend reads', async ({ page }) => {
  const state = await backend(page)
  const servicePage = page.locator('.process-resources')
  await page.clock.install()
  await page.goto('/service-resources?instance_id=1&role=worker')
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  await expect(servicePage).toHaveAttribute('aria-busy', 'false')
  const url = page.url()
  state.setEnd('2026-10-10T00:00:15Z')
  await page.clock.fastForward(15001)
  await expect.poll(() => state.trendCalls.length).toBe(2)
  expect(state.listCalls).toHaveLength(2); expect(state.calls).toHaveLength(2)
  expect(state.trendCalls.at(-1)).toMatchObject({ instance_id: '1', end: '2026-10-10T00:00:15Z', start: '2026-10-09T23:55:15Z' })
  await expect(page.getByTestId('process-trend').getByRole('button', { name: '刷新', exact: true })).toBeEnabled()
  expect(page.url()).toBe(url)
  await page.locator('.el-dialog__headerbtn').click()
  await expect(page).toHaveURL(url => !url.searchParams.has('instance_id'))
  await expect(page.getByTestId('process-list')).toContainText('1.50 核')
  // The list may render before totals finish and reload schedules the next cycle.
  await expect(servicePage).toHaveAttribute('aria-busy', 'false')
  const listCount = state.listCalls.length
  await page.clock.fastForward(15001)
  await expect.poll(() => state.listCalls.length).toBe(listCount + 1)
  await expect(servicePage).toHaveAttribute('aria-busy', 'false')
  expect(state.trendCalls).toHaveLength(2)
})

test('one interval setting restores in both controls and off survives filters, scope and reload', async ({ page }) => {
  const state = await backend(page)
  await page.clock.install()
  await page.goto('/service-resources?instance_id=1&refresh=10')
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  for (const id of ['process-refresh', 'process-trend-refresh']) await expect(page.getByTestId(id)).toContainText('每 10 秒')
  await page.getByTestId('process-trend-refresh').click()
  await page.getByRole('option', { name: '关闭自动刷新', exact: true }).click()
  await expect(page).toHaveURL(/refresh=off/)
  await page.locator('.el-dialog__headerbtn').click()
  await page.getByRole('button', { name: '全部实例', exact: true }).click()
  await expect(page).toHaveURL(url => url.searchParams.get('refresh') === 'off' && url.searchParams.get('status') === 'all')
  await page.reload()
  await expect(page.getByTestId('process-refresh-status')).toContainText('手工刷新')
  await expect(page.getByTestId('process-list')).toContainText('1.50 核')
  const count = state.calls.length
  await page.clock.fastForward(120001)
  expect(state.calls).toHaveLength(count)
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect.poll(() => state.calls.length).toBe(count + 1)
  expect(state.listCalls.every(call => !Object.hasOwn(call, 'refresh'))).toBe(true)
})

test('slow cycles preserve the displayed readings, do not overlap and pause discards delayed results', async ({ page }) => {
  const state = await backend(page)
  await page.clock.install()
  await page.goto('/service-resources?instance_id=1')
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  state.hold()
  await page.clock.fastForward(15001)
  await expect.poll(() => state.calls.length).toBe(2)
  await expect(page.getByTestId('process-list')).toContainText('1.50 核')
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  await page.clock.fastForward(60001)
  expect(state.calls).toHaveLength(2)
  await visibility(page, true)
  await expect(page.getByTestId('process-refresh-status')).toContainText('已暂停')
  state.release()
  await page.clock.fastForward(60001)
  expect(state.calls).toHaveLength(2); expect(state.trendCalls).toHaveLength(1)
  state.setEnd('2026-10-10T00:00:30Z')
  await visibility(page, false)
  await expect.poll(() => state.trendCalls.length).toBe(2)
  expect(state.trendCalls.at(-1).end).toBe('2026-10-10T00:00:30Z')
})

test('automatic source failures clear old readings, recover, and denial stops until explicit refresh', async ({ page }) => {
  const state = await backend(page)
  await page.clock.install()
  await page.goto('/service-resources?instance_id=1')
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  state.setMode('unavailable')
  await page.clock.fastForward(15001)
  await expect(page.getByTestId('process-error')).toBeVisible()
  await expect(page.getByTestId('process-list')).not.toContainText('1.50 核')
  await expect(page.getByTestId('process-trend-memory')).toHaveCount(0)
  state.setMode('valid')
  await page.clock.fastForward(15001)
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  state.setTrendMode('denied')
  await page.clock.fastForward(15001)
  await expect(page.getByTestId('process-refresh-status')).toContainText('已停止')
  const count = state.calls.length
  await page.clock.fastForward(60001)
  expect(state.calls).toHaveLength(count)
  state.setTrendMode('valid')
  await page.getByTestId('process-trend').getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  await expect(page.getByTestId('process-refresh-status')).toContainText('已开启')
})

test('a restarted instance cannot become the selected trend and leaving the page cancels the timer', async ({ page }) => {
  const state = await backend(page)
  await page.clock.install()
  await page.goto('/service-resources?instance_id=1')
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  state.replaceInstance(1, 30)
  await page.clock.fastForward(15001)
  await expect(page.getByTestId('process-trend-error')).toContainText('重新选择')
  await expect(page.getByTestId('process-trend-memory')).toHaveCount(0)
  expect(state.trendCalls).toHaveLength(1)
  await page.evaluate(() => { history.pushState({}, '', '/monitoring-targets'); window.dispatchEvent(new PopStateEvent('popstate')) })
  await expect(page.getByTestId('process-list')).toHaveCount(0)
  const count = state.listCalls.length
  await page.clock.fastForward(60001)
  expect(state.listCalls).toHaveLength(count)
})

async function expectTrendChartLayout(page) {
  for (const metric of ['cpu', 'memory']) {
    const container = page.getByTestId(`process-trend-${metric}`)
    await expect(container.locator('canvas')).toBeVisible()
    await expect.poll(async () => container.evaluate(element => {
      const bounds = element.getBoundingClientRect(), canvas = element.querySelector('canvas').getBoundingClientRect()
      return canvas.top >= bounds.top - 1 && canvas.bottom <= bounds.bottom + 1 && canvas.left >= bounds.left - 1 && canvas.right <= bounds.right + 1
    })).toBe(true)
  }
  const cpu = await page.getByTestId('process-trend-cpu').locator('canvas').boundingBox()
  const memoryHeading = await page.getByTestId('process-trend-memory').locator('..').locator('h3').boundingBox()
  expect(cpu.y + cpu.height).toBeLessThanOrEqual(memoryHeading.y)
}

for (const locale of ['zh-cn', 'en']) test(`current process trends restore their scope, draw two charts and keep gaps (${locale})`, async ({ page }, testInfo) => {
  const state = await backend(page, { locale })
  await page.goto('/service-resources')
  await expect(page.getByTestId('process-list')).toContainText(locale === 'en' ? '1.50 cores' : '1.50 核')
  await page.locator('.module-summary').first().click()
  await page.getByTestId('process-list').getByRole('button', { name: locale === 'en' ? 'View trend' : '查看趋势', exact: true }).first().click()
  await expect(page).toHaveURL(url => url.searchParams.get('instance_id') === '1' && !url.searchParams.has('range'))
  const dialog = page.getByTestId('process-trend')
  await expect(dialog).toContainText('native-1')
  for (const metric of ['cpu', 'memory']) await expect(page.getByTestId(`process-trend-${metric}`).locator('canvas')).toBeVisible()
  await expectTrendChartLayout(page)
  const scopeHelp = dialog.getByRole('button', { name: locale === 'en' ? /CPU and memory since this process started/ : /只显示本次进程启动后/ })
  await scopeHelp.focus()
  await expect(page.getByRole('tooltip')).toContainText(locale === 'en' ? 'missing valid samples remain gaps' : '曲线保留断点')
  await scopeHelp.blur()
  expect(state.trendCalls.at(-1)).toMatchObject({ instance_id: '1', start: '2026-10-09T23:55:00Z', end: '2026-10-10T00:00:00Z' })
  const range = dialog.locator('.el-select').first()
  await range.click()
  await page.getByRole('option', { name: locale === 'en' ? 'Last hour' : '近 1 小时', exact: true }).click()
  await expect(page).toHaveURL(/range=1h/)
  await expect(page.getByTestId('process-trend-cpu').locator('canvas')).toBeVisible()
  await page.reload()
  await expect(dialog).toContainText('native-1')
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  expect(state.trendCalls.at(-1).start).toBe('2026-10-09T23:00:00Z')
  await page.setViewportSize({ width: 375, height: 800 })
  await expectTrendChartLayout(page)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath(`process-trend-${locale}-narrow.png`), fullPage: true, animations: 'disabled' })
  const memory = page.getByTestId('process-trend-memory').locator('canvas')
  await memory.scrollIntoViewIfNeeded()
  await expect(memory).toBeInViewport()
  await page.screenshot({ path: testInfo.outputPath(`process-trend-${locale}-memory.png`), fullPage: true, animations: 'disabled' })
})

test('trend failures clear charts without clearing a still-authorized instance page', async ({ page }) => {
  const state = await backend(page)
  await page.goto('/service-resources?instance_id=1')
  const dialog = page.getByTestId('process-trend')
  await expect(page.getByTestId('process-trend-cpu').locator('canvas')).toBeVisible()
  for (const mode of ['unavailable', 'wrong-owner']) {
    state.setTrendMode(mode)
    await dialog.getByRole('button', { name: '刷新', exact: true }).click()
    await expect(page.getByTestId('process-trend-error')).toBeVisible()
    await expect(page.getByTestId('process-trend-cpu')).toHaveCount(0)
    await expect(page.getByTestId('process-list')).toContainText('mac-process-1')
  }
  state.setTrendMode('valid')
  await dialog.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  state.setTrendMode('denied')
  await dialog.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByTestId('process-list')).not.toContainText('mac-process-1')
  await expect(page.getByTestId('process-trend-cpu')).toHaveCount(0)
})

test('a closed trend response cannot overwrite a newly selected instance', async ({ page }) => {
  const state = await backend(page, { trendHeld: true })
  await page.goto('/service-resources?instance_id=1')
  await expect.poll(() => state.trendCalls.length).toBe(1)
  await page.locator('.el-dialog__headerbtn').click()
  await expect(page).toHaveURL(url => !url.searchParams.has('instance_id'))
  await page.locator('.module-summary').first().click()
  await page.getByTestId('process-list').getByRole('button', { name: '查看趋势', exact: true }).nth(1).click()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  state.release()
  await expect(page.getByTestId('process-trend')).toContainText('native-2')
  await expect(page.getByTestId('process-trend')).not.toContainText('native-1')
  await expect(page.getByTestId('process-trend-error')).toHaveCount(0)
})

test('revoked identity clears a held process trend before its response arrives', async ({ page }) => {
  const state = await backend(page, { trendHeld: true })
  await page.goto('/service-resources?instance_id=1')
  await expect.poll(() => state.trendCalls.length).toBe(1)
  await setIdentity(page, identity([]))
  state.release()
  await expect(page.getByTestId('process-trend')).toHaveCount(0)
  await expect(page.getByText('当前身份无权查看服务监控。', { exact: false })).toBeVisible()
})

for (const locale of ['zh-cn', 'en']) test(`worker purposes are visible on their own instances and refresh removes outdated labels (${locale})`, async ({ page }, testInfo) => {
  const state = await backend(page, { workerTypes: true, locale })
  await page.goto('/service-resources')
  const list = page.getByTestId('process-list')
  const rows = list.getByTestId('process-instance')
  const role = id => rows.locator(`[data-testid="process-role"][title="typed-${id}"]`)
  const labels = locale === 'en'
    ? ['Scan worker', 'One-shot sync worker', 'Continuous sync worker', 'Worker', 'Worker', 'Backend']
    : ['扫描任务进程', '单次同步任务进程', '持续同步任务进程', '任务进程', '任务进程', '后端服务']
  await expect(rows).toHaveCount(6)
  for (const [index, label] of labels.entries()) {
    const purpose = role(index + 1)
    await expect(purpose).toHaveText(label)
    await expect(purpose).toHaveAttribute('title', `typed-${index + 1}`)
  }
  await expect(list).toContainText(locale === 'en' ? '1.50 cores' : '1.50 核')
  await page.screenshot({ path: testInfo.outputPath(`worker-types-${locale}-desktop.png`), fullPage: true })
  await page.setViewportSize({ width: 375, height: 800 })
  await expect(role(3)).toContainText(labels[2])
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath(`worker-types-${locale}-narrow.png`), fullPage: true })
  state.setRuntimeName(2, null)
  await page.getByRole('button', { name: locale === 'en' ? 'Refresh' : '刷新', exact: true }).click()
  await expect(role(2)).toHaveText(labels[3])
  await expect(list).not.toContainText(labels[1])
  await expect(role(3)).toHaveText(labels[2])
  await page.reload()
  await expect(role(2)).toHaveText(labels[3])
})

test('service resources use current System instances, local explanations and correct process units', async ({ page }) => {
  const state = await backend(page)
  await page.goto('/service-resources')
  const list = page.getByTestId('process-list')
  await expect(list).toContainText('1.50 核')
  await expect(list).toContainText('0.00 核')
  await expect(list).toContainText('1.00 GiB')
  await list.locator('.module-summary').click()
  await expect(list.locator('article').first().getByText('1小时', { exact: true })).toBeVisible()
  await expect(list).toContainText('未关联主机')
  await expect(list).toContainText('采样时间')
  await list.locator('.instance-metrics .field-help').first().hover()
  await expect(page.getByRole('tooltip')).toContainText('1 核 ≈ 占满一个逻辑核，可超过 1 核')
  expect(state.calls.at(-1)).toBe('1,2')
  state.setMode('warmup')
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(list).toContainText('等待完整一分钟有效采样')
  await expect(list).toContainText('1.00 GiB')
})

test('failed evidence clears metrics but keeps the authorized instance list; owner denial clears both', async ({ page }) => {
  const state = await backend(page)
  await page.goto('/service-resources')
  await expect(page.getByTestId('process-list')).toContainText('1.50 核')
  for (const mode of ['unavailable', 'wrong-owner']) {
    state.setMode(mode)
    await page.getByRole('button', { name: '刷新', exact: true }).click()
    await expect(page.getByTestId('process-error')).toBeVisible()
    await expect(page.getByTestId('process-list')).toContainText('mac-process-1')
    await expect(page.getByTestId('process-list')).not.toContainText('1.50 核')
  }
  state.setMode('denied')
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByTestId('process-list')).not.toContainText('mac-process-1')
})

test('revoked permissions cannot receive a delayed service response', async ({ page }) => {
  const state = await backend(page, { held: true })
  await page.goto('/service-resources')
  await expect(page.getByTestId('process-list')).toContainText('mac-process-1')
  await expect.poll(() => state.calls.length).toBe(1)
  await setIdentity(page, identity([]))
  state.release()
  await expect(page.getByText('当前身份无权查看服务监控。', { exact: false })).toBeVisible()
  await expect(page.getByTestId('process-list')).toHaveCount(0)
})

test('service filters and paging restore the exact System scope without manual targets', async ({ page }) => {
  const state = await backend(page, { locale: 'en' })
  await page.goto('/service-resources?module_name=monitor&role=worker&status=up')
  await expect(page.getByTestId('process-list')).toContainText('1.50 cores')
  expect(state.listCalls[0]).toMatchObject({ module_name: 'monitor', role: 'worker', status: 'up', page_size: '20' })
  await page.locator('.el-pagination button.btn-next').click()
  await expect(page).toHaveURL(/page=2/)
  await expect(page.getByTestId('process-list')).not.toContainText('mac-process-1')
  await page.reload()
  expect(state.listCalls.at(-1).page).toBe('2')
  expect(state.calls).toHaveLength(1)
})

test('default scope finds declared online sources beyond historical pages and retains failures', async ({ page }, testInfo) => {
  const state = await backend(page, { scopes: true })
  state.setMode('failed')
  await page.goto('/service-resources')
  const list = page.getByTestId('process-list')
  await expect(list).toContainText('mac-process-1')
  await expect(list).toContainText('mac-process-2')
  await expect(list).toContainText('采集失败')
  await expect(list).not.toContainText('history-')
  await expect(list).not.toContainText('not-connected')
  expect(state.listCalls.at(-1)).toMatchObject({ status: 'up', process_metrics_declared: 'true' })
  await expect(list.getByTestId('process-module-card')).toHaveCount(1)
  await page.getByRole('button', { name: '全部实例', exact: true }).click()
  await expect(page).toHaveURL(url => url.searchParams.get('status') === 'all' && url.searchParams.get('process_metrics_declared') === 'all')
  await expect(list).toContainText('history-0')
  await expect(page.locator('.el-pagination')).toContainText('共 27 条')
  expect(state.listCalls.at(-1)).not.toHaveProperty('status')
  expect(state.listCalls.at(-1)).not.toHaveProperty('process_metrics_declared')
  await page.locator('.el-pagination button.btn-next').click()
  await expect(list).toContainText('not-connected')
  await expect(list).toContainText('未接入采集')
  await page.reload()
  await expect(list).toContainText('not-connected')
  expect(state.listCalls.at(-1).page).toBe('2')
  await page.getByRole('button', { name: '在线且已启用采集', exact: true }).click()
  await expect(page).toHaveURL(url => !url.search)
  await expect(list).toContainText('mac-process-2')
  await expect(list).toContainText('采集失败')
  expect(state.listCalls.at(-1).page).toBe('1')
  await page.screenshot({ path: testInfo.outputPath('service-scope-desktop.png'), fullPage: true })
  await page.setViewportSize({ width: 375, height: 800 })
  await expect(page.getByRole('button', { name: '全部实例', exact: true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath('service-scope-narrow.png'), fullPage: true })
})

test('collection filter is explicit, restores in English and leaves the all-instances action available on empty results', async ({ page }) => {
  const state = await backend(page, { scopes: true, locale: 'en' })
  await page.goto('/service-resources?status=down&process_metrics_declared=false')
  await expect(page.getByTestId('process-list')).toContainText('No matching service instances')
  await page.locator('.collection-filter .field-help').hover()
  await expect(page.getByRole('tooltip', { name: /Enabled does not mean collection succeeded/ })).toContainText('Enabled does not mean collection succeeded')
  await page.mouse.move(0, 0)
  await page.reload()
  expect(state.listCalls.at(-1)).toMatchObject({ status: 'down', process_metrics_declared: 'false' })
  await expect(page.locator('.collection-filter .el-select')).toContainText('Collection not enabled')
  await page.locator('.el-select:has(input[aria-label="Online status"])').click()
  await page.getByRole('option', { name: 'Online', exact: true }).click()
  await expect(page.getByTestId('process-list')).toContainText('not-connected')
  expect(state.listCalls.at(-1)).toMatchObject({ status: 'up', process_metrics_declared: 'false', page: '1' })
  await page.getByRole('button', { name: 'All instances', exact: true }).click()
  await expect(page.getByTestId('process-list')).toContainText('history-0')
})


for (const locale of ['zh-cn', 'en']) test(`registered address filter survives trend and reload, and reset restores current scope (${locale})`, async ({ page }, info) => {
  const state = await backend(page, { locale, instances: [
    { id: 1, role: 'backend', registered_host: 'db.internal', module_url: 'http://db.internal:8180' },
    { id: 2, role: 'backend', registered_host: 'db.internal', module_url: 'http://db.internal:8190' },
    { id: 3, role: 'backend', registered_host: 'other.internal', runtime_hostname: 'db.internal', module_url: 'http://other.internal:8180' },
    { id: 4, role: 'worker', registered_host: '', runtime_hostname: 'db.internal', module_url: '', health_check_url: '' }
  ] })
  const address = page.getByRole('textbox', { name: locale === 'en' ? 'Registered hostname or IP (exact match)' : '登记主机名或 IP（精确匹配）', exact: true })
  const reset = page.getByRole('button', { name: locale === 'en' ? 'Reset' : '重置', exact: true })
  await page.goto('/service-resources?refresh=off')
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(4)
  await address.fill('  DB.INTERNAL  ')
  await address.press('Enter')
  await expect(page).toHaveURL(/registered_host=db.internal/)
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(2)
  await expect(address).toHaveValue('db.internal')
  expect(state.listCalls.at(-1).registered_host).toBe('db.internal')
  await expect.poll(() => state.calls.at(-1)).toBe('1,2')
  await page.screenshot({ path: info.outputPath(`service-address-${locale}.png`), fullPage: true })
  await page.locator('.module-summary').first().click()
  await page.getByTestId('process-list').getByRole('button', { name: locale === 'en' ? 'View trend' : '查看趋势', exact: true }).first().click()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  await page.reload()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  expect(state.listCalls.at(-1)).toMatchObject({ module_name: 'monitor' })
  expect(state.trendCalls.at(-1)).not.toHaveProperty('registered_host')
  await page.locator('.el-dialog__headerbtn').click()
  await page.getByTestId('back-to-modules').click()
  await expect(address).toHaveValue('db.internal')
  await reset.click()
  await expect(page).toHaveURL(/service-resources\?refresh=off$/)
  await expect(address).toHaveValue('')
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(4)
  expect(state.listCalls.at(-1)).toMatchObject({ page: '1', status: 'up', process_metrics_declared: 'true' })
  expect(state.listCalls.at(-1)).not.toHaveProperty('registered_host')
  // Same canonical route still clears an unsubmitted draft.
  await address.fill('not-submitted.internal')
  await reset.click()
  await expect(address).toHaveValue('')
})

test('address input commits after debounce and subsequent refresh retains it', async ({ page }) => {
  const state = await backend(page, { instances: [{ id: 1, registered_host: 'db.internal' }, { id: 2, registered_host: 'other.internal' }] })
  await page.clock.install()
  await page.goto('/service-resources?registered_host=db.internal')
  await expect(page.getByTestId('process-list')).toContainText('1.50 核')
  const address = page.getByRole('textbox', { name: '登记主机名或 IP（精确匹配）', exact: true })
  await address.fill('other.internal')
  await page.clock.fastForward(15001)
  await expect.poll(() => state.calls.length).toBe(2)
  await expect(page.getByRole('button', { name: '刷新', exact: true })).toBeEnabled()
  expect(state.listCalls.at(-1).registered_host).toBe('other.internal')
  expect(state.calls.at(-1)).toBe('2')
  await expect(address).toHaveValue('other.internal')
  await address.press('Enter')
  await expect.poll(() => state.calls.at(-1)).toBe('2')
  await expect(page).toHaveURL(/registered_host=other.internal/)
})


test('relative instance time applies selection immediately, advances per request and stays out of trends', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-10-22T10:00:00Z') })
  const state = await backend(page, { instances: Array.from({ length: 21 }, (_, i) => ({ id: i + 1, registered_at: '2026-10-22T09:59:00Z' })) })
  await page.goto('/service-resources?time_period=1h')
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(20)
  const first = state.listCalls.at(-1)
  expect(first.status).toBe('up')
  expect(Date.parse(first.time_to) - Date.parse(first.time_from)).toBe(3600000)
  expect(Date.parse(first.time_to)).toBeGreaterThanOrEqual(Date.parse('2026-10-22T10:00:00Z'))
  expect(first).not.toHaveProperty('time_period')
  const period = page.locator('.runtime-instance-time-filter .el-select').nth(1)
  await period.click()
  await page.getByRole('option', { name: '近 24 小时', exact: true }).click()
  await expect(page).toHaveURL(/time_period=24h$/)
  await expect.poll(() => state.listCalls.length).toBe(2)
  await expect(page.getByRole('button', { name: '刷新', exact: true })).toBeEnabled()
  const applied = state.listCalls.at(-1)
  await page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000))
  await page.clock.fastForward(15001)
  await expect.poll(() => state.listCalls.length).toBe(3)
  await expect(page.getByRole('button', { name: '刷新', exact: true })).toBeEnabled()
  expect(Date.parse(state.listCalls.at(-1).time_from)).toBeGreaterThan(Date.parse(applied.time_from))
  expect(Date.parse(state.listCalls.at(-1).time_to) - Date.parse(state.listCalls.at(-1).time_from)).toBe(86400000)
  await expect(period).toContainText('近 24 小时')
  await page.clock.resume()
  await page.locator('.el-pagination button.btn-next').click()
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(1)
  expect(state.listCalls.at(-1).page).toBe('2')
  await expect(period).toContainText('近 24 小时')
  await page.locator('.module-summary').first().click()
  await page.locator('article[data-instance-id="21"]').getByRole('button', { name: '查看趋势', exact: true }).click()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  expect(state.trendCalls.at(-1)).not.toHaveProperty('time_from')
  expect(state.trendCalls.at(-1)).not.toHaveProperty('time_basis')
  await page.reload()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  expect(state.listCalls.at(-1)).toMatchObject({ module_name: 'monitor', page: '2' })
  await expect(page).toHaveURL(url => url.searchParams.get('time_period') === '24h' && url.searchParams.get('page') === '2')
})

for (const locale of ['zh-cn', 'en']) test(`custom offline time is fixed, half-open, current-only and resettable (${locale})`, async ({ page }, info) => {
  const state = await backend(page, { locale, instances: [
    { id: 1, status: 'down', registered_at: '2026-10-01T00:00:00Z', stopped_at: '2026-10-22T10:15:00Z' },
    { id: 2, status: 'down', registered_at: '2026-10-01T00:00:00Z', stopped_at: '2026-10-22T11:00:00Z' },
    { id: 3, status: 'up', registered_at: '2026-10-22T10:15:00Z', stopped_at: null },
    { id: 4, status: 'down', registered_at: '2026-10-01T00:00:00Z', stopped_at: '2026-10-22T10:00:00Z' }
  ] })
  const from = '2026-10-22T18:00:00+08:00', to = '2026-10-22T19:00:00+08:00'
  await page.goto('/service-resources?' + new URLSearchParams({ status: 'all', refresh: 'off', time_basis: 'offline', time_period: 'custom', time_from: from, time_to: to }))
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(2)
  await expect.poll(() => state.calls.at(-1)).toBe('1,4')
  const first = state.listCalls.at(-1)
  expect(first).toMatchObject({ time_basis: 'offline', time_from: '2026-10-22T10:00:00.000Z', time_to: '2026-10-22T11:00:00.000Z' })
  expect(first).not.toHaveProperty('status')
  await page.locator('.runtime-instance-time-filter .field-help').hover()
  await expect(page.getByRole('tooltip', { name: locale === 'en' ? /recovered instances/ : /恢复后退出结果/ })).toContainText(locale === 'en' ? 'recovered instances' : '恢复后退出结果')
  await page.mouse.move(0, 0)
  await page.reload()
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(2)
  expect(state.listCalls.at(-1)).toEqual(first)
  state.setStatus(1, 'up')
  await page.getByRole('button', { name: locale === 'en' ? 'Refresh' : '刷新', exact: true }).click()
  await expect.poll(() => state.calls.at(-1)).toBe('4')
  expect(state.listCalls.at(-1)).toEqual(first)
  await page.setViewportSize({ width: 390, height: 844 })
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath(`service-time-${locale}.png`), fullPage: true })
  await page.getByRole('button', { name: locale === 'en' ? 'Reset' : '重置', exact: true }).click()
  await expect(page).toHaveURL(/service-resources\?refresh=off$/)
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(2)
  expect(state.listCalls.at(-1)).toMatchObject({ status: 'up' })
  expect(state.listCalls.at(-1)).not.toHaveProperty('time_basis')
  expect(state.listCalls.at(-1)).not.toHaveProperty('time_from')
  const control = page.locator('.runtime-instance-time-filter .el-select').nth(1)
  await control.click()
  await page.getByRole('option', { name: locale === 'en' ? 'Custom range' : '自定义时间', exact: true }).click()
  const count = state.listCalls.length
  await expect(page.getByRole('button', { name: locale === 'en' ? 'Search' : '搜索', exact: true })).toHaveCount(0)
  await expect(page.locator('.runtime-instance-time-filter').getByRole('status')).toContainText(locale === 'en' ? 'Select both' : '请选择完整')
  await expect(page).toHaveURL(/service-resources\?refresh=off$/)
  expect(state.listCalls).toHaveLength(count)
  const dates = page.locator('.runtime-instance-time-filter .el-range-input')
  await dates.nth(0).fill('2026-10-22 10:00:00')
  await dates.nth(0).press('Tab')
  await dates.nth(1).fill('2026-10-22 11:00:00')
  await dates.nth(1).press('Enter')
  const expected = await page.evaluate(() => ({ time_from: new Date(2026, 9, 22, 10).toISOString(), time_to: new Date(2026, 9, 22, 11).toISOString() }))
  await expect.poll(() => state.listCalls.at(-1)).toMatchObject(expected)
  await expect(page).toHaveURL(url => url.searchParams.get('time_period') === 'custom' && url.searchParams.get('time_from') === expected.time_from)
})

for (const locale of ['zh-cn', 'en']) test(`service stop reasons preserve System intersections, paging and recovery (${locale})`, async ({ page }, testInfo) => {
  const en = locale === 'en'
  const graceful = en ? 'Graceful Exit' : '正常退出', expired = en ? 'Lease expired; possible unexpected exit' : '租约超时，疑似异常退出'
  const all = en ? 'All instances' : '全部实例'
  const state = await backend(page, { locale, instances: [
    { id: 1, stop_reason: 'lease_expired', registered_at: '2026-10-22T10:00:00Z' },
    { id: 2, status: 'down', stop_reason: 'graceful', stopped_at: '2026-10-22T10:30:00Z' },
    ...Array.from({ length: 23 }, (_, index) => ({ id: index + 3, status: 'down', stop_reason: 'lease_expired', stopped_at: '2026-10-22T10:30:00Z', process_metrics_declared: index !== 22 })),
    { id: 26, status: 'down', stop_reason: 'future_reason', stopped_at: '2026-10-22T10:30:00Z' }
  ] })
  let filteredSummaryReceived = false, releaseFilteredSummary
  const filteredSummaryHeld = new Promise(resolve => { releaseFilteredSummary = resolve })
  await page.route('**/api/v1/monitor/platform/process_resource_summaries?**', async route => {
    if (new URL(route.request().url()).searchParams.get('instance_ids') === '2' && !filteredSummaryReceived) {
      filteredSummaryReceived = true
      await filteredSummaryHeld
    }
    await route.fallback()
  })
  await page.setViewportSize({ width: 390, height: 900 })
  await page.goto('/service-resources?status=all&time_basis=offline&refresh=off&page=2')
  const reason = page.locator('.process-filters .el-select').filter({ has: page.locator(`input[aria-label="${en ? 'Stop Reason' : '下线原因'}"]`) })
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(4)
  await expect.poll(() => state.calls.at(-1)).toBe('22,23,24,26')
  const previous = state.listCalls.length
  await reason.click()
  await page.getByRole('option', { name: graceful, exact: true }).click()
  await expect(reason).toContainText(graceful)
  await expect.poll(() => state.listCalls.at(-1)?.stop_reason).toBe('graceful')
  expect(state.listCalls).toHaveLength(previous + 1)
  await expect(page).toHaveURL(url => url.searchParams.get('stop_reason') === 'graceful' && url.searchParams.get('status') === 'all' && url.searchParams.get('time_basis') === 'offline' && !url.searchParams.has('page'))
  await expect(page.getByTestId('process-stop-reason')).toHaveText([graceful])
  await expect.poll(() => filteredSummaryReceived).toBe(true)
  // System rows are intentionally visible before the separate resource request
  // reaches its fixture. A rendered stop reason is not that request's barrier.
  expect(state.calls.at(-1)).toBe('22,23,24,26')
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toContainText(['mac-process-2'])
  await expect(page.getByTestId('process-list').locator('.instance-metrics dd strong')).toHaveText(['—', '—', '—'])
  releaseFilteredSummary()
  await expect.poll(() => state.calls.at(-1)).toBe('2')
  expect(state.trendCalls).toHaveLength(0)
  await page.locator('.module-summary').first().click()
  await expect(page.getByRole('button', { name: en ? 'View trend' : '查看趋势', exact: true })).toBeDisabled()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await expect(page.locator('.el-select__popper:visible')).toHaveCount(0)
  await page.screenshot({ path: testInfo.outputPath(`service-stop-reason-${locale}.png`), fullPage: true })
  await page.getByTestId('back-to-modules').click()
  await reason.click()
  await page.getByRole('option', { name: expired, exact: true }).click()
  await page.getByRole('button', { name: all, exact: true }).click()
  await expect(page.getByTestId('process-stop-reason')).toHaveText(Array(20).fill(expired))
  expect(state.listCalls.at(-1)).toMatchObject({ stop_reason: 'lease_expired', time_basis: 'offline', page: '1' })
  expect(state.listCalls.at(-1)).not.toHaveProperty('status')
  expect(state.listCalls.at(-1)).not.toHaveProperty('process_metrics_declared')
  await expect(page.getByTestId('process-list')).toContainText(en ? 'does not prove that the process exited' : '不能据此断定进程已经退出')
  await page.locator('.el-pagination button.btn-next').click()
  await expect.poll(() => state.calls.at(-1)).toBe('23,24,25')
  await page.reload()
  await expect(page.getByTestId('process-stop-reason')).toHaveText(Array(3).fill(expired))
  await expect(reason).toContainText(expired)
  expect(state.listCalls.at(-1)).toMatchObject({ stop_reason: 'lease_expired', page: '2', time_basis: 'offline' })
  state.setStatus(23, 'up')
  await page.getByRole('button', { name: en ? 'Refresh' : '刷新', exact: true }).click()
  await expect.poll(() => state.calls.at(-1)).toBe('24,25')
  const summaries = state.calls.length
  await page.getByRole('button', { name: en ? 'Online with collection enabled' : '在线且已启用采集', exact: true }).click()
  await expect(page.getByTestId('process-stop-reason')).toHaveCount(0)
  expect(state.calls).toHaveLength(summaries)
  expect(state.listCalls.at(-1)).toMatchObject({ status: 'up', stop_reason: 'lease_expired', time_basis: 'offline', process_metrics_declared: 'true', page: '1' })
  await page.getByRole('button', { name: en ? 'Reset' : '重置', exact: true }).click()
  await expect(page).toHaveURL(/service-resources\?refresh=off$/)
  await expect(page.getByTestId('process-instance')).toHaveCount(2)
  await expect(page.getByTestId('process-stop-reason')).toHaveCount(0)
  await expect(reason).toContainText(en ? 'All stop reasons' : '全部下线原因')
  expect(state.listCalls.at(-1)).not.toHaveProperty('stop_reason')
})

test('automatic service refresh keeps the applied reason separate from its draft', async ({ page }) => {
  const state = await backend(page, { instances: [
    { id: 1, status: 'down', stop_reason: 'lease_expired' },
    { id: 2, status: 'down', stop_reason: 'graceful' }
  ] })
  await page.clock.install()
  await page.goto('/service-resources?status=all&stop_reason=lease_expired&refresh=10')
  await expect(page.getByTestId('process-stop-reason')).toHaveText(['租约超时，疑似异常退出'])
  const reason = page.locator('.process-filters .el-select:has(input[aria-label="下线原因"])')
  await reason.click()
  await page.getByRole('option', { name: '正常退出', exact: true }).click()
  await expect.poll(() => state.calls.at(-1)).toBe('2')
  const refresh = page.getByRole('button', { name: '刷新', exact: true })
  await expect(refresh).toBeEnabled()
  const before = state.listCalls.length
  await page.clock.fastForward(10001)
  await expect.poll(() => state.listCalls.length).toBeGreaterThan(before)
  expect(state.listCalls.at(-1).stop_reason).toBe('graceful')
  await expect(reason).toContainText('正常退出')
  await expect(page.getByTestId('process-stop-reason')).toHaveText(['正常退出'])
  await expect(refresh).toBeEnabled()
  state.setStatus(2, 'up')
  const beforeRecovery = state.listCalls.length
  await page.clock.fastForward(10001)
  await expect.poll(() => state.listCalls.length).toBeGreaterThan(beforeRecovery)
  await expect(page.getByTestId('process-stop-reason')).toHaveCount(0)
})


for (const locale of ['zh-cn', 'en']) test(`host IP matches declared hosts including endpoint-free workers and survives paging, trend and reset (${locale})`, async ({ page }, info) => {
  const en = locale === 'en', ip = '192.0.2.7'
  const state = await backend(page, { locale, instances: [
    ...Array.from({ length: 23 }, (_, i) => ({ id: i + 1, host_node_ips: [ip], registered_host: '', module_url: '' })),
    { id: 24, host_node_ips: ['192.0.2.70'], registered_host: ip, runtime_hostname: ip },
    { id: 25, host_node_ips: [ip], status: 'down' },
    { id: 26, host_node_ips: [ip], process_metrics_declared: false }
  ] })
  await page.goto('/service-resources?module_name=monitor&role=worker&refresh=off')
  const input = page.getByRole('textbox', { name: en ? 'Host IP (exact match)' : '承载主机 IP（精确匹配）', exact: true })
  const list = page.getByTestId('process-list')
  await expect(list.getByTestId('process-instance')).toHaveCount(20)
  await input.fill(`  ${ip}  `)
  await input.press('Enter')
  await expect(page).toHaveURL(url => url.searchParams.get('node_ip') === ip && !url.searchParams.has('page'))
  await expect(input).toHaveValue(ip)
  await expect(page.locator('.el-pagination__total')).toContainText('23')
  await expect.poll(() => state.calls.at(-1)).toBe(Array.from({ length: 20 }, (_, i) => i + 1).join(','))
  expect(state.hostReads).toEqual([])
  await page.locator('.el-pagination .btn-next').click()
  await expect.poll(() => state.calls.at(-1)).toBe('21,22,23')
  expect(state.listCalls.at(-1)).toMatchObject({ page: '2', node_ip: ip, module_name: 'monitor', role: 'worker' })
  await page.reload()
  await expect(list.getByTestId('process-instance')).toHaveCount(3)
  await expect(input).toHaveValue(ip)
  await page.locator('.module-summary').first().click()
  await list.getByRole('button', { name: en ? 'View trend' : '查看趋势', exact: true }).first().click()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  expect(state.trendCalls.at(-1)).not.toHaveProperty('node_ip')
  await page.locator('.el-dialog__headerbtn').click()
  await page.getByTestId('back-to-modules').click()
  await page.getByRole('button', { name: en ? 'All instances' : '全部实例', exact: true }).click()
  await expect(page.locator('.el-pagination__total')).toContainText('25')
  expect(state.listCalls.at(-1).node_ip).toBe(ip)
  await page.getByRole('button', { name: en ? 'Reset' : '重置', exact: true }).click()
  await expect(page).toHaveURL(/service-resources\?refresh=off$/)
  await expect(input).toHaveValue('')
  await expect(list.getByTestId('process-instance')).toHaveCount(24)
  expect(state.listCalls.at(-1)).not.toHaveProperty('node_ip')
  await input.fill('not-submitted')
  await page.getByRole('button', { name: en ? 'Reset' : '重置', exact: true }).click()
  await expect(input).toHaveValue('')
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(input).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath(`service-host-ip-${locale}.png`), fullPage: true })
})

test('System host IP matching accepts IPv6 and mapped IPv4, rejects invalid literals without broadening scope', async ({ page }) => {
  const state = await backend(page, { instances: [
    { id: 1, host_node_ips: ['2001:db8::7'] },
    { id: 2, host_node_ips: ['192.0.2.7'] },
    { id: 3, host_node_ips: [], registered_host: '192.0.2.7', runtime_hostname: '2001:db8::7' }
  ] })
  for (const [node_ip, id] of [['2001:0DB8:0:0:0:0:0:7', '1'], ['::ffff:192.0.2.7', '2']]) {
    await page.goto('/service-resources?' + new URLSearchParams({ node_ip, refresh: 'off' }))
    await expect.poll(() => state.calls.at(-1)).toBe(id)
    await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(1)
    expect(state.listCalls.at(-1).node_ip).toBe(node_ip)
  }
  for (const node_ip of ['host.internal', '192.0.2.7:9100', '192.0.2.0/24', 'fe80::1%en0']) {
    const count = state.calls.length
    await page.goto('/service-resources?' + new URLSearchParams({ node_ip, refresh: 'off' }))
    await expect(page.getByTestId('process-error')).toContainText('查询条件无效')
    await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(0)
    expect(state.listCalls.at(-1).node_ip).toBe(node_ip)
    expect(state.calls).toHaveLength(count)
  }
  await page.goto('/service-resources?node_ip=192.0.2.7&node_ip=192.0.2.70&refresh=off')
  await expect(page).toHaveURL(/service-resources\?refresh=off$/)
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(3)
  expect(state.listCalls.at(-1)).not.toHaveProperty('node_ip')
})

test('host IP auto refresh uses only submitted values and combines endpoint, time and reason conditions', async ({ page }) => {
  const state = await backend(page, { instances: [
    { id: 1, host_node_ips: ['192.0.2.7'], registered_host: 'db.internal', status: 'down', stop_reason: 'graceful', stopped_at: '2026-10-22T10:30:00Z' },
    { id: 2, host_node_ips: ['192.0.2.8'], registered_host: 'db.internal', status: 'down', stop_reason: 'graceful', stopped_at: '2026-10-22T10:30:00Z' },
    { id: 3, host_node_ips: ['192.0.2.7'], registered_host: 'other.internal', status: 'down', stop_reason: 'graceful', stopped_at: '2026-10-22T10:30:00Z' }
  ] })
  await page.clock.install()
  const query = new URLSearchParams({ node_ip: '192.0.2.7', registered_host: 'db.internal', status: 'down', stop_reason: 'graceful', time_basis: 'offline', time_period: 'custom', time_from: '2026-10-22T10:00:00.000Z', time_to: '2026-10-22T11:00:00.000Z', refresh: '10' })
  await page.goto('/service-resources?' + query)
  await expect.poll(() => state.calls.at(-1)).toBe('1')
  const input = page.getByRole('textbox', { name: '承载主机 IP（精确匹配）', exact: true })
  await input.fill('192.0.2.8')
  const count = state.calls.length
  await page.clock.fastForward(10001)
  await expect.poll(() => state.calls.length).toBe(count + 1)
  expect(state.listCalls.at(-1).node_ip).toBe('192.0.2.8')
  await expect(input).toHaveValue('192.0.2.8')
  await input.press('Enter')
  await expect.poll(() => state.calls.at(-1)).toBe('2')
  expect(state.listCalls.at(-1)).toMatchObject({ node_ip: '192.0.2.8', registered_host: 'db.internal', status: 'down', stop_reason: 'graceful', time_basis: 'offline' })
})

for (const locale of ['zh-cn', 'en']) test(`host or runtime name uses exact System scope, paging, trends and reset (${locale})`, async ({ page }, info) => {
  const en = locale === 'en'
  const state = await backend(page, { locale, instances: [
    ...Array.from({ length: 21 }, (_, i) => ({ id: i + 1, host_node_name: 'Shared-HOST', registered_host: '', module_url: '' })),
    { id: 22, host_node_name: 'other', runtime_hostname: 'shared-host', registered_host: '' },
    { id: 23, host_node_name: 'shared-host-extra', registered_host: 'shared-host' },
    { id: 24, host_node_name: 'shared-host', status: 'down' },
    { id: 25, host_node_name: 'shared-host', process_metrics_declared: false }
  ] })
  await page.goto('/service-resources?module_name=monitor&role=worker&refresh=off')
  const input = page.getByRole('textbox', { name: en ? 'Host or runtime name' : '宿主名或运行环境名', exact: true })
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(20)
  await input.fill('  SHARED-host  ')
  await input.press('Enter')
  await expect(page).toHaveURL(url => url.searchParams.get('node_name') === 'SHARED-host' && !url.searchParams.has('page'))
  await expect(input).toHaveValue('SHARED-host')
  await expect(page.locator('.el-pagination__total')).toContainText('22')
  await expect.poll(() => state.calls.at(-1)).toBe(Array.from({ length: 20 }, (_, i) => i + 1).join(','))
  expect(state.hostReads).toEqual([])
  await page.locator('.el-pagination .btn-next').click()
  await expect.poll(() => state.calls.at(-1)).toBe('21,22')
  await page.reload()
  await expect(input).toHaveValue('SHARED-host')
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(2)
  expect(state.listCalls.at(-1)).toMatchObject({ node_name: 'SHARED-host', module_name: 'monitor', role: 'worker', page: '2' })
  await page.locator('.module-summary').first().click()
  await page.locator('article[data-instance-id="21"]').getByRole('button', { name: en ? 'View trend' : '查看趋势', exact: true }).click()
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
  expect(state.trendCalls.at(-1)).not.toHaveProperty('node_name')
  await expect(page).toHaveURL(url => url.searchParams.get('node_name') === 'SHARED-host' && url.searchParams.get('instance_id') === '21')
  await page.locator('.el-dialog__headerbtn').click()
  await page.getByTestId('back-to-modules').click()
  await page.getByRole('button', { name: en ? 'All instances' : '全部实例', exact: true }).click()
  await expect(page.locator('.el-pagination__total')).toContainText('24')
  expect(state.listCalls.at(-1)).toMatchObject({ node_name: 'SHARED-host', page: '1' })
  await input.fill('shared')
  await input.press('Enter')
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(0)
  await page.getByRole('button', { name: en ? 'Reset' : '重置', exact: true }).click()
  await expect(page).toHaveURL(/service-resources\?refresh=off$/)
  await expect(input).toHaveValue('')
  await expect(page.getByTestId('process-instance')).toHaveCount(23)
  await input.fill('unsaved-name')
  await page.getByRole('button', { name: en ? 'Reset' : '重置', exact: true }).click()
  await expect(input).toHaveValue('')
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(input).toBeVisible()
  await page.locator('.host-name-filter .field-help').hover()
  await expect(page.getByRole('tooltip', { name: en ? /not the display name/ : /不是主机管理中的显示名称/ })).toContainText(en ? 'not the display name' : '不是主机管理中的显示名称')
  await page.mouse.move(0, 0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath(`service-host-name-${locale}.png`), fullPage: true })
})

test('name auto refresh retains the applied value and intersects host IP, endpoint and offline conditions', async ({ page }) => {
  const common = { host_node_ips: ['192.0.2.7'], registered_host: 'db.internal', status: 'down', stop_reason: 'graceful', stopped_at: '2026-10-22T10:30:00Z' }
  const state = await backend(page, { instances: [
    { ...common, id: 1, host_node_name: 'host-a' },
    { ...common, id: 2, runtime_hostname: 'host-b' },
    { ...common, id: 3, host_node_name: 'host-b', host_node_ips: ['192.0.2.8'] },
    { ...common, id: 4, host_node_name: 'host-b', registered_host: 'other.internal' },
    { ...common, id: 5, host_node_name: 'host-b', stop_reason: 'lease_expired' },
    { ...common, id: 6, host_node_name: 'host-b', stopped_at: '2026-10-21T10:30:00Z' }
  ] })
  await page.clock.install()
  const query = new URLSearchParams({ node_name: 'HOST-A', node_ip: '192.0.2.7', registered_host: 'db.internal', status: 'down', stop_reason: 'graceful', time_basis: 'offline', time_period: 'custom', time_from: '2026-10-22T10:00:00.000Z', time_to: '2026-10-22T11:00:00.000Z', refresh: '10' })
  await page.goto('/service-resources?' + query)
  await expect.poll(() => state.calls.at(-1)).toBe('1')
  const input = page.getByRole('textbox', { name: '宿主名或运行环境名', exact: true })
  await input.fill('HOST-B')
  const count = state.calls.length
  await page.clock.fastForward(10001)
  await expect.poll(() => state.calls.length).toBe(count + 1)
  expect(state.listCalls.at(-1).node_name).toBe('HOST-B')
  await expect(input).toHaveValue('HOST-B')
  await input.press('Enter')
  await expect.poll(() => state.calls.at(-1)).toBe('2')
  expect(state.listCalls.at(-1)).toMatchObject({ node_name: 'HOST-B', node_ip: '192.0.2.7', registered_host: 'db.internal', status: 'down', stop_reason: 'graceful', time_basis: 'offline' })
  expect(state.hostReads).toEqual([])
  await page.goto('/service-resources?node_name=host-a&node_name=host-b&refresh=off&status=all')
  await expect(page).toHaveURL(url => !url.searchParams.has('node_name'))
  await expect(page.getByTestId('process-list').getByTestId('process-instance')).toHaveCount(6)
  expect(state.listCalls.at(-1)).not.toHaveProperty('node_name')
})

for (const [locale, verified] of [['zh-cn', true], ['zh-cn', false], ['en', true], ['en', false]]) {
  test(`container values, bounds and local explanations stay separate from process RSS (${locale}, verified=${verified})`, async ({ page }, testInfo) => {
    await backend(page, { locale, containerVerified: verified })
    await page.goto('/service-resources?instance_id=1&refresh=off')
    const section = page.getByTestId('container-resources')
    await expect(section).toBeVisible()
    await expect(section.getByTestId('container-cpu')).toContainText('0.25')
    await expect(section.getByTestId('container-memory')).toContainText('64')
    if (verified) {
      await expect(section.getByTestId('container-cpuRatio')).toContainText('50.00')
      await expect(section.getByTestId('container-memoryRatio')).toContainText('128')
      await expect(section.getByTestId('container-proof-state')).toHaveText(locale === 'en' ? 'Container identity and limits verified' : '容器身份与限额已核验')
    } else {
      await expect(section.getByTestId('container-cpuRatio')).toContainText('—')
      await expect(section.getByTestId('container-missing').first()).toContainText(locale === 'en' ? 'cannot be verified' : '尚不可核验')
    }
    await expect(section).not.toContainText(locale === 'en' ? 'including helper processes' : '含容器内辅助进程')
    const scopeHelp = section.getByRole('heading', { level: 3 }).getByRole('button')
    await scopeHelp.hover()
    await expect(page.getByRole('tooltip')).toContainText(locale === 'en' ? 'including helper processes' : '含容器内辅助进程')
    const memoryHelp = section.getByTestId('container-memory').getByRole('button')
    await memoryHelp.focus()
    await expect(page.getByRole('tooltip').filter({ hasText: 'memory.current' })).toContainText('RSS')
    await memoryHelp.blur()
    await section.getByTestId('container-proof-state').getByRole('button').focus()
    await expect(page.getByRole('tooltip').filter({ hasText: verified ? locale === 'en' ? 'guaranteed capacity' : '保证可用容量' : locale === 'en' ? 'No valid container proof' : '尚无有效容器证明' })).toBeVisible()
    await expect(section).not.toContainText('native-1')
    await page.screenshot({ path: testInfo.outputPath(`container-usage-${locale}.png`), fullPage: true })
  })
}

for (const locale of ['zh-cn', 'en']) test(`native instances explain unavailable cgroup sampling without four empty cards (${locale})`, async ({ page }) => {
  await backend(page, { locale, containerResponse: body => {
    body.observation.collection = { state: 'not_connected', sampled_at: null }
    for (const row of body.observation.series) Object.assign(row.points[0], { value: null, sampled_at: null, data_state: 'not_connected' })
  } })
  await page.goto('/service-resources?instance_id=1&refresh=off')
  const status = page.getByTestId('container-not-connected')
  await expect(status).toHaveText(locale === 'en' ? 'Cgroup sampling not connected' : '未接入资源组采集')
  await status.getByRole('button').focus()
  await expect(page.getByRole('tooltip')).toContainText(locale === 'en' ? 'Native macOS' : '原生 macOS')
  await expect(page.getByTestId('container-proof-state')).toHaveCount(0)
  await expect(page.getByTestId('container-cpu')).toHaveCount(0)
  await expect(page.getByTestId('process-trend-memory').locator('canvas')).toBeVisible()
})

test('reset cancels a queued filter and restores the existing automatic refresh cycle', async ({ page }) => {
  const state = await backend(page)
  await page.clock.install()
  await page.goto('/service-resources?refresh=10')
  await expect(page.getByTestId('process-list')).toBeVisible()
  await expect(page.getByRole('button', { name: '刷新', exact: true })).toBeEnabled()
  const input = page.getByRole('textbox', { name: '登记主机名或 IP（精确匹配）', exact: true })
  await input.fill('discarded')
  await page.getByRole('button', { name: '重置', exact: true }).click()
  await page.clock.fastForward(301)
  await expect(input).toHaveValue('')
  expect(state.listCalls).toHaveLength(1)
  await page.clock.fastForward(10001)
  await expect.poll(() => state.listCalls.length).toBe(2)
  expect(state.listCalls.at(-1)).not.toHaveProperty('registered_host')
})

test('IME composition waits for completion and a route change cancels pending text', async ({ page }) => {
  const state = await backend(page)
  await page.clock.install()
  await page.goto('/service-resources?refresh=off')
  await expect(page.getByTestId('process-list')).toBeVisible()
  const input = page.getByRole('textbox', { name: '登记主机名或 IP（精确匹配）', exact: true })
  await input.dispatchEvent('compositionstart')
  await input.fill('meta')
  await page.clock.fastForward(301)
  expect(state.listCalls).toHaveLength(1)
  await input.dispatchEvent('compositionend')
  await page.clock.fastForward(301)
  await expect.poll(() => state.listCalls.at(-1).registered_host).toBe('meta')
  await input.fill('obsolete')
  await page.goto('/service-resources?registered_host=manager&refresh=off')
  await expect(input).toHaveValue('manager')
  await page.clock.fastForward(301)
  expect(state.listCalls.at(-1).registered_host).toBe('manager')
  expect(state.listCalls.some(row => row.registered_host === 'obsolete')).toBe(false)
})

test('module cards merge paged roles with frontend samples and expand to per-instance details', async ({ page }) => {
  const nodeID = 'f83e9874-2164-4411-a5c0-650d143006cf'
  await backend(page, { identity: identity(hostPermissions), instances: [
    ...Array.from({ length: 20 }, (_, i) => ({ id: i + 1, module_name: 'monitor', role: 'backend' })),
    { id: 21, module_name: 'monitor', role: 'worker' }
  ] })
  await page.route('**/api/v1/monitor/platform/frontend_*', async route => {
    const { pathname, searchParams } = new URL(route.request().url())
    const host = { node_id: nodeID, display_name: '前端节点' }
    if (pathname.endsWith('/frontend_nodes')) return route.fulfill({ json: { data: [{ node_id: nodeID, display_name: host.display_name, enabled: true }] } })
    if (!pathname.endsWith('/frontend_observations')) return route.fulfill({ status: 500, json: {} })
    expect(searchParams.get('node_id')).toBe(nodeID)
    return route.fulfill({ json: { node: { node_id: nodeID }, source_state: 'collecting', queried_at: '2026-11-19T06:00:00Z', data: [
      { module: 'console', mode: 'vite', entry_up: true, asset_up: true, cpu_cores: 0, memory_bytes: 65536, restart_count: null },
      { module: 'monitor', mode: 'compose', entry_up: true, asset_up: false, cpu_cores: null, memory_bytes: null, restart_count: 0 },
      { module: 'portal', mode: 'kubernetes', entry_up: true, asset_up: true, cpu_cores: 0.25, memory_bytes: 16777216, restart_count: null }
    ] } })
  })
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.goto('/service-resources?refresh=off')
  const cards = page.getByTestId('process-module-card')
  const monitor = page.locator('.module-group[data-module="monitor"]')
  const summary = monitor.locator('.module-summary')
  await expect(cards).toHaveCount(3)
  await expect(page.getByRole('tab')).toHaveCount(0)
  await expect(summary.locator('.role-metrics > *')).toHaveText([
    '', 'CPU 占用', '内存占用', '后端服务', '1.50 核', '20.00 GiB',
    '前端', '—', '—', '任务进程', '0.00 核', '1.00 GiB'
  ])
  await expect(cards.filter({ hasText: 'console' }).locator('.module-summary')).toContainText('64.00 KiB')
  await expect(cards.filter({ hasText: 'portal' }).locator('.module-summary')).toContainText('16.00 MiB')
  await expect(monitor.locator('article')).toHaveCount(21)
  await expect(monitor.locator('.module-details')).toBeHidden()
  const sizes = await cards.evaluateAll(items => items.map(item => [item.offsetWidth, item.offsetHeight]))
  expect(sizes.every(([w,h]) => Math.abs(w - sizes[0][0]) <= 1 && h === sizes[0][1])).toBe(true)
  await page.setViewportSize({ width: 640, height: 440 })
  await summary.scrollIntoViewIfNeeded()
  const scrollY = await page.evaluate(() => window.scrollY)
  expect(scrollY).toBeGreaterThan(0)
  const compactSizes = await cards.evaluateAll(items => items.map(item => [item.offsetWidth, item.offsetHeight]))
  await summary.focus()
  await page.keyboard.press('Enter')
  await expect(monitor.locator('.frontend-detail')).toContainText('不可用')
  await expect(monitor.locator('.frontend-detail')).toContainText('Compose')
  await expect(monitor.getByRole('article', { name: 'mac-process-21' })).toBeVisible()
  await expect(page).toHaveURL(url => url.searchParams.get('detail_module') === 'monitor')
  await expect(page.getByRole('heading', { name: 'monitor · 模块详情' })).toBeVisible()
  await expect(monitor.locator('article')).toHaveCount(21)
  await expect(page.locator('.module-summary')).toHaveCount(0)
  await expect(page.getByTestId('process-totals')).toHaveCount(0)
  await expect(page.getByRole('button', { name: '配置前端采集' })).toHaveCount(0)
  await page.goBack()
  await expect(cards).toHaveCount(3)
  await expect(summary).toBeFocused()
  expect(await cards.evaluateAll(items => items.map(item => [item.offsetWidth, item.offsetHeight]))).toEqual(compactSizes)
  expect(Math.abs(await page.evaluate(() => window.scrollY) - scrollY)).toBeLessThanOrEqual(1)
  await page.getByRole('button', { name: 'console · 模块详情' }).click()
  await expect(page.getByRole('heading', { name: 'console · 模块详情' })).toBeVisible()
  await expect(page.locator('.frontend-detail')).toContainText('64.00 KiB')
  await expect(page.getByTestId('process-instance')).toHaveCount(0)
  await page.reload()
  await expect(page.locator('.frontend-detail')).toContainText('64.00 KiB')
  await page.goBack()
  await page.getByRole('button', { name: 'portal · 模块详情' }).click()
  await expect(page.locator('.frontend-detail')).toContainText('Kubernetes · Nginx')
  await expect(page.locator('.frontend-detail')).toContainText('容器工作集')
  await expect(page.locator('.frontend-detail')).toContainText('16.00 MiB')
})

test('empty frontend discovery reports its status without a configuration shortcut', async ({ page }) => {
  await backend(page, { identity: identity([...hostPermissions, 'monitor.monitoring_target.read']) })
  await page.goto('/service-resources')
  await expect(page.getByTestId('frontend-status')).toHaveText('尚未配置前端采集节点')
  await expect(page.getByRole('combobox', { name: '选择前端采集节点' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '配置前端采集' })).toHaveCount(0)
})

test('module cards merge all visible frontend nodes and show each deployment in detail', async ({ page }) => {
  await backend(page, { identity: identity(hostPermissions), instances: [] })
  const nodes = [
    { node_id: '10000000-0000-4000-8000-000000000001', display_name: '开发节点 A', enabled: true },
    { node_id: '10000000-0000-4000-8000-000000000002', display_name: '开发节点 B', enabled: true }
  ]
  const calls = []
  let missing = false, denied = false
  await page.route('**/api/v1/monitor/platform/frontend_nodes', route => route.fulfill({ json: { data: nodes } }))
  await page.route('**/api/v1/monitor/platform/frontend_observations?*', route => {
    const params = new URL(route.request().url()).searchParams
    const index = nodes.findIndex(n => n.node_id === params.get('node_id'))
    const view = params.get('view'), selected = params.get('modules')
    calls.push([index, view, selected])
    if (index === 1 && denied) return route.fulfill({ status: 403, json: {} })
    const deployments = [
      { module: 'console', mode: 'vite', cpu_cores: (index + 1) / 4, memory_bytes: (index + 1) * 1024 ** 2 },
      { module: 'monitor', mode: index ? 'kubernetes' : 'vite', cpu_cores: 0, memory_bytes: 1024 ** 2 }
    ]
    if (index === 1) deployments.push({ module: 'portal', mode: 'compose', cpu_cores: 0, memory_bytes: 4096 })
    const data = view === 'inventory'
      ? deployments.map(({ module, mode }) => ({ module, mode, entry_up: true }))
      : deployments.filter(row => selected.split(',').includes(row.module) && !(missing && index === 1 && row.module === 'console'))
    return route.fulfill({ json: { node: nodes[index], source_state: 'collecting', data } })
  })
  await page.goto('/service-resources?refresh=off&node_id=' + nodes[0].node_id)
  const card = page.getByRole('button', { name: 'console · 模块详情' })
  await expect(card).toContainText('3.00 MiB')
  await expect(card).toContainText('0.75 核')
  await expect(page.getByRole('combobox', { name: '选择前端采集节点' })).toHaveCount(0)
  await expect(page).toHaveURL('/service-resources?refresh=off')
  await expect(page.getByRole('button', { name: 'portal · 模块详情' })).toContainText('4.00 KiB')
  const monitor = page.getByRole('button', { name: 'monitor · 模块详情' })
  await expect(monitor).toContainText('0.00 核')
  await expect(monitor).toContainText('分项查看')
  expect(calls.filter(([, view]) => view === 'cards')).toEqual([
    [0, 'cards', 'console,monitor'], [1, 'cards', 'console,monitor,portal']
  ])
  await card.click()
  const details = page.locator('.frontend-detail')
  await expect(details).toContainText([/开发节点 A.*1\.00 MiB/, /开发节点 B.*2\.00 MiB/])
  await page.getByTestId('back-to-modules').click()
  await expect(card).toBeFocused()
  await card.click()
  await expect(details).toHaveCount(2)
  await page.reload()
  await expect(details).toContainText([/开发节点 A.*1\.00 MiB/, /开发节点 B.*2\.00 MiB/])
  expect(calls.slice(-2)).toEqual([[0, 'detail', 'console'], [1, 'detail', 'console']])
  missing = true
  await page.getByTestId('back-to-modules').click()
  await expect(card).toContainText('缺样')
  await expect(card).not.toContainText('1.00 MiB')
  await expect(card).not.toContainText('0.25 核')

  nodes[1].enabled = false
  const refresh = page.getByRole('button', { name: '刷新', exact: true })
  const before = calls.length
  await refresh.click()
  await expect(page.getByTestId('frontend-status')).toContainText('开发节点 B · 当前节点的前端采集已停用')
  await expect(card).toContainText('1.00 MiB')
  await expect(card).toContainText('仅已知节点')
  expect(calls.slice(before).map(([index]) => index)).toEqual([0, 0])
  nodes[1].enabled = true
  denied = true
  await refresh.click()
  await expect(page.getByTestId('process-module-card')).toHaveCount(0)
})

test('an inventory gap affects only modules known on that node until a fresh inventory replaces it', async ({ page }) => {
  await backend(page, { identity: identity(hostPermissions), instances: [] })
  const nodes = [
    { node_id: '10000000-0000-4000-8000-000000000001', display_name: '开发节点 A', enabled: true },
    { node_id: '10000000-0000-4000-8000-000000000002', display_name: '开发节点 B', enabled: true }
  ]
  let secondModules = ['console']
  await page.route('**/api/v1/monitor/platform/frontend_nodes', route => route.fulfill({ json: { data: nodes } }))
  await page.route('**/api/v1/monitor/platform/frontend_observations?*', route => {
    const params = new URL(route.request().url()).searchParams
    const node = nodes.find(item => item.node_id === params.get('node_id'))
    const modules = node === nodes[0] ? ['console', 'monitor'] : secondModules
    const data = (modules || []).map(module => params.get('view') === 'inventory'
      ? { module, mode: 'vite', entry_up: true }
      : { module, mode: 'vite', cpu_cores: 0.25, memory_bytes: 1024 ** 2 })
    return route.fulfill({ json: { node, source_state: modules ? 'collecting' : 'no_sample', data } })
  })
  await page.goto('/service-resources?refresh=off')
  const shared = page.getByRole('button', { name: 'console · 模块详情' })
  const independent = page.getByRole('button', { name: 'monitor · 模块详情' })
  const refresh = page.getByRole('button', { name: '刷新', exact: true })
  await expect(shared).toContainText('2.00 MiB')
  secondModules = null
  await refresh.click()
  await expect(page.getByTestId('frontend-status')).toContainText('开发节点 B')
  await expect(shared).toContainText('1.00 MiB')
  await expect(shared).toContainText('仅已知节点')
  await expect(independent).toContainText('1.00 MiB')
  await expect(independent).not.toContainText('仅已知节点')
  secondModules = ['portal']
  await refresh.click()
  await expect(page.getByRole('button', { name: 'portal · 模块详情' })).toContainText('1.00 MiB')
  await expect(shared).not.toContainText('仅已知节点')
  await expect(shared).toContainText('1.00 MiB')
  nodes[1].enabled = false
  await refresh.click()
  const portal = page.getByRole('button', { name: 'portal · 模块详情' })
  await expect(portal).toContainText('已停用')
  await expect(portal).not.toContainText('1.00 MiB')
  await portal.click()
  await expect(page.locator('.frontend-detail').filter({ hasText: '开发节点 B' })).toContainText('前端采集已停用')
})

test('module pagination keeps replicas together and scopes page refresh and detail reads', async ({ page }) => {
  const id = 'f83e9874-2164-4411-a5c0-650d143006cf'
  const modules = [...Array.from({ length: 19 }, (_, i) => 'module' + String(i).padStart(2, '0')), 'monitor']
  const instances = modules.map((module_name, i) => ({ id: i + 1, module_name, role: 'backend' }))
  instances.push({ id: 21, module_name: 'monitor', role: 'worker' }, { id: 22, module_name: 'monitor', role: 'backend' })
  const fixture = await backend(page, { instances, identity: identity(hostPermissions) })
  const queries = []
  const node = { node_id: id, display_name: '开发节点', enabled: true }
  await page.route('**/api/v1/monitor/platform/frontend_*', route => {
    const { pathname, searchParams } = new URL(route.request().url())
    if (pathname.endsWith('/frontend_nodes')) return route.fulfill({ json: { data: [node] } })
    const view = searchParams.get('view'), selected = searchParams.get('modules')
    queries.push({ view, selected })
    const names = view === 'inventory' ? ['console', 'monitor'] : selected.split(',')
    return route.fulfill({ json: { node, source_state: 'collecting', data: names.map(module => ({
      module, mode: 'vite', entry_up: true, cpu_cores: 0.25, memory_bytes: 65536
    })) } })
  })
  await page.clock.install()
  await page.goto('/service-resources')
  const cards = page.getByTestId('process-module-card')
  await expect(cards).toHaveCount(20)
  await expect(page.locator('.process-resources')).toHaveAttribute('aria-busy', 'false')
  expect(queries.at(-1)).toEqual({ view: 'cards', selected: 'console' })
  expect(fixture.calls.join(',').split(',')).not.toContain('20')
  await page.locator('.el-pagination .btn-next').click()
  await expect(cards).toHaveCount(1)
  await expect(cards).toContainText('2.00 GiB')
  await expect(page.locator('.process-resources')).toHaveAttribute('aria-busy', 'false')
  expect(fixture.calls.at(-1)).toBe('20,21,22')
  const before = queries.length
  await page.clock.fastForward(15001)
  await expect.poll(() => queries.length).toBe(before + 2)
  expect(queries.slice(before)).toEqual([{ view: 'inventory', selected: null }, { view: 'cards', selected: 'monitor' }])
  await cards.getByRole('button', { name: 'monitor · 模块详情' }).click()
  await expect(page.locator('.frontend-detail')).toBeVisible()
  expect(queries.at(-1)).toEqual({ view: 'detail', selected: 'monitor' })
  await page.getByTestId('back-to-modules').click()
  await expect(cards).toHaveCount(1)
  await expect(cards.locator('.module-summary')).toBeFocused()
  await expect(page).toHaveURL(url => url.searchParams.get('page') === '2' && !url.searchParams.has('detail_module'))
})

test('frontend gap evidence stays per node and per metric through pause, timeout, recovery and denial', async ({ page }) => {
  await backend(page, { identity: identity(hostPermissions), instances: [] })
  const nodes = [
    { node_id: boundHostID, display_name: '采集节点 A', enabled: true },
    { node_id: '10000000-0000-4000-8000-000000000002', display_name: '采集节点 B', enabled: true }
  ]
  const first = '2026-10-10T00:00:05.125Z', next = '2026-10-10T00:00:18Z'
  let phase = 'valid'
  await page.route('**/api/v1/monitor/platform/frontend_nodes', route => route.fulfill({ json: { data: nodes } }))
  await page.route('**/api/v1/monitor/platform/frontend_observations?*', route => {
    const params = new URL(route.request().url()).searchParams
    const node = nodes.find(item => item.node_id === params.get('node_id'))
    const a = node === nodes[0]
    if (a && phase === 'timeout') return route.fulfill({ status: 504, json: { error_code: 'observability_query_timeout' } })
    if (a && phase === 'denied') return route.fulfill({ status: 403, json: {} })
    const sampled_at = a && phase === 'valid' ? first : next
    const row = { module: 'monitor', mode: 'kubernetes', entry_up: true, asset_up: true, sampled_at,
      cpu_cores: a && phase === 'warming' ? null : 0, memory_bytes: (a ? 8 : 4) * 1024 ** 2 }
    return route.fulfill({ json: { node, source_state: 'collecting', queried_at: '2026-10-10T00:00:20Z', data: [row] } })
  })
  await page.goto('/service-resources?detail_module=monitor&refresh=off')
  const a = page.locator('.frontend-detail').filter({ hasText: '采集节点 A' })
  const b = page.locator('.frontend-detail').filter({ hasText: '采集节点 B' })
  const refresh = page.getByRole('button', { name: '刷新', exact: true })
  await expect(a).toContainText('0.00 核')
  await expect(a.locator('time').first()).toHaveAttribute('datetime', first)
  await expect(b.locator('time').first()).toHaveAttribute('datetime', next)
  phase = 'warming'
  await refresh.click()
  await expect(a).toContainText('等待完整 CPU 窗口')
  await expect(a.locator('time').first()).toHaveAttribute('datetime', first)
  await expect(a.locator('time').last()).toHaveAttribute('datetime', next)
  nodes[0].enabled = false
  await refresh.click()
  await expect(a).toContainText('前端采集已停用')
  await expect(a).not.toContainText('8.00 MiB')
  await expect(a.locator('time').first()).toHaveAttribute('datetime', first)
  await expect(b).toContainText('4.00 MiB')
  nodes[0].enabled = true
  phase = 'timeout'
  await refresh.click()
  await expect(a).toContainText('资源查询超时')
  await expect(a.locator('time').first()).toHaveAttribute('datetime', first)
  phase = 'recovered'
  await refresh.click()
  await expect(a).toContainText('8.00 MiB')
  await expect(a.locator('time').first()).toHaveAttribute('datetime', next)
  phase = 'denied'
  await refresh.click()
  await expect(page.locator('.frontend-detail')).toHaveCount(0)
  await expect(page.locator('.sample-time')).toHaveCount(0)
})

test('failed worker scrape is distinct from its last valid CPU and memory samples', async ({ page }) => {
  const state = await backend(page, { instances: [{ id: 2 }] })
  await page.goto('/service-resources?detail_module=monitor&refresh=off')
  const worker = page.getByTestId('process-instance')
  await expect(worker).toContainText('0.00 核')
  await expect(worker.locator('time')).toHaveCount(2)
  const stamp = await worker.locator('time').first().getAttribute('datetime')
  state.setEnd('2026-10-10T00:00:15Z')
  state.setMode('failed')
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(worker).toContainText('采集失败')
  await expect(worker).not.toContainText('1.00 GiB')
  await expect(worker.locator('time').first()).toHaveAttribute('datetime', stamp)
  state.setMode('denied')
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(worker).toHaveCount(0)
})

for (const authorized of [true, false]) test(`service pause evidence respects read scope and worker purpose (${authorized})`, async ({ page }) => {
  const permissions = authorized ? [...hostPermissions, 'monitor.monitoring_target.read'] : hostPermissions
  const state = await backend(page, { identity: identity(permissions), instances: [
    { id: 2, module_name: 'transfer', metadata: { runtime_name: 'continuous_sync' } }
  ] })
  state.setMode('failed')
  let reads = 0
  await page.route('**/api/v1/monitor/platform/automatic_collection_scopes', route => {
    reads++
    return route.fulfill({ json: { data: [
      { kind: 'service', module_name: 'transfer', role: 'worker', runtime_name: 'sync', enabled: false, observation: 'stopped' },
      { kind: 'service', module_name: 'transfer', role: 'worker', runtime_name: 'continuous_sync', enabled: false, observation: 'stopping' }
    ] } })
  })
  await page.goto('/service-resources?refresh=off')
  await expect(page.locator('.module-summary')).toContainText('采集失败')
  expect(reads).toBe(0)
  await page.locator('.module-summary').click()
  await expect(page.getByTestId('process-instance')).toContainText('采集失败')
  const pause = page.getByTestId('collection-pause')
  if (authorized) {
    await expect(pause).toContainText('正等待停采')
    await expect(pause).not.toContainText('已停采')
  } else {
    await expect(pause).toHaveCount(0)
  }
  state.setMode('valid')
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByTestId('process-instance')).toContainText('1.00 GiB')
  await expect(pause).toHaveCount(0)
  expect(reads).toBe(authorized ? 1 : 0)
})

test('expired process evidence never becomes a current value or a successful sample', async ({ page }) => {
  await backend(page, { instances: [{ id: 1, role: 'backend' }] })
  await page.route('**/platform/process_resource_summaries?*', async route => {
    const stamp = '2026-10-10T00:00:00Z'
    const series = [['process.cpu.core_equivalents', 'cores', 60], ['process.memory.resident_bytes', 'bytes', 0], ['process.uptime_seconds', 'seconds', 0]]
    if (new URL(route.request().url()).searchParams.get('view') === 'cards') series.pop()
    await route.fulfill({ json: { data: [{
      subject: { kind: 'module_instance', id: 1, module_name: 'monitor', role: 'backend', instance_id: 'native-1' },
      node_id: '', policy_version: 1, queried_at: stamp, lookback_seconds: 300,
      collection: { state: 'stale', sampled_at: '2026-10-09T23:58:40Z' },
      series: series.map(([metric_key, unit, window_seconds]) => ({
        metric_key, unit, window_seconds, dimensions: {},
        points: [{ evaluated_at: stamp, sampled_at: '2026-10-09T23:58:40Z', data_state: 'stale', value: 7 }]
      }))
    }] } })
  })
  await page.goto('/service-resources?refresh=off')
  const summary = page.locator('.module-summary')
  await expect(summary).toContainText('已过期')
  await expect(summary).not.toContainText('7.00 核')
  await summary.click()
  const instance = page.getByTestId('process-instance')
  await expect(instance).toContainText('样本已过期')
  await expect(instance.locator('.sample-time').first()).toContainText('暂无记录')
  await expect(instance.locator('.sample-time time')).toHaveCount(0)
})

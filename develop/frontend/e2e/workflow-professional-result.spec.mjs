import { test, expect } from '@playwright/test'
import { developAuthContext } from './developAuthContext.js'

const ID = '11111111-1111-4111-8111-111111111111'
const rows = Array.from({ length: 50 }, (_, i) => ({ instance_id: i + 1, score: 0.9, footprint: (i + 1) * 10.25 }))
const sum = rows.reduce((value, row) => value + row.footprint, 0)
const history = id => ({ execution_id: id, module: 'develop', task_type: 'workflow', status: 'success', progress: 100,
  metadata: { result: { final_result: { runtime_type: 'dataframe', row_count: 50 } } }, outputs: {},
  execution_config: { content: { workflow_definition: { tasks: [] } } } })
const live = (id, deadline) => ({ ...history(id), metadata: { result: { final_result: {
  schema_version: 'addp.workflow.table-result/v1', columns: ['instance_id', 'score', 'footprint'], rows, row_count: 50
}, professional_result_expires_at: deadline } } })
const json = (route, body, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
async function fixture(page, locale = 'zh-cn', resultHandler, executionHandler = (route, id) => json(route, history(id))) {
  await page.addInitScript(locale => localStorage.setItem('addp-lang', locale), locale)
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/v1/system/refresh') return json(route, { access_token: 'isolated-browser-fixture', expires_in: 3600 })
    if (path === '/api/v1/system/users/me') return json(route, { id: 1, username: 'fixture' })
    if (path === '/api/v1/system/auth/context') return json(route, developAuthContext)
    if (path === '/api/v1/meta/engines') return json(route, [])
    if (path.endsWith('/result')) return resultHandler(route)
    if (path.endsWith('/logs')) return json(route, { execution_id: path.split('/').at(-2), logs: [] })
    if (path.startsWith('/api/v1/develop/executions/')) return executionHandler(route, path.split('/').pop())
    return json(route, {})
  })
}

test('file approval details clear when the execution can start', async ({ page }) => {
  let awaiting = true
  const deadline = new Date(Date.now() + 1000 * 60 * 10).toISOString()
  await fixture(page, 'zh-cn', () => { throw new Error('approval wait must not read result rows') }, (route, id) =>
    json(route, awaiting ? {
      ...history(id), status: 'pending', progress: 0, metadata: {},
      file_approval_pending: {
        approved_count: 1, approval_deadline: deadline,
        pending_targets: [{ target_index: 1, node_id: 'save-accumulation' }]
      }
    } : { ...history(id), status: 'running', metadata: {} }))
  await page.goto('/executions/' + ID)
  const pending = page.locator('.file-approval-pending')
  await expect(pending).toContainText('等待文件新建批准')
  await expect(pending).toContainText('已获准 1 项')
  await expect(pending).toContainText('目标 2 · save-accumulation')
  await expect(pending).not.toContainText('目标 1')
  awaiting = false
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(pending).toHaveCount(0)
})

test('workflow processing restores its tab and separates frozen references from node observations', async ({ page }) => {
  const queryId = '22222222-2222-4222-8222-222222222222'
  const deniedId = '33333333-3333-4333-8333-333333333333'
  const noSnapshotId = '44444444-4444-4444-8444-444444444444'
  let denied = false
  const mutations = []
  page.on('request', request => {
    if (!['GET', 'HEAD'].includes(request.method()) && new URL(request.url()).pathname.startsWith('/api/v1/develop/')) {
      mutations.push(request.method())
    }
  })
  await fixture(page, 'zh-cn', () => { throw new Error('processing must not read professional result rows') }, (route, id) => {
    if (id === deniedId || denied) return json(route, { error_code: 'execution_not_found' }, 404)
    if (id === queryId) return json(route, { ...history(id), task_type: 'query' })
    if (id === noSnapshotId) return json(route, history(id))
    return json(route, {
      ...history(id), status: 'failed',
      dev_task: { content: { workflow_definition: { tasks: [{ id: 'current-edited-task' }] } } },
      workflow_process: {
        nodes: [
          { id: 'load-source', operator: 'load', status: 'observed' },
          { id: 'frozen-dissolve', operator: 'dissolve', status: 'failed' },
          { id: 'save-members', operator: 'save', status: 'unknown' }
        ],
        definition_links: [
          { from_node: 'load-source', to_node: 'frozen-dissolve', input_parameter: 'input_gdf' },
          { from_node: 'frozen-dissolve', output_port: 'members', to_node: 'save-members', input_parameter: 'input_df' }
        ]
      }
    })
  })
  await page.goto(`/executions/${ID}?tab=process`)
  await expect(page.getByRole('tab', { name: '加工过程' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByRole('heading', { name: '实际节点状态' })).toBeVisible()
  await expect(page.getByRole('heading', { name: '冻结端口连线' })).toBeVisible()
  const nodes = page.getByTestId('workflow-process-nodes')
  await expect(nodes.getByRole('row').filter({ hasText: 'load-source' })).toContainText('有运行记录')
  await expect(nodes.getByRole('row').filter({ hasText: 'frozen-dissolve' })).toContainText('算子执行失败')
  await expect(nodes.getByRole('row').filter({ hasText: 'save-members' })).toContainText('无运行证据')
  await expect(nodes).not.toContainText('current-edited-task')
  const links = page.getByTestId('workflow-process-links')
  await expect(links.getByRole('row').filter({ hasText: 'input_gdf' })).toContainText('由运行时选择')
  await expect(links.getByRole('cell', { name: 'members', exact: true })).toBeVisible()
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(links).toBeVisible()
  await expect(links.evaluate(el => el.getBoundingClientRect().right <= window.innerWidth + 1)).resolves.toBe(true)

  denied = true
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByRole('tab', { name: '加工过程' })).toHaveCount(0)
  await expect(nodes).toHaveCount(0)
  denied = false
  await page.goto(`/executions/${noSnapshotId}?tab=process`)
  await expect(page.getByText('本次执行的工作流快照不可用')).toBeVisible()
  await page.goto(`/executions/${queryId}?tab=process`)
  await expect(page.getByRole('tab', { name: '加工过程' })).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`/executions/${queryId}$`))
  expect(mutations).toEqual([])
})
async function expectTopTabs(page) {
  const tabs = page.locator('.content-area > .el-tabs')
  const header = await tabs.locator(':scope > .el-tabs__header').boundingBox()
  const content = await tabs.locator(':scope > .el-tabs__content').boundingBox()
  expect(header).not.toBeNull()
  expect(content).not.toBeNull()
  expect(header.y + header.height).toBeLessThanOrEqual(content.y + 1)
}
for (const locale of ['zh-cn', 'en']) test(`professional workflow rows, explicit sum, pagination and clearing in ${locale}`, async ({ page }, testInfo) => {
  const errors = []; page.on('pageerror', e => errors.push(e.message))
  let requests = 0
  const deadline = new Date(Date.now() + 60000).toISOString()
  await fixture(page, locale, route => { requests++; return json(route, live(ID, deadline)) })
  await page.goto(`/executions/${ID}`)
  const section = page.locator('.workflow-professional-result')
  const read = page.getByRole('button', { name: locale === 'en' ? 'View current details' : '查看当次明细', exact: true })
  await expect(read).toBeVisible(); expect(requests).toBe(0)
  await expectTopTabs(page)
  await read.click()
  await expect(section.locator('.query-result')).toBeVisible()
  await expect(section).toContainText('10.25')
  await section.locator('.sum-column-select').click()
  await page.getByRole('option', { name: 'footprint', exact: true }).click()
  await expect(section.getByTestId('professional-sum')).toContainText(String(sum))
  await expect(section.getByTestId('professional-sum')).not.toContainText('m²')
  const next = section.locator('.btn-next'); await next.click()
  await expect(section.locator('.tabular-result-renderer')).toContainText('30')
  await expect(section.getByTestId('professional-sum')).toContainText(String(sum))
  await expect(section.getByRole('button', { name: locale === 'en' ? 'Export current details' : '导出当次明细', exact: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath(`workflow-professional-${locale}-desktop.png`), fullPage: true })
  await page.setViewportSize({ width: 390, height: 844 })
  await expectTopTabs(page)
  await expect(section).toBeVisible()
  expect(await section.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath(`workflow-professional-${locale}-narrow.png`), fullPage: true })
  await page.getByRole('tab', { name: locale === 'en' ? 'Logs' : '执行日志', exact: true }).click()
  await expectTopTabs(page)
  await page.getByRole('tab', { name: locale === 'en' ? 'Inputs' : '输入参数', exact: true }).click()
  await expectTopTabs(page)
  await expect(section.locator('.query-result')).toHaveCount(0)
  await page.getByRole('tab', { name: locale === 'en' ? 'Result' : '执行结果', exact: true }).click()
  await expectTopTabs(page)
  await expect(section.locator('.query-result')).toHaveCount(0)
  await read.click(); await expect(section.locator('.query-result')).toBeVisible()
  await page.evaluate(async () => { const { default: router } = await import('/src/router/index.js'); await router.push('/executions/another') })
  await expect(section.locator('.query-result')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('expired or denied professional results never disclose history rows and do not rerun computation', async ({ page }) => {
  let status = 409, requests = 0, mutations = 0
  await fixture(page, 'zh-cn', route => {
    requests++
    return status === 200 ? json(route, live(ID, new Date(Date.now() - 1).toISOString())) : json(route, { error_code: 'workflow_result_unavailable' }, status)
  })
  page.on('request', request => { if (request.method() === 'POST' && new URL(request.url()).pathname.startsWith('/api/v1/develop/')) mutations++ })
  await page.goto(`/executions/${ID}`)
  const read = page.getByRole('button', { name: '查看当次明细', exact: true })
  for (const code of [409, 403, 404, 200]) {
    status = code; await read.click()
    await expect(page.locator('.workflow-professional-result')).toContainText('当次明细已过期或暂不可读取')
    await expect(page.locator('.workflow-professional-table')).toHaveCount(0)
  }
  expect(requests).toBe(4); expect(mutations).toBe(0)
})

test('deadline clears table and sum while recheck hangs, and late values stay cleared', async ({ page }) => {
  let count = 0, pending
  let deadline
  await fixture(page, 'zh-cn', async route => {
    count++
    if (count === 1) { deadline = new Date(Date.now() + 8500).toISOString(); return json(route, live(ID, deadline)) }
    pending = route
    await new Promise(resolve => { pending.finish = resolve })
    await json(route, live(ID, deadline))
  })
  await page.goto(`/executions/${ID}`)
  await page.getByRole('button', { name: '查看当次明细', exact: true }).click()
  await expect(page.locator('.workflow-professional-table')).toBeVisible()
  await page.locator('.sum-column-select').click(); await page.getByRole('option', { name: 'footprint', exact: true }).click()
  await expect.poll(() => Boolean(pending), { timeout: 8000 }).toBe(true)
  await expect(page.locator('.workflow-professional-table')).toHaveCount(0, { timeout: 6000 })
  await expect(page.getByTestId('professional-sum')).toHaveCount(0)
  pending.finish()
  await expect.poll(() => count).toBe(2)
  await expect(page.locator('.workflow-professional-table')).toHaveCount(0)
})

test('leaving the result tab discards initial late delivery and revoked rechecks clear visible rows', async ({ page }) => {
  let pending, deliver, denied = false
  await fixture(page, 'zh-cn', async route => {
    if (!deliver) {
      pending = route
      await new Promise(resolve => { deliver = resolve })
    }
    return denied ? json(route, { error_code: 'permission_denied' }, 403) : json(route, live(ID, new Date(Date.now() + 60000).toISOString()))
  })
  await page.goto(`/executions/${ID}`)
  await page.getByRole('button', { name: '查看当次明细', exact: true }).click()
  await expect.poll(() => Boolean(pending)).toBe(true)
  await page.getByRole('tab', { name: '输入参数', exact: true }).click(); deliver()
  await page.getByRole('tab', { name: '执行结果', exact: true }).click()
  await expect(page.locator('.workflow-professional-table')).toHaveCount(0)
  await page.getByRole('button', { name: '查看当次明细', exact: true }).click()
  await expect(page.locator('.workflow-professional-table')).toBeVisible()
  denied = true
  await expect(page.locator('.workflow-professional-table')).toHaveCount(0, { timeout: 8000 })
})

test('current permission changes clear visible professional details immediately', async ({ page }) => {
  await fixture(page, 'zh-cn', route => json(route, live(ID, new Date(Date.now() + 60000).toISOString())))
  await page.goto(`/executions/${ID}`)
  await page.getByRole('button', { name: '查看当次明细', exact: true }).click()
  await expect(page.locator('.workflow-professional-table')).toBeVisible()
  await page.evaluate(async () => {
    const { useAuthStore } = await import('/src/store/auth.js')
    const auth = useAuthStore()
    const context = JSON.parse(JSON.stringify(auth.authContext))
    for (const role of context.authorization.role_assignments) {
      role.permissions = role.permissions.filter(permission => permission !== 'develop.data_read.execute')
    }
    auth.authContext = context
  })
  await expect(page.locator('.workflow-professional-table')).toHaveCount(0)
  await expect(page.getByRole('button', { name: '查看当次明细', exact: true })).toHaveCount(0)
})

for (const locale of ['zh-cn', 'en']) test(`formal workflow export downloads server CSV in ${locale}`, async ({ page }) => {
  const deadline = new Date(Date.now() + 60000).toISOString()
  await fixture(page, locale, route => json(route, live(ID, deadline)))
  let submitted, reads = 0
  const session = { id: 71, status: 'success', file_name: 'workflow.csv', download_url: '/api/v1/develop/exports/71/file' }
  await page.route('**/api/v1/develop/**/exports', route => { submitted = route.request().postDataJSON(); return json(route, { ...session, status: 'pending' }) })
  await page.route('**/api/v1/develop/exports/71', route => { reads++; return json(route, session) })
  const csv = ['instance_id,score,footprint', ...rows.map(row => `${row.instance_id},${row.score},${row.footprint}`)].join('\n')
  await page.route('**/api/v1/develop/exports/71/file', route => route.fulfill({ contentType: 'text/csv', body: csv }))
  await page.goto(`/executions/${ID}`)
  await page.getByRole('button', { name: locale === 'en' ? 'View current details' : '查看当次明细', exact: true }).click()
  await page.getByRole('button', { name: locale === 'en' ? 'Export current details' : '导出当次明细', exact: true }).click()
  const download = page.waitForEvent('download')
  await page.getByRole('dialog').getByRole('button', { name: locale === 'en' ? 'Start Export' : '开始导出', exact: true }).click()
  const file = await download
  const { readFile } = await import('node:fs/promises')
  expect(await readFile(await file.path(), 'utf8')).toBe(csv)
  expect(file.suggestedFilename()).toBe('workflow.csv')
  expect(Object.keys(submitted).sort()).toEqual(['file_name', 'format'])
  expect(submitted.format).toBe('csv'); expect(reads).toBe(1)
})

test('workflow export shows current protection refusal instead of downloading JSON', async ({ page }) => {
  await fixture(page, 'zh-cn', route => json(route, live(ID, new Date(Date.now() + 60000).toISOString())))
  const session = { id: 72, status: 'success', file_name: 'workflow.csv', download_url: '/api/v1/develop/exports/72/file' }
  await page.route('**/api/v1/develop/**/exports', route => json(route, session))
  await page.route('**/api/v1/develop/exports/72', route => json(route, session))
  await page.route('**/api/v1/develop/exports/72/file', route => json(route, { error: '保护规则已更新，请重新导出', error_code: 'export_protection_changed' }, 409))
  let downloads = 0; page.on('download', () => downloads++)
  await page.goto(`/executions/${ID}`)
  await page.getByRole('button', { name: '查看当次明细', exact: true }).click()
  await page.getByRole('button', { name: '导出当次明细', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '开始导出', exact: true }).click()
  await expect(page.locator('.el-message')).toContainText('保护规则已更新，请重新导出')
  expect(downloads).toBe(0)
})

test('leaving workflow results stops in-flight export observation and late download', async ({ page }) => {
  await fixture(page, 'zh-cn', route => json(route, live(ID, new Date(Date.now() + 60000).toISOString())))
  let pending, release, statusReads = 0, downloads = 0
  page.on('download', () => downloads++)
  await page.route('**/api/v1/develop/**/exports', async route => {
    pending = true; await new Promise(resolve => { release = resolve })
    await json(route, { id: 73, status: 'success', download_url: '/api/v1/develop/exports/73/file' })
  })
  await page.route('**/api/v1/develop/exports/73', route => { statusReads++; return json(route, {}) })
  await page.goto(`/executions/${ID}`)
  await page.getByRole('button', { name: '查看当次明细', exact: true }).click()
  await page.getByRole('button', { name: '导出当次明细', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: '开始导出', exact: true }).click()
  await expect.poll(() => pending).toBe(true)
  await page.evaluate(async () => { const { default: router } = await import('/src/router/index.js'); await router.push('/executions/another') })
  release()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(statusReads).toBe(0); expect(downloads).toBe(0)
})

for (const locale of ['zh-cn', 'en']) test(`recorded workflow logs, empty and read failure are distinct in ${locale}`, async ({ page }) => {
  const errors = []; page.on('pageerror', e => errors.push(e.message))
  let mode = 'recorded', release
  await fixture(page, locale, route => json(route, history(ID)))
  await page.route('**/api/v1/develop/executions/*/logs', async route => {
    const id = new URL(route.request().url()).pathname.split('/').at(-2)
    const responseMode = mode
    if (responseMode === 'held') await new Promise(resolve => { release = resolve })
    if (responseMode === 'failed') return json(route, { error_code: 'execution_logs_unavailable' }, 503)
    if (responseMode === 'malformed') return json(route, { execution_id: id, logs: ['private-placeholder'] })
    return json(route, { execution_id: id, logs: responseMode === 'empty' ? [] : [
      { timestamp: '2026-11-17T08:00:00Z', level: 'INFO', event: 'workflow_started' },
      { timestamp: '2026-11-17T08:00:01Z', level: 'INFO', event: 'task_progress', task_id: 'node-a', progress: 0 },
      { timestamp: '2026-11-17T08:00:02Z', level: 'ERROR', event: 'workflow_failed' }
    ] })
  })
  await page.goto(`/executions/${ID}?tab=logs`)
  const panel = page.getByRole('tabpanel', { name: locale === 'en' ? 'Logs' : '执行日志', exact: true })
  await expect(panel).toContainText(locale === 'en' ? 'Workflow started' : '工作流开始执行')
  await expect(panel).toContainText(locale === 'en' ? 'Workflow failed' : '工作流执行失败')
  await expect(panel).toContainText('node-a'); await expect(panel).toContainText('0%')
  expect(await panel.locator('.el-timeline-item').count()).toBe(3)
  const refresh = page.getByRole('button', { name: locale === 'en' ? 'Refresh' : '刷新', exact: true })
  for (const state of ['empty', 'failed', 'malformed']) {
    mode = state; await refresh.click()
    await expect(panel).toContainText(state === 'empty'
      ? locale === 'en' ? 'No logs were recorded for this execution' : '本次执行未记录日志'
      : locale === 'en' ? 'Could not read execution logs' : '执行日志读取失败')
    await expect(panel.locator('.el-timeline-item')).toHaveCount(0)
    await expect(panel).not.toContainText('private-placeholder')
  }
  mode = 'held'; await refresh.click()
  await expect(panel).toContainText(locale === 'en' ? 'Loading execution logs' : '正在读取执行日志')
  // Switch execution while the old read is in flight; only the new read may render.
  mode = 'empty'
  await page.evaluate(async () => { const { default: router } = await import('/src/router/index.js'); await router.push('/executions/another?tab=logs') })
  await expect(panel).toContainText(locale === 'en' ? 'No logs were recorded' : '本次执行未记录日志')
  const late = page.waitForResponse(response => response.url().includes(`${ID}/logs`))
  release(); await late
  await expect(panel.locator('.el-timeline-item')).toHaveCount(0)
  mode = 'recorded'; await refresh.click()
  await expect(panel.locator('.el-timeline-item')).toHaveCount(3)
  await page.evaluate(async () => {
    const { useAuthStore } = await import('/src/store/auth.js')
    const auth = useAuthStore()
    const context = JSON.parse(JSON.stringify(auth.authContext))
    for (const role of context.authorization.role_assignments) {
      role.permissions = role.permissions.filter(permission => permission !== 'develop.data_read.execute')
    }
    auth.authContext = context
  })
  await expect(panel.locator('.el-timeline-item')).toHaveCount(0)
  await expect(panel).toContainText(locale === 'en' ? 'Execution logs have not been read' : '尚未读取执行日志')
  await expect(panel).not.toContainText(locale === 'en' ? 'No logs were recorded' : '本次执行未记录日志')
  expect(errors).toEqual([])
})

test('failed production run shows its pinned release without offering draft retry', async ({ page }) => {
  await fixture(page, 'zh-cn', () => { throw new Error('failed run must not load data') }, (route, id) =>
    json(route, { ...history(id), status: 'failed', metadata: {}, execution_config: {
      inputs: {
        task_origin: { environment: 'production', release_number: 3, revision_number: 1, plan_hash: 'a'.repeat(64), content_hash: 'b'.repeat(64) },
        production_resources: [{ engine_id: 38 }, { locator: 'addp://38/public/historical' }]
      }
    } }))
  await page.goto('/executions/' + ID)
  await expect(page.locator('.execution-result-identity')).toContainText('生产发布 #3 · V1')
  const origin = page.locator('.production-origin')
  await origin.locator('summary').click()
  await expect(origin).toContainText('a'.repeat(64))
  await expect(origin).toContainText('b'.repeat(64))
  await expect(origin.locator('li').first()).toContainText('#38')
  await expect(origin.locator('li').last()).toContainText('addp://38/public/historical')
  await expect(page.getByRole('button', { name: '重新执行' })).toHaveCount(0)
})

for (const scenario of ['live', 'offline', 'replaced', 'unavailable', 'child', 'read-only', 'conflict', 'unknown', 'draft']) {
  test(`original production release · ${scenario}`, async ({ page }) => {
    const writes = []
    const release = { number: 3, revision_number: 1, action: 'publish' }
    const task = '/api/v1/develop/task-definitions/42'
    await fixture(page, 'en', () => { throw new Error('unexpected data read') }, (route, id) =>
      json(route, { ...history(id), status: 'failed', metadata: {}, source_task_id: '42',
        parent_execution_id: scenario === 'child' ? 'parent' : undefined,
        execution_config: { inputs: { task_origin: { environment: 'production', release_number: 3, revision_number: 1 } } }
      }))
    if (scenario === 'read-only') {
      const context = structuredClone(developAuthContext)
      context.authorization.role_assignments[0].permissions = ['develop.task.read', 'develop.data_read.execute']
      await page.route('**/system/auth/context', route => json(route, context))
    }
    page.on('request', req => {
      const path = new URL(req.url()).pathname
      if (path.startsWith('/api/v1/develop/') && req.method() === 'POST') writes.push(path)
    })
    let reads = 0
    await page.route('**' + task + '/releases', route => {
      reads++
      if (scenario === 'unavailable') return json(route, {}, 503)
      if (scenario === 'offline') return json(route, { data: [{ ...release, number: 4, action: 'offline' }] })
      return json(route, { data: [{ ...release, number: scenario === 'replaced' ? 4 : 3 }] })
    })
    await page.route('**' + task + '/releases/3/executions', route => {
      expect(route.request().postDataJSON()).toEqual({})
      if (scenario === 'conflict') return json(route, { error_code: 'release_conflict' }, 409)
      if (scenario === 'unknown') return json(route, {}, 502)
      return json(route, { execution_id: 'new-run' }, 202)
    })
    await page.goto('/executions/' + ID)
    await expect(page.locator('.production-origin summary')).toContainText('#3 / V1')
    const check = page.getByRole('button', { name: /Run original release/ })
    const confirm = page.getByRole('button', { name: 'Confirm new run' })
    await expect(page.getByRole('button', { name: 'Open development draft' })).toHaveCount(scenario === 'read-only' ? 0 : 1)
    expect(reads).toBe(0)
    if (scenario === 'draft') {
      await page.getByRole('button', { name: 'Open development draft' }).click()
      await expect(page).toHaveURL(/\/workflow\?action=edit&id=42/)
      expect(reads).toBe(0)
    } else if (scenario === 'child' || scenario === 'read-only') {
      await expect(check).toHaveCount(0)
    } else {
      await check.click()
      if (['offline', 'replaced', 'unavailable'].includes(scenario)) {
        await expect(page.locator('.run-actions [role=alert]')).toContainText(scenario === 'unavailable' ? 'Could not verify' : 'offline or has been replaced')
        await expect(confirm).toHaveCount(0)
      } else {
        await expect(page.locator('.run-actions')).toContainText('Check for previous writes')
        await page.getByRole('button', { name: 'Cancel', exact: true }).click()
        expect(writes).toEqual([])
        await check.click()
        await confirm.click()
        const expected = { live: 'new-run', conflict: 'Submission rejected', unknown: 'Submission could not be confirmed' }
        await expect(page.locator('.run-actions')).toContainText(expected[scenario])
        await expect(check).toHaveCount(0)
        await expect(confirm).toHaveCount(0)
        expect(writes).toEqual([task + '/releases/3/executions'])
        return
      }
    }
    expect(writes).toEqual([])
  })
}

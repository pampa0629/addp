import { expect, test } from '@playwright/test'
import { fixture, deliveryView, resourceIncident } from './platform-alerts.fixture'
import { identity, setIdentity, localTimeInput } from './monitoring-targets.fixture'

test('alert acknowledgement uses current version and failed refresh becomes unknown', async ({ page }) => {
  const state = await fixture(page)
  await page.getByRole('button', { name: '确认', exact: true }).click()
  await expect(page.getByTestId('pipeline-incidents')).toContainText('已确认')
  expect(state.requests.find(r => r.path.endsWith('/acknowledge')).body).toEqual({ version: 3 })
  state.fail()
  await page.locator('.platform-alerts').getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByTestId('pipeline-incidents')).not.toContainText('已确认')
  await expect(page.getByText('观测不可用', { exact: true })).toBeVisible()
})

test('webhook signing credential precedes enabling and stays out of target payload', async ({ page }) => {
  const state = await fixture(page)
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  await page.getByRole('button', { name: '新增通知目标', exact: true }).click()
  const dialog = page.getByRole('dialog').filter({ has: page.getByRole('textbox') })
  await dialog.locator('label.el-checkbox').filter({ hasText: '日志链路' }).click()
  await dialog.getByRole('textbox').nth(0).fill('Local receiver')
  await dialog.getByRole('textbox').nth(1).fill('https://notify.example.test/hook')
  await dialog.locator('input[type=password]').fill('fixture-signing-secret')
  await dialog.locator('.el-switch').click()
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).toBeHidden()
  const writes = state.requests.filter(r => r.method !== 'GET')
  expect(writes.map(r => r.method)).toEqual(['POST', 'PUT', 'PUT'])
  expect(writes[0].body.enabled).toBe(false)
  expect(writes[0].body.secret).toBeUndefined()
  expect(writes[1].body).toEqual({ version: 1, secret: 'fixture-signing-secret' })
  expect(writes[2].body.version).toBe(2)
  expect(writes[2].body.enabled).toBe(true)
  expect(writes[2].body.secret).toBeUndefined()
})

test('delivery diagnostics identify targets and retry times without exposing unknown error text', async ({ page }) => {
  const nextAttempt = new Date(Date.now() + 60_000).toISOString()
  const deliveredAt = new Date(Date.now() - 60_000).toISOString()
  await fixture(page, {
    destinations: [{ id: 7, name: '平台值班接收端', channel: 'webhook', url: 'https://notify.example.test/hook', enabled: true }],
    deliveries: [
      { ...deliveryView, id: 'delivery-retry', event_id: 'event-opened', destination_id: 7, channel: 'webhook', status: 'pending', attempt_count: 2, last_error: 'notification_send_failed', next_attempt_at: nextAttempt },
      { ...deliveryView, destination_name: '', destination_version: 0, id: 'delivery-dead', event_id: 'event-expired', destination_id: 9, channel: 'webhook', status: 'dead', attempt_count: 8, last_error: 'notification_attempt_limit' },
      { ...deliveryView, id: 'delivery-unknown', event_id: 'event-other', destination_id: 7, channel: 'webhook', status: 'dead', attempt_count: 8, last_error: 'https://receiver.invalid/?secret=must-not-be-shown' },
      { ...deliveryView, id: 'delivery-success', event_id: 'event-resolved', destination_id: 7, channel: 'webhook', status: 'delivered', attempt_count: 1, last_error: '', delivered_at: deliveredAt }
    ]
  })
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  const table = page.getByTestId('pipeline-deliveries')
  const rows = table.locator('tbody > tr.el-table__row')
  await expect(rows).toHaveCount(4)
  await expect(rows.nth(0)).toContainText('平台值班接收端')
  await expect(rows.nth(0)).toContainText('发送失败，请检查接收端和渠道配置')
  await expect(rows.nth(1)).toContainText('目标 ID 9（当前不可用）')
  await expect(rows.nth(1)).toContainText('尝试次数已达上限')
  await expect(rows.nth(2)).toContainText('投递失败，原因未识别')
  await expect(table).not.toContainText('must-not-be-shown')
  await rows.nth(0).locator('.el-table__expand-icon').click()
  const diagnostics = table.getByTestId('delivery-diagnostics')
  await expect(diagnostics).toContainText('event-opened')
  await expect(diagnostics).toContainText('下次尝试时间')
  const retryText = await page.evaluate(time => new Date(time).toLocaleString(), nextAttempt)
  await expect(diagnostics).toContainText(retryText)
  await rows.nth(0).locator('.el-table__expand-icon').click()
  await rows.nth(3).locator('.el-table__expand-icon').click()
  await expect(diagnostics).toContainText('event-resolved')
  const deliveredText = await page.evaluate(time => new Date(time).toLocaleString(), deliveredAt)
  await expect(diagnostics).toContainText(deliveredText)
})


test('manual retry confirms historical identity and enqueues only once with current versions', async ({ page }) => {
  const state = await fixture(page, { deliveries: [{ ...deliveryView }], deliveryTotal: 45 })
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  const table = page.getByTestId('pipeline-deliveries')
  await expect(table).toContainText('本轮尝试次数')
  await expect(table).toContainText('人工重投次数')
  await page.locator('[data-testid=platform-notifications] .el-pagination .btn-next').click()
  await expect.poll(() => state.requests.filter(r => r.path.endsWith('/alert-notification-deliveries')).at(-1)?.query.page).toBe('2')
  await table.getByRole('button', { name: '重新投递', exact: true }).click()
  const confirm = page.getByRole('dialog', { name: '重新投递', exact: true })
  await expect(confirm).toContainText('历史事件，告警已恢复')
  await expect(confirm).toContainText('平台值班接收端')
  const eventTime = await page.evaluate(time => new Date(time).toLocaleString(), deliveryView.occurred_at)
  await expect(confirm).toContainText(eventTime)
  await confirm.getByRole('button', { name: '确定', exact: true }).click()
  await expect(page.getByText('已重新入队，送达结果请查看投递记录', { exact: true })).toBeVisible()
  await expect(table).toContainText('待投递')
  await expect(table.getByRole('button', { name: '重新投递', exact: true })).toHaveCount(0)
  const writes = state.requests.filter(r => r.path.endsWith('/retry'))
  expect(writes).toHaveLength(1)
  expect(writes[0].path).toContain(deliveryView.id)
  expect(writes[0].body).toEqual({ expected_manual_retry_count: 0, destination_version: 3 })
  expect(state.requests.filter(r => r.path.endsWith('/alert-notification-deliveries')).at(-1).query.page).toBe('2')
})

test('manual retry conflict preserves failed row and exposes safe actionable feedback', async ({ page }) => {
  const state = await fixture(page, { deliveries: [{ ...deliveryView }], retryConflict: true })
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  const table = page.getByTestId('pipeline-deliveries')
  await table.getByRole('button', { name: '重新投递', exact: true }).click()
  await page.getByRole('dialog', { name: '重新投递', exact: true }).getByRole('button', { name: '确定', exact: true }).click()
  await expect(page.getByText('投递状态或通知目标已变化，请刷新后重新确认', { exact: true })).toBeVisible()
  await expect(table).toContainText('最终失败')
  await expect(table.getByRole('button', { name: '重新投递', exact: true })).toBeEnabled()
  await expect(page.getByText('已重新入队，送达结果请查看投递记录', { exact: true })).toHaveCount(0)
  expect(state.requests.filter(r => r.path.endsWith('/retry'))).toHaveLength(1)
})

test('read only notification permission hides mutation actions', async ({ page }) => {
  await fixture(page, { deliveries: [{ ...deliveryView }], management: false })
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  await expect(page.getByTestId('pipeline-deliveries')).toContainText('最终失败')
  await expect(page.getByRole('button', { name: '重新投递', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '新增通知目标', exact: true })).toHaveCount(0)
})

test('completed historical delivery shows the immutable protocol event type without offering a subscription', async ({ page }) => {
  await fixture(page, { deliveries: [{ ...deliveryView, status: 'delivered', event_type: 'escalated' }] })
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  const table = page.getByTestId('pipeline-deliveries')
  await table.locator('.el-table__expand-icon').click()
  await expect(table.getByTestId('delivery-diagnostics')).toContainText('escalated')
  await expect(table).not.toContainText('eventsLabel.')
  await expect(table.getByRole('button', { name: '重新投递', exact: true })).toHaveCount(0)
})

test('missing target and active suppression disable retry; pending delivery has no retry action', async ({ page }) => {
  await fixture(page, { deliveries: [
    { ...deliveryView, destination_name: '', destination_version: 0 },
    { ...deliveryView, id: '172b64ab-6256-4d83-b261-5a70dc84c279', suppressed_until: new Date(Date.now() + 60_000).toISOString(), incident_status: 'suppressed' },
    { ...deliveryView, id: '688834d8-5a62-46d7-9b6e-1669868b9b29', status: 'pending' }
  ] })
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  const buttons = page.getByTestId('pipeline-deliveries').getByRole('button', { name: '重新投递', exact: true })
  await expect(buttons).toHaveCount(2)
  await expect(buttons.nth(0)).toBeDisabled()
  await expect(buttons.nth(1)).toBeDisabled()
})


test('WeCom URL is written only as a credential before enabling and stays blank on edit', async ({ page }) => {
  const baseURL = 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send'
  const robotURL = `${baseURL}?key=12345678-1234-1234-1234-123456789abc`
  const state = await fixture(page, { destinations: [{ id: 1, version: 3, name: '企微值班群', channel: 'wecom', url: baseURL, recipients: [], event_types: ['opened', 'resolved'], enabled: true, secret_configured: true }] })
  await page.getByRole('button', { name: '通知管理', exact: true }).click()
  await page.getByRole('button', { name: '新增通知目标', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '通知目标配置', exact: true })
  await expect(dialog.getByRole('checkbox', { name: '打开', exact: true })).toBeChecked()
  await expect(dialog.getByRole('checkbox', { name: '恢复', exact: true })).toBeChecked()
  await expect(dialog.getByRole('checkbox', { name: '升级', exact: true })).toHaveCount(0)
  await dialog.locator('label.el-checkbox').filter({ hasText: '日志链路' }).click()
  await dialog.getByRole('textbox').first().fill('企微值班群')
  await dialog.locator('.el-select__wrapper').click()
  await page.getByRole('option', { name: '企业微信', exact: true }).click()
  await expect(dialog.getByText('签名密钥（留空保持当前值）', { exact: true })).toHaveCount(0)
  await expect(dialog.getByText('收件地址（逗号分隔）', { exact: true })).toHaveCount(0)
  await dialog.locator('input[type=password]').fill(robotURL)
  await dialog.locator('.el-switch').click()
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).toBeHidden()
  const writes = state.requests.filter(r => r.method !== 'GET')
  expect(writes.map(r => r.method)).toEqual(['POST', 'PUT', 'PUT'])
  expect(writes[0].body).toMatchObject({ channel: 'wecom', url: '', recipients: [], event_types: ['opened', 'resolved'], enabled: false })
  expect(writes[1].body).toEqual({ version: 1, secret: robotURL })
  expect(writes[2].body).toMatchObject({ channel: 'wecom', url: '', event_types: ['opened', 'resolved'], enabled: true, version: 2 })
  for (const request of [writes[0], writes[2]]) expect(JSON.stringify(request.body)).not.toContain('12345678-1234')
  await page.getByTestId('platform-notifications').getByRole('button', { name: '编辑', exact: true }).click()
  await expect(dialog.locator('input[type=password]')).toHaveValue('')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog).toBeHidden()
  expect(state.requests.filter(r => r.path.endsWith('/credential'))).toHaveLength(1)
  await expect(page.getByTestId('platform-notifications')).not.toContainText('12345678-1234')
})


test('notification-only reader requests no incidents and cannot mutate', async ({ page }) => {
 const state = await fixture(page, { keys: ['monitor.platform_alert_notification.read'] })
 await expect(page).toHaveURL(/\/platform-alerts\?tab=notifications$/)
 expect(state.requests.some(row => row.path.endsWith('/alerts'))).toBe(false)
 await expect(page.getByRole('button', { name: '告警事件', exact: true })).toHaveCount(0)
 await expect(page.getByRole('button', { name: '新增通知目标', exact: true })).toHaveCount(0)
})
test('new notification target requires an explicit category before the first write', async ({ page }) => {
 const state = await fixture(page)
 await page.getByRole('button', { name: '通知管理', exact: true }).click()
 await page.getByRole('button', { name: '新增通知目标', exact: true }).click()
 const dialog = page.getByRole('dialog', { name: '通知目标配置', exact: true })
 await expect(dialog.getByRole('checkbox', { name: '日志链路', exact: true })).not.toBeChecked()
 await expect(dialog.getByRole('checkbox', { name: '主机资源', exact: true })).not.toBeChecked()
 await dialog.getByRole('button', { name: '保存', exact: true }).click()
 await expect(dialog).toContainText('请选择至少一种告警类别')
 expect(state.requests.filter(row => row.method !== 'GET')).toHaveLength(0)
})
test('revocation clears a pending event response and all event details', async ({ page }) => {
 const state = await fixture(page)
 await expect(page.getByTestId('pipeline-incidents')).toContainText('host-a')
 state.hold()
 await page.locator('.platform-alerts').getByRole('button', { name: '刷新', exact: true }).click()
 await expect.poll(() => state.requests.filter(row => row.path.endsWith('/alerts')).length).toBe(2)
 await setIdentity(page, identity([]))
 await expect(page.getByText('host-a', { exact: true })).toHaveCount(0)
 state.release()
 await expect(page.getByText('host-a', { exact: true })).toHaveCount(0)
 await expect(page.getByTestId('platform-notifications')).toHaveCount(0)
})
for (const [locale, title, category, signal] of [['zh-cn', '平台告警', '主机资源', '内存使用率'], ['en', 'Platform alerts', 'Host resources', 'Memory usage']]) {
 test(`resource incident identity and signal are clear without host lookups (${locale})`, async ({ page }) => {
  const hostReads = []; page.on('request', request => { if (new URL(request.url()).pathname.includes('/host_nodes')) hostReads.push(new URL(request.url()).pathname) })
  const state = await fixture(page, { locale, entries: [{ id: 1, version: 1, category: 'resource', subject_kind: 'host_node', subject_id: 'aeeab3de-4f60-432a-a019-86284ab1ecf5', signal: 'node.memory.used_percent', severity: 'warning', status: 'resolved' }] })
  await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible()
  const table = page.getByTestId('pipeline-incidents')
  await expect(table).toContainText(category)
  await expect(table).toContainText(signal)
  for (const label of locale === 'en' ? ['Acknowledge', 'Suppress'] : ['确认', '抑制']) for (const button of await table.getByRole('button', { name: label, exact: true }).all()) await expect(button).toBeDisabled()
  expect(hostReads).toHaveLength(0)
 })
}

const ruleRead = 'monitor.platform_resource_rule.read'
const ruleKeys = [ruleRead, 'platform.host_node.read', ...['create','update','delete'].map(action => `monitor.platform_resource_rule.${action}`)]
test('resource rules save disabled, explicitly enable with CAS, and retain independent paging', async ({ page }) => {
 const state = await fixture(page, { keys: ruleKeys, ruleTotal: 45 })
 await page.getByRole('button', { name: '新建资源规则', exact: true }).click()
 const dialog = page.getByRole('dialog', { name: '新建资源规则', exact: true })
 await dialog.getByTestId('rule-name').fill('CPU 压力')
 const nameBounds = await dialog.getByTestId('rule-name').boundingBox()
 await expect.poll(async () => (await dialog.getByTestId('target-node').boundingBox())?.width || 0).toBeGreaterThan(nameBounds.width * 0.9)
 await dialog.getByTestId('target-node').click()
 await page.getByRole('option', { name: '测试主机', exact: true }).click()
 await expect(dialog.getByRole('switch')).toBeDisabled()
 await expect(dialog).toContainText('新规则先停用保存')
 await dialog.getByRole('button', { name: '保存', exact: true }).click()
 await expect(dialog).toBeHidden()
 const table = page.getByTestId('resource-rules')
 await expect(table).toContainText('CPU 压力')
 await table.getByRole('button', { name: '编辑', exact: true }).click()
 const edit = page.getByRole('dialog', { name: '编辑资源规则', exact: true })
 await edit.locator('.el-switch').click()
 await edit.getByRole('button', { name: '保存', exact: true }).click()
 await expect(edit).toBeHidden()
 const writes = state.requests.filter(r => r.method !== 'GET')
 expect(writes.map(r => r.method)).toEqual(['POST','PUT'])
 expect(writes[0].body).toMatchObject({ enabled: false, trigger_percent: 90, recovery_percent: 80, trigger_seconds: 300, recovery_seconds: 120 })
 expect(writes[0].body.node_id).toMatch(/^[0-9a-f-]{36}$/)
 expect(writes[0].body.endpoint).toBeUndefined()
 expect(writes[1].body).toMatchObject({ version: 1, enabled: true })
 await table.locator('.el-pagination .btn-next').click()
 await expect(page).toHaveURL(/rule_page=2/u)
 await page.reload()
 await expect.poll(() => state.requests.filter(r => r.path.endsWith('/resource-alert-rules') && r.method === 'GET').at(-1)?.query.page).toBe('2')
 expect(state.requests.some(r => r.path.endsWith('/alerts') || r.path.includes('alert-notification-'))).toBe(false)
})
test('rule read permission alone neither loads hosts nor exposes writes or other alert tabs', async ({ page }) => {
 const state = await fixture(page, { keys: [ruleRead] })
 await expect(page.getByRole('button', { name: '告警事件', exact: true })).toHaveCount(0)
 await expect(page.getByRole('button', { name: '通知管理', exact: true })).toHaveCount(0)
 await expect(page.getByRole('button', { name: '新建资源规则', exact: true })).toHaveCount(0)
 expect(state.requests.every(r => r.path.endsWith('/resource-alert-rules') && r.method === 'GET')).toBe(true)
})
test('resource rule conflict retains inputs and does not retry enabling', async ({ page }) => {
 const state = await fixture(page, { keys: ruleKeys, ruleConflict: true })
 await page.getByRole('button', { name: '新建资源规则', exact: true }).click()
 const dialog = page.getByRole('dialog', { name: '新建资源规则', exact: true })
 await dialog.getByTestId('rule-name').fill('保留草稿')
 await dialog.getByTestId('target-node').click()
 await page.getByRole('option', { name: '测试主机', exact: true }).click()
 await dialog.getByRole('button', { name: '保存', exact: true }).click()
 await expect(dialog).toContainText('当前输入已保留')
 await expect(dialog.getByTestId('rule-name')).toHaveValue('保留草稿')
 expect(state.requests.filter(r => r.method !== 'GET')).toHaveLength(1)
})
test('revoking resource rule permissions discards held data', async ({ page }) => {
 const state = await fixture(page, { keys: ruleKeys })
 state.hold()
 await page.locator('.platform-alerts').getByRole('button', { name: '刷新', exact: true }).click()
 await setIdentity(page, identity(['monitor.platform_alert_notification.read']))
 state.release()
 await expect(page.getByTestId('platform-notifications')).toBeVisible()
 await expect(page.getByTestId('resource-rules')).toHaveCount(0)
 await expect(page.getByRole('dialog', { name: '新建资源规则', exact: true })).toBeHidden()
})

test('revoking resource rule permissions closes an open draft', async ({ page }) => {
 await fixture(page, { keys: ruleKeys })
 await page.getByRole('button', { name: '新建资源规则', exact: true }).click()
 await expect(page.getByRole('dialog', { name: '新建资源规则', exact: true })).toBeVisible()
 await setIdentity(page, identity(['monitor.platform_alert_notification.read']))
 await expect(page.getByTestId('platform-notifications')).toBeVisible()
 await expect(page.getByRole('dialog', { name: '新建资源规则', exact: true })).toBeHidden()
})

test('resource rule form rejects missing recovery values before writing', async ({ page }) => {
 const state = await fixture(page, { keys: ruleKeys })
 await page.getByRole('button', { name: '新建资源规则', exact: true }).click()
 const dialog = page.getByRole('dialog', { name: '新建资源规则', exact: true })
 await dialog.getByTestId('rule-name').fill('恢复参数核对')
 await dialog.getByTestId('target-node').click()
 await page.getByRole('option', { name: '测试主机', exact: true }).click()
 await dialog.getByRole('spinbutton').nth(2).fill('')
 await dialog.getByRole('button', { name: '保存', exact: true }).click()
 await expect(dialog).toContainText('请填写名称，并设置')
 expect(state.requests.filter(r => r.method !== 'GET')).toHaveLength(0)
 await dialog.getByRole('spinbutton').nth(2).fill('0')
 await dialog.getByRole('button', { name: '保存', exact: true }).click()
 await expect(dialog).toContainText('请填写名称，并设置')
 expect(state.requests.filter(r => r.method !== 'GET')).toHaveLength(0)
 await dialog.getByRole('spinbutton').nth(2).fill('25')
 await dialog.getByRole('button', { name: '保存', exact: true }).click()
 await expect(dialog).toBeHidden()
 expect(state.requests.filter(r => r.method !== 'GET').at(-1).body.recovery_percent).toBe(25)
})


for (const locale of ['zh-cn', 'en']) {
 test(`all alert filters show their selected labels after switching and reload ${locale}`, async ({ page }) => {
  const state = await fixture(page, { locale, path: '/platform-alerts?status=all' })
  const fields = locale === 'en' ? [
    ['Category', 'All categories', 'Log pipeline', 'category', 'log_pipeline'],
    ['Status', 'All statuses', 'Active', 'status', 'active'],
    ['Severity', 'All severities', 'Critical', 'severity', 'critical']
  ] : [
    ['告警类别', '全部类别', '日志链路', 'category', 'log_pipeline'],
    ['状态', '全部状态', '未恢复', 'status', 'active'],
    ['严重级别', '全部级别', '严重', 'severity', 'critical']
  ]
  for (const [label, all] of fields) {
    await expect(page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: label, exact: true }) })).toContainText(all)
  }
  for (const [label, all, selected, key, value] of fields) {
    const select = page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: label, exact: true }) })
    await select.click()
    await page.getByRole('option', { name: selected, exact: true }).click()
    await expect(select).toContainText(selected)
    await expect.poll(() => state.requests.filter(r => r.path.endsWith('/alerts')).at(-1)?.query[key]).toBe(value)
    await select.click()
    await page.getByRole('option', { name: all, exact: true }).click()
    await expect(select).toContainText(all)
    await expect.poll(() => state.requests.filter(r => r.path.endsWith('/alerts')).at(-1)?.query[key]).toBeUndefined()
  }
  await page.locator('.platform-alerts').getByRole('button', { name: locale === 'en' ? 'Refresh' : '刷新', exact: true }).click()
  for (const [label, all] of fields) {
    await expect(page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: label, exact: true }) })).toContainText(all)
  }
  await page.reload()
  for (const [label, all] of fields) {
    await expect(page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: label, exact: true }) })).toContainText(all)
  }
  expect(new URL(page.url()).searchParams.get('status')).toBe('all')
  expect(state.requests.filter(r => r.method !== 'GET')).toHaveLength(0)
 })
 test(`severity filters reset pages and survive refresh and browser return ${locale}`, async ({ page }) => {
  const entries = Array.from({ length: 27 }, (_, i) => ({ id: i + 1, version: 1, category: 'log_pipeline', subject_kind: 'log_observer', subject_id: `severity-host-${i}`, signal: 'collector_dropped', severity: i < 25 ? 'critical' : 'warning', status: 'open', opened_at: '2026-10-24T00:00:00Z' }))
  const state = await fixture(page, { locale, entries, path: '/platform-alerts?severity=critical&page=2' })
  const table = page.getByTestId('pipeline-incidents')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  const label = locale === 'en' ? 'Severity' : '严重级别'
  const warning = locale === 'en' ? 'Warning' : '警告'
  await page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: label, exact: true }) }).click()
  await page.getByRole('option', { name: warning, exact: true }).click()
  await expect(page).toHaveURL(/severity=warning/)
  expect(new URL(page.url()).searchParams.has('page')).toBe(false)
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(2)
  expect(state.requests.filter(r => r.path.endsWith('/alerts')).at(-1).query).toMatchObject({ severity: 'warning', page: '1', status: 'active' })
  await page.locator('.platform-alerts').getByRole('button', { name: locale === 'en' ? 'Refresh' : '刷新', exact: true }).click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(2)
  await page.goto('/platform-alerts?severity=critical&page=2')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  await page.goBack()
  await expect(page).toHaveURL(/severity=warning/)
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(2)
  await page.reload()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(2)
  await page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: label, exact: true }) }).click()
  await page.getByRole('option', { name: locale === 'en' ? 'All severities' : '全部级别', exact: true }).click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  expect(new URL(page.url()).searchParams.has('severity')).toBe(false)
 })
}

test('invalid severity is rejected without broadening and failed refresh clears filtered rows', async ({ page }) => {
 const state = await fixture(page, { path: '/platform-alerts?severity=invalid' })
 await expect(page.getByText('Invalid severity', { exact: true })).toBeVisible()
 await expect(page.getByTestId('pipeline-incidents').locator('tbody > tr.el-table__row')).toHaveCount(0)
 expect(state.requests.filter(r => r.path.endsWith('/alerts')).at(-1).query.severity).toBe('invalid')
 await page.goto('/platform-alerts?severity=critical')
 await expect(page.getByTestId('pipeline-incidents').locator('tbody > tr.el-table__row')).toHaveCount(1)
 state.fail()
 await page.locator('.platform-alerts').getByRole('button', { name: '刷新', exact: true }).click()
 await expect(page.getByTestId('pipeline-incidents').locator('tbody > tr.el-table__row')).toHaveCount(0)
 await expect(page.getByText('观测不可用', { exact: true })).toBeVisible()
 expect(state.requests.filter(r => r.path.endsWith('/alerts')).at(-1).query.severity).toBe('critical')
})



for (const locale of ['zh-cn','en']) {
 test(`opening time range applies confirmed bounds, resets pagination and restores through navigation ${locale}`, async ({page}) => {
  if (locale === 'en') await page.setViewportSize({width:680,height:900})
  const start = '2026-10-01T00:00:10.000Z', end = '2026-10-01T00:00:20.000Z'
  const entries = Array.from({length:26},(_,i)=>({id:i+1,version:1,category:'log_pipeline',subject_kind:'log_observer',subject_id:`time-host-${i}`,signal:'collector_dropped',severity:i<25?'critical':'warning',status:'open',opened_at:new Date(Date.parse('2026-10-01T00:00:00Z')+i*1000).toISOString()}))
  const state = await fixture(page,{locale,entries,path:'/platform-alerts?severity=critical&page=2'})
  const table = page.getByTestId('pipeline-incidents'), form = page.getByTestId('alert-time-filter')
  const from = form.getByPlaceholder(locale==='en'?'Start time':'起始时间'), to = form.getByPlaceholder(locale==='en'?'End time':'结束时间')
  await expect(form.getByRole('button',{name:locale==='en'?'Search':'搜索',exact:true})).toHaveCount(0)
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  const previousReads = state.requests.filter(r=>r.path.endsWith('/alerts')).length
  const localStart = await localTimeInput(page,start), localEnd = await localTimeInput(page,end)
  await from.fill(localStart); await from.press('Tab')
  await to.fill(localEnd); await to.press('Tab'); await page.keyboard.press('Escape')
  await expect(from).toHaveValue(localStart); await expect(to).toHaveValue(localEnd)
  for (const input of [from,to]) {const b=await input.boundingBox();expect(b.x+b.width).toBeLessThanOrEqual(page.viewportSize().width)}
  await expect.poll(()=>state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1)?.query.time_to).toBe(end)
  expect(state.requests.filter(r=>r.path.endsWith('/alerts')).length).toBeGreaterThan(previousReads)
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(10)
  const rows = await table.locator('tbody > tr.el-table__row').allTextContents()
  expect(rows.some(row=>row.includes('time-host-10'))).toBe(true)
  expect(rows.some(row=>row.includes('time-host-20'))).toBe(false)
  expect(new URL(page.url()).searchParams.has('page')).toBe(false)
  expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query).toMatchObject({severity:'critical',time_from:start,time_to:end,page:'1'})
  await page.locator('.platform-alerts').getByRole('button',{name:locale==='en'?'Refresh':'刷新',exact:true}).click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(10)
  await page.reload(); await expect(from).toHaveValue(localStart); await expect(to).toHaveValue(localEnd)
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(10)
  await page.goto('/platform-alerts?severity=critical'); await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  await page.goBack(); await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(10)
  await expect(from).toHaveValue(localStart)
  await form.getByRole('button',{name:locale==='en'?'Clear time':'清除时间',exact:true}).click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  const params = new URL(page.url()).searchParams
  expect(params.has('time_from')).toBe(false);expect(params.has('time_to')).toBe(false);expect(params.get('severity')).toBe('critical')
  const lowerOnly='2026-10-01T00:00:01.000Z'
  await from.fill(await localTimeInput(page,lowerOnly));await from.press('Tab');await page.keyboard.press('Escape')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  await page.locator('.platform-alerts .el-pagination .btn-next').click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(4)
  expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query).toMatchObject({page:'2',time_from:lowerOnly,severity:'critical'})
  expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query.time_to).toBeUndefined()
 })
}

test('opening time rejects invalid routes and reverse drafts without widening queries',async({page})=>{
 const state = await fixture(page,{path:'/platform-alerts?time_from=not-a-time'})
 const table=page.getByTestId('pipeline-incidents'),form=page.getByTestId('alert-time-filter')
 await expect(page.getByText('Invalid opening time range',{exact:true})).toBeVisible()
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
 expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query.time_from).toBe('invalid')
 await page.goto('/platform-alerts?severity=critical')
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(1)
 await form.getByPlaceholder('起始时间').fill(await localTimeInput(page,'2026-10-02T00:00:00Z'));await form.getByPlaceholder('起始时间').press('Tab')
 await expect.poll(()=>state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1)?.query.time_from).toBe('2026-10-02T00:00:00.000Z')
 const count=state.requests.filter(r=>r.path.endsWith('/alerts')).length
 await form.getByPlaceholder('结束时间').fill(await localTimeInput(page,'2026-10-01T00:00:00Z'));await form.getByPlaceholder('结束时间').press('Tab');await page.keyboard.press('Escape')
 await expect(form.getByRole('button',{name:'搜索',exact:true})).toHaveCount(0)
 await expect(form.getByRole('status')).toContainText('起始时间须早于结束时间')
 expect(state.requests.filter(r=>r.path.endsWith('/alerts'))).toHaveLength(count)
})

test('opening time changes cancel old results and filtered failures clear rows',async({page})=>{
 const entries=[{id:1,version:1,category:'log_pipeline',subject_kind:'log_observer',subject_id:'older-opening',signal:'collector_dropped',severity:'critical',status:'open',opened_at:'2026-10-01T00:00:00Z'}]
 const state=await fixture(page,{entries,path:'/platform-alerts?time_to=2026-10-02T00:00:00Z'})
 const table=page.getByTestId('pipeline-incidents')
 await expect(table).toContainText('older-opening')
 state.hold()
 await page.locator('.platform-alerts').getByRole('button',{name:'刷新',exact:true}).click()
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
 await page.goto('/platform-alerts?time_from=2026-10-02T00:00:00Z',{waitUntil:'domcontentloaded'})
 state.release()
 await expect.poll(()=>state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1)?.query.time_from).toBe('2026-10-02T00:00:00.000Z')
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
 await page.goto('/platform-alerts?time_from=2026-10-01T00:00:00Z')
 await expect(table).toContainText('older-opening')
 state.fail();await page.locator('.platform-alerts').getByRole('button',{name:'刷新',exact:true}).click()
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
 await expect(page.getByText('观测不可用',{exact:true})).toBeVisible()
})


for (const locale of ['zh-cn','en']) {
 test(`opening alert name search is literal and survives paging reload and return ${locale}`,async({page})=>{
  if (locale==='en') await page.setViewportSize({width:680,height:900})
  const original='CPU %_\\ historical'
  const entries=Array.from({length:25},(_,i)=>({id:i+1,version:1,name:original,category:'resource',subject_kind:'host_node',subject_id:`name-host-${i}`,signal:'node.cpu.busy_percent',severity:'warning',status:'open',opened_at:'2026-10-24T00:00:00Z'}))
  entries.push({...entries[0],id:26,name:'renamed current rule',subject_id:'different'}, {...entries[0],id:27,name:'',subject_id:'missing-history'})
  const state=await fixture(page,{locale,entries,path:'/platform-alerts?severity=warning&page=2'})
  const table=page.getByTestId('pipeline-incidents'), input=page.getByRole('textbox',{name:locale==='en'?'Alert name':'告警名称',exact:true})
  await expect(table).toContainText(locale==='en'?'Name not recorded':'未记录名称')
  await input.pressSequentially('cPu %_\\', {delay:20}); await expect(input).toHaveValue('cPu %_\\'); await input.press('Enter')
  await expect.poll(()=>state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1)?.query.search).toBe('cPu %_\\')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  expect(new URL(page.url()).searchParams.has('page')).toBe(false)
  await expect(table).not.toContainText('renamed current rule')
  await expect(table).toContainText(original)
  await page.locator('.el-pagination .btn-next').click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  await page.reload(); await expect(input).toHaveValue('cPu %_\\')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  await page.getByRole('button',{name:locale==='en'?'Notifications':'通知管理',exact:true}).click()
  await page.reload(); await expect(page.getByTestId('platform-notifications')).toBeVisible()
  await page.getByRole('button',{name:locale==='en'?'Incidents':'告警事件',exact:true}).click()
  await expect(input).toHaveValue('cPu %_\\')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  await input.fill('renamed current rule'); await input.press('Enter')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(1)
  await expect(table).not.toContainText(original)
  await input.fill(''); await input.press('Enter')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  expect(new URL(page.url()).searchParams.get('severity')).toBe('warning')
  expect(new URL(page.url()).searchParams.has('search')).toBe(false)
 })
}

test('invalid name query is rejected without widening and errors clear named results',async({page})=>{
 const state=await fixture(page,{path:'/platform-alerts?search=cpu&search=rss'})
 await expect(page.getByText('Invalid alert name',{exact:true})).toBeVisible()
 expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query.search).toBe('\u0000')
 const table=page.getByTestId('pipeline-incidents')
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
 await page.goto('/platform-alerts?search='+encodeURIComponent('采集器新增'))
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(1)
 state.fail()
 await page.getByRole('button',{name:'刷新',exact:true}).click()
 await expect(page.getByText('观测不可用',{exact:true})).toBeVisible()
 await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
 expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query.search).toBe('采集器新增')
})


for (const locale of ['zh-cn','en']) {
 test(`current host name filters only host alerts and restores on reload ${locale}`,async({page})=>{
  await page.setViewportSize({width:680,height:900})
  const node=resourceIncident.subject_id, hostName='主机 Host %_\\'
  const rows=Array.from({length:25},(_,i)=>({...resourceIncident,id:100+i,status:'open',name:'Memory alert',opened_at:'2026-10-01T00:00:00Z'}))
  rows.push({...rows[0],id:200,category:'log_pipeline',subject_kind:'log_observer',name:'Observer alert'})
  const state=await fixture(page,{locale,keys:['monitor.platform_alert.read','monitor.platform_alert_notification.read','platform.host_node.read'],entries:rows,hostNames:{[node]:hostName},path:'/platform-alerts?page=2&severity=warning&search=Memory'})
  const table=page.getByTestId('pipeline-incidents'),input=page.getByRole('textbox',{name:locale==='en'?'Host name':'主机名称',exact:true})
  await expect(input).toBeVisible()
  const hint = locale==='en'?'Matches current names for host resource alerts only.':'按当前名称匹配，仅查询主机资源告警。'
  await page.locator('.alert-host-filter .field-help').hover()
  await expect(page.getByRole('tooltip',{name:hint,exact:true})).toBeVisible()
  await page.mouse.move(0,0)
  await input.pressSequentially('hOsT')
  await expect(input).toHaveValue('hOsT')
  await input.press('Enter')
  await expect.poll(()=>state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1)?.query.host_name).toBe('hOsT')
  expect(new URL(page.url()).searchParams.has('page')).toBe(false)
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  await expect(table).not.toContainText('Observer alert')
  await page.locator('.el-pagination .btn-next').click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  await page.reload();await expect(input).toHaveValue('hOsT')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(5)
  await page.getByRole('button',{name:locale==='en'?'Notifications':'通知管理',exact:true}).click()
  await page.reload();await expect(page.getByTestId('platform-notifications')).toBeVisible()
  await page.getByRole('button',{name:locale==='en'?'Incidents':'告警事件',exact:true}).click()
  await expect(input).toHaveValue('hOsT')
  await input.fill('%_\\');await input.press('Enter')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  await input.fill('unknown host');await input.press('Enter')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
  await input.fill('');await input.press('Enter')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  expect(new URL(page.url()).searchParams.has('host_name')).toBe(false)
  expect(new URL(page.url()).searchParams.get('search')).toBe('Memory')
  expect(new URL(page.url()).searchParams.get('severity')).toBe('warning')
  await input.fill('host');await input.press('Enter')
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(20)
  state.fail();await page.getByRole('button',{name:locale==='en'?'Refresh':'刷新',exact:true}).click()
  await expect(table.locator('tbody > tr.el-table__row')).toHaveCount(0)
  await expect(input).toHaveValue('host')
 })
}

test('host query without permission is retained and rejects instead of widening',async({page})=>{
 const state=await fixture(page,{path:'/platform-alerts?host_name=private-host'})
 await expect(page.getByRole('textbox',{name:'主机名称',exact:true})).toBeDisabled()
 await expect(page.getByText('Host read permission required',{exact:true})).toBeVisible()
 expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query.host_name).toBe('private-host')
 expect(new URL(page.url()).searchParams.get('host_name')).toBe('private-host')
 await expect(page.getByTestId('pipeline-incidents').locator('tbody > tr.el-table__row')).toHaveCount(0)
})

test('invalid host query stays rejected instead of being discarded',async({page})=>{
 const state=await fixture(page,{keys:['monitor.platform_alert.read','platform.host_node.read'],path:'/platform-alerts?host_name=one&host_name=two'})
 await expect(page.getByText('Invalid host name',{exact:true})).toBeVisible()
 expect(state.requests.filter(r=>r.path.endsWith('/alerts')).at(-1).query.host_name).toBe('\u0000')
})

test('credential expiry category keeps the HighGo deadline evidence accessible', async ({ page }) => {
  const state = await fixture(page, {
    path: '/platform-alerts?category=credential_expiry',
    entries: [{
      id: 51, version: 1, category: 'credential_expiry', subject_kind: 'highgo_role', subject_id: 'syssso',
      name: 'HighGo · syssso', signal: 'password_expiry', severity: 'warning', status: 'open',
      opened_at: '2026-12-09T07:21:23Z',
      credential_expiry_evidence: {
        expires_at: '2026-12-11T07:21:22Z', sampled_at: '2026-12-09T07:21:22Z', warning_seconds: 172800
      }
    }]
  })
  await expect.poll(() => state.requests.find(r => r.path.endsWith('/alerts'))?.query.category).toBe('credential_expiry')
  const row = page.getByTestId('pipeline-incidents').getByRole('row').filter({ hasText: 'HighGo · syssso' })
  await expect(row).toContainText('凭据到期')
  await row.getByRole('button', { name: '触发依据' }).click()
  const evidence = page.getByRole('dialog').getByTestId('resource-alert-evidence')
  await expect(evidence).toContainText('口令到期时间')
  await expect(evidence).toContainText('数据库采样时间')
  await expect(evidence).toContainText('48 小时')
})

test('collection health keeps the job, timeout signal and recovery window visible', async ({ page }) => {
  const state = await fixture(page, {
    path: '/platform-alerts?category=collection_health',
    entries: [{
      id: 52, version: 1, category: 'collection_health', subject_kind: 'scrape_job', subject_id: 'addp_nodes',
      name: '指标抓取持续超时', signal: 'scrape_timeout', severity: 'warning', status: 'open',
      opened_at: '2026-12-22T07:21:23Z'
    }]
  })
  await expect.poll(() => state.requests.find(r => r.path.endsWith('/alerts'))?.query.category).toBe('collection_health')
  const row = page.getByTestId('pipeline-incidents').getByRole('row').filter({ hasText: 'addp_nodes' })
  await expect(row).toContainText('采集健康')
  await expect(row).toContainText('抓取失败且耗时达到 5 秒')
  await row.getByRole('button', { name: '触发依据' }).click()
  await expect(page.getByRole('dialog').getByTestId('resource-alert-evidence')).toContainText('异常持续 90 秒后预警，健康持续 30 秒后恢复')
})

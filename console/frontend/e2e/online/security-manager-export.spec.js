import { expect, request, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { browserAPIFromResponse, identity, isAnonymousRefreshConsoleError, isAnonymousRefreshResponse, json, login } from './transfer-browser-support.js'

function requiredProtectionOwners(env) {
  const owners = JSON.parse(env.ADDP_ONLINE_SECURITY_OUTPUT_BROWSER_CONTEXT).required_owners
  if (!Array.isArray(owners) || owners.length === 0 || new Set(owners).size !== owners.length ||
      owners.some(owner => typeof owner !== 'string' || !/^[a-z][a-z0-9_-]*$/.test(owner))) {
    throw new Error('Required protection owner catalogue is missing or invalid')
  }
  return [...owners].sort()
}

function synchronizedProtectionOwners(progress, requiredOwners) {
  return Array.isArray(progress) && progress.length === requiredOwners.length &&
    progress.every(owner => owner && typeof owner === 'object' && owner.acknowledged === true &&
      owner.projection_state === 'active' && owner.validity === 'valid') &&
    JSON.stringify(progress.map(owner => owner.consumer_owner).sort()) === JSON.stringify(requiredOwners)
}

async function verifyResourceCombinationFilters(page, api, env, principal, navigate) {
  const requiredOwners = requiredProtectionOwners(env)
  const endpoint = '/api/v1/security/protection-enrollments'
  const baseline = await json(await api.get(`${endpoint}?scope=all&page=1&page_size=100`), 'ordinary user resource baseline')
  expect(baseline.total).toBe(baseline.data.length)
  expect(baseline.data.length).toBeGreaterThan(1)
  expect(baseline.data.length).toBeLessThanOrEqual(20)
  const mongoID = Number(env.ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID)
  const mysqlID = Number(new URL(env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR).pathname.split('/')[1])
  expect(mongoID).toBeGreaterThan(0)
  expect(mysqlID).not.toBe(mongoID)
  const targets = baseline.data.filter(row => row.target_snapshot.engine_id === mongoID && row.target_snapshot.full_name === 'Outdoor.Persons')
  expect(targets).toHaveLength(1)
  expect(targets[0].state).toBe('active')
  const writes = []
  const observe = request => {
    if (new URL(request.url()).pathname.startsWith('/api/v1/security/') && request.method() !== 'GET') {
      writes.push({ method: request.method(), path: new URL(request.url()).pathname })
    }
  }
  page.on('request', observe)
  const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
  const filters = frame.locator('.resource-filters')
  const name = filters.locator('.el-form-item').filter({ hasText: /资源名称|Resource name/ }).getByRole('textbox')
  const engine = filters.locator('.el-form-item').filter({ hasText: /引擎|Engine/ }).locator('.el-select')
  const state = filters.locator('.el-form-item').filter({ hasText: /保护状态|Protection state/ }).locator('.el-select')
  const apply = filters.getByRole('button', { name: /^(筛选|Filter)$/ })
  const reset = filters.getByRole('button', { name: /^(重置|Reset)$/ })
  const rows = frame.locator('.enrollment-card .el-table__body tbody tr')
  const cases = new Set()
  async function checkCase(label, query, action) {
    const expectedQuery = { scope: 'current', page: '1', page_size: '20', ...query }
    const response = page.waitForResponse(response => {
      const url = new URL(response.url())
      return url.pathname === endpoint && response.request().method() === 'GET' &&
        JSON.stringify(Object.fromEntries([...url.searchParams].sort())) === JSON.stringify(Object.fromEntries(Object.entries(expectedQuery).sort()))
    })
    await action()
    const payload = await json(await response, `ordinary user filter ${label}`)
    const expected = baseline.data.filter(row =>
      (expectedQuery.scope === 'all' || (expectedQuery.scope === 'released') === (row.state === 'released')) &&
      (!query.resource_name || row.target_snapshot.full_name.toLowerCase().includes(query.resource_name.toLowerCase())) &&
      (!query.engine_id || String(row.target_snapshot.engine_id) === query.engine_id) &&
      (!query.state || row.state === query.state))
    expect(payload.total).toBe(expected.length)
    expect(payload.page).toBe(1)
    expect(payload.page_size).toBe(20)
    expect(payload.data.map(row => row.id).sort()).toEqual(expected.map(row => row.id).sort())
    await expect(rows).toHaveCount(expected.length)
    expect((await rows.locator('.resource-path').allTextContents()).sort()).toEqual(expected.map(row => row.target_snapshot.full_name).sort())
    await expect(apply).toBeEnabled()
    if (label) cases.add(label)
    return payload
  }
  async function select(control, label) {
    await control.click()
    await frame.getByRole('option', { name: label, exact: true }).click()
  }
  try {
    await checkCase('', {}, async () => { api = await navigate('/security/protection-enrollments', endpoint) })
    await name.fill('Persons')
    await checkCase('name', { resource_name: 'Persons' }, () => apply.click())
    const engineDefinitions = await json(await api.get('/api/v1/meta/engines'), 'ordinary user catalog engines')
    const mongo = engineDefinitions.find(item => Number(item.id) === mongoID)
    const mysql = engineDefinitions.find(item => Number(item.id) === mysqlID)
    expect(mongo?.name).toBeTruthy()
    expect(mysql?.name).toBeTruthy()
    await select(engine, mongo.name)
    await select(state, /^(保护规则同步完成|Protection rules synchronized)$/)
    const combined = { resource_name: 'Persons', engine_id: String(mongoID), state: 'active' }
    const positive = await checkCase('combined', combined, () => apply.click())
    expect(positive.total).toBe(1)
    const progress = positive.data[0].owner_progress
    expect(progress.map(owner => owner.consumer_owner).sort()).toEqual(requiredOwners)
    expect(synchronizedProtectionOwners(progress, requiredOwners)).toBe(true)
    for (const owner of progress) {
      expect(owner.acknowledged).toBe(true)
      expect(owner.validity).toBe('valid')
      expect(positive.data[0].validity_mode).toBe('permanent')
      expect(positive.data[0].expires_at).toBeNull()
      expect(owner.expires_at).toBeNull()
    }
    await expect(rows.locator('.owner-item')).toHaveCount(requiredOwners.length)
    await expect(rows.locator('.owner-tags').filter({ hasText: /有效期内|Within validity period/ })).toHaveCount(requiredOwners.length)
    const securityFrame = page.frames().find(value => new URL(value.url()).pathname.startsWith('/module-ui/security/'))
    expect(securityFrame).toBeTruthy()
    const dates = await securityFrame.evaluate(values => values.map(value => value === null ? null : new Date(value).toLocaleString()), progress.map(owner => owner.expires_at))
    const visibleDates = await rows.locator('.owner-name small').allTextContents()
    for (const date of dates) expect(visibleDates.some(value => date === null ? /长期有效|Permanent/.test(value) : value.includes(date))).toBe(true)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-resource-combination-filters.png') })

    await select(engine, mysql.name)
    expect((await checkCase('wrong-engine', { ...combined, engine_id: String(mysqlID) }, () => apply.click())).total).toBe(0)
    await select(engine, mongo.name)
    await select(state, /^(已停止保护|Protection stopped)$/)
    const stopped = { ...combined, state: 'released' }
    expect((await checkCase('current-released', stopped, () => apply.click())).total).toBe(0)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-resource-empty-intersection.png') })
    expect((await checkCase('all-released', { ...stopped, scope: 'all' }, () => frame.locator('.list-scope-bar').getByText(/^(全部|All)$/).click())).total).toBe(0)
    await select(state, /^(保护规则同步完成|Protection rules synchronized)$/)
    expect((await checkCase('all-active', { ...combined, scope: 'all' }, () => apply.click())).total).toBe(1)
    await name.fill('%')
    expect((await checkCase('literal-percent', { ...combined, scope: 'all', resource_name: '%' }, () => apply.click())).total).toBe(0)
    await checkCase('reset-all', { scope: 'all' }, () => reset.click())
    await expect(name).toHaveValue('')
    await expect(engine.locator('.el-select__placeholder.is-transparent')).toBeVisible()
    await expect(state.locator('.el-select__placeholder.is-transparent')).toBeVisible()
    await checkCase('current-restored', {}, () => frame.locator('.list-scope-bar').getByText(/^(保护中|Protected)$/).click())
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-resource-filter-reset.png') })
    const current = identity(await json(await api.get('/api/v1/system/auth/context'), 'ordinary user after filters'))
    expect(current.principalID).toBe(principal.principalID)
    expect(current.principalType).toBe('user')
    expect(current.contextType).toBe('tenant')
    expect(current.tenantID).toBe(principal.tenantID)
    expect([...current.permissions].sort()).toEqual([...principal.permissions].sort())
    expect(writes).toEqual([])
    expect(cases.size).toBe(9)
    return { resource_combination_filters_verified: true, resource_literal_filter_verified: true,
      resource_scope_intersection_verified: true, resource_reset_verified: true,
      resource_filter_total_verified: true, resource_filters_read_only: true,
      owner_validity_visible: true, resource_filter_case_count: cases.size }
  } finally {
    page.off('request', observe)
  }
}

async function verifyDevelopProtectionRefusal(page, api, env, navigate) {
  const locator = env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR
  const engineID = Number(new URL(locator).pathname.split('/')[1])
  async function execute(query) {
    const started = await json(await api.post('/api/v1/develop/executions', { data: {
      dev_type: 'query', trigger_type: 'manual',
      content: { query, query_type: 'sql', target_locator: locator, query_parameters: [] },
      execution_config: { engine_id: engineID }, parameters: {}, timeout: 120
    } }), 'ordinary user Develop query')
    expect(started.execution_id).toMatch(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/)
    let execution
    await expect.poll(async () => {
      execution = await json(await api.get(`/api/v1/develop/executions/${started.execution_id}`), 'Develop query outcome')
      return execution.status
    }, { timeout: 45_000 }).toMatch(/^(success|failed|timeout|cancelled)$/)
    expect(execution.execution_id).toBe(started.execution_id)
    expect(execution.source_task_id == null).toBe(true)
    return execution
  }
  const allowed = await execute('SELECT id, customer_code, email AS contact_email FROM customers ORDER BY id')
  expect(allowed.status).toBe('success')
  const rows = allowed.metadata.result.summary.preview_rows
  expect(rows).toHaveLength(5)
  for (const row of rows) {
    expect(row).not.toHaveProperty('email')
    expect(row).not.toHaveProperty('contact_email')
    expect(row.customer_code).toBe(`CUST-1000${row.id}`)
  }
  const denied = await execute("SELECT SUBSTRING(email, 1, 100) AS contact_email FROM customers ORDER BY id")
  expect(denied.status).toBe('failed')
  expect(denied.metadata || {}).not.toHaveProperty('result')
  expect(Object.keys(denied.error_details).sort()).toEqual(['category', 'code', 'diagnostic'])
  expect(denied.error_details.code).toBe('develop.query.protection_required')
  expect(denied.error_details.diagnostic).toEqual({ schema_version: 'addp.execution-failure/v3',
    stage: 'preparation', reason: 'protection_computed_output_unsupported' })
  const executionPath = `/api/v1/develop/executions/${denied.execution_id}`
  const currentAPI = await navigate(`/develop/executions/${denied.execution_id}`, executionPath)
  const rebound = await json(await currentAPI.get(executionPath), 'same-user protection refusal')
  expect(rebound.error_details).toEqual(denied.error_details)
  expect(rebound.metadata || {}).not.toHaveProperty('result')
  const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
  async function checkPanel(panel) {
    await expect(panel).toBeVisible()
    await expect(panel).toContainText(/计算或组合输出涉及受保护字段|computed or combined output uses protected fields/)
    await expect(panel).toContainText(/请改为直接读取受保护字段|Read the protected fields directly/)
    await expect(panel).not.toContainText(/访问资格|access eligibility/i)
    await expect(panel).toContainText('develop.query.protection_required')
    await expect(panel).toContainText(denied.execution_id)
  }
  const ownerPanel = frame.locator('.execution-failure')
  await checkPanel(ownerPanel)
  await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-develop-protection-refusal.png') })
  const monitorLink = ownerPanel.getByRole('link', { name: /查看监控错误详情|View error details in Monitor/ })
  const href = await monitorLink.getAttribute('href')
  const target = new URL(href, page.url())
  expect(target.origin).toBe(new URL(page.url()).origin)
  expect(target.pathname).toBe('/monitor/executions')
  expect([...target.searchParams]).toEqual([['execution_id', denied.execution_id]])
  await navigate(target.pathname + target.search, `/api/v1/monitor/executions/by-execution-id/${denied.execution_id}/tree`)
  await checkPanel(frame.locator('.execution-detail-content > .execution-failure'))
  await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-develop-protection-monitor.png') })
  return { develop_alias_protected: true, develop_refusal_rows: 0,
    develop_refusal_diagnostic_verified: true, develop_refusal_visible: true, develop_monitor_same_execution: true }
}


async function checkProtectionFailurePanel(panel, executionID, stage, reason) {
  expect(['preparation', 'result']).toContain(stage)
  await expect(panel).toBeVisible()
  expect(['data_protection_required', 'protection_expired']).toContain(reason)
  if (reason === 'protection_expired') {
    await expect(panel).toContainText(/保护规则已到期|protection rules for this data resource have expired/)
    await expect(panel).toContainText(/续期或设置长期有效|renew data protection or set permanent validity/)
  } else {
    await expect(panel).toContainText(/数据脱敏保护校验未通过|data masking protection checks/)
    await expect(panel).toContainText(/请联系安全管理员检查脱敏保护规则|Ask a security administrator to check masking rules/)
  }
  await expect(panel).not.toContainText(/访问资格|access eligibility/i)
  await expect(panel).toContainText(stage === 'result' ? /保存执行结果|Save execution result/ : /准备执行|Prepare execution/)
  await expect(panel).toContainText('data_protection_required')
  await expect(panel).toContainText(executionID)
}

async function verifyAdditionalProtectionHistories(page, env, navigate) {
  const cases = JSON.parse(env.ADDP_ONLINE_SECURITY_OUTPUT_BROWSER_CONTEXT).additional_refusals
  const expected = {
    not_ready: { reason: 'protection_not_ready', text: /数据保护配置尚未就绪|Data protection configuration is not ready/,
      action: /等待数据保护纳管和规则同步完成|Wait for protection enrollment and rule synchronization/ },
    operation_unsupported: { reason: 'protection_operation_unsupported', text: /当前操作暂不支持所需的数据脱敏保护|This operation does not yet support the required data masking protection/,
      action: /改用支持该保护规则的执行方式|Use an execution method that supports these protection rules/ },
    schema_mismatch: { reason: 'protection_schema_mismatch', text: /当前数据结构与保护规则不匹配|The current data structure does not match its protection rules/,
      action: /更新元数据并重新确认保护规则|update metadata and reconfirm the protection rules/ }
  }
  expect(Object.keys(cases).sort()).toEqual(Object.keys(expected).sort())
  const ids = new Set()
  for (const [name, proof] of Object.entries(expected)) {
    const id = cases[name].execution_id
    expect(id).toMatch(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/)
    expect(ids.has(id)).toBe(false)
    ids.add(id)
    const path = `/api/v1/develop/executions/${id}`
    const api = await navigate(`/develop/executions/${id}`, path)
    const execution = await json(await api.get(path), 'same-user additional protection history')
    expect(execution.execution_id).toBe(id)
    expect(execution.status).toBe('failed')
    expect(execution.metadata || {}).not.toHaveProperty('result')
    expect(execution.error_details.diagnostic).toEqual({ schema_version: 'addp.execution-failure/v3', stage: 'preparation', reason: proof.reason })
    expect(execution.error_details.code).toBe('develop.query.protection_required')
    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    async function check(panel) {
      await expect(panel).toBeVisible()
      await expect(panel).toContainText(proof.text)
      await expect(panel).toContainText(proof.action)
      await expect(panel).toContainText(/准备执行|Prepare execution/)
      await expect(panel).toContainText(id)
      await expect(panel).toContainText('develop.query.protection_required')
      await expect(panel).not.toContainText(/访问资格|access eligibility/i)
    }
    const panel = frame.locator('.execution-failure')
    await check(panel)
    await expect(frame.getByText(/^(暂无执行结果|No execution result)$/)).toBeVisible()
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, `security-develop-${name}-history.png`) })
    const href = await panel.getByRole('link', { name: /查看监控错误详情|View error details in Monitor/ }).getAttribute('href')
    const target = new URL(href, page.url())
    expect(target.origin).toBe(new URL(page.url()).origin)
    expect(target.pathname).toBe('/monitor/executions')
    expect([...target.searchParams]).toEqual([['execution_id', id]])
    await navigate(target.pathname + target.search, `/api/v1/monitor/executions/by-execution-id/${id}/tree`)
    await check(frame.locator('.execution-detail-content > .execution-failure'))
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, `security-develop-${name}-monitor.png`) })
  }
  return { additional_protection_histories_verified: true, additional_protection_monitors_verified: true,
    additional_protection_refusal_count: ids.size }
}

async function verifyTransferResultProtection(page, env, navigate, getAPI, runTransfer) {
  const requiredOwners = requiredProtectionOwners(env)
  const input = JSON.parse(env.ADDP_ONLINE_SECURITY_OUTPUT_BROWSER_CONTEXT).result_protection
  const original = input.baseline_body
  const baselinePath = `/api/v1/security/protection-baselines/${input.baseline_id}`
  const enrollmentPath = `/api/v1/security/protection-enrollments/${input.enrollment_id}`
  const tasks = []
  let baselineChanged = false
  let outcome
  const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
  function baselineBody(row) {
    return Object.fromEntries(Object.keys(original).map(key => [key,
      typeof original[key] === 'number' ? Number(row[key]) : row[key]]))
  }
  async function synchronized() {
    let source
    await expect.poll(async () => {
      source = await json(await getAPI().get(enrollmentPath), 'result source synchronization')
      return source.validity_mode === 'permanent' && source.expires_at === null &&
        synchronizedProtectionOwners(source.owner_progress, requiredOwners)
    }, { timeout: 45_000 }).toBe(true)
    const owner = source.owner_progress.find(owner => owner.consumer_owner === 'transfer')
    return [owner.projection_id, owner.revision, owner.published_cursor]
  }
  async function setInvalidValueEffect(effect) {
    const current = await json(await getAPI().get(baselinePath), 'result phone baseline')
    const body = baselineBody(current)
    expect({ ...body, invalid_value_effect: original.invalid_value_effect }).toEqual(original)
    expect(['suppress', 'deny']).toContain(body.invalid_value_effect)
    if (body.invalid_value_effect !== effect) {
      const updated = await json(await getAPI().put(baselinePath, { data: {
        ...original, version: current.version, invalid_value_effect: effect
      } }), 'result invalid value handling')
      expect(baselineBody(updated)).toEqual({ ...original, invalid_value_effect: effect })
    }
    return synchronized()
  }
  async function readResultTarget() {
    const preview = await json(await getAPI().get('/api/v1/manager/preview', { params: {
      locator: input.target_locator, page: 1, page_size: 100
    } }), 'result protected target')
    expect([...preview.data.columns].sort()).toEqual([...input.columns].sort())
    const rows = [...preview.data.rows].sort((a, b) => String(a._id).localeCompare(String(b._id)))
    expect(rows.map(row => row._id)).toEqual(['1', '2', '3', '4', '5', '6', '7'])
    for (const row of rows) {
      expect(Object.keys(row).sort()).toEqual([...input.columns].sort())
      expect(row.display_name).toBe(`person-${row._id}`)
      expect(row.nick_name).toBe(row._id === '7' ? null : `nickname-${row._id}`)
      expect(row.userInfo__phone).toBe(input.expected_phones[row._id] ?? null)
    }
    return rows
  }
  try {
    expect(baselineBody(await json(await getAPI().get(baselinePath), 'original result baseline'))).toEqual(original)
    expect(original.invalid_value_effect).toBe('suppress')
    await synchronized()
    expect(input.normal_payload.config.source).toEqual(input.denied_payload.config.source)
    expect(input.normal_payload.config.target.policy.apply_mode).toBe('replace')
    expect(input.denied_payload.config.target.policy.apply_mode).toBe('append')
    for (const payload of [input.normal_payload, input.denied_payload]) {
      const task = await json(await getAPI().post('/api/v1/transfer/task-definitions', { data: payload }), 'result Transfer definition')
      expect(Number(task.id)).toBeGreaterThan(0)
      tasks.push(task.id)
    }
    const beforeExecution = await runTransfer('success', tasks[0])
    expect(Number(beforeExecution.records_read)).toBe(7)
    expect(Number(beforeExecution.records_written)).toBe(7)
    const before = await readResultTarget()
    baselineChanged = true
    const installed = await setInvalidValueEffect('deny')
    const denied = await runTransfer('failed', tasks[1])
    expect(denied.execution_id).not.toBe(beforeExecution.execution_id)
    const details = denied.error_details
    expect(Object.keys(details).sort()).toEqual(['category', 'code', 'diagnostic'])
    expect(details.category).toBe('execution_failed')
    expect(details.code).toBe('data_protection_required')
    expect(details.diagnostic).toEqual({ schema_version: 'addp.execution-failure/v3', stage: 'result', reason: 'data_protection_required' })
    expect(Number(denied.records_written)).toBe(0)
    expect(Number(denied.bytes_written)).toBe(0)
    expect(await synchronized()).toEqual(installed)
    expect(await readResultTarget()).toEqual(before)
    await navigate(`/transfer/executions/${denied.execution_id}`, `/api/v1/transfer/executions/${denied.execution_id}`)
    await checkProtectionFailurePanel(frame.locator('.execution-failure'), denied.execution_id, 'result', 'data_protection_required')
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-transfer-result-refusal.png') })
    const link = new URL(await frame.locator('.execution-failure').getByRole('link', { name: /查看监控错误详情|View error details in Monitor/ }).getAttribute('href'), page.url())
    expect(link.origin).toBe(new URL(page.url()).origin)
    expect(link.pathname).toBe('/monitor/executions')
    expect([...link.searchParams]).toEqual([['execution_id', denied.execution_id]])
    await navigate(link.pathname + link.search, `/api/v1/monitor/executions/by-execution-id/${denied.execution_id}/tree`)
    await checkProtectionFailurePanel(frame.locator('.execution-detail-content > .execution-failure'), denied.execution_id, 'result', 'data_protection_required')
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-transfer-result-monitor.png') })
    await setInvalidValueEffect(original.invalid_value_effect)
    baselineChanged = false
    const restored = await runTransfer('success', tasks[0])
    expect(restored.execution_id).not.toBe(denied.execution_id)
    expect(Number(restored.records_read)).toBe(7)
    expect(Number(restored.records_written)).toBe(7)
    expect(await readResultTarget()).toEqual(before)
    expect(baselineBody(await json(await getAPI().get(baselinePath), 'restored complete result baseline'))).toEqual(original)
    outcome = { transfer_result_stage: 'result', transfer_result_diagnostic_verified: true,
      transfer_result_visible: true, transfer_result_monitor_same_execution: true,
      transfer_result_target_unchanged: true, transfer_result_records_written: 0,
      transfer_result_baseline_restored: true, transfer_result_recovery_verified: true,
      result_transfer_execution_id: denied.execution_id }
  } finally {
    const failures = []
    if (baselineChanged) {
      try { await setInvalidValueEffect(original.invalid_value_effect) } catch { failures.push('result baseline restoration failed') }
    }
    for (const id of tasks.reverse()) {
      try {
        expect((await getAPI().delete(`/api/v1/transfer/task-definitions/${id}`)).ok()).toBe(true)
        expect((await getAPI().get(`/api/v1/transfer/task-definitions/${id}`)).status()).toBe(404)
      } catch { failures.push('result Transfer cleanup failed') }
    }
    expect(failures).toEqual([])
  }
  return { ...outcome, result_browser_created_resources: 2, result_browser_deleted_resources: 2, result_browser_residual_resources: 0 }
}

function managerSearchBatch(payload, pageSize, cursors) {
  const batch = payload?.data
  if (!Number.isInteger(pageSize) || pageSize < 1 || pageSize > 50 || !batch ||
      !Array.isArray(batch.results) || batch.results.length > pageSize || batch.page_size !== pageSize ||
      typeof batch.exhausted !== 'boolean' ||
      Object.keys(batch).some(key => !['results', 'page_size', 'next_cursor', 'exhausted'].includes(key))) {
    throw new Error('Manager search continuation has an invalid batch contract')
  }
  const next = batch.next_cursor === undefined ? '' : batch.next_cursor
  if (typeof next !== 'string' || (batch.exhausted && next) ||
      (!batch.exhausted && (!next || cursors.has(next)))) {
    throw new Error('Manager search continuation is missing, repeated or inconsistent')
  }
  if (!batch.exhausted) cursors.add(next)
  return batch
}

async function managerSearchResults(api, engineID, fieldName, deadline) {
  const cursors = new Set(), results = []
  let cursor = ''
  while (Date.now() < deadline) {
    const params = { q: fieldName, engine_id: engineID, page_size: 50 }
    if (cursor) params.cursor = cursor
    const response = await api.get('/api/v1/manager/search', { params })
    if (response.status() === 503) {
      expect((await response.json()).error_code).toBe('manager_search_isolated')
      return null
    }
    const batch = managerSearchBatch(await json(response, 'browser technical field continuation'), 50, cursors)
    expect(batch.results.every(hit => hit.engine_id === engineID)).toBe(true)
    results.push(...batch.results)
    if (batch.exhausted) return results
    cursor = batch.next_cursor
  }
  throw new Error('Manager search continuation exceeded the existing deadline')
}

async function collectManagerSearchResults(page, frame, firstResponse) {
  const cursors = new Set(), results = []
  let received = await firstResponse, cursor = ''
  const initial = new URL(received.url())
  expect(initial.pathname).toBe('/api/v1/manager/search')
  expect(initial.searchParams.get('q')).toBe('email')
  expect(initial.searchParams.has('cursor')).toBe(false)
  const pageSize = Number(initial.searchParams.get('page_size'))
  for (;;) {
    const current = new URL(received.url())
    expect(current.pathname).toBe(initial.pathname)
    for (const key of ['q', 'engine_id', 'page_size']) {
      expect(current.searchParams.get(key)).toBe(initial.searchParams.get(key))
    }
    expect((current.searchParams.get('cursor') || '') === cursor).toBe(true)
    const batch = managerSearchBatch(await json(received, 'protected field search from browser'), pageSize, cursors)
    results.push(...batch.results)
    await expect(frame.locator('.result-item')).toHaveCount(results.length)
    if (batch.exhausted) return results
    cursor = batch.next_cursor
    const pending = page.waitForResponse(response =>
      new URL(response.url()).pathname === initial.pathname && response.request().method() === 'GET' &&
      new URL(response.url()).searchParams.get('cursor') === cursor)
    await frame.getByRole('button', { name: /^(加载更多|继续查找|Load more|Continue searching)$/ }).click()
    received = await pending
  }
}

async function checkServiceExpiryPreview(frame, refusal, language) {
  const messages = {
    'zh-cn': '该资源的数据保护规则已到期，本次查询已被阻止。请联系安全管理员续期或设为长期有效，规则同步后重新查询。',
    en: 'The data protection rules for this resource have expired. The query was blocked. Ask a security administrator to renew protection or set permanent validity, then query again after synchronization.'
  }
  expect(Object.keys(refusal).sort()).toEqual(['error', 'error_code'])
  expect(refusal.error_code).toBe('data_protection_required')
  expect(Object.hasOwn(messages, language)).toBe(true)
  expect(refusal.error).toBe(messages[language])
  await expect(frame.locator('.preview-error')).toContainText(refusal.error)
  await expect(frame.locator('.preview-error')).toBeVisible()
  await expect(frame.locator('.preview-empty')).toHaveCount(0)
  await expect(frame.locator('.preview-content')).toHaveCount(0)
}

async function verifyServiceTransferProtectionRefusal(page, env, navigate, getAPI, expectServiceRefusal, sourceColumns) {
  const requiredOwners = requiredProtectionOwners(env)
  const input = JSON.parse(env.ADDP_ONLINE_SECURITY_OUTPUT_BROWSER_CONTEXT)
  const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
  const enrollmentPath = `/api/v1/security/protection-enrollments/${input.enrollment_id}`
  const original = await json(await getAPI().get(enrollmentPath), 'browser source protection')
  expect(original.validity_mode).toBe('permanent')
  expect(original.expires_at).toBeNull()
  let serviceID
  let taskID
  let validityChanged = false
  let outcome
  const servicePath = `/api/query/${encodeURIComponent(input.service_payload.service_name)}/query`
  const serviceColumns = input.service_payload.data_config.default_fields.filter(field => field !== 'email').sort()
  const targetColumns = [...sourceColumns].sort()
  expect(targetColumns).not.toContain('email')
  expect(targetColumns).toContain('id')
  expect(targetColumns).toContain('customer_code')
  function checkRows(rows, columns = serviceColumns) {
    expect(rows).toHaveLength(5)
    expect(rows.map(row => String(row.id)).sort()).toEqual(['1', '2', '3', '4', '5'])
    for (const row of rows) {
      expect(Object.keys(row).sort()).toEqual(columns)
      expect(row.customer_code).toBe(`CUST-1000${row.id}`)
    }
  }
  async function targetRows() {
    const response = await json(await getAPI().get('/api/v1/manager/preview', { params: {
      locator: input.target_locator, page: 1, page_size: 100
    } }), 'browser Transfer target')
    expect([...response.data.columns].sort()).toEqual(targetColumns)
    checkRows(response.data.rows, targetColumns)
    return [...response.data.rows].sort((a, b) => Number(a.id) - Number(b.id))
  }
  async function runTransfer(status, selectedTaskID = taskID) {
    const started = await json(await getAPI().post(`/api/v1/transfer/task-definitions/${selectedTaskID}/start`), 'browser Transfer start')
    expect(started.execution_id).toMatch(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/)
    let execution
    await expect.poll(async () => {
      execution = await json(await getAPI().get(`/api/v1/transfer/executions/${started.execution_id}`), 'browser Transfer outcome')
      return execution.status
    }, { timeout: 45_000 }).toMatch(/^(success|failed|timeout|cancelled)$/)
    expect(execution.status).toBe(status)
    expect(String(execution.task_id)).toBe(String(selectedTaskID))
    expect(String(execution.trigger_by)).toBe(input.principal_id)
    return execution
  }
  async function updateValidity(mode, until) {
    const current = await json(await getAPI().get(enrollmentPath), 'browser current validity')
    await json(await getAPI().put(`${enrollmentPath}/validity`, { data: {
      version: current.version, validity_mode: mode, expires_at: until
    } }), 'browser update validity')
    let synchronized
    await expect.poll(async () => {
      synchronized = await json(await getAPI().get(enrollmentPath), 'browser synchronized validity')
      const progress = synchronized.owner_progress
      return synchronizedProtectionOwners(progress, requiredOwners) &&
        progress.every(owner =>
          (until === null ? owner.expires_at === null : Date.parse(owner.expires_at) === Date.parse(until)))
    }, { timeout: 45_000 }).toBe(true)
    expect(synchronized.validity_mode).toBe(mode)
    return synchronized
  }
  async function selectServiceLanguage(language) {
    await page.locator('.lang-icon').click()
    await page.getByRole('menuitem', { name: language === 'zh-cn' ? '中文' : 'English', exact: true }).click()
    await expect(page.locator('.lang-icon')).toHaveText(language === 'zh-cn' ? 'CN' : 'EN')
    await expect(frame.locator('.preview-controls').getByRole('button', {
      name: language === 'zh-cn' ? /^(加载数据|刷新数据)$/ : /^(Load Data|Refresh Data)$/
    })).toBeVisible()
  }
  async function previewService(status, language) {
    const response = page.waitForResponse(response => new URL(response.url()).pathname === servicePath && response.request().method() === 'POST')
    await frame.locator('.preview-controls').getByRole('button', { name: /加载数据|刷新数据|Load Data|Refresh Data/ }).click()
    const received = await response
    expect(received.status()).toBe(status)
    expect(received.request().headers()['accept-language']).toBe(language)
    return received.json()
  }
  try {
    const service = await json(await getAPI().post('/api/v1/service/query', { data: input.service_payload }), 'browser private Service creation')
    serviceID = service.id
    expect(Number(serviceID)).toBeGreaterThan(0)
    expect(service.public_access).toBe(false)
    expect(service.status).toBe('active')
    const task = await json(await getAPI().post('/api/v1/transfer/task-definitions', { data: input.transfer_payload }), 'browser manual Transfer creation')
    taskID = task.id
    expect(Number(taskID)).toBeGreaterThan(0)
    const baseline = await runTransfer('success')
    expect(Number(baseline.records_read)).toBe(5)
    expect(Number(baseline.records_written)).toBe(5)
    const before = await targetRows()
    await navigate(`/service/query-services/${serviceID}`, `/api/v1/service/query/${serviceID}`)
    await frame.getByRole('tab', { name: /^(调用与测试|Access and testing)$/ }).click()
    await selectServiceLanguage('en')
    checkRows((await previewService(200, 'en')).data)
    await expect(frame.locator('.preview-content .el-table__body tbody tr')).toHaveCount(5)
    await selectServiceLanguage('zh-cn')
    checkRows((await previewService(200, 'zh-cn')).data)
    await expect(frame.locator('.preview-content .el-table__body tbody tr')).toHaveCount(5)
    await selectServiceLanguage('en')
    const until = new Date(Date.now() + 90_000).toISOString()
    validityChanged = true
    const installed = await updateValidity('until', until)
    const revisions = installed.owner_progress.map(owner => [owner.consumer_owner, owner.projection_id, owner.revision, owner.published_cursor])
    // Observe real wall-clock expiry without changing clocks or refreshing rules.
    await expect.poll(() => Date.now(), { timeout: 100_000, intervals: [1000] }).toBeGreaterThan(Date.parse(until) + 1000)
    const expired = await json(await getAPI().get(enrollmentPath), 'browser naturally expired protection')
    expect(expired.owner_progress.every(owner => owner.validity === 'expired')).toBe(true)
    expect(expired.owner_progress.map(owner => [owner.consumer_owner, owner.projection_id, owner.revision, owner.published_cursor])).toEqual(revisions)
    expectServiceRefusal(servicePath)
    const refusal = await previewService(403, 'en')
    await checkServiceExpiryPreview(frame, refusal, 'en')
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-service-protection-refusal.png') })
    await selectServiceLanguage('zh-cn')
    await checkServiceExpiryPreview(frame, await previewService(403, 'zh-cn'), 'zh-cn')
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-service-protection-refusal-zh-cn.png') })
    await selectServiceLanguage('en')
    const denied = await runTransfer('failed')
    expect(denied.execution_id).not.toBe(baseline.execution_id)
    const details = denied.error_details
    expect(Object.keys(details).every(key => ['category', 'code', 'diagnostic'].includes(key))).toBe(true)
    expect(details.code).toBe('data_protection_required')
    expect(details.diagnostic).toEqual({ schema_version: 'addp.execution-failure/v3', stage: 'preparation', reason: 'protection_expired' })
    expect(Number(denied.records_written || 0)).toBe(0)
    expect(Number(denied.bytes_written || 0)).toBe(0)
    expect(await targetRows()).toEqual(before)
    const executionPath = `/api/v1/transfer/executions/${denied.execution_id}`
    await navigate(`/transfer/executions/${denied.execution_id}`, executionPath)
    const rebound = await json(await getAPI().get(executionPath), 'browser same Transfer refusal')
    expect(rebound.error_details).toEqual(details)
    async function checkPanel(panel) {
      await checkProtectionFailurePanel(panel, denied.execution_id, 'preparation', 'protection_expired')
    }
    const panel = frame.locator('.execution-failure')
    await checkPanel(panel)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-transfer-protection-refusal.png') })
    const link = new URL(await panel.getByRole('link', { name: /查看监控错误详情|View error details in Monitor/ }).getAttribute('href'), page.url())
    expect(link.origin).toBe(new URL(page.url()).origin)
    expect(link.pathname).toBe('/monitor/executions')
    expect([...link.searchParams]).toEqual([['execution_id', denied.execution_id]])
    await navigate(link.pathname + link.search, `/api/v1/monitor/executions/by-execution-id/${denied.execution_id}/tree`)
    await checkPanel(frame.locator('.execution-detail-content > .execution-failure'))
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-transfer-protection-monitor.png') })
    await updateValidity('permanent', null)
    validityChanged = false
    const restored = await runTransfer('success')
    expect(restored.execution_id).not.toBe(denied.execution_id)
    expect(Number(restored.records_read)).toBe(5)
    expect(Number(restored.records_written)).toBe(5)
    expect(await targetRows()).toEqual(before)
    await navigate(`/service/query-services/${serviceID}`, `/api/v1/service/query/${serviceID}`)
    await frame.getByRole('tab', { name: /^(调用与测试|Access and testing)$/ }).click()
    await selectServiceLanguage('zh-cn')
    checkRows((await previewService(200, 'zh-cn')).data)
    await expect(frame.locator('.preview-content .el-table__body tbody tr')).toHaveCount(5)
    await expect(frame.locator('.preview-error')).toHaveCount(0)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-service-protection-restored-zh-cn.png') })
    await selectServiceLanguage('en')
    checkRows((await previewService(200, 'en')).data)
    await expect(frame.locator('.preview-content .el-table__body tbody tr')).toHaveCount(5)
    await expect(frame.locator('.preview-error')).toHaveCount(0)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-service-protection-restored.png') })
    outcome = { service_normal_output_verified: true, service_refusal_http_status: 403,
      service_refusal_visible: true, service_old_preview_cleared: true, service_restored_output_verified: true,
      service_chinese_expiry_verified: true, service_chinese_recovery_verified: true,
      transfer_refusal_diagnostic_verified: true, transfer_refusal_visible: true, transfer_monitor_same_execution: true,
      protection_transfer_execution_id: denied.execution_id, transfer_target_unchanged: true,
      output_protection_permanent_restored: true }
  } finally {
    const failures = []
    const cleanup = []
    if (validityChanged) cleanup.push(async () => { await updateValidity('permanent', null) })
    if (taskID) cleanup.push(async () => {
      const response = await getAPI().delete(`/api/v1/transfer/task-definitions/${taskID}`)
      expect(response.ok()).toBe(true)
      expect((await getAPI().get(`/api/v1/transfer/task-definitions/${taskID}`)).status()).toBe(404)
    })
    if (serviceID) cleanup.push(async () => {
      const current = await json(await getAPI().get(`/api/v1/service/query/${serviceID}`), 'browser Service cleanup version')
      const response = await getAPI().delete(`/api/v1/service/query/${serviceID}`, { data: { version: current.version } })
      expect(response.ok()).toBe(true)
      expect((await getAPI().get(`/api/v1/service/query/${serviceID}`)).status()).toBe(404)
    })
    for (const action of cleanup) {
      try { await action() } catch { failures.push('owned output browser cleanup failed') }
    }
    expect(failures).toEqual([])
  }
  const resultProtection = await verifyTransferResultProtection(page, env, navigate, getAPI, runTransfer)
  // Validity changes and definition cleanup can isolate the technical index.
  // Require the same source field to be searchable again before the UI search.
  const source = new URL(env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR)
  source.searchParams.sort()
  const searchDeadline = Date.now() + 120_000
  await expect.poll(async () => {
    const results = await managerSearchResults(getAPI(), Number(source.pathname.split('/')[1]), 'email', searchDeadline)
    if (results === null) return false
    const matches = results.filter(hit => {
      const locator = new URL(hit.locator)
      locator.searchParams.sort()
      return locator.href === source.href
    })
    expect(matches.length).toBeLessThanOrEqual(1)
    return matches.length === 1 && matches[0].field_matches.some(field => field.name === 'email' && field.data_type === 'string')
  }, { timeout: 120_000 }).toBe(true)
  return { ...outcome, ...resultProtection, output_browser_created_resources: 2, output_browser_deleted_resources: 2, output_browser_residual_resources: 0 }
}

test('ordinary-user queries and Manager export preserve protection diagnostics and provenance in Monitor', async ({ page }) => {
  test.setTimeout(420_000)
  const names = [
    'ADDP_ONLINE_ARTIFACT_DIR', 'ADDP_ONLINE_TEST_RUN_ID', 'ADDP_ONLINE_TEST_TENANT_ID',
    'ADDP_ONLINE_TEST_USER_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_USER_USERNAME',
    'ADDP_ONLINE_TEST_USER_PASSWORD', 'ADDP_ONLINE_SECURITY_EXPORT_LOCATOR',
    'ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID', 'ADDP_ONLINE_SECURITY_OUTPUT_BROWSER_CONTEXT', 'GATEWAY_URL'
  ]
  for (const name of names) if (!process.env[name]) throw new Error(`${name} is required`)
  const env = process.env
  const api = await request.newContext({
    baseURL: env.GATEWAY_URL,
    extraHTTPHeaders: { Authorization: `Bearer ${env.ADDP_ONLINE_TEST_USER_ACCESS_TOKEN}` }
  })
  const browserErrors = []
  const failedResponses = []
  let businessStarted = false
  let anonymousRefresh401 = 0
  let browserAPI
  let expectedServiceRefusalPath = ''
  let serviceRefusal403 = 0
  let download
  page.on('pageerror', error => browserErrors.push(error.message))
  page.on('console', message => {
    if (isAnonymousRefreshConsoleError(message, businessStarted)) return
    if (message.type() === 'error' && expectedServiceRefusalPath &&
        message.text() === 'Failed to load resource: the server responded with a status of 403 (Forbidden)' &&
        new URL(message.location().url || '/', page.url()).pathname === expectedServiceRefusalPath) return
    if (['warning', 'error'].includes(message.type())) browserErrors.push(message.text())
  })
  page.on('response', response => {
    const path = new URL(response.url()).pathname
    if (isAnonymousRefreshResponse(response, businessStarted)) anonymousRefresh401 += 1
    if (businessStarted && path === expectedServiceRefusalPath && response.request().method() === 'POST' && response.status() === 403) {
      serviceRefusal403 += 1
      return
    }
    if (businessStarted && (path.startsWith('/api/v1/') || path.startsWith('/api/query/')) && response.status() >= 400) {
      failedResponses.push({ path, status: response.status() })
    }
  })
  try {
    const requiredPermissions = [
      'manager.content.read', 'manager.data_item.read', 'manager.search.execute', 'manager.derived_artifact.create',
      'manager.derived_artifact.read', 'monitor.execution.read', 'security.enrollment.read', 'meta.catalog.read', 'develop.task.read', 'develop.task.execute', 'develop.data_read.execute',
      'security.enrollment.update', 'service.definition.create', 'service.definition.read', 'service.definition.delete',
      'security.protection_baseline.read', 'security.protection_baseline.update',
      'service.data_read.execute', 'transfer.task.create', 'transfer.task.read', 'transfer.task.execute', 'transfer.task.delete'
    ]
    const expected = identity(await json(await api.get('/api/v1/system/auth/context'), 'API AuthContext'))
    expect(expected.principalType).toBe('user')
    expect(expected.contextType).toBe('tenant')
    expect(expected.permissions.has('*')).toBe(false)
    expect(expected.tenantID).toBe(env.ADDP_ONLINE_TEST_TENANT_ID)
    for (const permission of requiredPermissions) expect(expected.permissions.has(permission), permission).toBe(true)
    const path = `/manager/data-explorer?locator=${encodeURIComponent(env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR)}`
    const previewResponse = page.waitForResponse(response =>
      new URL(response.url()).pathname === '/api/v1/manager/preview' && response.request().method() === 'GET'
    )
    const token = await login(page, env.ADDP_ONLINE_TEST_USER_USERNAME, env.ADDP_ONLINE_TEST_USER_PASSWORD, path)
    businessStarted = true
    browserAPI = await request.newContext({
      baseURL: env.GATEWAY_URL,
      extraHTTPHeaders: { Authorization: `Bearer ${token}` }
    })
    const actual = identity(await json(await browserAPI.get('/api/v1/system/auth/context'), 'browser AuthContext'))
    expect(actual.principalID).toBe(expected.principalID)
    expect(actual.principalType).toBe('user')
    expect(actual.contextType).toBe('tenant')
    expect(actual.tenantID).toBe(expected.tenantID)
    for (const permission of requiredPermissions) {
      expect(actual.permissions.has(permission)).toBe(true)
    }
    let browserSessionRebinds = 0
    async function navigateWithBrowserSession(path, endpoint) {
      const moduleUI = `/module-ui/${new URL(path, page.url()).pathname.split('/')[1]}/`
      const response = page.waitForResponse(response =>
        new URL(response.url()).pathname === endpoint && response.request().method() === 'GET' &&
        new URL(response.request().frame().url()).pathname.startsWith(moduleUI))
      await page.goto(path)
      const currentAPI = await browserAPIFromResponse(await response, env.GATEWAY_URL, actual)
      await browserAPI.dispose()
      browserAPI = currentAPI
      browserSessionRebinds += 1
      return currentAPI
    }

    const preview = await json(await previewResponse, 'protected preview from browser')
    expect(preview.preview_type).toBe('table')
    expect(preview.data.columns).toContain('customer_code')
    expect(preview.data.columns).not.toContain('email')
    expect(preview.data.rows).toHaveLength(5)
    for (const row of preview.data.rows) {
      expect(row).not.toHaveProperty('email')
      expect(row.customer_code).toBeTruthy()
    }
    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    await expect(frame.getByRole('columnheader', { name: 'customer_code', exact: true })).toBeVisible()
    await expect(frame.getByRole('columnheader', { name: 'email', exact: true })).toHaveCount(0)
    await expect(frame.locator('.table-preview .el-table__body tbody tr')).toHaveCount(5)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-manager-protected-preview.png') })

    const resourceFilters = await verifyResourceCombinationFilters(page, browserAPI, env, actual, navigateWithBrowserSession)
    const developProtection = await verifyDevelopProtectionRefusal(page, browserAPI, env, navigateWithBrowserSession)
    const additionalProtection = await verifyAdditionalProtectionHistories(page, env, navigateWithBrowserSession)
    const outputProtection = await verifyServiceTransferProtectionRefusal(page, env, navigateWithBrowserSession, () => browserAPI,
      value => { expectedServiceRefusalPath = value }, preview.data.columns)
    await navigateWithBrowserSession(path, '/api/v1/manager/preview')
    await expect(frame.getByRole('columnheader', { name: 'customer_code', exact: true })).toBeVisible()

    await page.locator('.sidebar').getByText(/^(数据检索|Data Retrieval)$/).click()
    await expect(page).toHaveURL(/\/manager\/data-retrieval$/)
    await frame.locator('.search-input input').fill('email')
    const searchResponse = page.waitForResponse(response =>
      new URL(response.url()).pathname === '/api/v1/manager/search' && response.request().method() === 'GET'
    )
    await frame.getByRole('button', { name: /^(搜索|Search)$/ }).click()
    const searchResults = await collectManagerSearchResults(page, frame, searchResponse)
    const expectedLocator = new URL(env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR)
    expectedLocator.searchParams.sort()
    const hits = searchResults.filter(hit => {
      if (!hit.locator) return false
      const locator = new URL(hit.locator)
      locator.searchParams.sort()
      return locator.href === expectedLocator.href
    })
    expect(hits).toHaveLength(1)
    const hit = hits[0]
    expect(hit.engine_id).toBe(Number(expectedLocator.pathname.split('/')[1]))
    const email = hit.field_matches.filter(field => field.name === 'email')
    expect(email).toHaveLength(1)
    expect(email[0].data_type).toBe('string')
    expect(email[0].highlights.name).toBe('<mark>email</mark>')
    const result = frame.locator('.result-item').filter({ hasText: hit.full_name })
    await expect(result).toHaveCount(1)
    const field = result.locator('.field-match').filter({ has: frame.locator('.field-name', { hasText: /^email$/ }) })
    await expect(field.locator('.field-name mark')).toHaveText('email')
    await expect(field.locator('.field-type')).toHaveText('string')
    await result.scrollIntoViewIfNeeded()
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-manager-field-search.png') })
    await result.getByRole('button', { name: /^(定位|Locate)$/ }).click()
    await expect.poll(() => {
      const current = new URL(page.url())
      const locator = current.searchParams.get('locator')
      if (!locator || current.pathname !== '/manager/data-explorer') return false
      const actual = new URL(locator)
      actual.searchParams.sort()
      return actual.href === expectedLocator.href
    }).toBe(true)
    await expect(frame.getByRole('columnheader', { name: 'customer_code', exact: true })).toBeVisible()
    await expect(frame.getByRole('columnheader', { name: 'email', exact: true })).toHaveCount(0)

    await frame.getByRole('button', { name: /导出全部结果|Export All Results/i }).click()
    const dialog = frame.getByRole('dialog', { name: /导出全部结果|Export All Results/i })
    await expect(dialog).toBeVisible()
    await dialog.locator('.el-select__wrapper').click()
    await frame.getByRole('option', { name: 'CSV', exact: true }).click()
    const fileName = `security-export-${env.ADDP_ONLINE_TEST_RUN_ID}`
    await dialog.locator('.el-input input').last().fill(fileName)
    const createdResponse = page.waitForResponse(response =>
      new URL(response.url()).pathname === '/api/v1/manager/exports' && response.request().method() === 'POST'
    )
    const downloaded = page.waitForEvent('download', { timeout: 120_000 })
    await dialog.getByRole('button', { name: /开始导出|Start Export/ }).click()
    const response = await createdResponse
    expect(response.status()).toBe(202)
    expect(response.request().postDataJSON()).toEqual({
      source_item_locator: env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR, format: 'csv', file_name: fileName
    })
    const session = await json(response, 'create export from browser')
    expect(session.transfer_execution_id).toMatch(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/)
    download = await downloaded
    expect(await download.failure()).toBeNull()
    const stream = await download.createReadStream()
    const chunks = []
    for await (const chunk of stream) chunks.push(chunk)
    const rows = JSON.parse(execFileSync('python3', ['-c',
      'import csv, io, json, sys; print(json.dumps(list(csv.DictReader(io.StringIO(sys.stdin.buffer.read().decode("utf-8-sig"))))))'
    ], { env: { PATH: process.env.PATH }, input: Buffer.concat(chunks), encoding: 'utf8' }))
    expect(rows).toHaveLength(5)
    expect(rows.map(row => String(row.id)).sort()).toEqual(['1', '2', '3', '4', '5'])
    for (const row of rows) {
      expect(row).not.toHaveProperty('email')
      expect(row.customer_code).toBeTruthy()
    }
    const ready = await json(await browserAPI.get(`/api/v1/manager/exports/${session.id}`), 'completed export')
    expect(ready.status).toBe('success')
    expect(ready.transfer_execution_id).toBe(session.transfer_execution_id)
    expect(ready.source_item_locator).toBe(env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-manager-export.png') })

    const executionPath = `/api/v1/monitor/executions/by-execution-id/${session.transfer_execution_id}`
    const execution = await json(await browserAPI.get(executionPath), 'Monitor export execution')
    expect(execution.execution_id).toBe(session.transfer_execution_id)
    expect(execution.module).toBe('transfer')
    expect(execution.source).toBe('manager')
    expect(execution.status).toBe('success')
    expect(execution.source_task_id == null).toBe(true)
    expect(String(execution.triggered_by)).toBe(actual.principalID)
    expect(Number(execution.records_read)).toBe(5)
    expect(Number(execution.records_written)).toBe(5)
    await page.goto(`/monitor/executions?execution_id=${session.transfer_execution_id}`)
    const detail = page.frameLocator('iframe[data-testid="module-iframe"]').locator('.execution-detail-content')
    await expect(detail).toBeVisible()
    await expect(detail).toContainText(session.transfer_execution_id)
    await expect(detail.getByText('transfer', { exact: true }).first()).toBeVisible()
    await expect(detail.getByText('manager', { exact: true }).first()).toBeVisible()
    await expect(detail.locator('.el-tag').filter({ hasText: /^(成功|Success)$/ }).first()).toBeVisible()
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-manager-export-monitor.png') })
    expect(failedResponses).toEqual([])
    expect(browserErrors).toEqual([])
    expect(anonymousRefresh401).toBe(1)
    expect(browserSessionRebinds).toBe(16)
    expect(serviceRefusal403).toBe(2)
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'security-manager-export-browser.json'), `${JSON.stringify({
      schema_version: 'addp.security-manager-export-browser/v10', result: 'passed',
      run_id: env.ADDP_ONLINE_TEST_RUN_ID, tenant_id: actual.tenantID,
      execution_id: session.transfer_execution_id, records: rows.length,
      email_field_present: false, non_sensitive_fields_preserved: true,
      same_user_verified: true, initiator_verified: true, taskless_execution: true,
      manager_source_verified: true, monitor_detail_visible: true,
      protected_preview_verified: true, technical_field_search_verified: true,
      search_to_preview_verified: true,
      ...resourceFilters,
      ...developProtection,
      ...additionalProtection,
      ...outputProtection,
      expected_service_refusal_403: serviceRefusal403,
      browser_session_rebound_verified: browserSessionRebinds === 16, resource_permanent_validity_visible: true,
      browser_warning_errors: 0, failed_business_responses: 0, anonymous_refresh_401: anonymousRefresh401
    })}\n`, 'utf8')
  } catch (error) {
    const current = new URL(page.url())
    console.error('Security export route at failure:', JSON.stringify({
      pathname: current.pathname, query_keys: [...current.searchParams.keys()],
      locator_matches_expected: current.searchParams.get('locator') === env.ADDP_ONLINE_SECURITY_EXPORT_LOCATOR
    }))
    throw error
  } finally {
    if (download) await download.delete()
    if (browserAPI) await browserAPI.dispose()
    await api.dispose()
  }
})

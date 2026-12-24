import { expect, request } from '@playwright/test'

export async function checkLabeledCheckbox(checkbox) {
  if (!await checkbox.isChecked()) {
    await checkbox.locator('xpath=ancestor::label[1]').click()
  }
  await expect(checkbox).toBeChecked()
}

export async function json(response, operation) {
  const payload = await response.json()
  if (!response.ok()) {
    throw new Error(`${operation} returned HTTP ${response.status()} (${payload?.error_code || 'unknown'})`)
  }
  return payload
}

export function identity(payload) {
  const assignments = payload?.authorization?.role_assignments
  if (!Array.isArray(assignments)) throw new Error('AuthContext role_assignments must be an array')
  return {
    principalID: String(payload?.principal?.id || ''),
    principalType: payload?.principal?.type,
    tenantID: String(payload?.context?.tenant_id || ''),
    contextType: payload?.context?.type,
    permissions: new Set(assignments.flatMap(assignment => assignment.permissions || []))
  }
}

export async function browserAPIFromResponse(response, gateway, expected, timeout = 30000) {
  expect(response.ok()).toBe(true)
  const authorization = response.request().headers().authorization
  expect(typeof authorization === 'string' && /^Bearer\s+\S+$/.test(authorization)).toBe(true)
  const api = await request.newContext({ baseURL: gateway, timeout, extraHTTPHeaders: { Authorization: authorization } })
  try {
    let contextResponse
    try {
      contextResponse = await api.get('/api/v1/system/auth/context')
    } catch {
      throw new Error('current browser session identity request failed')
    }
    const actual = identity(await json(contextResponse, 'current browser session identity'))
    expect(actual.principalType).toBe('user')
    expect(actual.contextType).toBe('tenant')
    expect(actual.principalID).toBe(expected.principalID)
    expect(actual.tenantID).toBe(expected.tenantID)
    expect([...actual.permissions].sort()).toEqual([...expected.permissions].sort())
    return api
  } catch (error) {
    await api.dispose()
    throw error
  }
}

export async function browserAPIFromNavigation(page, gateway, expected, navigate, matchesResponse) {
  const observed = page.waitForResponse(matchesResponse)
  // A failed navigation must not leave a later response timeout unhandled.
  observed.catch(() => {})
  await navigate()
  return browserAPIFromResponse(await observed, gateway, expected)
}

export function matchesRedirectURL(actual, expected) {
  if (actual.pathname !== expected.pathname) return false
  const actualQuery = new URLSearchParams(actual.search)
  const expectedQuery = new URLSearchParams(expected.search)
  actualQuery.sort()
  expectedQuery.sort()
  return actualQuery.toString() === expectedQuery.toString()
}

export function isAnonymousRefreshConsoleError(message, businessStarted) {
  if (businessStarted || message.type() !== 'error' ||
      message.text() !== 'Failed to load resource: the server responded with a status of 401 (Unauthorized)') return false
  try {
    return new URL(message.location().url).pathname === '/api/v1/system/refresh'
  } catch {
    return false
  }
}

export function isAnonymousRefreshResponse(response, businessStarted) {
  return !businessStarted && response.status() === 401 &&
    response.request().method() === 'POST' &&
    new URL(response.url()).pathname === '/api/v1/system/refresh'
}

export async function login(page, username, password, redirect) {
  const expectedRedirect = new URL(redirect, 'http://addp.invalid')
  let browserAccessToken = ''
  page.on('request', requestEvent => {
    if (!requestEvent.url().endsWith('/api/v1/system/auth/context')) return
    browserAccessToken = (requestEvent.headers().authorization || '').replace(/^Bearer\s+/i, '')
  })

  await page.goto(`/login?redirect=${encodeURIComponent(redirect)}`)
  await page.locator('input[autocomplete="username"]').fill(username)
  await page.locator('input[autocomplete="current-password"]').fill(password)
  await page.locator('button.auth-login-primary').click()
  const contextStep = page.locator('.auth-login-contexts')
  let landing = 'pending'
  await expect.poll(async () => {
    if (await page.locator('input[autocomplete="one-time-code"]').isVisible()) landing = 'mfa'
    else if (matchesRedirectURL(new URL(page.url()), expectedRedirect)) landing = 'redirect'
    else if (await contextStep.isVisible()) landing = 'context'
    return landing
  }, { timeout: 20_000 }).not.toBe('pending')
  if (landing === 'context') await contextStep.locator('button.auth-login-primary').click()
  if (await page.locator('input[autocomplete="one-time-code"]').isVisible().catch(() => false)) {
    throw new Error('the dedicated Online browser user must not require MFA')
  }
  await page.waitForURL(url => matchesRedirectURL(url, expectedRedirect))
  await expect.poll(() => browserAccessToken, { timeout: 20_000 }).not.toBe('')
  return browserAccessToken
}

export function executionItems(payload) {
  if (Array.isArray(payload)) return payload
  if (Array.isArray(payload?.data)) return payload.data
  if (Array.isArray(payload?.items)) return payload.items
  throw new Error('Transfer task executions must be an array')
}

export async function waitForExecution(api, taskID, expectedCount, expectedWritten) {
  let matched = null
  await expect.poll(async () => {
    const payload = await json(
      await api.get(`/api/v1/transfer/task-definitions/${taskID}/executions?page=1&page_size=10`),
      'list Transfer task executions'
    )
    const items = executionItems(payload)
    if (items.length < expectedCount) return `count:${items.length}`
    const latest = items[0]
    if (['failed', 'cancelled', 'timeout'].includes(latest?.status)) {
      throw new Error(`Transfer execution ended with status ${latest.status}`)
    }
    if (latest?.status !== 'success') return `status:${latest?.status || 'missing'}`
    matched = latest
    return Number(latest.records_written)
  }, { timeout: 120_000, intervals: [500, 1000, 2000, 5000] }).toBe(expectedWritten)
  return matched
}

export async function waitForTransferTargetScan(api, execution, engineID) {
  const scan = execution.metadata?.metadata_scan
  expect(scan?.status).toBe('submitted')
  expect(scan.execution_id).toMatch(/^[0-9a-f-]{36}$/)
  expect(scan.execution_id).not.toBe(execution.execution_id)
  await expect.poll(async () => {
    const child = await json(await api.get(`/api/v1/meta/executions/${encodeURIComponent(scan.execution_id)}`), 'read automatic SQL target scan')
    if (['failed', 'cancelled', 'timeout'].includes(child.status)) throw new Error(`Meta scan ended with status ${child.status}`)
    if (child.status === 'success') {
      expect(child).toMatchObject({
        execution_id: scan.execution_id, parent_execution_id: execution.execution_id,
        module: 'meta', task_type: 'scan', source: 'transfer',
        scan_context: { engine_id: engineID, scan_depth: 'deep' }
      })
    }
    return child.status
  }, { timeout: 120_000, intervals: [500, 1000, 2000] }).toBe('success')
}

export async function selectSearchResult(picker, keyword, expectedText) {
  await picker.locator('.picker-search input').fill(keyword)
  const result = picker.locator('button.search-result').filter({ hasText: expectedText }).first()
  await expect(result).toBeVisible()
  await result.click()
}

export function isReadonlyTaskConfigCheckRequest(method, path) {
  if (method === 'POST') return ['/api/v1/transfer/task-config-checks', '/api/v1/system/refresh'].includes(path)
  if (method !== 'GET') return false
  return path.startsWith('/api/v1/system/') || path === '/api/v1/transfer/capabilities' ||
    /^\/api\/v1\/transfer\/task-definitions(?:\/statistics|\/\d+(?:\/executions)?)?$/.test(path) ||
    path === '/api/v1/meta/engines' || /^\/api\/v1\/meta\/resource-tree\/\d+(?:\/(?:node|ancestors|search))?$/.test(path) ||
    /^\/api\/v1\/meta\/items\/\d+(?:\/fields)?$/.test(path)
}

export async function assertCDCTaskMonitoring(page, frame, binding, phase, executionID) {
  const { task_id: taskID, engine_id: engineID } = binding
  const checks = []
  const response = page.waitForResponse(r => new URL(r.url()).pathname === `/api/v1/transfer/task-definitions/${taskID}` && r.request().method() === 'GET')
  await frame.getByRole('button', { name: '刷新', exact: true }).click()
  const task = await json(await response, 'CDC task response')
  expect(task.id).toBe(taskID)
  expect(task.config.source.locator).toBe(`addp://engine/${engineID}/path/public/continuous_source?type=table`)
  expect(task.config.target.parent_locator).toBe(`addp://engine/${engineID}/path/public?type=schema`)
  expect(task.config.target.name).toBe('continuous_cdc_target')
  expect(task.desired_state).toBe(binding.desired_state)
  expect(task.capture.generation).toBe(binding.generation)
  await expect(frame.getByTestId('cdc-task-source')).toContainText('public.continuous_source')
  await expect(frame.getByTestId('cdc-task-target')).toContainText('public.continuous_cdc_target')
  checks.push('task_identity')
  const source = task.capture.postgresql_observation
  expect(source.status).toBe('available')
  expect(Date.parse(source.expires_at)).toBeGreaterThan(Date.now())
  expect(source.slot_active).toBe(true)
  expect(source.risk_state).toBe('reserved')
  await expect(frame.getByTestId('cdc-source-active')).toHaveText('活跃')
  await expect(frame.getByTestId('cdc-source-risk')).toHaveText('WAL 仍在常规保留范围')
  for (const field of ['retained_wal_bytes', 'unacknowledged_wal_bytes', 'safe_wal_size_bytes']) {
    const metric = frame.getByTestId(`cdc-source-${field}`)
    if (source[field] === null) await expect(metric).toHaveText('—')
    else await expect(metric).toHaveAttribute('title', `${source[field]} B`)
  }
  checks.push('task_source_slot_wal')
  const delay = task.capture.delay_observation
  expect(delay.status).toBe('available')
  expect(Date.parse(delay.expires_at)).toBeGreaterThan(Date.now())
  expect(delay.connected).toBe(true)
  if (phase !== 'cdc_initial') expect(typeof delay.delay_seconds).toBe('number')
  await expect(frame.getByTestId('cdc-task-source-delay')).toHaveText(delay.delay_seconds === null ? '—' : delay.delay_seconds.toLocaleString('zh-CN', { maximumFractionDigits: 3 }) + ' s')
  checks.push('task_capture_delay')
  const buffer = task.capture.buffer_observation
  expect(buffer.status).toBe('available')
  expect(Date.parse(buffer.expires_at)).toBeGreaterThan(Date.now())
  expect(buffer.recovery_state).toBe('available')
  for (const field of ['committed_offset', 'latest_offset', 'lag_offsets']) expect(buffer[field]).toBe(binding[field])
  await expect(frame.getByTestId('cdc-buffer-lag_offsets')).toHaveText(binding.lag_offsets)
  await expect(frame.getByTestId('cdc-buffer-committed_offset')).toHaveText(binding.committed_offset)
  await expect(frame.getByTestId('cdc-buffer-latest_offset')).toHaveText(binding.latest_offset)
  checks.push('task_buffer_positions')
  expect(task.last_execution_id).toBe(executionID)
  await expect(frame.getByTestId('cdc-task-progress')).toBeVisible()
  checks.push('execution_binding')
  await expect(frame.getByTestId('cdc-task-chain')).not.toContainText('business-value-sentinel')
  checks.push('no_samples')
  return checks
}

export async function assertCDCTaskHistory(page, frame, binding) {
  const path = `/api/v1/transfer/task-definitions/${binding.task_id}/cdc-metric-history`
  const response = page.waitForResponse(r => r.request().method() === 'GET' && new URL(r.url()).pathname === path)
  await frame.getByRole('button', { name: '刷新', exact: true }).click()
  const value = await json(await response, 'CDC history response')
  expect(value.task_id).toBe(binding.task_id)
  expect(value.generation).toBe(binding.generation)
  expect(value.step_seconds).toBe(60)
  expect(value.points).toHaveLength(60)
  const values = value.points.map(point => {
    const sample = point.buffer_observation
    if (!point.recorded_at || sample?.status !== 'available' || Date.parse(sample.expires_at) <= Date.parse(point.recorded_at)) return null
    return sample.lag_offsets === null ? null : Number(sample.lag_offsets)
  })
  const gap = value.points.findIndex(point => Date.parse(point.timestamp) === Date.parse(binding.gap_timestamp))
  expect(gap).toBeGreaterThan(0)
  expect(value.points[gap].recorded_at).not.toBeNull()
  expect(values[gap]).toBeNull()
  const high = values.findIndex((number, index) => index < gap && number > 256)
  const zero = values.findIndex((number, index) => index > gap && number === 0)
  expect(high).toBeGreaterThanOrEqual(0)
  expect(zero).toBeGreaterThan(gap)
  const chart = frame.getByTestId('cdc-task-history-chart')
  await chart.scrollIntoViewIfNeeded()
  await expect(chart.locator('canvas')).toBeVisible()
  await expect(frame.getByTestId('cdc-task-history-error')).toHaveCount(0)
  await expect(frame.getByTestId('cdc-task-history-precision')).toHaveCount(0)
  // Read the already loaded ECharts module, without exposing a product debug API.
  const rendered = () => chart.evaluate(async (element, indices) => {
    const url = performance.getEntriesByType('resource').find(entry => /\/echarts_core\.js(?:\?|$)/.test(entry.name))?.name
    if (!url) throw new Error('loaded ECharts module missing; resource count=' + performance.getEntriesByType('resource').length)
    const { getInstanceByDom } = await import(url)
    const instance = getInstanceByDom(element)
    if (!instance) return null
    const option = instance.getOption(), series = option.series[0]
    return { type: series.type, connectNulls: series.connectNulls, values: series.data,
      coordinates: indices.map(index => instance.convertToPixel({ seriesIndex: 0 }, [index, series.data[index] ?? 0])),
      gapText: series.tooltip.valueFormatter(null, indices[1]), name: series.name }
  }, [high, gap, zero])
  await expect.poll(async () => (await rendered())?.values).toEqual(values)
  const actual = await rendered()
  expect(actual.type).toBe('line')
  expect(actual.connectNulls).toBe(false)
  expect(actual.gapText).toContain('—')
  const box = await chart.boundingBox()
  for (const [position, index] of [[0, high], [2, zero]]) {
    const [x, y] = actual.coordinates[position]
    expect(Number.isFinite(x) && Number.isFinite(y)).toBe(true)
    await page.mouse.move(box.x + x, box.y + y)
    await expect(chart).toContainText(actual.name + values[index].toLocaleString('zh-CN'))
  }
  await expect(frame.getByTestId('cdc-task-chain')).not.toContainText('business-value-sentinel')
  return ['task_identity', 'history_api_matches_chart', 'history_backlog_growth_then_zero',
    'history_fault_gap_not_connected', 'history_tooltips', 'no_samples']
}

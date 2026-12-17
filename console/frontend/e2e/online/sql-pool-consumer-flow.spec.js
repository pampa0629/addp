import { fixtureEnvironment } from './fixture-control.js'
import { expect, request, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { browserAPIFromResponse, identity, json, login, selectSearchResult } from './transfer-browser-support.js'

const root = resolve(process.cwd(), '../..')
const fixtureOptions = {
  cwd: root, encoding: 'utf8', timeout: 30_000,
  env: fixtureEnvironment('ADDP_ONLINE_TEST', 'ADDP_SQL_POOL_LOCAL_RUN_ID')
}
const setChineseLocale = () => localStorage.setItem('addp-lang', 'zh-cn')
const frameOf = page => page.frameLocator('iframe[data-testid="module-iframe"]')
const previewRoute = sample => `/manager/data-explorer?locator=${encodeURIComponent(sample.locator)}`
const openKey = 'pool_max_open_conns'
const idleKey = 'pool_max_idle_conns'
const validationKey = 'pool_prewarm_validation'
const initialKey = 'pool_initial_conns'
const idleSecondsKey = 'pool_max_idle_seconds'
const lifetimeKey = 'pool_max_lifetime_seconds'
const idleSeconds = 20
const lifetimeSeconds = 30
const managerLifetimeSeconds = 12
const responseTimeout = 30_000
const readers = ['pool_reader', 'pool_reader_next']
const prewarmReader = 'pool_reader_warm'
const phases = ['address', 'account', 'password', 'pool']

function observe(engine, reader) {
  return JSON.parse(execFileSync('python3', ['-m', 'scripts.test.sql-pool-consumer-flow-online', 'observe', '--engine', engine, '--reader', reader],
    fixtureOptions))
}

function poolSnapshot(sample) {
  const state = observe(sample.engine_type, readers[1])
  expect(state.source_identity).toEqual(sample.source_identity)
  return { active_ids: state.active_ids, counts: state.statement_counts }
}

function readingSessions(before, after) {
  return Object.keys(after.counts).filter(id => after.counts[id] > (before.counts[id] ?? 0)).map(Number)
}

async function checkIdentity(token, tenantID, permissions, role) {
  const api = await request.newContext({ baseURL: process.env.GATEWAY_URL, extraHTTPHeaders: { Authorization: `Bearer ${token}` } })
  try {
    const context = await json(await api.get('/api/v1/system/auth/context'), 'pool browser identity')
    const actual = identity(context)
    expect(actual.principalType).toBe('user')
    expect(actual.contextType).toBe('tenant')
    expect(actual.tenantID).toBe(tenantID)
    expect([...actual.permissions].sort()).toEqual(permissions)
    if (role) expect(context.authorization.role_assignments.map(assignment => assignment.role_key)).toEqual([role])
    return actual
  } finally { await api.dispose() }
}

async function readSystemEngine(page, sample, operation) {
  // The details page performs the authenticated read and owns session refresh.
  const path = `/api/v1/system/engines/${sample.engine_id}`
  const frame = frameOf(page)
  const loaded = page.waitForResponse(response => response.ok() && response.request().method() === 'GET'
    && new URL(response.url()).pathname === path, { timeout: responseTimeout })
  loaded.catch(() => {})
  await frame.getByRole('row').filter({ hasText: sample.name }).getByRole('button', { name: '详情', exact: true }).click()
  const engine = await json(await loaded, operation)
  expect(engine.id).toBe(sample.engine_id)
  const dialog = frame.getByRole('dialog', { name: `引擎详情 - ${sample.name}`, exact: true })
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await page.waitForURL(url => url.pathname === '/system/engines')
  await expect(dialog).toBeHidden()
  return engine
}

async function managerPreview(page, sample, navigate) {
  const loaded = page.waitForResponse(response => {
    const url = new URL(response.url())
    return url.pathname === '/api/v1/manager/preview' && url.searchParams.get('locator') === sample.locator
  }, { timeout: responseTimeout })
  const token = await navigate()
  const data = await json(await loaded, 'Manager pool preview')
  expect(data.preview_type).toBe('table')
  expect(data.data.rows).toEqual([{ id: 7, label: sample.sample }])
  const frame = frameOf(page)
  await expect(frame.getByRole('cell', { name: sample.sample, exact: true })).toBeVisible()
  await expect(frame.getByText('共 1 行', { exact: true })).toBeVisible()
  return token
}

function poolQuery(sample, phase) {
  return `SELECT id, label FROM ${sample.namespace}.${sample.table} WHERE id = 7 /* pool ${phase} */`
}

async function developQuery(page, sample, phase, consumer, observeFailure) {
  const engines = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/develop/engines',
    { timeout: responseTimeout })
  await page.goto('/develop/sql?action=create')
  const api = await browserAPIFromResponse(await engines, process.env.GATEWAY_URL, consumer)
  await api.dispose()
  const frame = frameOf(page)
  const selector = frame.locator('.engine-select')
  await expect(selector).not.toBeEmpty()
  if (!(await selector.innerText()).includes(sample.name)) {
    await selector.click()
    await frame.getByRole('option').filter({ hasText: sample.name }).click()
  }
  await expect(selector).toContainText(sample.name)
  await selectSearchResult(frame.locator('.catalog-panel .resource-tree-picker'), sample.table, sample.table)
  const query = poolQuery(sample, phase)
  await page.evaluate(value => navigator.clipboard.writeText(value), query)
  await frame.locator('.monaco-editor').click({ position: { x: 70, y: 20 } })
  await page.keyboard.press('ControlOrMeta+A')
  await page.keyboard.press('ControlOrMeta+V')
  const created = page.waitForResponse(response =>
    new URL(response.url()).pathname === '/api/v1/develop/executions' && response.request().method() === 'POST',
  { timeout: responseTimeout })
  const finished = page.waitForResponse(async response => {
    if (!/^\/api\/v1\/develop\/executions\/[^/]+\/result$/.test(new URL(response.url()).pathname) || !response.ok()) return false
    return ['success', 'failed', 'timeout', 'cancelled'].includes((await response.json()).status)
  }, { timeout: observeFailure ? 155_000 : 120_000 })
  await frame.locator('.toolbar-actions').getByRole('button', { name: /^(执行|Execute)$/ }).click()
  const response = await created
  const body = response.request().postDataJSON()
  expect(body.content.query).toBe(query)
  expect(body.execution_config.engine_id).toBe(sample.engine_id)
  const execution = await json(response, 'Develop pool execution submission')
  if (observeFailure) {
    expect(body.timeout).toBe(120)
    return observeFailure(execution.execution_id, finished, frame)
  }
  const terminal = await finished
  expect(new URL(terminal.url()).pathname).toBe(`/api/v1/develop/executions/${execution.execution_id}/result`)
  const result = await json(terminal, 'Develop pool execution result')
  expect(result.status).toBe('success')
  expect(result.metadata.result.summary.preview_rows).toEqual([{ id: 7, label: sample.sample }])
  const table = frame.locator('.query-result .result-table.el-table')
  await expect(table.locator('.el-table__body-wrapper tr')).toHaveCount(1)
  await expect(table.getByRole('cell', { name: sample.sample, exact: true })).toBeVisible()
  return execution.execution_id
}

async function saveChange(page, sample, phase, credentials) {
  const frame = frameOf(page)
  const path = `/api/v1/system/engines/${sample.engine_id}`
  const row = frame.getByRole('row').filter({ hasText: sample.name })
  const patch = {
    address: { host: 'localhost' },
    account: { user: readers[1], password: credentials.account },
    password: { password: credentials.rotated },
    pool: { [idleKey]: 0 },
    concurrent: { [idleKey]: 1 },
    saturation: { [openKey]: 1 },
    idle_expiry: { [idleSecondsKey]: idleSeconds },
    lifetime_expiry: { [lifetimeKey]: lifetimeSeconds },
    manager_lifetime_expiry: { [lifetimeKey]: managerLifetimeSeconds },
    prewarm_reader: { user: prewarmReader, password: credentials.warm },
    prewarm_enable: { [validationKey]: 'select_1', [initialKey]: 2, [idleKey]: 2 },
    prewarm_reset: { [validationKey]: 'ping', user: readers[0], password: credentials.initial, [initialKey]: 0, [idleKey]: 1 },
  }[phase]
  const before = await readSystemEngine(page, sample, 'System config before edit')
  const durationKey = { idle_expiry: idleSecondsKey, lifetime_expiry: lifetimeKey, manager_lifetime_expiry: lifetimeKey }[phase]
  const open = durationKey ? 1 : 2
  const beforeIdle = { concurrent: 0, prewarm_reset: 2 }[phase] ?? 1
  expect(before.connection_info).toMatchObject({ database: 'pool_fixture', [openKey]: open, [idleKey]: beforeIdle })
  if (phase === 'idle_expiry') expect(before.connection_info[idleSecondsKey]).toBe(0)
  if (phase === 'lifetime_expiry') expect(before.connection_info).toMatchObject({ [idleSecondsKey]: idleSeconds, [lifetimeKey]: 3600 })
  if (phase === 'manager_lifetime_expiry') expect(before.connection_info).toMatchObject({ [idleSecondsKey]: idleSeconds, [lifetimeKey]: lifetimeSeconds })
  await row.getByRole('button', { name: '编辑', exact: true }).click({ timeout: responseTimeout })
  const dialog = frame.getByRole('dialog', { name: '编辑引擎', exact: true })
  for (const [key, value] of Object.entries(patch)) {
    const label = { host: '主机地址', user: '用户名', password: '密码', [idleKey]: '最大空闲连接数',
      [openKey]: '最大连接数', [idleSecondsKey]: '最长空闲时间（秒）', [lifetimeKey]: '最长连接寿命（秒）',
      [initialKey]: '初始连接数', [validationKey]: '预热验证方式' }[key]
    const item = dialog.locator('.el-form-item').filter({ hasText: label })
    if (key === validationKey) {
      await item.locator('.el-select__wrapper').click({ timeout: responseTimeout })
      await frame.getByRole('option', { name: value === 'select_1' ? 'SELECT 1' : '驱动探活', exact: true }).click({ timeout: responseTimeout })
      continue
    }
    const input = [idleKey, openKey, idleSecondsKey, lifetimeKey, initialKey].includes(key) ? item.getByRole('spinbutton') : item.locator('input')
    if (key === 'password') {
      try { await input.fill(value) } catch { throw new Error('System sensitive input was unavailable') }
    } else {
      await input.fill(String(value))
    }
    await input.press('Tab')
  }
  const saved = page.waitForResponse(response => new URL(response.url()).pathname === path && response.request().method() === 'PUT',
    { timeout: responseTimeout })
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  if (phase === 'address') {
    const confirmation = frame.locator('.el-message-box').filter({ hasText: '确认引擎地址变更' })
    await expect(confirmation).toBeVisible()
    await confirmation.getByRole('button', { name: '保存', exact: true }).click()
  }
  const response = await saved
  const body = response.request().postDataJSON()
  expect(body.version).toBe(before.version)
  expect(Boolean(body.confirm_same_engine)).toBe(phase === 'address')
  for (const [key, value] of Object.entries(patch)) {
    // A failing assertion must never print a database password.
    expect(body.connection_info[key] === value, `System submitted ${phase} field ${key}`).toBe(true)
  }
  const receipt = await json(response, 'System config save')
  expect(receipt.version).toBeGreaterThan(before.version)
  await expect(dialog).toBeHidden()
  const after = await readSystemEngine(page, sample, 'System config readback')
  expect(after.version).toBe(receipt.version)
  expect(after.connection_info.database).toBe('pool_fixture')
  expect(after.connection_info.port).toBe(before.connection_info.port)
  expect(after.connection_info[openKey]).toBe(phase === 'saturation' ? 1 : open)
  for (const [key, value] of Object.entries(patch)) {
    expect(key === 'password' ? after.connection_info[key] !== value : after.connection_info[key] === value,
      `System readback ${phase} field ${key}`).toBe(true)
  }
  const online = await connectionObservation(page, sample, true, credentials)
  expect(online.engine_version).toBe(after.version)
  if (phase.startsWith('prewarm_')) {
    return { version: after.version, initial: after.connection_info[initialKey] ?? 0,
      idle: after.connection_info[idleKey], reader: after.connection_info.user }
  }
  if (durationKey) {
    const { [durationKey]: previous, ...previousSettings } = before.connection_info
    const { [durationKey]: configured, ...configuredSettings } = after.connection_info
    const keys = [...new Set([...Object.keys(previousSettings), ...Object.keys(configuredSettings)])]
    expect(keys.every(key => JSON.stringify(previousSettings[key]) === JSON.stringify(configuredSettings[key])),
      `Only ${durationKey} may change`).toBe(true)
    const versionsAndLimits = { before_version: before.version, after_version: after.version,
      max_open: after.connection_info[openKey], max_idle: after.connection_info[idleKey] }
    if (phase === 'idle_expiry') return { ...versionsAndLimits, before_idle_seconds: previous, idle_seconds: configured }
    return { ...versionsAndLimits, before_lifetime_seconds: previous, lifetime_seconds: configured,
      idle_seconds: after.connection_info[idleSecondsKey] }
  }
  return {
    before_version: before.version, after_version: after.version, phase,
    changed_fields: Object.keys(patch).sort(), same_engine_confirmed: phase === 'address',
    host: after.connection_info.host, database: after.connection_info.database,
    reader: after.connection_info.user, max_open: after.connection_info[openKey],
    max_idle: after.connection_info[idleKey], connection_online: true,
  }
}

async function idleWarmPool(sample, priorCounts) {
  let before
  await expect.poll(() => {
    before = observe(sample.engine_type, prewarmReader)
    return { sessions: before.active_ids.length, idle: before.idle_ids.length, validated: before.validated_idle_ids.length }
  }, { timeout: 65_000, intervals: [1000] }).toEqual({ sessions: 2, idle: 2, validated: 2 })
  expect(before.source_identity).toEqual(sample.source_identity)
  expect(before.active_ids).toEqual(before.idle_ids)
  expect(before.statement_counts).toEqual(priorCounts)
  return before
}

async function coldStartPreviews(page, operatorPage, samples) {
  const requests = new Map()
  const count = request => {
    const url = new URL(request.url())
    if (url.pathname === '/api/v1/manager/preview') {
      const locator = url.searchParams.get('locator')
      requests.set(locator, (requests.get(locator) ?? 0) + 1)
    }
  }
  page.on('request', count)
  const proofs = {}
  try {
    for (const sample of samples) {
      const engine = await readSystemEngine(operatorPage, sample, 'Saved settings on Manager startup')
      expect(engine.connection_info).toMatchObject({ user: prewarmReader, [initialKey]: 2, [idleKey]: 2, [validationKey]: 'select_1' })
      const before = await idleWarmPool(sample, {})
      proofs[sample.engine_type] = { before, version: engine.version }
    }
    expect(requests.size).toBe(0)
    for (const sample of samples) {
      const proof = proofs[sample.engine_type]
      proof.requests_before = requests.get(sample.locator) ?? 0
      await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
      proof.after = observe(sample.engine_type, prewarmReader)
      proof.rows = 1
      proof.requests_after = requests.get(sample.locator)
      expect(proof.requests_after).toBe(1)
      const reads = Object.keys(proof.after.statement_counts).map(Number)
      expect(reads.length).toBeGreaterThan(0)
      expect(reads.every(id => proof.before.idle_ids.includes(id))).toBe(true)
      await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${sample.engine_type}-manager-cold-start.png`) })
    }
    return proofs
  } finally {
    page.off('request', count)
  }
}

async function managerCapacity(page, sample, warm) {
  const engine = sample.engine_type
  // Separate Chromium caches let identical preview GETs reach Manager concurrently.
  const contexts = await Promise.all(Array.from({ length: 4 }, () =>
    page.context().browser().newContext({ baseURL: process.env.CONSOLE_URL })))
  const pages = await Promise.all(contexts.map(async context => {
    await context.addInitScript(setChineseLocale)
    return context.newPage()
  }))
  const sent = pages.map(() => 0)
  const rows = pages.map(() => 0)
  const snapshots = []
  const workers = []
  let acquired, released
  try {
    for (const worker of pages) {
      await login(worker, process.env.ADDP_ONLINE_TEST_USER_USERNAME, process.env.ADDP_ONLINE_TEST_USER_PASSWORD, '/')
    }
    acquired = barrierAction(engine, 'acquire', 'capacity')
    for (const [index, worker] of pages.entries()) {
      worker.on('request', req => {
        const url = new URL(req.url())
        if (url.pathname === '/api/v1/manager/preview' && url.searchParams.get('locator') === sample.locator) sent[index]++
      })
      const run = async () => {
        for (let round = 0; round < 4; round++) {
          await managerPreview(worker, sample, () => worker.goto(previewRoute(sample)))
          rows[index]++
        }
      }
      const pending = run()
      pending.catch(() => {})
      workers.push(pending)
    }
    await expect.poll(() => [...sent], { timeout: 15_000 }).toEqual([1, 1, 1, 1])
    await waitForNativeReaders(engine, 'capacity', ['native', 'native'])
    const start = performance.now()
    for (let i = 0; i < 4; i++) {
      if (i) await new Promise(resolve => setTimeout(resolve, 1500))
      const lock = barrierAction(engine, 'observe', 'capacity')
      const state = observe(engine, prewarmReader)
      expect(lock.waiters.map(w => w.id)).toEqual(warm.idle_ids)
      expect(state.active_ids).toEqual(warm.idle_ids)
      expect(sent).toEqual([1, 1, 1, 1])
      expect(rows).toEqual([0, 0, 0, 0])
      snapshots.push({ elapsed_ms: Math.round(performance.now() - start), lock, active_ids: state.active_ids,
        sent: [...sent], rows: [...rows] })
    }
    released = barrierAction(engine, 'release', 'capacity')
    await Promise.all(workers)
    expect(sent).toEqual([4, 4, 4, 4])
    await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
    const final = observe(engine, prewarmReader)
    return { acquired, snapshots, released, sent, rows, recovery_rows: 1, final }
  } finally {
    try {
      if (acquired && !released) barrierAction(engine, 'release', 'capacity')
    } finally {
      await Promise.all(contexts.map(context => context.close()))
      await Promise.allSettled(workers)
    }
  }
}

async function managerPrewarm(page, operatorPage, sample, credentials, priorCounts) {
  const source = sample.source_identity
  let requests = 0
  const countPreview = request => {
    const url = new URL(request.url())
    if (url.pathname === '/api/v1/manager/preview' && url.searchParams.get('locator') === sample.locator) requests++
  }
  page.on('request', countPreview)
  try {
    const disabled = await saveChange(operatorPage, sample, 'prewarm_reader', credentials)
    expect(disabled).toMatchObject({ initial: 0, idle: 1, reader: prewarmReader })
    let cold
    await expect.poll(() => {
      cold = observe(sample.engine_type, prewarmReader)
      return cold.active_ids
    }, { timeout: 45_000 }).toEqual([])
    expect(cold.source_identity).toEqual(source)
    expect(cold.statement_counts).toEqual(priorCounts)
    const enabled = await saveChange(operatorPage, sample, 'prewarm_enable', credentials)
    expect(enabled).toMatchObject({ initial: 2, idle: 2, reader: prewarmReader })
    const before = await idleWarmPool(sample, priorCounts)
    const requestsBefore = requests
    expect(requestsBefore).toBe(0)
    await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
    const after = observe(sample.engine_type, prewarmReader)
    const reused = readingSessions({ counts: before.statement_counts }, { counts: after.statement_counts })
    expect(reused.length).toBeGreaterThan(0)
    expect(reused.every(id => before.idle_ids.includes(id))).toBe(true)
    expect(after.source_identity).toEqual(source)
    expect(requests).toBe(1)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${sample.engine_type}-manager-prewarm.png`) })
    const firstRequests = requests
    const capacity = await managerCapacity(page, sample, before)
    const reset = await saveChange(operatorPage, sample, 'prewarm_reset', credentials)
    expect(reset).toMatchObject({ initial: 0, idle: 1, reader: readers[0] })
    return { disabled, enabled, reset, cold, before, after, reused, rows: 1, requests_before: requestsBefore, requests_after: firstRequests, capacity }
  } finally {
    page.off('request', countPreview)
  }
}

function baseline(engine, reader, start, source) {
  const state = observe(engine, reader)
  expect(state.source_identity).toEqual(source)
  const ids = state.statement_ids.filter(id => !start.statement_ids.includes(id))
  expect(ids.some(id => state.active_ids.includes(id)), JSON.stringify({ engine, reader, start, state })).toBe(true)
  return { state, ids: ids.filter(id => state.active_ids.includes(id)) }
}

async function replacement(engine, reader, start, oldReader, oldIDs, idle, source) {
  let proof
  await expect.poll(() => {
    const state = observe(engine, reader)
    const old = oldReader === reader ? state : observe(engine, oldReader)
    expect(state.source_identity).toEqual(source)
    expect(old.source_identity).toEqual(source)
    const newIDs = state.statement_ids.filter(id => !start.statement_ids.includes(id))
    proof = { old_ids: oldIDs, new_ids: newIDs, old_active_after: old.active_ids,
      active_after: state.active_ids, old_reader: oldReader, reader }
    return newIDs.length > 0 && !oldIDs.some(id => old.active_ids.includes(id))
      && (idle === 0 ? !newIDs.some(id => state.active_ids.includes(id)) : newIDs.every(id => state.active_ids.includes(id)))
  }, { timeout: 15_000 }).toBe(true)
  return proof
}

async function connectionObservation(page, sample, available, credentials) {
  const frame = frameOf(page)
  const path = `/api/v1/system/engines/${sample.engine_id}`
  const before = await readSystemEngine(page, sample, 'System observation baseline')
  const tested = page.waitForResponse(response => new URL(response.url()).pathname === `${path}/test`
    && response.request().method() === 'POST', { timeout: responseTimeout })
  await frame.getByRole('row').filter({ hasText: sample.name }).getByRole('button', { name: '测试', exact: true }).click()
  const result = await json(await tested, 'System current connection observation')
  expect(result.success).toBe(available)
  for (const secret of Object.values(credentials)) {
    expect(JSON.stringify(result).includes(secret), 'connection observation must not expose credentials').toBe(false)
  }
  const after = await readSystemEngine(page, sample, 'System observation readback')
  expect(after.connection_status).toBe(available ? 'online' : 'offline')
  expect(after.version).toBe(before.version)
  return { engine_version: after.version, connection_status: after.connection_status, probe_success: result.success }
}

function faultAction(engine, restore) {
  return JSON.parse(execFileSync('python3', ['-m', 'scripts.test.sql-pool-consumer-flow-online',
    restore ? 'restore-password' : 'invalidate-password', '--engine', engine],
  fixtureOptions))
}

async function credentialRecovery(page, operatorPage, sample, consumer, credentials, lastChange) {
  const engine = sample.engine_type
  const reader = readers[1]
  const source = sample.source_identity
  const before = observe(engine, reader)
  await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
  const warm = await replacement(engine, reader, before, reader, lastChange.consumers.manager.new_ids, 0, source)
  const beforeFailure = observe(engine, reader)
  const requests = { preview: 0, execution: 0 }
  const watchRequest = outgoing => {
    const path = new URL(outgoing.url()).pathname
    if (path === '/api/v1/manager/preview') requests.preview++
    if (path === '/api/v1/develop/executions' && outgoing.method() === 'POST') requests.execution++
  }
  page.on('request', watchRequest)
  let api
  try {
    const invalidated = faultAction(engine, false)
    expect(invalidated.source_identity).toEqual(source)
    expect(invalidated.configured_password_accepted).toBe(false)
    const offline = await connectionObservation(operatorPage, sample, false, credentials)
    expect(offline.engine_version).toBe(lastChange.after_version)
    const frame = frameOf(page)
    const notice = frame.locator('.engine-unavailable-panel')
    await expect(notice).toBeVisible({ timeout: 45_000 })
    await expect(notice).toContainText('引擎当前不可用')
    await expect(notice).toContainText('离线')
    await expect(notice).toContainText(sample.name)
    await expect(frame.getByRole('cell', { name: sample.sample, exact: true })).toHaveCount(0)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-credentials-manager-offline.png`) })
    const managerUnavailable = { notice_visible: true, stale_rows_visible: false, preview_requests: requests.preview }
    expect(managerUnavailable.preview_requests).toBe(0)

    const listed = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/develop/engines',
      { timeout: responseTimeout })
    await page.goto('/develop/sql?action=create')
    const listing = await listed
    const descriptors = await json(listing, 'Develop offline selection')
    expect(descriptors.find(item => item.id === sample.engine_id)?.connection_status).toBe('offline')
    api = await browserAPIFromResponse(listing, process.env.GATEWAY_URL, consumer)
    const readCheck = await api.post('/api/v1/system/engine-access/read-observations/current-source', { data: { targets: [sample.read_target] } })
    expect(readCheck.status()).toBe(200)
    const selector = frameOf(page).locator('.engine-select')
    await selector.click()
    const option = frameOf(page).getByRole('option').filter({ hasText: sample.name })
    await expect(option).toContainText('离线')
    await expect(option).toHaveAttribute('aria-disabled', 'true')
    expect(requests.execution).toBe(0)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-credentials-develop-offline.png`) })
    const developUnavailable = { engine_id: sample.engine_id, connection_status: 'offline', disabled: true,
      submitted_executions: requests.execution, source_read_status: readCheck.status() }
    const failed = observe(engine, reader)
    expect(failed.source_identity).toEqual(source)
    const failedReads = failed.statement_ids.filter(id => !beforeFailure.statement_ids.includes(id))
    expect(failedReads).toEqual([])
    page.off('request', watchRequest)

    const restored = faultAction(engine, true)
    expect(restored.source_identity).toEqual(source)
    expect(restored.configured_password_accepted).toBe(true)
    const online = await connectionObservation(operatorPage, sample, true, credentials)
    expect(online.engine_version).toBe(offline.engine_version)
    const restoredRead = await api.post('/api/v1/system/engine-access/read-observations/current-source', { data: { targets: [sample.read_target] } })
    expect(restoredRead.status()).toBe(200)
    const restoredStart = observe(engine, reader)
    await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
    const manager = await replacement(engine, reader, restoredStart, reader, warm.new_ids, 0, source)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-credentials-manager-restored.png`) })
    const beforeQuery = observe(engine, reader)
    const execution = await developQuery(page, sample, 'restored', consumer)
    const develop = await replacement(engine, reader, beforeQuery, reader, lastChange.consumers.develop.new_ids, 0, source)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-credentials-develop-restored.png`) })
    return { source_identity: source, invalidated, offline, manager_unavailable: managerUnavailable,
      develop_unavailable: developUnavailable, failed_read_ids: failedReads, restored, online,
      restored_read_status: restoredRead.status(), consumers: {
        manager: { before_ids: warm.new_ids, new_ids: manager.new_ids, active_after: manager.active_after, rows: 1 },
        develop: { new_ids: develop.new_ids, active_after: develop.active_after, rows: 1,
          previous_execution_id: lastChange.consumers.develop.execution_ids[1], execution_id: execution },
      } }
  } finally {
    page.off('request', watchRequest)
    if (api) await api.dispose()
  }
}

function barrierAction(engine, operation, purpose = 'concurrency') {
  return JSON.parse(execFileSync('python3', ['-m', 'scripts.test.sql-pool-consumer-flow-online',
    'barrier', '--engine', engine, '--barrier-operation', operation, '--barrier-purpose', purpose],
  fixtureOptions))
}

async function concurrentUpdate(page, operatorPage, sample, consumer, credentials) {
  const engine = sample.engine_type
  const before = observe(engine, readers[1])
  const secondPage = await page.context().newPage()
  const pending = []
  let released, oldBlocked, bothBlocked
  const acquired = barrierAction(engine, 'acquire')
  try {
    pending.push(developQuery(page, sample, 'concurrent_old', consumer))
    // Retain failures for the final await while the native barrier is inspected.
    pending.at(-1).catch(() => {})
    await expect.poll(() => {
      oldBlocked = barrierAction(engine, 'observe')
      return oldBlocked.held && oldBlocked.waiters.length === 1 && oldBlocked.waiters[0].phase === 'old'
    }, { timeout: 15_000 }).toBe(true)
    const version = await saveChange(operatorPage, sample, 'concurrent', credentials)
    pending.push(developQuery(secondPage, sample, 'concurrent_new', consumer))
    pending.at(-1).catch(() => {})
    await expect.poll(() => {
      bothBlocked = barrierAction(engine, 'observe')
      return bothBlocked.held && bothBlocked.waiters.length === 2
        && ['new', 'old'].every(phase => bothBlocked.waiters.some(waiter => waiter.phase === phase))
        && bothBlocked.waiters.some(waiter => waiter.id === oldBlocked.waiters[0].id && waiter.phase === 'old')
    }, { timeout: 15_000 }).toBe(true)
    released = barrierAction(engine, 'release')
    expect(released.held).toBe(false)
    const [oldExecution, newExecution] = await Promise.all(pending)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-concurrent-old-completed.png`) })
    await secondPage.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-concurrent-new-completed.png`) })
    const oldID = oldBlocked.waiters[0].id
    const newID = bothBlocked.waiters.find(waiter => waiter.phase === 'new').id
    const queryState = observe(engine, readers[1])
    expect(queryState.statement_ids).toEqual(expect.arrayContaining([oldID, newID]))
    expect(queryState.active_ids).not.toContain(oldID)
    expect(queryState.active_ids).toContain(newID)
    expect(queryState.source_identity).toEqual(sample.source_identity)
    await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
    const manager = await replacement(engine, readers[1], queryState, readers[1], before.statement_ids, 1, sample.source_identity)
    expect(manager.new_ids).not.toContain(oldID)
    expect(manager.new_ids).not.toContain(newID)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-concurrent-manager-completed.png`) })
    return { acquired, old_blocked: oldBlocked, both_blocked: bothBlocked, released, configuration: version,
      source_identity: sample.source_identity, old_execution_id: oldExecution, new_execution_id: newExecution,
      old_id: oldID, new_id: newID, query_active_after: queryState.active_ids,
      manager_new_ids: manager.new_ids, manager_active_after: manager.active_after, rows: { old: 1, new: 1, manager: 1 } }
  } finally {
    if (!released) barrierAction(engine, 'release')
    await Promise.allSettled(pending)
    await secondPage.close()
  }
}

async function waitForNativeReaders(engine, purpose, phases) {
  let snapshot
  await expect.poll(() => {
    snapshot = barrierAction(engine, 'observe', purpose)
    return snapshot.held ? snapshot.waiters.map(waiter => waiter.phase).sort() : []
  }, { timeout: 15_000 }).toEqual(phases)
  return snapshot
}

async function developTimeout(page, sample, phase, consumer, observeNative) {
  return developQuery(page, sample, phase, consumer, async (id, terminal, frame) => {
    const started = Date.now()
    const during = await observeNative()
    const response = await terminal
    expect(new URL(response.url()).pathname).toBe(`/api/v1/develop/executions/${id}/result`)
    const result = await json(response, 'Develop timeout result')
    expect(['timeout', 'failed']).toContain(result.status)
    const diagnostic = result.error_details?.diagnostic
    expect(diagnostic?.stage).toBe('execution')
    expect(diagnostic.reason).toBe(phase === 'saturation_queued' ? 'connection_acquisition_timeout' : 'sql_execution_timeout')
    const panel = frame.locator('.query-result .execution-failure')
    await expect(panel).toBeVisible()
    const heading = panel.locator('h4')
    await expect(heading).toContainText(phase === 'saturation_queued' ? '获取数据库连接超时' : '数据库 SQL 执行超时')
    await expect(panel).toContainText(id)
    await expect(frame.locator('.query-result .result-table')).toHaveCount(0)
    return { execution_id: id, status: result.status, reason: diagnostic.reason,
      elapsed_ms: Date.now() - started, during, heading: await heading.innerText() }
  })
}

async function managerTimeout(page, sample, phase, observeAtResponse) {
  const acquisition = phase === 'queued'
  const expectedCode = acquisition ? 'preview_connection_acquisition_timeout' : 'preview_sql_execution_timeout'
  const expectedText = acquisition ? '获取数据库连接超时' : '数据库 SQL 执行超时'
  let started
  const request = page.waitForRequest(req => {
    const url = new URL(req.url())
    if (url.pathname !== '/api/v1/manager/preview' || url.searchParams.get('locator') !== sample.locator) return false
    started = Date.now()
    return true
  }, { timeout: responseTimeout })
  await page.goto(previewRoute(sample))
  const submitted = await request
  const frame = frameOf(page)
  const panel = frame.getByTestId('preview-failure')
  await expect(panel).toBeVisible({ timeout: 75_000 })
  await expect(frame.getByRole('cell', { name: sample.sample, exact: true })).toHaveCount(0)
  const response = await submitted.response()
  expect(response?.status()).toBe(504)
  const body = await response.json()
  expect(body.error_code).toBe(expectedCode)
  await expect(panel).toContainText(expectedText)
  await expect(frame.locator('.el-message--error')).toHaveCount(0)
  const proof = { elapsed_ms: Date.now() - started, http_status: response.status(), code: body.error_code,
    heading: await panel.locator('.el-empty__description').innerText() }
  if (observeAtResponse) proof.during = observeAtResponse()
  await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${sample.engine_type}-saturation-manager-${phase}.png`) })
  return proof
}

async function saturationProbe(page, sample, consumer, credentials, configuration) {
  const engine = sample.engine_type
  const managerPage = await page.context().newPage()
  // Chromium serializes identical GETs while a response is pending in one
  // browser cache. The same user signs in separately so each isolated cache
  // rotates its own refresh cookie through the normal Console flow.
  const waitingContext = await page.context().browser().newContext({ baseURL: process.env.CONSOLE_URL })
  await waitingContext.addInitScript(setChineseLocale)
  const waitingPage = await waitingContext.newPage()
  const gateFile = name => resolve(process.env.ADDP_POOL_META_GATE, name)
  const target = `${sample.engine_id}\n${sample.namespace}.${sample.table}`
  const pending = []
  let api, queue, released
  try {
    const permissions = [...consumer.permissions].sort()
    const token = await login(waitingPage, process.env.ADDP_ONLINE_TEST_USER_USERNAME,
      process.env.ADDP_ONLINE_TEST_USER_PASSWORD, '/manager/data-explorer')
    const waitingUser = await checkIdentity(token, consumer.tenantID, permissions)
    expect(waitingUser.principalID).toBe(consumer.principalID)
    // The existing fixture API token belongs to the same ordinary user and
    // outlives the intentional waits. Page assertions use browser login.
    const fixtureToken = process.env.ADDP_ONLINE_TEST_USER_ACCESS_TOKEN
    const fixtureIdentity = await checkIdentity(fixtureToken, consumer.tenantID, permissions)
    expect(fixtureIdentity.principalID).toBe(consumer.principalID)
    api = await request.newContext({ baseURL: process.env.GATEWAY_URL, extraHTTPHeaders: { Authorization: `Bearer ${fixtureToken}` } })
    for (const name of ['forwarded', 'released']) rmSync(gateFile(name), { force: true })
    writeFileSync(gateFile('target.tmp'), target)
    renameSync(gateFile('target.tmp'), gateFile('armed'))
    const waiting = managerTimeout(waitingPage, sample, 'queued', () => barrierAction(engine, 'observe', 'queue'))
    pending.push(waiting)
    waiting.catch(() => {})
    await expect.poll(() => existsSync(gateFile('held')), { timeout: 15_000 }).toBe(true)
    expect(readFileSync(gateFile('held'), 'utf8')).toBe(target)
    queue = barrierAction(engine, 'acquire', 'queue')
    const queryHolder = await json(await api.post('/api/v1/develop/executions', { data: {
      dev_type: 'query', trigger_type: 'manual', timeout: 200,
      content: { query: poolQuery(sample, 'saturation_holder'), query_type: 'sql', target_locator: sample.locator },
      execution_config: { engine_id: sample.engine_id },
    } }), 'Develop saturation holder')
    await waitForNativeReaders(engine, 'queue', ['holder'])
    // Leave time to capture the older request's 504 with the younger reader still blocked.
    await new Promise(resolve => setTimeout(resolve, 8_000))
    const managerRead = managerTimeout(managerPage, sample, 'native')
    pending.push(managerRead)
    managerRead.catch(() => {})
    const holders = await waitForNativeReaders(engine, 'queue', ['holder', 'manager'])
    writeFileSync(gateFile('released'), '')
    const [managerQueued, managerNative, queued] = await Promise.all([
      waiting,
      managerRead,
      developTimeout(page, sample, 'saturation_queued', consumer, () => waitForNativeReaders(engine, 'queue', ['holder', 'manager'])),
    ])
    expect(readFileSync(gateFile('forwarded'), 'utf8')).toBe(target)
    expect(managerQueued.during).toEqual(holders)
    expect(queued.execution_id).not.toBe(queryHolder.execution_id)
    const queueTerminal = barrierAction(engine, 'observe', 'queue')
    expect(queueTerminal.held).toBe(true)
    expect(queueTerminal.holder_id).toBe(queue.holder_id)
    expect(queueTerminal.waiters).toEqual(holders.waiters.filter(waiter => waiter.phase === 'holder'))
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-saturation-develop.png`) })
    const descriptors = await json(await api.get('/api/v1/develop/engines'), 'saturated engine status')
    const engineStatus = descriptors.find(item => item.id === sample.engine_id)?.connection_status
    expect(engineStatus).toBe('online')
    released = barrierAction(engine, 'release', 'queue')
    await expect.poll(async () => {
      const result = await json(await api.get(`/api/v1/develop/executions/${queryHolder.execution_id}/result`), 'Develop saturation holder recovered')
      return result.status
    }, { timeout: 20_000 }).toBe('success')

    barrierAction(engine, 'acquire', 'native')
    let native
    try {
      native = await developTimeout(page, sample, 'saturation_native', consumer,
        () => waitForNativeReaders(engine, 'native', ['native']))
      await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-saturation-native.png`) })
    } finally {
      barrierAction(engine, 'release', 'native')
    }
    const recoveredExecution = await developQuery(page, sample, 'saturation_recovered', consumer)
    await managerPreview(waitingPage, sample, () => waitingPage.goto(previewRoute(sample)))
    const proof = { configuration, queue, holders, queue_terminal: queueTerminal, released, queued,
      native, manager_native: managerNative, manager_queued: managerQueued, engine_status: engineStatus,
      holder_execution_id: queryHolder.execution_id, recovered_execution_id: recoveredExecution, recovered_manager_rows: 1 }
    for (const secret of Object.values(credentials)) {
      expect(JSON.stringify(proof).includes(secret), 'pool diagnostic must not expose credentials').toBe(false)
    }
    return proof
  } finally {
    try {
      writeFileSync(gateFile('released'), '')
      if (queue && !released) barrierAction(engine, 'release', 'queue')
    } finally {
      if (api) await api.dispose()
      await Promise.allSettled(pending)
      await waitingContext.close()
      await managerPage.close()
    }
  }
}

const localRun = process.env.ADDP_SQL_POOL_LOCAL_RUN_ID

async function idleExpiry(page, operatorPage, sample, consumer, credentials) {
  const configuration = await saveChange(operatorPage, sample, 'idle_expiry', credentials)
  const consumers = {}
  for (const owner of ['manager', 'develop']) {
    const executions = []
    const readSample = async step => {
      if (owner === 'manager') {
        await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
      } else {
        executions.push(await developQuery(page, sample, `idle_${step}`, consumer))
      }
    }
    const snapshot = () => poolSnapshot(sample)
    const before = snapshot()
    await readSample('first')
    const first = snapshot()
    const firstIDs = readingSessions(before, first)
    expect(firstIDs).toHaveLength(1)
    const [oldID] = firstIDs
    expect(first.active_ids).toContain(oldID)
    const reuseStart = performance.now()
    await readSample('repeat')
    const repeated = snapshot()
    const reuseMs = Math.round(performance.now() - reuseStart)
    expect(readingSessions(first, repeated)).toEqual([oldID])
    expect(repeated.active_ids).toContain(oldID)
    expect(reuseMs).toBeLessThan(idleSeconds * 1000)

    const idleStart = performance.now()
    let expired, expiredMs
    await expect.poll(() => {
      expired = snapshot()
      expiredMs = Math.round(performance.now() - idleStart)
      expect(expired.counts).toEqual(repeated.counts)
      return expired.active_ids.includes(oldID)
    }, { timeout: 40_000, intervals: [1000] }).toBe(false)
    // The browser response and first observation follow the native release.
    expect(expiredMs).toBeGreaterThanOrEqual((idleSeconds - 5) * 1000)

    await readSample('recovered')
    const recovered = snapshot()
    const newIDs = readingSessions(expired, recovered)
    expect(newIDs).toHaveLength(1)
    const [newID] = newIDs
    expect(newID).not.toBe(oldID)
    expect(recovered.active_ids).toContain(newID)
    expect(recovered.active_ids).not.toContain(oldID)
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${sample.engine_type}-idle-${owner}-recovered.png`) })
    consumers[owner] = { old_id: oldID, new_id: newID, reuse_ms: reuseMs, expired_ms: expiredMs,
      before, first, repeated, expired, recovered, executions }
  }
  const engine = await readSystemEngine(operatorPage, sample, 'System settings after idle eviction')
  expect(engine.version).toBe(configuration.after_version)
  expect(engine.connection_info).toMatchObject({ [openKey]: 1, [idleKey]: 1, [idleSecondsKey]: idleSeconds })
  return { configuration, final_version: engine.version, consumers }
}

async function lifetimeExpiry(page, operatorPage, sample, consumer, credentials) {
  const configuration = await saveChange(operatorPage, sample, 'lifetime_expiry', credentials)
  const consumers = {}
  for (const owner of ['manager', 'develop']) {
    const before = poolSnapshot(sample)
    const reads = []
    const started = performance.now()
    const elapsed = () => Math.round(performance.now() - started)
    while (elapsed() < (lifetimeSeconds + idleSeconds) * 1000) {
      const startMs = elapsed()
      let execution = null
      if (owner === 'manager') {
        await managerPreview(page, sample, () => page.goto(previewRoute(sample)))
      } else {
        execution = await developQuery(page, sample, `lifetime_${reads.length}`, consumer)
      }
      const snapshot = poolSnapshot(sample)
      const changed = readingSessions(reads.at(-1)?.snapshot ?? before, snapshot)
      expect(changed).toHaveLength(1)
      const [id] = changed
      reads.push({ id, start_ms: startMs, observed_ms: elapsed(), snapshot, execution })
      if (id !== reads[0].id) break
      await new Promise(resolve => setTimeout(resolve, 4_000))
    }
    expect(reads.at(-1).id).not.toBe(reads[0].id)
    consumers[owner] = { before, reads }
    await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${sample.engine_type}-lifetime-${owner}-recovered.png`) })
  }
  const engine = await readSystemEngine(operatorPage, sample, 'System settings after lifetime expiry')
  expect(engine.version).toBe(configuration.after_version)
  expect(engine.connection_info).toMatchObject({ [openKey]: 1, [idleKey]: 1, [idleSecondsKey]: idleSeconds, [lifetimeKey]: lifetimeSeconds })
  return { configuration, final_version: engine.version, consumers }
}

async function inFlightLifetime(page, operatorPage, sample, consumer, owner, version, seconds) {
  const engine = sample.engine_type
  const purpose = `lifetime-${owner}`
  const before = poolSnapshot(sample)
  const isManager = owner === 'manager'
  const read = phase => isManager
    ? managerPreview(page, sample, () => page.goto(previewRoute(sample)))
    : developQuery(page, sample, `in_flight_lifetime_${phase}`, consumer)
  const gateFile = name => resolve(process.env.ADDP_POOL_META_GATE, name)
  const metaTarget = isManager ? `/api/v1/meta/items/${sample.item_id}/spatial` : null
  let acquired, pending, released, firstBlocked, stillBlocked, waitMs, firstExecution
  try {
    if (isManager) {
      for (const name of ['forwarded', 'released']) rmSync(gateFile(name), { force: true })
      writeFileSync(gateFile('target.tmp'), metaTarget)
      renameSync(gateFile('target.tmp'), gateFile('armed'))
      pending = read('blocked')
      pending.catch(() => {})
      await expect.poll(() => existsSync(gateFile('held')), { timeout: 12_000 }).toBe(true)
      expect(readFileSync(gateFile('held'), 'utf8')).toBe(metaTarget)
    }
    acquired = barrierAction(engine, 'acquire', purpose)
    if (isManager) {
      writeFileSync(gateFile('released'), '')
      await expect.poll(() => existsSync(gateFile('forwarded')), { timeout: 3_000 }).toBe(true)
      expect(readFileSync(gateFile('forwarded'), 'utf8')).toBe(metaTarget)
    } else {
      pending = read('blocked')
      pending.catch(() => {})
    }
    firstBlocked = await waitForNativeReaders(engine, purpose, ['native'])
    const observedAt = performance.now()
    await new Promise(resolve => setTimeout(resolve, (seconds + 2) * 1000))
    waitMs = Math.floor(performance.now() - observedAt)
    stillBlocked = barrierAction(engine, 'observe', purpose)
    expect(stillBlocked).toEqual(firstBlocked)
    released = barrierAction(engine, 'release', purpose)
    expect(released.held).toBe(false)
    firstExecution = await pending
  } finally {
    if (isManager) writeFileSync(gateFile('released'), '')
    if (acquired && !released) barrierAction(engine, 'release', purpose)
    await Promise.allSettled([pending])
  }
  const [{ id: oldID }] = firstBlocked.waiters
  let completed
  await expect.poll(() => {
    completed = poolSnapshot(sample)
    return completed.active_ids.includes(oldID)
  }, { timeout: 5_000 }).toBe(false)
  expect(readingSessions(before, completed)).toEqual([oldID])
  await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-in-flight-lifetime-${owner}-completed.png`) })

  const secondExecution = await read('fresh')
  const subsequent = poolSnapshot(sample)
  const newIDs = readingSessions(completed, subsequent)
  expect(newIDs).toHaveLength(1)
  const [newID] = newIDs
  expect(newID).not.toBe(oldID)
  expect(completed.active_ids).not.toContain(newID)
  expect(subsequent.active_ids).toContain(newID)
  expect(subsequent.active_ids).not.toContain(oldID)
  await page.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `${engine}-in-flight-lifetime-${owner}-subsequent.png`) })
  const proof = { acquired, first_blocked: firstBlocked, still_blocked: stillBlocked, released, wait_ms: waitMs,
    old_id: oldID, new_id: newID, before, completed, subsequent, rows: [1, 1],
    ...(isManager ? { meta_response: metaTarget } : { executions: [firstExecution, secondExecution] }) }
  const details = await readSystemEngine(operatorPage, sample, 'System settings after in-flight lifetime expiry')
  expect(details.version).toBe(version)
  expect(details.connection_info).toMatchObject({ [openKey]: 1, [idleKey]: 1, [idleSecondsKey]: idleSeconds, [lifetimeKey]: seconds })
  return { final_version: details.version, [owner]: proof }
}

test(localRun ? 'Local MySQL pool timeout and recovery' :
  'System pool edit replaces physical sessions in Manager and Develop for both engines', async ({ browser, page }) => {
  test.setTimeout(localRun ? 1_200_000 : 1_440_000)
  const expected = JSON.parse(readFileSync(process.env.ADDP_ONLINE_POOL_EXPECTATIONS, 'utf8'))
  const operatorContext = await browser.newContext()
  const operatorPage = await operatorContext.newPage()
  await operatorContext.addInitScript(setChineseLocale)
  await page.context().addInitScript(setChineseLocale)
  const [operatorToken, engineListResponse] = await Promise.all([
    login(operatorPage, process.env.ADDP_ONLINE_POOL_OPERATOR_USERNAME,
      process.env.ADDP_ONLINE_POOL_OPERATOR_PASSWORD, '/system/engines'),
    operatorPage.waitForResponse(response =>
      new URL(response.url()).pathname === '/api/v1/system/engines' && response.request().method() === 'GET',
    { timeout: responseTimeout }),
  ])
  const engineList = await json(engineListResponse, 'System engine management page')
  for (const sample of expected.cases) {
    expect(engineList.some(engine => engine.id === sample.engine_id && engine.name === sample.name)).toBe(true)
    await expect(frameOf(operatorPage).getByRole('row').filter({ hasText: sample.name })).toBeVisible()
  }
  const operator = await checkIdentity(operatorToken, expected.tenant_id, expected.operator_permissions, expected.operator_role)
  expect(operator.principalID).toBe(expected.operator_principal_id)
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])

  const cases = []
  let consumer
  try {
    if (localRun) {
      expect(expected.run_id).toBe(localRun)
      expect(expected.cases).toHaveLength(1)
      const [sample] = expected.cases
      expect(sample.engine_type).toBe('mysql')
      const engine = await readSystemEngine(operatorPage, sample, 'Local MySQL pool settings')
      expect(engine.connection_info).toMatchObject({
        host: `${localRun}-mysql`, database: 'pool_fixture', user: readers[1], [openKey]: 1, [idleKey]: 1,
      })
      const token = await managerPreview(page, sample, () =>
        login(page, process.env.ADDP_ONLINE_TEST_USER_USERNAME, process.env.ADDP_ONLINE_TEST_USER_PASSWORD, previewRoute(sample)))
      consumer = await checkIdentity(token, expected.tenant_id, expected.permissions)
      expect(consumer.principalID).toBe(expected.principal_id)
      const credentials = JSON.parse(readFileSync(resolve(process.env.ADDP_ONLINE_POOL_PRIVATE, 'mysql-credentials.json'), 'utf8'))
      const saturation = await saturationProbe(page, sample, consumer, credentials, null)
      writeFileSync(process.env.ADDP_ONLINE_POOL_REPORT, JSON.stringify({
        schema_version: 'addp.sql-pool-console-local/v1', run_id: localRun, consumer_principal_id: consumer.principalID,
        operator_principal_id: operator.principalID, cases: [{ ...sample, saturation }],
      }))
      return
    }
    const token = await login(page, process.env.ADDP_ONLINE_TEST_USER_USERNAME, process.env.ADDP_ONLINE_TEST_USER_PASSWORD, '/')
    consumer = await checkIdentity(token, expected.tenant_id, expected.permissions)
    expect(consumer.principalID).toBe(expected.principal_id)
    expect(operator.principalID).not.toBe(consumer.principalID)
    const coldStarts = await test.step('First previews after Manager cold start', () => coldStartPreviews(page, operatorPage, expected.cases))
    for (const sample of expected.cases) {
      const engine = sample.engine_type
      const credentials = JSON.parse(readFileSync(resolve(process.env.ADDP_ONLINE_POOL_PRIVATE, `${engine}-credentials.json`), 'utf8'))
      let reader = readers[0]
      const source = sample.source_identity
      const coldStart = coldStarts[engine]
      await saveChange(operatorPage, sample, 'prewarm_reset', credentials)
      const prewarm = await test.step(`${engine} Manager reuses connections opened before its first preview`, () =>
        managerPrewarm(page, operatorPage, sample, credentials, coldStart.after.statement_counts))
      const start = observe(engine, reader)
      expect(start.source_identity).toEqual(source)
      await test.step(`${engine} Manager baseline`, () => managerPreview(page, sample, () => page.goto(previewRoute(sample))))
      let managerBefore = baseline(engine, reader, start, source)
      let originalExecution = await test.step(`${engine} Develop baseline`, () => developQuery(page, sample, 'initial', consumer))
      let developBefore = baseline(engine, reader, managerBefore.state, source)
      const changes = []
      for (const phase of phases) {
        const nextReader = phase === 'address' ? readers[0] : readers[1]
        let passwordProof
        if (phase === 'password') {
          passwordProof = JSON.parse(execFileSync('python3', ['-m', 'scripts.test.sql-pool-consumer-flow-online',
            'rotate-password', '--engine', engine], fixtureOptions))
          expect(passwordProof.old_password_rejected).toBe(true)
          expect(passwordProof.new_password_accepted).toBe(true)
          expect(passwordProof.source_identity).toEqual(source)
        }
        const version = await test.step(`${engine} System ${phase} save`, () => saveChange(operatorPage, sample, phase, credentials))
        const afterSave = observe(engine, nextReader)
        await test.step(`${engine} Manager ${phase}`, () => managerPreview(page, sample, () => page.goto(previewRoute(sample))))
        const manager = await replacement(engine, nextReader, afterSave, reader, managerBefore.ids, version.max_idle, source)
        const beforeSecondQuery = observe(engine, nextReader)
        const nextExecution = await test.step(`${engine} Develop ${phase}`, () => developQuery(page, sample, phase, consumer))
        const develop = await replacement(engine, nextReader, beforeSecondQuery, reader, developBefore.ids, version.max_idle, source)
        expect(nextExecution).not.toBe(originalExecution)
        changes.push({ ...version, ...(passwordProof ? { password_proof: passwordProof } : {}), consumers: {
          manager: { ...manager, before_rows: 1, after_rows: 1 },
          develop: { ...develop, before_rows: 1, after_rows: 1, execution_ids: [originalExecution, nextExecution] },
        } })
        managerBefore = { ids: manager.new_ids }
        developBefore = { ids: develop.new_ids }
        reader = nextReader
        originalExecution = nextExecution
      }
      const recovery = await test.step(`${engine} credential failure and recovery`, () =>
        credentialRecovery(page, operatorPage, sample, consumer, credentials, changes.at(-1)))
      const concurrency = await test.step(`${engine} active query during System pool update`, () =>
        concurrentUpdate(page, operatorPage, sample, consumer, credentials))
      const saturation = await test.step(`${engine} pool wait and native SQL timeout`, async () => {
        const configuration = await saveChange(operatorPage, sample, 'saturation', credentials)
        return saturationProbe(page, sample, consumer, credentials, configuration)
      })
      const idle = await test.step(`${engine} physical idle connection expiry`, () =>
        idleExpiry(page, operatorPage, sample, consumer, credentials))
      const lifetime = await test.step(`${engine} physical connection lifetime during repeated reads`, () =>
        lifetimeExpiry(page, operatorPage, sample, consumer, credentials))
      const inFlight = await test.step(`${engine} reads in progress beyond the connection lifetime`, () =>
        inFlightLifetime(page, operatorPage, sample, consumer, 'develop', lifetime.final_version, lifetimeSeconds))
      const managerInFlight = await test.step(`${engine} Manager content read beyond the connection lifetime`, async () => {
        const configuration = await saveChange(operatorPage, sample, 'manager_lifetime_expiry', credentials)
        const observation = await inFlightLifetime(page, operatorPage, sample, consumer, 'manager', configuration.after_version, managerLifetimeSeconds)
        return { configuration, ...observation }
      })
      cases.push({ engine_id: sample.engine_id, engine_type: engine, source_identity: source, changes, recovery, concurrency,
        saturation, idle, lifetime, in_flight_lifetime: inFlight, manager_in_flight_lifetime: managerInFlight, prewarm, cold_start: coldStart })
    }
    writeFileSync(process.env.ADDP_ONLINE_POOL_REPORT, JSON.stringify({
      schema_version: 'addp.sql-pool-console/v16', run_id: expected.run_id, consumer_principal_id: consumer.principalID, operator_principal_id: operator.principalID, cases,
    }))
  } finally {
    if (!operatorPage.isClosed()) await operatorContext.close()
  }
})

import { observeLineageCanvas, lineageCanvasText, lineageCanvasSnapshot, dragLineageTable, profileLineagePaint } from '../../../../common-frontend/basic/tests/fixtures/lineageCanvas.js'
import { lineageFieldConnections, FIELD_FONT_SIZE } from '../../../../common-frontend/graph/src/lineageFields.js'
import { lineageNodeId } from '../../../../common-frontend/graph/src/lineageApi.js'
import { expect, request, test } from '@playwright/test'
import { readFileSync, writeFileSync } from 'node:fs'
import { executionFailurePresentation } from '../../../../common-frontend/basic/src/utils/executionFailure.mjs'
import { resolve } from 'node:path'
import {
  identity,
  browserAPIFromResponse,
  json,
  login,
  selectSearchResult,
  executionItems,
  isReadonlyTaskConfigCheckRequest,
  waitForExecution
} from './transfer-browser-support.js'

test('browser imports a private Manager source through Console', async ({ page }) => {
  const engineID = process.env.ADDP_ONLINE_TEST_ENGINE_ID
  const artifactDir = process.env.ADDP_ONLINE_ARTIFACT_DIR
  const runID = process.env.ADDP_ONLINE_TEST_RUN_ID
  const input = JSON.parse(process.env.ADDP_ONLINE_MANAGER_IMPORT_BROWSER)
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await login(page, process.env.ADDP_ONLINE_TEST_USER_USERNAME, process.env.ADDP_ONLINE_TEST_USER_PASSWORD, '/')
  const errors = []
  const failures = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  page.on('response', response => {
    if (new URL(response.url()).pathname.startsWith('/api/v1/') && response.status() >= 400) {
      failures.push({ path: new URL(response.url()).pathname, status: response.status() })
    }
  })
  const api = await request.newContext({ baseURL: process.env.GATEWAY_URL, extraHTTPHeaders: {
    Authorization: `Bearer ${process.env.ADDP_ONLINE_TEST_USER_ACCESS_TOKEN}`
  } })
  let browserAPI
  try {
    const actor = identity(await json(await api.get('/api/v1/system/auth/context'), 'read import User'))
    expect(actor.principalType).toBe('user')
    expect(actor.tenantID).toBe(process.env.ADDP_ONLINE_TEST_TENANT_ID)
    const report = { schema_version: 'addp.manager-private-import-browser/v1', run_id: runID,
      principal_id: actor.principalID, tenant_id: actor.tenantID, stage: input.stage }
    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    if (input.stage === 'upload') {
      const scanRequests = []
      const refreshRequests = []
      let accepted = false
      page.on('request', req => {
        const url = new URL(req.url())
        const path = url.pathname
        if (/^\/api\/v1\/meta\/executions\/[^/]+$/.test(path)) scanRequests.push(path.split('/').at(-1))
        if (accepted && req.method() === 'GET' && path === `/api/v1/meta/resource-tree/${engineID}/ancestors`) {
          refreshRequests.push(url.searchParams.get('locator'))
        }
      })
      const engineResponse = page.waitForResponse(response => response.request().method() === 'GET' &&
        new URL(response.url()).pathname === '/api/v1/manager/engines')
      await page.goto('/manager/data-explorer')
      const listedEngines = await engineResponse
      const engines = await json(listedEngines, 'Manager browser engine list')
      const engineAPI = await browserAPIFromResponse(listedEngines, process.env.GATEWAY_URL, actor)
      await engineAPI.dispose()
      expect(engines.data.filter(engine => String(engine.id) === engineID)).toHaveLength(1)
      await frame.locator('.el-tree-node__content').filter({ hasText: new RegExp(`^\\s*${process.env.ADDP_ONLINE_TEST_ENGINE_NAME}\\s*$`) }).click()
      await frame.locator('.el-tree-node__content').filter({ hasText: /^\s*public\s*$/ }).click()
      await frame.getByRole('button', { name: '导入数据', exact: true }).click()
      const dialog = frame.getByRole('dialog')
      await expect(dialog.locator('.el-form-item').filter({ hasText: '目标引擎' }).locator('input')).toHaveValue(process.env.ADDP_ONLINE_TEST_ENGINE_NAME)
      await expect(dialog.locator('.el-form-item').filter({ hasText: '目标命名空间' }).locator('input')).toHaveValue('public')
      await dialog.locator('.el-form-item').filter({ hasText: '目标数据项名称' }).locator('input').fill(input.target_table)
      await dialog.locator('input[type="file"]').setInputFiles(resolve(artifactDir, 'manager-import-points.zip'))
      await expect(dialog.locator('.el-form-item').filter({ hasText: '文件编码' }).locator('input')).toHaveValue('由 .cpg 声明：UTF-8')
      const submittedResponse = page.waitForResponse(response => response.request().method() === 'POST' &&
        new URL(response.url()).pathname === '/api/v1/manager/imports')
      await dialog.getByRole('button', { name: '开始导入', exact: true }).click()
      const response = await submittedResponse
      expect(response.status()).toBe(202)
      accepted = true
      const submission = await response.json()
      // Persist only accepted resource identities immediately, so Python can clean up on later UI failure.
      report.submission = { transfer_task_id: submission.transfer_task_id, transfer_execution_id: submission.transfer_execution_id }
      writeFileSync(resolve(artifactDir, 'manager-import-upload-browser.json'), JSON.stringify(report))
      browserAPI = await browserAPIFromResponse(response, process.env.GATEWAY_URL, actor)
      const task = await json(await browserAPI.get(`/api/v1/transfer/task-definitions/${submission.transfer_task_id}`), 'read UI import task')
      const parent = new URL(task.config.target.parent_locator)
      expect(parent.hostname).toBe('engine')
      expect(parent.pathname).toBe(`/${engineID}/path/public`)
      expect(parent.searchParams.get('type')).toBe('schema')
      expect(task.config.target.name).toBe(input.target_table)
      await expect(dialog.locator('.execution-failure')).toHaveCount(0)
      await expect(dialog).toBeHidden({ timeout: 120_000 })
      const execution = await json(await browserAPI.get(`/api/v1/transfer/executions/${submission.transfer_execution_id}`), 'read UI import execution')
      expect(execution.status).toBe('success')
      expect(execution.records_read).toBe(2)
      expect(execution.records_written).toBe(2)
      expect(execution.metadata.metadata_scan.status).toBe('submitted')
      expect(scanRequests).toContain(execution.metadata.metadata_scan.execution_id)
      await expect(page).toHaveURL(url => url.pathname === '/monitor/executions'
        && url.searchParams.get('execution_id') === submission.transfer_execution_id)
      await expect(frame.locator('.execution-detail-content')).toContainText(submission.transfer_execution_id)
      expect(refreshRequests).toContain(task.config.target.parent_locator)
      report.meta_scan_execution_id = execution.metadata.metadata_scan.execution_id
      writeFileSync(resolve(artifactDir, 'manager-import-upload-browser.json'), JSON.stringify(report))
      const visibilityDeadline = Date.now() + 45_000
      await expect.poll(async () => {
        const result = await json(await browserAPI.get(`/api/v1/transfer/executions/${submission.transfer_execution_id}`),
          'read private import initial authorization')
        const state = result.metadata?.initial_authorization
        return state?.code ? `${state.status}/${state.code}` : state?.status
      }, { message: 'the private import must issue its initial Grant before the ordinary directory is read' }).toBe('issued')
      await page.goto(`/manager/data-explorer?locator=${encodeURIComponent(task.config.target.parent_locator)}`, { timeout: Math.max(1, visibilityDeadline - Date.now()) })
      await expect(frame.locator('.node-panel')).toContainText(input.target_table, { timeout: Math.max(1, visibilityDeadline - Date.now()) })
      report.upload_ui_verified = true
      report.metadata_wait_verified = true
      await page.screenshot({ path: resolve(artifactDir, 'manager-import-console-success.png'), fullPage: true })
    } else {
      expect(input.stage).toBe('rejection')
      const id = input.rejected_execution_id
      const read = page.waitForResponse(response => new URL(response.url()).pathname === `/api/v1/transfer/executions/${id}`)
      await page.goto(`/transfer/executions/${id}`)
      const response = await read
      browserAPI = await browserAPIFromResponse(response, process.env.GATEWAY_URL, actor)
      const execution = await response.json()
      expect(execution.execution_id).toBe(id)
      expect(execution.task_id).toBe(input.transfer_task_id)
      expect(execution.status).toBe('failed')
      expect(execution.records_read).toBe(0)
      expect(execution.records_written).toBe(0)
      expect(execution.error_details.code).toBe('data_protection_required')
      const translations = JSON.parse(readFileSync(resolve(process.env.ADDP_ONLINE_REPOSITORY, 'common-frontend/basic/src/i18n/zh-cn.json'), 'utf8'))
      const translate = key => key.split('.').reduce((value, part) => value?.[part], translations)
      const presentation = executionFailurePresentation(execution.error_details, translate)
      const failure = frame.locator('.execution-detail .execution-failure')
      await expect(failure.locator('h4')).toHaveText(presentation.reason)
      await expect(failure).toContainText(presentation.action)
      await expect(failure).toContainText(id)
      await expect(failure).toContainText('data_protection_required')
      await expect(failure).not.toContainText('addp-infra://')
      await expect(failure).not.toContainText('本次查询')
      report.rejected_execution_id = id
      report.failure_ui_verified = true
      await page.screenshot({ path: resolve(artifactDir, 'manager-import-console-rejection.png'), fullPage: true })
    }
    expect(errors).toEqual([])
    expect(failures).toEqual([])
    report.result = 'passed'
    writeFileSync(resolve(artifactDir, `manager-import-${input.stage}-browser.json`), JSON.stringify(report))
  } finally {
    await browserAPI?.dispose()
    await api.dispose()
  }
})

// Canvas transform scaling can place an 11px label just below 11 in floating point.
const CANVAS_FONT_EPSILON = 1e-6

const requiredNames = [
  'ADDP_ONLINE_REPOSITORY',
  'ADDP_ONLINE_ARTIFACT_DIR',
  'ADDP_ONLINE_TEST_RUN_ID',
  'ADDP_ONLINE_TEST_TENANT_ID',
  'ADDP_ONLINE_TEST_USER_ACCESS_TOKEN',
  'ADDP_ONLINE_TEST_USER_USERNAME',
  'ADDP_ONLINE_TEST_USER_PASSWORD',
  'ADDP_ONLINE_TRANSFER_CHECK_USER_USERNAME',
  'ADDP_ONLINE_TRANSFER_CHECK_USER_PASSWORD',
  'ADDP_ONLINE_TEST_ENGINE_NAME',
  'ADDP_ONLINE_TEST_ENGINE_ID',
  'ADDP_ONLINE_TRANSFER_SQL_ETL_TASK_NAME',
  'ADDP_ONLINE_TRANSFER_SQL_ETL_SOURCE_TABLE',
  'ADDP_ONLINE_TRANSFER_SQL_ETL_TARGET_TABLE',
  'ADDP_ONLINE_TRANSFER_FIELD_LINEAGE',
  'ADDP_ONLINE_TRANSFER_MONGODB_FIELD_LINEAGE',
  'ADDP_ONLINE_ORCHESTRATED_FIELD_LINEAGE',
  'ADDP_ONLINE_WIDE_FIELD_LINEAGE',
  'ADDP_ONLINE_TRANSFER_WRITE_FAILURES',
  'GATEWAY_URL'
]

function environment() {
  const missing = requiredNames.filter(name => !process.env[name])
  if (missing.length > 0) throw new Error(`missing Online environment: ${missing.join(', ')}`)
  return Object.fromEntries(requiredNames.map(name => [name, process.env[name]]))
}

async function chooseSelectOption(frame, select, optionText) {
  await select.click()
  const combobox = select.getByRole('combobox')
  await expect(combobox).toHaveAttribute('aria-expanded', 'true')
  const listboxID = await combobox.getAttribute('aria-controls')
  expect(listboxID).toBeTruthy()
  const option = frame.locator(`[id="${listboxID}"]`).getByRole('option', { name: optionText })
  await expect(option).toBeVisible()
  await option.click()
  await expect(combobox).toHaveAttribute('aria-expanded', 'false')
  await expect(select).toContainText(optionText)
}

async function selectOutputField(builder, fieldName) {
  const field = builder.getByTestId(`sql-output-field-${fieldName}`)
  await field.click()
  await expect(field.getByRole('checkbox')).toBeChecked()
}

async function scanEngine(api, engineID) {
  const scan = await json(await api.post('/api/v1/meta/scan/run/manual', {
    data: { engine_id: Number(engineID), scan_depth: 'deep', trigger_type: 'manual', force: true }
  }), 'scan SQL target')
  await expect.poll(async () => {
    const execution = await json(await api.get(`/api/v1/meta/executions/${encodeURIComponent(scan.execution_id)}`), 'read Meta scan')
    if (['failed', 'cancelled', 'timeout'].includes(execution.status)) throw new Error(`Meta scan ended with status ${execution.status}`)
    return execution.status
  }, { timeout: 120_000, intervals: [500, 1000, 2000] }).toBe('success')
}

async function managerFieldGraph(page, locator, itemID, field, depth = 2) {
  await page.goto(`/manager/data-explorer?locator=${encodeURIComponent(locator)}&tab=lineage`)
  const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
  await expect(frame.getByRole('radio', { name: '字段级', exact: true })).toBeVisible()
  if (depth !== 2) await chooseSelectOption(frame, frame.locator('.lineage-depth'), `${depth} 层`)
  const graphResponse = page.waitForResponse(response => {
    const url = new URL(response.url())
    return url.pathname === '/api/v1/meta/lineage/graph' &&
      url.searchParams.get('subject_kind') === 'data_item' &&
      url.searchParams.get('item_id') === String(itemID) &&
      url.searchParams.get('granularity') === 'field'
  })
  await frame.getByText('字段级', { exact: true }).click()
  const response = await graphResponse
  expect(response.status()).toBe(200)
  const graph = await response.json()
  expect(graph.granularity).toBe('field')
  expect(graph.subject.kind).toBe('data_item')
  expect(String(graph.subject.item_id)).toBe(String(itemID))
  expect(graph.subject.schema_snapshot_hash).toBeTruthy()
  expect(graph.truncated).toBe(false)
  await expect(frame.locator('.lineage-fields')).toBeVisible()
  await frame.getByRole('button', { name: field, exact: true }).click()
  await expect(frame.locator('.lineage-inspector strong')).toHaveText(field)
  await expect(frame.locator('.lineage-canvas canvas').first()).toBeVisible()
  const selected = graph.nodes.find(node => node.item_id === itemID && node.field_name === field && node.schema_snapshot_hash === graph.subject.schema_snapshot_hash)
  expect(selected?.kind).toBe('field_ref')
  expect(selected.field_lineage_status).toBe('complete')
  const focus = lineageFieldConnections(graph.edges, lineageNodeId(selected))
  const focused = { nodes: graph.nodes.filter(node => focus.fields.has(lineageNodeId(node))), edges: graph.edges.filter((_, index) => focus.connections.has(`lineage-edge:${index}`)) }
  return { graph, focused, frame }
}

async function showFieldOverview(frame) {
  await frame.getByRole('button', { name: '全部字段', exact: true }).click()
  await expect(frame.locator('.lineage-inspector')).toHaveCount(0)
  await frame.getByRole('button', { name: '适应窗口', exact: true }).click()
}

async function verifyManagerLineage(page, api, env, sqlExecution) {
  const lineage = JSON.parse(env.ADDP_ONLINE_TRANSFER_FIELD_LINEAGE)
  const native = await managerFieldGraph(page, lineage.target_locator, lineage.target_item_id, 'area')
  expect(native.graph.field_lineage_status).toBe('complete')
  expect(native.graph.subject.schema_snapshot_hash).toBe(lineage.schema_snapshot_hash)
  const edgeIdentity = edge => {
    expect(edge).not.toHaveProperty('transformation')
    expect(Object.keys(edge.evidence).every(key => ['execution_id', 'write_mode', 'field_lineage_status'].includes(key))).toBe(true)
    return [edge.source.item_id, edge.source.field_name, edge.target.item_id, edge.target.field_name, edge.evidence.execution_id]
  }
  const expectedIdentity = edge => [edge[0], edge[1], edge[2], edge[3], edge[5]]
  expect(native.focused.edges.map(edgeIdentity).sort()).toEqual(lineage.expected_edges.map(expectedIdentity).sort())
  expect(native.focused.nodes).toHaveLength(3)
  for (const node of native.graph.nodes) {
    expect(node.kind).toBe('field_ref')
    expect(node.schema_snapshot_hash).toBeTruthy()
  }
  await expect(native.frame.getByRole('button', { name: '全部字段', exact: true })).toBeVisible()
  await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-native-field-lineage.png'), fullPage: true })

  await scanEngine(api, env.ADDP_ONLINE_TEST_ENGINE_ID)
  const items = await json(await api.get(`/api/v1/meta/engines/${env.ADDP_ONLINE_TEST_ENGINE_ID}/items`), 'read SQL target DataItem')
  const targets = items.filter(item => item.full_name === `public.${env.ADDP_ONLINE_TRANSFER_SQL_ETL_TARGET_TABLE}`)
  expect(targets).toHaveLength(1)
  const target = targets[0]
  const itemQuery = new URLSearchParams({ subject_kind: 'data_item', item_id: String(target.id), direction: 'upstream', depth: '2', limit: '100' })
  await expect.poll(async () => {
    const graph = await json(await api.get(`/api/v1/meta/lineage/graph?${itemQuery}`), 'wait for automatic SQL lineage collection')
    return graph.edges.some(edge => edge.evidence?.execution_id === sqlExecution.execution_id)
  }, { timeout: 120_000, intervals: [500, 1000, 2000] }).toBe(true)
  const locator = `addp://engine/${env.ADDP_ONLINE_TEST_ENGINE_ID}/path/public/${env.ADDP_ONLINE_TRANSFER_SQL_ETL_TARGET_TABLE}?type=table&item_id=${target.id}`
  const query = await managerFieldGraph(page, locator, target.id, 'amount')
  expect(query.graph.field_lineage_status).toBe('complete')
  expect(query.focused.edges).toHaveLength(1)
  expect(query.focused.edges[0].source.field_name).toBe('amount')
  expect(query.focused.edges[0].target.field_name).toBe('amount')
  expect(query.focused.edges[0].evidence.execution_id).toBe(sqlExecution.execution_id)
  edgeIdentity(query.focused.edges[0])
  writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-query-lineage-execution.json'),
    JSON.stringify({ execution_id: sqlExecution.execution_id, target_item_id: target.id }) + '\n', 'utf8')
  await expect(query.frame.locator('.lineage-inspector strong')).toHaveText('amount')
  await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-query-field-lineage.png'), fullPage: true })

  const chain = JSON.parse(env.ADDP_ONLINE_ORCHESTRATED_FIELD_LINEAGE)
  const mongodb = JSON.parse(env.ADDP_ONLINE_TRANSFER_MONGODB_FIELD_LINEAGE)
  expect(mongodb.execution_ids).toHaveLength(2)
  expect(mongodb.execution_ids[0]).not.toBe(mongodb.latest_execution_id)
  let mongodbGraphRequests = 0
  const countGraphRequest = req => {
    const url = new URL(req.url())
    if (url.pathname === '/api/v1/meta/lineage/graph' && url.searchParams.get('granularity') === 'field' && url.searchParams.get('item_id') === String(mongodb.target_item_id)) mongodbGraphRequests++
  }
  page.on('request', countGraphRequest)
  try {
    const ods = await managerFieldGraph(page, mongodb.target_locator, mongodb.target_item_id, 'activity_date_raw')
    expect(ods.graph.field_lineage_status).toBe('complete')
    expect(ods.graph.subject.schema_snapshot_hash).toBe(mongodb.schema_snapshot_hash)
    expect(ods.graph.nodes).toHaveLength(18)
    expect(ods.graph.edges.map(edgeIdentity).sort()).toEqual(chain.expected_edges.map(expectedIdentity).sort())
    expect(ods.focused.edges.map(edgeIdentity).sort()).toEqual(chain.date_edges.map(expectedIdentity).sort())
    for (const node of ods.graph.nodes) {
      const isSource = node.item_id === mongodb.source_item_id
      expect(node.engine_id).toBe(isSource ? mongodb.source_engine_id : mongodb.target_engine_id)
      expect(node.schema_snapshot_hash).toBe(chain.snapshot_hashes[String(node.item_id)])
      // Completeness is projected for the requested table's root fields only.
      if (node.item_id === mongodb.target_item_id) expect(node.field_lineage_status).toBe('complete')
    }
    await ods.frame.getByRole('button', { name: 'leader_nickname_snapshot', exact: true }).click()
    await expect(ods.frame.locator('.lineage-inspector strong')).toHaveText('leader_nickname_snapshot')
    const nickname = ods.graph.nodes.find(node => node.item_id === mongodb.target_item_id && node.field_name === 'leader_nickname_snapshot')
    const focused = lineageFieldConnections(ods.graph.edges, lineageNodeId(nickname))
    const edges = ods.graph.edges.filter((_, index) => focused.connections.has(`lineage-edge:${index}`))
    expect(edges.map(edgeIdentity).sort()).toEqual(chain.nickname_edges.map(expectedIdentity).sort())
    await expect(ods.frame.getByRole('button', { name: '全部字段', exact: true })).toBeVisible()
    await showFieldOverview(ods.frame)
    expect(mongodbGraphRequests).toBe(1)
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-mongodb-ods-field-lineage.png'), fullPage: true })
  } finally {
    page.off('request', countGraphRequest)
  }
  expect(chain.rounds).toHaveLength(3)
  expect(chain.schema_evolution.history_verified).toBe(true)
  expect(chain.schema_evolution.unproven_current_verified).toBe(true)
  expect(chain.schema_evolution.new_hash).toBe(chain.schema_snapshot_hash)
  expect(chain.schema_evolution.old_hash).not.toBe(chain.schema_snapshot_hash)
  expect(chain.rounds[0].parent_execution_id).not.toBe(chain.rounds[1].parent_execution_id)
  const dwd = await managerFieldGraph(page, chain.target_locator, chain.target_item_id, 'activity_date', 3)
  expect(dwd.graph.subject.schema_snapshot_hash).toBe(chain.schema_snapshot_hash)
  expect(dwd.focused.edges.map(edgeIdentity).sort()).toEqual(chain.date_edges.map(expectedIdentity).sort())
  expect(dwd.focused.nodes).toHaveLength(4)
  for (const node of dwd.graph.nodes) {
    expect(node.schema_snapshot_hash).toBe(chain.snapshot_hashes[String(node.item_id)])
    if (node.item_id === chain.target_item_id) expect(node.field_lineage_status).toBe('complete')
  }
  const latestChildren = Object.values(chain.rounds[2].child_execution_ids)
  for (const edge of dwd.graph.edges) expect(latestChildren).toContain(edge.evidence.execution_id)
  await expect(dwd.frame.getByRole('button', { name: 'person_nickname', exact: true })).toHaveCount(0)
  const changedDateEdge = dwd.graph.edges.find(edge => edge.target.item_id === chain.target_item_id && edge.target.field_name === 'activity_date')
  edgeIdentity(changedDateEdge)
  await dwd.frame.getByRole('button', { name: 'person_display_name', exact: true }).click()
  await expect(dwd.frame.locator('.lineage-inspector strong')).toHaveText('person_display_name')
  const selected = dwd.graph.nodes.find(node => node.item_id === chain.target_item_id && node.field_name === 'person_display_name')
  const focus = lineageFieldConnections(dwd.graph.edges, lineageNodeId(selected))
  expect(dwd.graph.edges.filter((_, index) => focus.connections.has(`lineage-edge:${index}`)).map(edgeIdentity).sort()).toEqual(chain.nickname_edges.map(expectedIdentity).sort())
  await showFieldOverview(dwd.frame)
  const canvas = dwd.frame.locator('.lineage-canvas canvas').first()
  // Folding changes the card presentation without changing the field graph facts.
  await dwd.frame.getByRole('button', { name: '收起字段', exact: true }).click()
  await expect(dwd.frame.getByRole('button', { name: '收起字段', exact: true })).toBeDisabled()
  const fieldNames = dwd.graph.nodes.map(node => node.field_name)
  const isFieldLabel = row => fieldNames.some(name => row.text === name || (row.text.endsWith('…') && name.startsWith(row.text.slice(0, -1))))
  await expect.poll(async () => (await lineageCanvasText(canvas)).filter(isFieldLabel).length).toBe(0)
  await dwd.frame.getByRole('button', { name: 'person_display_name', exact: true }).click()
  await expect(dwd.frame.locator('.lineage-inspector strong')).toHaveText('person_display_name')
  await expect.poll(async () => (await lineageCanvasText(canvas)).some(row => row.text === 'person_display_name')).toBe(true)
  await dwd.frame.getByRole('button', { name: '展开字段', exact: true }).click()
  await expect(dwd.frame.getByRole('button', { name: '展开字段', exact: true })).toBeDisabled()
  await showFieldOverview(dwd.frame)
  const search = dwd.frame.getByRole('textbox', { name: '搜索字段', exact: true })
  await search.fill('PERSON_DISPLAY')
  await expect(dwd.frame.locator('.lineage-field-options button')).toHaveCount(2)
  await dwd.frame.getByRole('button', { name: 'person_display_name', exact: true }).click()
  await expect(dwd.frame.locator('.lineage-inspector strong')).toHaveText('person_display_name')
  const viewer = dwd.frame.locator('.lineage-viewer')
  await expect.poll(async () => {
    const row = (await lineageCanvasText(canvas)).filter(row => row.text === 'person_display_name').at(-1)
    return row ? Math.abs(row.y - (await canvas.boundingBox()).height / 2) : Infinity
  }).toBeLessThan(3)
  const ordinaryBounds = await canvas.boundingBox()
  const selectedPosition = (await lineageCanvasText(canvas)).filter(row => row.text === 'person_display_name').at(-1)
  await dwd.frame.getByRole('button', { name: '全屏查看', exact: true }).click()
  await expect.poll(() => viewer.evaluate(element => element.ownerDocument.fullscreenElement === element)).toBe(true)
  await expect.poll(() => page.evaluate(() => document.fullscreenElement?.tagName)).toBe('IFRAME')
  await expect.poll(async () => (await canvas.boundingBox()).width).toBeGreaterThan(ordinaryBounds.width)
  await expect(search).toHaveValue('PERSON_DISPLAY')
  await expect(dwd.frame.locator('.lineage-inspector strong')).toHaveText('person_display_name')
  const fullPosition = (await lineageCanvasText(canvas)).filter(row => row.text === 'person_display_name').at(-1)
  expect(fullPosition.x).toBeCloseTo(selectedPosition.x, 1)
  expect(fullPosition.y).toBeCloseTo(selectedPosition.y, 1)
  expect(fullPosition.fontSize).toBeCloseTo(selectedPosition.fontSize, 1)
  await dwd.frame.getByRole('button', { name: '退出全屏', exact: true }).click()
  await expect.poll(() => viewer.evaluate(element => element.ownerDocument.fullscreenElement === element)).toBe(false)
  await expect.poll(async () => (await canvas.boundingBox()).width).toBeCloseTo(ordinaryBounds.width, 1)
  await expect.poll(async () => (await canvas.boundingBox()).height).toBeCloseTo(ordinaryBounds.height, 1)
  await expect(dwd.frame.locator('.lineage-inspector strong')).toHaveText('person_display_name')
  await search.fill('')
  await showFieldOverview(dwd.frame)
  const beforeDrag = await lineageCanvasText(canvas)
  const rootTitle = dwd.graph.nodes.find(node => node.item_id === chain.target_item_id).name
  const header = beforeDrag.find(row => row.text === rootTitle || (row.text.endsWith('…') && rootTitle.startsWith(row.text.slice(0, -1))))
  expect(header).toBeTruthy()
  const display = beforeDrag.filter(row => row.text === 'person_display_name').at(-1)
  let moved
  let dragGeometry
  try {
    await dragLineageTable(page, canvas, header.text, -30, 30)
    await expect.poll(async () => (await lineageCanvasText(canvas)).find(row => row.text === header.text)?.y).toBeCloseTo(header.y + 30, 1)
    moved = (await lineageCanvasText(canvas)).filter(row => row.text === 'person_display_name').at(-1)
    expect(moved.x).toBeCloseTo(display.x - 30, 1)
    expect(moved.y).toBeCloseTo(display.y + 30, 1)
    await expect.poll(async () => {
      dragGeometry = await lineageCanvasSnapshot(canvas)
      const target = dragGeometry.rows.filter(row => row.text === 'person_display_name').at(-1)
      if (!target) return false
      const scale = target.fontSize / FIELD_FONT_SIZE
      return dragGeometry.paths.some(points => {
        const endpoint = points.at(-1)
        return points.some(point => point.command === 'bezierCurveTo') &&
          Math.abs(endpoint.x - target.x + 12 * scale) < 2 && Math.abs(endpoint.y - target.y) < 2
      })
    }).toBe(true)
  } finally {
    // Retain geometry even when dragging fails before the endpoint assertion.
    dragGeometry = await lineageCanvasSnapshot(canvas)
    moved = dragGeometry.rows.filter(row => row.text === 'person_display_name').at(-1)
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'field-lineage-drag-geometry.json'), JSON.stringify({ before: display, after: moved, ...dragGeometry }, null, 2))
  }
  await dwd.frame.getByRole('button', { name: '自动布局', exact: true }).click()
  await expect(dwd.frame.getByRole('button', { name: '自动布局', exact: true })).toBeEnabled()
  await expect.poll(async () => Math.abs((await lineageCanvasText(canvas)).find(row => row.text === header.text)?.x - header.x)).toBeLessThan(2)
  await expect.poll(async () => Math.abs((await lineageCanvasText(canvas)).find(row => row.text === header.text)?.y - header.y)).toBeLessThan(2)
  await expect.poll(async () => (await lineageCanvasText(canvas)).filter(isFieldLabel).length).toBe(dwd.graph.nodes.length)
  const box = await canvas.boundingBox()
  const fieldRows = (await lineageCanvasText(canvas)).filter(isFieldLabel)
  for (const row of fieldRows) {
    expect(row.fontSize).toBeGreaterThanOrEqual(11 - CANVAS_FONT_EPSILON)
    expect(row.x).toBeGreaterThanOrEqual(0)
    expect(row.x + row.width).toBeLessThanOrEqual(box.width)
    expect(row.y).toBeGreaterThan(row.fontSize)
    expect(row.y).toBeLessThan(box.height)
  }
  writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-field-overview-layout.json'), JSON.stringify({ canvas_width_px: box.width, canvas_height_px: box.height, graph_nodes: dwd.graph.nodes.length, graph_edges: dwd.graph.edges.length, fields_painted: fieldRows.length, min_field_font_px: Math.min(...fieldRows.map(row => row.fontSize)), rows: fieldRows }, null, 2))
  await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-orchestrated-dwd-field-lineage.png'), fullPage: true })
}

async function profileWideLineage(page, env, wide) {
  // addInitScript is page-owned: this page has native Canvas methods rather
  // than the detailed geometry recorder installed on the verification page.
  const clean = await page.context().newPage()
  const errors = []
  clean.on('pageerror', error => errors.push(error.message))
  let requests = 0
  clean.on('request', request => {
    const url = new URL(request.url())
    if (url.pathname === '/api/v1/meta/lineage/graph' && url.searchParams.get('item_id') === String(wide.target_item_id) && url.searchParams.get('granularity') === 'field') requests++
  })
  try {
    await clean.goto(`/manager/data-explorer?locator=${encodeURIComponent(wide.target_locator)}&tab=lineage`)
    const frame = clean.frameLocator('iframe[data-testid="module-iframe"]')
    await expect(frame.getByRole('radio', { name: '字段级', exact: true })).toBeVisible()
    const responseReady = clean.waitForResponse(response => {
      const url = new URL(response.url())
      return url.pathname === '/api/v1/meta/lineage/graph' && url.searchParams.get('granularity') === 'field' &&
        url.searchParams.get('item_id') === String(wide.target_item_id)
    })
    const fields = Array.from({ length: wide.field_count }, (_, index) => `field_${String(index).padStart(4, '0')}`)
    const viewer = frame.locator('.lineage-viewer')
    const initial = await profileLineagePaint(clean, viewer, { mode: 'initial', itemID: wide.target_item_id, fields },
      () => frame.getByText('字段级', { exact: true }).click())
    const response = await responseReady
    expect(response.status()).toBe(200)
    const graph = await response.json()
    expect(graph.granularity).toBe('field')
    expect(String(graph.subject.item_id)).toBe(String(wide.target_item_id))
    expect(graph.truncated).toBe(false)
    expect(initial.timing.responseEndToStablePaintMs).toBeGreaterThanOrEqual(0)
    expect(initial.profile.nodes.some(node => node.callFrame.url.includes('LineageViewer.vue'))).toBe(true)
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-wide-initial.cpuprofile'), JSON.stringify(initial.profile))
    expect(graph.nodes).toHaveLength(1500)
    expect(graph.edges).toHaveLength(1000)
    expect(graph.subject.schema_snapshot_hash).toBe(wide.schema_snapshot_hash)
    const search = frame.getByRole('textbox', { name: '搜索字段', exact: true })
    const samples = []
    for (const field of ['field_0000', 'field_0249', 'field_0499']) {
      await search.fill(field.toUpperCase())
      await expect(frame.locator('.lineage-field-options button')).toHaveCount(2)
      const { timing, profile } = await profileLineagePaint(clean, viewer, { mode: 'focus', field },
        () => frame.getByRole('button', { name: field, exact: true }).click())
      await expect(frame.locator('.lineage-inspector strong')).toHaveText(field)
      expect(profile.samples.length).toBeGreaterThan(0)
      expect(profile.nodes.some(node => node.callFrame.url.includes('LineageViewer.vue'))).toBe(true)
      samples.push({ field, ...timing })
      writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, `transfer-wide-${field}.cpuprofile`), JSON.stringify(profile))
    }
    const layout = await profileLineagePaint(clean, viewer, { mode: 'layout', buttonLabel: '自动布局', fields },
      () => frame.getByRole('button', { name: '自动布局', exact: true }).click())
    expect(layout.profile.nodes.some(node => node.callFrame.url.includes('LineageViewer.vue'))).toBe(true)
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-wide-layout.cpuprofile'), JSON.stringify(layout.profile))
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-wide-native-render.json'), JSON.stringify({
      nodes: graph.nodes.length, edges: graph.edges.length, graphRequests: requests,
      measurement: 'native field-mode event and Resource Timing responseEnd to readable stable paint; native layout event to stable overview paint; CPU sampling enabled; geometry observer absent',
      initial: initial.timing, layout: layout.timing
    }, null, 2))
    expect(requests).toBe(1)
    expect(errors).toEqual([])
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-wide-native-focus.json'), JSON.stringify({
      nodes: graph.nodes.length, edges: graph.edges.length, graphRequests: requests,
      measurement: 'native button event to readable centered Canvas paint and next stable animation frame; CPU sampling enabled; geometry observer absent',
      samples
    }, null, 2))
  } finally {
    await clean.close()
  }
}

async function verifyWideLineage(page, env) {
  const wide = JSON.parse(env.ADDP_ONLINE_WIDE_FIELD_LINEAGE)
  let requests = 0
  const urls = []
  const count = request => {
    const url = new URL(request.url())
    if (url.pathname === '/api/v1/meta/lineage/graph' && url.searchParams.get('item_id') === String(wide.target_item_id) && url.searchParams.get('granularity') === 'field') {
      requests++
      urls.push(url)
    }
  }
  page.on('request', count)
  const started = Date.now()
  try {
    const { graph, frame } = await managerFieldGraph(page, wide.target_locator, wide.target_item_id, 'field_0000')
    const timings = { requestAndInitialRenderMs: Date.now() - started }
    expect(graph.nodes).toHaveLength(1500)
    expect(graph.edges).toHaveLength(1000)
    const responseBytes = Buffer.byteLength(JSON.stringify(graph), 'utf8')
    expect(responseBytes).toBeLessThan(4 * 1024 * 1024)
    for (const edge of graph.edges) {
      expect(edge).not.toHaveProperty('transformation')
      expect(Object.keys(edge.evidence).every(key => ['execution_id', 'write_mode', 'field_lineage_status'].includes(key))).toBe(true)
    }
    expect(graph.subject.schema_snapshot_hash).toBe(wide.schema_snapshot_hash)
    expect(urls[0].searchParams.has('limit')).toBe(false)
    const expectedNodes = wide.item_ids.flatMap(id => Array.from({ length: 500 }, (_, i) => `${id}:field_${String(i).padStart(4, '0')}`)).sort()
    expect(graph.nodes.map(node => `${node.item_id}:${node.field_name}`).sort()).toEqual(expectedNodes)
    const expectedEdges = wide.execution_ids.flatMap((id, hop) => Array.from({ length: 500 }, (_, i) => {
      const field = `field_${String(i).padStart(4, '0')}`
      return `${wide.item_ids[hop]}:${field}:${wide.item_ids[hop + 1]}:${field}:${id}`
    })).sort()
    expect(graph.edges.map(edge => `${edge.source.item_id}:${edge.source.field_name}:${edge.target.item_id}:${edge.target.field_name}:${edge.evidence.execution_id}`).sort()).toEqual(expectedEdges)
    for (const node of graph.nodes) expect(node.schema_snapshot_hash).toBe(wide.schema_hashes[node.item_id])
    const canvas = frame.locator('.lineage-canvas canvas').first()
    const search = frame.getByRole('textbox', { name: '搜索字段', exact: true })
    for (const field of ['field_0000', 'field_0249', 'field_0499']) {
      const focusStarted = Date.now()
      await search.fill(field.toUpperCase())
      await expect(frame.locator('.lineage-field-options button')).toHaveCount(2)
      await frame.getByRole('button', { name: field, exact: true }).click()
      await expect(frame.locator('.lineage-inspector strong')).toHaveText(field)
      const selected = graph.nodes.find(node => node.item_id === wide.target_item_id && node.field_name === field)
      const focus = lineageFieldConnections(graph.edges, lineageNodeId(selected))
      expect(focus.fields.size).toBe(3)
      expect(focus.connections.size).toBe(2)
      await expect.poll(async () => (await lineageCanvasText(canvas)).filter(row => row.text === field).at(-1)?.fontSize).toBeGreaterThanOrEqual(11 - CANVAS_FONT_EPSILON)
      timings[`${field}FocusMs`] = Date.now() - focusStarted
      await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, `transfer-wide-${field}-focus.png`), fullPage: true })
    }
    await search.fill('field_0000')
    await frame.getByRole('button', { name: 'field_0000', exact: true }).click()
    const rootName = graph.nodes.find(node => node.item_id === wide.target_item_id).name
    const before = await lineageCanvasText(canvas)
    const header = before.find(row => row.text === rootName || (row.text.endsWith('…') && rootName.startsWith(row.text.slice(0, -1))))
    expect(header).toBeTruthy()
    const fieldBefore = before.find(row => row.text === 'field_0000' && Math.abs(row.x - header.x) < 1)
    expect(fieldBefore).toBeTruthy()
    await dragLineageTable(page, canvas, header.text, -35, 30)
    await expect.poll(async () => (await lineageCanvasText(canvas)).find(row => row.text === 'field_0000' && Math.abs(row.x - fieldBefore.x + 35) < 1)?.y).toBeCloseTo(fieldBefore.y + 30, 1)
    const geometry = await lineageCanvasSnapshot(canvas)
    const moved = geometry.rows.find(row => row.text === 'field_0000' && Math.abs(row.x - fieldBefore.x + 35) < 1)
    expect(moved.x).toBeCloseTo(fieldBefore.x - 35, 1)
    const scale = moved.fontSize / FIELD_FONT_SIZE
    expect(geometry.paths.some(points => points.some(point => point.command === 'bezierCurveTo') &&
      Math.abs(points.at(-1).x - moved.x + 12 * scale) < 2 && Math.abs(points.at(-1).y - moved.y) < 2)).toBe(true)
    await search.fill('')
    await showFieldOverview(frame)
    const layoutStarted = Date.now()
    await frame.getByRole('button', { name: '自动布局', exact: true }).click()
    await expect(frame.getByRole('button', { name: '自动布局', exact: true })).toBeEnabled()
    await expect.poll(async () => (await lineageCanvasText(canvas)).filter(row => /^field_\d{4}$/.test(row.text)).length).toBe(1500)
    timings.autoLayoutAndDrawMs = Date.now() - layoutStarted
    const box = await canvas.boundingBox()
    const rows = (await lineageCanvasText(canvas)).filter(row => /^field_\d{4}$/.test(row.text))
    for (const row of rows) {
      expect(row.x).toBeGreaterThanOrEqual(0)
      expect(row.x + row.width).toBeLessThanOrEqual(box.width + 1)
      expect(row.y).toBeGreaterThanOrEqual(0)
      expect(row.y).toBeLessThanOrEqual(box.height)
    }
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-wide-field-lineage.png'), fullPage: true })
    const refocusStarted = Date.now()
    await search.fill('FIELD_0499')
    await frame.getByRole('button', { name: 'field_0499', exact: true }).click()
    await expect.poll(async () => (await lineageCanvasText(canvas)).filter(row => row.text === 'field_0499').at(-1)?.fontSize).toBeGreaterThanOrEqual(11 - CANVAS_FONT_EPSILON)
    timings.refocusAfterLayoutMs = Date.now() - refocusStarted
    expect(requests).toBe(1)
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-wide-field-layout.json'), JSON.stringify({ ...timings, responseBytes, graphRequests: requests, nodes: graph.nodes.length, edges: graph.edges.length, geometry, rows }, null, 2))
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-wide-after-layout-focus.png'), fullPage: true })
    await profileWideLineage(page, env, wide)
  } finally {
    page.off('request', count)
  }
}

async function taskExecutionIdentities(api) {
  const listing = await json(await api.get('/api/v1/transfer/task-definitions?page=1&page_size=100'), 'read definitions before/after checks')
  expect(listing.total).toBe(listing.items.length)
  const tasks = listing.items.map(task => Number(task.id)).sort((left, right) => left - right)
  const executions = []
  for (const id of tasks) {
    const payload = await json(await api.get(`/api/v1/transfer/task-definitions/${id}/executions?page=1&page_size=100`), 'read execution identities')
    const items = executionItems(payload)
    if (payload.total !== undefined) expect(payload.total).toBe(items.length)
    executions.push([id, items.map(item => item.execution_id).sort()])
  }
  return { tasks, executions }
}

async function verifyTaskConfigChecks(page, api, env, browserIdentity) {
  const before = await taskExecutionIdentities(api)
  const forbiddenRequests = []
  const checkRequests = []
  // A transparent safety guard: checks reach the real Gateway and owner.
  // No save/run/scan or business preview may escape this unsaved draft.
  const guard = async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (request.method() === 'POST' && path === '/api/v1/transfer/task-config-checks') {
      checkRequests.push(request.postDataJSON())
    } else if (!isReadonlyTaskConfigCheckRequest(request.method(), path)) {
      forbiddenRequests.push({ method: request.method(), path })
      return route.abort('blockedbyclient')
    }
    return route.continue()
  }
  await page.route('**/api/v1/**', guard)
  try {
    await page.goto('/transfer/tasks/create')
    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    const wizard = frame.getByTestId('transfer-task-wizard')
    await expect(wizard).toHaveAttribute('data-step', '0')
    await selectSearchResult(frame.getByTestId('task-source-picker'), env.ADDP_ONLINE_TRANSFER_SQL_ETL_SOURCE_TABLE, env.ADDP_ONLINE_TEST_ENGINE_NAME)
    await expect(frame.getByTestId('task-query-source-toggle').getByRole('switch')).not.toBeChecked()
    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '1')
    await chooseSelectOption(frame, frame.getByTestId('task-target-engine'), env.ADDP_ONLINE_TEST_ENGINE_NAME)
    await selectSearchResult(frame.getByTestId('task-target-parent'), 'public', 'public')
    await frame.getByTestId('task-target-table').fill('addp_online_transfer_config_check')
    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '2')
    const mappings = frame.getByTestId('task-field-mappings')
    // Keep only the fixture's string field. Other scalar casts are outside this check.
    for (const field of ['id', 'status', 'amount', 'internal_note']) {
      const row = mappings.locator('.el-table__row').filter({ hasText: new RegExp(`^\\s*${field}\\s*\\(`) })
      await expect(row).toHaveCount(1)
      await row.getByRole('button', { name: '删除', exact: true }).click()
    }
    await expect(mappings.locator('.el-table__row')).toHaveCount(1)
    await expect(mappings).toContainText('region')
    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '3')
    await frame.getByTestId('task-name').fill(`${env.ADDP_ONLINE_TRANSFER_SQL_ETL_TASK_NAME}_check`)
    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '4')

    async function check(status, code, physical) {
      const panel = frame.getByTestId('task-config-check-report')
      await expect(panel).toHaveCount(0)
      await frame.getByRole('button', { name: '查看详情', exact: true }).click()
      const submitted = JSON.parse(await frame.locator('.json-preview').innerText())
      expect(submitted.config.source).not.toHaveProperty('query')
      expect(submitted.config.target.name).toBe('addp_online_transfer_config_check')
      const responsePromise = page.waitForResponse(response => response.request().method() === 'POST' &&
        new URL(response.url()).pathname === '/api/v1/transfer/task-config-checks')
      await frame.getByTestId('task-config-check').click()
      const response = await responsePromise
      expect(response.status()).toBe(200)
      expect(response.headers()['cache-control']).toBe('no-store')
      expect(response.request().postDataJSON()).toEqual(submitted)
      const report = await response.json()
      expect(report.schema_version).toBe('addp.transfer_task_config_check/v1')
      expect(String(report.tenant_id)).toBe(browserIdentity.tenantID)
      expect(report.principal_id).toBe(browserIdentity.principalID)
      expect(report.status).toBe(status)
      expect(report.config_hash).toMatch(/^[a-f0-9]{64}$/)
      expect(report.binding_hash).toMatch(/^[a-f0-9]{64}$/)
      expect(report.checked).toContain('provider_write_definition')
      expect(report.facts).toContainEqual(expect.objectContaining({ role: 'source', engine_id: Number(env.ADDP_ONLINE_TEST_ENGINE_ID), schema_coverage: 'complete' }))
      expect(report.facts).toContainEqual(expect.objectContaining({ role: 'target', engine_id: Number(env.ADDP_ONLINE_TEST_ENGINE_ID) }))
      const sourceFact = report.facts.find(fact => fact.role === 'source')
      expect(sourceFact.meta_item_id).toBeGreaterThan(0)
      expect(sourceFact.snapshot_hash).toMatch(/^[a-f0-9]{64}$/)
      expect(sourceFact.engine_facts_hash).toMatch(/^[a-f0-9]{64}$/)
      expect(Number.isFinite(Date.parse(report.observed_at))).toBe(true)
      expect(report.diagnostics).toContainEqual(expect.objectContaining({ status, code, config_path: '/config/transforms/0/fields/0', target_field: 'region', physical_type: physical }))
      expect(report.not_checked).toEqual(expect.arrayContaining(['business_rows', 'source_query', 'replace_target_side_effects']))
      expect(report.runtime_checks_required).toContain('per_value_encoding')
      await expect(panel).toBeVisible()
      await expect(panel).toContainText('/config/transforms/0/fields/0')
      await expect(panel).toContainText(physical)
      await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, `transfer-config-check-${status}.png`), fullPage: true })
    }
    await check('supported', 'source_assignment_supported', 'TEXT')
    async function editMapping() {
      await frame.getByRole('button', { name: '上一步', exact: true }).click()
      await expect(wizard).toHaveAttribute('data-step', '3')
      await frame.getByRole('button', { name: '上一步', exact: true }).click()
      await expect(wizard).toHaveAttribute('data-step', '2')
      return frame.getByTestId('task-field-mappings').locator('.el-table__row')
    }
    async function review() {
      await frame.getByTestId('task-wizard-next').click()
      await expect(wizard).toHaveAttribute('data-step', '3')
      await frame.getByTestId('task-wizard-next').click()
      await expect(wizard).toHaveAttribute('data-step', '4')
    }
    const row = await editMapping()
    await chooseSelectOption(frame, row.locator('.el-select').nth(2), 'JSON')
    await review()
    await check('unknown', 'json_representation_not_proven', 'JSONB')
    await editMapping()
    await frame.getByRole('textbox', { name: '默认值', exact: true }).fill('not-valid-json')
    await review()
    await check('unsupported', 'constant_encoding_invalid', 'JSONB')
    expect(checkRequests).toHaveLength(3)
    expect(forbiddenRequests).toEqual([])
    await frame.getByRole('button', { name: '取消', exact: true }).click()
    await frame.getByRole('dialog').getByRole('button', { name: '确定', exact: true }).click()
    await expect(wizard).toHaveAttribute('data-step', '0')
    expect(await taskExecutionIdentities(api)).toEqual(before)
    return {
      statuses: ['supported', 'unknown', 'unsupported'], requests: 3,
      config_changed_report_cleared: true, definitions_unchanged: true,
      executions_unchanged: true, forbidden_requests: 0, draft_cancelled: true
    }
  } finally {
    await page.unroute('**/api/v1/**', guard)
  }
}

async function verifyWriteFailureDetails(page, api, env) {
  const failures = JSON.parse(env.ADDP_ONLINE_TRANSFER_WRITE_FAILURES)
  expect(Object.keys(failures).sort()).toEqual(['clickhouse', 'doris'])
  const translations = JSON.parse(readFileSync(resolve(env.ADDP_ONLINE_REPOSITORY, 'common-frontend/basic/src/i18n/zh-cn.json'), 'utf8'))
  const translate = (key, params = {}) => key.split('.').reduce((value, part) => value?.[part], translations)?.replace(/\{(\w+)\}/g, (_, key) => params[key])
  let verified = 0
  for (const engine of ['doris', 'clickhouse']) {
    expect(Object.keys(failures[engine].cases).sort()).toEqual(['invalid_json', 'late_execute_failure'])
    for (const scenario of ['late_execute_failure', 'invalid_json']) {
      const proof = failures[engine].cases[scenario]
      const execution = await json(await api.get(`/api/v1/transfer/executions/${proof.execution_id}`), 'read failed Transfer execution')
      expect(execution.execution_id).toBe(proof.execution_id)
      expect(execution.task_id).toBe(proof.task_id)
      expect(execution.status).toBe('failed')
      expect(execution.records_written).toBe(0)
      expect(execution.error_details).toEqual(proof.error_details)
      expect(execution.error_msg).toBeUndefined()
      expect(execution.error_details.message).toBeUndefined()
      expect(failures[engine].physical[scenario].rows).toBe(scenario === 'late_execute_failure' ? 1001 : 1)
      expect(execution.error_details.diagnostic.target_change_possible).toBe(true)
      expect(execution.error_details.diagnostic.reason).toBe(scenario === 'invalid_json' ? 'json_invalid' : 'table_write_failed')
      if (scenario === 'invalid_json') expect(execution.error_details.diagnostic.write).toEqual({ column_index: 2, declared_type: 'json' })
      else expect(execution.error_details.diagnostic.write).toBeUndefined()
      const presentation = executionFailurePresentation(execution.error_details, translate)
      expect(typeof presentation.reason).toBe('string')
      expect(presentation.reason.length).toBeGreaterThan(0)
      await page.goto(`/transfer/executions/${proof.execution_id}`)
      const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
      await expect(frame.locator('.execution-detail .el-tag').first()).toHaveText('failed')
      const alert = frame.locator('.execution-failure')
      await expect(alert).toBeVisible()
      await expect(alert.locator('h4')).toHaveText(presentation.reason)
      await expect(alert).toContainText(presentation.action)
      await expect(alert).toContainText(presentation.targetWarning)
      if (scenario === 'invalid_json') await expect(alert).toContainText(presentation.write)
      await expect(alert).toContainText(proof.execution_id)
      if (presentation.code) await expect(alert).toContainText(presentation.code)
      await expect(alert).not.toContainText('synthetic constraint failure')
      await expect(alert).not.toContainText('INSERT INTO')
      await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, `transfer-${engine}-${scenario}.png`), fullPage: true })
      verified++
    }
  }
  expect(verified).toBe(4)
  return verified
}

async function verifyHeaderFailureDetails(page, env) {
  const failures = JSON.parse(env.ADDP_ONLINE_TRANSFER_HEADER_FAILURES)
  expect(Object.keys(failures).sort()).toEqual(['csv', 'tsv'])
  const messages = {
    csv: ['第 2 列的表头为空。', '为第 2 列补充列名后重试。'],
    tsv: ['第 2 列与第 1 列的表头重名。', '为重名列使用不同的列名后重试。']
  }
  for (const [format, [title, action]] of Object.entries(messages)) {
    const proof = failures[format]
    const detailPath = `/api/v1/transfer/executions/${proof.execution_id}`
    const [response] = await Promise.all([
      page.waitForResponse(result => result.request().method() === 'GET' && new URL(result.url()).pathname === detailPath),
      page.goto(`/transfer/executions/${proof.execution_id}`)
    ])
    const execution = await json(response, 'read failed header execution from the page')
    expect(execution).toMatchObject({
      execution_id: proof.execution_id, task_id: proof.task_id, status: 'failed', records_read: 0, records_written: 0
    })
    expect(execution.error_details).toEqual(proof.error_details)
    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    const panel = frame.getByRole('alert', { name: '执行失败诊断' })
    await expect(panel.locator('h4')).toHaveText(title)
    await expect(panel).toContainText(action)
    await expect(panel).toContainText(proof.execution_id)
    await expect(panel).toContainText('delimited_header_invalid')
    await expect(panel).not.toContainText('private_header_label')
    await page.screenshot({ path: resolve(env.ADDP_ONLINE_ARTIFACT_DIR, `transfer-header-${format}.png`), fullPage: true })
  }
  return Object.keys(messages).length
}

test('browser verifies CSV and TSV header failure details', async ({ page }) => {
  const env = process.env
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  const token = await login(page, env.ADDP_ONLINE_TEST_USER_USERNAME, env.ADDP_ONLINE_TEST_USER_PASSWORD, '/')
  const api = await request.newContext({
    baseURL: env.GATEWAY_URL,
    extraHTTPHeaders: { Authorization: `Bearer ${token}` }
  })
  try {
    const actor = identity(await json(await api.get('/api/v1/system/auth/context'), 'read browser AuthContext'))
    expect(actor.principalType).toBe('user')
    expect(actor.contextType).toBe('tenant')
    const errors = []
    page.on('pageerror', error => errors.push(error.message))
    const verified = await verifyHeaderFailureDetails(page, env)
    expect(errors).toEqual([])
    const cases = JSON.parse(env.ADDP_ONLINE_TRANSFER_HEADER_FAILURES)
    const report = {
      schema_version: 'addp.transfer-delimited-headers-browser/v1',
      suite: 'transfer-delimited-headers',
      result: 'passed',
      run_id: env.ADDP_ONLINE_TEST_RUN_ID,
      tenant_id: actor.tenantID,
      principal_id: actor.principalID,
      header_failure_details_verified: verified,
      execution_ids: Object.fromEntries(Object.entries(cases).map(([format, proof]) => [format, proof.execution_id]))
    }
    writeFileSync(resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-delimited-headers-browser.json'), JSON.stringify(report), 'utf8')
  } finally {
    await api.dispose()
  }
})

test('browser executes SQL ETL and verifies native field lineage in Manager', async ({ page, browser }) => {
  test.setTimeout(360_000)
  await observeLineageCanvas(page)
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  const env = environment()
  const expectedStatement = `SELECT "id", "region", "amount" FROM "public"."${env.ADDP_ONLINE_TRANSFER_SQL_ETL_SOURCE_TABLE}" WHERE "status" = :p1 AND "amount" >= :p2`
  const api = await request.newContext({
    baseURL: env.GATEWAY_URL,
    extraHTTPHeaders: { Authorization: `Bearer ${env.ADDP_ONLINE_TEST_USER_ACCESS_TOKEN}` }
  })
  const failedResponses = []
  const consoleErrors = []

  let taskID = 0
  let taskDeleted = false
  try {
    const apiIdentity = identity(await json(await api.get('/api/v1/system/auth/context'), 'read API AuthContext'))
    expect(apiIdentity.principalType).toBe('user')
    expect(apiIdentity.contextType).toBe('tenant')
    expect(apiIdentity.tenantID).toBe(env.ADDP_ONLINE_TEST_TENANT_ID)
    for (const permission of [
      'meta.catalog.read',
      'meta.lineage.read',
      'manager.data_item.read',
      'manager.content.read',
      'transfer.task.create',
      'transfer.task.delete',
      'transfer.task.execute',
      'transfer.task.read'
    ]) {
      expect(apiIdentity.permissions.has(permission), `missing permission ${permission}`).toBe(true)
    }
    expect(apiIdentity.permissions.has('catalog.entry.read')).toBe(false)

    const browserAccessToken = await login(page, env.ADDP_ONLINE_TEST_USER_USERNAME, env.ADDP_ONLINE_TEST_USER_PASSWORD, "/")
    const browserAPI = await request.newContext({
      baseURL: env.GATEWAY_URL,
      extraHTTPHeaders: { Authorization: `Bearer ${browserAccessToken}` }
    })
    const browserIdentity = identity(await json(await browserAPI.get('/api/v1/system/auth/context'), 'read browser AuthContext'))
    expect(browserIdentity.principalID).toBe(apiIdentity.principalID)
    expect(browserIdentity.tenantID).toBe(apiIdentity.tenantID)
    await browserAPI.dispose()

    // Signed-out bootstrap precedes the verified User session; inspect every business request from here.
    page.on('pageerror', error => consoleErrors.push(error.message))
    page.on('response', response => {
      const pathname = new URL(response.url()).pathname
      if (pathname.startsWith('/api/v1/') && response.status() >= 400) {
        failedResponses.push({ pathname, status: response.status() })
      }
    })
    page.on('console', message => {
      if (message.type() === 'error') consoleErrors.push(message.text())
    })
    // Separate browser context and User: the execution consumer keeps its exact minimum role.
    expect(apiIdentity.permissions.has('system.engine.read')).toBe(false)
    const checkContext = await browser.newContext({ baseURL: process.env.CONSOLE_URL || 'http://127.0.0.1:5170' })
    let configChecks
    try {
      const checkPage = await checkContext.newPage()
      await checkPage.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
      const checkToken = await login(checkPage, env.ADDP_ONLINE_TRANSFER_CHECK_USER_USERNAME, env.ADDP_ONLINE_TRANSFER_CHECK_USER_PASSWORD, '/transfer/tasks/create')
      checkPage.on('pageerror', error => consoleErrors.push(error.message))
      checkPage.on('response', response => {
        const pathname = new URL(response.url()).pathname
        if (pathname.startsWith('/api/v1/') && response.status() >= 400) failedResponses.push({ pathname, status: response.status() })
      })
      checkPage.on('console', message => {
        if (message.type() === 'error') consoleErrors.push(message.text())
      })
      const checkAPI = await request.newContext({ baseURL: env.GATEWAY_URL, extraHTTPHeaders: { Authorization: `Bearer ${checkToken}` } })
      let checker
      try {
        const subject = await json(await checkAPI.get('/api/v1/system/auth/context'), 'read dedicated precheck AuthContext')
        checker = identity(subject)
        expect(checker.principalType).toBe('user')
        expect(checker.contextType).toBe('tenant')
        expect(checker.tenantID).toBe(apiIdentity.tenantID)
        expect(checker.principalID).not.toBe(apiIdentity.principalID)
        expect(subject.authorization.role_assignments.map(role => role.role_key).sort()).toEqual(['online.external_online_transfer_precheck', 'tenant.infrastructure_administrator'])
        for (const permission of ['transfer.task.create', 'meta.catalog.read', 'system.engine.read']) expect(checker.permissions.has(permission)).toBe(true)
        expect(checker.permissions.has('transfer.task.execute')).toBe(false)
        expect(checker.permissions.has('transfer.task.read')).toBe(false)
      } finally {
        await checkAPI.dispose()
      }
      configChecks = { ...await verifyTaskConfigChecks(checkPage, api, env, checker), separate_identity_verified: true }
    } finally {
      await checkContext.close()
    }
    await page.goto('/transfer/tasks/create')

    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    const wizard = frame.getByTestId('transfer-task-wizard')
    await expect(wizard).toHaveAttribute('data-step', '0')
    await selectSearchResult(
      frame.getByTestId('task-source-picker'),
      env.ADDP_ONLINE_TRANSFER_SQL_ETL_SOURCE_TABLE,
      env.ADDP_ONLINE_TEST_ENGINE_NAME
    )

    const queryToggle = frame.getByTestId('task-query-source-toggle')
    await queryToggle.locator('.el-switch__core').click()
    await expect(queryToggle.getByRole('switch')).toBeChecked()
    await expect(frame.getByTestId('task-query-language-fixed')).toHaveText('SQL')
    await expect(frame.getByTestId('task-query-language-select')).toHaveCount(0)
    const builder = frame.getByTestId('relational-sql-builder')
    await expect(builder).toBeVisible()
    await expect(builder.locator('.el-radio-group')).toHaveCount(0)
    await builder.getByTestId('sql-clear-selected-fields').click()
    await selectOutputField(builder, 'id')
    await selectOutputField(builder, 'region')
    await selectOutputField(builder, 'amount')

    await builder.getByTestId('sql-add-filter').click()
    const statusFilter = builder.getByTestId('sql-filter-0')
    await chooseSelectOption(frame, statusFilter.getByTestId('sql-filter-field'), 'status')
    await statusFilter.getByPlaceholder('输入值').fill('active')

    await builder.getByTestId('sql-add-filter').click()
    const amountFilter = builder.getByTestId('sql-filter-1')
    await chooseSelectOption(frame, amountFilter.getByTestId('sql-filter-field'), 'amount')
    await chooseSelectOption(frame, amountFilter.getByTestId('sql-filter-operator'), '大于等于')
    await amountFilter.getByPlaceholder('输入值').fill('100')

    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '1')
    await chooseSelectOption(frame, frame.getByTestId('task-target-engine'), env.ADDP_ONLINE_TEST_ENGINE_NAME)
    await selectSearchResult(frame.getByTestId('task-target-parent'), 'public', 'public')
    await frame.getByTestId('task-target-table').fill(env.ADDP_ONLINE_TRANSFER_SQL_ETL_TARGET_TABLE)
    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '2')

    const mappings = frame.getByTestId('task-field-mappings')
    await expect(mappings.locator('.el-table__row')).toHaveCount(3)
    await expect(mappings).toContainText('id')
    await expect(mappings).toContainText('region')
    await expect(mappings).toContainText('amount')
    await expect(mappings).not.toContainText('status')
    await expect(mappings).not.toContainText('internal_note')
    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '3')

    await frame.getByTestId('task-name').fill(env.ADDP_ONLINE_TRANSFER_SQL_ETL_TASK_NAME)
    await expect(frame.getByTestId('task-load-mode').locator('input[value="snapshot"]')).toBeChecked()
    await frame.getByTestId('task-wizard-next').click()
    await expect(wizard).toHaveAttribute('data-step', '4')
    await expect(frame.getByTestId('task-review-step')).toContainText(env.ADDP_ONLINE_TRANSFER_SQL_ETL_TASK_NAME)

    const createResponse = page.waitForResponse(response => {
      const url = new URL(response.url())
      return response.request().method() === 'POST' && url.pathname === '/api/v1/transfer/task-definitions'
    })
    await frame.getByTestId('task-submit').click()
    const confirmDialog = frame.getByRole('dialog')
    await expect(confirmDialog).toBeVisible()
    await confirmDialog.locator('.el-button--primary').click()
    const createdResponse = await createResponse
    expect(createdResponse.status()).toBe(201)
    const created = await createdResponse.json()
    taskID = Number(created?.id)
    expect(Number.isInteger(taskID) && taskID > 0).toBe(true)

    const execution = await waitForExecution(api, taskID, 1, 2)
    expect(Number(execution.records_read)).toBe(2)
    const taskPayload = await json(await api.get(`/api/v1/transfer/task-definitions/${taskID}`), 'read Transfer task')
    expect(taskPayload?.config?.source?.query).toEqual({
      language: 'sql',
      statement: expectedStatement,
      parameters: { p1: 'active', p2: '100' }
    })
    const mappingsPayload = taskPayload?.config?.transforms
      ?.find(transform => transform?.type === 'field_mapping')?.fields
    expect(mappingsPayload?.map(mapping => mapping.source)).toEqual(['id', 'region', 'amount'])
    expect(taskPayload?.config?.target?.policy?.apply_mode).toBe('replace')
    await verifyManagerLineage(page, api, env, execution)
    await verifyWideLineage(page, env)

    await json(await api.delete(`/api/v1/transfer/task-definitions/${taskID}`), 'delete Transfer task')
    const deleted = await api.get(`/api/v1/transfer/task-definitions/${taskID}`)
    expect(deleted.status()).toBe(404)
    taskDeleted = true

    const writeFailureDetailsVerified = await verifyWriteFailureDetails(page, api, env)
    const headerFailureDetailsVerified = await verifyHeaderFailureDetails(page, env)

    const unexpectedResponses = failedResponses.filter(response => !(
      taskDeleted && response.status === 404 && response.pathname === `/api/v1/transfer/task-definitions/${taskID}`
    ))
    expect(unexpectedResponses).toEqual([])
    expect(consoleErrors).toEqual([])

    writeFileSync(
      resolve(env.ADDP_ONLINE_ARTIFACT_DIR, 'transfer-relational-sql-etl-browser.json'),
      `${JSON.stringify({
        schema_version: 'addp.transfer-relational-sql-etl-browser/v7',
        suite: 'transfer-relational-sql-etl',
        run_id: env.ADDP_ONLINE_TEST_RUN_ID,
        result: 'passed',
        tenant_id: env.ADDP_ONLINE_TEST_TENANT_ID,
        task_name: env.ADDP_ONLINE_TRANSFER_SQL_ETL_TASK_NAME,
        query_language: 'sql',
        language_selector_hidden: true,
        projected_fields: ['id', 'region', 'amount'],
        parameter_count: 2,
        records_read: 2,
        records_written: 2,
        target_row_count: 2,
        task_deleted: true,
        config_checks: configChecks,
        manager_field_graph_verified: true,
        query_field_lineage_verified: true,
        manager_mongodb_field_graph_verified: true,
        manager_orchestrated_field_graph_verified: true,
        manager_evolved_schema_verified: true,
        manager_wide_field_graph_verified: true,
        write_failure_details_verified: writeFailureDetailsVerified,
        header_failure_details_verified: headerFailureDetailsVerified
      })}\n`,
      'utf8'
    )
  } finally {
    if (taskID > 0 && !taskDeleted) {
      const response = await api.delete(`/api/v1/transfer/task-definitions/${taskID}`)
      if (![200, 404].includes(response.status())) {
        throw new Error(`cleanup Transfer task returned HTTP ${response.status()}`)
      }
    }
    await api.dispose()
  }
})

test('Manager object upload submits its actual automatic Meta scan', async () => {
  const artifactDir = process.env.ADDP_ONLINE_ARTIFACT_DIR
  const input = JSON.parse(readFileSync(resolve(artifactDir, 'manager-object-upload-input.json'), 'utf8'))
  const api = await request.newContext({ baseURL: process.env.GATEWAY_URL, extraHTTPHeaders: {
    Authorization: `Bearer ${process.env.ADDP_ONLINE_TEST_USER_ACCESS_TOKEN}`
  } })
  try {
    const actor = identity(await json(await api.get('/api/v1/system/auth/context'), 'read upload User'))
    expect(actor.principalType).toBe('user')
    expect(actor.tenantID).toBe(process.env.ADDP_ONLINE_TEST_TENANT_ID)
    expect(actor.permissions.has('manager.data_item.create')).toBe(true)
    const form = new FormData()
    form.append('target_node_locator', input.target_node_locator)
    for (const name of input.files) {
      const content = readFileSync(resolve(artifactDir, 'manager-object-upload', name))
      form.append('files', new Blob([content], { type: name.endsWith('.csv') ? 'text/csv' : 'application/octet-stream' }), name)
    }
    const response = await api.post('/api/v1/manager/uploads', { multipart: form })
    expect(response.status()).toBe(201)
    const submission = await json(response, 'upload actual objects')
    expect(Object.keys(submission).sort()).toEqual(['files', 'scan_execution_id', 'target_node_locator'])
    for (const file of submission.files) expect(Object.keys(file).sort()).toEqual(['file_name', 'locator'])
    expect(submission.target_node_locator).toBe(input.target_node_locator)
    expect(submission.files.map(file => file.file_name).sort()).toEqual([...input.files].sort())
    expect(submission.scan_execution_id).toMatch(/^[0-9a-f-]{36}$/)
    writeFileSync(resolve(artifactDir, 'manager-object-upload-api.json'), JSON.stringify({
      schema_version: 'addp.manager-object-upload-api/v1', run_id: process.env.ADDP_ONLINE_TEST_RUN_ID,
      principal_id: actor.principalID, tenant_id: actor.tenantID, submission
    }))
  } finally {
    await api.dispose()
  }
})

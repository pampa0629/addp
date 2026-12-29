import { expect, test } from '@playwright/test'
import { controlFixture } from './fixture-control.js'
import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { pathToFileURL } from 'node:url'
import { readFileSync, statSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { browserAPIFromResponse, identity as parseIdentity, json, login, matchesRedirectURL } from './transfer-browser-support.js'

test.use({ screenshot: 'off', trace: 'off', video: 'off' })

const frame = page => page.frameLocator('iframe[data-testid="module-iframe"]')
const path = response => new URL(response.url()).pathname
const expectedRows = Array.from({ length: 41 }, (_, i) => 'station-' + String(i + 1).padStart(3, '0'))
const responseTimeout = { timeout: 180000 }

function fixtureCommand(...args) {
  controlFixture(resolve('../..'), args.join(' '))
}

async function bindWarehouse(browser, dir) {
  const draft = JSON.parse(readFileSync(resolve(dir, 'cutover.json')))
  const context = await browser.newContext()
  try {
    const page = await context.newPage()
    page.setDefaultTimeout(20000)
    let token
    try {
      token = await login(page, process.env.ADDP_ONLINE_ICEBERG_AUTHORIZER_USERNAME,
        process.env.ADDP_ONLINE_ICEBERG_AUTHORIZER_PASSWORD, '/system/engines')
    } catch {
      throw new Error('disposable warehouse administrator failed to sign in')
    }
    const auth = await context.request.get(process.env.GATEWAY_URL + '/api/v1/system/auth/context', {
      headers: { Authorization: 'Bearer ' + token }, timeout: 10000
    })
    expect(auth.status()).toBe(200)
    const actual = parseIdentity(await auth.json())
    expect(actual).toMatchObject({ principalType: 'user', contextType: 'tenant',
      principalID: draft.issuer, tenantID: draft.tenant })
    expect(actual.principalID).not.toBe(draft.recipient)

    const body = frame(page)
    await body.getByRole('button', { name: /^(注册通用引擎|Register General Engine)$/ }).click()
    const dialog = body.getByRole('dialog', { name: /^(新建通用引擎|New General Engine)$/ })
    await dialog.locator('.engine-type-search input').fill('Iceberg')
    console.log('Warehouse administrator opened the System registration form')
    await dialog.getByRole('button', { name: 'Iceberg REST Catalog', exact: true }).click()
    await dialog.getByPlaceholder(/输入引擎名称|Enter resource name/).fill('IcebergLake')
    const fields = [
      [/^(REST Catalog 地址|REST Catalog URL)$/, 'catalog_uri'],
      [/^(Warehouse 名称|Warehouse)$/, 'warehouse'],
      [/^(OAuth 客户端标识|OAuth client ID)$/, 'client_id'],
      [/^(OAuth 客户端密钥|OAuth client secret)$/, 'client_secret'],
      [/^(OAuth 授权范围|OAuth scope)$/, 'oauth_scope'],
      [/^(Bucket|存储桶)$/, 'bucket'],
      [/^(Warehouse 前缀|Warehouse prefix)$/, 'prefix']
    ]
    for (const [label, field] of fields) {
      const input = dialog.locator('.el-form-item').filter({ hasText: label }).locator('input')
      try {
        await input.fill(draft.catalog[field])
      } catch {
        throw new Error('could not fill Warehouse form field ' + field)
      }
    }
    const storage = dialog.locator('.el-form-item__label').filter({
      hasText: /^(底层存储引擎|Storage engine)$/
    }).locator('xpath=ancestor::div[contains(concat(" ", normalize-space(@class), " "), " el-form-item ")][1]')
    await storage.locator('.el-select').click()
    await body.getByRole('option', { name: draft.store_name, exact: true }).click()
    console.log('Warehouse administrator selected ' + draft.store_name)

    async function save() {
      const posted = page.waitForResponse(r => path(r) === '/api/v1/system/engines' && r.request().method() === 'POST')
      posted.catch(() => {})
      await dialog.getByRole('button', { name: /^(保存|Save)$/ }).click()
      const reply = await posted
      expect(reply.request().postDataJSON().connection_info.storage_engine_id).toBe(draft.store)
      return reply
    }
    const conflict = await save()
    expect(conflict.status()).toBe(409)
    const { error } = await conflict.json()
    expect(error).toContain(draft.source.name)
    await expect(body.locator('.el-message--error')).toContainText(draft.source.name)
    console.log('System rejected the initial binding with the exact physical path')
    fixtureCommand('resolve-conflict')
    const created = await save()
    expect(created.status()).toBe(201)
    console.log('System registered the Iceberg Catalog on ' + draft.storage_provider)
    const engine = await created.json()
    expect(engine.id).toBeGreaterThan(0)
    await expect(dialog).toBeHidden()
    fixtureCommand('complete-binding', String(engine.id))
    const transition = JSON.parse(readFileSync(resolve(dir, 'binding-transition.json')))
    expect(transition.catalog_engine).toBe(engine.id)
    const registration = { ...transition, registration_http: created.status() }

    const enginePath = '/api/v1/system/engines/' + engine.id
    const binding = async () => {
      const reply = await context.request.get(process.env.GATEWAY_URL + enginePath, {
        headers: { Authorization: 'Bearer ' + token }, timeout: 10000
      })
      expect(reply.status()).toBe(200)
      const payload = await reply.json()
      const current = payload.data ?? payload
      const { storage_engine_id, bucket, prefix } = current.connection_info
      return { id: current.id, version: current.version, storage_engine_id, bucket, prefix }
    }
    const original = await binding()
    expect(original).toEqual({
      id: engine.id, version: expect.any(Number), storage_engine_id: draft.store,
      bucket: draft.catalog.bucket, prefix: draft.catalog.prefix
    })
    const row = body.getByRole('row', { name: /\bIcebergLake\b/ })
    await row.getByRole('button', { name: /^(编辑|Edit)$/ }).click()
    const editDialog = body.getByRole('dialog', { name: /^(编辑引擎|Edit Engine)$/ })
    const prefix = editDialog.locator('.el-form-item').filter({ hasText: /^(Warehouse 前缀|Warehouse prefix)$/ }).locator('input')
    await expect(prefix).toHaveValue(original.prefix)
    await prefix.fill(draft.source.neighbor_prefix)
    const updated = page.waitForResponse(r => path(r) === enginePath && r.request().method() === 'PUT')
    updated.catch(() => {})
    await editDialog.getByRole('button', { name: /^(保存|Save)$/ }).click()
    const rejected = await updated
    const { version, connection_info: submitted } = rejected.request().postDataJSON()
    expect({ version, storage_engine_id: submitted.storage_engine_id, bucket: submitted.bucket, prefix: submitted.prefix })
      .toEqual({ version: original.version, storage_engine_id: original.storage_engine_id,
        bucket: original.bucket, prefix: draft.source.neighbor_prefix })
    expect(rejected.status()).toBe(409)
    expect((await rejected.json()).error.includes(draft.source.neighbor_name)).toBe(true)
    await expect(body.locator('.el-message--error')).toContainText(draft.source.neighbor_name)
    await expect(editDialog).toBeVisible()
    expect(await binding()).toEqual(original)
    fixtureCommand('verify-edit-conflict')
    const target = JSON.parse(readFileSync(resolve(dir, 'edit-conflict-target.json')))
    console.log('System rejected the Warehouse edit, retained the original binding and kept the target Grant effective')
    return {
      ...registration, conflict_http: conflict.status(),
      edit_conflict: {
        update_http: rejected.status(), conflict_path: draft.source.neighbor_name, original_binding: original,
        saved_binding_unchanged: true, ...target
      }
    }
  } finally {
    await context.close()
  }
}

async function openQuery(page, name, sql) {
  await page.goto('/develop/sql?action=create')
  const body = frame(page)
  const selector = body.locator('.workbench-toolbar .engine-select')
  await selector.click()
  await body.getByRole('option').filter({ hasText: name }).click()
  await expect(selector).toContainText(name)
  await body.locator('.monaco-editor').click({ position: { x: 70, y: 20 } })
  await page.keyboard.press('ControlOrMeta+A')
  await page.keyboard.insertText(sql)
}

async function runWorkbenchQuery(page, engine, sql) {
  const workbench = frame(page)
  const preflight = page.waitForResponse(r => path(r) === '/api/v1/develop/query-preflight' && r.request().method() === 'POST')
  const posted = page.waitForResponse(r => path(r) === '/api/v1/develop/executions' && r.request().method() === 'POST', responseTimeout)
  const terminal = page.waitForResponse(async r => {
    if (!/^\/api\/v1\/develop\/executions\/[^/]+\/result$/.test(path(r)) || !r.ok()) return false
    const response = await posted
    if (!response.ok()) return false
    const { execution_id: id } = await response.json()
    return path(r) === `/api/v1/develop/executions/${id}/result`
      && ['success', 'failed', 'timeout', 'cancelled'].includes((await r.json()).status)
  }, responseTimeout)
  // A preflight or submission refusal does not create a terminal execution.
  posted.catch(() => {})
  terminal.catch(() => {})
  await workbench.locator('.toolbar-actions').getByRole('button', { name: /^(执行|Execute)$/ }).click()
  let reply = await preflight
  expect(reply.request().postDataJSON()).toMatchObject({ engine_id: engine, query: sql })
  if (reply.ok()) {
    reply = await posted
    expect(reply.request().postDataJSON()).toMatchObject({ content: { query: sql }, execution_config: { engine_id: engine } })
    if (reply.ok()) reply = await terminal
  }
  return { reply, result: await reply.json() }
}

async function query(page, engine, sql, allowed, stations = expectedRows) {
  const { reply, result } = await runWorkbenchQuery(page, engine, sql)
  if (!allowed) {
    if (reply.status() === 403) {
      expect(['query_source_read_denied', 'permission_denied']).toContain(result.error_code)
    } else {
      expect(result.status).toBe('failed')
      expect(result.error_details.diagnostic).toMatchObject({ stage: 'authorization', reason: 'permission_denied' })
    }
    expect(result.metadata?.result?.summary?.preview_rows || []).toEqual([])
    return { denied: true, http: reply.status(), stage: path(reply).split('/').pop(),
      reason: reply.status() === 403 ? result.error_code : result.error_details.diagnostic.reason,
      execution: reply.status() === 403 ? null : path(reply).split('/').at(-2) }
  }
  expect(result.status).toBe('success')
  expect(result.metadata.result.summary.preview_rows.map(row => row.station).sort()).toEqual(stations)
  await expect(frame(page).locator('.query-result').getByRole('cell', { name: stations[0], exact: true })).toBeVisible()
  return { rows: stations.length, execution: path(reply).split('/').at(-2) }
}

async function revokedQuery(api, execution, tab, engine, sql) {
  const route = '/api/v1/develop/executions/' + execution
  const history = await json(await api.get(route), 'filtered audit after revoke')
  expect(history.execution_id).toBe(execution)
  expect(history.status).toBe('success')
  expect(history.metadata?.result).toBeUndefined()
  const current = await api.get(route + '/result')
  expect(current.status()).toBe(403)
  expect((await current.json()).error_code).toBe('data_protection_required')
  return { history_rows: 0, current_http: current.status(), fresh: await query(tab, engine, sql, false) }
}

async function verifySnapshotPages(api, locator, expected, first) {
  const stations = []
  const sizes = []
  let cursor
  for (let page = 1; page <= Math.ceil(expected.length / 20); page++) {
    const params = { locator, page, page_size: 20 }
    if (page > 1) params.page_cursor = cursor
    const result = page === 1 && first ? first
      : (await json(await api.get('/api/v1/manager/preview', { params }), 'Iceberg snapshot page ' + page)).data
    expect(result.rows).toHaveLength(Math.min(20, expected.length - stations.length))
    sizes.push(result.rows.length)
    stations.push(...result.rows.map(row => row.station))
    expect(result.has_more).toBe(stations.length < expected.length)
    cursor = result.next_page_cursor
    if (result.has_more) expect(typeof cursor === 'string' && cursor.length > 0).toBe(true)
  }
  expect(stations.sort()).toEqual(expected)
  return sizes
}

async function verifyMetadataOnly(api, sample) {
  const tree = await json(await api.get(`/api/v1/meta/resource-tree/${sample.engine}/ancestors`,
    { params: { locator: sample.locator } }), 'Iceberg metadata-only directory')
  expect(tree).toMatchObject({ engine_id: sample.engine, target_kind: 'item' })
  const leaf = tree.ancestors.at(-1)
  expect(leaf).toMatchObject({ label: 'observations', type: 'table', metadata: { item_id: sample.item_id } })
  const detail = await json(await api.get(`/api/v1/meta/items/${sample.item_id}`), 'Iceberg metadata-only fields')
  expect(detail).toMatchObject({ id: sample.item_id, fingerprint: sample.item_fingerprint, full_name: 'science/observations',
    attributes: { item: { format: 'iceberg' } } })
  const table = detail.attributes.type_info.table
  const fields = table.fields.map(field => field.name)
  expect(fields).toEqual(['station'])
  expect(table.native?.metadata_location).toBeUndefined()
  expect(table.row_count).toBeUndefined()
  expect(detail.row_count).toBeUndefined()
  expect(detail.size_bytes).toBeUndefined()
  const denied = await api.get('/api/v1/manager/preview', { params: { locator: sample.locator, page: 1, page_size: 20 } })
  expect(denied.status()).toBe(403)
  expect((await denied.json()).data?.rows).toBeUndefined()
  return { item_id: leaf.metadata.item_id, fields, new_preview_http: denied.status() }
}

async function observeSnapshotLifecycle(page, duck, api, sample, dir, checkpoint) {
  const report = name => JSON.parse(readFileSync(resolve(dir, name)))
  fixtureCommand('stage-lifecycle')
  const lifecycle = report('lifecycle-case.json')
  const preview = page.waitForResponse(r => path(r) === '/api/v1/manager/preview' &&
    new URL(r.url()).searchParams.get('locator') === lifecycle.locator, responseTimeout)
  preview.catch(() => {})
  await page.goto('/manager/data-explorer?locator=' + encodeURIComponent(lifecycle.locator))
  const rows = (await json(await preview, 'first page on the snapshot to expire')).data
  expect(rows.rows).toHaveLength(20)
  expect(rows.rows.every(row => row.station.startsWith('history-'))).toBe(true)
  expect(rows.has_more).toBe(true)
  const cursor = rows.next_page_cursor
  expect(typeof cursor === 'string' && cursor.length > 0).toBe(true)
  const versions = report('lifecycle-versions.json')
  const sql = 'SELECT * FROM "IcebergLake"."science"."observations" LIMIT 2001'
  await openQuery(duck, sample.duck_name, sql)
  writeFileSync(resolve(dir, 'lifecycle-armed'), '', { flag: 'wx', mode: 0o600 })
  const expired = await runWorkbenchQuery(duck, sample.duck, sql)
  const execution = {
    http: expired.reply.status(), status: expired.result.status,
    execution: path(expired.reply).split('/').at(-2),
    diagnostic: {
      stage: expired.result.error_details?.diagnostic?.stage,
      reason: expired.result.error_details?.diagnostic?.reason
    },
    result_rows: expired.result.metadata?.result?.summary?.preview_rows?.length || 0
  }
  checkpoint({ result: 'incomplete', develop_expired_snapshot: execution })
  expect(expired.reply.status()).toBe(200)
  expect(expired.result.status).toBe('failed')
  expect(execution.diagnostic).toEqual({ stage: 'execution', reason: 'query_failed' })
  expect(execution.result_rows).toBe(0)
  expect(report('lifecycle-first-lease.json')).toEqual({ snapshot: versions.pinned, http: 200 })
  expect(report('lifecycle-expired.json')).toEqual({ lease_request: 2, committed: true })
  const next = page.waitForResponse(r => path(r) === '/api/v1/manager/preview' &&
    new URL(r.url()).searchParams.get('page') === '2', responseTimeout)
  next.catch(() => {})
  await frame(page).getByRole('button', { name: /下一页|Next page/i }).click()
  const denied = await next
  expect(new URL(denied.url()).searchParams.get('page_cursor') === cursor).toBe(true)
  expect(denied.status()).toBe(409)
  const denial = await denied.json()
  expect(denial.error_code).toBe('preview_source_refresh_required')
  expect(denial.data).toBeUndefined()
  const expiration = {
    scan_with_pinned_snapshot: lifecycle.scan, pinned_snapshot: versions.pinned,
    successor_snapshot: versions.successor, catalog_expiration: report('lifecycle-expired.json'),
    develop_first_lease: report('lifecycle-first-lease.json'),
    manager_expired_cursor: { http: denied.status(), same_cursor: true, reason: denial.error_code },
    develop_expired_snapshot: execution
  }
  checkpoint({ result: 'incomplete', ...expiration })
  const initialPage = locator => '/api/v1/manager/preview?' + new URLSearchParams({ locator, page: '1', page_size: '20' })
  expect((await api.get(initialPage(lifecycle.locator))).status()).toBe(200)

  fixtureCommand('replace-lifecycle')
  const replacement = report('replacement-observed.json')
  expect(replacement.old_uuid).toBe(sample.uuid)
  expect(replacement.new_uuid).not.toBe(replacement.old_uuid)
  expect(replacement.old_grant).toBe(lifecycle.grant)
  expect(replacement.system_http).toBe(403)
  const hidden = await api.get(initialPage(replacement.locator))
  expect([403, 404]).toContain(hidden.status())
  expect((await hidden.json()).data).toBeUndefined()
  const replacementSQL = 'SELECT * FROM "IcebergLake"."science"."observations"'
  await openQuery(duck, sample.duck_name, replacementSQL)
  const rejected = await query(duck, sample.duck, replacementSQL, false)
  const replacementDenial = { ...replacement, manager_http: hidden.status(), develop: rejected }
  checkpoint({ result: 'incomplete', ...expiration, replacement: replacementDenial })
  fixtureCommand('grant-replacement')
  const readable = await json(await api.get(initialPage(replacement.locator)), 'replacement under its own Grant')
  expect(readable.data.rows).toEqual([{ station: 'new-table-only' }])
  const newRead = await query(duck, sample.duck, replacementSQL, true, ['new-table-only'])
  return {
    result: 'passed', ...expiration,
    replacement: { ...replacementDenial, ...report('replacement-granted.json'), fresh_develop: newRead }
  }
}

// Use the ordinary user's canonical DataItem locator, including item_id. The
// expanded path must expose exactly the same siblings as separate node reads.
async function observeNodeDirectory(page, api, engine, tables, targetName) {
  const base = `/api/v1/meta/resource-tree/${engine}`
  const tree = await json(await api.get(base, { params: { expand_depth: -1 } }), 'Iceberg visible tree')
  const leaves = new Map()
  function checkBranch(node, prefix) {
    const visible = tables.filter(name => name.startsWith(prefix))
    expect(node.metadata.item_count).toBe(visible.length)
    const labels = new Set(visible.map(name => name.slice(prefix.length).split('/')[0]))
    expect(node.children.map(child => child.label).sort()).toEqual([...labels].sort())
    for (const child of node.children) {
      const name = prefix + child.label
      expect(child.metadata.full_name).toBe(name)
      if (tables.includes(name)) {
        expect(child.type).toBe('table')
        expect(child.metadata.item_id).toBeGreaterThan(0)
        expect(child.children).toEqual([])
        leaves.set(name, child)
      } else {
        expect(child.type).toBe('namespace')
        checkBranch(child, name + '/')
      }
    }
  }
  checkBranch(tree, '')
  expect([...leaves.keys()].sort()).toEqual([...tables].sort())
  const leaf = leaves.get(targetName)
  const target = new URL(leaf.locator)
  expect(target.searchParams.get('item_id')).toBe(String(leaf.metadata.item_id))
  const endpoint = base + '/ancestors'
  const [treeReply, previewReply] = await Promise.all([
    page.waitForResponse(r => matchesItem(r, endpoint, target) && new URL(r.url()).searchParams.get('include_children') === 'true', responseTimeout),
    page.waitForResponse(r => matchesItem(r, '/api/v1/manager/preview', target), responseTimeout),
    page.goto('/manager/data-explorer?locator=' + encodeURIComponent(leaf.locator))
  ])
  const expanded = await json(treeReply, 'Manager Iceberg expanded path')
  const plain = await json(await api.get(endpoint, { params: { locator: leaf.locator } }), 'Iceberg ancestor path')
  expect(expanded.target_locator).toBe(leaf.locator)
  expect(expanded.ancestors.at(-1)).toEqual(leaf)
  expect(expanded.ancestors.slice(1).map(node => node.label)).toEqual(targetName.split('/'))
  expect(expanded.ancestors.map(node => ({ ...node, children: [] }))).toEqual(plain.ancestors)
  for (const parent of expanded.ancestors.slice(0, -1)) {
    const node = await json(await api.get(base + '/node', { params: { locator: parent.locator } }), 'Iceberg direct children')
    expect(parent.children.every(child => child.children.length === 0)).toBe(true)
    const ordered = children => [...children].sort((a, b) => a.locator.localeCompare(b.locator))
    expect(ordered(parent.children)).toEqual(ordered(node.children))
  }
  const first = (await json(previewReply, 'Iceberg node deep link')).data
  await expect(frame(page).getByRole('cell', { name: first.rows[0].station, exact: true })).toBeVisible()
  return { first, locator: leaf.locator, proof: { tables: [...leaves.keys()].sort(), item_id: leaf.metadata.item_id,
    target: targetName, compared_levels: expanded.ancestors.length - 1, first_rows: first.rows.length } }
}

async function observeNodeGrants(page, api, duck, spark, sample, dir, checkpoint) {
  const evidence = { result: 'incomplete' }
  checkpoint(evidence)
  const report = name => JSON.parse(readFileSync(resolve(dir, name + '.json')))
  const count = () => statSync(resolve(dir, 'lease-count')).size
  const executions = new Set()
  function start(phase) {
    fixtureCommand('issue-node', phase)
    const record = evidence[phase] = report('node-' + phase)
    checkpoint(evidence)
    return record
  }
  function transition(phase, action) {
    fixtureCommand(action + '-node', phase)
    const key = action === 'seed' ? 'scan' : 'end'
    const record = evidence[phase]
    record[key] = report('node-' + phase + '-' + key)
    expect(record[key].request_id).toBe(record.request_id)
    checkpoint(evidence)
  }
  async function probe(record, key, name, stations, withSpark = false) {
    const allowed = stations !== null
    const locator = 'addp://engine/' + sample.engine + '/path/' + name + '?type=table'
    const entry = record[key] = { name }
    let before = count()
    const preview = await api.get('/api/v1/manager/preview', { params: { locator, page: 1, page_size: 20 } })
    entry.manager = { http: preview.status(), leases: count() - before }
    checkpoint(evidence)
    if (allowed) {
      expect(preview.status()).toBe(200)
      entry.manager.pages = await verifySnapshotPages(api, locator, stations, (await preview.json()).data)
      entry.manager.leases = count() - before
      expect(entry.manager.leases).toBeGreaterThan(0)
    } else {
      expect([403, 404]).toContain(preview.status())
      expect((await preview.json()).data).toBeUndefined()
      expect(entry.manager.leases).toBe(0)
    }
    const drivers = [['duckdb', duck, sample.duck_name, sample.duck, '"']]
    if (withSpark) drivers.push(['spark', spark, 'IcebergSpark', sample.cluster, '`'])
    for (const [driver, page, label, id, quote] of drivers) {
      const sql = 'SELECT * FROM ' + ['IcebergLake', ...name.split('/')].map(part => quote + part + quote).join('.')
      before = count()
      await openQuery(page, label, sql)
      const result = await query(page, id, sql, allowed, stations)
      entry[driver] = { ...result, leases: count() - before }
      checkpoint(evidence)
      if (result.execution) {
        expect(executions.has(result.execution)).toBe(false)
        executions.add(result.execution)
      }
      if (allowed) expect(entry[driver].leases).toBeGreaterThan(0)
      else expect(entry[driver].leases).toBe(0)
    }
  }

  async function checkHidden(record, locator) {
    const before = count()
    const hidden = await api.get(`/api/v1/meta/resource-tree/${sample.engine}/ancestors`,
      { params: { locator, include_children: true } })
    expect(hidden.status()).toBe(404)
    expect((await hidden.json()).ancestors).toBeUndefined()
    expect(count()).toBe(before)
    record.directory.after_http = hidden.status()
    checkpoint(evidence)
  }

  // Preserve the unfiltered control and its Spark application independently.
  async function checkConjunction(record, probes) {
    fixtureCommand('before-conjunction')
    record.conjunction = { item_id: record.directory.item_id, table_uuid: record.table_uuid }
    for (const [key, tab, label, engine, quote] of [
      ['duckdb', duck, sample.duck_name, sample.duck, '"'],
      ['spark', spark, 'IcebergSpark', sample.cluster, '`']
    ]) {
      const col = name => quote + name + quote
      const source = ['IcebergLake', ...nested.split('/')].map(col).join('.')
      const sql = 'SELECT ' + col('station') + ' AS ' + col('site') + ' FROM ' + source +
        ' WHERE ' + col('reading') + ' >= 10 AND ' + col('quality') + " = 'good AND checked' AND " +
        col('reading') + ' < 15 LIMIT 3'
      const before = count()
      await openQuery(tab, label, sql)
      const { reply, result } = await runWorkbenchQuery(tab, engine, sql)
      expect(reply.status()).toBe(200)
      expect(result.status).toBe('success')
      const data = result.metadata.result
      expect(data.columns).toEqual(['site'])
      expect(data.fields.map(f => f.iceberg)).toEqual([{ table_uuid: record.table_uuid, field_id: 1 }])
      expect(data.rows_count).toBe(2)
      expect(data.summary.preview_rows).toEqual([{ site: 'nested-11' }, { site: 'nested-14' }])
      for (const row of data.summary.preview_rows) {
        await expect(frame(tab).locator('.query-result').getByRole('cell', { name: row.site, exact: true })).toBeVisible()
      }
      const execution = path(reply).split('/').at(-2)
      expect(execution).toBe(result.execution_id)
      expect(executions.has(execution)).toBe(false)
      executions.add(execution)
      const entry = record.conjunction[key] = { execution, leases: count() - before, columns: data.columns,
        output_id: data.fields[0].iceberg.field_id, rows: data.summary.preview_rows }
      expect(entry.leases).toBeGreaterThan(0)
      probes.push({ entry, tab, engine, sql, label })
      checkpoint(evidence)
    }
  }

  async function checkAggregates(record, probes) {
    record.aggregate = { item_id: record.directory.item_id, table_uuid: record.table_uuid }
    record.grouping = { item_id: record.directory.item_id, table_uuid: record.table_uuid }
    const good = 'good AND checked'
    const pair = ['quality', 'station']
    for (const [kind, keys, rows] of [
      ['all', [], [['21', '20', '1', '21', '219', '10.950000000000000000']]],
      ['and', [], [['2', '2', '11', '14', '25', '12.500000000000000000']]],
      ['empty', [], [['0', '0', null, null, null, null]]],
      ['single', ['quality'], [[good, '19', '18', '1', '21', '196', '10.888888888888888889'], ['skip', '1', '1', '10', '10', '10', '10.000000000000000000'], [null, '1', '1', '13', '13', '13', '13.000000000000000000']]],
      ['multi', pair, [[good, 'nested-11', '1', '1', '11', '11', '11', '11.000000000000000000'],
        [good, 'nested-14', '1', '1', '14', '14', '14', '14.000000000000000000'], [null, 'nested-13', '1', '1', '13', '13', '13', '13.000000000000000000']]],
      ['empty', pair, []]
    ]) {
      fixtureCommand((keys.length ? 'before-group-' : 'before-aggregate-') + kind)
      const suite = keys.length ? record.grouping : record.aggregate
      const group = suite[kind] = {}
      for (const [key, tab, label, engine, quote] of [
        ['duckdb', duck, sample.duck_name, sample.duck, '"'],
        ['spark', spark, 'IcebergSpark', sample.cluster, '`']
      ]) {
        const col = name => quote + name + quote
        const measures = ['total', 'observed', 'lo', 'hi', 'sum_reading', 'mean_reading']
        const columns = [...keys, ...measures]
        const expected = rows.map(row => Object.fromEntries(columns.map((name, i) => [name, row[i]])))
        const native = keys.map(name => ({ table_uuid: record.table_uuid, field_id: name === 'quality' ? 3 : 1 }))
        const source = ['IcebergLake', ...nested.split('/')].map(col).join('.')
        const reading = col('reading')
        const list = ['COUNT(*)', 'COUNT(' + reading + ')', 'MIN(' + reading + ')', 'MAX(' + reading + ')',
          'SUM(' + reading + ')', 'AVG(' + reading + ')']
        let where = kind === 'all' || kind === 'single' ? '' : ' WHERE ' + reading + ' >= 10 AND ' + col('quality') +
          " = 'good AND checked' AND " + reading + (kind === 'and' ? ' < 15' : ' < 11')
        if (kind === 'multi') {
          where = ' WHERE ' + reading + ' >= 11 AND ' + reading + ' < 15'
        }
        const select = [...keys.map(col), ...list.map((op, i) => op + ' AS ' + col(measures[i]))]
        const sql = 'SELECT ' + select.join(', ') + ' FROM ' + source + where +
          (keys.length ? ' GROUP BY ' + keys.map(col).join(', ') : '')
        const before = count()
        await openQuery(tab, label, sql)
        const { reply, result } = await runWorkbenchQuery(tab, engine, sql)
        expect(reply.status()).toBe(200)
        expect(result.status).toBe('success')
        const execution = path(reply).split('/').at(-2)
        expect(execution).toBe(result.execution_id)
        expect(executions.has(execution)).toBe(false)
        executions.add(execution)
        const history = await json(await api.get('/api/v1/develop/executions/' + execution), 'aggregate history')
        expect(history.execution_id).toBe(execution)
        for (const view of [result, history]) {
          expect(view.metadata.iceberg_receipt).toBeUndefined()
          const data = view.metadata.result
          expect(data.columns).toEqual(columns)
          expect(data.fields.map(f => f.name)).toEqual(columns)
          expect(data.fields.slice(0, keys.length).map(f => f.iceberg)).toEqual(native)
          const derived = data.fields.slice(keys.length)
          expect(derived.every(f => !('iceberg' in f))).toBe(true)
          expect(derived.slice(0, 4).every(f => f.type === 'bigint')).toBe(true)
          expect(derived.slice(4).map(f => [f.type, f.precision, f.scale ?? 0])).toEqual([
            ['decimal', 38, 0], ['decimal', 38, 18]
          ])
          expect(data.fields.map(f => f.nullable)).toEqual([...keys.map(() => true), false, false, true, true, true, true])
          expect(data.rows_count).toBe(expected.length)
          expect(data.truncated).toBe(false)
          expect(data.summary.preview_rows).toEqual(expected)
        }
        if (rows.length) {
          await expect(frame(tab).locator('.query-result').getByRole('cell', { name: rows[0][0], exact: true }).first()).toBeVisible()
        }
        const entry = group[key] = { execution, leases: count() - before, columns,
          current: keys.length ? result.metadata.result.summary.preview_rows : expected[0],
          history: keys.length ? history.metadata.result.summary.preview_rows : history.metadata.result.summary.preview_rows[0] }
        if (keys.length) entry.keys = native
        expect(entry.leases).toBe(1)
        probes.push({ entry, tab, engine, sql, label })
        checkpoint(evidence)
      }
    }
  }

  const directTables = ['science/observations', 'science/later']
  const nested = 'science/nested/observations'
  const nestedStations = Array.from({ length: 21 }, (_, i) => 'nested-' + String(i + 1).padStart(2, '0'))
  const direct = start('direct')
  await probe(direct, 'existing', 'science/observations', ['new-table-only'])
  transition('direct', 'seed')
  const added = await observeNodeDirectory(page, api, sample.engine, [sample.decimal_name, ...directTables], 'science/later')
  direct.directory = added.proof
  expect(added.first.rows).toEqual([{ station: 'direct-new' }])
  await probe(direct, 'future', 'science/later', ['direct-new'])
  await probe(direct, 'nested', nested, null, true)
  await probe(direct, 'outside', 'outside/observations', null)
  transition('direct', 'finish')
  await checkHidden(direct, added.locator)
  await probe(direct, 'revoked', 'science/later', null)

  const recursive = start('recursive')
  const branch = await observeNodeDirectory(page, api, sample.engine, [sample.decimal_name, ...directTables, nested], nested)
  recursive.directory = branch.proof
  const cursor = branch.first.next_page_cursor
  expect(branch.first.rows).toHaveLength(20)
  expect(typeof cursor === 'string' && cursor.length > 0).toBe(true)
  await probe(recursive, 'nested', nested, nestedStations, true)
  await probe(recursive, 'outside', 'outside/observations', null)
  const probes = []
  await checkConjunction(recursive, probes)
  await checkAggregates(recursive, probes)
  transition('recursive', 'finish')
  const before = count()
  const [denied] = await Promise.all([
    page.waitForResponse(r => matchesItem(r, '/api/v1/manager/preview', new URL(branch.locator)) &&
      new URL(r.url()).searchParams.get('page') === '2', responseTimeout),
    frame(page).getByRole('button', { name: /下一页|Next page/i }).click()
  ])
  expect(new URL(denied.url()).searchParams.get('page_cursor') === cursor).toBe(true)
  expect(denied.status()).toBe(403)
  expect((await denied.json()).data).toBeUndefined()
  expect(count()).toBe(before)
  recursive.next_page = { http: denied.status(), same_cursor: true, leases: 0 }
  for (const { entry, tab, engine, sql, label } of probes) {
    await openQuery(tab, label, sql)
    const startCount = count()
    entry.after_revoke = await revokedQuery(api, entry.execution, tab, engine, sql)
    expect(count()).toBe(startCount)
    entry.after_revoke.leases = 0
    checkpoint(evidence)
  }
  recursive.conjunction.result = 'passed'
  recursive.aggregate.result = 'passed'
  recursive.grouping.result = 'passed'
  await checkHidden(recursive, branch.locator)
  await probe(recursive, 'revoked', nested, null, true)

  const root = start('root')
  await probe(root, 'existing', 'outside/observations', ['outside-only'])
  transition('root', 'seed')
  const all = await observeNodeDirectory(page, api, sample.engine,
    [sample.decimal_name, ...directTables, nested, 'outside/observations', 'outside/later'], 'outside/later')
  root.directory = all.proof
  expect(all.first.rows).toEqual([{ station: 'engine-new' }])
  await probe(root, 'future', 'outside/later', ['engine-new'])
  transition('root', 'finish')
  await checkHidden(root, all.locator)
  await probe(root, 'expired_existing', 'outside/observations', null)
  await probe(root, 'expired_future', 'outside/later', null, true)
  evidence.result = 'passed'
  checkpoint(evidence)
}

function matchesItem(reply, endpoint, target) {
  if (path(reply) !== endpoint || reply.request().method() !== 'GET') return false
  const locator = new URL(reply.url()).searchParams.get('locator')
  if (!locator) return false
  const actual = new URL(locator)
  return actual.protocol === target.protocol && actual.host === target.host && matchesRedirectURL(actual, target)
}

async function observeGeoParquetMetadata(page, api, sample) {
  const treePath = `/api/v1/meta/resource-tree/${sample.engine_id}/ancestors`
  const target = new URL(sample.locator)
  const treeResponse = page.waitForResponse(reply => matchesItem(reply, treePath, target), responseTimeout)
  const previewResponse = page.waitForResponse(reply => matchesItem(reply, '/api/v1/manager/preview', target), responseTimeout)
  treeResponse.catch(() => {})
  previewResponse.catch(() => {})
  await page.goto('/manager/data-explorer?locator=' + encodeURIComponent(sample.locator))
  const [treeReply, previewReply] = await Promise.all([treeResponse, previewResponse])
  const tree = await json(treeReply, 'GeoParquet Console resource tree')
  expect(tree).toMatchObject({ engine_id: sample.engine_id, target_kind: 'item' })
  const leaf = tree.ancestors.at(-1)
  expect(leaf).toMatchObject({ label: 'points.parquet', type: 'object', metadata: { item_id: sample.item_id } })
  expect(tree.target_locator).toBe(leaf.locator)
  expect(new URL(leaf.locator).searchParams.get('item_id')).toBe(String(sample.item_id))

  const detailReply = await api.get(`/api/v1/meta/items/${sample.item_id}`)
  const detail = await json(detailReply, 'GeoParquet structural Meta detail')
  expect(detail).toMatchObject({
    id: sample.item_id, engine_id: sample.engine_id, fingerprint: sample.fingerprint, full_name: sample.storage_ref,
    attributes: { item: { format: 'parquet', layout: 'single' } }
  })
  const fields = detail.attributes.type_info.table.fields.map(({ name, type }) => ({ name, type }))
  expect(fields).toEqual([{ name: 'feature_id', type: expect.any(String) }, { name: 'shape', type: 'geometry' }])
  expect(Object.keys(detail.attributes).sort()).toEqual(['capabilities', 'item', 'schema_version', 'type_info'])
  expect(detail.row_count).toBeUndefined()
  expect(detail.size_bytes).toBeUndefined()
  expect(detail.attributes.type_info.table.row_count).toBeUndefined()
  expect(detail.attributes.capabilities.spatial.extent).toBeUndefined()

  const preview = await json(previewReply, 'GeoParquet Manager metadata-only preview')
  expect(preview).toMatchObject({
    preview_type: 'metadata_only',
    metadata: {
      item_id: sample.item_id, item_fingerprint: sample.fingerprint, full_name: sample.storage_ref, size_bytes: null
    },
    data: { mode: 'metadata_only', rows: [], columns: [], total: null, has_more: false }
  })
  expect(preview.data.object).toBeUndefined()
  expect(preview.data.item_meta.fingerprint).toBe(sample.fingerprint)
  const capabilityReply = await api.get('/api/v1/manager/quick-view/capability', { params: { locator: sample.locator } })
  const capability = await json(capabilityReply, 'GeoParquet Manager metadata-only capability')
  expect(capability).toMatchObject({
    item_fingerprint: sample.fingerprint, status: 'metadata_only', can_use_quick_view: false, available_actions: []
  })
  expect(capability.quick_view).toEqual({})

  const body = frame(page)
  await expect(body.locator('.explorer-tree').getByText(leaf.label, { exact: true })).toBeVisible()
  await expect(body.getByTestId('metadata-only-preview')).toBeVisible()
  await expect(body.locator('.preview-content, .panel-actions, .profile-tab-pane')).toHaveCount(0)
  await body.getByRole('tab', { name: /^(属性|Attributes)$/ }).click()
  await expect(body.locator('.attributes-panel')).toBeVisible()
  await expect(body.locator('.attributes-panel')).toContainText('single')

  return {
    result: 'passed', meta_tree_http: treeReply.status(), meta_detail_http: detailReply.status(),
    preview_http: previewReply.status(), capability_http: capabilityReply.status(),
    ancestors: tree.ancestors.map(({ label }) => label), fields, visible_item_id: leaf.metadata.item_id,
    visible_item_fingerprint: detail.fingerprint, preview_mode: preview.data.mode, rows: preview.data.rows.length,
    capability_status: capability.status, actions: capability.available_actions, manager_tree_visible: true,
    manager_metadata_panel_visible: true, manager_attributes_visible: true
  }
}

async function observeParquetDataset(page, api, dir) {
  fixtureCommand('prepare-parquet-dataset')
  const sample = JSON.parse(readFileSync(resolve(dir, 'parquet-dataset-case.json')))
  if (sample.grant_http !== 201) return { ...sample, result: 'failed', stage: 'grant' }

  const body = frame(page)
  const target = new URL(sample.locator)
  const nextButton = body.getByRole('button', { name: /下一页|Next page/i })
  const previousButton = body.getByRole('button', { name: /上一页|Previous page/i })
  async function observePage(number, action) {
    const response = page.waitForResponse(reply => matchesItem(reply, '/api/v1/manager/preview', target)
      && new URL(reply.url()).searchParams.get('page') === String(number), responseTimeout)
    response.catch(() => {})
    await action()
    return response
  }
  async function readPage(reply, number, count, hasMore) {
    const result = await json(reply, `Parquet dataset page ${number}`)
    expect(result.metadata).toMatchObject({
      item_id: sample.item_id, item_fingerprint: sample.fingerprint, full_name: sample.full_name
    })
    expect(result.data).toMatchObject({ mode: 'table', page: number, page_size: 20, total: null, has_more: hasMore })
    expect(result.data.rows).toHaveLength(count)
    await expect(body.getByRole('cell', { name: result.data.rows[0].station, exact: true })).toBeVisible()
    return result.data.rows.map(({ station, day }) => ({ station, day }))
  }
  const first = await observePage(1, () => page.goto('/manager/data-explorer?locator=' + encodeURIComponent(sample.locator)))
  const firstRows = await readPage(first, 1, 20, true)
  expect([...new Set(firstRows.map(row => row.day))].sort()).toEqual(['2026-12-01', '2026-12-02'])
  const next = await observePage(2, () => nextButton.click())
  const nextRows = await readPage(next, 2, 4, false)
  const expected = ['first', 'second'].flatMap((part, n) => Array.from({ length: 12 }, (_, i) => ({
    station: `sample-${part}-${String(i + 1).padStart(2, '0')}`, day: `2026-12-0${n + 1}`
  })))
  expect([...firstRows, ...nextRows].sort((a, b) => a.station.localeCompare(b.station))).toEqual(expected)
  const back = await observePage(1, () => previousButton.click())
  expect(await readPage(back, 1, 20, true)).toEqual(firstRows)

  fixtureCommand('append-parquet-dataset')
  const append = JSON.parse(readFileSync(resolve(dir, 'parquet-dataset-append.json')))
  expect(append).toMatchObject({
    grant: sample.grant, item_id: sample.item_id, fingerprint: sample.fingerprint, scanned_at: sample.scanned_at, system_read_http: 200
  })
  const appendedSecond = await observePage(2, () => nextButton.click())
  const appendedSecondRows = await readPage(appendedSecond, 2, 20, true)
  const appendedThird = await observePage(3, () => nextButton.click())
  const appendedThirdRows = await readPage(appendedThird, 3, 4, false)
  const newRows = Array.from({ length: 20 }, (_, i) => ({ station: `sample-third-${String(i + 1).padStart(2, '0')}`, day: '2026-12-03' }))
  expect([...firstRows, ...appendedSecondRows, ...appendedThirdRows].sort((a, b) => a.station.localeCompare(b.station)))
    .toEqual([...expected, ...newRows])
  expect(appendedThirdRows.every(row => row.day === '2026-12-03')).toBe(true)

  const neighborPath = '/api/v1/manager/preview'
  const neighborParams = { locator: sample.neighbor_locator, page: 1, page_size: 20 }
  const neighborDenied = await api.get(neighborPath, { params: neighborParams })
  expect(neighborDenied.status()).toBe(404)
  expect((await neighborDenied.json()).data?.rows).toBeUndefined()
  fixtureCommand('grant-dataset-neighbor')
  const neighborGrant = JSON.parse(readFileSync(resolve(dir, 'parquet-dataset-neighbor.json')))
  expect(neighborGrant.grant).not.toBe(sample.grant)
  const neighborAllowed = await api.get(neighborPath, { params: neighborParams })
  const neighborContent = await json(neighborAllowed, 'separately granted neighboring file')
  expect(neighborContent.metadata).toMatchObject({ full_name: neighborGrant.full_name, item_fingerprint: neighborGrant.fingerprint })
  expect(neighborContent.metadata.item_id).not.toBe(sample.item_id)
  expect(neighborContent.data.rows.map(row => row.station)).toEqual(['sample-customers'])

  const expandedBack = await observePage(2, () => previousButton.click())
  expect(await readPage(expandedBack, 2, 20, true)).toEqual(appendedSecondRows)
  const expandedFirst = await observePage(1, () => previousButton.click())
  expect(await readPage(expandedFirst, 1, 20, true)).toEqual(firstRows)

  fixtureCommand('revoke-parquet-dataset')
  const transition = JSON.parse(readFileSync(resolve(dir, 'parquet-dataset-revocation.json')))
  const denied = await observePage(2, () => nextButton.click())
  expect(denied.url()).toBe(next.url())
  const rejected = denied.status() === 403
  if (rejected) expect((await denied.json()).data?.rows).toBeUndefined()
  return {
    ...sample, ...transition, result: rejected ? 'passed' : 'failed', stage: 'next_page_after_revoke',
    first_page_http: first.status(), first_page_rows: firstRows, next_page_http: next.status(), next_page_rows: nextRows,
    denied_next_page_http: denied.status(), same_page_request: true,
    append: { ...append, second_page_http: appendedSecond.status(), second_page_rows: appendedSecondRows,
      third_page_http: appendedThird.status(), third_page_rows: appendedThirdRows },
    neighbor: { ...neighborGrant, before_grant_http: neighborDenied.status(), after_grant_http: neighborAllowed.status() }
  }
}

async function observeGeoParquetTicket(page, api, dir) {
  const context = page.context()
  fixtureCommand('prepare-geoparquet')
  const sample = JSON.parse(readFileSync(resolve(dir, 'geoparquet-case.json')))
  const gateway = process.env.GATEWAY_URL
  const map = new URL(sample.map_url, gateway)
  const download = locator => new URL('/api/v1/manager/downloads/file?' + new URLSearchParams({ locator }), gateway)
  expect(map.pathname).toBe('/api/v1/manager/quick-view/flatgeobuf')
  expect(map.searchParams.get('locator')).toBe(sample.locator)
  const geojson = new URL('/api/v1/manager/quick-view/geojson', gateway)
  geojson.search = map.search
  const raw = download(sample.locator)
  const neighbor = download(sample.neighbor_locator)
  const stream = (locator, storageRef) => new URL('/api/v1/manager/storage-stream?' +
    new URLSearchParams({ locator, storage_ref: storageRef }), gateway)
  const sourceStream = stream(sample.locator, sample.storage_ref)
  const neighborStream = stream(sample.neighbor_locator, sample.neighbor_storage_ref)
  const rangeHeader = `bytes=${sample.range.first}-${sample.range.last}`
  const cookieFor = async () => (await context.cookies(raw.href)).find(cookie =>
    cookie.name === 'addp_resource_access_ticket' && cookie.path === '/api/v1/manager' && cookie.httpOnly)
  const ticket = await cookieFor()
  expect(Boolean(ticket && ticket.expires * 1000 > Date.now())).toBe(true)
  // Playwright's BrowserContext request uses the browser cookie jar. Keep the
  // first-party Bearer used for JSON calls outside these resource requests.
  const nativeRead = (url, range) => context.request.get(url.href, {
    maxRedirects: 0, timeout: 30000, headers: range ? { Range: range } : undefined
  })
  const accessDenied = status => [403, 404].includes(status)
  async function nativeReadAfterRevoke(url, range) {
    const reply = await nativeRead(url, range)
    if (accessDenied(reply.status())) {
      expect(reply.headers()['content-type']).toContain('application/json')
      expect(reply.headers()['content-disposition']).toBeUndefined()
      expect(reply.headers()['content-range']).toBeUndefined()
      const error = await reply.json()
      expect(typeof error.error).toBe('string')
      expect(error.features).toBeUndefined()
      expect(error.data).toBeUndefined()
    }
    return reply
  }
  const managerRequire = createRequire(resolve('../../manager/frontend/package.json'))
  const reader = new URL('geojson.js', pathToFileURL(managerRequire.resolve('flatgeobuf')))
  const { deserialize } = await import(reader.href)
  async function verifiedPointCount(features) {
    const points = []
    for await (const feature of features) {
      expect(feature.geometry.type).toBe('Point')
      points.push([Number(feature.properties.feature_id), ...feature.geometry.coordinates])
    }
    points.sort((a, b) => a[0] - b[0])
    expect(points).toEqual(sample.points)
    return points.length
  }
  async function mapEvidence(reply) {
    const status = reply.status()
    if (status !== 200) return { http: status, features: null }
    expect(reply.headers()['content-type']).toContain('application/vnd.fgb')
    return { http: status, features: await verifiedPointCount(deserialize(new Uint8Array(await reply.body()))) }
  }
  async function geojsonEvidence(reply) {
    const status = reply.status()
    if (status !== 200) return { http: status, features: null }
    const content = await reply.json()
    expect(content.type).toBe('FeatureCollection')
    expect(content.metadata.item_fingerprint).toBe(sample.fingerprint)
    return { http: status, features: await verifiedPointCount(content.features) }
  }
  async function downloadEvidence(reply) {
    const status = reply.status()
    if (status !== 200) return { http: status, bytes: null }
    expect(reply.headers()['content-disposition']).toContain('attachment')
    const data = await reply.body()
    expect(data.length).toBe(sample.bytes)
    expect(createHash('sha256').update(data).digest('hex')).toBe(sample.sha256)
    return { http: status, bytes: data.length, sha256: sample.sha256 }
  }
  async function streamEvidence(reply) {
    const status = reply.status()
    if (status !== 200 && status !== 206) return { http: status, bytes: null }
    const partial = status === 206
    const data = await reply.body()
    const digest = createHash('sha256').update(data).digest('hex')
    expect(data.length).toBe(partial ? sample.range.last - sample.range.first + 1 : sample.bytes)
    expect(digest).toBe(partial ? sample.range.sha256 : sample.sha256)
    const contentRange = reply.headers()['content-range'] ?? null
    expect(contentRange).toBe(partial ? `bytes ${sample.range.first}-${sample.range.last}/${sample.bytes}` : null)
    return { http: status, bytes: data.length, sha256: digest, content_range: contentRange }
  }
  async function neighborRangeEvidence() {
    const reply = await nativeRead(neighborStream, 'bytes=0-3')
    expect(reply.status(), 'independently granted neighbor Range').toBe(206)
    expect((await reply.body()).toString('ascii')).toBe('PAR1')
    const contentRange = reply.headers()['content-range']
    expect(contentRange).toMatch(/^bytes 0-3\/\d+$/)
    return { http: reply.status(), bytes: 4, content_range: contentRange }
  }
  const beforeMap = await mapEvidence(await nativeRead(map))
  const beforeDownload = await downloadEvidence(await nativeRead(raw))
  expect(beforeMap.http).toBe(200)
  expect(beforeDownload.http).toBe(200)
  console.log('GeoParquet grant baseline: ' + JSON.stringify({ map: beforeMap, download: beforeDownload }))
  const beforeNeighbor = await nativeRead(neighbor)
  expect(beforeNeighbor.status(), 'independently granted neighbor before revocation').toBe(200)
  const neighborDigest = createHash('sha256').update(await beforeNeighbor.body()).digest('hex')
  const beforeStream = await streamEvidence(await nativeRead(sourceStream))
  const beforeRange = await streamEvidence(await nativeRead(sourceStream, rangeHeader))
  expect(beforeStream.http, 'GeoParquet stream before revocation').toBe(200)
  expect(beforeRange.http, 'GeoParquet Range before revocation').toBe(206)
  const beforeNeighborRange = await neighborRangeEvidence()
  console.log('GeoParquet storage stream baseline: ' + JSON.stringify({ full: beforeStream, range: beforeRange }))
  const beforeGeoJSON = await geojsonEvidence(await nativeRead(geojson))
  console.log('GeoParquet GeoJSON baseline: ' + JSON.stringify(beforeGeoJSON))
  expect(beforeGeoJSON.http, 'GeoJSON before revocation').toBe(200)

  fixtureCommand('revoke-geoparquet')
  const transition = JSON.parse(readFileSync(resolve(dir, 'geoparquet-revocation.json')))
  expect(transition).toEqual({
    metadata_grant: sample.metadata_grant, revoked_grant: sample.grant, system_after_revoke_http: 403
  })
  expect((await cookieFor())?.value === ticket.value && ticket.expires * 1000 > Date.now()).toBe(true)
  const afterMap = await mapEvidence(await nativeReadAfterRevoke(map))
  const afterDownload = await downloadEvidence(await nativeReadAfterRevoke(raw))
  console.log('GeoParquet responses after exact Grant revocation: ' + JSON.stringify({ map: afterMap, download: afterDownload }))
  const afterNeighbor = await nativeRead(neighbor)
  expect(afterNeighbor.status(), 'independently granted neighbor after revocation').toBe(200)
  expect(createHash('sha256').update(await afterNeighbor.body()).digest('hex')).toBe(neighborDigest)
  const afterStream = await streamEvidence(await nativeReadAfterRevoke(sourceStream))
  const afterRange = await streamEvidence(await nativeReadAfterRevoke(sourceStream, rangeHeader))
  console.log('GeoParquet storage stream responses after exact Grant revocation: ' +
    JSON.stringify({ full: afterStream, range: afterRange }))
  const afterNeighborRange = await neighborRangeEvidence()
  expect(afterNeighborRange).toEqual(beforeNeighborRange)
  const afterGeoJSON = await geojsonEvidence(await nativeReadAfterRevoke(geojson))
  console.log('GeoParquet GeoJSON response after exact Grant revocation: ' + JSON.stringify(afterGeoJSON))
  expect((await cookieFor())?.value === ticket.value).toBe(true)
  const metadataOnly = await observeGeoParquetMetadata(page, api, sample)
  const rejected = result => accessDenied(result.http)
  return {
    result: rejected(afterMap) && rejected(afterDownload) ? 'passed' : 'failed',
    item_id: sample.item_id, item_fingerprint: sample.fingerprint, scan: sample.scan, ...transition,
    same_manager_resource_ticket: true, neighbor_download_after_revoke_http: 200, metadata_only: metadataOnly,
    before: { map: beforeMap, download: beforeDownload },
    after: { map: afterMap, download: afterDownload },
    geojson: { result: rejected(afterGeoJSON) ? 'passed' : 'failed', before: beforeGeoJSON, after: afterGeoJSON },
    storage_stream: {
      result: rejected(afterStream) && rejected(afterRange) ? 'passed' : 'failed',
      before: { full: beforeStream, range: beforeRange, neighbor_range: beforeNeighborRange },
      after: { full: afterStream, range: afterRange, neighbor_range: afterNeighborRange }
    }
  }
}

test('普通用户按 DataItem Grant 读取 Iceberg，撤权后拒绝后续读取', async ({ browser, page, context }) => {
  test.setTimeout(900000)
  const dir = process.env.ADDP_ONLINE_ICEBERG_BROWSER_DIR
  const warehouseBinding = await bindWarehouse(browser, dir)
  const evidence = resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, 'iceberg-browser.json')
  writeFileSync(evidence, JSON.stringify({ commit: process.env.GITHUB_SHA, warehouse_binding: warehouseBinding }, null, 2))
  const sample = JSON.parse(readFileSync(resolve(dir, 'case.json')))
  const identity = { principalID: sample.principal, tenantID: sample.tenant, permissions: new Set(sample.permissions) }
  const preview = page.waitForResponse(r => path(r) === '/api/v1/manager/preview' && new URL(r.url()).searchParams.get('locator') === sample.locator, responseTimeout)
  await login(page, process.env.ADDP_ONLINE_TEST_USER_USERNAME, process.env.ADDP_ONLINE_TEST_USER_PASSWORD,
    '/manager/data-explorer?locator=' + encodeURIComponent(sample.locator))
  const first = await preview
  const api = await browserAPIFromResponse(first, process.env.GATEWAY_URL, identity)
  try {
    const rows = (await json(first, 'Iceberg Manager first page')).data
    expect(rows.sequential).toBe(true)
    expect(rows.has_more).toBe(true)
    expect(rows.rows.length).toBe(20)
    expect(new Set(rows.rows.map(r => r.station)).size).toBe(20)
    for (const row of rows.rows) expect(expectedRows).toContain(row.station)
    await expect(frame(page).getByRole('cell', { name: rows.rows[0].station, exact: true })).toBeVisible()
    Object.assign(warehouseBinding.edit_conflict, {
      original_preview_http: first.status(), original_preview_rows: rows.rows.length, result: 'passed'
    })
    writeFileSync(evidence, JSON.stringify({ commit: process.env.GITHUB_SHA, warehouse_binding: warehouseBinding }, null, 2))
    const cursor = rows.next_page_cursor
    expect(typeof cursor === 'string' && cursor.length > 0).toBe(true)
    const duck = await context.newPage()
    const spark = await context.newPage()
    const duckSQL = 'SELECT * FROM "IcebergLake"."science"."observations"'
    const sparkSQL = 'SELECT * FROM `IcebergLake`.`science`.`observations`'
    await openQuery(duck, sample.duck_name, duckSQL)
    const duckRead = await query(duck, sample.duck, duckSQL, true)
    await openQuery(spark, 'IcebergSpark', sparkSQL)
    const sparkRead = await query(spark, sample.cluster, sparkSQL, true)
    fixtureCommand('append-iceberg')
    const versions = JSON.parse(readFileSync(resolve(dir, 'append-versions.json')))
    expect(versions.table_uuid).toBe(sample.uuid)
    expect(versions.appended).not.toBe(versions.original)
    const latest = Array.from({ length: 61 }, (_, i) => 'station-' + String(i + 1).padStart(3, '0'))
    const append = {
      ...versions, item_id: sample.item_id, scanned_at: sample.scanned_at, grant: sample.grant,
      original_pages: await verifySnapshotPages(api, sample.locator, expectedRows, rows),
      fresh_pages: await verifySnapshotPages(api, sample.locator, latest),
      duckdb: await query(duck, sample.duck, duckSQL, true, latest),
      spark: await query(spark, sample.cluster, sparkSQL, true, latest)
    }
    expect(append.duckdb.execution).not.toBe(duckRead.execution)
    expect(append.spark.execution).not.toBe(sparkRead.execution)
    append.result = 'passed'
    console.log('Iceberg original cursor delivered 41 stations, fresh Manager, DuckDB and Spark delivered all 61')
    writeFileSync(evidence, JSON.stringify({ commit: process.env.GITHUB_SHA, warehouse_binding: warehouseBinding, append }, null, 2))
    fixtureCommand('prepare-decimal')
    const decimal = JSON.parse(readFileSync(resolve(dir, 'decimal-case.json')))
    sample.decimal_name = decimal.table
    const decimalResults = {}
    const decimalTabs = []
    for (const [key, engine, label, quote] of [
      ['duckdb', sample.duck, sample.duck_name, '"'], ['spark', sample.cluster, 'IcebergSpark', '`']
    ]) {
      const tab = await context.newPage()
      const col = name => quote + name + quote
      const source = ['IcebergLake', 'science', 'decimal_stats'].map(col).join('.')
      const decimalSQL = 'SELECT SUM(' + col('amount') + ') AS ' + col('total') + ', AVG(' + col('amount') + ') AS ' + col('mean') + ', SUM(' + col('whole') + ') AS ' + col('whole_sum') + ', AVG(' + col('whole') + ') AS ' + col('whole_mean') + ', SUM(' + col('tiny') + ') AS ' + col('tiny_sum') + ', AVG(' + col('tiny') + ') AS ' + col('tiny_mean') + ' FROM ' + source
      const identitySQL = 'SELECT ' + [col('amount'), col('whole'), col('tiny')].join(', ') + ' FROM ' + source + ' LIMIT 1'
      await openQuery(tab, label, identitySQL)
      const identity = await runWorkbenchQuery(tab, engine, identitySQL)
      expect(identity.reply.status()).toBe(200)
      expect(identity.result.status).toBe('success')
      expect(identity.result.metadata.result.fields.map(field => field.iceberg)).toEqual([
        { table_uuid: decimal.table_uuid, field_id: 1 },
        { table_uuid: decimal.table_uuid, field_id: 2 },
        { table_uuid: decimal.table_uuid, field_id: 3 }
      ])
      // FieldInfo uses scale,omitempty. A valid DECIMAL(...,0) is omitted on the wire;
      // normalize that transport representation before comparing the frozen schema.
      expect(identity.result.metadata.result.fields.map(field => [field.precision, field.scale ?? 0])).toEqual([[19, 2], [19, 0], [19, 18]])
      decimalResults[key + '_identity'] = {
        table_uuid: decimal.table_uuid,
        fields: identity.result.metadata.result.fields.map(field => ({
          name: field.name, table_uuid: field.iceberg.table_uuid, field_id: field.iceberg.field_id,
          precision: field.precision, scale: field.scale ?? 0
        }))
      }
      const cases = [
        ['all', '', [['total', '0.00', '0'], ['whole_sum', '0', '0'], ['tiny_sum', '0.000000000000000000', '0']]],
        ['positive', ' WHERE ' + col('amount') + ' IS NOT NULL', [['total', '0.00', '4'], ['whole_sum', '0', '4'], ['tiny_sum', '0.000000000000000000', '4']]],
        ['nulls', ' WHERE ' + col('amount') + ' IS NULL', [['total', null, '0'], ['whole_sum', null, '0'], ['tiny_sum', null, '0']]],
        ['empty', ' WHERE ' + col('amount') + ' IS NULL AND ' + col('whole') + ' IS NOT NULL', [['total', null, '0'], ['whole_sum', null, '0'], ['tiny_sum', null, '0']]]
      ]
      let lastSQL = decimalSQL
      for (const [name, where, expected] of cases) {
        const sql = decimalSQL + where
        lastSQL = sql
        await openQuery(tab, label, sql)
        const { reply, result } = await runWorkbenchQuery(tab, engine, sql)
        if (reply.status() !== 200) {
          console.log('Iceberg Decimal query refusal ' + key + '/' + name + ': ' + JSON.stringify(result))
        }
        expect(reply.status()).toBe(200)
        expect(result.status).toBe('success')
        const data = result.metadata.result
        expect(data.columns).toEqual(['total', 'mean', 'whole_sum', 'whole_mean', 'tiny_sum', 'tiny_mean'])
        expect(data.rows_count).toBe(1)
        expect(data.fields.map(field => [field.name, field.type, field.precision ?? null, field.scale ?? 0])).toEqual([
          ['total', 'decimal', 38, 2], ['mean', 'decimal', 38, 18],
          ['whole_sum', 'decimal', 38, 0], ['whole_mean', 'decimal', 38, 18],
          ['tiny_sum', 'decimal', 38, 18], ['tiny_mean', 'decimal', 38, 18]
        ])
        if (name === 'empty') expect(data.summary.preview_rows).toEqual([{ total: null, mean: null, whole_sum: null, whole_mean: null, tiny_sum: null, tiny_mean: null }])
        else {
          expect(data.summary.preview_rows[0].total).toBe(expected[0][1])
          expect(data.summary.preview_rows[0].whole_sum).toBe(expected[1][1])
          expect(data.summary.preview_rows[0].tiny_sum).toBe(expected[2][1])
        }
        decimalResults[key + '_' + name] = { execution: path(reply).split('/').at(-2), columns: data.columns, rows: data.summary.preview_rows }
      }
      decimalTabs.push({ tab, engine, sql: lastSQL })
    }
    decimalResults.result = 'passed'
    fixtureCommand('revoke-decimal')
    const decimalRevocation = JSON.parse(readFileSync(resolve(dir, 'decimal-revocation.json')))
    expect(decimalRevocation.system_after_revoke_http).toBe(403)
    for (const probe of decimalTabs) {
      const denied = await query(probe.tab, probe.engine, probe.sql, false)
      expect(denied.denied).toBe(true)
      probe.after_revoke = denied
      await probe.tab.close()
    }
    decimalResults.revocation = decimalRevocation
    writeFileSync(evidence, JSON.stringify({ commit: process.env.GITHUB_SHA, warehouse_binding: warehouseBinding, append, decimal: decimalResults }, null, 2))
    let filter
    const probes = []
    if (warehouseBinding.storage_provider === 'minio') {
      fixtureCommand('before-filter')
      filter = { result: 'incomplete', item_id: sample.item_id }
      for (const [key, engine, name, base, quote] of [
        ['duckdb', sample.duck, sample.duck_name, duckSQL, '"'],
        ['spark', sample.cluster, 'IcebergSpark', sparkSQL, '`']
      ]) {
        const tab = await context.newPage()
        const sql = base + ' WHERE ' + quote + 'station' + quote + " = 'station-061' LIMIT 1"
        await openQuery(tab, name, sql)
        filter[key] = await query(tab, engine, sql, true, [latest.at(-1)])
        probes.push({ tab, sql, key, engine })
      }
    }
    fixtureCommand('revoke')
    const revocation = JSON.parse(readFileSync(resolve(dir, 'table-revocation.json')))
    expect(revocation).toEqual({ metadata_grant: sample.metadata_grant, revoked_grant: sample.grant, system_after_revoke_http: 403 })
    const next = page.waitForResponse(r => path(r) === '/api/v1/manager/preview' && new URL(r.url()).searchParams.get('page') === '2')
    await frame(page).getByRole('button', { name: /下一页|Next page/i }).click()
    const denied = await next
    expect(new URL(denied.url()).searchParams.get('page_cursor') === cursor).toBe(true)
    expect(denied.status()).toBe(403)
    expect((await denied.json()).data?.rows).toBeUndefined()
    const duckDenied = await query(duck, sample.duck, duckSQL, false)
    const sparkDenied = await query(spark, sample.cluster, sparkSQL, false)
    for (const { tab, sql, key, engine } of probes) {
      filter[key].after_revoke = await revokedQuery(api, filter[key].execution, tab, engine, sql)
      await tab.close()
    }
    if (filter) filter.result = 'passed'
    const structural = await verifyMetadataOnly(api, sample)
    fixtureCommand('finish-metadata-only')
    const current = await json(await api.get('/api/v1/system/auth/context'), 'ordinary user still signed in')
    expect(current.principal.id).toBe(sample.principal)
    expect(current.context.tenant_id).toBe(sample.tenant)
    const receipt = {
      result: 'passed', warehouse_binding: warehouseBinding, append, filter,
      // Keep the complete Decimal stage in every later checkpoint. The
      // snapshot and node-grant observers rewrite this file after the Decimal
      // stage, so omitting it here made a successful run impossible to audit.
      decimal: decimalResults,
      metadata_only: { result: 'passed', ...structural, ...revocation, catalog_vending_requests: 0 },
      commit: process.env.GITHUB_SHA, table_uuid: sample.uuid, scan: sample.scan, first_page_http: first.status(),
      first_page_rows: rows.rows.length, item_id: sample.item_id, item_fingerprint: sample.item_fingerprint,
      grant_boundary_hash: sample.boundary_hash, duckdb: duckRead, spark: sparkRead, grant_request_id: sample.grant,
      grant_revoked: true, next_page_http: denied.status(), same_cursor: true,
      duckdb_after_revoke: duckDenied, spark_after_revoke: sparkDenied, ...revocation
    }
    writeFileSync(evidence, JSON.stringify(receipt, null, 2))
    if (warehouseBinding.storage_provider === 'minio') {
      receipt.geoparquet_ticket = await observeGeoParquetTicket(page, api, dir)
      receipt.parquet_dataset = await observeParquetDataset(page, api, dir)
    }
    const checkpoint = lifecycle => writeFileSync(evidence, JSON.stringify({ ...receipt, snapshot_lifecycle: lifecycle }, null, 2))
    receipt.snapshot_lifecycle = await observeSnapshotLifecycle(page, duck, api, sample, dir, checkpoint)
    checkpoint(receipt.snapshot_lifecycle)
    if (warehouseBinding.storage_provider === 'minio') {
      await observeNodeGrants(page, api, duck, spark, sample, dir, nodeGrants => {
        receipt.node_grants = nodeGrants
        receipt.result = nodeGrants.result
        checkpoint(receipt.snapshot_lifecycle)
      })
    }
  } finally { await api.dispose() }
})

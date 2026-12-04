import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { pathToFileURL } from 'node:url'
import { readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { browserAPIFromResponse, identity as parseIdentity, json, login } from './transfer-browser-support.js'

test.use({ screenshot: 'off', trace: 'off', video: 'off' })

const frame = page => page.frameLocator('iframe[data-testid="module-iframe"]')
const path = response => new URL(response.url()).pathname
const expectedRows = Array.from({ length: 41 }, (_, i) => 'station-' + String(i + 1).padStart(3, '0'))
const responseTimeout = { timeout: 180000 }

function fixtureCommand(dir, ...args) {
  execFileSync('bash', ['-ec', 'source "$1"; shift; python3 -m scripts.test.iceberg-table-read-online "$@"',
    '_', resolve(dir, 'identity.env'), ...args], { cwd: resolve('../..'), stdio: ['ignore', 'inherit', 'inherit'] })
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
    await body.getByRole('option', { name: 'IcebergMinIO', exact: true }).click()
    console.log('Warehouse administrator selected IcebergMinIO')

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
    fixtureCommand(dir, 'resolve-conflict')
    const created = await save()
    expect(created.status()).toBe(201)
    console.log('System created the Catalog after explicit revocation')
    const engine = await created.json()
    expect(engine.id).toBeGreaterThan(0)
    await expect(dialog).toBeHidden()
    fixtureCommand(dir, 'complete-binding', String(engine.id))
    const transition = JSON.parse(readFileSync(resolve(dir, 'binding-transition.json')))
    expect(transition.catalog_engine).toBe(engine.id)
    return { ...transition, conflict_http: conflict.status(), registration_http: created.status() }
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

async function query(page, engine, sql, allowed) {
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
  const result = await reply.json()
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
  expect(result.metadata.result.summary.preview_rows.map(row => row.station).sort()).toEqual(expectedRows)
  await expect(workbench.locator('.query-result').getByRole('cell', { name: 'station-001', exact: true })).toBeVisible()
  return { rows: 41, execution: path(reply).split('/').at(-2) }
}

async function observeGeoParquetTicket(context, dir) {
  fixtureCommand(dir, 'prepare-geoparquet')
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
    if (status === 403 || status === 404) {
      expect((await reply.json()).features).toBeUndefined()
    }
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

  fixtureCommand(dir, 'revoke-geoparquet')
  expect((await cookieFor())?.value === ticket.value && ticket.expires * 1000 > Date.now()).toBe(true)
  const afterMap = await mapEvidence(await nativeRead(map))
  const afterDownload = await downloadEvidence(await nativeRead(raw))
  console.log('GeoParquet responses after exact Grant revocation: ' + JSON.stringify({ map: afterMap, download: afterDownload }))
  const afterNeighbor = await nativeRead(neighbor)
  expect(afterNeighbor.status(), 'independently granted neighbor after revocation').toBe(200)
  expect(createHash('sha256').update(await afterNeighbor.body()).digest('hex')).toBe(neighborDigest)
  const afterStream = await streamEvidence(await nativeRead(sourceStream))
  const afterRange = await streamEvidence(await nativeRead(sourceStream, rangeHeader))
  console.log('GeoParquet storage stream responses after exact Grant revocation: ' +
    JSON.stringify({ full: afterStream, range: afterRange }))
  const afterNeighborRange = await neighborRangeEvidence()
  expect(afterNeighborRange).toEqual(beforeNeighborRange)
  const afterGeoJSON = await geojsonEvidence(await nativeRead(geojson))
  console.log('GeoParquet GeoJSON response after exact Grant revocation: ' + JSON.stringify(afterGeoJSON))
  expect((await cookieFor())?.value === ticket.value).toBe(true)
  const rejected = result => [403, 404].includes(result.http)
  return {
    result: rejected(afterMap) && rejected(afterDownload) ? 'passed' : 'failed',
    item_id: sample.item_id, item_fingerprint: sample.fingerprint, scan: sample.scan, revoked_grant: sample.grant,
    system_after_revoke_http: 403, same_manager_resource_ticket: true, neighbor_download_after_revoke_http: 200,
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

test('已有 Parquet 授权阻止接入，处理后 Iceberg 可读并能撤权', async ({ browser, page, context }) => {
  test.setTimeout(720000)
  const dir = process.env.ADDP_ONLINE_SECRET_DIR
  const warehouseBinding = await bindWarehouse(browser, dir)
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
    fixtureCommand(dir, 'revoke')
    const next = page.waitForResponse(r => path(r) === '/api/v1/manager/preview' && new URL(r.url()).searchParams.get('page') === '2')
    await frame(page).getByRole('button', { name: /下一页|Next page/i }).click()
    const denied = await next
    expect(new URL(denied.url()).searchParams.get('page_cursor') === cursor).toBe(true)
    expect(denied.status()).toBe(403)
    expect((await denied.json()).data?.rows).toBeUndefined()
    const duckDenied = await query(duck, sample.duck, duckSQL, false)
    const sparkDenied = await query(spark, sample.cluster, sparkSQL, false)
    const current = await json(await api.get('/api/v1/system/auth/context'), 'ordinary user still signed in')
    expect(current.principal.id).toBe(sample.principal)
    expect(current.context.tenant_id).toBe(sample.tenant)
    const geoParquetTicket = await observeGeoParquetTicket(context, dir)
    writeFileSync(resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, 'iceberg-browser.json'), JSON.stringify({
      geoparquet_ticket: geoParquetTicket, warehouse_binding: warehouseBinding, commit: process.env.GITHUB_SHA, table_uuid: sample.uuid, scan: sample.scan, first_page_rows: 20,
      duckdb: duckRead, spark: sparkRead, grant_request_id: sample.grant, grant_revoked: true, next_page_http: 403,
      duckdb_after_revoke: duckDenied, spark_after_revoke: sparkDenied
    }, null, 2))
  } finally { await api.dispose() }
})

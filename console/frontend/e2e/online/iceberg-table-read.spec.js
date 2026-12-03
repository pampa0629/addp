import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { browserAPIFromResponse, json, login } from './transfer-browser-support.js'

test.use({ screenshot: 'off', trace: 'off', video: 'off' })

const frame = page => page.frameLocator('iframe[data-testid="module-iframe"]')
const path = response => new URL(response.url()).pathname
const expectedRows = Array.from({ length: 41 }, (_, i) => 'station-' + String(i + 1).padStart(3, '0'))
const responseTimeout = { timeout: 180000 }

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

test('同一普通用户的 Iceberg 预览和双引擎查询在撤权后均被拒绝', async ({ page, context }) => {
  test.setTimeout(720000)
  const dir = process.env.ADDP_ONLINE_SECRET_DIR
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
    // This process uses the administrator session only in the fixture, outside Chromium.
    execFileSync('bash', ['-ec', 'source "$1"; python3 -m scripts.test.iceberg-table-read-online revoke',
      '_', resolve(dir, 'identity.env')], { cwd: resolve('../..'), stdio: ['ignore', 'inherit', 'inherit'] })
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
    writeFileSync(resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, 'iceberg-browser.json'), JSON.stringify({
      commit: process.env.GITHUB_SHA, table_uuid: sample.uuid, scan: sample.scan, first_page_rows: 20,
      duckdb: duckRead, spark: sparkRead, grant_request_id: sample.grant, grant_revoked: true, next_page_http: 403,
      duckdb_after_revoke: duckDenied, spark_after_revoke: sparkDenied
    }, null, 2))
  } finally { await api.dispose() }
})

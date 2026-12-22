import { expect, test } from '@playwright/test'
import {
  engines, rootKey, branch, root, row, arrow, expanded, installBackend
} from './resource-tree-expansion-support.js'

test.use({ trace: 'retain-on-failure' })

for (const target of ['name', 'folder', 'arrow']) {
  test(`an unopened MinIO prefix uses the same expansion lifecycle via its ${target}`, async ({ page }) => {
    const backend = await installBackend(page)
    const locator = (path, type, identity) => `addp://engine/25/path/${path}?type=${type}&${identity}`
    const prefixLocator = locator('addp/movie', 'prefix', 'node_id=253')
    const bucketLocator = locator('addp', 'bucket', 'node_id=251')
    const movie = { id: prefixLocator, locator: prefixLocator, label: 'movie', type: 'prefix', hasChildren: true, children: [] }
    const bucket = { id: bucketLocator, locator: bucketLocator, label: 'addp', type: 'bucket', hasChildren: true, children: [movie] }
    const itemLocator = locator('addp/movie/video.mov', 'object', 'item_id=254')
    const item = { id: itemLocator, locator: itemLocator, label: 'video.mov', type: 'object', hasChildren: false, children: [] }
    const catalogLocator = locator('', 'service', 'node_id=250')
    backend.engines = [{ ...engines[0], engine_type: 'minio' }, engines[1]]
    backend.root = id => id === 25 ? { ...root(id), id: catalogLocator, locator: catalogLocator, type: 'service', children: [bucket] } : root(id)
    backend.node = (id, key) => key === prefixLocator ? { ...movie, children: [item] } : bucket
    const gate = {}
    backend.childGates.set(prefixLocator, gate)
    await page.goto('/data-explorer')
    for (const label of [engines[0].name, 'addp']) {
      await arrow(page, label).click()
      await expanded(page, label, true)
      await expect(page.locator('.el-tree-node__children.el-collapse-transition-enter-active')).toHaveCount(0)
    }
    const control = target === 'arrow' ? arrow(page, 'movie')
      : target === 'folder' ? row(page, 'movie').locator('.node-main > .el-icon')
        : row(page, 'movie').locator('.explorer-node-label__text')
    await control.click()
    await expect.poll(() => typeof gate.release).toBe('function')
    await expanded(page, 'movie', true)
    if (target !== 'arrow') {
      await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(prefixLocator)
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    }
    expect(backend.nodeRequests.filter(key => key === prefixLocator)).toHaveLength(1)
    await control.click()
    await expanded(page, 'movie', false)
    const response = page.waitForResponse(response => response.url().includes('/25/node') && new URL(response.url()).searchParams.get('locator') === prefixLocator)
    gate.release()
    await response
    await expect(row(page, 'video.mov')).toBeHidden()
    await expanded(page, 'movie', false)
    await control.click()
    await expect(row(page, 'video.mov')).toBeVisible()
    expect(backend.nodeRequests.filter(key => key === prefixLocator)).toHaveLength(1)
    await expect(arrow(page, 'video.mov')).toHaveClass(/is-leaf/)
  })
}

test('catalog roots start collapsed without fetching any resource tree', async ({ page }) => {
  const backend = await installBackend(page)
  await page.goto('/data-explorer')
  await expanded(page, engines[0].name, false)
  await expanded(page, engines[1].name, false)
  expect(backend.rootRequests).toEqual([])
})

test('a PostgreSQL DataItem stays a leaf without Node aggregate fields', async ({ page }) => {
  await installBackend(page)
  await page.goto('/data-explorer')
  await arrow(page, engines[0].name).click()
  await arrow(page, 'schema 25').click()
  await expect(row(page, 'customers 25')).toBeVisible()
  await expect(arrow(page, 'customers 25')).toHaveClass(/is-leaf/)
  await expect(arrow(page, 'customers 25')).toHaveCSS('color', 'rgba(0, 0, 0, 0)')
  await expect(row(page, 'customers 25').locator('.tree-node-wrapper')).not.toHaveClass(/resource-tree-unloaded-children-inline/)
})

test('a late search response cannot mix old and new keywords across engines', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = {}
  backend.searchGates.set('25:old', gate)
  await page.goto('/data-explorer')
  const input = page.locator('.explorer-search input')
  await input.fill('old')
  await expect.poll(() => typeof gate.release).toBe('function')
  await input.fill('new')
  expect(await page.locator('.explorer-search .no-results').count()).toBe(0)
  await expect(page.locator('.result-item .node-label')).toHaveText(['new 25', 'new 29'])
  const response = page.waitForResponse(response => response.url().includes('/25/search') && new URL(response.url()).searchParams.get('q') === 'old')
  gate.release()
  await response
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  await expect(page.locator('.result-item .node-label')).toHaveText(['new 25', 'new 29'])
})

test('clearing a pending search discards its later failure', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = { fail: true }
  backend.searchGates.set('25:old', gate)
  await page.goto('/data-explorer')
  await page.locator('.explorer-search input').fill('old')
  await expect.poll(() => typeof gate.release).toBe('function')
  await page.locator('.explorer-search input').fill('')
  const response = page.waitForResponse(response => response.url().includes('/25/search'))
  gate.release()
  await response
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  await expect(page.locator('.el-message--error')).toHaveCount(0)
  await expect(page.locator('.search-results')).toHaveCount(0)
})

for (const [locale, prefix] of [['zh-cn', '搜索失败：'], ['en', 'Search failed: ']]) {
  test(`a failed search stays visible as a failure until a new search succeeds (${locale})`, async ({ page }) => {
    await installBackend(page)
    await page.addInitScript(value => localStorage.setItem('addp-lang', value), locale)
    await page.route('**/api/v1/meta/resource-tree/25/search?**', async route => {
      if (new URL(route.request().url()).searchParams.get('q') !== 'broken') return route.fallback()
      return route.fulfill({ status: 503, json: { error: 'Search source unavailable' } })
    })
    await page.goto('/data-explorer')
    await page.locator('.explorer-search input').fill('broken')
    await expect(page.locator('.explorer-search .el-alert--error')).toContainText(prefix + 'Search source unavailable')
    await expect(page.locator('.explorer-search .no-results')).toHaveCount(0)
    await page.locator('.explorer-search input').fill('new')
    await expect(page.locator('.result-item .node-label')).toHaveText(['new 25', 'new 29'])
    await expect(page.locator('.explorer-search .el-alert--error')).toHaveCount(0)
  })
}

for (const [locale, countLabel] of [['zh-cn', '找到 2 个匹配资源'], ['en', '2 matching resources found']]) {
  test(`search distinguishes equal resource names by engine with a localized count (${locale})`, async ({ page }) => {
    await installBackend(page)
    await page.addInitScript(value => localStorage.setItem('addp-lang', value), locale)
    await page.route('**/api/v1/meta/resource-tree/*/search?**', route => {
      const engineId = Number(new URL(route.request().url()).pathname.split('/').at(-2))
      return route.fulfill({ json: { results: [{ ...branch(engineId), label: 'customers' }] } })
    })
    await page.goto('/data-explorer')
    await page.locator('.explorer-search input').fill('customers')
    await expect(page.locator('.result-item .node-label')).toHaveText(['customers', 'customers'])
    await expect.soft(page.locator('.results-count')).toHaveText(countLabel)
    await expect.soft(page.locator('.result-item .result-engine')).toHaveText(engines.map(engine => engine.name))
    await page.locator('.result-item').filter({ hasText: engines[1].name }).click()
    await expect(row(page, 'schema 29').locator('..')).toHaveClass(/is-current/)
  })
}

test('an unloaded root can be collapsed while loading and stays closed after its identity resolves', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = {}
  backend.rootGates.set(25, gate)
  await page.goto('/data-explorer')
  await arrow(page, engines[0].name).click()
  await expect.poll(() => typeof gate.release).toBe('function')
  await arrow(page, engines[0].name).click()
  await expanded(page, engines[0].name, false)
  const response = page.waitForResponse(response => /resource-tree\/25\?/.test(response.url()))
  gate.release()
  await response
  await expect(row(page, engines[0].name).locator('..')).toHaveAttribute('data-key', rootKey(25))
  await expanded(page, engines[0].name, false)
  await arrow(page, engines[0].name).click()
  await expect(row(page, 'schema 25')).toBeVisible()
  expect(backend.rootRequests).toEqual([25])
})

test('a pending root label toggles closed and a failed root can be retried with one arrow click', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = { fail: true }
  backend.rootGates.set(25, gate)
  await page.goto('/data-explorer')
  await row(page, engines[0].name).click()
  await expect.poll(() => typeof gate.release).toBe('function')
  await row(page, engines[0].name).click()
  await expanded(page, engines[0].name, false)
  gate.release()
  await expect(page.locator('.el-message--error')).toBeVisible()
  backend.rootGates.delete(25)
  await arrow(page, engines[0].name).click()
  await expect(row(page, 'schema 25')).toBeVisible()
  expect(backend.rootRequests).toEqual([25, 25])
})

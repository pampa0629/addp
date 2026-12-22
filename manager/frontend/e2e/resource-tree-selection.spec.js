import { expect, test } from '@playwright/test'
import {
  engines, rootKey, branchKey, customerKey, branch, root, row, arrow, expanded, installBackend
} from './resource-tree-expansion-support.js'

test.use({ trace: 'retain-on-failure' })

test('a slow root label click cannot replace a later selected engine', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = {}
  backend.rootGates.set(25, gate)
  await page.goto('/data-explorer')
  await row(page, engines[0].name).click()
  await expect.poll(() => typeof gate.release).toBe('function')
  await row(page, engines[1].name).click()
  await expect(page.locator('.node-panel .header-title')).toHaveText(engines[1].name)
  const response = page.waitForResponse(response => /resource-tree\/25\?/.test(response.url()))
  gate.release()
  await response
  await expect(row(page, engines[0].name).locator('..')).toHaveAttribute('data-key', rootKey(25))
  await expect(row(page, engines[1].name).locator('..')).toHaveClass(/is-current/)
  await expect(page.locator('.node-panel .header-title')).toHaveText(engines[1].name)
  await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(rootKey(29))
})

test('a slow root label click cannot replace a later search result selection', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = {}
  backend.rootGates.set(25, gate)
  await page.goto('/data-explorer')
  await row(page, engines[0].name).click()
  await expect.poll(() => typeof gate.release).toBe('function')
  await page.locator('.explorer-search input').fill('new')
  await page.locator('.result-item').filter({ hasText: 'new 29' }).click()
  await expect(row(page, 'schema 29').locator('..')).toHaveClass(/is-current/)
  const response = page.waitForResponse(response => /resource-tree\/25\?/.test(response.url()))
  gate.release()
  await response
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  await expect(row(page, 'schema 29').locator('..')).toHaveClass(/is-current/)
  await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(branchKey(29))
})

test('a pending URL locator does not replace a later tree selection', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = {}
  backend.ancestorGates.set(25, gate)
  await page.goto(`/data-explorer?locator=${encodeURIComponent(branchKey(25))}`)
  await expect.poll(() => typeof gate.release).toBe('function')
  await row(page, engines[1].name).click()
  await expect(page.locator('.node-panel .header-title')).toHaveText(engines[1].name)
  const response = page.waitForResponse(response => response.url().includes('/25/ancestors'))
  gate.release()
  await response
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  await expect(row(page, engines[1].name).locator('..')).toHaveClass(/is-current/)
  await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(rootKey(29))
  await expanded(page, engines[0].name, false)
})

test('catalog refresh reads open branches and retains a visible selection without opening other engines', async ({ page }) => {
  const backend = await installBackend(page)
  await page.goto('/data-explorer')
  await row(page, engines[0].name).click()
  await row(page, 'schema 25').click()
  await expect(row(page, 'customers 25')).toBeVisible()
  await page.locator('.tree-header button').click()
  await expect(page.locator('.el-message--success')).toBeVisible()
  await expect(row(page, 'customers 25')).toBeVisible()
  await expanded(page, engines[0].name, true)
  await expanded(page, 'schema 25', true)
  await expect(row(page, 'schema 25').locator('..')).toHaveClass(/is-current/)
  expect(backend.rootRequests).toEqual([25, 25])
  expect(backend.nodeRequests).toEqual([branchKey(25), branchKey(25)])
  expect(backend.writes).toEqual([])
})

test('one catalog refresh clears revoked selection, details and locator but keeps its visible sibling', async ({ page }) => {
  const backend = await installBackend(page)
  const authorized = branch(25, true)
  const sibling = { ...authorized.children[0], id: customerKey(25).replace('customers', 'members').replace('252', '253'),
    label: 'members 25', metadata: { item_id: 253, has_children: false } }
  sibling.locator = sibling.id
  backend.node = () => ({ ...authorized, children: [...authorized.children, sibling] })
  await page.goto('/data-explorer')
  await arrow(page, engines[0].name).click()
  await arrow(page, 'schema 25').click()
  await row(page, 'customers 25').click()
  await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(customerKey(25))
  await expect(page.locator('.preview-container').getByText(/business\/customers/)).toBeVisible()

  backend.node = () => ({ ...authorized, children: [sibling] })
  await page.locator('.tree-header button').click()
  await expect(page.locator('.el-message--success')).toBeVisible()
  await expect(row(page, 'customers 25')).toHaveCount(0)
  await expect(row(page, 'members 25')).toBeVisible()
  await expect(page.locator('.preview-container').getByText(/business\/customers/)).toHaveCount(0)
  await expect.poll(() => new URL(page.url()).searchParams.has('locator')).toBe(false)
  await expanded(page, 'schema 25', true)
  expect(backend.writes).toEqual([])
})

test('a child response started before catalog refresh cannot restore a revoked item', async ({ page }) => {
  const backend = await installBackend(page)
  const gate = {}
  backend.childGates.set(branchKey(25), gate)
  await page.goto('/data-explorer')
  await arrow(page, engines[0].name).click()
  await arrow(page, 'schema 25').click()
  await expect.poll(() => typeof gate.release).toBe('function')

  backend.childGates.delete(branchKey(25))
  backend.node = () => ({ ...branch(25), hasChildren: false })
  await page.locator('.tree-header button').click()
  await expect(page.locator('.el-message--success')).toBeVisible()
  const late = page.waitForResponse(response => new URL(response.url()).pathname.endsWith('/25/node'))
  gate.release()
  await late
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  await expect(row(page, 'customers 25')).toHaveCount(0)
})

test('catalog refresh checks a selected item under a collapsed engine without reopening it', async ({ page }) => {
  const backend = await installBackend(page)
  await page.goto('/data-explorer')
  await arrow(page, engines[0].name).click()
  await arrow(page, 'schema 25').click()
  await row(page, 'customers 25').click()
  await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(customerKey(25))
  await arrow(page, engines[0].name).click()
  await expanded(page, engines[0].name, false)

  await page.locator('.tree-header button').click()
  await expect(page.locator('.el-message--success')).toBeVisible()
  await expanded(page, engines[0].name, false)
  expect(new URL(page.url()).searchParams.get('locator')).toBe(customerKey(25))
  await expect(page.locator('.preview-container').getByText(/business\/customers/)).toBeVisible()
  expect(backend.rootRequests).toEqual([25, 25])
  expect(backend.nodeRequests).toEqual([branchKey(25), branchKey(25)])
})

for (const selection of ['schema', 'customers']) {
  test(`keeps a collapsed engine closed when another engine loads with a selected ${selection}`, async ({ page }) => {
    await installBackend(page)
    await page.goto('/data-explorer')
    await row(page, engines[0].name).click()
    await row(page, 'schema 25').click()
    await expect(row(page, 'customers 25')).toBeVisible()
    if (selection === 'customers') await row(page, 'customers 25').click()
    await arrow(page, engines[0].name).click()
    await expanded(page, engines[0].name, false)
    await arrow(page, engines[1].name).click()
    await expect(row(page, 'schema 29')).toBeVisible()
    await expanded(page, engines[0].name, false)
    await expanded(page, engines[1].name, true)
    await expect(row(page, `${selection} 25`).locator('..')).toHaveClass(/is-current/)
    await arrow(page, 'schema 29').click()
    await expect(row(page, 'customers 29')).toBeVisible()
    await expanded(page, engines[0].name, false)
  })
}

test('a delayed child response does not reopen its collapsed engine', async ({ page }) => {
  const backend = await installBackend(page)
  await page.goto('/data-explorer')
  await row(page, engines[0].name).click()
  backend.holdChildren = true
  await row(page, 'schema 25').click()
  await expect.poll(() => typeof backend.releaseChildren).toBe('function')
  await arrow(page, engines[0].name).click()
  await expanded(page, engines[0].name, false)
  backend.holdChildren = false
  const response = page.waitForResponse(response => response.url().includes('/resource-tree/25/node'))
  backend.releaseChildren()
  await response
  await expect(row(page, 'customers 25')).toBeAttached()
  await expanded(page, engines[0].name, false)
  await arrow(page, engines[1].name).click()
  await expect(row(page, 'schema 29')).toBeVisible()
  await expanded(page, engines[0].name, false)
})

test('authorized catalog keeps an empty node and removes the last visible engine on refresh', async ({ page }) => {
  const backend = await installBackend(page)
  backend.engines = [engines[0]]
  const empty = { ...branch(25), id: branchKey(25).replace('business', 'empty').replace('251', '253'),
    label: 'empty directory', hasChildren: false, children: [] }
  empty.locator = empty.id
  backend.root = id => ({ ...root(id), children: [branch(id), empty] })
  await page.goto('/data-explorer')
  await expect(row(page, engines[0].name)).toBeVisible()
  await expect(row(page, engines[1].name)).toBeHidden()
  expect(backend.rootRequests).toEqual([])
  await arrow(page, engines[0].name).click()
  await expect(arrow(page, 'empty directory')).toHaveClass(/is-leaf/)
  await arrow(page, 'schema 25').click()
  await row(page, 'customers 25').click()

  backend.root = root
  await page.locator('.tree-header button').click()
  await expect(row(page, 'empty directory')).toBeHidden()
  await expect(row(page, 'customers 25')).toBeVisible()
  await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(customerKey(25))

  backend.engines = []
  await page.locator('.tree-header button').click()
  await expect(row(page, engines[0].name)).toBeHidden()
  await expect(row(page, 'customers 25')).toBeHidden()
  await expect.poll(() => new URL(page.url()).searchParams.get('locator')).toBe(null)
  expect(backend.writes).toEqual([])
})

test('engine polling does not restart a slow route reveal', async ({ page }) => {
  await page.clock.install()
  const backend = await installBackend(page)
  const gate = {}
  backend.ancestorGates.set(25, gate)
  let ancestors = 0
  page.on('request', request => {
    if (new URL(request.url()).pathname.endsWith('/ancestors')) ancestors++
  })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(branchKey(25))}`)
  await expect.poll(() => typeof gate.release).toBe('function')
  backend.ancestorGates.delete(25)
  const poll = page.waitForResponse('**/manager/engines*')
  await page.clock.fastForward(15_001)
  await (await poll).finished()
  gate.release()
  await expect(row(page, 'schema 25')).toBeVisible()
  await expect.poll(() => backend.nodeRequests).toEqual([branchKey(25)])
  expect(backend.rootRequests).toEqual([])
  await expect(row(page, 'schema 25').locator('..')).toHaveClass(/is-current/)
  expect(ancestors).toBe(1)
})

import { test, expect } from '@playwright/test'

const root = '/api/v1/knowledge/libraries'
const button = (page, name) => page.getByRole('button', { name, exact: true })

async function visitTenantSearch(page, denial) {
  const calls = []
  const context = { type: 'tenant', tenant_id: '3', tenant_membership_id: '24' }
  const rows = [{ id: '2', name: '水利工程档案' }]
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, method = req.method()
    const reply = (json, status = 200) => route.fulfill({ json, status })
    if (path === '/api/v1/system/refresh') return reply({ access_token: 'isolated-knowledge', expires_in: 300 })
    if (path === '/api/v1/system/users/me') return reply({ id: '32', display_name: 'Fixture' })
    if (path === '/api/v1/system/auth/context') return reply({ context, authorization: { role_assignments: [{ scope: context, permissions: ['knowledge.library.read'] }] } })
    if (req.headers().authorization !== 'Bearer isolated-knowledge') return reply({}, 401)
    calls.push(method + ' ' + path)
    if (path === root && method === 'GET') return reply({ data: rows, page: 1, page_size: 10, total: rows.length, total_pages: 1 })
    if (path === root + '/search/page' && method === 'POST' && req.postDataJSON().cursor === 'next-tenant') {
      if (denial === 'stale') return reply({ data: [
        { library_id: 2, engine_id: 49, item_id: 9, generation: 'generation-2', part: 0, text: '最新巡检记录', format: 'markdown' }
      ], page: { stale_index: true, has_more: false, next_cursor: null } })
      return reply({ error_code: 'forbidden' }, 403)
    }
    if (path === root + '/search/page' && method === 'POST') return reply({ data: [
      { library_id: 2, engine_id: 39, item_id: 49869, generation: 'generation-1', part: 0, page: 2, text: '跨库检索命中的巡检片段。', format: 'pdf' }
    ], page: { stale_index: denial === 'changed', limit: 20, has_more: !!denial, next_cursor: denial ? 'next-tenant' : null } })
    if (path === root + '/2/engines/39/items/49869/generations/generation-1/citations/0' && method === 'GET') {
      if (denial === 'changed') return reply({ error_code: 'source_version_changed' }, 409)
      if (denial === 'citation') return reply({}, 403)
      return route.fulfill({ contentType: 'application/pdf', body: '%PDF-1.4\n%%EOF' })
    }
    return reply({}, 403)
  })

  await page.goto('/module-ui/knowledge/libraries')
  const input = page.getByPlaceholder('输入关键词，检索全部可读知识库')
  await input.fill('巡检')
  await button(page.locator('.tenant-search'), '检索').click()
  await expect(page.getByText('跨库检索命中的巡检片段。')).toBeVisible()
  await expect(page.locator('.tenant-search .hit-source')).toContainText('水利工程档案')
  return calls
}

test('tenant-wide search returns hits from readable libraries and opens a citation', async ({ page }) => {
  const calls = await visitTenantSearch(page)
  await button(page, '回看原文').click()
  await expect(page.locator('.tenant-search iframe')).toHaveAttribute('src', /#page=2$/)
  expect(calls).toContain('POST ' + root + '/search/page')
  expect(calls).toContain('GET ' + root + '/2/engines/39/items/49869/generations/generation-1/citations/0')
})

for (const [denial, action] of [['continuation', '加载更多检索结果'], ['citation', '回看原文']]) {
  test(`tenant ${denial} denial clears prior passages and cursor`, async ({ page }) => {
    await visitTenantSearch(page, denial)
    const panel = page.locator('.tenant-search')
    await expect(button(panel, '加载更多检索结果')).toBeVisible()
    await button(panel, action).click()
    await expect(panel.getByText('操作未获授权。')).toBeVisible()
    await expect(panel.locator('.hit, iframe')).toHaveCount(0)
    await expect(button(panel, '加载更多检索结果')).toHaveCount(0)
  })
}

test('keeps current hits alongside stale notice and clears a superseded PDF citation', async ({ page }) => {
  await visitTenantSearch(page, 'changed')
  const panel = page.locator('.tenant-search')
  await expect(panel.getByText('部分文档的索引已过期或缺少版本信息，已隐藏相关结果。请联系知识库维护者刷新索引。')).toBeVisible()
  await button(panel, '回看原文').click()
  await expect(panel.getByText('原件或引用版本已变化，请重新检索。若索引已过期，请联系知识库维护者刷新索引。')).toBeVisible()
  await expect(panel.getByText('跨库检索命中的巡检片段。')).toHaveCount(0)
  await expect(button(panel, '加载更多检索结果')).toHaveCount(0)
})

test('a stale tenant continuation keeps only newly verified hits', async ({ page }) => {
  await visitTenantSearch(page, 'stale')
  const panel = page.locator('.tenant-search')
  await button(panel, '加载更多检索结果').click()
  await expect(panel.getByText('最新巡检记录')).toBeVisible()
  await expect(panel.getByText('跨库检索命中的巡检片段。')).toHaveCount(0)
  await expect(panel.getByText(/部分文档的索引已过期/)).toBeVisible()
})

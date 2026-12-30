import { test, expect } from '@playwright/test'

const root = '/api/v1/knowledge/libraries'
const button = (page, name) => page.getByRole('button', { name, exact: true })

test('tenant-wide search returns hits from readable libraries and opens a citation', async ({ page }) => {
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
    if (path === root + '/search' && method === 'POST') return reply([
      { library_id: 2, engine_id: 39, item_id: 49869, generation: 'generation-1', part: 0, page: 2, text: '跨库检索命中的巡检片段。', format: 'pdf' }
    ])
    if (path === root + '/2/engines/39/items/49869/generations/generation-1/citations/0' && method === 'GET') {
      return route.fulfill({ contentType: 'application/pdf', body: '%PDF-1.4\n%%EOF' })
    }
    return reply({}, 403)
  })

  await page.goto('/module-ui/knowledge/libraries')
  const input = page.getByPlaceholder('输入关键词，检索全部可读知识库')
  await input.fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText('跨库检索命中的巡检片段。')).toBeVisible()
  await expect(page.locator('.tenant-search .hit-source')).toContainText('水利工程档案')
  await button(page, '回看原文').click()
  await expect(page.locator('.tenant-search iframe')).toHaveAttribute('src', /#page=2$/)
  expect(calls).toContain('POST ' + root + '/search')
  expect(calls).toContain('GET ' + root + '/2/engines/39/items/49869/generations/generation-1/citations/0')
})

test('tenant-wide search clears old hits when access is revoked', async ({ page }) => {
  let denied = false
  const context = { type: 'tenant', tenant_id: '3', tenant_membership_id: '24' }
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, method = req.method()
    const reply = (json, status = 200) => route.fulfill({ json, status })
    if (path === '/api/v1/system/refresh') return reply({ access_token: 'isolated-knowledge', expires_in: 300 })
    if (path === '/api/v1/system/users/me') return reply({ id: '32', display_name: 'Fixture' })
    if (path === '/api/v1/system/auth/context') return reply({ context, authorization: { role_assignments: [{ scope: context, permissions: ['knowledge.library.read'] }] } })
    if (req.headers().authorization !== 'Bearer isolated-knowledge') return reply({}, 401)
    if (path === root && method === 'GET') return reply({ data: [{ id: '2', name: '水利工程档案' }], page: 1, page_size: 10, total: 1, total_pages: 1 })
    if (path === root + '/search' && method === 'POST') {
      if (denied) return reply({}, 403)
      return reply([{ library_id: 2, engine_id: 39, item_id: 49869, generation: 'generation-1', part: 0, page: 2, text: '仍可见的匹配片段。', format: 'pdf' }])
    }
    return reply({}, 403)
  })

  await page.goto('/module-ui/knowledge/libraries')
  const input = page.getByPlaceholder('输入关键词，检索全部可读知识库')
  await input.fill('巡检')
  await button(page, '检索').click()
  await expect(page.getByText('仍可见的匹配片段。')).toBeVisible()
  denied = true
  await button(page, '检索').click()
  await expect(page.getByText('操作未获授权或文档版本已变化。')).toBeVisible()
  await expect(page.locator('.tenant-search .hit')).toHaveCount(0)
})

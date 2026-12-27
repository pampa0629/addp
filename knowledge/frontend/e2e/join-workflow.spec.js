import { test, expect } from '@playwright/test'

const root = '/api/v1/knowledge/libraries'
const button = (page, name) => page.getByRole('button', { name, exact: true })

async function visit(page, permissions, { owner = false } = {}) {
  const context = { type: 'tenant', tenant_id: '3', tenant_membership_id: owner ? '23' : '24' }
  const calls = []
  const rows = [{ id: '2', name: '水利工程档案' }]
  const pending = [{ membership: '24', status: 'pending' }]
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, method = req.method()
    const reply = (json, status = 200) => route.fulfill({ json, status })
    if (path === '/api/v1/system/refresh') return reply({ access_token: 'isolated-knowledge', expires_in: 300 })
    if (path === '/api/v1/system/users/me') return reply({ id: '32', display_name: 'Fixture' })
    if (path === '/api/v1/system/auth/context') return reply({ context, authorization: { role_assignments: [{ scope: context, permissions }] } })
    if (req.headers().authorization !== 'Bearer isolated-knowledge') return reply({}, 401)
    calls.push(method + ' ' + path)
    if (path === root && method === 'GET') return reply({ data: rows, page: 1, page_size: 10, total: rows.length, total_pages: 1 })
    if (path === root + '/2/members' && method === 'GET') return reply([{ membership: '23', role: 'owner' }, { membership: '24', role: 'viewer' }])
    if (path === root + '/2/join-requests' && method === 'GET') return reply(owner ? pending : [], 200)
    if (path === root + '/2/join-requests' && method === 'POST') return reply({ membership: '24', status: 'pending' }, 201)
    if (path === root + '/2/join-requests/24' && method === 'PUT') {
      pending.splice(0, pending.length)
      return reply({ membership: '24', status: req.postDataJSON().status })
    }
    return reply({}, 403)
  })
  await page.goto('/module-ui/knowledge/libraries')
  return calls
}

test('a tenant member can submit a library join request by library number', async ({ page }) => {
  const calls = await visit(page, ['knowledge.library.read'])
  await button(page, '申请加入').click()
  await page.getByRole('dialog').getByRole('textbox').fill('2')
  await button(page, '提交申请').click()
  await expect(page.getByText('加入申请已提交，请等待维护者审核。')).toBeVisible()
  expect(calls).toContain('POST ' + root + '/2/join-requests')
})

test('a library owner can review pending join requests from the members dialog', async ({ page }) => {
  const calls = await visit(page, ['knowledge.library.read', 'knowledge.library.update', 'iam.tenant_membership.read'], { owner: true })
  await button(page, '成员与角色').click()
  await page.getByRole('dialog').first().getByRole('button', { name: '加入申请', exact: true }).click()
  await expect(page.getByRole('dialog').last()).toContainText('24')
  await button(page, '通过').click()
  await expect(page.getByText('当前没有待处理的加入申请。')).toBeVisible()
  expect(calls).toContain('GET ' + root + '/2/join-requests')
  expect(calls).toContain('PUT ' + root + '/2/join-requests/24')
})

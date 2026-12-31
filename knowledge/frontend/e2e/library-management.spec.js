import { test, expect } from '@playwright/test'

const root = '/api/v1/knowledge/libraries'
const button = (page, name) => page.getByRole('button', { name, exact: true })

async function visitOwner(page) {
  const context = { type: 'tenant', tenant_id: '3', tenant_membership_id: '23' }
  const calls = []
  const members = [{ membership: '23', role: 'owner' }, { membership: '24', role: 'viewer' }]
  const directories = [{ id: '5', name: '运行手册', parent: null }]
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, method = req.method()
    const reply = (json, status = 200) => route.fulfill({ json, status })
    if (path === '/api/v1/system/refresh') return reply({ access_token: 'isolated-knowledge', expires_in: 300 })
    if (path === '/api/v1/system/users/me') return reply({ id: '32', display_name: 'Fixture' })
    if (path === '/api/v1/system/auth/context') {
      return reply({ context, authorization: { role_assignments: [{ scope: context, permissions: [
        'knowledge.library.read', 'knowledge.library.update', 'iam.tenant_membership.read'
      ] }] } })
    }
    if (req.headers().authorization !== 'Bearer isolated-knowledge') return reply({}, 401)
    calls.push(method + ' ' + path)
    if (path === root && method === 'GET') return reply({ data: [{ id: '2', name: '水利工程档案' }], page: 1, page_size: 10, total: 1, total_pages: 1 })
    if (path === root + '/2' && method === 'PATCH') return reply({ id: '2', name: req.postDataJSON().name })
    if (path === root + '/2/members' && method === 'GET') return reply(members)
    if (path === root + '/2/members/24' && method === 'PUT') {
      members.find(row => row.membership === '24').role = req.postDataJSON().role
      return route.fulfill({ status: 204 })
    }
    if (path === root + '/2/readers/24' && method === 'DELETE') {
      members.splice(members.findIndex(row => row.membership === '24'), 1)
      return route.fulfill({ status: 204 })
    }
    if (path === root + '/2/directories' && method === 'GET') return reply(directories)
    if (path === root + '/2/directories' && method === 'POST') {
      directories.push({ id: '6', name: req.postDataJSON().name, parent: req.postDataJSON().parent })
      return reply(directories.at(-1), 201)
    }
    if (path === root + '/2/directories/5' && method === 'PATCH') {
      directories[0].name = req.postDataJSON().name
      return reply(directories[0])
    }
    if (path === root + '/2/directories/5' && method === 'DELETE') {
      directories.splice(directories.findIndex(row => row.id === '5'), 1)
      return route.fulfill({ status: 204 })
    }
    return reply({}, 403)
  })
  await page.goto('/module-ui/knowledge/libraries')
  return { calls, members, directories }
}

test('owner can change and revoke a member role', async ({ page }) => {
  const { calls, members } = await visitOwner(page)
  await button(page, '成员与角色').click()
  await expect(page.getByRole('dialog').first()).toContainText('24')
  await page.getByRole('dialog').first().locator('.el-select').first().click()
  await page.getByRole('option', { name: '编辑者' }).click()
  await expect(page.getByRole('dialog').first()).toContainText('编辑者')
  expect(members.find(row => row.membership === '24').role).toBe('editor')
  await page.getByRole('dialog').first().getByRole('button', { name: '移除成员' }).click()
  await expect(page.getByRole('dialog').last()).toContainText('24')
  await page.getByRole('dialog').last().getByRole('button', { name: '移除成员' }).click()
  await expect(page.getByRole('dialog').first()).not.toContainText('24')
  expect(calls).toContain('PUT ' + root + '/2/members/24')
  expect(calls).toContain('DELETE ' + root + '/2/readers/24')
})

test('owner can rename the selected library', async ({ page }) => {
  const { calls } = await visitOwner(page)
  await button(page, '重命名知识库').click()
  await page.getByRole('dialog').last().getByRole('textbox').fill('防汛知识库')
  await page.getByRole('dialog').last().getByRole('button', { name: '创建' }).click()
  await expect(page.getByRole('heading', { name: '防汛知识库', exact: true })).toBeVisible()
  expect(calls).toContain('PATCH ' + root + '/2')
})

test('owner can create and remove an empty directory', async ({ page }) => {
  const { calls, directories } = await visitOwner(page)
  await button(page, '目录树').click()
  await expect(page.getByRole('dialog').first()).toContainText('运行手册')
  await button(page, '新建目录').click()
  await page.getByRole('dialog').last().getByRole('textbox').fill('巡检记录')
  await page.getByRole('dialog').last().getByRole('button', { name: '创建' }).click()
  await expect(page.getByRole('dialog').first()).toContainText('巡检记录')
  expect(directories.some(row => row.name === '巡检记录')).toBe(true)
  await page.getByRole('dialog').first().getByRole('button', { name: '重命名目录' }).first().click()
  await page.getByRole('dialog').last().getByRole('textbox').fill('运行手册（更新）')
  await page.getByRole('dialog').last().getByRole('button', { name: '重命名目录' }).click()
  await expect(page.getByRole('dialog').first()).toContainText('运行手册（更新）')
  await page.getByRole('dialog').first().getByRole('button', { name: '删除目录' }).first().click()
  await expect(page.getByRole('dialog').last()).toContainText('运行手册（更新）')
  await page.getByRole('dialog').last().getByRole('button', { name: '删除目录' }).click()
  await expect(page.getByRole('dialog').first()).not.toContainText('运行手册')
  expect(calls).toContain('POST ' + root + '/2/directories')
  expect(calls).toContain('PATCH ' + root + '/2/directories/5')
  expect(calls).toContain('DELETE ' + root + '/2/directories/5')
})

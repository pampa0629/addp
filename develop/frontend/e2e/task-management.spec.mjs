import { expect, test } from '@playwright/test'
import { developAuthContext } from './developAuthContext.js'

for (const [account, userProfile, expectedName] of [
  ['local', { id: '1', display_name: '租户管理员', local_account: { username: 'tenant-admin' } }, '租户管理员'],
  ['local without display name', { id: '1', display_name: '', local_account: { username: 'tenant-admin' } }, 'tenant-admin'],
  ['external', { id: '1', display_name: '外部身份管理员', local_account: null }, '外部身份管理员']
]) {
  test(`shows the current ${account} account name after session restore and reload`, async ({ page }) => {
    await installMockBackend(page, { userProfile })
    await page.goto('/tasks')
    await expect(page.locator('.user-dropdown')).toHaveText(expectedName)
    await page.reload()
    await expect(page.locator('.user-dropdown')).toHaveText(expectedName)
  })
}

test('keeps every task action on one line', async ({ page }) => {
  await installMockBackend(page)
  await page.goto('/tasks')

  await expect(page.getByRole('heading', { name: '任务管理', exact: true })).toBeVisible()
  await expect(page.locator('.task-actions')).toHaveCount(2)

  const actionRows = await page.evaluate(() => (
    Array.from(document.querySelectorAll('.task-actions')).map(container => {
      const containerRect = container.getBoundingClientRect()
      const buttonRects = Array.from(container.querySelectorAll('button')).map(button => {
        const rect = button.getBoundingClientRect()
        return { top: rect.top, right: rect.right }
      })
      const style = getComputedStyle(container)
      return {
        buttonCount: buttonRects.length,
        buttonTops: buttonRects.map(rect => Math.round(rect.top)),
        maxButtonRight: Math.max(...buttonRects.map(rect => rect.right)),
        containerRight: containerRect.right,
        flexWrap: style.flexWrap,
        whiteSpace: style.whiteSpace
      }
    })
  ))

  for (const row of actionRows) {
    expect(row.buttonCount).toBe(4)
    expect(new Set(row.buttonTops).size).toBe(1)
    expect(row.maxButtonRight).toBeLessThanOrEqual(row.containerRight + 1)
    expect(row.flexWrap).toBe('nowrap')
    expect(row.whiteSpace).toBe('nowrap')
  }
})

for (const [locale, labels] of [
  ['zh-cn', ['活跃', '停用', '归档']],
  ['en', ['Active', 'Inactive', 'Archived']]
]) {
  test(`translates task status cells and filter options in ${locale}`, async ({ page }) => {
    await installMockBackend(page, { locale, statuses: ['active', 'inactive', 'archived'] })
    await page.goto('/tasks')

    const rows = page.locator('.el-table__body-wrapper tbody tr')
    await expect(rows).toHaveCount(3)
    for (let index = 0; index < labels.length; index += 1) {
      await expect(rows.nth(index).getByRole('cell').nth(4)).toHaveText(labels[index])
    }
    await page.locator('.toolbar-right .el-select').last().click()
    await expect(page.getByRole('option')).toHaveText(labels)
    await expect(page.locator('body')).not.toContainText('develop.taskManagement.')
  })
}

test.describe('last execution from the task definition contract', () => {
  test.use({ timezoneId: 'Asia/Shanghai' })

  for (const [locale, notExecuted] of [['zh-cn', '未执行'], ['en', 'Not executed']]) {
    test(`renders last_run_at and keeps unexecuted tasks distinct in ${locale}`, async ({ page }) => {
      const writes = []
      page.on('request', request => {
        if (new URL(request.url()).pathname.startsWith('/api/v1/develop/') && request.method() !== 'GET') {
          writes.push(`${request.method()} ${request.url()}`)
        }
      })
      await installMockBackend(page, {
        locale,
        taskItems: [
          { id: 101, name: 'completed_workflow', dev_type: 'workflow', status: 'active', last_execution_id: 'latest-success', last_run_at: '2026-10-30T04:00:00Z', last_execution_status: 'success' },
          { id: 102, name: 'failed_workflow', dev_type: 'workflow', status: 'active', last_execution_id: 'latest-failed', last_run_at: '2026-10-30T04:01:00Z', last_execution_status: 'failed' },
          { id: 103, name: 'never_run_omitted', dev_type: 'workflow', status: 'active' },
          { id: 104, name: 'never_run_null', dev_type: 'workflow', status: 'active', last_run_at: null }
        ]
      })
      await page.goto('/tasks')

      const rows = page.locator('.el-table__body-wrapper tbody tr')
      await expect(rows).toHaveCount(4)
      for (const [index, time, status] of [[0, '2026/10/30 12:00:00', 'success'], [1, '2026/10/30 12:01:00', 'failed']]) {
        const execution = rows.nth(index).getByRole('cell').nth(5)
        await expect(execution).toContainText(time)
        await expect(execution.locator('.el-tag')).toHaveText(locale === 'en' ? (status === 'success' ? 'Success' : 'Failed') : (status === 'success' ? '成功' : '失败'))
        await expect(execution).not.toContainText(notExecuted)
      }
      for (const index of [2, 3]) {
        const execution = rows.nth(index).getByRole('cell').nth(5)
        await expect(execution).toHaveText(notExecuted)
        await expect(execution.locator('.el-tag')).toHaveCount(0)
      }
      expect(writes).toEqual([])
    })
  }
})

for (const embedded of [false, true]) {
  for (const width of [1280, 1024]) {
    // 1024 CSS pixels also covers a 1280-pixel window at 125% browser zoom.
    test(`keeps task columns reachable without action overlays (${embedded ? 'iframe' : 'standalone'}, ${width})`, async ({ page }, testInfo) => {
      await page.setViewportSize({ width, height: 576 })
      await installMockBackend(page, {
        taskItems: Array.from({ length: 20 }, (_, index) => ({
          id: index + 1, name: `completed_task_${index}`, dev_type: 'workflow', status: 'active',
          last_execution_id: 'latest-success', last_run_at: '2026-10-30T04:00:00Z', last_execution_status: 'success',
          created_at: '2026-10-29T04:00:00Z'
        }))
      })
      let surface = page
      if (embedded) {
        const shared = new URL('../../../common-frontend/basic/src/', import.meta.url).pathname
        await page.route('**/task-columns-harness', route => route.fulfill({ contentType: 'text/html', body: `
          <style>html,body{margin:0;height:100%;overflow:hidden}iframe{display:block;width:100%;height:100%;border:0}</style>
          <script type="module">
            import { createIframeAuthCoordinator } from '/@fs${shared}auth/authSession.js'
            createIframeAuthCoordinator({allowedOrigins:[location.origin],getToken:()=> 'develop-e2e-token',
              getExpiresAt:()=> Date.now()+300000,refreshToken:async()=> 'develop-e2e-token',logout:async()=>{}})
            const frame=document.createElement('iframe');frame.src='/tasks';document.body.append(frame)
          </script>` }))
        await page.goto('/task-columns-harness')
        surface = page.frameLocator('iframe')
      } else {
        await page.goto('/tasks')
      }
      const rows = surface.locator('.el-table__body-wrapper tbody tr')
      await expect(rows).toHaveCount(20)
      const execution = rows.first().getByRole('cell').nth(5)
      await execution.scrollIntoViewIfNeeded()
      await expect.poll(() => isUncovered(execution)).toBe(true)
      await expect(execution).toContainText('成功')

      for (const control of [surface.getByRole('heading', { name: '任务管理', exact: true }), surface.locator('.toolbar-right .el-select').last()]) {
        await expect.poll(() => control.evaluate(element => {
          const rect = element.getBoundingClientRect()
          return rect.left >= 0 && rect.right <= window.innerWidth + 1
        })).toBe(true)
      }
      await testInfo.attach(`task-execution-${embedded}-${width}.png`, { body: await page.screenshot(), contentType: 'image/png' })

      const table = surface.locator('.el-table__body-wrapper .el-scrollbar__wrap')
      const overflows = await table.evaluate(element => element.scrollWidth > element.clientWidth + 1)
      if (width === 1024) expect(overflows).toBe(true)
      const box = await execution.boundingBox()
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
      await page.mouse.wheel(2000, 0)
      if (overflows) await expect.poll(() => table.evaluate(element => element.scrollLeft)).toBeGreaterThan(0)
      else await expect.poll(() => table.evaluate(element => element.scrollLeft)).toBe(0)
      const actions = rows.first().locator('.task-actions button')
      await expect(actions).toHaveCount(4)
      for (const action of await actions.all()) await expect.poll(() => isUncovered(action)).toBe(true)

      const container = surface.locator(embedded ? '.content-only' : '.content')
      await page.mouse.wheel(0, 8000)
      await expect.poll(() => container.evaluate(element => element.scrollTop)).toBeGreaterThan(0)
      await expect.poll(() => isUncovered(rows.last().locator('.task-actions'))).toBe(true)
      await testInfo.attach(`task-columns-${embedded}-${width}.png`, { body: await page.screenshot(), contentType: 'image/png' })
    })
  }
}

function isUncovered(locator) {
  return locator.evaluate(element => {
    const rect = element.getBoundingClientRect()
    return [rect.left + 4, (rect.left + rect.right) / 2, rect.right - 4].every(x =>
      element.contains(document.elementFromPoint(x, (rect.top + rect.bottom) / 2)))
  })
}

test('refuses execution when a readable task has no execution contract', async ({ page }) => {
  await installMockBackend(page)
  let submissions = 0
  await page.route('**/api/v1/develop/task-definitions/41', route => fulfillJSON(route, {
    id: 41, name: 'farm_buffer', dev_type: 'workflow',
    execution_contract_error: { error_code: 'execution_contract_unavailable', error: 'Review saved parameters' }
  }))
  await page.route('**/api/v1/develop/task-definitions/41/execute', route => { submissions++; return fulfillJSON(route, {}) })
  await page.goto('/tasks')
  await page.locator('.el-table__body-wrapper tbody tr').first().getByRole('button', { name: '执行', exact: true }).click()
  await expect(page.getByText('加载执行参数失败: Review saved parameters')).toBeVisible()
  await expect(page.locator('.el-dialog:visible')).toHaveCount(0)
  expect(submissions).toBe(0)
})

async function installMockBackend(page, {
  locale = 'zh-cn', statuses, taskItems,
  userProfile = { id: '1', display_name: 'Develop E2E', local_account: { username: 'develop-e2e' } }
} = {}) {
  let tasks = taskItems ?? [
    {
      id: 41,
      name: 'farm_buffer',
      dev_type: 'workflow',
      engine_id: null,
      status: 'active',
      last_run_at: null,
      created_at: '2026-08-04T15:36:49+08:00'
    },
    {
      id: 39,
      name: 'test',
      dev_type: 'script',
      engine_id: null,
      status: 'active',
      last_run_at: null,
      created_at: '2026-08-02T21:25:59+08:00'
    }
  ]

  if (statuses) {
    tasks = statuses.map((status, index) => ({
      ...tasks[0], id: 100 + index, name: `status_${status}`, status
    }))
  }

  await page.addInitScript(lang => localStorage.setItem('addp-lang', lang), locale)
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname

    if (path === '/api/v1/system/refresh') {
      return fulfillJSON(route, { access_token: 'develop-e2e-token', expires_in: 3600 })
    }
    if (path === '/api/v1/system/users/me') {
      return fulfillJSON(route, userProfile)
    }
    if (path === '/api/v1/system/auth/context') return fulfillJSON(route, developAuthContext)
    if (path === '/api/v1/develop/task-definitions') {
      return fulfillJSON(route, { items: tasks, total: tasks.length, page: 1, page_size: 20 })
    }
    if (path === '/api/v1/develop/engines') {
      return fulfillJSON(route, [])
    }

    return fulfillJSON(route, {})
  })
}

async function fulfillJSON(route, body) {
  await route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify(body)
  })
}

for (const locale of ['zh-cn', 'en']) test(`task execution records preserve exact task scope in ${locale}`, async ({ page }) => {
  await installMockBackend(page, { locale })
  await page.goto('/tasks')
  const label = locale === 'en' ? 'Execution history' : '历史记录'
  const rows = page.locator('.el-table__body-wrapper tbody tr')
  await expect(rows.first().getByRole('button', { name: locale === 'en' ? 'Details' : '详情', exact: true })).toHaveCount(0)
  await page.context().route('**/monitor/executions?**', route => route.fulfill({ contentType: 'text/html', body: '<main>Scoped Monitor destination</main>' }))
  const opened = page.waitForEvent('popup')
  await rows.first().getByRole('button', { name: locale === 'en' ? 'More' : '更多', exact: true }).click()
  await page.getByRole('button', { name: label, exact: true }).click()
  await expect(await opened).toHaveURL(/\/monitor\/executions\?module=develop&task_type=workflow&source_task_id=41$/)
})

for (const status of ['pending','running']) test(`latest ${status} execution opens its exact UUID and never a list substitute`, async ({page})=>{
 await installMockBackend(page,{taskItems:[{id:41,name:'queued task',dev_type:'workflow',status:'active',last_execution_id:'latest-'+status,last_execution_status:status,last_run_at:'2026-11-14T01:00:00Z'}, {id:42,name:'never',dev_type:'workflow',status:'active'}]})
 await page.context().route('**/monitor/executions?**',route=>route.fulfill({contentType:'text/html',body:'<main>Exact execution</main>'}))
 await page.goto('/tasks')
 const rows=page.locator('.el-table__body-wrapper tbody tr')
 await expect(rows.last().getByRole('button',{name:'最近执行',exact:true})).toBeDisabled()
 await expect(rows.first().getByRole('cell').nth(5)).toContainText(status==='pending'?'排队中':'运行中')
 await rows.first().getByRole('button',{name:'最近执行',exact:true}).click()
 await expect(page).toHaveURL('/monitor/executions?execution_id=latest-'+status)
})

for (const canDelete of [false, true]) test(`task action menu has no empty entries without Monitor access (delete: ${canDelete})`, async ({ page }) => {
  await installMockBackend(page)
  const context = structuredClone(developAuthContext)
  context.authorization.role_assignments[0].permissions = ['develop.task.read', ...(canDelete ? ['develop.task.delete'] : [])]
  await page.route('**/api/v1/system/auth/context', route => fulfillJSON(route, context))
  await page.goto('/tasks')
  const row = page.locator('.el-table__body-wrapper tbody tr').last()
  await expect(row).toBeVisible()
  await expect(row.getByRole('button', { name: '最近执行', exact: true })).toHaveCount(0)
  if (!canDelete) await expect(row.getByRole('button', { name: '更多', exact: true })).toHaveCount(0)
  else {
    await row.getByRole('button', { name: '更多', exact: true }).click()
    const menu = page.locator('.el-dropdown-menu:visible')
    await expect(menu).toBeVisible()
    await expect(menu.getByRole('menuitem')).toHaveText(['删除'])
  }
})

test('read-only users can inspect workflow history without submit or restore actions', async ({ page }) => {
  await installMockBackend(page)
  const context = structuredClone(developAuthContext)
  context.authorization.role_assignments[0].permissions = ['develop.task.read']
  await page.route('**/api/v1/system/auth/context', route => fulfillJSON(route, context))
  const base = '**/api/v1/develop/task-definitions/41'
  const task = { id: 41, dev_type: 'workflow', version: 3, content: { workflow_definition: { tasks: [] } } }
  await page.route(base, route => fulfillJSON(route, task))
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [{ revision_number: 1 }], total: 1 }))
  await page.route(base + '/revisions/1', route => fulfillJSON(route, { revision_number: 1, draft: task }))
  await page.goto('/tasks')
  await page.locator('.el-table__body-wrapper tbody tr').first().getByRole('button', { name: '更多', exact: true }).click()
  const actions = page.locator('.el-dropdown-menu:visible')
  await expect(actions.getByRole('menuitem')).toHaveText(['生产发布', '环境配置', '版本历史'])
  await actions.getByRole('menuitem', { name: '版本历史' }).click()
  const drawer = page.locator('.el-drawer')
  await drawer.getByRole('button', { name: 'V1' }).click()
  await expect(drawer).toContainText('工作流与节点顺序')
  await expect(drawer.getByRole('button', { name: /提交版本|恢复到草稿/ })).toHaveCount(0)
})

test('revision drawer compares saved definitions and never retries a stale restore', async ({ page }) => {
  const task = { id: 41, name: 'report', dev_type: 'query', status: 'active', version: 4, content: { query_type: 'sql', query: 'SELECT 2' } }
  await installMockBackend(page, { taskItems: [task] })
  const base = '**/api/v1/develop/task-definitions/41'
  const revision = { revision_number: 1, message: 'baseline', submitted_by: 4, submitted_at: '2026-12-01T10:00:00Z', content_hash: 'a'.repeat(64) }
  const calls = []
  await page.route(base, route => fulfillJSON(route, task))
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [revision], total: 1 }))
  await page.route(base + '/revisions/1', route => fulfillJSON(route, {
    ...revision, draft: { ...task, content: { query_type: 'sql', query: 'SELECT 1' } }
  }))
  await page.route(base + '/revisions/1/restore', route => {
    calls.push(route.request().postDataJSON())
    return route.fulfill({ status: 409, json: { error_code: 'resource_version_conflict', error: 'Stale draft' } })
  })
  await page.route(base + '/revisions', route => {
    calls.push(route.request().postDataJSON())
    return fulfillJSON(route, { revision_number: 2, version: 6 })
  })
  await page.goto('/tasks')
  await page.getByRole('button', { name: '更多', exact: true }).click()
  await page.getByRole('menuitem', { name: '版本历史' }).click()
  const drawer = page.locator('.el-drawer')
  await drawer.locator('summary').click()
  await expect(drawer.locator('details pre')).toContainText('SELECT 2')
  await drawer.locator('summary').click()
  await drawer.getByRole('button', { name: 'V1' }).click()
  await expect(drawer.locator('.pair pre').first()).toHaveText('SELECT 1')
  await expect(drawer.locator('.pair pre').nth(1)).toHaveText('SELECT 2')
  await expect(drawer.locator('.sql .removed')).toHaveText('SELECT 1')
  await expect(drawer.locator('.sql .added')).toHaveText('SELECT 2')
  await drawer.getByPlaceholder('版本说明').fill('new definition')
  await drawer.getByRole('button', { name: '恢复到草稿' }).click()
  await page.locator('.el-message-box').getByRole('button', { name: '恢复到草稿' }).click()
  await expect(drawer).toContainText('Stale draft')
  await expect(drawer.getByPlaceholder('版本说明')).toHaveValue('new definition')
  expect(calls).toEqual([{ version: 4 }])
  task.version = 5
  await drawer.getByRole('button', { name: '重新加载' }).click()
  await expect(drawer.locator('.pair pre')).toHaveCount(0)
  await drawer.getByRole('button', { name: '提交版本' }).click()
  await expect(drawer.getByPlaceholder('版本说明')).toHaveValue('')
  expect(calls).toEqual([{ version: 4 }, { version: 5, message: 'new definition' }])
})

for (const locale of ['zh-cn', 'en']) test(`environment checks are read-only and a stale save keeps the mapping (${locale})`, async ({ page }) => {
  const task = { id: 41, name: 'roads', dev_type: 'workflow', status: 'active' }
  await installMockBackend(page, { taskItems: [task], locale })
  const text = locale === 'zh-cn'
    ? ['更多', '环境配置', '与开发共用', '目标名称', '检查配置', '保存配置', '开发和生产共用写入目标', '引擎与路径结构检查通过']
    : ['More', 'Environment settings', 'Use development resource', 'Output name', 'Check settings', 'Save settings', 'Development and production share a destination', 'Engine and path structure checks passed']
  const resource = { locator: 'addp://engine/2/path/reports?type=schema', name: 'roads_test' }
  const slot = { role: 'target', node: 'save', operator: 'save', field: 'target_resource', development: resource,
    production: resource, resource_type: 'schema', shared_write: true }
  const data = { version: 5, engines: [{ id: 2, name: 'PG' }], slots: [slot], runtime_id: 12 }
  const calls = []
  await page.route('**/api/v1/develop/task-definitions/41/environment-*', route => {
    const req = route.request()
    if (req.method() === 'GET') return fulfillJSON(route, data)
    calls.push([req.method(), req.postDataJSON()])
    if (req.method() === 'POST') return fulfillJSON(route, { ...data, slots: [{ ...slot, shared_write: false }] })
    return route.fulfill({ status: 409, json: { error: 'Draft updated', error_code: 'resource_version_conflict' } })
  })
  await page.goto('/tasks')
  await page.getByRole('button', { name: text[0], exact: true }).click()
  await page.getByRole('menuitem', { name: text[1] }).click()
  const drawer = page.locator('.el-drawer')
  await expect(drawer).toContainText(text[6])
  await expect(drawer).toContainText('PG / reports / roads_test')
  await drawer.getByText(text[2], { exact: true }).click()
  const name = drawer.getByPlaceholder(text[3])
  await name.fill('roads_prod')
  await expect(drawer).not.toContainText(text[6])
  await drawer.getByRole('button', { name: text[4] }).click()
  await expect(drawer).toContainText(text[7])
  const expected = { version: 5, bindings: [{ node: 'save', operator: 'save', field: 'target_resource', role: 'target',
    development: resource, production: { ...resource, name: 'roads_prod' } }] }
  expect(calls).toEqual([['POST', expected]])
  await drawer.getByRole('button', { name: text[5] }).click()
  await expect(drawer).toContainText('Draft updated')
  await expect(name).toHaveValue('roads_prod')
  expect(calls).toEqual([['POST', expected], ['PUT', expected]])
})

test('environment settings discard stale mappings explicitly and never expose save to read-only viewers', async ({ page }) => {
  const task = { id: 41, name: 'query', dev_type: 'query', status: 'active' }
  await installMockBackend(page, { taskItems: [task] })
  const calls = []
  const slot = { role: 'engine', field: 'engine_id', development: { engine_id: 7 }, production: { engine_id: 7 } }
  const stale = { ...slot, development: { engine_id: 6 }, production: { engine_id: 8 } }
  const data = { version: 4, engines: [
    { id: 7, name: 'Dev', lifecycle_state: 'active', connection_status: 'online' },
    { id: 8, name: 'Prod', lifecycle_state: 'active', connection_status: 'online' },
    { id: 9, name: 'Offline', lifecycle_state: 'active', connection_status: 'offline' }
  ], query_engine_ids: [7, 8, 9], slots: [slot] }
  await page.route('**/api/v1/develop/task-definitions/41/environment-bindings', route => {
    if (route.request().method() === 'GET') return fulfillJSON(route, { ...data, stale: [stale] })
    calls.push(route.request().postDataJSON())
    return fulfillJSON(route, { ...data, version: 5 })
  })
  const open = async () => {
    await page.goto('/tasks')
    await page.getByRole('button', { name: '更多', exact: true }).click()
    await page.getByRole('menuitem', { name: '环境配置' }).click()
  }
  await open()
  const drawer = page.locator('.el-drawer')
  const save = drawer.getByRole('button', { name: '保存配置' })
  await expect(drawer).toContainText('开发资源已变更')
  await drawer.getByText('与开发共用', { exact: true }).click()
  await drawer.locator('.el-select').click()
  await expect(page.getByRole('option', { name: 'Offline' })).toBeDisabled()
  await page.getByRole('option', { name: 'Prod' }).click()
  await expect(save).toBeDisabled()
  await drawer.getByText('保存时移除上述旧映射').click()
  await save.click()
  await expect(drawer).toContainText('配置已保存')
  expect(calls).toEqual([{ version: 4, bindings: [{ ...slot, production: { engine_id: 8 } }] }])
  const context = structuredClone(developAuthContext)
  context.authorization.role_assignments[0].permissions = ['develop.task.read']
  await page.route('**/api/v1/system/auth/context', route => fulfillJSON(route, context))
  await open()
  await expect(drawer).toContainText('开发资源已变更')
  await expect(save).toHaveCount(0)
  await expect(drawer.getByRole('checkbox')).toHaveCount(0)
})

test('environment picker binds an orchestration result table without changing the query context', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 720 })
  const task = { id: 41, name: 'publish', dev_type: 'query', status: 'active' }
  await installMockBackend(page, { taskItems: [task] })
  const engine = { id: 7, name: 'PG Demo', engine_type: 'postgresql', engine_family: 'tabular', lifecycle_state: 'active', connection_status: 'online' }
  const locator = 'addp://engine/7/path/reports/roads?type=table&item_id=808'
  const leaf = { id: locator, locator, label: 'roads', type: 'table', children: [] }
  const root = { id: 'root', locator: 'addp://engine/7/path?type=server', label: engine.name, type: 'server', children: [leaf] }
  await page.route('**/api/v1/meta/engines*', route => fulfillJSON(route, [engine]))
  await page.route('**/api/v1/meta/resource-tree/7**', route => fulfillJSON(route, root))
  const output = { role: 'result', field: 'target_locator', development: {}, production: {}, resource_type: 'table' }
  const data = { version: 3, engines: [engine], query_engine_ids: [7], slots: [
    { role: 'engine', field: 'engine_id', development: { engine_id: 7 }, production: { engine_id: 7 } },
    output
  ] }
  const calls = []
  await page.route('**/api/v1/develop/task-definitions/41/environment-bindings', route => {
    if (route.request().method() === 'GET') return fulfillJSON(route, { ...data, incomplete: true })
    calls.push(route.request().postDataJSON())
    return fulfillJSON(route, { ...data, version: 4, slots: [data.slots[0], { ...output, production: { locator } }] })
  })
  await page.goto('/tasks')
  await page.getByRole('button', { name: '更多', exact: true }).click()
  await page.getByRole('menuitem', { name: '环境配置' }).click()
  const drawer = page.locator('.el-drawer')
  const result = drawer.locator('section').filter({ hasText: '编排结果表' })
  await expect(result).toContainText('待指定')
  await result.getByText('与开发共用', { exact: true }).click()
  await result.getByRole('button', { name: '选择资源' }).click()
  const picker = page.getByRole('dialog', { name: '选择资源' })
  await picker.locator('.resource-tree-picker .el-select').click()
  await page.getByRole('option', { name: /PG Demo/ }).click()
  await picker.getByText('roads', { exact: true }).click()
  await picker.getByRole('button', { name: '确定', exact: true }).click()
  await expect(result).toContainText('PG Demo / reports / roads')
  await drawer.getByRole('button', { name: '保存配置' }).click()
  await expect(drawer).toContainText('配置已保存')
  expect(calls).toEqual([{ version: 3, bindings: [{ role: 'result', field: 'target_locator', development: {}, production: { locator } }] }])
  expect(await drawer.evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true)
})

for (const locale of ['zh-cn', 'en']) test(`production release requires fresh checks and pins manual runs (${locale})`, async ({ page }) => {
  const task = { id: 41, name: 'roads', dev_type: 'query', status: 'active', last_execution_id: 'development-run', last_execution_status: 'success', last_run_at: '2026-12-01T09:00:00Z' }
  await installMockBackend(page, { taskItems: [task], locale })
  const [more, title, check, publish, run, withdraw, offline, rollback] = locale === 'zh-cn'
    ? ['更多', '生产发布', '检查发布', '确认 · 上线', '生产运行', '下线', '确认 · 下线', '回滚']
    : ['More', 'Production releases', 'Check release', 'Confirm · Publish', 'Run in production', 'Take offline', 'Confirm · Offline', 'Roll back']
  const base = '**/api/v1/develop/task-definitions/41'
  const events = []
  const calls = []
  const slot = { role: 'engine', field: 'engine_id', development: { engine_id: 7 }, production: { engine_id: 8 } }
  await page.route(base + '/revisions/1', route => fulfillJSON(route, { revision_number: 1, draft: { content: { query: 'SELECT 41' } } }))
  const release = { revision_number: 1, plan_hash: 'a'.repeat(64), test_execution_id: task.last_execution_id }
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [{ revision_number: 1, message: 'roads' }], total: 1 }))
  await page.route(base + '/release*', route => {
    if (route.request().method() === 'GET') return fulfillJSON(route, { data: events, head: events.length })
    const data = route.request().postDataJSON()
    calls.push(data)
    const row = { ...release, ...data, actor_id: 1, created_at: '2026-12-01T10:00:00Z' }
    if (route.request().url().endsWith('/release-checks')) return fulfillJSON(route, { release: row, slots: [slot], effects: ['read'] })
    events.unshift({ ...row, number: events.length + 1 })
    return fulfillJSON(route, { release: row })
  })
  await page.route(base + '/releases/1/executions', route => {
    calls.push(route.request().postDataJSON())
    return fulfillJSON(route, { execution_id: 'production-run' })
  })
  await page.goto('/tasks')
  await page.getByRole('button', { name: more, exact: true }).click()
  await page.getByRole('menuitem', { name: title }).click()
  const drawer = page.locator('.el-drawer')
  const button = name => drawer.getByRole('button', { name, exact: true })
  const reason = drawer.locator('input[maxlength="500"]')
  await reason.fill('v1')
  await button(check).click()
  await expect(drawer).toContainText('#7 →')
  await expect(drawer.locator('.comparison .added')).toHaveText('SELECT 41')
  await expect(button(publish)).toBeVisible()
  await reason.fill('changed')
  await expect(button(publish)).toHaveCount(0)
  await button(check).click()
  await button(publish).click()
  await button(run).click()
  await page.locator('.el-message-box').getByRole('button', { name: run, exact: true }).click()
  await expect(drawer).toContainText('production-run')
  await button(withdraw).click()
  await reason.fill('pause')
  await button(offline).click()
  await expect(button(run)).toHaveCount(0)
  await button(rollback).click()
  await reason.fill('restore')
  await button(check).click()
  await expect(drawer).toContainText('#7 →')
  expect(calls[2]).toEqual({ action: 'publish', expected_head: 0, revision_number: 1, test_execution_id: 'development-run', message: 'changed', plan_hash: release.plan_hash })
  expect(calls[3]).toEqual({})
  expect(calls[4]).toEqual({ action: 'offline', expected_head: 1, message: 'pause' })
  expect(calls[5]).toEqual({ action: 'rollback', expected_head: 2, rollback_from: 1, message: 'restore' })
})

test('read-only release history never offers publication or execution', async ({ page }) => {
  await installMockBackend(page, { taskItems: [{ id: 41, name: 'roads', dev_type: 'workflow', status: 'active' }] })
  const context = structuredClone(developAuthContext)
  context.authorization.role_assignments[0].permissions = ['develop.task.read']
  await page.route('**/api/v1/system/auth/context', route => fulfillJSON(route, context))
  await page.route('**/api/v1/develop/task-definitions/41/releases', route => fulfillJSON(route, { data: [
    { number: 1, action: 'publish', revision_number: 2, message: 'known release', actor_id: 9, created_at: '2026-12-01T00:00:00Z' }
  ] }))
  await page.goto('/tasks')
  await page.getByRole('button', { name: '更多', exact: true }).click()
  await page.getByRole('menuitem', { name: '生产发布' }).click()
  const drawer = page.locator('.el-drawer')
  await expect(drawer).toContainText('known release')
  await expect(drawer.getByRole('button', { name: /检查发布|生产运行|下线|回滚/ })).toHaveCount(0)
})

test('production list and release dependents use saved versions and respect workflow read', async ({ page }) => {
  const task = { id: 41, name: 'roads', dev_type: 'query', status: 'active', production: { state: 'online', number: 5, revision: 3, changed: true } }
  await installMockBackend(page, { taskItems: [task] })
  const ctx = structuredClone(developAuthContext)
  const perms = ctx.authorization.role_assignments[0]
  perms.permissions = ['develop.task.read']
  await page.route('**/system/auth/context', route => fulfillJSON(route, ctx))
  await page.route('**/task-definitions/41/releases', route => fulfillJSON(route, { data: [{ number: 5, action: 'publish', revision_number: 3 }] }))
  let calls = 0
  await page.route('**/production-dependencies/develop/41', route => {
    calls++
    return fulfillJSON(route, [{ name: 'Daily', id: 11, release_number: 3, target_number: 2, target_revision: 1 }])
  })
  await page.goto('/tasks')
  await expect(page.getByText('草稿有差异')).toBeVisible()
  const open = () => page.getByRole('button', { name: /已上线.*#5/ }).click()
  await open()
  await expect(page.locator('.production-impact')).toContainText('无编排读取权限')
  expect(calls).toBe(0)
  perms.permissions.push('orchestrator.workflow.read')
  await page.reload()
  await open()
  await expect(page.locator('.production-impact')).toContainText('Daily')
  await expect(page.locator('.production-impact')).toContainText('引用 #2 / V1')
  expect(calls).toBe(1)
})

test('release review requires the actual live baseline and compares it to the checked version', async ({ page }) => {
  const task = { id: 41, name: 'roads', dev_type: 'query', status: 'active', last_execution_id: 'test-run', last_execution_status: 'success', last_run_at: '2026-12-01T09:00:00Z' }
  await installMockBackend(page, { taskItems: [task] })
  const base = '**/api/v1/develop/task-definitions/41'
  await page.route(base + '/releases', route => fulfillJSON(route, { data: [{ number: 5, revision_number: 1, action: 'publish' }] }))
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [{ revision_number: 3, message: 'new' }], total: 1 }))
  let checkedVersion = 1
  await page.route(base + '/release-checks', route => fulfillJSON(route, {
    release: { revision_number: checkedVersion, test_execution_id: 'test-run', plan_hash: 'a'.repeat(64) }, effects: ['read'], slots: []
  }))
  let unavailable = false
  await page.route(base + '/revisions/1', route => unavailable
    ? route.fulfill({ status: 409, json: { error: 'baseline unavailable' } })
    : fulfillJSON(route, { revision_number: 1, draft: { content: { query: 'SELECT 1' } } }))
  await page.route(base + '/revisions/3', route => fulfillJSON(route, { revision_number: 3, draft: { content: { query: 'SELECT 3' } } }))
  await page.goto('/tasks')
  await page.getByRole('button', { name: '更多', exact: true }).click()
  await page.getByRole('menuitem', { name: '生产发布' }).click()
  const drawer = page.locator('.el-drawer')
  await drawer.locator('input[maxlength="500"]').fill('production')
  const check = drawer.getByRole('button', { name: '检查发布' })
  await check.click()
  await expect(drawer.locator('.el-alert--error')).toBeVisible()
  await expect(drawer.getByRole('button', { name: '确认 · 上线' })).toHaveCount(0)
  checkedVersion = 3
  unavailable = true
  await check.click()
  await expect(drawer.locator('.el-alert--error')).toContainText('baseline unavailable')
  await expect(drawer.getByRole('button', { name: '确认 · 上线' })).toHaveCount(0)
  unavailable = false
  await check.click()
  await expect(drawer.locator('.sql .removed')).toHaveText('SELECT 1')
  await expect(drawer.locator('.sql .added')).toHaveText('SELECT 3')
  await expect(drawer.getByRole('button', { name: '确认 · 上线' })).toBeEnabled()
})

test('production impact checks only the requested owner and distinguishes rollback releases', async ({ page }) => {
  const task = { id: 41, name: 'roads', dev_type: 'query', status: 'active', production: { state: 'online', number: 3, revision: 1 } }
  await installMockBackend(page, { taskItems: [task] })
  const context = structuredClone(developAuthContext)
  context.authorization.role_assignments[0].permissions.push('orchestrator.workflow.read')
  await page.route('**/system/auth/context', route => fulfillJSON(route, context))
  const base = '**/task-definitions/41'
  await page.route(base + '/releases', route => fulfillJSON(route, { data: [{ action: 'rollback', number: 3, revision_number: 1 }] }))
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [], total: 0 }))
  let unavailable = false
  await page.route('**/production-dependencies/develop/41', route => unavailable
    ? route.fulfill({ status: 503, json: {} })
    : fulfillJSON(route, [
      { id: 11, name: 'Daily', release_number: 4, target_number: 1, target_revision: 1, enabled: false },
      { id: 12, name: 'Weekly', release_number: 5, target_number: 3, target_revision: 1, enabled: true, schedule: '0 3 * * 1' },
      { id: 12, name: 'Weekly', release_number: 5, target_number: 2, target_revision: 2, enabled: true, schedule: '0 3 * * 1' }
    ]))
  const requests = []
  const pin = { module: 'develop', task_type: 'query', task_id: '41', number: '1', revision: '1' }
  await page.route('**/orchestrator/orchestrations/**', route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.split('/orchestrations/')[1]
    requests.push(req.method() + ' ' + path)
    if (path === '11/versions') return fulfillJSON(route, {
      task: { id: 11, online: true, release_number: 4 }, releases: [{ number: 4, revision: 2 }],
      draft: { pins: { read: pin } }, latest: { read: { ...pin, number: '3' } }
    })
    if (path === '11/versions/2') return fulfillJSON(route, {
      definition: { steps: [{ id: 'read', name: 'Read roads' }] }, pins: { read: pin }, checks: { read: 'newer' }
    })
    return route.fulfill({ status: 404, json: {} })
  })
  await page.goto('/tasks')
  await page.getByRole('button', { name: /已上线.*#3/ }).click()
  const panel = page.locator('.production-impact')
  await expect(panel).toContainText('共 2 个线上编排，3 条引用，其中 2 条固定在历史发布')
  await expect(panel.locator('li').nth(1)).toContainText('当前发布')
  await expect(panel.locator('li').nth(1).getByRole('button')).toHaveCount(0)
  await expect(panel.getByRole('button', { name: '选择性批量升级' })).toHaveCount(0)
  const daily = panel.locator('li').first()
  await expect(daily).toContainText('定时未启用')
  expect(requests).toEqual([])
  await daily.getByRole('button', { name: '核对升级 #3' }).click()
  await expect(daily).toContainText('Read roads · 可在编排草稿中选择 #3 / V1')
  expect(requests).toEqual(['GET 11/versions', 'GET 11/versions/2'])
  unavailable = true
  await panel.getByRole('button', { name: '刷新引用' }).click()
  await expect(panel).toContainText('无法确认线上依赖')
  await expect(panel).not.toContainText('Daily')
  await expect(panel).not.toContainText('没有线上编排引用此任务')
})

test('production upgrade checks selected owners once and publishes only reviewed direct references', async ({ page }) => {
  const task = { id: 41, name: 'roads', dev_type: 'query', status: 'active', production: { state: 'online', number: 3, revision: 1 } }
  await installMockBackend(page, { taskItems: [task] })
  const context = structuredClone(developAuthContext)
  context.authorization.role_assignments[0].permissions.push('orchestrator.workflow.read', 'orchestrator.workflow.update', 'orchestrator.workflow.execute')
  await page.route('**/system/auth/context', route => fulfillJSON(route, context))
  const base = '**/task-definitions/41'
  await page.route(base + '/releases', route => fulfillJSON(route, { data: [{ action: 'rollback', number: 3, revision_number: 1 }] }))
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [], total: 0 }))
  const rows = ['Untouched', 'Draft', 'Conflict', 'Lost', 'Daily'].map((name, i) => ({
    id: i + 11, name, version: 7, release_number: 4, target_number: 1, target_revision: 1, enabled: false
  }))
  await page.route('**/production-dependencies/develop/41', route => fulfillJSON(route, [...rows, { ...rows[4], target_number: 2 }]))
  const calls = []
  const digest = 'b'.repeat(64)
  await page.route('**/orchestrator/orchestrations/*/release-upgrades', route => {
    const id = Number(new URL(route.request().url()).pathname.split('/').at(-2))
    const command = route.request().postDataJSON()
    calls.push([id, command])
    if (id === 12) return route.fulfill({ status: 409, json: { error_code: 'upgrade_draft' } })
    if (command.action === 'check') return fulfillJSON(route, { version: 7, digest, changes: [{ id: 's', name: 'Read', number: 1, revision: 1 }] })
    if (id === 13) return route.fulfill({ status: 409, json: { error_code: 'resource_version_conflict' } })
    if (id === 14) return route.abort()
    return fulfillJSON(route, { version: 8, release: { task_id: id, number: 5, revision: 4, digest } })
  })
  await page.goto('/tasks')
  await page.getByRole('button', { name: /已上线.*#3/ }).click()
  await page.getByRole('button', { name: '选择性批量升级' }).click()
  const batch = page.locator('.upgrade')
  await expect(batch.getByRole('checkbox')).toHaveCount(5)
  await expect(batch.locator(':checked')).toHaveCount(0)
  await expect(page.getByRole('button', { name: /预检所选/ })).toBeDisabled()
  for (const name of ['Draft', 'Conflict', 'Lost', 'Daily']) await batch.getByText(name, { exact: false }).first().click()
  await page.getByRole('button', { name: '预检所选（4）' }).click()
  await expect(batch).toContainText('草稿与线上版本不同')
  await expect(batch).toContainText('Read (s) · #1 / V1 → #3 / V1')
  const check = { action: 'check', version: 7, release_number: 4, module: 'develop', task_id: 41, number: 3, revision: 1 }
  const apply = page.getByRole('button', { name: '确认升级并上线（3）' })
  await expect(apply).toBeDisabled()
  expect(calls).toEqual([12, 13, 14, 15].map(id => [id, check]))
  await batch.getByPlaceholder('填写升级说明').fill('Reviewed')
  await apply.click()
  await expect(batch).toContainText('已上线 #5 / V4')
  await expect(batch).toContainText('版本冲突')
  await expect(batch).toContainText('发布结果未确认')
  await expect(apply).toHaveCount(0)
  expect(calls.slice(4)).toEqual([13, 14, 15].map(id => [id, { ...check, action: 'apply', digest, message: 'Reviewed' }]))
})

test('production health is read on demand and selective rollback requires explicit review', async ({ page }) => {
  const task = { id: 41, name: 'roads', dev_type: 'query', status: 'active', production: { state: 'online', number: 3, revision: 1 } }
  await installMockBackend(page, { taskItems: [task] })
  const context = structuredClone(developAuthContext)
  context.authorization.role_assignments[0].permissions.push('develop.data_read.execute', 'orchestrator.workflow.read', 'orchestrator.workflow.update', 'orchestrator.workflow.execute')
  await page.route('**/system/auth/context', route => fulfillJSON(route, context))
  const base = '**/task-definitions/41'
  await page.route(base + '/releases', route => fulfillJSON(route, { data: [{ action: 'rollback', number: 3, revision_number: 1 }] }))
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [], total: 0 }))
  let reads = 0
  const run = { execution_id: 'failed-run', status: 'failed', failure_category: 'permission_denied', created_at: '2026-12-01T09:00:00Z', duration_ms: 400 }
  const sample = { number: 3, revision: 1, first: run, recent: [run, { ...run, execution_id: 'ok', status: 'success', duration_ms: 200, failure_category: undefined }] }
  await page.route(base + '/releases/3/health', route => {
    reads++
    return reads === 1 ? route.fulfill({ status: 503, json: {} }) : fulfillJSON(route, {
      current: sample, previous: { number: 2, revision: 2, recent: [] }
    })
  })
  const rows = ['Keep', 'Revert', 'Regular'].map((name, index) => ({
    id: index + 7, name, version: 8, release_number: 5, target_number: 3, target_revision: 1, enabled: false, upgraded: index !== 2
  }))
  await page.route('**/production-dependencies/develop/41', route => fulfillJSON(route, rows))
  await page.route('**/orchestrator/orchestrations/8/releases/5/health', route => fulfillJSON(route, {
    current: { ...sample, number: 5, revision: 4 }
  }))
  const calls = []
  const digest = 'c'.repeat(64)
  await page.route('**/orchestrator/orchestrations/*/release-upgrades', route => {
    const command = route.request().postDataJSON()
    calls.push([new URL(route.request().url()).pathname.split('/').at(-2), command])
    return fulfillJSON(route, command.action === 'check_rollback'
      ? { version: 8, restore_number: 4, restore_revision: 2, digest, changes: [{ id: 's', name: 'Read', number: 1, revision: 1 }] }
      : { version: 9, release: { task_id: 8, number: 6, revision: 2, digest, rollback_from: 4, action: 'rollback' } })
  })
  await page.goto('/tasks')
  await page.getByRole('button', { name: /已上线.*#3/ }).click()
  await expect(page.locator('.production-impact')).toContainText('Revert')
  expect(reads).toBe(0)
  const health = page.locator('.releases > .release-health')
  await health.locator('summary').click()
  await expect(health).toContainText('无法核实运行记录')
  await expect(health).not.toContainText('没有可见的留存执行记录')
  await health.getByRole('button', { name: '刷新记录' }).click()
  await expect(health).toContainText('成功率 50%')
  await expect(health).toContainText('平均耗时 300 毫秒')
  await expect(health).toContainText('上一发布 · #2 / V2')
  await expect(health).toContainText('没有可见的留存执行记录')
  await health.getByText('查看 2 条记录').click()
  await expect(health).toContainText('读取或执行权限不足')
  await page.locator('.production-impact li').nth(1).locator('summary').click()
  await expect(page.locator('.production-impact')).toContainText('所选发布 · #5 / V4')
  await page.getByRole('button', { name: '选择性回退' }).click()
  const batch = page.locator('.upgrade')
  await expect(batch.getByRole('checkbox')).toHaveCount(2)
  await expect(batch.locator(':checked')).toHaveCount(0)
  await batch.getByText(/Revert/).first().click()
  expect(calls).toEqual([])
  await page.getByRole('button', { name: '预检所选（1）' }).click()
  await expect(batch).toContainText('恢复编排发布 #4 / V2 的内容')
  await expect(batch).toContainText('Read (s) · #3 / V1 → #1 / V1')
  const confirm = page.getByRole('button', { name: '确认回退并上线（1）' })
  await expect(confirm).toBeDisabled()
  const check = { action: 'check_rollback', version: 8, release_number: 5, module: 'develop', task_id: 41, number: 3, revision: 1 }
  expect(calls).toEqual([['8', check]])
  await batch.getByPlaceholder('填写回退原因').fill('reviewed')
  await confirm.click()
  await expect(batch).toContainText('已上线 #6 / V2')
  expect(calls).toEqual([['8', check], ['8', { ...check, action: 'apply_rollback', digest, message: 'reviewed' }]])
})

for (const locale of ['zh-cn', 'en']) test(`production table writes show the mapped target without offering orchestration (${locale})`, async ({ page }) => {
  const task = { id: 41, name: 'buffer', dev_type: 'workflow', status: 'active', last_execution_id: 'development-run', last_execution_status: 'success', last_run_at: '2026-12-01T09:00:00Z' }
  await installMockBackend(page, { taskItems: [task], locale })
  const base = '**/api/v1/develop/task-definitions/41'
  await page.route(base + '/releases', route => fulfillJSON(route, { data: [], head: 0 }))
  await page.route(base + '/revisions?*', route => fulfillJSON(route, { data: [{ revision_number: 1, message: 'buffer' }], total: 1 }))
  await page.route(base + '/revisions/1', route => fulfillJSON(route, { revision_number: 1, draft: { content: { workflow_definition: { tasks: [] } } } }))
  const target = 'addp://engine/10/path/analytics/live_buffers?type=table'
  await page.route(base + '/release-checks', route => fulfillJSON(route, {
    release: { revision_number: 1, manual_only: true, test_execution_id: task.last_execution_id, plan_hash: 'a'.repeat(64) },
    slots: [], effects: ['read', 'write'], table_write: { node: 'save1', mode: 'append', target, blocker: 'authorization' }
  }))
  const zh = locale === 'zh-cn'
  await page.goto('/tasks')
  await page.getByRole('button', { name: zh ? '更多' : 'More', exact: true }).click()
  await page.getByRole('menuitem', { name: zh ? '生产发布' : 'Production releases' }).click()
  const drawer = page.locator('.el-drawer')
  await drawer.locator('input[maxlength="500"]').fill('review')
  await drawer.getByRole('button', { name: zh ? '检查发布' : 'Check release', exact: true }).click()
  await expect(drawer).toContainText('save1 · ' + target)
  await expect(drawer).toContainText(zh ? '重复执行可能产生重复数据' : 'Running again may duplicate data')
  await expect(drawer).toContainText(zh ? '原表身份和写入权限尚未核验' : 'Table identity and write access are unverified')
  await expect(drawer).toContainText(zh ? '仅可手动运行' : 'Manual runs only')
})

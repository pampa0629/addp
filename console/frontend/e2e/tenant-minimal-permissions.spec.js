import { expect, test } from '@playwright/test'

async function openAsTenant(page, path, permissions, { configurationEntries } = {}) {
  const businessRequests = []
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const pathname = new URL(route.request().url()).pathname
    if (pathname === '/api/v1/system/refresh') {
      return route.fulfill({ json: { access_token: 'minimal-permissions-token', expires_in: 300 } })
    }
    if (pathname === '/api/v1/system/users/me') {
      return route.fulfill({ json: { id: 32, username: 'minimal-permissions-user' } })
    }
    if (pathname === '/api/v1/system/auth/context') {
      return route.fulfill({ json: {
        context: { type: 'tenant', tenant_id: '3' },
        authorization: { role_assignments: [{
          scope: { type: 'tenant', tenant_id: '3' }, permissions
        }] }
      } })
    }
    if (pathname === '/api/v1/system/configuration-management/entries' && configurationEntries) {
      return route.fulfill({ json: configurationEntries })
    }
    businessRequests.push(pathname)
    return route.fulfill({ status: 403, json: { error: 'unexpected_business_request' } })
  })
  await page.route('**/module-ui/**', route =>
    route.fulfill({ contentType: 'text/html', body: '<title>Module fixture</title>' }))
  await page.goto(path)
  return businessRequests
}

async function expectDenied(page, path) {
  await page.goto(path)
  await expect(page.locator('.el-result')).toContainText('无权访问')
  await expect(page.locator('iframe.module-iframe')).toHaveCount(0)
}

const independentlyReadablePages = [
  ['/ontology/ontologies', ['ontology.revision.read']],
  ['/transfer/tasks', ['transfer.task.read']],
  ['/security/classification-grading', ['security.classification.read', 'security.grade.read']],
  ['/standard/domains', ['standard.domain.read']],
  ['/modeling/entities', ['model.entity.read', 'standard.domain.read']],
  ['/quality/plans', ['quality.plan.read']],
  ['/develop/sql', ['develop.task.read', 'meta.catalog.read']],
  ['/manager/data-explorer', ['manager.data_item.read']],
  ['/manager/data-retrieval', ['manager.search.execute', 'manager.data_item.read']],
  ['/service/query-services', ['service.definition.read']],
  ['/workbench/applications', ['workbench.data_application.read']],
  ['/orchestrator/orchestrations', ['orchestrator.workflow.read']],
  ['/catalog/entries', ['catalog.entry.read']],
  ['/asset/assets', ['asset.management.read', 'asset.entry.read', 'asset.category.read']],
  ['/agent', ['agent.session.read']],
  ['/graph/ontologies', ['graph.ontology.read']],
  ['/inference/settings/models', ['inference.provider.read', 'inference.deployment.read', 'inference.profile.read']]
]

for (const [path, permissions] of independentlyReadablePages) {
  test(`${path} opens with its minimal page permissions`, async ({ page }) => {
    const businessRequests = await openAsTenant(page, path, permissions)
    await expect(page.locator('iframe.module-iframe'), path).toHaveCount(1)
    await expect(page.locator('.el-result'), path).toHaveCount(0)
    if (path === '/workbench/applications') {
      const moduleUrl = new URL(await page.locator('iframe.module-iframe').getAttribute('src'))
      expect(moduleUrl.origin).toBe(new URL(page.url()).origin)
      expect(moduleUrl.pathname).toBe('/module-ui/workbench/applications')
    }
    expect(businessRequests).toEqual([])
  })
}

test('emergency session records use the Accounts iframe with only the read permission', async ({ page }) => {
  const path = '/system/iam/accounts?tab=emergency-sessions'
  const businessRequests = await openAsTenant(page, path, ['iam.emergency_session_revocation.read'])
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/module-ui\/system\/iam\/accounts\?tab=emergency-sessions$/)
  await expect(page.locator('.sidebar').getByText('账号管理', { exact: true })).toBeVisible()
  expect(businessRequests).toEqual([])
})

test('emergency execution permission alone cannot open the Accounts iframe', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/system/iam/accounts?tab=emergency-sessions', ['iam.emergency_session_revocation.execute'])
  await expect(page.locator('.el-result')).toContainText('无权访问')
  await expect(page.locator('iframe.module-iframe')).toHaveCount(0)
  expect(businessRequests).toEqual([])
})

test('Manager item reader with search opens Data Explorer and can navigate to retrieval', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/', ['manager.search.execute', 'manager.data_item.read'])
  await page.getByText('所有模块', { exact: true }).click()
  const managerCard = page.locator('.module-card').filter({ has: page.getByRole('heading', { name: '数据管理' }) })
  await expect(managerCard).toBeVisible()
  await managerCard.click()
  await expect(page).toHaveURL(/\/manager\/data-explorer$/)
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/data-explorer$/)
  await page.locator('.sidebar').getByText('数据检索', { exact: true }).click()
  await expect(page).toHaveURL(/\/manager\/data-retrieval$/)
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/data-retrieval$/)
  expect(businessRequests).toEqual([])
})

test('create-only Transfer account opens the wizard from the Console module root', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/transfer', ['transfer.task.create', 'meta.catalog.read'])
  await expect(page).toHaveURL(/\/transfer\/tasks\/create$/)
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/tasks\/create$/)
  expect(businessRequests).toEqual([])
})

test('execution-only Monitor account opens its permitted page from the Console module root', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/monitor', ['monitor.execution.read'])
  await expect(page).toHaveURL(/\/monitor\/executions$/)
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/executions$/)
  expect(businessRequests).toEqual([])
})

test('a module root without page permissions shows no business iframe', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/transfer', [])
  await expect(page.locator('.el-result')).toContainText('无权访问')
  await expect(page.locator('iframe.module-iframe')).toHaveCount(0)
  expect(businessRequests).toEqual([])
})

test('statistics-only account sees Monitor dashboard without execution access', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/monitor/dashboard', ['monitor.statistics.read'])
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/dashboard$/)
  await expect(page.locator('.sidebar .el-menu-item')).toHaveCount(1)
  await expectDenied(page, '/monitor/executions')
  expect(businessRequests).toEqual([])
})

test('Meta scan needs the live engine catalog in addition to Meta reads', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/meta/scan', [
    'meta.catalog.read', 'meta.scan_task.read'
  ])
  await expect(page.locator('.el-result')).toContainText('无权访问')
  await expect(page.locator('iframe.module-iframe')).toHaveCount(0)
  expect(businessRequests).toEqual([])
})

test('a completed Meta scan read grant opens only its permitted entry', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/meta/scan', [
    'meta.catalog.read', 'meta.scan_task.read', 'system.engine_catalog.read'
  ])
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/scan$/)
  await expect(page.locator('.sidebar .el-menu-item')).toHaveCount(1)
  await expectDenied(page, '/system/engines')
  expect(businessRequests).toEqual([])
})

test('Console logo restores the full home from API docs and groups already at /', async ({ page }) => {
  await openAsTenant(page, '/', ['transfer.task.read', 'standard.domain.read'])
  const home = page.locator('.home-view')
  const groups = page.locator('.group-tabs')
  const logo = page.locator('.logo-area')
  await expect(home).toBeVisible()
  const historyLength = await page.evaluate(() => history.length)

  await groups.getByRole('button', { name: 'API 文档' }).click()
  await expect(page.locator('.api-docs-view')).toBeVisible()
  await logo.locator('h1').click()
  await expect(home).toBeVisible()
  await expect(groups.locator('.is-active')).toHaveCount(0)

  await groups.getByRole('button', { name: '数据准备' }).click()
  await expect(page.locator('.sidebar')).toBeVisible()
  await logo.locator('img').click()
  await expect(page.locator('.sidebar')).toHaveCount(0)
  await expect(groups.locator('.is-active')).toHaveCount(0)
  await expect(home).toBeVisible()
  await expect(page).toHaveURL('/')
  expect(await page.evaluate(() => history.length)).toBe(historyLength)
})

test('same-tenant AuthContext refresh updates the Console home status snapshot', async ({ page }) => {
  let permissions = []
  let engineReads = 0
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const pathname = new URL(route.request().url()).pathname
    if (pathname === '/api/v1/system/refresh') {
      return route.fulfill({ json: { access_token: 'initial-token', expires_in: 300 } })
    }
    if (pathname === '/api/v1/system/users/me') {
      return route.fulfill({ json: { id: 32, username: 'minimal-permissions-user' } })
    }
    if (pathname === '/api/v1/system/auth/context') {
      return route.fulfill({ json: {
        context: { type: 'tenant', tenant_id: '3' },
        authorization: { role_assignments: [{ scope: { type: 'tenant', tenant_id: '3' }, permissions }] }
      } })
    }
    if (pathname === '/api/v1/system/engines') {
      engineReads += 1
      return route.fulfill({ json: [{ id: 1 }, { id: 2 }] })
    }
    return route.fulfill({ status: 403, json: { error: 'unexpected_business_request' } })
  })

  await page.goto('/')
  await expect(page.getByText('当前账号暂无可用业务模块')).toBeVisible()
  await expect(page.locator('.status-snapshot')).toHaveCount(0)
  expect(engineReads).toBe(0)

  const refreshAuthContext = () => page.evaluate(async () => {
    const { useAuthStore } = await import('/src/store/auth.js')
    await useAuthStore().fetchAuthContext({ force: true })
  })

  permissions = ['system.engine.read']
  await refreshAuthContext()
  await expect(page.locator('.status-snapshot .stat-value')).toContainText('2')
  expect(engineReads).toBe(1)

  permissions = []
  await refreshAuthContext()
  await expect(page.locator('.status-snapshot')).toHaveCount(0)
  expect(engineReads).toBe(1)
})

test('role revocation refreshes an active session and removes the page from every open tab', async ({ context, page }) => {
  let revoked = false
  let refreshRequests = 0
  let moduleLoads = 0
  const taskTokens = []
  const unexpectedRequests = []
  await context.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await context.route('**/api/v1/**', async route => {
    const request = route.request()
    const pathname = new URL(request.url()).pathname
    if (pathname === '/api/v1/system/refresh') {
      refreshRequests += 1
      return route.fulfill({ json: {
        access_token: revoked ? 'revocation-fresh-token' : 'revocation-original-token', expires_in: 300
      } })
    }
    const token = await request.headerValue('authorization')
    if (pathname === '/api/v1/transfer/tasks') {
      taskTokens.push(token)
      return route.fulfill({ status: token === 'Bearer revocation-original-token' ? 401 : 403,
        json: { error: 'permission_denied' } })
    }
    if (revoked && token !== 'Bearer revocation-fresh-token') {
      return route.fulfill({ status: 401, json: { error: 'authentication_required' } })
    }
    if (pathname === '/api/v1/system/users/me') {
      return route.fulfill({ json: { id: '32', display_name: 'Role revocation fixture' } })
    }
    if (pathname === '/api/v1/system/auth/context') {
      const scope = { type: 'tenant', tenant_id: '3' }
      return route.fulfill({ json: {
        context: { type: 'tenant', tenant_id: '3', tenant_membership_id: '32' },
        authorization: { role_assignments: [
          { role_key: 'custom.monitor', scope, permissions: ['monitor.statistics.read'] },
          ...(!revoked ? [{ role_key: 'custom.transfer', scope, permissions: ['transfer.task.read'] }] : [])
        ] }
      } })
    }
    unexpectedRequests.push(pathname)
    return route.fulfill({ status: 403, json: { error: 'unexpected_business_request' } })
  })
  await context.route('**/module-ui/**', route => {
    moduleLoads += 1
    return route.fulfill({ contentType: 'text/html', body: '<title>Module fixture</title>' })
  })

  await page.goto('/transfer/tasks')
  await expect(page.locator('iframe.module-iframe')).toHaveCount(1)
  const peer = await context.newPage()
  await peer.goto('/transfer/tasks')
  await expect(peer.locator('iframe.module-iframe')).toHaveCount(1)
  await expect.poll(() => moduleLoads).toBe(2)
  const initialRefreshRequests = refreshRequests

  revoked = true
  const status = await page.evaluate(async () => {
    const { default: client } = await import('/src/api/client.js')
    try {
      await client.get('/transfer/tasks')
      return 200
    } catch (error) {
      return error.response.status
    }
  })
  expect(status).toBe(403)
  expect(taskTokens).toEqual(['Bearer revocation-original-token', 'Bearer revocation-fresh-token'])
  expect(refreshRequests).toBe(initialRefreshRequests + 1)
  for (const tab of [page, peer]) {
    await expect(tab).toHaveURL(/\/transfer\/tasks$/)
    await expect(tab.locator('.el-result')).toContainText('无权访问')
    await expect(tab.locator('iframe.module-iframe')).toHaveCount(0)
    await expect(tab.locator('.sidebar .el-menu-item').filter({ hasText: '传输任务' })).toHaveCount(0)
    expect(await tab.evaluate(async () => {
      const { useAuthStore } = await import('/src/store/auth.js')
      return useAuthStore().sessionStatus
    })).toBe('authenticated')
  }

  await expectDenied(page, '/transfer/tasks')
  expect(moduleLoads).toBe(2)
  await page.goto('/monitor/dashboard')
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/dashboard$/)
  await expect.poll(() => moduleLoads).toBe(3)
  expect(unexpectedRequests).toEqual([])
})

for (const contextFailure of [false, true]) {
  test(`role expiry removes the active page in both tabs and preserves other roles (context failure: ${contextFailure})`, async ({ context, page }) => {
    const start = new Date('2026-09-30T00:00:00Z')
    const expiry = new Date(start.getTime() + 120_000)
    let expired = false
    let refreshRequests = 0
    let contextRequests = 0
    let monitorLoads = 0
    let unavailable = contextFailure
    await context.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
    await context.route('**/api/v1/**', route => {
      const path = new URL(route.request().url()).pathname
      if (path.endsWith('/refresh')) {
        refreshRequests += 1
        return route.fulfill({ json: { access_token: 'role-expiry-token', expires_in: 300 } })
      }
      if (path.endsWith('/users/me')) return route.fulfill({ json: { id: '32', display_name: 'Expiry fixture' } })
      if (path.endsWith('/auth/context')) {
        contextRequests += 1
        if (expired && unavailable) return route.fulfill({ status: 503, json: { error: 'unavailable' } })
        const scope = { type: 'tenant', tenant_id: '3' }
        return route.fulfill({ json: {
          context: { type: 'tenant', tenant_id: '3' },
          authorization: { role_assignments: [
            { scope, permissions: ['monitor.statistics.read'], valid_until: null },
            ...(!expired ? [{ scope, permissions: ['transfer.task.read'], valid_until: expiry.toISOString() }] : [])
          ] }
        } })
      }
      return route.fulfill({ status: 403, json: { error: 'unexpected_business_request' } })
    })
    await context.route('**/module-ui/**', route => {
      if (new URL(route.request().url()).pathname === '/module-ui/monitor/dashboard') monitorLoads += 1
      return route.fulfill({ contentType: 'text/html', body: '<title>Module fixture</title>' })
    })

    await page.clock.install({ time: start })
    await page.goto('/transfer/tasks')
    await expect(page.locator('iframe.module-iframe')).toHaveCount(1)
    const peer = await context.newPage()
    await peer.goto('/transfer/tasks')
    await expect(peer.locator('iframe.module-iframe')).toHaveCount(1)
    const remaining = await context.newPage()
    await remaining.goto('/monitor/dashboard')
    await expect(remaining.locator('iframe.module-iframe')).toHaveCount(1)
    await expect.poll(() => monitorLoads).toBe(1)
    await page.clock.pauseAt(new Date(start.getTime() + 10_000))
    const initialRefreshRequests = refreshRequests
    const initialContextRequests = contextRequests
    await page.clock.runFor(109_999)
    for (const tab of [page, peer]) {
      await expect(tab.locator('iframe.module-iframe')).toHaveCount(1)
    }
    expired = true
    await page.clock.runFor(1)
    for (const tab of [page, peer]) {
      await expect(tab.locator('.el-result')).toContainText('无权访问')
      await expect(tab.locator('iframe.module-iframe')).toHaveCount(0)
      await expect(tab.locator('.sidebar .el-menu-item').filter({ hasText: '传输任务' })).toHaveCount(0)
      expect(await tab.evaluate(async () => {
        const { useAuthStore } = await import('/src/store/auth.js')
        const store = useAuthStore()
        return { status: store.sessionStatus, permissions: store.permissions }
      })).toEqual({ status: 'authenticated', permissions: ['monitor.statistics.read'] })
    }
    await expect.poll(() => contextRequests).toBe(initialContextRequests + 3)
    expect(refreshRequests).toBe(initialRefreshRequests)
    await expect(remaining.locator('iframe.module-iframe')).toHaveAttribute('src', /\/dashboard$/)
    expect(monitorLoads).toBe(1)
    await page.evaluate(async () => {
      const { default: router } = await import('/src/router/index.js')
      await router.push('/monitor/dashboard')
    })
    await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/dashboard$/)
    unavailable = false
    await expectDenied(page, '/transfer/tasks')
  })
}

test('configuration owner direct URL does not inherit access from a different owner', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/configuration/monitor', ['develop.configuration.read'])
  await expect(page.locator('.el-result')).toContainText('无权访问')
  await expect(page.locator('[data-testid="configuration-management"]')).toHaveCount(0)
  expect(businessRequests).toEqual([])
})

test('configuration hub omits entries whose page needs an ungranted reference catalog', async ({ page }) => {
  const entries = ['agent', 'develop'].map(owner => ({
    id: `${owner}.configuration`,
    owner_module: owner,
    frontend_route: `/configuration/${owner}`,
    scope_types: ['platform_default_with_tenant_override'],
    available: true
  }))
  const businessRequests = await openAsTenant(page, '/configuration', [
    'agent.configuration.read', 'develop.configuration.read'
  ], { configurationEntries: entries })
  const configuration = page.getByTestId('configuration-management')
  const title = configuration.getByRole('heading', { level: 1 })
  const rows = configuration.locator('.entries-table .el-table__row')
  await expect(title).toHaveText('配置管理')
  await expect(rows).toHaveCount(1)
  await expect(rows).toContainText('develop')

  await page.route('**/api/v1/develop/settings/execution-policy', route => {
    expect(route.request().method()).toBe('GET')
    return route.fulfill({ json: { default_query_timeout: 30 } })
  })
  await rows.click()
  await expect(page).toHaveURL(/\/configuration\/develop$/)
  await expect(title).toHaveText('数据开发')
  await page.getByRole('button', { name: 'CN', exact: true }).click()
  await page.getByRole('menuitem', { name: 'English', exact: true }).click()
  await expect(title).toHaveText('Data Development')
  expect(businessRequests).toEqual([])
})

test('same-tenant configuration grants refresh the visible owner entries immediately', async ({ page }) => {
  let permissions = ['develop.configuration.read']
  let entryReads = 0
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const pathname = new URL(route.request().url()).pathname
    if (pathname === '/api/v1/system/refresh') {
      return route.fulfill({ json: { access_token: 'configuration-refresh-token', expires_in: 300 } })
    }
    if (pathname === '/api/v1/system/users/me') {
      return route.fulfill({ json: { id: 34, username: 'configuration-refresh-user' } })
    }
    if (pathname === '/api/v1/system/auth/context') {
      return route.fulfill({ json: {
        context: { type: 'tenant', tenant_id: '3' },
        authorization: { role_assignments: [{ scope: { type: 'tenant', tenant_id: '3' }, permissions }] }
      } })
    }
    if (pathname === '/api/v1/system/configuration-management/entries') {
      entryReads += 1
      const owners = permissions.includes('agent.configuration.read') ? ['agent', 'develop'] : ['develop']
      return route.fulfill({ json: owners.map(owner => ({
        id: `${owner}.configuration`, owner_module: owner,
        frontend_route: `/configuration/${owner}`,
        scope_types: ['platform_default_with_tenant_override'], available: true
      })) })
    }
    return route.fulfill({ status: 403, json: { error: 'unexpected_business_request' } })
  })

  await page.goto('/configuration')
  await expect(page.locator('.entries-table .el-table__row')).toHaveCount(1)
  expect(entryReads).toBe(1)

  permissions = ['develop.configuration.read', 'agent.configuration.read', 'inference.profile.read']
  await page.evaluate(async () => {
    const { useAuthStore } = await import('/src/store/auth.js')
    await useAuthStore().fetchAuthContext({ force: true })
  })
  await expect(page.locator('.entries-table .el-table__row')).toHaveCount(2)
  expect(entryReads).toBe(2)
})

test('platform Inference configuration entry opens with all three management reads', async ({ page }) => {
  const businessRequests = []
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', route => {
    const pathname = new URL(route.request().url()).pathname
    if (pathname === '/api/v1/system/refresh') {
      return route.fulfill({ json: { access_token: 'platform-inference-token', expires_in: 300 } })
    }
    if (pathname === '/api/v1/system/users/me') {
      return route.fulfill({ json: { id: 33, username: 'platform-inference-user' } })
    }
    if (pathname === '/api/v1/system/auth/context') {
      return route.fulfill({ json: {
        context: { type: 'platform' },
        authorization: { role_assignments: [{
          scope: { type: 'platform' },
          permissions: ['inference.provider.read', 'inference.deployment.read', 'inference.profile.read']
        }] }
      } })
    }
    businessRequests.push(pathname)
    return route.fulfill({ status: 403, json: { error: 'unexpected_business_request' } })
  })
  await page.route('**/module-ui/**', route =>
    route.fulfill({ contentType: 'text/html', body: '<title>Module fixture</title>' }))
  await page.goto('/inference/settings/models')
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/settings\/models$/)
  await expect(page.locator('.el-result')).toHaveCount(0)
  expect(businessRequests).toEqual([])
})

test('Manager task reads cannot open embedding without the narrow model label grant', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/manager/tasks/quick-view', [
    'manager.derived_artifact.read', 'manager.data_item.read'
  ])
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/tasks\/quick-view$/)
  await expectDenied(page, '/manager/tasks/embedding')
  expect(businessRequests).toEqual([])
})

test('the narrow model label grant unlocks embedding without model administration', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/manager/tasks/embedding', [
    'manager.derived_artifact.read', 'manager.data_item.read', 'inference.model_label.read'
  ])
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/tasks\/embedding$/)
  await expectDenied(page, '/inference/settings/models')
  expect(businessRequests).toEqual([])
})

test('Tenant role reader sees IAM roles but no account administration', async ({ page }) => {
  const businessRequests = await openAsTenant(page, '/system/iam/roles', ['iam.tenant_role.read'])
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', /\/iam\/roles$/)
  await expect(page.locator('.sidebar .el-menu-item')).toHaveCount(1)
  await expectDenied(page, '/system/iam/accounts')
  expect(businessRequests).toEqual([])
})

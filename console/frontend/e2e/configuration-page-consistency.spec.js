import { expect, test } from '@playwright/test'

const owners = [
  { owner: 'agent', zh: 'AI 智能体', en: 'AI Agent', tenant: true },
  { owner: 'copilot', zh: 'AI 助手', en: 'AI Assistant', tenant: true },
  { owner: 'develop', zh: '数据开发', en: 'Data Development', tenant: true },
  { owner: 'manager', zh: '数据管理', en: 'Data Management', tenant: true },
  { owner: 'transfer', zh: '数据传输', en: 'Data Transfer' },
  { owner: 'monitor', zh: '统一监控', en: 'Runtime Monitor' },
  { owner: 'service', zh: '数据服务', en: 'Data Services' }
]
const policies = {
  '/api/v1/develop/settings/execution-policy': {
    version: 1, default_query_timeout: 30, max_query_timeout: 300, query_result_limit: 500,
    query_concurrency: 20, query_per_engine_concurrency: 5, workflow_concurrency: 2, notebook_concurrency: 1
  },
  '/api/v1/manager/settings/quick-view-policy': {
    version: 1, direct_flatgeobuf_max_rows: 3500, realtime_tile_timeout_ms: 3100,
    realtime_tile_retry_after_sec: 45, raster_mosaic_generation_timeout_seconds: 8100
  },
  '/api/v1/transfer/settings/continuous-policy': {
    version: 1, diagnostics_interval_seconds: 30, retention_degraded_horizon_seconds: 60,
    retention_critical_horizon_seconds: 120, checkpoint_stale_after_seconds: 60,
    recovery_initial_backoff_seconds: 1, recovery_max_backoff_seconds: 60,
    recovery_max_consecutive_failures: 5, recovery_circuit_open_seconds: 60, recovery_stability_window_seconds: 60
  },
  '/api/v1/monitor/settings/runtime-policy': {
    version: 1, alert_evaluation_interval_seconds: 30, webhook_dispatch_interval_seconds: 10,
    webhook_http_timeout_seconds: 10, webhook_lease_duration_seconds: 30, webhook_max_attempts: 3,
    webhook_retry_initial_backoff_seconds: 1, webhook_retry_max_backoff_seconds: 60,
    email_dispatch_interval_seconds: 10, email_smtp_timeout_seconds: 10, email_lease_duration_seconds: 30,
    email_max_attempts: 3, email_retry_initial_backoff_seconds: 1, email_retry_max_backoff_seconds: 60
  },
  '/api/v1/service/settings/runtime-policy': {
    version: 1, health_check_cron: '*/5 * * * *', metadata_refresh_cron: '0 * * * *'
  }
}

for (const scope of ['platform', 'tenant']) {
  for (const { owner, zh, en } of owners.filter(item => scope === 'platform' || item.tenant)) {
    test(`${scope} ${owner} configuration has a localized title, aligned padding and working return`, async ({ page }) => {
      const unexpected = []
      let entryReads = 0
      const context = scope === 'tenant' ? { type: scope, tenant_id: '3' } : { type: scope }
      const permissions = [`${owner}.configuration.read`, ...(['agent', 'copilot'].includes(owner) ? ['inference.profile.read'] : [])]
      await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
      await page.route('**/api/v1/**', route => {
        const request = route.request()
        const path = new URL(request.url()).pathname
        const reply = json => route.fulfill({ json })
        if (path === '/api/v1/system/refresh' && request.method() === 'POST') return reply({ access_token: 'configuration-reader', expires_in: 300 })
        if (request.method() === 'GET') {
          if (path === '/api/v1/system/users/me') return reply({ id: 32, username: 'configuration-reader' })
          if (path === '/api/v1/system/auth/context') return reply({ context, authorization: { role_assignments: [{ scope: context, permissions }] } })
          if (path === '/api/v1/system/configuration-management/entries') {
            entryReads++
            return reply([{ id: `${owner}.configuration`, owner_module: owner, frontend_route: `/configuration/${owner}`, scope_types: ['platform_default_with_tenant_override'], available: true }])
          }
          if (path === '/api/v1/inference/model-profiles' || path === '/api/v1/manager/settings/base-map/providers') return reply({ data: [] })
          if (path.startsWith(`/api/v1/${owner}/settings/inference-bindings/`)) return reply({ scope_type: scope, model_profile_id: null, version: 0 })
          if (policies[path]) return reply(policies[path])
        }
        unexpected.push(`${request.method()} ${path}`)
        return route.fulfill({ status: 403, json: { error: 'unexpected_request' } })
      })
      await page.goto(`/configuration/${owner}`)
      const configuration = page.getByTestId('configuration-management')
      const title = configuration.getByRole('heading', { level: 1 })
      await expect(title).toHaveText(zh)
      await expect(configuration.locator('.page-header p')).toHaveText(scope === 'tenant' ? '租户配置' : '平台配置')
      for (const width of [1920, 900]) {
        await page.setViewportSize({ width, height: 1000 })
        const content = page.locator('.main-content')
        const padding = (await content.boundingBox()).width <= 700 ? 16 : 24
        await expect(configuration).toHaveCSS('padding-left', `${padding}px`)
        await expect.poll(async () => (await configuration.locator('.module-configuration').boundingBox()).x - (await content.boundingBox()).x).toBe(padding)
        await expect(title).toHaveCSS('font-size', '24px')
        await expect(title).toBeInViewport()
        await expect(configuration.getByRole('button', { name: '返回配置入口', exact: true })).toBeInViewport()
      }
      await page.getByRole('button', { name: 'CN', exact: true }).click()
      await page.getByRole('menuitem', { name: 'English', exact: true }).click()
      await expect(title).toHaveText(en)
      await expect(configuration.locator('.page-header p')).toHaveText(scope === 'tenant' ? 'Tenant configuration' : 'Platform configuration')
      expect(entryReads).toBe(0)
      await configuration.getByRole('button', { name: 'Back to configuration entries', exact: true }).click()
      await expect(page).toHaveURL(/\/configuration$/)
      await expect(configuration.getByRole('heading', { level: 1 })).toHaveText('Configuration')
      await expect(configuration.locator('.entries-table .el-table__row')).toHaveCount(1)
      expect(entryReads).toBe(1)
      await expect(page.locator('.el-message--error')).toHaveCount(0)
      expect(unexpected).toEqual([])
    })
  }
}

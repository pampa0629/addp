import { expect, test } from '@playwright/test'

for (const scope of ['platform', 'tenant']) {
  for (const language of ['zh-cn', 'en']) {
    test(`${scope} configuration header and return navigation in ${language}`, async ({ page }) => {
      const unexpected = []
      const context = scope === 'tenant' ? { type: scope, tenant_id: '3' } : { type: scope }
      const permissions = ['inference.provider.read', 'inference.deployment.read', 'inference.profile.read']
      await page.addInitScript(lang => localStorage.setItem('addp-lang', lang), language)
      await page.route('**/api/v1/**', route => {
        const request = route.request()
        const path = new URL(request.url()).pathname
        const reply = json => route.fulfill({ json })
        if (path === '/api/v1/system/refresh' && request.method() === 'POST') return reply({ access_token: 'configuration-reader', expires_in: 300 })
        if (request.method() === 'GET') {
          if (path === '/api/v1/system/users/me') return reply({ id: '32', display_name: 'Configuration reader' })
          if (path === '/api/v1/system/auth/context') return reply({ context, authorization: { role_assignments: [{ scope: context, permissions }] } })
          if (path === '/api/v1/inference/provider-templates') return reply([])
          if (['/api/v1/inference/provider-connections', '/api/v1/inference/model-deployments', '/api/v1/inference/model-profiles'].includes(path)) return reply({ data: [] })
        }
        unexpected.push(`${request.method()} ${path}`)
        return route.fulfill({ status: 403, json: { error: 'unexpected_request' } })
      })
      await page.route(url => url.pathname === '/configuration', route => route.fulfill({
        contentType: 'text/html', body: '<h1>Configuration entries fixture</h1>'
      }))
      await page.goto('/module-ui/inference/settings/models')
      const title = page.getByRole('heading', { level: 1 })
      const back = page.getByRole('button', { name: language === 'en' ? 'Back to configuration entries' : '返回配置入口', exact: true })
      await expect(title).toHaveText(language === 'en' ? 'AI Model Services' : 'AI 模型服务')
      await expect(page.locator('.page-header p')).toHaveText(language === 'en'
        ? (scope === 'tenant' ? 'Tenant configuration' : 'Platform configuration')
        : (scope === 'tenant' ? '租户配置' : '平台配置'))
      for (const width of [1920, 690]) {
        await page.setViewportSize({ width, height: 1000 })
        await expect(page.locator('.settings-page')).toHaveCSS('padding', width <= 700 ? '16px' : '24px')
        await expect(title).toHaveCSS('font-size', '24px')
        await expect(back).toBeInViewport()
        await expect.poll(async () => (await title.boundingBox()).x - (await back.boundingBox()).x - (await back.boundingBox()).width).toBe(6)
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
      }
      await expect(page.locator('.el-loading-mask')).toHaveCount(0)
      await expect(page.locator('.el-message--error')).toHaveCount(0)
      await back.click()
      await expect(page).toHaveURL(/\/configuration$/)
      await expect(page.getByRole('heading', { name: 'Configuration entries fixture' })).toBeVisible()
      expect(unexpected).toEqual([])
    })
  }
}

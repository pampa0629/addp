import { expect, test } from '@playwright/test'
import { browserTestOrigin } from '../../../common-frontend/basic/src/utils/browserTestIsolation.mjs'
import { checkLabeledCheckbox } from './online/transfer-browser-support.js'
import { prepareEngineRescan, prepareRedisRescan } from './online/meta-engine-scan.js'

async function openFixture(page, locale, checked, scope) {
  const apiCalls = []
  await page.route(url => url.pathname.startsWith('/api/'), async route => {
    apiCalls.push(route.request().url())
    await route.abort()
  })
  await page.goto(`${browserTestOrigin('meta')}/module-ui/meta/e2e/manual-scan.html?scope=${scope}&lang=${locale}&checked=${checked}`)
  return apiCalls
}

for (const locale of ['en', 'zh-cn']) {
  for (const checked of [false, true]) {
    for (const engine of ['Elasticsearch', 'Redis']) {
      const redis = engine === 'Redis'
      test(`${engine} rescan submits only the selected engine (${locale}, engine scanned: ${checked})`, async ({ page }) => {
        const apiCalls = await openFixture(page, locale, checked, redis ? 'redis' : 'engine')
        await expect(page.locator('.right-panel .el-table__body-wrapper tr')).toHaveCount(redis ? 1 : 2)
        await expect(page.getByTestId('scan-catalog-entry')).toHaveCount(0)
        const label = checked ? /^(重新扫描引擎|Rescan Engine)$/i : /^(扫描引擎|Scan Engine)$/i
        await expect(page.locator('.right-panel').getByRole('button', { name: label })).toBeVisible()
        const confirm = redis ? await prepareRedisRescan(page) : await prepareEngineRescan(page, 'Hosted Elasticsearch')
        const submissions = page.getByTestId('manual-scan-submissions')
        await expect(submissions).toHaveText('[]')
        await confirm.click()
        await expect(page.locator('.scan-status')).toContainText(/所选范围扫描已完成|The selected scope has been scanned/i)
        expect(JSON.parse(await submissions.textContent())).toEqual([{
          engine_id: 33, scan_depth: 'basic', force: true, trigger_type: 'manual', source: 'meta'
        }])
        expect(apiCalls).toEqual([])
      })
    }

    test(`real Meta dialog checks the visible label and submits once (${locale}, initially ${checked})`, async ({ page }) => {
      const apiCalls = await openFixture(page, locale, checked, 'catalog')
      const dialog = page.getByRole('dialog', { name: /^(确认扫描范围与深度|Confirm scan scope and depth)$/i })
      await expect(dialog).toBeVisible()
      const checkbox = dialog.getByRole('checkbox')
      // This is Element Plus's real styled control, not an artificial hidden-input stub.
      await expect(checkbox).not.toBeVisible()
      expect(await checkbox.isChecked()).toBe(checked)
      await expect(checkbox.locator('xpath=ancestor::label[1]')).toBeVisible()
      await checkLabeledCheckbox(checkbox)
      await expect(checkbox).toBeChecked()
      await expect(page.getByTestId('manual-scan-submissions')).toHaveText('[]')
      await dialog.getByRole('button', { name: /^(确认并开始扫描|Confirm and start scan)$/i }).click()
      await expect.poll(async () => JSON.parse(await page.getByTestId('manual-scan-submissions').textContent())).toEqual([{
        engine_id: 33, scan_depth: 'basic', force: true, trigger_type: 'manual', source: 'meta',
        targets: ['addp://engine/33/path/samples?type=directory']
      }])
      expect(apiCalls).toEqual([])
    })
  }
}

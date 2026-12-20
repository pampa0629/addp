import { expect } from '@playwright/test'
import { checkLabeledCheckbox } from './transfer-browser-support.js'

export async function prepareEngineRescan(meta, engineName) {
  // A leaf can already be scanned while the engine itself has no scanned_at.
  const panel = meta.locator('.right-panel')
  await expect(panel.locator('.panel-header h3')).toContainText(engineName)
  await panel.getByRole('button', { name: /^(扫描引擎|重新扫描引擎|Scan Engine|Rescan Engine)$/i }).click()
  const dialog = meta.getByRole('dialog', { name: /^(确认扫描范围与深度|Confirm scan scope and depth)$/i })
  await expect(dialog.getByText(engineName, { exact: true })).toBeVisible()
  await expect(dialog).toContainText(/整个引擎（包含全部下级资源）|Entire engine \(including all descendants\)/i)
  await expect(dialog.getByRole('radio', { name: /^(基础扫描|Basic Scan)/i })).toBeChecked()
  await checkLabeledCheckbox(dialog.getByRole('checkbox'))
  return dialog.getByRole('button', { name: /^(确认并开始扫描|Confirm and start scan)$/i })
}

export async function prepareRedisRescan(meta) {
  const rows = meta.locator('.right-panel .el-table__body-wrapper tr')
  await expect(rows).toHaveCount(1)
  await expect(rows.locator('.catalogEntry-name')).toHaveText('keyspace')
  return prepareEngineRescan(meta, 'Hosted Redis')
}

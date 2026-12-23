import { expect, test } from '@playwright/test'
import { developAuthContext } from './developAuthContext.js'
import { assertDarkFirstHeading, observeFirstHeading } from '../../../common-frontend/basic/tests/fixtures/firstHeading.mjs'

const NOTEBOOK_ID = 14
const NOTEBOOK_ENGINE = {
  id: 10,
  name: 'Jupyter Engine',
  engine_type: 'jupyter',
  lifecycle_state: 'active',
  connection_status: 'online'
}
const ALTERNATE_NOTEBOOK_ENGINE = {
  id: 11,
  name: 'Alternate Jupyter',
  engine_type: 'jupyter',
  lifecycle_state: 'active',
  connection_status: 'online'
}

test('new notebook opens once and closes the active session on page exit', async ({ page }) => {
  const events = []
  await installMockBackend(page, { events })
  await page.goto('/notebook')
  await page.getByRole('button', { name: '新建', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新建 Notebook' })
  await dialog.getByRole('textbox').first().fill('scripts2')
  await dialog.getByRole('button', { name: '新建并编辑' }).click()
  await expect(page).toHaveURL(/notebook[?]action=edit&id=14$/)
  await expect(page.locator('.notebook-frame')).toBeVisible()
  await expect(dialog).toBeHidden()
  expect(events).toEqual(['open'])
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pagehide')))
  await expect.poll(() => events).toEqual(['open', 'close'])
  await expect(page.locator('.notebook-frame')).toHaveCount(0)
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })))
  await expect(page.locator('.notebook-frame')).toBeVisible()
  await expect.poll(() => events).toEqual(['open', 'close', 'open'])
  await page.getByRole('button', { name: '重新打开', exact: true }).click()
  await expect.poll(() => events).toEqual(['open', 'close', 'open', 'close', 'open'])
})

test('leaving a task during a slow open closes the late response', async ({ page }) => {
  const events = []
  let release
  const pending = new Promise(resolve => { release = resolve })
  await installMockBackend(page, { events, pending })
  await page.goto('/notebook')
  await page.locator('.notebook-item').first().click()
  await expect.poll(() => events).toEqual(['open'])
  await page.getByRole('button', { name: '新建', exact: true }).click()
  await expect(page).toHaveURL(/notebook[?]action=create$/)
  release()
  await expect(page.getByRole('dialog', { name: '新建 Notebook' })).toBeVisible()
  expect(events).toEqual(['open', 'close'])
  await expect(page.locator('.notebook-frame')).toHaveCount(0)
})

test('the Notebook list heading uses the dark theme on first render', async ({ page }) => {
  await installMockBackend(page)
  await page.addInitScript(() => localStorage.setItem('theme-mode', 'dark'))
  await observeFirstHeading(page, 'Notebook 列表')
  await page.goto('/notebook')
  const heading = page.getByRole('heading', { name: 'Notebook 列表', exact: true })
  await expect(heading).toBeInViewport({ ratio: 1 })
  await assertDarkFirstHeading(heading)
})

test('uses an engine-selected kernel for upload and the saved engine for execution', async ({ page }) => {
  const consoleErrors = []
  page.on('console', message => {
    if (message.type() === 'error') consoleErrors.push(message.text())
  })
  await installMockBackend(page)

  await page.goto(`/notebook?id=${NOTEBOOK_ID}`)
  await expect(page.getByText('scripts2', { exact: true }).first()).toBeVisible()
  await expectRuntimeSummary(page, 'Jupyter Engine', 'python3')

  await page.locator('.detail-toolbar .el-button--primary').click()
  const executeDialog = page.getByRole('dialog', { name: '执行 Notebook', exact: true })
  await expect(executeDialog).toBeVisible()
  await expect(executeDialog.getByRole('textbox', { name: 'Notebook 引擎', exact: true })).toHaveValue('Jupyter Engine')
  await expect(executeDialog.getByRole('textbox', { name: 'Notebook 引擎', exact: true })).toBeDisabled()
  await expect(executeDialog.getByRole('combobox')).toHaveCount(0)
  await expect(executeDialog.getByPlaceholder(/请输入 JSON 格式的参数/)).toBeVisible()
  await executeDialog.getByRole('button', { name: '取消', exact: true }).click()

  await page.getByRole('button', { name: '上传', exact: true }).click()
  const uploadDialog = page.getByRole('dialog', { name: '上传 Notebook', exact: true })
  await expect(uploadDialog).toBeVisible()
  await expect(uploadDialog.getByRole('combobox')).toHaveCount(2)
  await expect(uploadDialog).toContainText('Jupyter Engine')
  await expect(uploadDialog).toContainText('Python 3')
  await expect.poll(() => consoleErrors).toEqual([])
})

test('rebinds the original Notebook task for future executions', async ({ page }) => {
  const bindingRequests = []
  await installMockBackend(page, { bindingRequests })
  await page.goto(`/notebook?id=${NOTEBOOK_ID}`)

  await page.getByRole('button', { name: '更换引擎', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '更换 Notebook 引擎', exact: true })
  await expect(dialog).toBeVisible()
  await expect(dialog.getByRole('textbox', { name: '当前绑定', exact: true })).toHaveValue('Jupyter Engine / python3')
  await expect(dialog).toContainText('新绑定仅用于后续执行，历史执行记录保持不变。')

  await dialog.locator('.el-select').nth(0).click()
  await page.getByRole('option', { name: 'Alternate Jupyter · 在线', exact: true }).click()
  await dialog.locator('.el-select').nth(1).click()
  await page.getByRole('option', { name: 'Python 3.12', exact: true }).click()
  await dialog.getByRole('button', { name: '确认更换', exact: true }).click()

  await expect(dialog).toBeHidden()
  await expectRuntimeSummary(page, 'Alternate Jupyter', 'python312')
  expect(bindingRequests).toEqual([{ engine_id: 11, kernel: 'python312' }])
  expect(new URL(page.url()).searchParams.get('id')).toBe(String(NOTEBOOK_ID))
})

test('keeps execution disabled but allows rebinding when the saved engine is unavailable', async ({ page }) => {
  await installMockBackend(page, { boundEngineID: 8 })
  await page.goto(`/notebook?id=${NOTEBOOK_ID}`)

  await expectRuntimeSummary(page, '已失效的引擎 #8', 'python3')
  await expect(page.getByRole('button', { name: '执行', exact: true })).toBeDisabled()
  const changeEngine = page.getByRole('button', { name: '更换引擎', exact: true })
  await expect(changeEngine).toBeEnabled()
  await changeEngine.click()
  await expect(page.getByRole('dialog', { name: '更换 Notebook 引擎', exact: true })).toBeVisible()
})

test.describe('responsive notebook dialogs', () => {
  test.use({ viewport: { width: 620, height: 560 }, colorScheme: 'dark' })

  test('keeps notebook dialogs visible and visually stable in a narrow window', async ({ page }) => {
    await installMockBackend(page)
    await page.goto(`/notebook?id=${NOTEBOOK_ID}`)
    await expect(page.getByText('scripts2', { exact: true }).first()).toBeVisible()

    await page.locator('.detail-toolbar .el-button--primary').click()
    const executeDialog = page.getByRole('dialog', { name: '执行 Notebook', exact: true })
    const executeSurface = visibleDialogSurface(page)
    await expectDialogWithinViewport(page, executeSurface)
    await expect(executeSurface.locator('.el-dialog__body')).toHaveCSS('overflow', 'auto')
    await expect(executeSurface).toHaveScreenshot('notebook-execute-narrow.png', { animations: 'disabled' })
    await executeDialog.getByRole('button', { name: '取消', exact: true }).click()
    await expect(executeDialog).not.toBeVisible()

    await page.getByRole('button', { name: '更换引擎', exact: true }).click()
    const bindingDialog = page.getByRole('dialog', { name: '更换 Notebook 引擎', exact: true })
    const bindingSurface = visibleDialogSurface(page)
    await expectDialogWithinViewport(page, bindingSurface)
    await expect(bindingSurface.locator('.el-dialog__body')).toHaveCSS('overflow', 'auto')
    await expect(bindingSurface).toHaveScreenshot('notebook-binding-narrow.png', { animations: 'disabled' })
    await bindingDialog.getByRole('button', { name: '取消', exact: true }).click()
    await expect(bindingDialog).not.toBeVisible()

    await page.getByRole('button', { name: '上传', exact: true }).click()
    const uploadDialog = page.getByRole('dialog', { name: '上传 Notebook', exact: true })
    const uploadSurface = visibleDialogSurface(page)
    await expectDialogWithinViewport(page, uploadSurface)
    await expect(uploadSurface.locator('.el-dialog__body')).toHaveCSS('overflow', 'auto')
    await expect(uploadSurface).toHaveScreenshot('notebook-upload-narrow.png', { animations: 'disabled' })
  })
})

test.describe('窄屏布局', () => {
  test.use({ viewport: { width: 390, height: 844 } })

  test('stacks the list and detail without horizontal page overflow', async ({ page }) => {
    await installMockBackend(page)
    await page.goto(`/notebook?id=${NOTEBOOK_ID}`)
    await expect(page.getByText('scripts2', { exact: true }).first()).toBeVisible()

    const sidebarBox = await page.locator('.notebook-sidebar').boundingBox()
    const detailBox = await page.locator('.notebook-detail-container').boundingBox()
    expect(sidebarBox).not.toBeNull()
    expect(detailBox).not.toBeNull()
    expect(detailBox.y).toBeGreaterThanOrEqual(sidebarBox.y + sidebarBox.height - 1)

    const widths = await page.evaluate(() => ({
      clientWidth: document.documentElement.clientWidth,
      scrollWidth: document.documentElement.scrollWidth,
      bodyScrollWidth: document.body.scrollWidth
    }))
    expect(widths.scrollWidth).toBeLessThanOrEqual(widths.clientWidth)
    expect(widths.bodyScrollWidth).toBeLessThanOrEqual(widths.clientWidth)
  })
})

async function installMockBackend(page, { boundEngineID = NOTEBOOK_ENGINE.id, bindingRequests = [], events = [], pending } = {}) {
  let notebook = {
    id: NOTEBOOK_ID,
    tenant_id: 1,
    name: 'scripts2',
    display_name: 'scripts2',
    description: '',
    dev_type: 'script',
    updated_at: '2026-07-30T00:26:00+08:00',
    content: {
      notebook_locator: 'addp-infra://object/develop/tenant_1/notebooks/scripts2.ipynb?type=object',
      kernel: 'python3',
      parameters: {}
    },
    execution_config: {
      engine_id: boundEngineID
    }
  }

  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/api/v1/**', async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname

    if (path === '/api/v1/system/refresh') {
      return fulfillJSON(route, { access_token: 'develop-e2e-token', expires_in: 3600 })
    }
    if (path === '/api/v1/system/users/me') {
      return fulfillJSON(route, { id: 1, username: 'develop-e2e' })
    }
    if (path === '/api/v1/system/auth/context') return fulfillJSON(route, developAuthContext)
    if (path === '/api/v1/develop/notebook-engines') {
      return fulfillJSON(route, [NOTEBOOK_ENGINE, ALTERNATE_NOTEBOOK_ENGINE])
    }
    if (path === `/api/v1/develop/notebook-engines/${NOTEBOOK_ENGINE.id}/kernels`) {
      return fulfillJSON(route, {
        kernels: [{ name: 'python3', display_name: 'Python 3', language: 'python' }]
      })
    }
    if (path === `/api/v1/develop/notebook-engines/${ALTERNATE_NOTEBOOK_ENGINE.id}/kernels`) {
      return fulfillJSON(route, {
        kernels: [{ name: 'python312', display_name: 'Python 3.12', language: 'python' }]
      })
    }
    if (path === `/api/v1/develop/notebooks/${NOTEBOOK_ID}/sessions` && request.method() === 'POST') {
      events.push('open')
      await pending
      return fulfillJSON(route, { task_id: NOTEBOOK_ID, id: 'editor', url: 'about:blank' }, 201)
    }
    if (path === `/api/v1/develop/notebooks/${NOTEBOOK_ID}/sessions/editor` && request.method() === 'DELETE') {
      expect(request.headers().authorization).toBe('Bearer develop-e2e-token')
      events.push('close')
      return route.fulfill({ status: 204 })
    }
    if (path === '/api/v1/develop/notebooks') {
      if (request.method() === 'POST') return fulfillJSON(route, { dev_task: notebook }, 201)
      return fulfillJSON(route, { items: [notebook], total: 1, page: 1, page_size: 20 })
    }
    if (path === `/api/v1/develop/task-definitions/${NOTEBOOK_ID}`) {
      return fulfillJSON(route, notebook)
    }
    if (request.method() === 'PUT' && path === `/api/v1/develop/notebooks/${NOTEBOOK_ID}/runtime-binding`) {
      const binding = request.postDataJSON()
      bindingRequests.push(binding)
      notebook = {
        ...notebook,
        updated_at: '2026-07-30T10:30:00+08:00',
        content: { ...notebook.content, kernel: binding.kernel },
        execution_config: { ...notebook.execution_config, engine_id: binding.engine_id }
      }
      return fulfillJSON(route, notebook)
    }

    return fulfillJSON(route, {})
  })
}

async function fulfillJSON(route, body, status = 200) {
  await route.fulfill({
    status,
    contentType: 'application/json',
    body: JSON.stringify(body)
  })
}

function visibleDialogSurface(page) {
  return page.locator('.el-dialog.addp-dialog:visible')
}

async function expectRuntimeSummary(page, engineName, kernelName) {
  await page.getByLabel('查看 Notebook 引擎和 Kernel', { exact: true }).hover()
  const tooltip = page.getByRole('tooltip')
  await expect(tooltip).toContainText(`Notebook 引擎: ${engineName}`)
  await expect(tooltip).toContainText(`Kernel: ${kernelName}`)
}

async function expectDialogWithinViewport(page, dialog) {
  await expect(dialog).toHaveCount(1)
  await expect(dialog).toBeVisible()
  await expect.poll(() => dialog.evaluate(element => {
    const animations = []
    let current = element
    while (current && current !== document.body) {
      animations.push(...current.getAnimations({ subtree: false }))
      current = current.parentElement
    }
    return animations.every(animation => animation.playState === 'finished')
  })).toBe(true)
  const box = await dialog.boundingBox()
  expect(box).not.toBeNull()
  const viewport = page.viewportSize()
  expect(viewport).not.toBeNull()
  expect(box.x).toBeGreaterThanOrEqual(12)
  expect(box.y).toBeGreaterThanOrEqual(0)
  expect(box.x + box.width).toBeLessThanOrEqual(viewport.width - 12)
  expect(box.y + box.height).toBeLessThanOrEqual(viewport.height)
  expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)).toBe(false)
}

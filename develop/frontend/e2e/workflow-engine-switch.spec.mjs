import { expect, test } from '@playwright/test'
import { developAuthContext } from './developAuthContext.js'

const SAVED_TASK_ID = 42
const ENGINE_A = {
  id: 1,
  name: 'Engine A',
  engine_type: 'engine_a',
  lifecycle_state: 'active',
  connection_status: 'online'
}
const ENGINE_B = {
  id: 2,
  name: 'Engine B',
  engine_type: 'engine_b',
  lifecycle_state: 'active',
  connection_status: 'online'
}
const RESOURCE_ENGINE = {
  id: 7,
  name: 'Fixture PostgreSQL',
  engine_type: 'postgresql',
  engine_family: 'tabular',
  lifecycle_state: 'active',
  connection_status: 'online'
}
const RESOURCE_LOCATOR = `addp://engine/${RESOURCE_ENGINE.id}/path/public/roads?type=table&item_id=701`
const RASTER_ENGINES = [7, 8].map(id => ({
  id, name: `Raster storage ${id}`, engine_type: 'minio', engine_family: 'object',
  lifecycle_state: 'active', connection_status: 'online',
  capabilities: { storage: { store: { stream_read: true } } }
}))
const rasterResource = (engineId, name, itemId, type = 'object') => ({
  id: `addp://engine/${engineId}/path/rasters/${name}?type=${type}&item_id=${itemId}`,
  locator: `addp://engine/${engineId}/path/rasters/${name}?type=${type}&item_id=${itemId}`,
  label: name, type, hasChildren: false, children: [],
  ...(name.endsWith('.tif') ? { metadata: { format: 'tiff', data_type: 'raster' } } : {})
})
const RASTER_RESOURCES = [rasterResource(7, 'first.tif', 701), rasterResource(7, 'second.tif', 702), rasterResource(8, 'third.tif', 801)]
const UNSUPPORTED_RASTER_RESOURCE = {
  ...rasterResource(7, 'unsupported.tiff', 703), metadata: { format: 'jpeg', data_type: 'raster' }
}

const orderedWorkflowEngines = [
  'geopython', 'model3d', 'pointcloud', 'supermap', 'spark', 'document', 'ai'
].map((type, index) => ({ ...ENGINE_A, id: index + 11, name: type, engine_type: `${type}_workflow` }))

test('restores omitted named default output ports when editing and saving a multi-output workflow', async ({ page }) => {
  const backend = await installMockBackend(page, {
    includeInputConnections: true, includeConnectedEdge: true, includeNamedOutputPorts: true, portType: 'geodataframe'
  })
  await openSavedWorkflow(page)
  for (let save = 1; save <= 2; save++) {
    const box = await requiredBoundingBox(page.locator('#workflow-dag-container canvas'))
    await page.mouse.click(box.x + 650, box.y + 180)
    const panel = page.locator('.right-panel')
    await expect(panel.locator('.input-connection-field').filter({ hasText: 'left_value' })).toContainText('Operator A (operator_a_1) / result')
    await expect(panel.locator('.input-connection-field').filter({ hasText: 'right_value' })).toContainText('Operator A (operator_a_1) / diagnostics')
    await panel.locator('[data-param-name="note"]').getByRole('textbox').fill(`edited-${save}`)
    await primarySaveButton(page).click()
    await expect.poll(() => backend.updates.length).toBe(save)
    const target = backend.updates.at(-1).payload.content.workflow_definition.tasks.find(task => task.id === 'operator_input_1')
    expect(target.params).toEqual({
      left_value: { $ref: 'operator_a_1', port: 'result' },
      right_value: { $ref: 'operator_a_1', port: 'diagnostics' }, note: `edited-${save}`
    })
    expect(target.depends_on).toEqual(['operator_a_1'])
    if (save === 1) {
      await page.reload()
      await expect(primarySaveButton(page)).toBeEnabled()
    }
  }
})

test('keyboard selection and the open panel button keep named inputs in sync with the canvas', async ({ page }) => {
  const backend = await installMockBackend(page, {
    includeInputConnections: true, includeConnectedEdge: true, includeNamedOutputPorts: true, portType: 'geodataframe'
  })
  await openSavedWorkflow(page)
  const canvas = page.getByRole('region', { name: '工作流 DAG 画布' })
  await canvas.press('ArrowRight')
  await canvas.press('ArrowRight')
  const open = page.getByRole('button', { name: '打开节点参数', exact: true })
  await open.click()
  const input = name => page.locator('.right-panel .input-connection-field').filter({ hasText: name })
  const left = input('left_value')
  const right = input('right_value')
  const result = 'Operator A (operator_a_1) / result'
  const diagnostics = 'Operator A (operator_a_1) / diagnostics'
  await expect(left).toContainText(result)
  await expect(right).toContainText(diagnostics)
  for (const [field, label] of [[left, diagnostics], [right, result]]) {
    await field.locator('.el-select__wrapper').click()
    await page.getByRole('option', { name: label, exact: true }).click()
    await expect(page.locator('.el-select-dropdown:visible')).toHaveCount(0)
    await expect(field).toContainText(label)
  }
  await page.getByRole('button', { name: '收起节点参数', exact: true }).click()
  await open.click()
  await expect(left).toContainText(diagnostics)
  await expect(right).toContainText(result)
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const target = backend.updates[0].payload.content.workflow_definition.tasks.find(task => task.id === 'operator_input_1')
  expect(target.params).toEqual({
    left_value: { $ref: 'operator_a_1', port: 'diagnostics' },
    right_value: { $ref: 'operator_a_1', port: 'result' }, note: 'initial'
  })
  expect(target.depends_on).toEqual(['operator_a_1'])
})

for (const portType of ['number', 'string']) {
  test(`preserves pure execution dependencies without inventing ${portType} data references`, async ({ page }) => {
    const backend = await installMockBackend(page, { includeExecutionDependency: true, portType })
    await openSavedWorkflow(page)
    for (let save = 1; save <= 2; save++) {
      await primarySaveButton(page).click()
      await expect.poll(() => backend.updates.length).toBe(save)
      expect(backend.updates.at(-1).payload.content.workflow_definition.tasks).toEqual([
        { id: 'operator_a_1', operator: 'operator_a', params: {}, depends_on: [] },
        { id: 'operator_a_2', operator: 'operator_a', params: { source: 'independent-source' }, depends_on: ['operator_a_1'] }
      ])
      if (save === 1) {
        await page.reload()
        await expect(primarySaveButton(page)).toBeEnabled()
      }
    }
  })
}

for (const language of ['zh-cn', 'en']) {
  test(`write mode labels are localized while saved values remain canonical (${language})`, async ({ page }) => {
    const backend = await installMockBackend(page, { includeVectorTiles: true, language })
    await page.goto(`/workflow?action=edit&id=${SAVED_TASK_ID}`)
    const save = page.locator('.primary-actions').getByRole('button', { name: language === 'en' ? 'Save' : '保存', exact: true })
    await expect(save).toBeEnabled()
    const open = async () => {
      const canvas = page.getByRole('region', { name: /工作流 DAG 画布|Workflow DAG canvas/ })
      await canvas.press('ArrowRight')
      await canvas.press('Enter')
    }
    await open()
    const field = page.locator('[data-param-name="write_mode"]')
    await expect(field).toContainText(language === 'en' ? 'Write mode' : '写入方式')
    await expect(field).toContainText(language === 'en' ? 'Create' : '新建')
    await field.locator('.el-select__wrapper').click()
    await page.getByRole('option', { name: language === 'en' ? 'Replace' : '替换', exact: true }).click()
    await save.click()
    await expect.poll(() => backend.updates.length).toBe(1)
    expect(backend.updates[0].payload.content.workflow_definition.tasks[0].params.write_mode).toBe('replace')
    await page.reload()
    await expect(save).toBeEnabled()
    await open()
    await expect(field).toContainText(language === 'en' ? 'Replace' : '替换')
    await field.locator('.el-select__wrapper').click()
    await page.getByRole('option', { name: language === 'en' ? 'Create' : '新建', exact: true }).click()
    await save.click()
    await expect.poll(() => backend.updates.length).toBe(2)
    expect(backend.updates.map(update => update.payload.version)).toEqual([7, 8])
    expect(backend.updates[1].payload.content.workflow_definition.tasks[0].params.write_mode).toBe('create')
  })
}

test('edits multi-distance arrays and preserves the single-layer downstream reference after reload', async ({ page }) => {
  const backend = await installMockBackend(page, {
    includeMultiDistance: true, includeInputConnections: true, includeConnectedEdge: true, portType: 'geodataframe'
  })
  await openSavedWorkflow(page)
  const openMulti = async () => {
    await page.getByRole('region', { name: '工作流 DAG 画布', exact: true }).focus()
    await page.keyboard.press('ArrowRight')
    await page.keyboard.press('Enter')
    await expect(page.locator('.right-panel')).toBeVisible()
  }
  await openMulti()
  const distances = page.locator('[data-param-name="distances"]').getByRole('textbox')
  const resolution = page.locator('[data-param-name="resolution"]').getByRole('spinbutton')
  await expect(distances).toHaveValue('[100,300]')
  await expect(resolution).toHaveValue('16')
  await distances.fill('[200,100,200]')
  await resolution.fill('8')
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const tasks = backend.updates[0].payload.content.workflow_definition.tasks
  expect(tasks[0].operator).toBe('batch_buffer')
  expect(tasks[0].params.distances).toEqual([200, 100, 200])
  expect(tasks[0].params.resolution).toBe(8)
  expect(tasks[1].params.input_df).toEqual({ $ref: 'operator_a_1' })
  expect(tasks[1].depends_on).toEqual(['operator_a_1'])
  await page.reload()
  await expect(primarySaveButton(page)).toBeEnabled()
  await openMulti()
  await expect(distances).toHaveValue('[200,100,200]')
  await expect(resolution).toHaveValue('8')
  await page.getByRole('region', { name: '工作流 DAG 画布', exact: true }).focus()
  await page.keyboard.press('ArrowRight')
  await page.keyboard.press('Enter')
  await expect(page.locator('.right-panel .input-connection-field')).toContainText('多距缓冲 (operator_a_1)')
})

test('edits vector tile attributes and keeps the public file workflow after reload', async ({ page }) => {
  const backend = await installMockBackend(page, { includeVectorTiles: true })
  await openSavedWorkflow(page)
  const open = async () => {
    await page.getByRole('region', { name: '工作流 DAG 画布', exact: true }).focus()
    await page.keyboard.press('ArrowRight')
    await page.keyboard.press('Enter')
    await expect(page.locator('.right-panel')).toBeVisible()
  }
  await open()
  const attributes = page.locator('[data-param-name="attributes"]').getByRole('textbox')
  await expect(attributes).toHaveValue('[]')
  await attributes.fill(JSON.stringify(['名称', '类型']))
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const task = backend.updates[0].payload.content.workflow_definition.tasks[0]
  expect(task.operator).toBe('vector_to_pmtiles')
  expect(task.params).toMatchObject({
    attributes: ['名称', '类型'], max_zoom: 2, target_name: 'parks.pmtiles',
    locator: 'addp://engine/7/path/source/parks.geojson?type=object&item_id=701',
    target_parent_locator: 'addp://engine/7/path/results?type=bucket'
  })
  for (const key of ['access_plan', 'tile', 'options', 'connection_info']) expect(task.params).not.toHaveProperty(key)
  await page.reload()
  await expect(primarySaveButton(page)).toBeEnabled()
  await open()
  await expect(attributes).toHaveValue(JSON.stringify(['名称', '类型']))
})

test('edits saved structured conversion parameters without losing their JSON types', async ({ page }) => {
  const backend = await installMockBackend(page, { includeStructuredParameters: true })
  await openSavedWorkflow(page)
  const openParameters = async () => {
    await page.getByRole('region', { name: '工作流 DAG 画布', exact: true }).focus()
    await page.keyboard.press('ArrowRight')
    await page.keyboard.press('Enter')
    await expect(page.locator('.right-panel')).toBeVisible()
  }
  await openParameters()
  const textures = page.locator('[data-param-name="texture_files"]').getByRole('textbox')
  const layers = page.locator('[data-param-name="include_layers"]').getByRole('textbox')
  await expect(textures).toHaveValue(JSON.stringify({ wall: 'textures/wall.png' }))
  await expect(layers).toHaveValue(JSON.stringify(['building', 'road']))
  const mapping = { '立面贴图': 'textures/立面.png' }
  await textures.fill(JSON.stringify(mapping))
  await layers.fill(JSON.stringify(['terrain']))
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  expect(backend.updates[0].payload.content.workflow_definition.tasks[0].params).toMatchObject({
    texture_files: mapping, include_layers: ['terrain']
  })
  await page.reload()
  await expect(primarySaveButton(page)).toBeEnabled()
  await openParameters()
  await expect(textures).toHaveValue(JSON.stringify(mapping))
  await expect(layers).toHaveValue(JSON.stringify(['terrain']))
})

for (const width of [1280, 620]) {
  test(`nested operator groups preserve ownership, counts, search, click and drag at ${width}px`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 800 })
    await page.emulateMedia({ colorScheme: width === 1280 ? 'dark' : 'light' })
    await installMockBackend(page, { includeNestedCategories: true })
    await openNewWorkflow(page)
    const category = path => page.locator(`[data-category-path='${JSON.stringify(path)}']`)
    const header = path => category(path).locator('.el-collapse-item__header').first()

    await expect(header(['通用处理']).locator('.category-count')).toHaveText('2')
    await expect(header(['矢量处理']).locator('.category-count')).toHaveText('24')
    await expect(header(['栅格处理']).locator('.category-count')).toHaveText('2')
    await expect(category(['通用处理', '数据读写']).getByRole('button', { name: '添加“Operator A”算子', exact: true })).toBeVisible()
    await expect(category(['栅格处理', '数据读写']).getByRole('button', { name: '添加“Raster Leaf”算子', exact: true })).not.toBeVisible()

    await header(['矢量处理']).click()
    for (const [group, count] of [['几何构造', 6], ['几何整理', 5], ['拓扑检查', 8], ['线网处理', 5]]) {
      await expect(header(['矢量处理', group]).locator('.category-count')).toHaveText(String(count))
    }
    expect(await category(['矢量处理']).locator('[data-category-path]').evaluateAll(elements => (
      elements.map(element => JSON.parse(element.dataset.categoryPath))
    ))).toEqual(['几何构造', '几何整理', '拓扑检查', '线网处理'].map(group => ['矢量处理', group]))
    await expect(category(['矢量处理', '几何处理'])).toHaveCount(0)

    const parentName = header(['通用处理']).locator('.category-name')
    const childName = header(['通用处理', '数据读写']).locator('.category-name')
    await expect(parentName).toHaveCSS('text-align', 'left')
    await expect(childName).toHaveCSS('text-align', 'left')
    const parentLabelBounds = await parentName.boundingBox()
    const childLabelBounds = await childName.boundingBox()
    expect(childLabelBounds.x - parentLabelBounds.x).toBeGreaterThanOrEqual(20)
    const parentWeight = await parentName.evaluate(element => Number(getComputedStyle(element).fontWeight))
    const childWeight = await childName.evaluate(element => Number(getComputedStyle(element).fontWeight))
    expect(parentWeight).toBeGreaterThan(childWeight)
    const countBounds = await header(['通用处理']).locator('.category-count').boundingBox()
    expect(countBounds.x - parentLabelBounds.x - parentLabelBounds.width).toBeLessThanOrEqual(12)
    const childContainer = category(['通用处理']).locator('.nested-categories').first()
    await expect(childContainer).toHaveCSS('border-left-style', 'solid')
    await expect(childContainer).toHaveCSS('border-left-width', '1px')
    const hierarchyScreenshot = testInfo.outputPath(`operator-hierarchy-${width}.png`)
    await page.locator('.operator-palette').screenshot({ path: hierarchyScreenshot, animations: 'disabled' })
    await testInfo.attach(`operator-hierarchy-${width}`, {
      path: hierarchyScreenshot,
      contentType: 'image/png'
    })

    const search = page.getByPlaceholder('搜索算子...')
    for (const [id, label] of [['batch_buffer', '多距缓冲'], ['envelope', '外包矩形']]) {
      await search.fill(label)
      await expect(header(['矢量处理']).locator('.category-count')).toHaveText('1')
      await expect(header(['矢量处理', '几何构造'])).toHaveAttribute('aria-expanded', 'true')
      const renamed = page.locator('.operator-item').filter({ hasText: label })
      await expect(renamed.getByRole('button', { name: `添加“${label}”算子`, exact: true })).toBeVisible()
      const dragged = await renamed.evaluate(element => {
        const dataTransfer = new DataTransfer()
        element.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }))
        return JSON.parse(dataTransfer.getData('application/json'))
      })
      expect(dragged.name).toBe(id)
      expect(dragged.output_ports).toEqual([{ name: 'default', type: 'geodataframe', is_default: true }])
    }

    await search.fill('多图质心')
    await expect(page.locator('.operator-item')).toHaveCount(0)
    await search.fill('batch_centroid')
    await expect(page.locator('.operator-item')).toHaveCount(0)

    await search.fill('raster_leaf')
    await expect(category(['通用处理'])).toHaveCount(0)
    await expect(header(['栅格处理'])).toHaveAttribute('aria-expanded', 'true')
    await expect(header(['栅格处理', '数据读写'])).toHaveAttribute('aria-expanded', 'true')
    const item = page.locator('.operator-item').filter({ hasText: 'Raster Leaf' })
    const bounds = await item.boundingBox()
    const panelBounds = await page.locator('.operator-palette').boundingBox()
    expect(bounds.x).toBeGreaterThanOrEqual(panelBounds.x)
    expect(bounds.x + bounds.width).toBeLessThanOrEqual(panelBounds.x + panelBounds.width)
    const payload = await item.evaluate(element => {
      const dataTransfer = new DataTransfer()
      element.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }))
      return JSON.parse(dataTransfer.getData('application/json'))
    })
    expect(payload.type).toBe('operator')
    expect(payload.name).toBe('raster_leaf')
    expect(payload.output_ports).toEqual([{ name: 'default', type: 'number', is_default: true }])
    await item.getByRole('button', { name: '添加“Raster Leaf”算子', exact: true }).click()
    await expect(primarySaveButton(page)).toBeEnabled()

    await search.fill('not_an_operator')
    await expect(page.locator('.operator-palette .el-empty')).toBeVisible()
    await search.clear()
    await expect(category(['通用处理'])).toHaveCount(1)
    await expect(category(['栅格处理'])).toHaveCount(1)
  })
}

test('new workflow prefers GeoPython and orders all runtime types before extensions', async ({ page }) => {
  const secondGeoPython = { ...orderedWorkflowEngines[0], id: 21, name: 'second GeoPython' }
  await installMockBackend(page, {
    workflowEngines: [ENGINE_A, ...orderedWorkflowEngines.toReversed(), secondGeoPython, ENGINE_B]
  })
  await page.goto('/workflow?action=create')
  await expect(selectedEngine(page)).toContainText('geopython')
  await page.locator('.engine-select .el-select__wrapper').click()
  await expect(page.getByRole('option')).toHaveText([
    orderedWorkflowEngines[0], secondGeoPython, ...orderedWorkflowEngines.slice(1), ENGINE_A, ENGINE_B
  ].map(engine => `${engine.name}${engine.engine_type}在线`))
})

test('saved workflow keeps its binding when GeoPython is available', async ({ page }) => {
  await installMockBackend(page, { workflowEngines: [...orderedWorkflowEngines, ENGINE_A, ENGINE_B] })
  await openSavedWorkflow(page)
  await page.locator('.engine-select .el-select__wrapper').click()
  await page.keyboard.press('Escape')
  await expect(selectedEngine(page)).toContainText(ENGINE_A.name)
})

test('new workflow skips unavailable GeoPython and follows the runtime display order', async ({ page }) => {
  await installMockBackend(page, {
    workflowEngines: [
      ...orderedWorkflowEngines.slice(1).toReversed(),
      { ...orderedWorkflowEngines[0], connection_status: 'offline' }
    ]
  })
  await page.goto('/workflow?action=create')
  await expect(selectedEngine(page)).toContainText('model3d')
})

test.describe('responsive workflow dialogs', () => {
  test.use({ viewport: { width: 620, height: 560 }, colorScheme: 'dark' })

  test('keeps workflow dialogs visible and visually stable in a narrow window', async ({ page }) => {
    await installMockBackend(page)
    await openSavedWorkflow(page)

    await requestEngineSwitch(page, ENGINE_B)
    const switchDialog = engineSwitchDialog(page)
    const switchSurface = visibleDialogSurface(page)
    await expectDialogWithinViewport(page, switchSurface)
    await expect(switchSurface).toHaveScreenshot('workflow-engine-switch-narrow.png', { animations: 'disabled' })
    await switchDialog.getByRole('button', { name: '取消', exact: true }).click()
    await expect(switchDialog).not.toBeVisible()

    await primaryExecuteButton(page).click()
    const executeDialog = page.getByRole('dialog', { name: '执行工作流', exact: true })
    const executeSurface = visibleDialogSurface(page)
    await expectDialogWithinViewport(page, executeSurface)
    await expect(executeSurface.locator('.el-dialog__body')).toHaveCSS('overflow', 'auto')
    await expect(executeSurface).toHaveScreenshot('workflow-execute-narrow.png', { animations: 'disabled' })
    await executeDialog.getByRole('button', { name: '取消', exact: true }).click()
    await expect(executeDialog).not.toBeVisible()

    await page.getByRole('button', { name: '更多', exact: true }).click()
    await page.getByRole('menuitem', { name: '清空', exact: true }).click()
    const clearDialog = page.getByRole('dialog', { name: '确认清空', exact: true })
    const clearSurface = page.locator('.el-message-box.addp-message-box:visible')
    await expectDialogWithinViewport(page, clearSurface)
    await expect(clearDialog.getByRole('button', { name: '取消', exact: true })).toBeVisible()
    await expect(clearDialog.getByRole('button', { name: '确定', exact: true })).toHaveClass(/el-button--danger/)
    await expect(clearSurface).toHaveScreenshot('workflow-clear-confirm-narrow.png', { animations: 'disabled' })
  })

  test('keeps the resource picker stable after focusing a validation issue', async ({ page }) => {
    const validationError = {
      code: 'REQUIRED_PARAMETER',
      path: 'tasks[0].params.source_locator',
      message: 'Source locator is required'
    }
    await installMockBackend(page, {
      validationErrors: [validationError],
      includeResourcePicker: true
    })
    await openSavedWorkflow(page)

    await primaryExecuteButton(page).click()
    const validation = page.locator('.header-validation')
    await expect(validation).toContainText(validationError.message)
    await validation.getByRole('button').click()
    const issue = page.locator('.validation-item').filter({ hasText: validationError.message })
    await expect(issue).toHaveCount(1)
    await issue.click()

    const resourceCard = page.locator('.resource-selection-card')
    await expect(resourceCard).toContainText(RESOURCE_ENGINE.name)
    await expect(resourceCard).toContainText('public.roads')

    const nodePresentation = await page.locator('#workflow-dag-container').evaluate(element => {
      const graph = element.__vueParentComponent?.setupState?.graph
      const node = graph?.findById?.('operator_a_1')
      const summaries = node?.getModel?.()?.parameterSummaries || []
      const visibleSummaryText = (node?.getContainer?.()?.get?.('children') || [])
        .filter(shape => String(shape.get('name') || '').startsWith('workflow-node-summary-'))
        .map(shape => shape.attr('text'))
        .filter(Boolean)
      return { summaries, visibleSummaryText }
    })
    expect(nodePresentation.summaries).toEqual([
      expect.objectContaining({ label: 'source', value: 'manual-source', kind: 'value' }),
      expect.objectContaining({
        label: '数据源',
        engineName: RESOURCE_ENGINE.name,
        resourceName: 'roads',
        path: 'public.roads',
        kind: 'resource'
      })
    ])
    expect(nodePresentation.visibleSummaryText.join(' ')).toContain('manual-source')
    expect(nodePresentation.visibleSummaryText[1]).toBe('public.roads')
    expect(nodePresentation.visibleSummaryText.join(' ')).toContain(RESOURCE_ENGINE.name)
    expect(nodePresentation.visibleSummaryText.join(' ')).toContain('public.roads')
    expect(nodePresentation.visibleSummaryText.join(' ')).not.toContain('addp://')

    const selectResource = page.getByRole('button', { name: '更换资源', exact: true })
    await expect(selectResource).toBeVisible()
    await selectResource.click()
    const resourceDialog = page.getByRole('dialog', { name: '选择数据源', exact: true })
    await expect(resourceDialog.getByText(RESOURCE_ENGINE.name, { exact: true })).toBeVisible()
    await expect(resourceDialog.locator('.el-tag__content')).toContainText(RESOURCE_ENGINE.name)
    await expect(resourceDialog.getByText('public', { exact: true })).toBeVisible()
    await expect(resourceDialog.getByRole('button', { name: '确定', exact: true })).toBeEnabled()
    await expect(page.locator('.el-message')).toHaveCount(0)
    const resourceSurface = visibleDialogSurface(page)
    await expectDialogWithinViewport(page, resourceSurface)
    await expect(resourceSurface.locator('.el-dialog__body')).toHaveCSS('overflow', 'auto')
    await expect(resourceSurface).toHaveScreenshot('workflow-resource-picker-narrow.png', { animations: 'disabled' })
  })
})

test('batch raster target uses a subdirectory name and preserves the public target binding', async ({ page }) => {
  const backend = await installMockBackend(page, {
    includeResourcePicker: true,
    resourcePickerConfig: {
      target_name_kind: 'directory',
      resource_binding: { mode: 'target', parent_locator_param: 'target_parent_locator', name_param: 'target_name' }
    }
  })
  await openSavedWorkflow(page)
  const canvasBox = await requiredBoundingBox(page.locator('#workflow-dag-container canvas'))
  await page.mouse.click(canvasBox.x + 220, canvasBox.y + 180)
  const field = page.locator('.target-name-field')
  await expect(field).toContainText('目标子目录名称')
  await expect(field.getByPlaceholder('请输入保存本批切片的子目录名称')).toBeVisible()
  await field.locator('input').fill('tiles-basic')
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  expect(backend.updates[0].payload.content.workflow_definition.tasks[0].params.target_name).toBe('tiles-basic')
})

test('target picker intersects runtime connector range and instance write capability', async ({ page }) => {
  const resourceEngines = [
    { ...RESOURCE_ENGINE, capabilities: { ...RESOURCE_ENGINE.capabilities, storage: { store: { table_write_session: true } } } },
    { id: 30, name: 'Fixture readonly PostgreSQL', engine_type: 'postgresql', lifecycle_state: 'active', connection_status: 'online', capabilities: { engine_family: 'tabular', storage: { store: { batch_read: true } } } },
    ...[['nfs', 'file'], ['minio', 'object'], ['hdfs', 'file'], ['oracle', 'tabular'], ['mongodb', 'dynamic_schema'], ['elasticsearch', 'dynamic_schema']].map(([engine_type, engine_family], index) => ({
      id: 20 + index, name: `Fixture ${engine_type}`, engine_type,
      capabilities: { engine_family, storage: { store: { stream_write: true, table_write_session: true } } },
      lifecycle_state: 'active', connection_status: 'online'
    }))
  ]
  await installMockBackend(page, {
    includeResourcePicker: true,
    resourceEngines,
    resourcePickerConfig: {
      engine_families: ['tabular', 'dynamic_schema', 'file', 'object'],
      engine_types: ['postgresql', 'mysql', 'doris', 'minio'],
      storage_operation: 'write',
      selectable_parent_node_types: ['schema', 'database', 'directory', 'bucket', 'prefix'],
      resource_binding: { mode: 'target', parent_locator_param: 'target_parent_locator', name_param: 'target_name' }
    }
  })
  await openSavedWorkflow(page)
  await primaryExecuteButton(page).click()
  const validation = page.locator('.header-validation')
  await expect(validation).toContainText('target_parent_locator')
  await validation.getByRole('button').click()
  await page.locator('.validation-item').filter({ hasText: 'target_parent_locator' }).click()
  await page.locator('.resource-selection-card').getByRole('button').click()
  const dialog = page.locator('.workflow-resource-picker-dialog:visible')
  await dialog.locator('.el-select__wrapper').click()
  for (const name of [RESOURCE_ENGINE.name, 'Fixture minio']) {
    await expect(page.getByRole('option', { name: new RegExp(name) })).toBeVisible()
  }
  for (const name of ['Fixture readonly PostgreSQL', 'Fixture nfs', 'Fixture hdfs', 'Fixture oracle', 'Fixture mongodb', 'Fixture elasticsearch']) {
    await expect(page.getByRole('option', { name: new RegExp(name) })).toHaveCount(0)
  }
})

test('selects a create-only NFS directory without browsing its contents', async ({ page }) => {
  const requests = []
  page.on('request', request => requests.push(new URL(request.url()).pathname))
  await installMockBackend(page, {
    includeResourcePicker: true,
    resourceEngines: [],
    validationErrors: [{ code: 'REQUIRED_PARAMETER', path: 'tasks[0].params.target_parent_locator', message: 'target_parent_locator' }],
    resourcePickerConfig: {
      engine_families: ['file'], engine_types: ['nfs'], storage_operation: 'write',
      selectable_parent_node_types: ['directory'], create_directory_params: {},
      resource_binding: { mode: 'target', parent_locator_param: 'target_parent_locator', name_param: 'target_name' }
    }
  })
  await page.route('**/api/v1/system/engine-access/my-create-directories', route => fulfillJSON(route, [{
    engine_id: 31,
    engine_name: 'NFS fixture',
    catalog_path: { version: 'catalog.path/v1', engine_id: 31, segments: [
      { term: 'root', kind: 'root', name: '' },
      { term: 'directory', kind: 'directory', name: 'create-only-output' }
    ] },
    expires_at: new Date(Date.now() + 600_000).toISOString()
  }]))
  await openSavedWorkflow(page)
  await primaryExecuteButton(page).click()
  const validation = page.locator('.header-validation')
  await expect(validation).toContainText('target_parent_locator')
  await validation.getByRole('button').click()
  await page.locator('.validation-item').filter({ hasText: 'target_parent_locator' }).click()
  const resourceCard = page.locator('.resource-selection-card')
  await resourceCard.getByRole('button').click()
  const dialog = page.locator('.workflow-resource-picker-dialog:visible')
  await dialog.locator('.create-directory-picker .el-select__wrapper').click()
  await page.getByRole('option', { name: 'NFS fixture / create-only-output' }).click()
  await dialog.getByRole('button', { name: '确定', exact: true }).click()
  await expect(resourceCard).toContainText('create-only-output')
  expect(requests.filter(path => path.startsWith('/api/v1/meta/resource-tree/31'))).toEqual([])
})

test('restoring a saved locator cannot select an engine excluded by runtime access', async ({ page }) => {
  const validationError = {
    code: 'REQUIRED_PARAMETER', path: 'tasks[0].params.source_locator', message: 'Source locator is required'
  }
  await installMockBackend(page, {
    includeResourcePicker: true,
    validationErrors: [validationError],
    resourcePickerConfig: { engine_types: ['nfs'] }
  })
  await openSavedWorkflow(page)
  await primaryExecuteButton(page).click()
  const validation = page.locator('.header-validation')
  await expect(validation).toContainText(validationError.message)
  await validation.getByRole('button').click()
  await page.locator('.validation-item').filter({ hasText: validationError.message }).click()
  const ancestors = page.waitForResponse(response => response.url().includes('/ancestors'))
  await page.getByRole('button', { name: '更换资源', exact: true }).click()
  await ancestors
  const dialog = page.getByRole('dialog', { name: '选择数据源', exact: true })
  await expect(dialog.getByText('roads', { exact: true })).toBeVisible()
  await expect(dialog.getByRole('button', { name: '确定', exact: true })).toBeDisabled()
})

test('cancel keeps the current engine and workflow', async ({ page }) => {
  const backend = await installMockBackend(page)
  await openSavedWorkflow(page)

  await requestEngineSwitch(page, ENGINE_B)
  const dialog = engineSwitchDialog(page)
  await expect(dialog.getByRole('button', { name: '取消', exact: true })).toBeVisible()
  await expect(dialog.getByRole('button', { name: '保存并清空', exact: true })).toBeVisible()
  await expect(dialog.getByRole('button', { name: '清空并切换', exact: true })).toBeVisible()

  await dialog.getByRole('button', { name: '取消', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  await expect(selectedEngine(page)).toContainText(ENGINE_A.name)
  await expect(primarySaveButton(page)).toBeEnabled()
  expect(backend.updates).toHaveLength(0)
  expect(backend.creates).toHaveLength(0)
})

test('keeps dialog and canvas keyboard focus predictable', async ({ page }) => {
  await installMockBackend(page)
  await openSavedWorkflow(page)

  const executeTrigger = primaryExecuteButton(page)
  await executeTrigger.click()
  const executeDialog = page.getByRole('dialog', { name: '执行工作流', exact: true })
  await expect(executeDialog.getByRole('radio', { name: '任务默认值', exact: true })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(executeDialog).not.toBeVisible()
  await expect(executeTrigger).toBeFocused()

  const moreTrigger = page.getByRole('button', { name: '更多', exact: true })
  await moreTrigger.click()
  await page.getByRole('menuitem', { name: '查看 JSON', exact: true }).click()
  const jsonDialog = page.getByRole('dialog', { name: '工作流 JSON', exact: true })
  await expect(jsonDialog.getByRole('button', { name: '关闭', exact: true })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(jsonDialog).not.toBeVisible()
  await expect(moreTrigger).toBeFocused()

  await requestEngineSwitch(page, ENGINE_B)
  const switchDialog = engineSwitchDialog(page)
  await expect(switchDialog.getByRole('button', { name: '取消', exact: true })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(switchDialog).not.toBeVisible()
  await expect(page.locator('.engine-select input')).toBeFocused()

  const canvas = page.getByRole('region', { name: '工作流 DAG 画布', exact: true })
  await expect(canvas).toHaveAttribute('tabindex', '0')
  await expect(canvas).toHaveAttribute('aria-keyshortcuts', 'ArrowLeft ArrowRight ArrowUp ArrowDown Enter Delete Escape')
  await canvas.focus()
  await page.keyboard.press('ArrowRight')
  await expect(page.getByRole('status', { name: '工作流画布选择状态' })).toContainText('Operator A')
  await expect(page.getByRole('button', { name: '删除选中项', exact: true })).toBeEnabled()
  await expect(page.getByRole('button', { name: '打开节点参数', exact: true })).toBeVisible()
  await page.keyboard.press('Enter')
  await expect(page.locator('.right-panel')).toBeVisible()
})

test('highlights, selects, and deletes a workflow edge', async ({ page }) => {
  const backend = await installMockBackend(page, {
    includeInputConnections: true,
    includeConnectedEdge: true
  })
  await openSavedWorkflow(page)

  const canvas = page.locator('#workflow-dag-container canvas')
  const beforeHover = await canvas.screenshot()
  const canvasBox = await requiredBoundingBox(canvas)
  const deleteButton = page.getByRole('button', { name: '删除选中项', exact: true })
  const edgePoint = {
    x: canvasBox.x + 400,
    y: canvasBox.y + 195
  }

  await expect(deleteButton).toBeDisabled()
  await page.mouse.move(edgePoint.x, edgePoint.y)
  await expect.poll(async () => !(await canvas.screenshot()).equals(beforeHover)).toBe(true)

  await page.mouse.click(edgePoint.x, edgePoint.y)
  await expect(deleteButton).toBeEnabled()
  await page.keyboard.press('Delete')
  await expect(deleteButton).toBeDisabled()

  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const target = backend.updates[0].payload.content.workflow_definition.tasks
    .find(task => task.id === 'operator_input_1')
  expect(target.params).toEqual({})
  expect(target.depends_on).toEqual([])
})

test('renders a visible gap where workflow edges cross', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('theme-mode', 'dark'))
  await installMockBackend(page, {
    includeInputConnections: true,
    includeCrossingEdges: true
  })
  await openSavedWorkflow(page)

  const edgeRendering = await page.locator('#workflow-dag-container').evaluate(element => {
    const graph = element.__vueParentComponent?.setupState?.graph
    const edges = graph?.getEdges?.() || []
    const beforePaths = edges.map(edge => JSON.stringify(edge.getKeyShape().attr('path')))

    graph.updateItem('operator_a_1', { x: 300, y: 120 })
    graph.refreshPositions()

    return edges.map((edge, index) => {
      const casing = edge.getContainer().find(shape => shape.get('name') === 'workflow-edge-casing')
      const keyPath = JSON.stringify(edge.getKeyShape().attr('path'))
      return {
        casingStyle: casing?.attr?.() || null,
        casingPath: JSON.stringify(casing?.attr?.('path')),
        keyPath,
        pathChanged: keyPath !== beforePaths[index]
      }
    })
  })
  expect(edgeRendering).toHaveLength(2)
  expect(edgeRendering.every(edge => (
    edge.casingStyle?.lineWidth === 6 &&
    edge.casingStyle?.stroke &&
    edge.casingPath === edge.keyPath
  ))).toBe(true)
  expect(edgeRendering.some(edge => edge.pathChanged)).toBe(true)
})

test('selects TIFF metadata in the node parameter resource picker', async ({ page }) => {
  const backend = await installMockBackend(page, {
    includeInputConnections: true, includeCollectionInputs: true, includeRasterResourceBatch: true, portType: 'raster'
  })
  await openSavedWorkflow(page)
  await page.getByRole('region', { name: '工作流 DAG 画布', exact: true }).focus()
  await page.keyboard.press('ArrowRight')
  await page.keyboard.press('Enter')
  await expect(page.locator('.right-panel')).toContainText('operator_a_1')
  await page.getByRole('button', { name: '更换资源', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '选择数据源', exact: true })
  await expect(dialog.getByText('first.tif', { exact: true })).toBeVisible()
  await expect(dialog.getByText('unsupported.tiff', { exact: true })).toHaveCount(0)
  await dialog.locator('.picker-search input').fill('second.tif')
  await dialog.getByRole('button').filter({ hasText: 'second.tif' }).click()
  await dialog.getByRole('button', { name: '确定', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const savedNode = backend.updates[0].payload.content.workflow_definition.tasks.find(node => node.id === 'operator_a_1')
  expect(savedNode.params.source_locator).toBe(RASTER_RESOURCES[1].locator)
})

test('selects registered images across tree and search and adds one undoable raster input batch', async ({ page }) => {
  const backend = await installMockBackend(page, {
    includeInputConnections: true, includeCollectionInputs: true, includeRasterResourceBatch: true, portType: 'raster'
  })
  await openSavedWorkflow(page)
  const canvasBox = await requiredBoundingBox(page.locator('#workflow-dag-container canvas'))
  await page.mouse.click(canvasBox.x + 520, canvasBox.y + 180)
  await page.getByRole('button', { name: '选择影像', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '选择影像', exact: true })
  const confirm = dialog.getByRole('button', { name: '确定', exact: true })
  await expect(confirm).toBeDisabled()
  await expect(dialog.getByText('first.tif', { exact: true })).toBeVisible()
  await expect(dialog.getByRole('checkbox', { name: 'unsupported.tiff', exact: true })).toHaveCount(0)
  await expect(dialog.getByRole('checkbox', { name: 'notes.txt', exact: true })).toHaveCount(0)
  await expect(dialog.getByRole('checkbox', { name: 'directory-whole', exact: true })).toHaveCount(0)
  await dialog.getByText('second.tif', { exact: true }).click()
  const search = dialog.locator('.picker-search input')
  await search.fill('third')
  const result = dialog.getByRole('button').filter({ hasText: 'third.tif' })
  await result.click()
  await expect(result).toHaveAttribute('aria-pressed', 'true')
  await search.clear()
  await dialog.getByText('third.tif', { exact: true }).click()
  await dialog.getByText('first.tif', { exact: true }).click()
  await dialog.getByText('third.tif', { exact: true }).click()
  await expect(dialog.locator('.selected-resources li')).toHaveText([
    'second.tif · Raster storage 7', 'first.tif · Raster storage 7', 'third.tif · Raster storage 8'
  ])
  await confirm.click()
  const rows = page.locator('.ordered-input-label')
  await expect(rows).toHaveCount(6)
  await expect(rows.nth(3)).toContainText('second.tif')
  await expect(rows.nth(4)).toContainText('first.tif')
  await expect(rows.nth(5)).toContainText('third.tif')
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  const graphCount = () => page.locator('#workflow-dag-container').evaluate(element => {
    const graph = element.__vueParentComponent.setupState.graph
    return { nodes: graph.getNodes().length, edges: graph.getEdges().length }
  })
  await expect.poll(graphCount).toEqual({ nodes: 4, edges: 3 })
  await page.getByRole('button', { name: '重做', exact: true }).click()
  await expect.poll(graphCount).toEqual({ nodes: 7, edges: 6 })
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const definition = backend.updates[0].payload.content.workflow_definition
  const mosaic = definition.tasks.find(task => task.id === 'operator_input_1')
  expect(mosaic.params.input_rasters.slice(0, 3)).toEqual([3, 1, 2].map(index => ({ $ref: `operator_a_${index}` })))
  const sources = mosaic.params.input_rasters.slice(3).map(ref => definition.tasks.find(task => task.id === ref.$ref))
  expect(sources.map(task => task.operator)).toEqual(['raster_load', 'raster_load', 'raster_load'])
  expect(sources.map(task => task.params)).toEqual([1, 0, 2].map(index => ({ source_locator: RASTER_RESOURCES[index].locator })))
  expect(sources.every(task => task.depends_on.length === 0)).toBe(true)
  await page.reload()
  await expect(primarySaveButton(page)).toBeEnabled()
  const reloaded = await page.locator('#workflow-dag-container').evaluate(element => (
    element.__vueParentComponent.setupState.graph.getNodes().map(node => node.getModel())
  ))
  expect(reloaded.filter(node => sources.some(source => source.id === node.id)).map(node => node.params)).toEqual(sources.map(source => source.params))
  const reloadedBox = await requiredBoundingBox(page.locator('#workflow-dag-container canvas'))
  await page.mouse.click(reloadedBox.x + 520, reloadedBox.y + 180)
  await expect(rows).toHaveCount(6)
  await expect(rows.nth(3)).toContainText('second.tif')
  await expect(rows.nth(4)).toContainText('first.tif')
  await expect(rows.nth(5)).toContainText('third.tif')
})

test('cancels raster resource batches without graph changes and keeps the picker usable in a narrow window', async ({ page }) => {
  await installMockBackend(page, {
    includeInputConnections: true, includeCollectionInputs: true, includeRasterResourceBatch: true, portType: 'raster'
  })
  await openSavedWorkflow(page)
  const canvasBox = await requiredBoundingBox(page.locator('#workflow-dag-container canvas'))
  await page.mouse.click(canvasBox.x + 520, canvasBox.y + 180)
  await page.getByRole('button', { name: '选择影像', exact: true }).click()
  await page.setViewportSize({ width: 620, height: 560 })
  const dialog = page.getByRole('dialog', { name: '选择影像', exact: true })
  await dialog.getByText('first.tif', { exact: true }).click()
  await dialog.getByRole('button', { name: '移除 first.tif', exact: true }).click()
  await expect(dialog.getByRole('checkbox', { name: 'first.tif', exact: true })).not.toBeChecked()
  await expect(dialog.getByRole('button', { name: '确定', exact: true })).toBeDisabled()
  await dialog.getByText('third.tif', { exact: true }).click()
  await expectDialogWithinViewport(page, visibleDialogSurface(page))
  await dialog.locator('.el-select__wrapper').click()
  await page.locator('.el-select-dropdown__item:visible').filter({ hasText: 'Raster storage 8' }).click()
  await page.keyboard.press('Escape')
  await expect(dialog.locator('.selected-resources li')).toHaveCount(0)
  await expect(dialog.getByRole('button', { name: '确定', exact: true })).toBeDisabled()
  await dialog.getByText('first.tif', { exact: true }).click()
  await dialog.getByRole('button', { name: '取消', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  const counts = await page.locator('#workflow-dag-container').evaluate(element => {
    const graph = element.__vueParentComponent.setupState.graph
    return [graph.getNodes().length, graph.getEdges().length]
  })
  expect(counts).toEqual([4, 3])
  await page.getByRole('button', { name: '选择影像', exact: true }).click()
  await expect(dialog.getByRole('button', { name: '确定', exact: true })).toBeDisabled()
  await expect(dialog.locator('.selected-resources li')).toHaveCount(0)
})

test('preserves ordered raster collection inputs through editing, saving and reload', async ({ page }) => {
  const backend = await installMockBackend(page, { includeInputConnections: true, includeCollectionInputs: true, portType: 'raster' })
  await openSavedWorkflow(page)
  const openInputs = async () => {
    const canvasBox = await requiredBoundingBox(page.locator('#workflow-dag-container canvas'))
    await page.mouse.click(canvasBox.x + 520, canvasBox.y + 180)
    return page.locator('.input-connection-field').filter({ hasText: 'input_rasters' })
  }
  let field = await openInputs()
  const rows = () => field.locator('.ordered-input-label')
  await expect(rows()).toHaveText([
    '1. Operator A (operator_a_3)', '2. Operator A (operator_a_1)', '3. Operator A (operator_a_2)'
  ])
  await field.getByRole('button', { name: '下移第 1 个输入', exact: true }).click()
  await expect(rows()).toHaveText([
    '1. Operator A (operator_a_1)', '2. Operator A (operator_a_3)', '3. Operator A (operator_a_2)'
  ])
  await field.getByRole('button', { name: '移除第 2 个输入', exact: true }).click()
  await expect(rows()).toHaveCount(2)
  const points = await page.locator('#workflow-dag-container').evaluate(element => {
    const graph = element.__vueParentComponent.setupState.graph
    const point = (id, name) => {
      const item = graph.findById(id)
      const shape = item.getContainer().find(shape => shape.get('name') === name)
      return graph.getClientByPoint(item.getModel().x + shape.attr('x'), item.getModel().y + shape.attr('y'))
    }
    return { source: point('operator_a_3','output-port-default'), target: point('operator_input_1','input-port-input_rasters') }
  })
  await page.mouse.move(points.source.x,points.source.y)
  await page.mouse.down()
  await page.mouse.move(points.target.x,points.target.y,{ steps: 12 })
  await page.mouse.up()
  await expect(rows()).toHaveCount(3)
  await field.getByRole('button', { name: '移除第 3 个输入', exact: true }).click()
  await expect(rows()).toHaveCount(2)
  await field.locator('.el-select__wrapper').click()
  await page.locator('.el-select-dropdown__item:visible').filter({ hasText: 'operator_a_3' }).click()
  await expect(rows()).toHaveText([
    '1. Operator A (operator_a_1)', '2. Operator A (operator_a_2)', '3. Operator A (operator_a_3)'
  ])
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const mosaic = backend.updates[0].payload.content.workflow_definition.tasks.find(task => task.id === 'operator_input_1')
  expect(mosaic.params).toEqual({ input_rasters: [1,2,3].map(index => ({ $ref: `operator_a_${index}` })) })
  expect(new Set(mosaic.depends_on)).toEqual(new Set(['operator_a_1','operator_a_2','operator_a_3']))
  await page.reload()
  await expect(primarySaveButton(page)).toBeEnabled()
  field = await openInputs()
  await expect(rows()).toHaveText([
    '1. Operator A (operator_a_1)', '2. Operator A (operator_a_2)', '3. Operator A (operator_a_3)'
  ])
  await page.setViewportSize({ width: 620, height: 560 })
  const removeThird = field.getByRole('button', { name: '移除第 3 个输入', exact: true })
  await removeThird.scrollIntoViewIfNeeded()
  await expect(removeThird).toBeInViewport({ ratio: 1 })
  await removeThird.click()
  await expect(rows()).toHaveCount(2)
})

for (const portType of ['number', 'raster', 'raster_tiles']) {
test(`edits ${portType} port bindings and persists every input reference`, async ({ page }) => {
  const backend = await installMockBackend(page, { includeInputConnections: true, portType })
  const inputNames = portType === 'raster' ? ['input_raster', 'other_raster'] : ['left_value', 'right_value']
  await openSavedWorkflow(page)

  const canvas = page.locator('#workflow-dag-container canvas')
  const canvasBox = await requiredBoundingBox(canvas)
  await page.mouse.click(canvasBox.x + 520, canvasBox.y + 180)

  const panel = page.locator('.right-panel')
  await expect(panel.getByRole('heading', { name: '输入连接', exact: true })).toBeVisible()
  for (const inputName of inputNames) {
    const field = panel.locator('.input-connection-field').filter({ hasText: inputName })
    await expect(field).toHaveCount(1)
    await field.locator('.el-select__wrapper').click()
    const option = page.locator('.el-select-dropdown__item:visible').filter({ hasText: 'Operator A (operator_a_1)' })
    await expect(option).toHaveCount(1)
    await option.click({ force: true })
    await expect(page.locator('.el-select-dropdown:visible')).toHaveCount(0)
  }

  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  const target = backend.updates[0].payload.content.workflow_definition.tasks
    .find(task => task.id === 'operator_input_1')
  expect(target.params).toEqual(Object.fromEntries(inputNames.map(name => [name, { $ref: 'operator_a_1' }])))
  expect(target.depends_on).toEqual(['operator_a_1'])
})
}

test('clear and switch detaches the saved task without updating it', async ({ page }) => {
  const backend = await installMockBackend(page)
  await openSavedWorkflow(page)

  await requestEngineSwitch(page, ENGINE_B)
  await engineSwitchDialog(page).getByRole('button', { name: '清空并切换', exact: true }).click()

  await expect(engineSwitchDialog(page)).not.toBeVisible()
  await expect(selectedEngine(page)).toContainText(ENGINE_B.name)
  await expect(primarySaveButton(page)).toBeDisabled()
  await expect(page).toHaveURL(/\/workflow\?action=create$/)
  expect(backend.updates).toHaveLength(0)
  expect(backend.creates).toHaveLength(0)

  await addOperator(page, 'Category B', 'Operator B')
  await primarySaveButton(page).click()
  await expect(page.getByRole('dialog', { name: '保存工作流', exact: true })).toBeVisible()
  expect(backend.updates).toHaveLength(0)
})

test('save and clear preserves the old task and saves the new engine as a new task', async ({ page }) => {
  const backend = await installMockBackend(page)
  await openSavedWorkflow(page)

  await requestEngineSwitch(page, ENGINE_B)
  await engineSwitchDialog(page).getByRole('button', { name: '保存并清空', exact: true }).click()

  await expect(engineSwitchDialog(page)).not.toBeVisible()
  await expect(selectedEngine(page)).toContainText(ENGINE_B.name)
  await expect(page.locator('.el-message').filter({
    hasText: `工作流已保存，并已切换到工作流引擎“${ENGINE_B.name}”`
  })).toBeVisible()
  expect(backend.updates).toHaveLength(1)
  expect(backend.updates[0].id).toBe(SAVED_TASK_ID)
  expect(backend.updates[0].payload.execution_config.engine_id).toBe(ENGINE_A.id)
  expect(backend.updates[0].payload.content.workflow_definition.tasks).toHaveLength(1)

  await addOperator(page, 'Category B', 'Operator B')
  await primarySaveButton(page).click()
  const saveDialog = page.getByRole('dialog', { name: '保存工作流', exact: true })
  await saveDialog.getByPlaceholder('请输入工作流名称', { exact: true }).fill('Engine B workflow')
  await saveDialog.getByRole('button', { name: '保存', exact: true }).click()

  await expect(saveDialog).not.toBeVisible()
  expect(backend.updates).toHaveLength(1)
  expect(backend.creates).toHaveLength(1)
  expect(backend.creates[0].execution_config.engine_id).toBe(ENGINE_B.id)
  expect(backend.creates[0].content.workflow_definition.tasks).toHaveLength(1)
})

test('shows validation details near the header while still allowing draft saves', async ({ page }) => {
  const validationError = {
    code: 'REQUIRED_PARAMETER',
    path: 'tasks[0].params.source',
    message: 'Source is required'
  }
  const backend = await installMockBackend(page, { validationErrors: [validationError] })
  await openSavedWorkflow(page)

  const validation = page.locator('.header-validation')
  await expect(validation).toHaveCount(0)
  expect(backend.validationRequests).toBe(0)
  await expect(primaryExecuteButton(page)).toBeEnabled()

  await addOperator(page, 'Category A', 'Operator A')
  await expect(validation).toHaveCount(0)
  expect(backend.validationRequests).toBe(0)

  const executeButton = primaryExecuteButton(page)
  await executeButton.click()
  await expect.poll(() => backend.validationRequests).toBe(1)
  await expect(validation).toContainText('工作流存在 1 个错误')
  await expect(validation).toContainText(validationError.message)
  await expect(page.locator('.validation-bar')).toHaveCount(0)
  await expect(executeButton).toBeDisabled()
  await expect(primarySaveButton(page)).toBeEnabled()
  await expect(page.getByRole('dialog', { name: '执行工作流', exact: true })).toHaveCount(0)

  await validation.getByRole('button').click()
  const issueGroup = page.locator('.validation-group').filter({ hasText: 'Operator A · operator_a_1' })
  await expect(issueGroup).toHaveCount(1)
  await expect(issueGroup.locator('.validation-item-param')).toHaveText('source')
  const issue = issueGroup.getByRole('button', { name: validationError.message, exact: true })
  await expect(issue).toBeVisible()
  await issue.click()

  const focusedField = page.locator('.param-field[data-param-name="source"]')
  await expect(focusedField).toBeVisible()
  await expect(focusedField).toHaveClass(/is-validation-target/)
  await expect(focusedField.locator('.el-form-item__error')).toHaveText(validationError.message)
  await expect(focusedField.locator('input')).toBeFocused()
  await focusedField.locator('input').fill('draft source')
  await expect(validation).toHaveCount(0)
  await expect(executeButton).toBeEnabled()

  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  await expect.poll(() => backend.validationRequests).toBe(2)
  await expect(validation).toContainText(validationError.message)
  await expect(executeButton).toBeDisabled()
  await expect(page.locator('.el-message').filter({
    hasText: '草稿已保存，存在 1 个待处理问题'
  })).toBeVisible()
  await expect(page.locator('.el-message').filter({ hasText: '保存成功' })).toHaveCount(0)
  expect(backend.updates[0].payload.content.workflow_definition.tasks).toHaveLength(2)
})

test('keeps save pending until post-save validation finishes', async ({ page }) => {
  const backend = await installMockBackend(page, { deferValidation: true })
  await openSavedWorkflow(page)

  const saveButton = primarySaveButton(page)
  await saveButton.click()
  await expect.poll(() => backend.updates.length).toBe(1)
  await expect.poll(() => backend.validationRequests).toBe(1)
  await expect(saveButton).toBeDisabled()
  await expect(saveButton).toHaveClass(/is-loading/)
  await expect(page.locator('.editor-content')).toHaveAttribute('inert', '')
  await expect(page.getByRole('status', { name: '工作流状态' })).toHaveText('正在校验工作流')

  backend.releaseValidation()

  await expect(saveButton).toBeEnabled()
  await expect(page.locator('.editor-content')).not.toHaveAttribute('inert', '')
  await expect(page.locator('.el-message').filter({ hasText: '保存成功' })).toBeVisible()
  expect(backend.updates).toHaveLength(1)
})

test('keeps execute pending through validation and automatic save', async ({ page }) => {
  const backend = await installMockBackend(page, {
    deferValidation: true,
    deferUpdate: true
  })
  await openSavedWorkflow(page)
  await addOperator(page, 'Category A', 'Operator A')

  const executeButton = primaryExecuteButton(page)
  await executeButton.click()
  await expect.poll(() => backend.validationRequests).toBe(1)
  await expect(executeButton).toBeDisabled()
  await expect(executeButton).toHaveClass(/is-loading/)
  await expect(page.locator('.editor-content')).toHaveAttribute('inert', '')
  await expect(page.getByRole('status', { name: '工作流状态' })).toHaveText('正在校验工作流')

  backend.releaseValidation()

  await expect.poll(() => backend.updates.length).toBe(1)
  await expect(executeButton).toBeDisabled()
  await expect(executeButton).toHaveClass(/is-loading/)
  await expect(page.locator('.editor-content')).toHaveAttribute('inert', '')
  await expect(page.getByRole('status', { name: '工作流状态' })).toHaveText('正在保存工作流')

  backend.releaseUpdate()

  await expect(page.getByRole('dialog', { name: '执行工作流', exact: true })).toBeVisible()
  await expect(executeButton).not.toHaveClass(/is-loading/)
  await expect(page.locator('.editor-content')).not.toHaveAttribute('inert', '')
  expect(backend.updates).toHaveLength(1)
})

test('locks the execute dialog while submission is pending', async ({ page }) => {
  const backend = await installMockBackend(page, { deferExecution: true })
  await page.addInitScript(() => { window.open = () => null })
  await openSavedWorkflow(page)

  await primaryExecuteButton(page).click()
  const dialog = page.getByRole('dialog', { name: '执行工作流', exact: true })
  await expect(dialog).toBeVisible()
  const input = await configureThresholdOverride(dialog, 10)
  const cancelButton = dialog.getByRole('button', { name: '取消', exact: true })
  const confirmButton = dialog.getByRole('button', { name: '执行', exact: true })

  await confirmButton.click()
  await expect.poll(() => backend.executions.length).toBe(1)
  await expect(input).toBeDisabled()
  await expect(cancelButton).toBeDisabled()
  await expect(confirmButton).toBeDisabled()
  await expect(confirmButton).toHaveClass(/is-loading/)
  await expect(dialog.locator('.el-dialog__headerbtn')).toHaveCount(0)
  await expect(page.getByRole('status', { name: '工作流状态' })).toHaveText('正在提交工作流执行')

  await page.keyboard.press('Escape')
  await expect(dialog).toBeVisible()
  expect(backend.executions).toEqual([{ parameters: { threshold: 10 } }])

  backend.releaseExecution()

  await expect(dialog).not.toBeVisible()
  expect(backend.executions).toHaveLength(1)
})

test('keeps execution inputs available after submission fails', async ({ page }) => {
  const backend = await installMockBackend(page, { executionError: 'Runtime unavailable' })
  await openSavedWorkflow(page)

  await primaryExecuteButton(page).click()
  const dialog = page.getByRole('dialog', { name: '执行工作流', exact: true })
  const input = await configureThresholdOverride(dialog, 10)
  await dialog.getByRole('button', { name: '执行', exact: true }).click()

  await expect(page.locator('.el-message').filter({ hasText: 'Runtime unavailable' })).toBeVisible()
  await expect(dialog).toBeVisible()
  await expect(input).toBeEnabled()
  await expect(input).toHaveValue('10')
  await expect(dialog.getByRole('button', { name: '取消', exact: true })).toBeEnabled()
  await expect(dialog.getByRole('button', { name: '执行', exact: true })).toBeEnabled()
  await expect(dialog.locator('.el-dialog__headerbtn')).toHaveCount(1)
  expect(backend.executions).toEqual([{ parameters: { threshold: 10 } }])
})

test('locks the save dialog while creation is pending', async ({ page }) => {
  const backend = await installMockBackend(page, { deferCreate: true })
  await openNewWorkflow(page)
  await addOperator(page, 'Category A', 'Operator A')

  await primarySaveButton(page).click()
  const dialog = page.getByRole('dialog', { name: '保存工作流', exact: true })
  const nameInput = dialog.getByRole('textbox', { name: /工作流名称$/ })
  await nameInput.fill('Pending workflow')
  const cancelButton = dialog.getByRole('button', { name: '取消', exact: true })
  const saveButton = dialog.getByRole('button', { name: '保存', exact: true })

  await saveButton.click()
  await expect.poll(() => backend.creates.length).toBe(1)
  await expect(nameInput).toBeDisabled()
  await expect(cancelButton).toBeDisabled()
  await expect(saveButton).toBeDisabled()
  await expect(saveButton).toHaveClass(/is-loading/)
  await expect(dialog.locator('.el-dialog__headerbtn')).toHaveCount(0)

  await page.keyboard.press('Escape')
  await expect(dialog).toBeVisible()
  expect(backend.creates[0].name).toBe('Pending workflow')

  backend.releaseCreate()

  await expect(dialog).not.toBeVisible()
  expect(backend.creates).toHaveLength(1)
})

test('keeps save inputs available after creation fails', async ({ page }) => {
  const backend = await installMockBackend(page, { createError: 'Name already exists' })
  await openNewWorkflow(page)
  await addOperator(page, 'Category A', 'Operator A')

  await primarySaveButton(page).click()
  const dialog = page.getByRole('dialog', { name: '保存工作流', exact: true })
  const nameInput = dialog.getByRole('textbox', { name: /工作流名称$/ })
  await nameInput.fill('Duplicate workflow')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()

  await expect(page.locator('.el-message').filter({ hasText: 'Name already exists' })).toBeVisible()
  await expect(dialog).toBeVisible()
  await expect(nameInput).toBeEnabled()
  await expect(nameInput).toHaveValue('Duplicate workflow')
  await expect(dialog.getByRole('button', { name: '取消', exact: true })).toBeEnabled()
  await expect(dialog.getByRole('button', { name: '保存', exact: true })).toBeEnabled()
  await expect(dialog.locator('.el-dialog__headerbtn')).toHaveCount(1)
  expect(backend.creates).toHaveLength(1)
})

test('saves a new workflow before opening and submitting execution', async ({ page }) => {
  const backend = await installMockBackend(page)
  await page.addInitScript(() => { window.open = () => null })
  await openNewWorkflow(page)
  await addOperator(page, 'Category A', 'Operator A')

  await primaryExecuteButton(page).click()
  await expect.poll(() => backend.validationRequests).toBe(1)
  const saveDialog = page.getByRole('dialog', { name: '保存工作流', exact: true })
  await expect(saveDialog).toBeVisible()
  await saveDialog.getByRole('textbox', { name: /工作流名称$/ }).fill('Executable workflow')
  await saveDialog.getByRole('button', { name: '保存', exact: true }).click()

  const executeDialog = page.getByRole('dialog', { name: '执行工作流', exact: true })
  await expect(executeDialog).toBeVisible()
  await expect(page).toHaveURL(/\/workflow\?action=edit&id=99$/)
  expect(backend.creates).toHaveLength(1)
  expect(backend.creates[0].name).toBe('Executable workflow')
  await executeDialog.getByRole('button', { name: '执行', exact: true }).click()

  await expect(executeDialog).not.toBeVisible()
  expect(backend.executionTaskIds).toEqual([99])
  expect(backend.executions).toEqual([{ parameters: {} }])
  expect(backend.validationRequests).toBe(1)

  await page.reload()
  await expect(page.getByRole('heading', { name: 'Executable workflow', exact: true })).toBeVisible()
  await expect(primarySaveButton(page)).toBeEnabled()
})

test('locks the editor while AI generation replaces the workflow', async ({ page }) => {
  const backend = await installMockBackend(page, { deferGeneration: true })
  await openSavedWorkflow(page)

  const aiButton = page.getByRole('button', { name: 'AI 工作流助手', exact: true })
  await aiButton.click()
  const aiPanel = page.locator('.ai-inline-panel')
  const prompt = aiPanel.getByPlaceholder(/描述你的 GIS 工作流需求/)
  await prompt.fill('Generate a replacement workflow')
  const generateButton = aiPanel.getByRole('button', { name: '生成工作流', exact: true })
  await generateButton.click()

  await expect.poll(() => backend.generationRequests.length).toBe(1)
  await expect(page.locator('.editor-content')).toHaveAttribute('inert', '')
  await expect(page.locator('.engine-select .el-select__wrapper').first()).toHaveClass(/is-disabled/)
  await expect(prompt).toBeDisabled()
  await expect(generateButton).toBeDisabled()
  await expect(generateButton).toHaveClass(/is-loading/)
  await expect(aiPanel.getByRole('button', { name: '关闭', exact: true })).toBeDisabled()
  await expect(aiButton).toBeDisabled()

  backend.releaseGeneration()

  await expect(aiPanel).not.toBeVisible()
  await expect(page.locator('.editor-content')).not.toHaveAttribute('inert', '')
  await expect(page.locator('.el-message').filter({ hasText: '工作流生成成功，包含 1 个步骤' })).toBeVisible()
  await expect(primarySaveButton(page)).toBeEnabled()
  expect(backend.generationRequests).toHaveLength(1)
})

const segmentationNodes = {
  prompt_segment: '按地物类别分割',
  semantic_segment: '影像语义分割',
  instance_segment: '影像实例分割',
  building_review: '建筑候选复核',
  oriented_object_detect: '旋转目标检测'
}

const roofProfile = {
  id: 'roof-v1', name: '建筑物轮廓', verified: true, instance_markers: true, building_foreground: true
}

async function setupSemanticDesigner(page, { resume = false, permitted = true, operator = 'semantic_segment', instanceAvailable = true } = {}) {
  const engine = { ...ENGINE_A, name: 'AI Workflow', engine_type: 'ai_workflow' }
  const storage = {
    ...RASTER_ENGINES[0], name: '遥感数据', engine_family: 'file', engine_type: 'nfs',
    capabilities: { storage: { store: { stream_read: true, stream_write: true } } }
  }
  const backend = await installMockBackend(page, { workflowEngines: [engine], resourceEngines: [storage] })
  const auth = structuredClone(developAuthContext)
  if (permitted) auth.authorization.role_assignments[0].permissions.push('inference.model_label.read')
  await page.route('**/api/v1/system/auth/context', route => fulfillJSON(route, auth))
  const catalog = { requests: 0, profiles: [
    roofProfile,
    { ...roofProfile, id: 'review', name: '建筑前景', instance_markers: false },
    { ...roofProfile, id: 'vehicles', name: '车辆实例', building_foreground: false },
    { ...roofProfile, id: 'pending', name: '建筑分栋（待探测）', verified: false }
  ] }
  await page.route('**/api/v1/inference/semantic-profile-labels', route => {
    catalog.requests++
    return fulfillJSON(route, catalog.profiles, catalog.profiles ? 200 : 503)
  })
  const prompting = operator === 'prompt_segment'
  const sam = { id: 'sam3', name: 'SAM 3 本机分割' }
  const prompts = { profiles: [sam] }
  await page.route('**/api/v1/inference/prompt-profile-labels', route =>
    fulfillJSON(route, prompts.profiles))
  const detecting = operator === 'oriented_object_detect'
  const vehicles = { ...roofProfile, id: 'vehicle-v1', name: '大小车辆检测', instance_markers: false, building_foreground: false }
  const detectors = { profiles: [vehicles, { ...vehicles, id: 'unverified', name: '待核验检测', verified: false }] }
  await page.route('**/api/v1/inference/detection-profile-labels', route =>
    fulfillJSON(route, detectors.profiles))
  const directory = 'addp://engine/7/path/results?type=directory&node_id=704'
  const polygons = { ...rasterResource(7, '候选面.geojson', 707, 'file'), metadata: { format: 'geojson', data_type: 'vector' } }
  const source = rasterResource(7, '九龙塘.tif', 701, 'file')
  const checkpoint = rasterResource(7, '前一区.tif', 708, 'file')
  await page.route('**/api/v1/meta/resource-tree/7**', route => fulfillJSON(route, {
    id: 'addp://engine/7/path?type=root', locator: 'addp://engine/7/path?type=root',
    label: storage.name, type: 'root', hasChildren: true, children: [
      source, checkpoint, polygons, { id: directory, locator: directory, label: 'results', type: 'directory', hasChildren: false, children: [] }
    ]
  }))
  const op = (id, title, params) => ({
    ...createOperator(id, title, '智能识别', engine.engine_type, params),
    description: title, effects: [id.endsWith('_save') ? 'write' : 'read'],
    output_ports: [{ name: 'result', type: id.endsWith('_save') ? 'object' : ['candidate_load', 'building_review', 'oriented_object_detect'].includes(id) ? 'vector' : 'raster', is_default: true }]
  })
  const picker = (name, display_name, config) => ({
    name, display_name, type: 'ui', param_type: 'ui', ui_type: 'resource_tree_picker',
    ui_config: { engine_types: ['nfs'], engine_families: ['file'], ...config }
  })
  const resource = name => ({ name, type: 'string', required: true, param_type: 'resource' })
  const raster = name => ({ name, type: 'raster', required: true, param_type: 'input' })
  await page.route('**/api/v1/develop/workflow-engines/1/operators', route => fulfillJSON(route, { operators: [
    op('raster_load', '读取 RGB GeoTIFF', [
      picker('source_resource', '输入影像', {
        storage_operation: 'read', selectable_node_types: ['file', 'object'], file_formats: ['tiff'],
        resource_binding: { mode: 'existing', locator_param: 'locator' }
      }), resource('locator')
    ]),
    op('partition_load', '读取分割续算文件', [
      picker('source_resource', '上一区分割状态', {
        storage_operation: 'read', selectable_node_types: ['file', 'object'], file_formats: ['tiff'],
        resource_binding: { mode: 'existing', locator_param: 'locator' }
      }), resource('locator')
    ]),
    op('candidate_load', '读取候选面 GeoJSON', [
      picker('source_resource', '候选面', {
        storage_operation: 'read', selectable_node_types: ['file', 'object'], file_formats: ['geojson'],
        resource_binding: { mode: 'existing', locator_param: 'locator' }
      }), resource('locator')
    ]),
    ...Object.entries(segmentationNodes)
      .filter(([id]) => prompting || id !== 'prompt_segment')
      .filter(([id]) => detecting || id !== 'oriented_object_detect')
      .filter(([id]) => instanceAvailable || id !== 'instance_segment')
      .map(([id, title]) => op(id, title, [
        raster('image'), ...(id === 'building_review' ? [{ ...raster('candidates'), type: 'vector' }] : []),
        { name: 'model_profile_id', type: 'string', required: true },
        { name: 'scale', type: 'integer', default: 1 }, id === 'prompt_segment' ? { name: 'target', type: 'string', required: true, enum: ['building', 'building_instances', 'road', 'tree', 'car'] } : { name: 'threshold', type: 'float' },
        ...(id === 'oriented_object_detect' ? [{ name: 'window_m', type: 'float', min: 1 }] : []),
        ...(id !== 'building_review' ? [
          { name: 'partition_count', type: 'integer' }, { name: 'partition_index', type: 'integer' },
          id === 'oriented_object_detect' ? { name: 'candidates', type: 'vector', param_type: 'input', required: false }
            : { name: 'previous', type: 'raster', param_type: 'input', required: false }
        ] : []),
        ...(['instance_segment', 'oriented_object_detect'].includes(id) ? [{ name: 'multi_view', type: 'boolean', default: false }] : [])
      ])),
    ...(instanceAvailable ? [op('candidate_save', '新建候选面 GeoJSON', [
      { ...raster('reviewed'), type: 'vector' }, picker('target_resource', '复核结果目录', {
        storage_operation: 'write', selectable_parent_node_types: ['root', 'directory'], target_name_extension: '.geojson',
        resource_binding: { mode: 'target', parent_locator_param: 'target_parent_locator', name_param: 'target_name', default_params: { write_mode: 'create' } }
      }), resource('target_parent_locator'), resource('target_name'),
      { name: 'write_mode', type: 'string', required: true, default: 'create', enum: ['create'] }
    ])] : []),
    op('raster_save', '新建分割 GeoTIFF', [
      raster('input_raster'), picker('target_resource', '分割影像输出目录', {
        storage_operation: 'write', selectable_parent_node_types: ['root', 'directory'], target_name_extension: '.tif',
        resource_binding: { mode: 'target', parent_locator_param: 'target_parent_locator', name_param: 'target_name', default_params: { write_mode: 'create' } }
      }), resource('target_parent_locator'), resource('target_name'),
      { name: 'write_mode', type: 'string', required: true, default: 'create', enum: ['create'] }
    ])
  ] }))
  await page.route('**/api/v1/develop/task-definitions/99', route => {
    if (route.request().method() === 'PUT') {
      backend.updates.push({ id: 99, payload: route.request().postDataJSON() })
    }
    const contract = createExecutionContract()
    contract.input_schema.properties = {}
    contract.input_defaults = {}
    contract.input_ui_schema = {}
    return fulfillJSON(route, { ...backend.creates[0], ...backend.updates.at(-1)?.payload, id: 99, execution_contract: contract })
  })
  await page.goto('/workflow?action=create')
  const semantic = page.getByRole('button', { name: '添加语义分割流程', exact: true })
  const instance = page.getByRole('button', { name: '添加实例分割流程', exact: true })
  await expect(semantic).toBeVisible()
  await expect(instance).toHaveCount(instanceAvailable ? 1 : 0)
  const review = page.getByRole('button', { name: '添加建筑复核流程', exact: true })
  await expect(review).toHaveCount(instanceAvailable ? 1 : 0)
  const detection = page.getByRole('button', { name: '添加旋转目标检测流程', exact: true })
  await expect(detection).toHaveCount(detecting ? 1 : 0)
  const prompt = page.getByRole('button', { name: '添加地物分类分割流程', exact: true })
  await expect(prompt).toHaveCount(prompting ? 1 : 0)
  const continuation = page.getByRole('button', { name: '添加分区检测续算流程', exact: true })
  await expect(continuation).toHaveCount(detecting ? 1 : 0)
  if (resume && !detecting) {
    const type = { semantic_segment: '语义', instance_segment: '实例', prompt_segment: '地物分类' }[operator]
    await page.getByRole('button', { name: '添加' + type + '分割续算流程', exact: true }).click()
  } else await ({ prompt_segment: prompt, oriented_object_detect: resume ? continuation : detection, semantic_segment: semantic, instance_segment: instance, building_review: review })[operator].click()
  await expect(semantic).not.toBeVisible()
  await expect(instance).not.toBeVisible()
  await expect(primarySaveButton(page)).toBeEnabled()
  return { backend, catalog: prompting ? prompts : detecting ? detectors : catalog, source, polygons, checkpoint, directory, chosen: prompting ? sam : detecting ? vehicles : roofProfile }
}

async function nextSemanticNode(page, name) {
  const canvas = page.getByRole('region', { name: '工作流 DAG 画布', exact: true })
  await canvas.press('ArrowRight')
  await canvas.press('Enter')
  await expect(page.locator('.right-panel .panel-title')).toHaveText(name)
}

for (const operator of Object.keys(segmentationNodes)) {
  test(`AI Workflow selects a TIFF and model, saves, reopens and executes the ${operator} DAG`, async ({ page }) => {
    await checkSegmentationWorkflow(page, operator)
  })
}

test('AI Workflow saves and reopens detection with a ground window instead of fixed scale', async ({ page }) => {
  await checkSegmentationWorkflow(page, 'oriented_object_detect', true)
})

for (const part of [1, 2]) {
  test(`AI Workflow saves, reopens and executes detection partition ${part}`, async ({ page }) => {
    await checkSegmentationWorkflow(page, 'oriented_object_detect', true, part)
  })
}

for (const op of ['semantic_segment', 'prompt_segment', 'instance_segment']) {
  test('AI Workflow resumes ' + op + ' with a separate checkpoint', async ({ page }) => {
    await checkSegmentationWorkflow(page, op, false, 2)
  })
}

test('AI Workflow keeps the SAM 3 building instance target through save and reload', async ({ page }) => {
  await checkSegmentationWorkflow(page, 'prompt_segment', false, 0, true)
})

async function checkSegmentationWorkflow(page, operator, ground = false, part = 0, buildings = false) {
  const promptChoice = buildings ? '建筑（分栋）' : '道路'
  const resume = part > 1
  await page.setViewportSize({ width: 1900, height: 1040 })
  const { backend, catalog, source, polygons, checkpoint, directory, chosen } = await setupSemanticDesigner(page, { operator, resume })
  const review = operator === 'building_review'
  const detection = operator === 'oriented_object_detect'
  const prompt = operator === 'prompt_segment'
  const withCandidates = review || resume
  const previous = resume && !detection ? checkpoint : polygons
  const loader = resume && !detection ? '读取分割续算文件' : '读取候选面 GeoJSON'
  const vector = detection || review
  const multiple = detection || operator === 'instance_segment'
  const filename = detection ? 'vehicles.geojson' : review ? 'review.geojson' : 'buildings.tif'
  const selectResource = async label => {
    await page.getByRole('button', { name: '选择资源', exact: true }).click()
    const picker = page.locator('.workflow-resource-picker-dialog:visible')
    await expect(picker.locator('.picker-search input')).toBeFocused()
    if (label === 'results') {
      await picker.locator('.el-select__wrapper').click()
      await page.getByRole('option', { name: /遥感数据/ }).click()
    }
    await picker.getByText(label, { exact: true }).first().click()
    await picker.getByRole('button', { name: '确定', exact: true }).click()
    await expect(picker).not.toBeVisible()
  }
  await nextSemanticNode(page, '读取 RGB GeoTIFF')
  await selectResource(source.label)
  if (withCandidates) {
    await nextSemanticNode(page, loader)
    await selectResource(previous.label)
  }
  await nextSemanticNode(page, segmentationNodes[operator])
  const profile = page.locator('[data-param-name="model_profile_id"]')
  if (review) await expect(profile).toContainText('结果保留全部候选面')
  const hint = profile.getByText(/实例分割辅助通道/)
  if (operator === 'instance_segment') {
    await expect(hint).toContainText('独立的正整数编号，0 表示背景，-1 表示无数据')
  } else {
    await expect(hint).not.toBeVisible()
  }
  await profile.locator('.el-select__wrapper').click()
  if (detection) await expect(profile).toContainText('无法判断车头朝向')
  await expect(page.getByRole('option', { name: '建筑物轮廓' })).toHaveCount(detection || prompt ? 0 : 1)
  await expect(page.getByRole('option', { name: '待核验检测' })).toHaveCount(0)
  await expect(page.getByRole('option', { name: chosen.name })).toBeVisible()
  await expect(page.getByRole('option', { name: '建筑前景' })).toHaveCount(multiple || prompt ? 0 : 1)
  await expect(page.getByRole('option', { name: '车辆实例' })).toHaveCount(vector || prompt ? 0 : 1)
  await expect(page.getByRole('option', { name: '建筑分栋（待探测）' })).toHaveCount(0)
  await page.getByRole('option', { name: chosen.name }).click()
  const scale = page.locator('[data-param-name="scale"]')
  await scale.locator('.el-select__wrapper').click()
  await page.getByRole('option', { name: '2×', exact: true }).click()
  const groundField = page.locator('[data-param-name="window_m"] input')
  if (ground) {
    await groundField.fill('64')
    await groundField.blur()
    await expect(scale).toContainText('按地面范围自动选择')
    await groundField.fill('')
    await groundField.blur()
    await expect(scale).toContainText('2×')
    await groundField.fill('64')
    await groundField.blur()
  }
  const partCount = page.locator('[data-param-name="partition_count"] input')
  const partNumber = page.locator('[data-param-name="partition_index"] input')
  if (part) {
    await partCount.fill('3')
    await partCount.blur()
    await partNumber.fill('' + part)
    await partNumber.blur()
  }
  const multiView = page.locator('[data-param-name="multi_view"]')
  if (multiple) {
    await expect(multiView).toContainText(detection ? '各推理四个方向' : '2× 和 4×')
    await expect(multiView.getByRole('switch')).not.toBeChecked()
    await multiView.locator('.el-switch').click()
  } else {
    await expect(multiView).toHaveCount(0)
  }
  const threshold = page.locator('[data-param-name="threshold"] input')
  if (prompt) {
    await expect(threshold).toHaveCount(0)
    const target = page.locator('[data-param-name="target"]')
    await expect(target).toContainText('建筑')
    await target.locator('.el-select__wrapper').click()
    await expect(page.getByRole('option')).toHaveText(['建筑', '建筑（分栋）', '道路', '树木', '汽车'])
    await page.getByRole('option', { name: promptChoice, exact: true }).click()
    if (buildings) await expect(profile).toContainText('保留 SAM 3 的建筑分界')
  } else {
    await threshold.fill('0.6345')
    await threshold.blur()
  }
  await nextSemanticNode(page, vector ? '新建候选面 GeoJSON' : '新建分割 GeoTIFF')
  await selectResource('results')
  await page.locator('[data-param-name="target_name"] input').fill(filename)
  await primarySaveButton(page).click()
  const dialog = page.getByRole('dialog', { name: '保存工作流', exact: true })
  const timeout = dialog.getByRole('spinbutton')
  if (detection || prompt) {
    await expect(timeout).toHaveValue('300')
    await timeout.fill('1200')
    await timeout.blur()
  } else {
    await expect(timeout).toHaveCount(0)
  }
  await dialog.getByRole('textbox', { name: /工作流名称$/ }).fill(detection ? '九龙塘车辆检测' : '九龙塘建筑物识别')
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect.poll(() => backend.validationRequests).toBe(1)
  if (detection || prompt) expect(backend.creates[0].timeout).toBe(1200)
  else expect(backend.creates[0]).not.toHaveProperty('timeout')
  const tasks = backend.creates[0].content.workflow_definition.tasks
  expect(tasks).toHaveLength(withCandidates ? 4 : 3)
  const [load, segment, save] = [tasks[0], tasks.at(-2), tasks.at(-1)]
  if (withCandidates) expect(tasks[1].params).toEqual({ locator: previous.locator })
  expect(save.operator).toBe(vector ? 'candidate_save' : 'raster_save')
  expect(load.params).toEqual({ locator: source.locator })
  expect(segment.operator).toBe(operator)
  expect(segment.depends_on).toEqual(withCandidates ? [load.id, tasks[1].id] : [load.id])
  expect(segment.params).toEqual({ ...(multiple ? { multi_view: true } : {}), ...(part ? { partition_count: 3, partition_index: part } : {}), ...(withCandidates ? { [vector ? 'candidates' : 'previous']: { $ref: tasks[1].id, port: 'result' } } : {}), image: { $ref: load.id, port: 'result' }, model_profile_id: chosen.id, ...(ground ? { window_m: 64 } : { scale: 2 }), ...(prompt ? { target: buildings ? 'building_instances' : 'road' } : { threshold: 0.6345 }) })
  expect(save.depends_on).toEqual([segment.id])
  expect(save.params).toEqual({ [vector ? 'reviewed' : 'input_raster']: { $ref: segment.id, port: 'result' }, target_parent_locator: directory, target_name: filename, write_mode: 'create' })
  await page.reload()
  await expect(primarySaveButton(page)).toBeEnabled()
  await nextSemanticNode(page, '读取 RGB GeoTIFF')
  if (withCandidates) await nextSemanticNode(page, loader)
  await nextSemanticNode(page, segmentationNodes[operator])
  await expect(profile).toContainText(chosen.name)
  if (ground) {
    await expect(groundField).toHaveValue('64')
    await expect(scale).toContainText('按地面范围自动选择')
  } else await expect(scale).toContainText('2×')
  if (part) {
    await expect(partCount).toHaveValue('3')
    await expect(partNumber).toHaveValue('' + part)
    await partNumber.fill(resume ? '1' : '2')
    await partNumber.blur()
    await primaryExecuteButton(page).click()
    await expect(page.locator('[data-param-name="partition_index"] .el-form-item__error')).toContainText('仅从第 2 区起')
    expect(backend.executions).toHaveLength(0)
    await partNumber.fill('' + part)
    await partNumber.blur()
  }
  if (multiple) await expect(multiView.getByRole('switch')).toBeChecked()
  if (prompt) await expect(page.locator('[data-param-name="target"]')).toContainText(promptChoice)
  else await expect(threshold).toHaveValue('0.6345')
  await expect(page.locator('.workflow-output-target')).toContainText(filename)
  expect(JSON.stringify(backend.creates[0])).not.toContain(chosen.name)
  if (prompt) {
    await page.locator('[data-param-name="target"] .el-select__wrapper').click()
    await page.getByRole('option', { name: '树木', exact: true }).click()
  } else {
    await threshold.fill('1')
    await threshold.blur()
    await primaryExecuteButton(page).click()
    await expect(page.locator('[data-param-name="threshold"] .el-form-item__error')).toContainText('大于 0 且小于 1')
    await expect(primaryExecuteButton(page)).toBeDisabled()
    expect(backend.executions).toHaveLength(0)
    await threshold.fill('')
    await threshold.blur()
  }
  if (!prompt && !detection && operator !== 'semantic_segment') {
    catalog.profiles = [{ ...roofProfile, instance_markers: false, building_foreground: false }]
    await primaryExecuteButton(page).click()
    await expect(profile).toContainText('与当前算子不兼容')
    expect(backend.executions).toHaveLength(0)
    catalog.profiles = [chosen]
    await profile.getByText('刷新模型列表').click()
    await expect(profile).toContainText(chosen.name)
  }
  catalog.profiles = [{ ...roofProfile, id: 'other', name: '其他模型' }]
  await primaryExecuteButton(page).click()
  await expect(profile).toContainText('原模型已不可用')
  expect(backend.executions).toHaveLength(0)
  catalog.profiles = [chosen]
  await profile.getByText('刷新模型列表').click()
  await expect(profile).toContainText(chosen.name)
  await primaryExecuteButton(page).click()
  const execute = page.getByRole('dialog', { name: '执行工作流', exact: true })
  await execute.getByRole('button', { name: '执行', exact: true }).click()
  await expect.poll(() => backend.executions).toEqual([{ parameters: {} }])
  const updated = backend.updates.at(-1).payload.content.workflow_definition.tasks.at(-2)
  expect(updated.operator).toBe(operator)
  expect(updated.params).not.toHaveProperty('threshold')
  if (prompt) expect(updated.params.target).toBe('tree')
  if (multiple) expect(updated.params.multi_view).toBe(true)
}

test('AI Workflow handles empty and failed discovery without selecting a default model', async ({ page }) => {
  const { catalog } = await setupSemanticDesigner(page, { instanceAvailable: false })
  await nextSemanticNode(page, '读取 RGB GeoTIFF')
  await nextSemanticNode(page, '影像语义分割')
  const field = page.locator('[data-param-name="model_profile_id"]')
  for (const [profiles, message] of [
    [[], '当前租户没有可用的分割模型'],
    [null, '模型列表加载失败'],
    [[{ ...roofProfile, verified: false }], '模型能力尚未核验'],
    [[{ ...roofProfile, verified: 'true' }], '模型列表加载失败'],
    [[{ ...roofProfile, id: 'new', name: '新模型' }], '选择模型档案']
  ]) {
    catalog.profiles = profiles
    await field.getByText('刷新模型列表').click()
    await expect(field).toContainText(message)
  }
  await expect(field.locator('.el-select__wrapper')).toHaveText('选择模型档案')
  await field.locator('.el-select__wrapper').click()
  await expect(page.getByRole('option', { name: '新模型', exact: true })).toBeVisible()
})

test('AI Workflow keeps the selector empty when no verified model supplies markers', async ({ page }) => {
  const { catalog } = await setupSemanticDesigner(page, { operator: 'instance_segment' })
  await nextSemanticNode(page, '读取 RGB GeoTIFF')
  await nextSemanticNode(page, '影像实例分割')
  const field = page.locator('[data-param-name="model_profile_id"]')
  catalog.profiles = [{ ...roofProfile, instance_markers: false }]
  await field.getByText('刷新模型列表').click()
  await expect(field).toContainText('没有与当前算子兼容的模型档案')
  await expect(field.locator('.el-select__wrapper')).toHaveClass(/is-disabled/)
  await expect(field.getByRole('combobox')).toHaveCount(0)
})

test('AI Workflow does not request models without tenant label permission', async ({ page }) => {
  const { catalog } = await setupSemanticDesigner(page, { permitted: false })
  await nextSemanticNode(page, '读取 RGB GeoTIFF')
  await nextSemanticNode(page, '影像语义分割')
  await expect(page.locator('.right-panel')).toContainText('inference.model_label.read')
  expect(catalog.requests).toBe(0)
})

async function openSavedWorkflow(page) {
  await page.goto(`/workflow?action=edit&id=${SAVED_TASK_ID}`)
  await expect(page.getByRole('heading', { name: 'Saved workflow', exact: true })).toBeVisible()
  await expect(selectedEngine(page)).toContainText(ENGINE_A.name)
  await expect(primarySaveButton(page)).toBeEnabled()
}

async function openNewWorkflow(page) {
  await page.goto('/workflow?action=create')
  await expect(page.getByRole('heading', { name: '未命名工作流', exact: true })).toBeVisible()
  await expect(selectedEngine(page)).toContainText(ENGINE_A.name)
}

async function requestEngineSwitch(page, engine) {
  const select = page.locator('.engine-select .el-select__wrapper')
  await expect(select).toHaveCount(1)
  await select.click()
  await page.getByRole('option', { name: `${engine.name} ${engine.engine_type} 在线`, exact: true }).click()
  await expect(engineSwitchDialog(page)).toBeVisible()
}

async function addOperator(page, category, operator) {
  const categoryHeader = page.locator('.el-collapse-item__header').filter({ hasText: category })
  await expect(categoryHeader).toHaveCount(1)
  if (await categoryHeader.getAttribute('aria-expanded') !== 'true') await categoryHeader.click()
  const operatorItem = page.locator('.operator-item').filter({ hasText: operator })
  await expect(operatorItem).toHaveCount(1)
  await operatorItem.click()
  await expect(primarySaveButton(page)).toBeEnabled()
}

function selectedEngine(page) {
  return page.locator('.engine-select .el-select__placeholder')
}

function primarySaveButton(page) {
  return page.locator('.primary-actions').getByRole('button', { name: '保存', exact: true })
}

function primaryExecuteButton(page) {
  return page.locator('.primary-actions').getByRole('button', { name: '执行', exact: true })
}

async function configureThresholdOverride(dialog, value) {
  const field = dialog.locator('.parameter-field').filter({ hasText: '阈值' })
  await field.getByText('执行时指定', { exact: true }).click()
  const input = field.getByRole('spinbutton')
  await input.fill(String(value))
  return input
}

function engineSwitchDialog(page) {
  return page.getByRole('dialog', { name: '切换工作流引擎', exact: true })
}

function visibleDialogSurface(page) {
  return page.locator('.el-dialog.addp-dialog:visible')
}

test('restores a definition with unavailable contract and never submits execution', async ({ page }) => {
  const backend = await installMockBackend(page, { contractUnavailable: true })
  await openSavedWorkflow(page)
  await expect(page.getByRole('heading', { name: 'Saved workflow', exact: true })).toBeVisible()
  await expect(page.getByText('Review saved parameters', { exact: true })).toBeVisible()
  await expect(primarySaveButton(page)).toBeEnabled()
  await page.getByRole('button', { name: '执行', exact: true }).first().click()
  await expect(page.getByText('执行失败: Review saved parameters', { exact: true })).toBeVisible()
  await expect(page.locator('.el-dialog:visible')).toHaveCount(0)
  expect(backend.executions).toEqual([])
})

async function installMockBackend(page, {
  language = 'zh-cn',
  contractUnavailable = false,
  workflowEngines = [ENGINE_A, ENGINE_B],
  includeNestedCategories = false,
  includeMultiDistance = false,
  includeStructuredParameters = false,
  includeVectorTiles = false,
  includeExecutionDependency = false,
  validationErrors = [],
  deferValidation = false,
  deferUpdate = false,
  deferExecution = false,
  executionError = '',
  deferCreate = false,
  createError = '',
  deferGeneration = false,
  includeResourcePicker = false,
  resourcePickerConfig = {},
  resourceEngines = [RESOURCE_ENGINE],
  includeInputConnections = false,
  includeConnectedEdge = false,
  includeCrossingEdges = false,
  includeCollectionInputs = false,
  includeRasterResourceBatch = false,
  includeNamedOutputPorts = false,
  portType = 'number'
} = {}) {
  const updates = []
  const creates = []
  const executions = []
  const executionTaskIds = []
  const generationRequests = []
  let validationRequests = 0
  let releaseValidation = () => {}
  const validationGate = deferValidation
    ? new Promise(resolve => { releaseValidation = resolve })
    : null
  let releaseUpdate = () => {}
  const updateGate = deferUpdate
    ? new Promise(resolve => { releaseUpdate = resolve })
    : null
  let releaseExecution = () => {}
  const executionGate = deferExecution
    ? new Promise(resolve => { releaseExecution = resolve })
    : null
  let releaseCreate = () => {}
  const createGate = deferCreate
    ? new Promise(resolve => { releaseCreate = resolve })
    : null
  let releaseGeneration = () => {}
  const generationGate = deferGeneration
    ? new Promise(resolve => { releaseGeneration = resolve })
    : null
  const task = createSavedTask(
    includeResourcePicker,
    includeInputConnections,
    includeConnectedEdge,
    includeCrossingEdges,
    includeCollectionInputs
  )
  if (contractUnavailable) {
    delete task.execution_contract
    task.execution_contract_error = { error_code: 'execution_contract_unavailable', error: 'Review saved parameters' }
  }
  if (includeExecutionDependency) {
    task.content.workflow_definition.tasks.push({
      id: 'operator_a_2', operator: 'operator_a', params: { source: 'independent-source' }, depends_on: ['operator_a_1']
    })
  }
  const operatorAParameters = [
    { name: 'source', type: 'string', required: false, description: 'Source input' }
  ]
  if (includeStructuredParameters) {
    operatorAParameters.push(
      { name: 'texture_files', display_name: '贴图映射', type: 'object' },
      { name: 'include_layers', display_name: '图层列表', type: 'array' }
    )
    Object.assign(task.content.workflow_definition.tasks[0].params, {
      texture_files: { wall: 'textures/wall.png' }, include_layers: ['building', 'road']
    })
  }
  if (includeResourcePicker) {
    operatorAParameters.push({
      name: '数据源',
      type: 'string',
      required: false,
      description: '选择测试数据源',
      ui_type: 'resource_tree_picker',
      ui_config: {
        api_base_url: '/api/v1/meta',
        engine_families: ['tabular'],
        resource_binding: {
          mode: 'existing',
          locator_param: 'source_locator'
        },
        ...resourcePickerConfig
      }
    })
  }
  const operatorsByEngine = {
    [ENGINE_A.id]: [
      createOperator(
        'operator_a',
        'Operator A',
        'Category A',
        ENGINE_A.engine_type,
        operatorAParameters
      ),
      ...(includeInputConnections ? [createOperator(
        'operator_input',
        'Operator Input',
        'Category A',
        ENGINE_A.engine_type,
        includeCollectionInputs ? [{ name: 'input_rasters', type: 'array', item_type: 'raster', param_type: 'input', required: true }] : [
          { name: portType === 'raster' ? 'input_raster' : 'left_value', type: portType, param_type: 'input', required: true },
          { name: portType === 'raster' ? 'other_raster' : 'right_value', type: portType, param_type: 'input', required: true }
        ]
      )] : [])
    ],
    [ENGINE_B.id]: [createOperator('operator_b', 'Operator B', 'Category B', ENGINE_B.engine_type)]
  }

  operatorsByEngine[ENGINE_A.id][0].output_ports[0].type = portType

  if (includeNamedOutputPorts) {
    operatorsByEngine[ENGINE_A.id][0].output_ports = [
      { name: 'diagnostics', type: portType, is_default: false },
      { name: 'result', type: portType, is_default: true }
    ]
    operatorsByEngine[ENGINE_A.id][1].public_parameters.push({ name: 'note', type: 'string' })
    task.content.workflow_definition.tasks[1].params = {
      left_value: { $ref: 'operator_a_1' },
      right_value: { $ref: 'operator_a_1', port: 'diagnostics' }, note: 'initial'
    }
  }

  if (includeMultiDistance) {
    const multi = operatorsByEngine[ENGINE_A.id][0]
    multi.name = multi.id = 'batch_buffer'
    multi.display_name = '多距缓冲'
    multi.public_parameters = [
      { name: 'input_gdf', type: 'object', param_type: 'input', required: true },
      { name: 'distances', type: 'array', item_type: 'float', param_type: 'param', required: true },
      { name: 'resolution', type: 'integer', param_type: 'param', required: false, default: 16 }
    ]
    const sink = operatorsByEngine[ENGINE_A.id][1]
    sink.public_parameters = [{ name: 'input_df', type: 'object', param_type: 'input', required: true }]
    task.content.workflow_definition.tasks[0].operator = 'batch_buffer'
    task.content.workflow_definition.tasks[0].params = {
      input_gdf: { type: 'FeatureCollection', features: [] }, distances: [100, 300], resolution: 16
    }
    task.content.workflow_definition.tasks[1].params = { input_df: { $ref: 'operator_a_1' } }
  }

  if (includeVectorTiles) {
    const operator = operatorsByEngine[ENGINE_A.id][0]
    operator.id = operator.name = 'vector_to_pmtiles'
    operator.display_name = '矢量切片'
    operator.category = '成果生成'
    operator.category_path = ['矢量处理', '成果生成']
    operator.public_parameters = [
      { name: 'attributes', display_name: '保留属性', type: 'array', default: [] },
      { name: 'write_mode', type: 'string', required: true, default: 'create', enum: ['create', 'replace'] },
      { name: 'min_zoom', display_name: '最小层级', type: 'integer' },
      { name: 'max_zoom', display_name: '最大层级', type: 'integer' },
      { name: 'layer_name', display_name: '输出图层', type: 'string' }
    ]
    Object.assign(task.content.workflow_definition.tasks[0], { operator: 'vector_to_pmtiles', params: {
      locator: 'addp://engine/7/path/source/parks.geojson?type=object&item_id=701',
      target_parent_locator: 'addp://engine/7/path/results?type=bucket', target_name: 'parks.pmtiles', write_mode: 'create',
      min_zoom: 0, max_zoom: 2, layer_name: 'parks', attributes: []
    } })
  }

  if (includeNestedCategories) {
    operatorsByEngine[ENGINE_A.id][0].category_path = ['通用处理', '数据读写']
    operatorsByEngine[ENGINE_A.id][0].category = '数据读写'
    const vectorGroups = [
      ["几何构造", [["buffer", "缓冲区分析"], ["centroid", "计算质心"], ["convex_hull", "凸包"], ["envelope", "外包矩形"], ["voronoi", "泰森多边形"], ["batch_buffer", "多距缓冲"]]],
      ["几何整理", [["simplify", "简化几何"], ["dissolve", "融合几何"], ["check_geometry", "几何检查"], ["repair_geometry", "几何修复"], ["snap_geometry", "参考吸附"]]],
      ["拓扑检查", [["check_polygon_overlap", "面叠检查"], ["check_polygon_gap", "面缝检查"], ["check_dangling_points", "悬点检查"], ["check_line_proximity", "近接检查"], ["check_line_overlap", "线叠检查"], ["check_line_self_overlap", "线内自叠"], ["check_line_intersection", "线交检查"], ["check_line_self_intersection", "线内自交"]]],
      ["线网处理", [["polygonize", "拓扑构面"], ["split_line_intersections", "交点打断"], ["group_line_components", "连通分组"], ["merge_line_chains", "链路合并"], ["normalize_line_network", "重合规整"]]],
    ]
    operatorsByEngine[ENGINE_A.id].push(
      ...vectorGroups.flatMap(([group, operators]) => operators.map(([id, label]) => ({
        ...createOperator(id, label, group, ENGINE_A.engine_type), category_path: ['矢量处理', group],
        output_ports: [{ name: 'default', type: 'geodataframe', is_default: true }]
      }))),
      { ...createOperator('raster_leaf', 'Raster Leaf', '数据读写', ENGINE_A.engine_type), category_path: ['栅格处理', '数据读写'] },
      { ...createOperator('field_leaf', 'Field Leaf', '字段处理', ENGINE_A.engine_type), category_path: ['通用处理', '字段处理'] },
      { ...createOperator('raster_math', 'Raster Math', '基础计算', ENGINE_A.engine_type), category_path: ['栅格处理', '基础计算'] }
    )
  }

  if (includeRasterResourceBatch) {
    resourceEngines = RASTER_ENGINES
    const load = operatorsByEngine[ENGINE_A.id][0]
    load.name = load.id = 'raster_load'
    load.display_name = '加载栅格'
    load.public_parameters = [{
      name: '数据源', type: 'ui', ui_type: 'resource_tree_picker',
      ui_config: {
        engine_families: ['object'], engine_types: ['minio'], storage_operation: 'read',
        selectable_node_types: ['object', 'file'], file_formats: ['tiff'],
        resource_binding: { mode: 'existing', locator_param: 'source_locator' }
      }
    }, { name: 'source_locator', type: 'string', param_type: 'resource', required: true }]
    const mosaic = operatorsByEngine[ENGINE_A.id][1]
    mosaic.name = mosaic.id = 'raster_mosaic'
    task.content.workflow_definition.tasks.forEach(node => {
      node.operator = node.operator === 'operator_a' ? 'raster_load' : 'raster_mosaic'
      if (node.operator === 'raster_load') node.params = { source_locator: RASTER_RESOURCES[0].locator }
    })
  }

  await page.addInitScript(lang => localStorage.setItem('addp-lang', lang), language)
  await page.route('**/api/v1/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const method = request.method()

    if (path === '/api/v1/system/refresh') {
      return fulfillJSON(route, { access_token: 'develop-e2e-token', expires_in: 3600 })
    }
    if (path === '/api/v1/system/users/me') {
      return fulfillJSON(route, { id: 1, username: 'develop-e2e' })
    }
    if (path === '/api/v1/system/auth/context') return fulfillJSON(route, developAuthContext)
    if (path === '/api/v1/develop/workflow-engines') {
      return fulfillJSON(route, workflowEngines)
    }
    if (path === '/api/v1/meta/engines') {
      return fulfillJSON(route, resourceEngines)
    }
    if (includeRasterResourceBatch && path.startsWith('/api/v1/meta/resource-tree/')) {
      const engineId = Number(path.split('/')[5])
      if (path.endsWith('/search')) {
        return fulfillJSON(route, { results: [...RASTER_RESOURCES, UNSUPPORTED_RASTER_RESOURCE].filter(node => node.locator.includes(`/engine/${engineId}/`) && node.label.includes(url.searchParams.get('q'))) })
      }
      const locator = `addp://engine/${engineId}/path/rasters?type=bucket`
      return fulfillJSON(route, {
        id: locator, locator, label: `rasters-${engineId}`, type: 'bucket', hasChildren: true,
        children: [
          ...RASTER_RESOURCES.filter(node => node.locator.includes(`/engine/${engineId}/`)),
          ...[UNSUPPORTED_RASTER_RESOURCE].filter(node => node.locator.includes(`/engine/${engineId}/`)),
          rasterResource(engineId, 'notes.txt', engineId * 1000),
          rasterResource(engineId, 'directory-whole', engineId * 1000 + 1, 'directory')
        ]
      })
    }
    if (path === `/api/v1/meta/resource-tree/${RESOURCE_ENGINE.id}`) {
      return fulfillJSON(route, {
        id: `addp://engine/${RESOURCE_ENGINE.id}/path?type=database`,
        locator: `addp://engine/${RESOURCE_ENGINE.id}/path?type=database`,
        label: RESOURCE_ENGINE.name,
        type: 'database',
        children: [{
          id: `addp://engine/${RESOURCE_ENGINE.id}/path/public?type=schema`,
          locator: `addp://engine/${RESOURCE_ENGINE.id}/path/public?type=schema`,
          label: 'public',
          type: 'schema',
          children: [{
            id: RESOURCE_LOCATOR,
            locator: RESOURCE_LOCATOR,
            label: 'roads',
            type: 'table',
            children: []
          }]
        }]
      })
    }
    if (path === `/api/v1/meta/resource-tree/${RESOURCE_ENGINE.id}/node`) {
      const locator = url.searchParams.get('locator')
      if (locator === `addp://engine/${RESOURCE_ENGINE.id}/path?type=database`) {
        return fulfillJSON(route, {
          id: locator,
          locator,
          label: RESOURCE_ENGINE.name,
          type: 'database',
          children: [{
            id: `addp://engine/${RESOURCE_ENGINE.id}/path/public?type=schema`,
            locator: `addp://engine/${RESOURCE_ENGINE.id}/path/public?type=schema`,
            label: 'public',
            type: 'schema',
            hasChildren: true,
            children: []
          }]
        })
      }
      if (locator === `addp://engine/${RESOURCE_ENGINE.id}/path/public?type=schema`) {
        return fulfillJSON(route, {
          id: locator,
          locator,
          label: 'public',
          type: 'schema',
          children: [{
            id: RESOURCE_LOCATOR,
            locator: RESOURCE_LOCATOR,
            label: 'roads',
            type: 'table',
            hasChildren: false,
            children: []
          }]
        })
      }
      return fulfillJSON(route, {})
    }
    if (path === `/api/v1/meta/resource-tree/${RESOURCE_ENGINE.id}/ancestors`) {
      return fulfillJSON(route, {
        engine_id: RESOURCE_ENGINE.id,
        target_locator: RESOURCE_LOCATOR,
        target_kind: 'item',
        ancestors: [
          {
            id: `addp://engine/${RESOURCE_ENGINE.id}/path?type=database`,
            locator: `addp://engine/${RESOURCE_ENGINE.id}/path?type=database`,
            label: RESOURCE_ENGINE.name,
            type: 'database'
          },
          {
            id: `addp://engine/${RESOURCE_ENGINE.id}/path/public?type=schema`,
            locator: `addp://engine/${RESOURCE_ENGINE.id}/path/public?type=schema`,
            label: 'public',
            type: 'schema'
          },
          {
            id: RESOURCE_LOCATOR,
            locator: RESOURCE_LOCATOR,
            label: 'roads',
            type: 'table'
          }
        ]
      })
    }
    const operatorMatch = path.match(/^\/api\/v1\/develop\/workflow-engines\/(\d+)\/operators$/)
    if (operatorMatch) {
      return fulfillJSON(route, { operators: operatorsByEngine[Number(operatorMatch[1])] || [] })
    }
    if (path === '/api/v1/develop/workflow-validations' && method === 'POST') {
      validationRequests += 1
      if (validationGate) await validationGate
      return fulfillJSON(route, {
        valid: validationErrors.length === 0,
        errors: validationErrors,
        warnings: []
      })
    }
    if (path === '/api/v1/copilot/workflow/generate' && method === 'POST') {
      generationRequests.push(request.postDataJSON())
      if (generationGate) await generationGate
      return fulfillJSON(route, {
        status: 'success',
        workflow: {
          tasks: [{
            id: 'generated_operator_1',
            operator: 'operator_a',
            params: {},
            depends_on: []
          }]
        }
      })
    }
    if (path === `/api/v1/develop/task-definitions/${SAVED_TASK_ID}` && method === 'GET') {
      return fulfillJSON(route, task)
    }
    if (path === '/api/v1/develop/task-definitions/99' && method === 'GET') {
      return fulfillJSON(route, {
        ...creates[creates.length - 1],
        id: 99,
        execution_contract: createExecutionContract()
      })
    }
    if (path === `/api/v1/develop/task-definitions/${SAVED_TASK_ID}` && method === 'PUT') {
      const payload = request.postDataJSON()
      updates.push({ id: SAVED_TASK_ID, payload })
      if (updateGate) await updateGate
      if (includeCollectionInputs || includeStructuredParameters || includeExecutionDependency || includeVectorTiles || includeNamedOutputPorts || includeMultiDistance) Object.assign(task, payload)
      task.version = payload.version + 1
      return fulfillJSON(route, { ...task, ...payload, id: SAVED_TASK_ID, version: task.version })
    }
    const executionMatch = path.match(/^\/api\/v1\/develop\/task-definitions\/(\d+)\/execute$/)
    if (executionMatch && method === 'POST') {
      executionTaskIds.push(Number(executionMatch[1]))
      executions.push(request.postDataJSON())
      if (executionGate) await executionGate
      if (executionError) {
        return fulfillJSON(route, { error: executionError }, 500)
      }
      return fulfillJSON(route, { execution_id: 777 })
    }
    if (path === '/api/v1/develop/task-definitions' && method === 'POST') {
      const payload = request.postDataJSON()
      creates.push(payload)
      if (createGate) await createGate
      if (createError) {
        return fulfillJSON(route, { error: createError }, 500)
      }
      return fulfillJSON(route, { ...payload, id: 99 })
    }

    return fulfillJSON(route, {})
  })

  return {
    updates,
    creates,
    executions,
    executionTaskIds,
    generationRequests,
    releaseValidation,
    releaseUpdate,
    releaseExecution,
    releaseCreate,
    releaseGeneration,
    get validationRequests() {
      return validationRequests
    }
  }
}

function createSavedTask(
  includeResourcePicker = false,
  includeInputConnections = false,
  includeConnectedEdge = false,
  includeCrossingEdges = false,
  includeCollectionInputs = false
) {
  const tasks = [{
    id: 'operator_a_1',
    operator: 'operator_a',
    params: includeResourcePicker
      ? { source: 'manual-source', source_locator: RESOURCE_LOCATOR }
      : {},
    depends_on: []
  }]
  if (includeCrossingEdges) {
    tasks.push({
      id: 'operator_a_2',
      operator: 'operator_a',
      params: {},
      depends_on: []
    })
  }
  if (includeInputConnections) {
    tasks.push({
      id: 'operator_input_1',
      operator: 'operator_input',
      params: includeCrossingEdges
        ? {
            left_value: { $ref: 'operator_a_2' },
            right_value: { $ref: 'operator_a_1' }
          }
        : includeConnectedEdge
        ? { left_value: { $ref: 'operator_a_1' } }
        : {},
      depends_on: includeCrossingEdges
        ? ['operator_a_1', 'operator_a_2']
        : includeConnectedEdge ? ['operator_a_1'] : []
    })
  }
  if (includeCollectionInputs) {
    tasks.push(...[2,3].map(index => ({ id: `operator_a_${index}`, operator: 'operator_a', params: {}, depends_on: [] })))
    const target = tasks.find(task => task.id === 'operator_input_1')
    target.params = { input_rasters: [3,1,2].map(index => ({ $ref: `operator_a_${index}` })) }
    target.depends_on = ['operator_a_1','operator_a_2','operator_a_3']
  }
  return {
    id: SAVED_TASK_ID,
    version: 7,
    name: 'Saved workflow',
    display_name: 'Saved workflow',
    description: '',
    dev_type: 'workflow',
    content: {
      workflow_definition: {
        tasks
      },
      inputs: {}
    },
    execution_config: {
      type: 'workflow',
      engine_id: ENGINE_A.id
    },
    execution_contract: createExecutionContract(),
    editor_layout: {
      nodes: {
        operator_a_1: includeCrossingEdges ? { x: 250, y: 80 } : { x: 260, y: 180 },
        ...(includeCrossingEdges ? { operator_a_2: { x: 330, y: 520 } } : {}),
        ...(includeCollectionInputs ? {
          operator_a_1: { x: 200, y: 60 }, operator_a_2: { x: 200, y: 180 }, operator_a_3: { x: 200, y: 300 }
        } : {}),
        ...(includeInputConnections
          ? {
              operator_input_1: includeCrossingEdges
                ? { x: 720, y: 300 }
                : { x: includeConnectedEdge ? 650 : 520, y: 180 }
            }
          : {})
      },
      viewport: { zoom: 1, translate_x: 0, translate_y: 0 }
    }
  }
}

function createExecutionContract() {
  return {
    input_schema: {
      type: 'object',
      title: '执行参数',
      properties: {
        threshold: {
          type: 'integer',
          title: '阈值',
          description: '本次执行使用的阈值'
        }
      },
      additionalProperties: false
    },
    input_defaults: { threshold: 5 },
    input_ui_schema: { threshold: { order: 0 } },
    output_schema: { type: 'object', properties: {}, additionalProperties: false }
  }
}

function createOperator(name, displayName, category, engineType, publicParameters = []) {
  return {
    id: name,
    name,
    display_name: displayName,
    engine_type: engineType,
    category,
    category_path: [category],
    description: `${displayName} description`,
    execution_modes: ['workflow'],
    parameters: [],
    public_parameters: publicParameters,
    output_ports: [{ name: 'default', type: 'number', is_default: true }]
  }
}

async function fulfillJSON(route, body, status = 200) {
  await route.fulfill({
    status,
    contentType: 'application/json',
    body: JSON.stringify(body)
  })
}

async function requiredBoundingBox(locator) {
  const box = await locator.boundingBox()
  expect(box).not.toBeNull()
  return box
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
  const box = await requiredBoundingBox(dialog)
  const viewport = page.viewportSize()
  expect(viewport).not.toBeNull()
  expect(box.x).toBeGreaterThanOrEqual(12)
  expect(box.y).toBeGreaterThanOrEqual(0)
  expect(box.x + box.width).toBeLessThanOrEqual(viewport.width - 12)
  expect(box.y + box.height).toBeLessThanOrEqual(viewport.height)
  expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)).toBe(false)
}

test('workflow editor uses shared protection and clears it after saving', async ({ page }) => {
  await installMockBackend(page)
  await openSavedWorkflow(page)
  await page.locator('#workflow-dag-container').evaluate(el => {
    const graph = el.__vueParentComponent.setupState.graph
    const node = graph.getNodes()[0]
    graph.updateItem(node, { x: node.getModel().x + 70 })
    graph.emit('node:dragend', { item: node })
  })
  await page.locator('.workflow-editor-page').evaluate(el => { void el.__vueParentComponent.proxy.$router.push('/tasks') })
  const dialog = page.getByRole('dialog', { name: '有未保存的修改', exact: true })
  await dialog.getByRole('button', { name: '继续编辑' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page).toHaveURL(/\/workflow\?action=edit&id=42$/)
  await primarySaveButton(page).click()
  await expect(page.locator('.el-message').filter({ hasText: '保存成功' })).toBeVisible()
  await page.locator('.workflow-editor-page').evaluate(el => { void el.__vueParentComponent.proxy.$router.push('/tasks') })
  await expect(page).toHaveURL(/\/tasks$/)
  await expect(dialog).toHaveCount(0)
})

test('workflow viewport belongs to the current tenant user and never dirties the shared layout', async ({ page }) => {
  await installMockBackend(page)
  let userID = '31'
  let tenantID = '1'
  await page.route('**/api/v1/system/auth/context', route => {
    const auth = structuredClone(developAuthContext)
    auth.principal = { type: 'user', id: userID }
    auth.context.tenant_id = tenantID
    auth.authorization.role_assignments[0].scope.tenant_id = tenantID
    return fulfillJSON(route, auth)
  })
  await openSavedWorkflow(page)
  const canvas = page.locator('#workflow-dag-container')
  const zoom = page.locator('.zoom-value')
  await expect(zoom).toHaveText('100%')
  await canvas.evaluate(el => {
    const graph = el.__vueParentComponent.setupState.graph
    graph.zoomTo(0.8)
    graph.translate(10, 20)
    graph.emit('canvas:dragend', {})
  })
  await page.locator('.workflow-editor-page').evaluate(el => { void el.__vueParentComponent.proxy.$router.push('/tasks') })
  await expect(page).toHaveURL(/\/tasks$/)
  await expect(page.getByRole('dialog', { name: '有未保存的修改', exact: true })).toHaveCount(0)

  userID = '33'
  await openSavedWorkflow(page)
  await expect(zoom).toHaveText('100%')
  await page.getByRole('button', { name: '放大', exact: true }).click()
  await expect(zoom).toHaveText('110%')

  userID = '31'
  tenantID = '2'
  await openSavedWorkflow(page)
  await expect(zoom).toHaveText('100%')
  tenantID = '1'
  await openSavedWorkflow(page)
  await expect(zoom).toHaveText('80%')
  const offset = await canvas.evaluate(el => el.__vueParentComponent.setupState.graph.get('group').getMatrix().slice(6, 8))
  expect(offset).toEqual([10, 20])
  await page.locator('.workflow-editor-page').evaluate(el => {
    void el.__vueParentComponent.proxy.$router.push('/workflow?action=create')
  })
  await expect(page).toHaveURL(/\/workflow\?action=create$/)
  await expect(zoom).toHaveText('100%')
  userID = '33'
  await openSavedWorkflow(page)
  await expect(zoom).toHaveText('110%')
})

test('workflow canvas themes refresh all shapes and cached interaction states without editing the workflow', async ({ page }) => {
  const backend = await installMockBackend(page, { includeInputConnections: true, includeConnectedEdge: true })
  await openSavedWorkflow(page)
  const editor = page.locator('#workflow-dag-container'), canvas = editor.locator('canvas')
  await page.getByRole('button', { name: '自动布局', exact: true }).click()
  await expect(page.getByRole('button', { name: '撤销', exact: true })).toBeEnabled()
  const originalCanvas = await canvas.elementHandle()
  await editor.evaluate(element => {
    const state = element.__vueParentComponent.setupState
    state.selectItem(state.graph.getNodes()[1])
    state.graph.setItemState(state.graph.getNodes()[0], 'invalid', true)
    state.graph.setItemState(state.graph.getEdges()[0], 'hover', true)
  })
  const snapshot = () => editor.evaluate(element => {
    const state = element.__vueParentComponent.setupState, graph = state.graph
    return { workflow: state.buildWorkflowFromGraph(), matrix: graph.get('group').getMatrix(),
      nodes: graph.getNodes().map(node => ({ id: node.getID(), x: node.getModel().x, y: node.getModel().y, states: node.getStates() })),
      edges: graph.getEdges().map(edge => edge.getStates()), selected: state.selectedItem.getID(), canUndo: state.canUndo }
  })
  const before = await snapshot()
  for (const [index, theme] of ['light', 'dark', 'blue', 'purple'].entries()) {
    await page.evaluate(({ theme, index }) => {
      document.documentElement.className = theme === 'light' ? '' : `dark ${theme === 'dark' ? '' : theme}`
      document.documentElement.style.setProperty('--el-color-primary', ['#13579b', '#2468ac', '#3579bd', '#468ace'][index])
      document.documentElement.style.setProperty('--el-color-danger', ['#a12345', '#b23456', '#c34567', '#d45678'][index])
    }, { theme, index })
    await expect.poll(() => editor.evaluate(element => {
      const graph = element.__vueParentComponent.setupState.graph, style = getComputedStyle(element)
      const color = name => style.getPropertyValue(name).trim()
      return graph.getNodes().every(node => {
        const group = node.getContainer(), shape = name => group.find(shape => shape.get('name') === name)
        return shape('workflow-node-card').attr('fill') === color('--addp-bg-primary') &&
          shape('workflow-node-card').attr('stroke') === color(node.hasState('invalid') ? '--el-color-danger' : node.hasState('selected') ? '--el-color-primary' : '--addp-border-color') &&
          shape('workflow-node-title').attr('fill') === color('--addp-text-primary') &&
          shape('workflow-node-divider').attr('stroke') === color('--addp-border-color') &&
          group.findAll(shape => /^(input|output)-port-/.test(shape.get('name'))).every(port => port.attr('fill') === color('--addp-bg-primary') && port.attr('stroke') === color(port.get('name').startsWith('input') ? '--el-color-success' : '--el-color-primary'))
      }) && graph.getEdges().every(edge => edge.getKeyShape().attr('stroke') === color(edge.hasState('hover') || edge.hasState('selected') ? '--el-color-primary' : '--addp-text-tertiary') &&
        edge.getContainer().find(shape => shape.get('name') === 'workflow-edge-casing').attr('stroke') === color('--addp-bg-secondary'))
    })).toBe(true)
    expect(await snapshot()).toEqual(before)
    expect(await canvas.evaluate((element, original) => element === original, originalCanvas)).toBe(true)
  }
  for (const action of ['撤销', '重做']) {
    await page.getByRole('button', { name: action, exact: true }).click()
    await expect.poll(() => editor.evaluate(element => {
      const graph = element.__vueParentComponent.setupState.graph, style = getComputedStyle(element)
      return graph.getEdges().every(edge => edge.getKeyShape().attr('stroke') === style.getPropertyValue('--addp-text-tertiary').trim())
    })).toBe(true)
  }
  expect(backend.updates).toEqual([])
  await primarySaveButton(page).click()
  await expect.poll(() => backend.updates.length).toBe(1)
  expect(backend.updates[0].payload.content.workflow_definition).toEqual(before.workflow)
})

test('workflow editor version review shows dependency and parameter changes', async ({ page }) => {
  await installMockBackend(page)
  await openSavedWorkflow(page)
  const base = '**/api/v1/develop/task-definitions/' + SAVED_TASK_ID
  const draft = n => ({ id: SAVED_TASK_ID, content: { workflow_definition: { tasks: [
    { id: 'source', params: {} }, { id: 'output', params: { radius: n }, depends_on: n === 10 ? ['source'] : [] }
  ] } } })
  await page.route(base, route => route.fulfill({ json: draft(20) }))
  await page.route(base + '/releases', route => route.fulfill({ json: { data: [{ action: 'offline', number: 3 }] } }))
  await page.route(base + '/revisions?*', route => route.fulfill({ json: { data: [{ revision_number: 2 }], total: 1 } }))
  await page.route(base + '/revisions/2', route => route.fulfill({ json: { revision_number: 2, draft: draft(10) } }))
  await page.getByRole('button', { name: '版本对照' }).click()
  const drawer = page.locator('.el-drawer')
  await expect(drawer).toContainText('暂无线上版本')
  await drawer.getByRole('button', { name: '最近提交 · V2' }).click()
  await expect(drawer.locator('.comparison')).toContainText('source → output')
  await expect(drawer.locator('.params')).toContainText('radius · 10 → 20')
})

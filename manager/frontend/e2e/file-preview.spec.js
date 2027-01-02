import { expect, test } from '@playwright/test'
import { managerAuthContext } from './managerAuthContext.js'

test('PDF page cache preserves rendered pages without Canvas readback warnings', async ({ page }) => {
  const diagnostics = []
  page.on('console', message => {
    if (['warning', 'error'].includes(message.type())) {
      diagnostics.push({ type: message.type(), text: message.text(), location: message.location() })
    }
  })
  page.on('pageerror', error => diagnostics.push({ type: 'pageerror', text: error.message }))

  await page.addInitScript(() => {
    localStorage.setItem('addp-lang', 'zh-cn')
    // Keep the real shared component and Chromium canvas; only PDF.js document IO is a fixture.
    window.pdfFixtureRenders = []
    window.pdfjsLib = {
      getDocument: () => ({
        destroy: async () => {},
        promise: Promise.resolve({
          numPages: 3,
          destroy: async () => {},
          getPage: async number => ({
            getViewport: ({ scale }) => ({ width: 240 * scale, height: 160 * scale }),
            render: ({ canvasContext }) => ({
              promise: Promise.resolve().then(() => {
                window.pdfFixtureRenders.push(number)
                canvasContext.fillStyle = ['#aa1100', '#00aa11', '#1100aa'][number - 1]
                canvasContext.fillRect(0, 0, canvasContext.canvas.width, canvasContext.canvas.height)
              })
            })
          })
        })
      })
    }
  })
  const locator = await installBackend(page, 'pdf', {
    kind: 'pdf', frontend_renderer: 'pdf', preview_material: 'url', url: '/fixture/cache.pdf'
  })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const preview = page.locator('.pdf-preview')
  const canvas = preview.locator('canvas')
  const input = preview.locator('.page-info input')
  const buttons = preview.locator('.toolbar-left .el-button-group .el-button')
  await expect(preview.locator('.page-info')).toContainText('/ 3')
  await expect(canvas).toBeVisible()
  await page.setViewportSize({ width: 1280, height: 600 })
  await expect(preview.locator('.pdf-container')).toBeInViewport({ ratio: 1 })
  await expect.poll(() => page.evaluate(() => window.pdfFixtureRenders)).toEqual([1])
  const first = await canvas.evaluate(element => element.toDataURL())

  await buttons.nth(1).click()
  await expect(input).toHaveValue('2')
  await expect.poll(() => page.evaluate(() => window.pdfFixtureRenders)).toEqual([1, 2])
  const second = await canvas.evaluate(element => element.toDataURL())
  expect(second).not.toBe(first)
  await buttons.nth(1).click()
  await expect(input).toHaveValue('3')
  await expect.poll(() => page.evaluate(() => window.pdfFixtureRenders)).toEqual([1, 2, 3])
  const third = await canvas.evaluate(element => element.toDataURL())
  expect(third).not.toBe(second)
  expect(third).not.toBe(first)

  await buttons.nth(0).click()
  await expect(input).toHaveValue('2')
  await expect.poll(() => canvas.evaluate(element => element.toDataURL())).toBe(second)
  await buttons.nth(0).click()
  await expect(input).toHaveValue('1')
  await expect.poll(() => canvas.evaluate(element => element.toDataURL())).toBe(first)
  expect(await page.evaluate(() => window.pdfFixtureRenders)).toEqual([1, 2, 3])
  expect(diagnostics).toEqual([])
})

for (const kind of ['text', 'json', 'geojson']) {
  test(`${kind} uses available height and keeps long content scrollable`, async ({ page }) => {
    const values = Array.from({ length: 200 }, (_, index) => index)
    const geojson = { type: 'Feature', geometry: { type: 'Point', coordinates: [110, 25] }, properties: { values } }
    const content = kind === 'geojson'
      ? { kind, geojson, metadata: { source_crs: 'EPSG:4326' } }
      : { kind, text: JSON.stringify(values, null, 2) }
    const file = await installBackend(page, kind, content)
    await page.setViewportSize({ width: 1440, height: 1440 })
    await page.goto(`/data-explorer?locator=${encodeURIComponent(file)}`)
    const text = page.locator('.preview-content pre')
    await expect(text).toContainText('199')
    if (kind === 'geojson') {
      const map = page.locator('.geojson-preview .map-container')
      await expect(map).toBeVisible()
      expect((await map.boundingBox()).height).toBeGreaterThan(700)
      await page.locator('.geojson-preview .el-switch').click()
      await expect(map).toHaveCount(0)
    }
    for (const height of [1440, 600]) {
      await page.setViewportSize({ width: 1440, height })
      await expect.poll(() => text.evaluate(el => {
        const panel = el.closest('.preview-content')
        el.scrollTop = el.scrollHeight
        return el.scrollTop > 0 && Math.abs(el.getBoundingClientRect().bottom - panel.getBoundingClientRect().bottom) <= 1
      })).toBe(true)
    }
  })
}

test('GIM shows the authorized inventory separately from the project summary', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  const rows = [{ id: '0000000000000001', kind: 'tower', label: 'N27', parameter: '36', measure: '42' },
    ...Array.from({ length: 24 }, (_, i) => ({ id: String(i + 2).padStart(16, '0'), kind: 'wire', label: i ? 'A' : 'B', parameter: '', measure: '100' }))]
  const attributes = [{ key: 'format_info', value: { gim: { node_count: 41, edge_count: 40, missing_child_count: 1 } } }]
  const locator = await installBackend(page, 'gim', null, {
    preview_type: 'model_3d', data: { mode: 'model_3d', preview_kind: 'gim_inventory', item_meta: { attributes }, rows }
  })
  await page.goto('/data-explorer?locator=' + encodeURIComponent(locator))
  const panel = page.getByRole('region', { name: '输电线路工程' })
  await expect(panel.getByText('41 个工程节点 · 40 条父子关系')).toBeVisible()
  await expect(panel.getByText(/1 条子节点引用缺失/)).toBeVisible()
  await expect(panel.getByText('N27')).toBeVisible()
  await panel.getByText('线记录 (24)').click()
  await expect(panel.getByText('N27')).toHaveCount(0)
  await panel.locator('.btn-next').click()
  await expect(panel.getByText('0000000000000025')).toBeVisible()
  await panel.getByPlaceholder('搜索编号或属性').fill('B')
  await expect(panel.getByText('0000000000000002')).toBeVisible()
  await expect(panel.getByText('—', { exact: true })).toBeVisible()
})

async function installBackend(page, format, content, preview, engineType = 'nfs') {
  const itemType = engineType === 'minio' ? 'object' : 'file'
  const parentType = engineType === 'minio' ? 'bucket' : 'directory'
  const name = `cache.${format}`
  const locator = `addp://engine/2/path/example/${name}?type=${itemType}&item_id=8`
  const plugin = format === 'geojson' ? 'map' : format
  const rootLocator = 'addp://engine/2/path/?type=root&node_id=20'
  const directoryLocator = `addp://engine/2/path/example?type=${parentType}&node_id=21`
  const root = { id: rootLocator, locator: rootLocator, label: 'File preview fixture', type: 'root', hasChildren: true, loaded: true }
  const item = { id: locator, locator, label: name, type: itemType, path: `example/${name}`, hasChildren: false,
    metadata: { item_id: 8, data_type: format === 'gim' ? 'model_3d' : 'document', format } }
  const directory = { id: directoryLocator, locator: directoryLocator, label: 'example', type: parentType,
    path: 'example', hasChildren: true, loaded: true, children: [item] }
  await page.route('**/plugins/manifest.json', route => json(route, { scripts: preview ? [] : [`/plugins/${plugin}-preview.js`] }))
  await page.route('**/api/v1/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/system/refresh')) return json(route, { access_token: 'file-preview-e2e-token', expires_in: 3600 })
    if (path.endsWith('/system/users/me')) return json(route, { id: '1', display_name: 'file-preview-e2e', local_account: { username: 'file-preview-e2e' } })
    if (path.endsWith('/system/auth/context')) return json(route, managerAuthContext)
    if (path.endsWith('/manager/engines')) return json(route, { data: [{ id: 2, name: root.label, engine_type: engineType, lifecycle_state: 'active', connection_status: 'online' }] })
    if (path.endsWith('/ancestors')) return json(route, { target_locator: locator, ancestors: [root, directory, item] })
    if (path.endsWith('/meta/resource-tree/2')) return json(route, { ...root, children: [directory] })
    if (path.endsWith('/meta/resource-tree/2/node')) return json(route, { parent_locator: directoryLocator, children: [item] })
    if (path.endsWith('/manager/preview')) return json(route, preview || {
      preview_type: 'object', data: { mode: 'object', object: { name, path: item.path, extension: format, content } }
    })
    return json(route, {})
  })
  return locator
}

function json(route, body) {
  return route.fulfill({ contentType: 'application/json', body: JSON.stringify(body) })
}

test('GIM connects project branches, tower parts and conflicting wire evidence', async ({ page }) => {
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  const a = '1000000000000001'
  const b = '1000000000000002'
  const parts = {
    body: [0, 0, 36000, 0, 0, 8000, -5000, 0, 30000, 5000, 0, 30000],
    legs: [0, 0, 8000, 2000, 0, 3000], feet: [2000, 0, 3000, 3000, 0, 0]
  }
  const rows = [
    { id: a, kind: 'tower', label: 'T01', parameter: '24', measure: '33', detail: { paths: [[0, 0], [0, 1]], parts, strings: 1 } },
    { id: b, kind: 'tower', label: 'T02', detail: { paths: [[0, 1]] } },
    { id: '1000000000000003', kind: 'wire', label: 'B', detail: { paths: [[0, 0]], type: 'conductor', ends: [a, b], declared: ['T01', 'T01'] } }
  ]
  const attributes = [{ key: 'format_info', value: { gim: { node_count: 12, edge_count: 13 } } }]
  const url = await installBackend(page, 'gim', null, {
    preview_type: 'model_3d', data: { mode: 'model_3d', preview_kind: 'gim_inventory', item_meta: { attributes }, rows }
  })
  await page.goto('/data-explorer?locator=' + encodeURIComponent(url))
  const panel = page.getByRole('region', { name: '输电线路工程' })
  await panel.getByRole('button', { name: '工程树' }).click()
  await page.locator('.project-tree .el-tree-node__content').filter({ hasText: '线路段 1' }).locator('.el-tree-node__expand-icon').click()
  await page.locator('.project-tree').getByText('耐张段 1').click()
  await expect(panel.getByText('杆塔 (1)')).toBeVisible()
  await expect(panel.getByText('T02')).toHaveCount(0)
  await panel.getByRole('button', { name: '工程树' }).click()
  const tree = page.locator('.project-tree')
  for (const label of ['耐张段 1', '杆塔 (1)']) {
    await tree.locator('.el-tree-node__content').filter({ hasText: label }).locator('.el-tree-node__expand-icon').click()
  }
  await tree.getByText('T01', { exact: true }).click()
  await expect(panel.getByText('与属性塔高不符，待核')).toBeVisible()
  const body = panel.locator('[data-part=body] path').first()
  await expect(body).toHaveAttribute('d', /^M/)
  const initial = await body.getAttribute('d')
  await panel.locator('.surface').hover()
  await page.mouse.wheel(0, -100)
  await expect(body).not.toHaveAttribute('d', initial)
  await panel.getByRole('button', { name: '塔身' }).click()
  await expect(panel.getByText('塔身 · 2 根杆件')).toBeVisible()
  await panel.getByRole('button', { name: /导线 B/ }).click()
  await expect(panel.getByText('T01 → T01')).toBeVisible()
  await expect(panel.getByText(/原始塔号与模型端点冲突/)).toBeVisible()
  await panel.getByRole('button', { name: 'T02' }).click()
  await expect(panel.getByText(/没有匹配的杆塔模板/)).toBeVisible()
  await panel.getByRole('button', { name: /返回清册/ }).click()
  await expect(panel.getByText('杆塔 (1)')).toBeVisible()
  expect(errors).toEqual([])
})

for (const engineType of ['nfs', 'minio']) {
  test(`GIM line groups cross-tower wires and returns to the selected span (${engineType})`, async ({ page }) => {
    await checkGIMLine(page, engineType)
  })
}

async function checkGIMLine(page, engineType) {
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  const a = '1000000000000001'
  const b = '1000000000000002'
  const parts = { body: [0, 0, 36000, 0, 0, 8000], legs: [0, 0, 8000, 2000, 0, 3000], feet: [2000, 0, 3000, 3000, 0, 0] }
  const rows = [
    { id: a, kind: 'tower', label: 'T01', detail: { paths: [[0, 0]], parts, axis_mdeg: 90000, offset_dm: [0, 0, 0] } },
    { id: b, kind: 'tower', label: 'T02', detail: { paths: [[0, 0]], axis_mdeg: 90000, offset_dm: [2000, 300, 200] } },
    { id: '1000000000000003', kind: 'wire', label: 'B', detail: { paths: [[0, 0]], type: 'conductor', ends: [a, b], declared: ['T01', 'T01'] } },
    { id: '1000000000000004', kind: 'wire', detail: { paths: [[0, 0]], type: 'ground', ends: [b, a] } },
    { id: '1000000000000005', kind: 'wire', detail: { paths: [[0, 0]], type: 'jumper', ends: [a, a] } },
    { id: '1000000000000006', kind: 'wire', detail: { paths: [[0, 0]], declared: ['T01', 'T02'] } }
  ]
  rows[2].detail.attachments = [
    { name: 'left', anchor_mm: [0, 0, 28000], tips_mm: [[-100, 0, 25000], [100, 0, 25000]], template_mm: [0, 0, 28000] },
    { name: 'right', anchor_mm: [0, 0, 26000], tips_mm: [[-100, 0, 23000], [100, 0, 23000]], template_mm: [500, 0, 26000] }
  ]
  const assembly = '2000000000000001'
  const mesh = '3000000000000001'
  const basis = [1, 0, 0, 0, 1, 0, 0, 0, 1]
  Object.assign(rows[2].detail.attachments[0], { assembly, basis })
  rows[2].detail.attachments[1].coincident = ['arm2', 'arm3']
  const gim_strings = {
    assemblies: { [assembly]: [
      { mesh, kind: 'insulator', pose: [...basis, 0, 0, -250] },
      { mesh, kind: 'fittings', pose: [...basis, 0, 0, -500] }
    ] },
    meshes: { [mesh]: {
      xyz: Buffer.from(new Float32Array([-100, 0, 0, 100, 0, 0, 0, 0, 200]).buffer).toString('base64'),
      indices: Buffer.from(new Uint16Array([0, 1, 2]).buffer).toString('base64')
    } }
  }
  rows[2].detail.k_value = '0'
  const attributes = [{ key: 'format_info', value: { gim: { node_count: 12, edge_count: 13 } } }]
  const url = await installBackend(page, 'gim', null, {
    preview_type: 'model_3d', data: { mode: 'model_3d', preview_kind: 'gim_inventory', item_meta: { attributes }, rows, gim_strings }
  }, engineType)
  await page.goto('/data-explorer?locator=' + encodeURIComponent(url))
  const panel = page.getByRole('region', { name: '输电线路工程' })
  await panel.getByText('线路三维', { exact: true }).click()
  await expect(panel.getByText('已定位 2/2 基杆塔 · 1 档')).toBeVisible()
  await expect(panel.getByText('跨塔 2 条 · 同塔 1 条 · 未绘制 1 条')).toBeVisible()
  await expect(panel.locator('.connection')).toHaveCount(1)
  const model = panel.locator('path.model')
  const initial = await model.getAttribute('d')
  await panel.getByText('杆塔放大 3 倍').click()
  await expect(model).not.toHaveAttribute('d', initial)
  await panel.locator('svg text').filter({ hasText: 'T02' }).click()
  await panel.getByRole('button', { name: '详情' }).click()
  await expect(panel.getByText(/没有匹配的杆塔模板/)).toBeVisible()
  await panel.getByText(/返回线路三维/).click()
  await panel.locator('path.hit').click()
  await panel.getByRole('button', { name: /导线 B/ }).click()
  await expect(panel.getByText(/原始塔号与模型端点冲突/)).toBeVisible()
  await expect(panel.locator('.wire path.chord')).toHaveCount(2)
  await expect(panel.getByText(/模板挂点不符/)).toBeVisible()
  await expect(panel.getByText(/与模板挂点一致/)).toBeVisible()
  await expect(panel.getByText('原始 K 值')).toBeVisible()
  await panel.getByText('子线 2', { exact: true }).click()
  await expect(panel.locator('path.chord').nth(1)).toHaveClass(/selected/)
  await expect(panel.getByText('同坐标模板挂点 · arm2 / arm3')).toBeVisible()
  const solid = panel.getByRole('button', { name: '挂串实体' })
  const webGL = await page.evaluate(() => !!document.createElement('canvas').getContext('webgl2'))
  if (webGL) {
    await solid.click()
    await expect(panel.locator('.assembly canvas')).toBeVisible()
    await expect(panel.getByText('绝缘子 1')).toBeVisible()
    await panel.locator('.assembly .el-select').click()
    await page.getByRole('option', { name: '金具 · 2' }).click()
    const isolate = panel.getByRole('checkbox', { name: '单独查看' })
    await panel.getByText('单独查看', { exact: true }).click()
    await expect(isolate).toBeChecked()
    await panel.getByRole('button', { name: '复位' }).click()
    await expect(isolate).toBeDisabled()
    await panel.getByRole('button', { name: '连接示意' }).click()
  }
  // A lost or unavailable WebGL context must not block the SVG inspection.
  await page.evaluate(() => {
    const get = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = function (name, ...args) {
      return name === 'webgl2' ? null : get.call(this, name, ...args)
    }
  })
  await solid.click()
  await expect(panel.getByText(/当前浏览器无法显示实体/)).toBeVisible()
  await expect(panel.locator('.wire svg')).toBeVisible()
  await panel.getByText('终点 · right', { exact: true }).click()
  await expect(solid).toHaveCount(0)
  await expect(panel.locator('.wire path.chord')).toHaveCount(0)
  await expect(panel.locator('.wire circle.anchor')).toHaveCount(1)
  await expect(panel.locator('.wire rect')).toHaveCount(1)
  await panel.getByText('整条线', { exact: true }).click()
  await expect(panel.locator('.wire path.chord')).toHaveCount(2)
  await panel.getByText(/返回线路三维/).click()
  await expect(panel.getByRole('button', { name: /地线.*T02 → T01/ })).toBeVisible()
  await panel.getByRole('button', { name: /地线.*T02 → T01/ }).click()
  await expect(panel.getByText(/挂串或子线矩阵不完整/)).toBeVisible()
  await expect(panel.locator('.wire')).toHaveCount(0)
  expect(errors).toEqual([])
}

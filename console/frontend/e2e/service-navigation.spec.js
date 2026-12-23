import { expect, test } from '@playwright/test'

const hostURL = '/e2e/fixtures/leave-guard.html?editor=service-navigation'
const standaloneURL = '/e2e/service-fixture/e2e/navigation.html'
const entries = [
  { label: '查询服务', path: '/query-services', heading: '查询服务' },
  { label: '地图服务', path: '/maps', heading: '地图服务' },
  { label: '瓦片服务', path: '/tile', heading: '瓦片服务' },
  { label: '图查询服务', path: '/graph-services', heading: '图查询服务' },
  { label: '服务注册', path: '/services', heading: '注册服务' },
  { label: '服务目录', path: '/catalog', heading: '服务目录' }
]
const registered = {
  id: 49, service_name: 'fixture_registered', title: 'Fixture registered service',
  service_type: 'rest', endpoint_url: 'https://example.invalid/fixture',
  auth_type: 'none', status: 'active', created_at: '2026-09-01T00:00:00Z'
}

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  page.on('pageerror', error => { throw error })
  let appGranted = false
  await page.route(url => url.pathname.startsWith('/api/'), async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (path === '/api/v1/service/application-access/map/1') {
      return route.fulfill({ json: { owner: true, can_manage: true, applications: [
        { id: '2', name: '山行', active: true, granted: appGranted },
        { id: '3', name: '山行停用版', active: false, granted: false },
        { id: '4', name: '地理助手', active: true, granted: false }
      ] } })
    }
    if (path === '/api/v1/service/application-access/map/1/consumers/2') {
      expect(['PUT', 'DELETE']).toContain(request.method())
      appGranted = request.method() === 'PUT'
      return route.fulfill({ status: 204 })
    }
    if (request.method() === 'GET') {
      if (path === '/api/v1/service/registered/49') return route.fulfill({ json: registered })
      if (['query', 'maps', 'tile', 'graph', 'registered'].some(kind => path === `/api/v1/service/${kind}`)) {
        const data = path.endsWith('/registered') ? [registered] : []
        return route.fulfill({ json: { data, total: data.length, page: 1, limit: 20, offset: 0 } })
      }
    }
    await route.abort()
    throw new Error(`Unexpected API request: ${request.method()} ${path}`)
  })
})

async function expectEmbedded(page, entry, path = entry.path, heading = entry.heading) {
  await expect(page).toHaveURL(`${hostURL}#/service${path}`)
  const frame = page.frameLocator('iframe')
  await expect(frame.getByRole('heading', { name: heading, exact: true })).toBeVisible()
  await expect(page.getByRole('menubar')).toHaveCount(1)
  await expect(page.getByRole('menuitem', { name: entry.label, exact: true })).toHaveClass(/is-active/)
  // App and Layout both run here: an accidental second sidebar must fail this check.
  await expect(frame.getByRole('menubar')).toHaveCount(0)
  await expect(frame.locator('.sidebar, .layout > .header')).toHaveCount(0)
  await expect(page.getByRole('menuitem').filter({ hasNot: page.getByRole('menu') })).toHaveText(entries.map(item => item.label))
  return frame
}

for (const entry of entries) {
  test(`Console ${entry.label} menu keeps one navigation through reload, back and forward`, async ({ page }) => {
    const start = entries.find(item => item.path === (entry.path === '/catalog' ? '/query-services' : '/catalog'))
    await page.goto(`${hostURL}#/service${start.path}`)
    await expectEmbedded(page, start)
    await page.getByRole('menuitem', { name: entry.label, exact: true }).click()
    await expectEmbedded(page, entry)
    await page.reload()
    await expectEmbedded(page, entry)
    await page.goBack()
    await expectEmbedded(page, start)
    await page.goForward()
    await expectEmbedded(page, entry)
  })
}

for (const [button, entry] of entries.slice(0, 5).map(entry => [entry.heading + '管理', entry])) {
  test(`catalog ${button} uses the canonical route without reloading the iframe or duplicating history`, async ({ page }) => {
    await page.goto(`${hostURL}#/service/catalog`)
    const frame = await expectEmbedded(page, entries.find(item => item.path === '/catalog'))
    // A document marker survives router navigation but not a hidden iframe reload.
    await frame.locator('body').evaluate(element => element.dataset.navigationDocument = 'catalog')
    const historyLength = await page.evaluate(() => history.length)
    await frame.getByRole('button', { name: button, exact: true }).click()
    await expectEmbedded(page, entry)
    await expect(frame.locator('body')).toHaveAttribute('data-navigation-document', 'catalog')
    expect(await page.evaluate(() => history.length)).toBe(historyLength + 1)
    await page.goBack()
    await expectEmbedded(page, entries.find(item => item.path === '/catalog'))
    await page.goForward()
    await expectEmbedded(page, entry)
  })
}

test('only the registering user tests the published proxy using the first-party session', async ({ page }) => {
  const endpoint = 'https://published.example.test/api/service/registered/proxy/49/'
  const definition = { ...registered, created_by: 3, tenant_id: 7, endpoints: { proxy: endpoint } }
  let calls = 0
  await page.route('**/api/v1/service/registered/49', route => route.fulfill({ json: definition }))
  await page.route(endpoint, route => {
    expect(route.request().headers().authorization).toBe('Bearer fixture-publisher-token')
    calls++
    return route.fulfill({ status: 202, body: 'accepted' })
  })
  await page.goto(`${standaloneURL}#/services/49`)
  await page.getByRole('tab', { name: '调用与测试' }).click()
  const testProxy = page.getByRole('button', { name: '测试', exact: true })
  await testProxy.click()
  await expect(page.locator('output')).toHaveText('HTTP 202')
  expect(calls).toBe(1)
  definition.created_by = 4
  await page.reload()
  await page.getByRole('tab', { name: '调用与测试' }).click()
  await expect(page.getByText(endpoint, { exact: true })).toBeVisible()
  await expect(testProxy).toHaveCount(0)
})

test('registered catalog card opens the real detail under the registry menu and returns to its canonical list', async ({ page }) => {
  await page.goto(`${hostURL}#/service/catalog`)
  const frame = await expectEmbedded(page, entries.find(item => item.path === '/catalog'))
  await frame.getByRole('heading', { name: registered.title, exact: true }).click()
  await expectEmbedded(page, entries.find(item => item.path === '/services'), '/services/49', registered.title)
  await page.reload()
  await expectEmbedded(page, entries.find(item => item.path === '/services'), '/services/49', registered.title)
  await frame.getByRole('button', { name: '← 返回', exact: true }).click()
  await expectEmbedded(page, entries.find(item => item.path === '/services'))
})

test('standalone Service renders the Console entries and supports all catalog management buttons', async ({ page }) => {
  await page.goto(`${standaloneURL}#/catalog`)
  for (const entry of entries) {
    await expect(page.getByRole('menubar')).toHaveCount(1)
    await expect(page.getByRole('menuitem')).toHaveText(entries.map(item => item.label))
    await page.getByRole('menuitem', { name: entry.label, exact: true }).click()
    await expect(page).toHaveURL(`${standaloneURL}#${entry.path}`)
    await expect(page.getByRole('heading', { name: entry.heading, exact: true })).toBeVisible()
    await expect(page.getByRole('menuitem', { name: entry.label, exact: true })).toHaveClass(/is-active/)
  }
  for (const [button, entry] of entries.slice(0, 5).map(entry => [entry.heading + '管理', entry])) {
    await page.getByRole('button', { name: button, exact: true }).click()
    await expect(page).toHaveURL(`${standaloneURL}#${entry.path}`)
    await expect(page.getByRole('heading', { name: entry.heading, exact: true })).toBeVisible()
    await page.goBack()
    await expect(page).toHaveURL(`${standaloneURL}#/catalog`)
    await expect(page.getByRole('heading', { name: '服务目录', exact: true })).toBeVisible()
  }
  await page.reload()
  await expect(page.getByRole('menubar')).toHaveCount(1)
  await expect(page.getByRole('menuitem', { name: '服务目录', exact: true })).toHaveClass(/is-active/)
})

const secondRegistered = { ...registered, id: 50, service_name: 'second_registered', title: 'Second registered service' }

async function switchStandaloneDetail(page, id) {
  await page.evaluate(id => { window.location.hash = `/services/${id}` }, id)
  await expect(page).toHaveURL(`${standaloneURL}#/services/${id}`)
}

test('reused registered detail switches identity and restores it through back and forward', async ({ page }) => {
  await page.route('**/api/v1/service/registered/50', route => route.fulfill({ json: secondRegistered }))
  await page.goto(`${standaloneURL}#/services/49`)
  const detail = page.locator('.registered-service-detail')
  await expect(detail.getByRole('heading', { name: registered.title, exact: true })).toBeVisible()
  await detail.evaluate(element => element.dataset.reusedDetail = 'original')
  await switchStandaloneDetail(page, 50)
  await expect(detail.getByRole('heading', { name: secondRegistered.title, exact: true })).toBeVisible()
  await expect(detail).toHaveAttribute('data-reused-detail', 'original')
  await page.goBack()
  await expect(page).toHaveURL(`${standaloneURL}#/services/49`)
  await expect(detail.getByRole('heading', { name: registered.title, exact: true })).toBeVisible()
  await page.goForward()
  await expect(page).toHaveURL(`${standaloneURL}#/services/50`)
  await expect(detail.getByRole('heading', { name: secondRegistered.title, exact: true })).toBeVisible()
  await expect(detail).toHaveAttribute('data-reused-detail', 'original')
})

for (const outcome of ['success', 'failure']) {
  test(`registered detail discards a previous identity's late ${outcome} while the next identity loads`, async ({ page }) => {
    let oldRequest, nextRequest
    await page.route('**/api/v1/service/registered/49', route => { oldRequest = route })
    await page.route('**/api/v1/service/registered/50', route => { nextRequest = route })
    await page.goto(`${standaloneURL}#/services/49`)
    await expect.poll(() => Boolean(oldRequest)).toBe(true)
    await switchStandaloneDetail(page, 50)
    await expect.poll(() => Boolean(nextRequest)).toBe(true)
    const oldFinished = page.waitForEvent('requestfinished', request => new URL(request.url()).pathname.endsWith('/registered/49'))
    await oldRequest.fulfill(outcome === 'success'
      ? { json: registered }
      : { status: 500, json: { error: 'Old identity failed' } })
    await oldFinished
    const detail = page.locator('.registered-service-detail')
    await expect(detail.locator('.loading')).toBeVisible()
    for (const label of ['刷新元数据', '健康检查', '编辑', '删除']) {
      await expect(detail.getByRole('button', { name: label, exact: true })).toBeDisabled()
    }
    await nextRequest.fulfill({ json: secondRegistered })
    await expect(detail.getByRole('heading', { name: secondRegistered.title, exact: true })).toBeVisible()
    await expect(page).toHaveURL(`${standaloneURL}#/services/50`)
    await expect(page.locator('.el-message--error')).toHaveCount(0)
    await expect(detail.getByRole('button', { name: '删除', exact: true })).toBeEnabled()
  })
}

test('catalog follows the graph list pagination and distinguishes a failed source from an empty one', async ({ page }) => {
  const pages = []
  const graphs = Array.from({ length: 101 }, (_, index) => ({
    id: index + 1, title: 'Graph ' + (index + 1), config_type: 'shape'
  }))
  await page.route('**/api/v1/service/graph?*', route => {
    const params = new URL(route.request().url()).searchParams
    const number = Number(params.get('page'))
    const limit = Number(params.get('page_size'))
    expect(limit).toBeLessThanOrEqual(100)
    pages.push(number)
    return route.fulfill({ json: { data: graphs.slice((number - 1) * limit, number * limit), total: graphs.length } })
  })
  let fail = true
  await page.route('**/api/v1/service/registered?*', route => fail
    ? route.fulfill({ status: 503, json: { error: 'fixture unavailable' } })
    : route.fulfill({ json: { data: [registered], total: 1 } }))
  await page.goto(`${standaloneURL}#/catalog?tab=graph`)
  await expect(page.getByRole('heading', { name: 'Graph 101', exact: true })).toBeVisible()
  expect(pages).toEqual([1, 2])
  await expect(page.getByRole('alert')).toContainText('注册服务')
  await page.getByRole('tab', { name: 'REST API' }).click()
  await expect(page.getByText('暂无 REST API 服务')).toHaveCount(0)
  fail = false
  await page.getByRole('button', { name: '刷新' }).click()
  await expect(page.getByRole('heading', { name: registered.title })).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
})

test('tile edit loads the current service and only updates its editable metadata', async ({ page }) => {
  const tile = {
    id: 64, title: 'Original tiles', service_name: 'example_tiles', description: 'Example',
    keywords: ['one', 'two'], layers: [], protocols: {}, status: 'error'
  }
  const writes = []
  await page.route('**/api/v1/service/tile/64', async route => {
    if (route.request().method() === 'PUT') {
      const fields = route.request().postDataJSON()
      writes.push(fields)
      if (writes.length === 1) return route.fulfill({ status: 503, json: { error: 'fixture unavailable' } })
      Object.assign(tile, fields)
    }
    return route.fulfill({ json: tile })
  })
  await page.goto(`${standaloneURL}#/tile/64`)
  await page.getByRole('button', { name: '编辑', exact: true }).click()
  const title = page.getByPlaceholder('输入服务显示标题')
  await expect(title).toHaveValue('Original tiles')
  await expect(page.getByPlaceholder('输入服务名称（英文、数字、下划线）')).toBeDisabled()
  await title.fill('Updated tiles')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page.locator('.el-message--error')).toContainText('fixture unavailable')
  await expect(title).toHaveValue('Updated tiles')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page).toHaveURL(`${standaloneURL}#/tile/64`)
  await expect(page.getByRole('heading', { name: 'Updated tiles' })).toBeVisible()
  expect(writes).toEqual(Array(2).fill({ title: 'Updated tiles', description: 'Example', keywords: ['one', 'two'] }))
})

test('tile edit persists publication switches independently and retains protocol settings', async ({ page }) => {
  const protocols = {
    xyz: { enabled: true, formats: ['mvt'] },
    ogc_tiles: { enabled: false, version: '1.0' },
    tms: { enabled: false }
  }
  const tile = {
    id: 64, title: 'Roads', service_name: 'roads', keywords: [],
    layers: [], protocols, status: 'active'
  }
  const writes = []
  let refuseFirstSave = true
  await page.route('**/api/v1/service/tile/64', route => {
    if (route.request().method() === 'PUT') {
      const fields = route.request().postDataJSON()
      writes.push(fields)
      if (refuseFirstSave) {
        refuseFirstSave = false
        return route.fulfill({ status: 503, json: { error: 'fixture unavailable' } })
      }
      Object.assign(tile, fields, { protocols: { ...tile.protocols, ...fields.protocols } })
    }
    return route.fulfill({ json: tile })
  })
  const edit = page.getByRole('button', { name: '编辑', exact: true })
  const save = page.getByRole('button', { name: '保存', exact: true })
  const active = page.getByRole('switch', { name: '启用瓦片服务' })
  const xyz = page.getByRole('checkbox', { name: 'XYZ 瓦片协议' })
  const ogc = page.getByRole('checkbox', { name: 'OGC Tiles API' })
  await page.goto(`${standaloneURL}#/tile/64`)
  await edit.click()
  await expect(page.getByText(/公开访问/)).toHaveCount(0)
  await expect(active).toBeChecked()
  await expect(xyz).toBeChecked()
  await expect(ogc).not.toBeChecked()
  await page.locator('.el-switch').filter({ has: active }).click()
  await page.getByText('OGC Tiles API', { exact: true }).click()
  await save.click()
  await expect(page.locator('.el-message--error')).toContainText('fixture unavailable')
  await expect(active).not.toBeChecked()
  await expect(ogc).toBeChecked()
  await save.click()
  await edit.click()
  await expect(active).not.toBeChecked()
  await expect(ogc).toBeChecked()
  await page.locator('.el-switch').filter({ has: active }).click()
  await page.getByText('XYZ 瓦片协议', { exact: true }).click()
  await save.click()
  await edit.click()
  await expect(active).toBeChecked()
  await expect(xyz).not.toBeChecked()
  await page.getByText('XYZ 瓦片协议', { exact: true }).click()
  await page.getByText('OGC Tiles API', { exact: true }).click()
  await save.click()
  await expect(edit).toBeVisible()
  expect(writes[0]).toEqual(writes[1])
  expect(writes.map(w => [w.status, w.protocols])).toEqual([
    ['inactive', { ogc_tiles: { enabled: true, version: '1.0' } }],
    ['inactive', { ogc_tiles: { enabled: true, version: '1.0' } }],
    ['active', { xyz: { enabled: false, formats: ['mvt'] } }],
    [undefined, { xyz: { enabled: true, formats: ['mvt'] }, ogc_tiles: { enabled: false, version: '1.0' } }]
  ])
})

test('tile preview requests OGC tiles when XYZ is off and skips disabled layers', async ({ page }) => {
  const tile = {
    id: 64, service_name: 'fixture', title: 'Fixture tiles', status: 'active', tenant_id: 7, created_by: 3,
    protocols: { xyz: { enabled: false }, ogc_tiles: { enabled: true } },
    endpoints: { ogc_tiles: 'https://tiles.example.test/ogc/tiles/fixture', ogc_tiles_tilesets: 'https://tiles.example.test/ogc/tiles/fixture/tiles' },
    layers: [
      { id: 1, layer_name: 'hidden', title: 'Hidden layer', enabled: false },
      { id: 2, layer_name: 'roads', title: 'Roads', enabled: true }
    ]
  }
  const tileRequests = []
  await page.route('**/api/v1/service/tile/64', route => route.fulfill({ json: tile }))
  await page.route('https://tile.openstreetmap.org/**', route => route.fulfill({ status: 204 }))
  await page.route(url => /^\/(ogc\/tiles|tiles)\/fixture\//.test(url.pathname), route => {
    expect(route.request().headers().authorization).toBe('Bearer fixture-publisher-token')
    tileRequests.push(route.request().url())
    return route.fulfill({ status: 200, contentType: 'application/vnd.mapbox-vector-tile', headers: { 'Access-Control-Allow-Origin': '*' }, body: '' })
  })
  await page.goto(`${standaloneURL}#/tile/64`)
  await page.getByRole('tab', { name: '调用与测试' }).click()
  await page.locator('.preview-controls').scrollIntoViewIfNeeded()
  await expect.poll(() => tileRequests.length).toBeGreaterThan(0)
  expect(tileRequests.every(path => path.startsWith('https://tiles.example.test/ogc/tiles/fixture/tiles/roads/WebMercatorQuad/'))).toBe(true)
  await page.route('https://tiles.example.test/ogc/tiles/fixture', route => {
    expect(route.request().headers().authorization).toBe('Bearer fixture-publisher-token')
    return route.fulfill({ json: { title: 'Publisher test' } })
  })
  const landing = page.getByRole('textbox', { name: 'OGC Tiles API' })
  await expect(landing).toHaveValue(tile.endpoints.ogc_tiles)
  await page.locator('.endpoint-url').filter({ has: landing }).getByRole('button', { name: '测试' }).click()
  await expect(page.getByRole('dialog')).toContainText('Publisher test')
  tile.status = 'inactive'
  await page.reload()
  await page.getByRole('tab', { name: '调用与测试' }).click()
  await expect(page.getByText('当前服务没有可预览的已发布图层')).toBeVisible()
  tile.status = 'active'
  tile.created_by = 4
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Fixture tiles' })).toBeVisible()
  await page.getByRole('tab', { name: '调用与测试' }).click()
  await expect(page.locator('.preview-controls')).toHaveCount(0)
  await expect(page.locator('.endpoint-url').getByRole('button', { name: '测试' })).toHaveCount(0)
})

async function mockPMTilesTree(page) {
  await page.route('**/api/v1/service/serving-engines?service_type=tile', route => route.fulfill({ json: { data: [
    { id: 72, name: 'ADDP Native Serving', connection_status: 'online' }
  ] } }))
  const root = 'addp://engine/9/path/?type=root&node_id=2'
  const locator = 'addp://engine/9/path/roads.pmtiles?type=file&item_id=71'
  const file = { id: locator, locator, label: 'roads.pmtiles', type: 'file',
    metadata: { item_id: 71, data_type: 'media', format: 'pmtiles', layout: 'single' } }
  await page.route('**/api/v1/meta/engines', route => route.fulfill({ json: [
    { id: 9, name: 'Business files', engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online',
      capabilities: { engine_family: 'file', storage: {} } }
  ] }))
  await page.route('**/api/v1/meta/resource-tree/9**', route => route.fulfill({ json: {
    id: root, locator: root, label: 'Business files', type: 'root', hasChildren: true, children: [file]
  } }))
  return file
}

test('tile wizard submits a PMTiles locator from the structural resource tree', async ({ page }) => {
  const file = await mockPMTilesTree(page)
  const writes = []
  await page.route('**/api/v1/service/tile', async route => {
    expect(route.request().method()).toBe('POST')
    const data = route.request().postDataJSON()
    writes.push(data)
    if (writes.length === 1) {
      return route.fulfill({ status: 500, json: { error: 'invalid first layer config: static tile item is missing format_info.pmtiles' } })
    }
    return route.fulfill({ status: 201, json: { ...data, id: 64 } })
  })
  await page.goto(`${standaloneURL}#/tile/create`)
  await page.getByText('静态图层', { exact: true }).click()
  const label = page.getByPlaceholder('输入静态图层标题')
  await label.fill('Road tiles')
  await page.getByText(file.label, { exact: true }).click()
  await expect(page.getByPlaceholder('输入静态图层名称')).toHaveValue('roads_pmtiles')
  await expect(label).toHaveValue('Road tiles')
  await page.getByRole('button', { name: '下一步' }).click()
  await page.getByPlaceholder('输入服务名称（英文、数字、下划线）').fill('roads')
  await page.getByPlaceholder('输入服务显示标题').fill('Roads')
  await expect(page.getByText(/公开访问/)).toHaveCount(0)
  const create = page.getByRole('button', { name: '创建服务' })
  await create.click()
  await expect(page.locator('.el-message--error')).toContainText('missing format_info.pmtiles')
  await expect(page.getByPlaceholder('输入服务显示标题')).toHaveValue('Roads')
  await create.click()
  await expect(page.getByText('瓦片服务创建成功！')).toBeVisible()
  expect(writes).toHaveLength(2)
  expect(writes[0]).not.toHaveProperty('public_access')
  expect(writes[0].first_layer).toMatchObject({
    layer_name: 'roads_pmtiles', title: 'Road tiles', layer_type: 'static'
  })
  expect(writes[0].serving_engine_id).toBe(72)
  expect(writes[0].first_layer.layer_config).toEqual({ source: { locator: file.locator } })
  expect(writes[1]).toEqual(writes[0])
})

test('tile detail adds, edits and deletes a layer under its original parent', async ({ page }) => {
  const tile = { id: 64, service_name: 'fixture', title: 'Fixture tiles', layers: [], protocols: {}, status: 'active' }
  const file = await mockPMTilesTree(page)
  const source = { locator: file.locator }
  await page.route('**/api/v1/service/tile/64', route => route.fulfill({ json: tile }))
  const methods = []
  await page.route('**/api/v1/service/tile-layers/64**', async route => {
    const method = route.request().method()
    const path = new URL(route.request().url()).pathname
    methods.push(method)
    if (method === 'POST') {
      expect(path).toBe('/api/v1/service/tile-layers/64')
      const layer = route.request().postDataJSON()
      expect(layer).toMatchObject({ layer_type: 'static', layer_config: { source } })
      tile.layers = [{ ...layer, id: 18, enabled: true }]
    } else {
      expect(path).toBe('/api/v1/service/tile-layers/64/18')
      if (method === 'PUT') {
        const update = route.request().postDataJSON()
        expect(update).not.toHaveProperty('layer_type')
        expect(update).not.toHaveProperty('layer_name')
        Object.assign(tile.layers[0], update)
      } else if (method === 'DELETE') tile.layers = []
      else throw new Error(method)
    }
    return route.fulfill({ json: {} })
  })
  await page.goto(`${standaloneURL}#/tile/64`)
  await page.getByRole('tab', { name: '来源与配置' }).click()
  await page.getByRole('button', { name: '添加图层' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByText('静态图层', { exact: true }).click()
  await dialog.getByText(file.label, { exact: true }).click()
  await dialog.getByPlaceholder('输入图层显示标题').fill('Road layer')
  await dialog.getByRole('button', { name: '保存' }).click()
  const row = page.getByRole('row').filter({ hasText: 'Road layer' })
  await row.getByRole('button', { name: '编辑' }).click()
  await dialog.getByPlaceholder('输入图层显示标题').fill('Changed road layer')
  await dialog.getByRole('button', { name: '保存' }).click()
  const changed = page.getByRole('row').filter({ hasText: 'Changed road layer' })
  await changed.getByRole('button', { name: '删除' }).click()
  await page.locator('.el-message-box').getByRole('button', { name: '确定' }).click()
  await expect(changed).toHaveCount(0)
  expect(methods).toEqual(['POST', 'PUT', 'DELETE'])
})

for (const [name, type] of [['GeoServer', 'geoserver'], ['MapServer', 'mapserver']]) {
  test(`${name} chooses the bound PostgreSQL table for a map draft`, async ({ page }) => {
    const root = 'addp://engine/2/path/?type=root&node_id=1'
    const locator = 'addp://engine/2/path/public/test_points?type=table&item_id=53'
    await page.route('**/api/v1/service/serving-engines?service_type=map', route => route.fulfill({ json: { data: [
      {
        id: 19, name, engine_type: type, source_engine_id: 2, connection_status: 'online', delegation_ready: true,
        publications: [{ source_type: 'postgresql', object_type: 'table', protocol: 'wms' }]
      }
    ] } }))
    await page.route('**/api/v1/meta/engines', route => route.fulfill({ json: [
      { id: 2, name: 'Business PostgreSQL', engine_type: 'postgresql', lifecycle_state: 'active', connection_status: 'online' },
      { id: 3, name: 'Other PostgreSQL', engine_type: 'postgresql', lifecycle_state: 'active', connection_status: 'online' }
    ] }))
    await page.route('**/api/v1/meta/resource-tree/2**', route => route.fulfill({ json: {
      id: root, locator: root, label: 'Business PostgreSQL', type: 'root', hasChildren: true, children: [
        { id: locator, locator, label: 'test_points', type: 'table', metadata: { item_id: 53, data_type: 'table' } }
      ]
    } }))
    await page.route('**/api/v1/meta/items/53', route => route.fulfill({
      json: { id: 53, engine_id: 2, engine_name: 'Business PostgreSQL', name: 'test_points', full_name: 'public.test_points' }
    }))
    let draft
    let layerReadable = false
    const duplicateMessage = '服务名称已被使用，请使用其他名称。'
    const layerError = name === 'GeoServer' ? 'GeoServer 无法读取所选图层。' : '地图服务暂时不可用。'
    const firstName = `${type}-points`
    const serviceName = `${firstName}-r2`
    const wmsURL = `https://publish.example.test/wms/${serviceName}`
    await page.route('**/api/v1/service/maps', async route => {
      if (route.request().method() === 'GET') return route.fulfill({ json: { data: draft ? [draft] : [] } })
      const definition = route.request().postDataJSON()
      if (definition.name === firstName) {
        return route.fulfill({ status: 409, json: { error: duplicateMessage } })
      }
      expect(definition).toEqual({
        name: serviceName, title: '测试点', serving_engine_id: 19, source_item_id: 53, map_name: 'test_points'
      })
      draft = { ...definition, id: 1, version: 1, can_manage: true, service_owner: true, published: false }
      return route.fulfill({ status: 201, json: draft })
    })
    await page.route('**/api/v1/service/maps/1/publish', route => {
      expect(route.request().postDataJSON()).toEqual({ version: draft.version })
      if (!layerReadable) return route.fulfill({ status: 503, json: { error: layerError } })
      draft = { ...draft, version: draft.version + 1, published: true, service_owner: true, can_manage: true, wms_url: wmsURL }
      return route.fulfill({ json: draft })
    })

    await page.goto(`${standaloneURL}#/maps`)
    await page.getByRole('button', { name: '新建地图服务' }).click()
    const form = page.getByRole('dialog', { name: '新建地图服务' })
    const nameInput = form.getByRole('textbox', { name: /服务名称/ })
    await nameInput.fill(firstName)
    await page.getByRole('textbox', { name: '服务标题（可用中文）' }).fill('测试点')
    await expect(form.getByText('自动只读授权', { exact: true })).toBeVisible()
    await expect(form.getByText('已就绪', { exact: true })).toBeVisible()
    await expect(form.getByText(/令牌|密码|Mapfile/)).toHaveCount(0)
    await expect(page.getByText('PostGIS 源数据表', { exact: true })).toBeVisible()
    await expect(page.getByText('SMWU 工作空间', { exact: true })).toHaveCount(0)
    await page.getByText('请选择存储引擎', { exact: true }).click()
    await expect(page.getByRole('option', { name: /Other PostgreSQL/ })).toHaveCount(0)
    await page.getByRole('option', { name: /Business PostgreSQL/ }).click()
    await page.getByText('test_points', { exact: true }).click()
    const save = page.getByRole('button', { name: '保存定义' })
    await save.click()
    await expect(nameInput).toHaveAttribute('aria-invalid', 'true')
    await expect(form.getByText(duplicateMessage)).toBeVisible()
    await expect(save).toBeDisabled()
    await nameInput.fill(serviceName)
    await save.click()
    await expect(page.getByRole('dialog')).toHaveCount(0)

    const row = page.getByRole('row').filter({ hasText: '测试点' })
    await row.getByRole('button', { name: '发布' }).click()
    await expect(page.getByText('测试点 · 发布失败')).toBeVisible()
    await expect(page.getByText(layerError)).toBeVisible()

    layerReadable = true
    await row.getByRole('button', { name: '发布' }).click()
    await expect(row.getByText('已发布', { exact: true })).toBeVisible()
    await page.unroute('**/api/v1/meta/engines')
    await row.getByRole('button', { name: '详情' }).click()
    await expect(page).toHaveURL(`${standaloneURL}#/maps/1`)
    await page.reload()
    const detail = page.getByRole('region', { name: '地图服务详情' })
    for (const value of [serviceName, name, '已发布']) {
      await expect(detail.getByText(value, { exact: true })).toBeVisible()
    }
    await expect(detail.getByRole('row').filter({ hasText: '服务引擎 ID' })).toContainText('19')
    await detail.getByRole('tab', { name: '来源与配置' }).click()
    for (const value of ['public.test_points', '53']) {
      await expect(detail.getByText(value, { exact: true })).toBeVisible()
    }
    await expect(detail.getByRole('row').filter({ hasText: '数据引擎名称' })).toContainText('Business PostgreSQL')
    await expect(detail.getByRole('row').filter({ hasText: '数据引擎 ID' }).getByText('2', { exact: true })).toBeVisible()
    await detail.getByRole('tab', { name: '调用与测试' }).click()
    await expect(detail.getByRole('textbox', { name: 'WMS 地址' })).toHaveValue(wmsURL)
    if (type === 'mapserver') {
      await detail.getByRole('tab', { name: '应用调用权' }).click()
      await expect(detail.getByText('暂无已授权应用')).toBeVisible()
      const consumer = detail.getByRole('combobox', { name: '按应用名称搜索 API 消费方' })
      await consumer.fill('山行')
      await expect(page.getByRole('option')).toHaveCount(1)
      await page.getByRole('option', { name: '山行 · 2' }).click()
      await detail.getByRole('button', { name: '授予调用权' }).click()
      await expect(detail.getByText('山行 · 2', { exact: true })).toBeVisible()
      await detail.getByRole('button', { name: '撤销' }).click()
      await page.getByRole('button', { name: '确定', exact: true }).click()
      await expect(detail.getByText('暂无已授权应用')).toBeVisible()
    }
    await detail.getByRole('button', { name: '← 返回' }).click()
    await expect(detail).toHaveCount(0)

    const search = page.getByRole('textbox', { name: /搜索/ })
    await search.fill('不存在')
    await expect(row).toHaveCount(0)
    await search.fill(serviceName)
    await expect(row).toBeVisible()
    const status = page.getByRole('combobox', { name: '状态' })
    await status.press('Enter')
    await page.getByRole('option', { name: '草稿' }).click()
    await expect(row).toHaveCount(0)
    await status.press('Enter')
    await page.getByRole('option', { name: '已发布' }).click()
    await expect(row).toBeVisible()
  })
}

test('map workspace draft publishes and previews through its fixed WMS URL', async ({ page }) => {
  const root = 'addp://engine/9/path/?type=root&node_id=2'
  const locator = 'addp://engine/9/path/China.smwu?type=file&item_id=71'
  const file = { id: locator, locator, label: 'China.smwu', type: 'file',
    metadata: { item_id: 71, data_type: 'document', format: 'smwu', layout: 'single' } }
  const udbLocator = 'addp://engine/9/path/China.udb?type=file&item_id=72'
  const dataFile = { id: udbLocator, locator: udbLocator, label: 'China.udb', type: 'file',
    metadata: { item_id: 72, format: 'udb' } }
  await page.route('**/api/v1/meta/engines', route => route.fulfill({ json: [
    { id: 9, name: 'China share', engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online',
      capabilities: { engine_family: 'file', storage: {} } }
  ] }))
  await page.route('**/api/v1/meta/resource-tree/9**', route => route.fulfill({ json: {
    id: root, locator: root, label: 'China share', type: 'root', hasChildren: true, children: [dataFile, file]
  } }))
  await page.route('**/api/v1/meta/items/71', route => route.fulfill({ json: {
    id: 71, engine_id: 9, engine_name: 'China share', name: 'China.smwu', full_name: 'China.smwu',
    attributes: { format_info: { smwu: { map_names: ['China'] } } }
  } }))
  await page.route('**/api/v1/service/serving-engines?service_type=map', route => route.fulfill({ json: { data: [
    { id: 8, name: 'Project iServer', connection_status: 'online' }
  ] } }))
  const calls = []
  let allowed = true
  let draft
  const bounds = []
  let imageDenied = false
  let srs = 'EPSG:4326'
  let box = 'minx="114" miny="38" maxx="119" maxy="42"'
  const wmsURL = 'https://publish.example.test/wms/china'
  await page.route('**/api/v1/service/maps', async route => {
    if (route.request().method() === 'GET') return route.fulfill({ json: { data: draft ? [draft] : [] } })
    draft = { ...route.request().postDataJSON(), id: 1, version: 1, can_manage: true, service_owner: true, published: false }
    expect(draft).toMatchObject({ name: 'china', title: 'China 地图', serving_engine_id: 8, source_item_id: 71, map_name: 'China' })
    return route.fulfill({ status: 201, json: draft })
  })
  await page.route('**/api/v1/service/maps/1/publish', route => {
    expect(route.request().postDataJSON()).toEqual({ version: draft.version })
    draft = { ...draft, version: draft.version + 1, published: true, offline: false, service_owner: true, can_manage: true, wms_url: wmsURL }
    return route.fulfill({ json: draft })
  })
  await page.route('**/api/v1/service/maps/1/offline', route => {
    expect(route.request().postDataJSON()).toEqual({ version: draft.version })
    expect(route.request().method()).toBe('POST')
    draft = { ...draft, version: draft.version + 1, offline: true }
    return route.fulfill({ json: draft })
  })
  await page.route(wmsURL + '?*', async route => {
    const query = new URL(route.request().url()).searchParams
    calls.push(query.get('REQUEST'))
    const headers = { 'Access-Control-Allow-Origin': route.request().headers().origin || '*',
      'Access-Control-Allow-Headers': 'authorization,accept-language,content-type' }
    if (route.request().method() === 'OPTIONS') {
      calls.pop()
      return route.fulfill({ status: 204, headers })
    }
    if (!allowed) return route.fulfill({ status: 403, headers, json: { error: 'forbidden' } })
    if (query.get('REQUEST') === 'GetCapabilities') return route.fulfill({ headers, body:
      `<WMT_MS_Capabilities><Capability><Layer><SRS>${srs}</SRS><BoundingBox SRS="${srs}" ${box}/></Layer></Capability></WMT_MS_Capabilities>` })
    expect(query.get('LAYERS')).toBe('map')
    expect(query.get('SRS')).toBe(srs)
    if (imageDenied) return route.fulfill({ status: 403, headers, json: { error: 'forbidden' } })
    bounds.push(query.get('BBOX').split(',').map(Number))
    const encoded = await page.evaluate(([width, height]) => {
      const canvas = document.createElement('canvas')
      canvas.width = width
      canvas.height = height
      const context = canvas.getContext('2d')
      context.fillStyle = '#4080c0'
      context.fillRect(0, 0, width, height)
      return canvas.toDataURL().split(',')[1]
    }, [Number(query.get('WIDTH')), Number(query.get('HEIGHT'))])
    return route.fulfill({ headers, contentType: 'image/png', body: Buffer.from(encoded, 'base64') })
  })
  const canvas = page.getByRole('dialog').locator('canvas')
  async function expectRenderedMap() {
    await expect(canvas).toBeVisible()
    await expect.poll(() => canvas.evaluate(element => {
      const context = element.getContext('2d')
      return Array.from(context.getImageData(element.width / 2, element.height / 2, 1, 1).data)
    })).toEqual([64, 128, 192, 255])
  }
  await page.goto(`${standaloneURL}#/maps`)
  await page.getByRole('button', { name: '新建地图服务' }).click()
  const form = page.getByRole('dialog', { name: '新建地图服务' })
  const nameField = form.locator('.el-form-item').filter({ has: page.getByRole('textbox', { name: /服务名称/ }) })
  const name = nameField.getByRole('textbox')
  await expect(nameField).toContainText('最多 63 个字符')
  await name.fill('iserver服务测试')
  await expect(nameField.locator('.el-form-item__error')).toContainText('服务名称格式有误')
  await page.getByRole('textbox', { name: '服务标题（可用中文）' }).fill('China 地图')
  await page.getByText('请选择存储引擎', { exact: true }).click()
  await page.getByRole('option', { name: /China share/ }).click()
  await expect(page.getByText('China.smwu', { exact: true })).toBeVisible()
  await expect(page.getByText('China.udb', { exact: true })).toHaveCount(0)
  await page.getByText('China.smwu', { exact: true }).click()
  const save = page.getByRole('button', { name: '保存定义' })
  await expect(save).toBeDisabled()
  await name.fill('a'.repeat(63))
  await expect(save).toBeEnabled()
  await name.fill('a'.repeat(64))
  await expect(save).toBeDisabled()
  await name.fill('china')
  await expect(nameField.locator('.el-form-item__error')).toHaveCount(0)
  await save.click()
  const service = page.getByRole('row', { name: /China 地图/ })
  await expect(service.getByText('草稿', { exact: true })).toBeVisible()
  await service.getByRole('button', { name: '发布', exact: true }).click()
  await expect(service.getByRole('textbox')).toHaveValue(wmsURL)
  await page.unroute('**/api/v1/meta/engines')
  await service.getByRole('button', { name: '详情' }).click()
  const detail = page.getByRole('region', { name: '地图服务详情' })
  await detail.getByRole('tab', { name: '来源与配置' }).click()
  await expect(detail.getByRole('row').filter({ hasText: '数据引擎名称' })).toContainText('China share')
  await expect(detail.getByRole('row').filter({ hasText: '数据引擎 ID' }).getByText('9', { exact: true })).toBeVisible()
  await detail.getByRole('tab', { name: '调用与测试' }).click()
  const memberPreview = detail.getByRole('button', { name: '预览地图' })
  await expect(memberPreview).toHaveCount(0)
  await detail.getByRole('button', { name: '← 返回' }).click()
  await expect(detail).toHaveCount(0)
  const actions = service.getByRole('button', { name: /^(详情|停用|自测)$/ })
  await expect(actions).toHaveCount(3)
  expect(await actions.evaluateAll(buttons => {
    const boxes = buttons.map(button => button.getBoundingClientRect())
    const column = buttons[0].closest('td').getBoundingClientRect()
    return boxes.every((box, index) => Math.abs(box.top - boxes[0].top) <= 1 &&
      box.right <= (boxes[index + 1]?.left ?? column.right))
  })).toBe(true)
  await service.getByRole('button', { name: '自测' }).click()
  await expectRenderedMap()
  await page.getByRole('dialog').locator('.ol-zoom-in').click()
  await expect.poll(() => bounds.length).toBe(2)
  expect(bounds[1][2] - bounds[1][0]).toBeLessThan(bounds[0][2] - bounds[0][0])
  await page.getByRole('dialog').locator('.el-dialog__headerbtn').click()
  allowed = false
  await page.getByRole('button', { name: '自测' }).click()
  await expect(page.getByRole('alert')).toContainText('当前用户没有此地图的自测权限')
  allowed = true
  await page.getByRole('button', { name: '自测' }).click()
  await expectRenderedMap()
  expect(calls).toEqual(['GetCapabilities', 'GetMap', 'GetMap', 'GetCapabilities', 'GetCapabilities', 'GetMap'])
  await page.getByRole('dialog').locator('.el-dialog__headerbtn').click()
  srs = 'EPSG:0'
  box = 'minx="48" miny="-7668" maxx="8959" maxy="-56"'
  await page.getByRole('button', { name: '自测' }).click()
  await expectRenderedMap()
  expect(calls.slice(6)).toEqual(['GetCapabilities', 'GetMap'])
  expect(bounds.at(-1)[1]).toBeLessThan(-1000)
  expect(bounds.at(-1)[2]).toBeGreaterThan(1000)
  await page.getByRole('dialog').locator('.el-dialog__headerbtn').click()
  await service.getByRole('button', { name: '停用', exact: true }).click()
  await expect(service).toContainText('已停用')
  await expect(service.getByRole('textbox')).toHaveValue(wmsURL)
  await expect(service.getByRole('button', { name: '自测' })).toHaveCount(0)
  await service.getByRole('button', { name: '恢复' }).click()
  await expect(service).toContainText('已发布')
  await expect(service.getByRole('textbox')).toHaveValue(wmsURL)
  await service.getByRole('button', { name: '自测' }).click()
  await expectRenderedMap()
  await page.getByRole('dialog').locator('.el-dialog__headerbtn').click()

  // A member can invoke the WMS without reading its source or managing the service.
  draft = { ...draft, service_owner: false, can_manage: false }
  await page.route('**/api/v1/meta/items/71', route => route.fulfill({ status: 403, json: {} }))
  await page.route('**/api/v1/service/application-access/map/1', route => route.fulfill({ json: { can_manage: false } }))
  calls.length = 0
  allowed = false
  await page.goto(`${standaloneURL}#/maps/1`)
  await detail.getByRole('tab', { name: '调用与测试' }).click()
  await expect(detail.getByRole('button', { name: /自测|停用/ })).toHaveCount(0)
  await expect(memberPreview).toBeVisible()
  expect(calls).toEqual([])
  await memberPreview.click()
  await expect(page.getByRole('alert')).toContainText('无法预览此地图服务')
  expect(calls).toEqual(['GetCapabilities'])
  allowed = true
  await memberPreview.click()
  await expectRenderedMap()
  await expect(page.getByRole('alert')).toHaveCount(0)
  imageDenied = true
  await page.getByRole('dialog').locator('.ol-zoom-in').click()
  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(page.getByRole('alert')).toContainText('无法预览此地图服务')
  expect(calls).toEqual(['GetCapabilities', 'GetCapabilities', 'GetMap', 'GetMap'])
  draft.offline = true
  await page.reload()
  await detail.getByRole('tab', { name: '调用与测试' }).click()
  await expect(detail.getByRole('textbox')).toHaveValue(wmsURL)
  await expect(memberPreview).toHaveCount(0)
})

test('catalog groups published maps with registered WMS and keeps their identities separate', async ({ page }) => {
  const map = {
    id: 49, title: 'Private rail', name: 'private-rail', map_name: 'rail', serving_engine_id: 9, source_item_id: 53,
    published: true, service_owner: false, can_manage: false, wms_url: 'https://example.test/wms/private-rail'
  }
  await page.route('**/api/v1/service/maps', route => route.fulfill({ json: { data: [
    map, { ...map, id: 50, title: 'Offline rail', offline: true }, { ...map, id: 51, title: 'Draft rail', published: false }
  ] } }))
  await page.route('**/api/v1/service/registered?*', route => route.fulfill({ json: {
    data: [{ ...registered, service_type: 'wms' }], total: 1
  } }))
  await page.route('**/api/v1/service/serving-engines?service_type=map', route => route.fulfill({ json: { data: [] } }))
  await page.route('**/api/v1/meta/items/53', route => route.fulfill({ status: 403, json: {} }))
  await page.route('**/api/v1/service/application-access/map/49', route => route.fulfill({ json: { can_manage: false } }))
  await page.goto(`${standaloneURL}#/catalog?tab=wms`)
  await expect(page.getByRole('heading', { name: registered.title })).toBeVisible()
  await expect(page.locator('.service-card').filter({ hasText: 'Offline rail' })).toContainText('已停用')
  await expect(page.getByText('Draft rail')).toHaveCount(0)
  const opened = page.waitForResponse('**/api/v1/service/application-access/map/49')
  await page.getByRole('heading', { name: map.title }).click()
  await opened
  await expect(page).toHaveURL(`${standaloneURL}#/maps/49`)
  await expect(page.getByRole('tab', { name: '来源与配置' })).toHaveCount(0)
  await expect(page.getByText('53', { exact: true })).toHaveCount(0)
  await expect(page.getByText('数据引擎名称')).toHaveCount(0)
  await expect(page.getByRole('tab', { name: '应用调用权' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /停用|自测/ })).toHaveCount(0)
  await page.goBack()
  await expect(page.getByRole('tab', { name: 'WMS 服务' })).toHaveAttribute('aria-selected', 'true')
})

test('tile search uses the search endpoint and restores the filtered page after viewing details', async ({ page }) => {
  const requests = []
  const tiles = { id: 64, title: 'Road tiles', service_name: 'roads', status: 'active', protocols: {}, layers: [] }
  await page.route('**/api/v1/service/tile/search?*', route => {
    const params = Object.fromEntries(new URL(route.request().url()).searchParams)
    requests.push(params)
    return route.fulfill({ json: { data: [{ ...tiles, title: params.offset === '0' ? 'First tiles' : tiles.title }], total: 21 } })
  })
  await page.route('**/api/v1/service/tile/64', route => route.fulfill({ json: tiles }))
  await page.goto(`${standaloneURL}#/tile`)
  const list = page.getByTestId('tile-service-list')
  await expect(list).toHaveAttribute('data-load-state', 'loaded')
  const search = list.getByRole('textbox', { name: /搜索/ })
  await search.fill('roads')
  await search.press('Enter')
  await expect(list.getByText('First tiles')).toBeVisible()
  await list.locator('.el-pager').getByText('2', { exact: true }).click()
  await expect(list.getByText(tiles.title)).toBeVisible()
  await list.getByRole('button', { name: '详情' }).click()
  await page.getByRole('button', { name: '← 返回' }).click()
  await expect(search).toHaveValue('roads')
  await expect(list.getByText(tiles.title)).toBeVisible()
  await search.fill('roads 2')
  await search.press('Enter')
  await expect(list.getByText('First tiles')).toBeVisible()
  expect(requests).toEqual(['0', '20', '20', '0'].map((offset, index) => ({
    offset, limit: '20', keyword: index === 3 ? 'roads 2' : 'roads'
  })))
})

test('switching definition lists uses the new service kind and displays its own configuration and endpoint', async ({ page }) => {
  const graph = {
    id: 3, service_name: 'network', title: 'City graph', engine_id: 42, status: 'active',
    config_type: 'shape', node_shape: 'Station', endpoints: { execute: 'https://example.test/graph/network' }
  }
  await page.route('**/api/v1/service/graph?*', route => route.fulfill({ json: { data: [graph], total: 1 } }))
  await page.route('**/api/v1/service/graph/3', route => route.fulfill({ json: graph }))
  await page.goto(`${standaloneURL}#/query-services`)
  await expect(page.getByTestId('query-service-list')).toHaveAttribute('data-load-state', 'loaded')
  await page.getByRole('menuitem', { name: '图查询服务' }).click()
  await page.getByRole('row').filter({ hasText: graph.title }).getByRole('button', { name: '详情' }).click()
  await expect(page.getByText('42', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: '来源与配置' }).click()
  await expect(page.getByText('Station', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: '调用与测试' }).click()
  await expect(page.locator('.endpoint')).toHaveText('POST ' + graph.endpoints.execute)
  await expect(page.getByRole('tab', { name: '应用调用权' })).toHaveCount(0)
})

async function openMapAccess(page, access, overrides = {}) {
  const service = {
    id: 1, name: 'mapserver-item-53', title: 'MapServer 53', map_name: 'points', source_item_id: 53,
    serving_engine_id: 9, published: true, service_owner: true, can_manage: true, ...overrides
  }
  await page.route('**/api/v1/service/maps', route => route.fulfill({ json: { data: [service] } }))
  await page.route('**/api/v1/service/serving-engines?service_type=map', route => route.fulfill({ json: { data: [] } }))
  await page.route('**/api/v1/meta/items/53', route => route.fulfill(access === 'sources'
    ? { json: { id: 53, engine_id: 2, engine_name: 'Business', full_name: 'public.points' } }
    : { status: 403, json: {} }))
  await page.goto(standaloneURL + '?access=' + access + '#/maps/1')
  await expect(page.getByRole('heading', { name: service.title })).toBeVisible()
  return service
}

for (const kind of ['WMS', 'query']) test(`${kind} member grants are lazy and independent of application grants for the same ID`, async ({ page }) => {
  const calls = []
  const path = kind === 'WMS' ? '**/api/v1/service/maps/1/access-grants' : '**/api/v1/service/query/41/access-grants'
  let granted = false
  const user = { membership_id: '2', display_name: '户外开发者', username: 'outdoor' }
  await page.route(path + '/member-search', route => {
    expect(route.request().method()).toBe('POST')
    const { search } = route.request().postDataJSON()
    expect(['户外', 'outdoor']).toContain(search)
    return route.fulfill({ json: [user, ...['0', '02', '2/3', '4294967296'].map(membership_id => ({ ...user, membership_id }))] })
  })
  await page.route(path, route => {
    expect(route.request().method()).toBe('GET')
    calls.push('GET')
    return route.fulfill({ json: { data: granted ? [{ ...user, granted_at: '2026-10-20T12:30:00Z' }] : [] } })
  })
  await page.route(path + '/2', route => {
    const method = route.request().method()
    expect(method).toBe(granted ? 'DELETE' : 'PUT')
    granted = method === 'PUT'
    calls.push(method)
    return route.fulfill({ status: 204 })
  })
  if (kind === 'WMS') {
    await openMapAccess(page, 'both')
  } else {
    await page.route('**/api/v1/system/engine-catalog/engines', route => route.fulfill({ json: [] }))
    await page.route('**/api/v1/service/query/41', route => route.fulfill({ json: {
      id: 41, created_by: 3, can_manage: true, service_owner: true, title: 'My query', service_name: 'my_query', status: 'active', config_type: 'sql',
      sql_query: 'SELECT 1', named_parameters: [], protocols: {}, endpoints: {}
    } }))
    await page.route('**/api/v1/service/application-access/query/41', route => route.fulfill({ json: {
      owner: true, can_manage: true, applications: []
    } }))
    await page.goto(standaloneURL + '?access=both#/query-services/41')
  }
  const apps = page.getByRole('tab', { name: '应用调用权' })
  const members = page.getByRole('tab', { name: '成员调用权' })
  await apps.click()
  await expect(page.getByText('暂无已授权应用')).toBeVisible()
  expect(calls).toEqual([])
  await members.click()
  const empty = page.getByText('暂无已授权成员')
  await expect(empty).toBeVisible()
  const field = page.getByRole('combobox', { name: '按姓名或账号搜索成员' })
  const grant = page.getByRole('button', { name: '授予调用权' })
  await field.fill('户外')
  await expect(grant).toBeDisabled()
  await expect(page.getByRole('option')).toHaveText(['户外开发者 · outdoor · 2'])
  const option = page.getByRole('option', { name: '户外开发者 · outdoor · 2' })
  await option.click()
  await expect(page.getByRole('tabpanel', { name: '成员调用权' }).locator('.member-picker')).toContainText('户外开发者 · outdoor · 2')
  await expect(grant).toBeEnabled()
  await field.fill('outdoor')
  await expect(grant).toBeDisabled()
  await option.click()
  await grant.click()
  const row = page.getByRole('row').filter({ hasText: '2026' })
  for (const text of ['户外开发者', 'outdoor', '2']) await expect(row.getByText(text, { exact: true })).toBeVisible()
  await field.fill('outdoor')
  await expect(option).toHaveClass(/is-disabled/)
  await expect(grant).toBeDisabled()
  await field.press('Escape')
  await apps.click()
  await expect(page.getByText('暂无已授权应用')).toBeVisible()
  await members.click()
  await row.getByRole('button', { name: '撤销' }).click()
  await page.getByRole('button', { name: '取消', exact: true }).click()
  expect(calls).toEqual(['GET', 'PUT', 'GET'])
  await row.getByRole('button', { name: '撤销' }).click()
  await page.getByRole('button', { name: '确定', exact: true }).click()
  await expect(empty).toBeVisible()
  expect(calls).toEqual(['GET', 'PUT', 'GET', 'DELETE', 'GET'])
})

test('WMS member lookup ignores late matches and keeps unresolved grants revocable', async ({ page }) => {
  const path = '**/api/v1/service/maps/1/access-grants'
  const grant = { membership_id: '12', granted_at: '2026-10-20T12:30:00Z' }
  await page.route(path, route => route.fulfill({ json: { data: [grant] } }))
  let release
  const pending = new Promise(resolve => { release = resolve })
  const search = path + '/member-search'
  await page.route(search, async route => {
    const { search: term } = route.request().postDataJSON()
    if (term === 'old') await pending
    return route.fulfill({ json: [{ membership_id: term === 'old' ? '8' : '9', username: term }] })
  })
  await openMapAccess(page, 'members')
  await page.getByRole('tab', { name: '成员调用权' }).click()
  const row = page.getByRole('row').filter({ hasText: '2026' })
  await expect(row.getByText('12', { exact: true })).toBeVisible()
  await expect(row.getByRole('button', { name: '撤销' })).toBeEnabled()
  const field = page.getByRole('combobox', { name: '按姓名或账号搜索成员' })
  const first = page.waitForRequest(search)
  await field.fill('old')
  await first
  await field.fill('new')
  const options = page.getByRole('option')
  await expect(options).toHaveText(['new · 9'])
  const late = page.waitForResponse(search)
  release()
  await (await late).finished()
  await expect(options).toHaveText(['new · 9'])
  await expect(page.getByRole('button', { name: '授予调用权' })).toBeDisabled()
})

test('offline WMS publisher with only member permission can refresh after failure and sees rejected grants', async ({ page }) => {
  let first = true
  await page.route('**/api/v1/service/maps/1/access-grants', route => {
    if (!first) return route.fulfill({ json: { data: [] } })
    first = false
    return route.fulfill({ status: 503, json: {} })
  })
  await page.route('**/api/v1/service/maps/1/access-grants/9', route => {
    expect(route.request().method()).toBe('PUT')
    return route.fulfill({ status: 403, json: {} })
  })
  await openMapAccess(page, 'members', { offline: true })
  await page.getByRole('tab', { name: '成员调用权' }).click()
  await expect(page.getByRole('tab', { name: '应用调用权' })).toHaveCount(0)
  await expect(page.getByText('无法读取成员授权，请刷新列表。')).toBeVisible()
  await expect(page.getByText('暂无已授权成员')).toHaveCount(0)
  await page.getByRole('button', { name: '刷新' }).click()
  await expect(page.getByText('暂无已授权成员')).toBeVisible()
  await page.route('**/api/v1/service/maps/1/access-grants/member-search', route => route.fulfill({
    json: [{ membership_id: '9', display_name: '项目成员', username: 'worker' }]
  }))
  await page.getByRole('combobox', { name: '按姓名或账号搜索成员' }).fill('worker')
  await page.getByRole('option', { name: '项目成员 · worker · 9' }).click()
  await page.getByRole('button', { name: '授予调用权' }).click()
  await expect(page.getByText(/请确认成员在当前租户有效/)).toBeVisible()
  await expect(page.getByRole('button', { name: '撤销' })).toHaveCount(0)
})

for (const [name, access, flags] of [
  ['draft', 'both', { published: false }],
  ['application manager who did not publish', 'both', { service_owner: false, can_manage: false }],
  ['publisher without member permission', 'apps', {}]
]) {
  test('no member access tab or requests for ' + name, async ({ page }) => {
    const requests = []
    page.on('request', req => {
      if (/\/(access-grants|application-access)\b/.test(req.url())) requests.push(new URL(req.url()).pathname)
    })
    await openMapAccess(page, access, flags)
    if (flags.can_manage === false) await expect(page.getByRole('button', { name: '编辑基本信息' })).toHaveCount(0)
    if (flags.published === false) {
      await expect(page.getByRole('tab', { name: '应用调用权' })).toHaveCount(0)
      expect(requests).toEqual([])
    } else {
      await page.getByRole('tab', { name: '应用调用权' }).click()
      expect(requests).toEqual(['/api/v1/service/application-access/map/1'])
    }
    await expect(page.getByRole('tab', { name: '成员调用权' })).toHaveCount(0)
  })
}

test('query application manager can search active consumers but cannot delegate management', async ({ page }) => {
  await page.route(url => url.pathname === '/api/v1/system/engine-catalog/engines', route => route.fulfill({ json: [] }))
  await page.route('**/api/v1/service/query/41', route => route.fulfill({ json: {
    id: 41, title: 'Managed query', service_name: 'managed_query', status: 'active', config_type: 'sql',
    sql_query: 'SELECT 1', named_parameters: [], protocols: {}, endpoints: {}
  } }))
  await page.route('**/api/v1/service/application-access/query/41', route => route.fulfill({ json: {
    owner: false, can_manage: true, applications: [
      { id: '2', name: '山行', active: true, granted: false },
      { id: '3', name: '山行旧版', active: false, granted: true }
    ]
  } }))
  await page.goto(standaloneURL + '#/query-services/41')
  await page.getByRole('tab', { name: '应用调用权' }).click()
  await expect(page.getByText(/调用授权管理者/)).toHaveCount(0)
  const row = page.getByRole('row').filter({ hasText: '山行旧版' })
  await expect(row).toContainText('已暂停')
  await expect(row.getByRole('button', { name: '撤销' })).toBeEnabled()
  const consumer = page.getByRole('combobox', { name: '按应用名称搜索 API 消费方' })
  await page.getByText('按应用名称搜索 API 消费方', { exact: true }).click()
  await consumer.fill('山行')
  await expect(page.getByRole('option')).toHaveText(['山行 · 2'])
})

test('service owner selects application managers by username and removes the same membership', async ({ page }) => {
  const path = '**/api/v1/service/application-access/map/1'
  const manager = { membership_id: '7', display_name: '同名用户', username: 'alpha' }
  let managers = []
  await page.route(path, route => route.fulfill({ json: { owner: true, can_manage: true, managers } }))
  await page.route(path + '/member-search', route => {
    expect(route.request().postDataJSON()).toEqual({ search: 'alpha' })
    return route.fulfill({ json: [manager, { ...manager, membership_id: '8', username: 'alpha2' }] })
  })
  await page.route(path + '/managers/7', route => {
    expect(route.request().method()).toBe(managers.length ? 'DELETE' : 'PUT')
    managers = managers.length ? [] : [manager]
    return route.fulfill({ status: 204 })
  })
  await openMapAccess(page, 'apps')
  await page.getByRole('tab', { name: '应用调用权' }).click()
  await page.getByText('调用授权管理者 · 0').click()
  await page.getByRole('combobox', { name: '按姓名或账号搜索成员' }).fill('alpha')
  await page.getByRole('option', { name: '同名用户 · alpha · 7' }).click()
  await page.getByRole('button', { name: '指定管理者' }).click()
  await expect(page.getByText('调用授权管理者 · 1')).toBeVisible()
  await expect(page.locator('details').getByText('同名用户 · alpha · 7')).toBeVisible()
  await page.getByRole('button', { name: '移除', exact: true }).click()
  await expect(page.getByText('调用授权管理者 · 0')).toBeVisible()
})

test('MapServer 53 owner delegates management and transfers without making a call grant', async ({ page }) => {
  const path = '**/api/v1/service/management/map/1'
  const user = { membership_id: '2', display_name: '户外开发者', username: 'outdoor' }
  const changes = []
  await page.route(path, route => route.fulfill({ json: {
    owner: true, initial_principal: '3', managers: changes.length ? [user] : []
  } }))
  await page.route(path + '/member-search', route => {
    expect(route.request().postDataJSON()).toEqual({ search: 'outdoor' })
    return route.fulfill({ json: [user] })
  })
  for (const target of ['managers', 'owner']) {
    await page.route(path + '/' + target + '/2', route => {
      expect(route.request().method()).toBe('PUT')
      changes.push(target)
      return route.fulfill({ status: 204 })
    })
  }
  await openMapAccess(page, 'both')
  await page.getByRole('tab', { name: '服务管理' }).click()
  const choose = async () => {
    await page.getByRole('combobox', { name: '按姓名或账号搜索成员' }).fill('outdoor')
    await page.getByRole('option', { name: '户外开发者 · outdoor · 2' }).click()
  }
  await choose()
  const assign = page.getByRole('button', { name: '添加管理者' })
  await assign.click()
  await expect(page.getByRole('row').filter({ hasText: 'outdoor' })).toBeVisible()
  await choose()
  await expect(assign).toBeDisabled()
  await page.getByRole('button', { name: '移交负责人' }).click()
  await page.locator('.el-popconfirm').getByRole('button', { name: '移交负责人' }).click()
  await expect(page.getByRole('heading', { name: '地图服务', exact: true })).toBeVisible()
  expect(changes).toEqual(['managers', 'owner'])
})

const sourceRevision = '68d7a5a0-32c8-43fc-bb12-2f5aee8e687c'
for (const kind of ['map', 'query']) test(kind + ' service source grants check the bound revision only on demand', async ({ page }) => {
  const record = { engine_id: 2, item_id: 53, service_id: kind === 'map' ? 1 : 41, service_type: kind,
    revision: sourceRevision, issued_at: '2026-01-01T00:00:00Z', issuer_id: '31' }
  let reads = 0
  await page.route('**/api/v1/system/engines/2/access_grants/service-sources?item_id=53', route => {
    expect(route.request().method()).toBe('GET')
    reads++
    if (reads === 3) return route.fulfill({ status: 403, json: {} })
    return route.fulfill({ json: [
      { ...record, revision: sourceRevision.replace('68d7', '78d7') },
      { ...record, service_type: kind === 'map' ? 'query' : 'map', revision: sourceRevision.replace('68d7', '88d7') },
      ...(reads === 1 || reads === 4 ? [{ ...record, revoked_at: '2026-02-01T00:00:00Z' }] : [])
    ] })
  })
  if (kind === 'map') {
    await openMapAccess(page, 'sources', { source_revision: sourceRevision })
  } else {
    await page.route('**/api/v1/system/engine-catalog/engines', route => route.fulfill({ json: [] }))
    await page.route('**/api/v1/service/query/41', route => route.fulfill({ json: {
      id: 41, created_by: 3, can_manage: true, service_owner: true, title: 'My query', service_name: 'my_query',
      status: 'active', config_type: 'table', source_revision: sourceRevision, engine_id: 2,
      schema_name: 'public', table_name: 'points', data_config: { source_snapshot: { source: { item_id: 53 } } },
      named_parameters: [], protocols: {}, endpoints: {}
    } }))
    await page.route('**/api/v1/service/application-access/query/41', route => route.fulfill({ json: {
      owner: true, can_manage: true, applications: []
    } }))
    await page.goto(standaloneURL + '?access=sources#/query-services/41')
  }
  const configuration = page.getByRole('tab', { name: '来源与配置' })
  await expect(configuration).toBeVisible()
  expect(reads).toBe(0)
  await configuration.click()
  const grant = page.getByTestId('service-source-grant')
  await expect(grant).toContainText(sourceRevision)
  await expect(grant).toContainText('已撤销')
  const refresh = grant.getByRole('button', { name: '刷新' })
  await refresh.click()
  await expect(grant).toContainText('暂时无法核对授权记录')
  await refresh.click()
  await expect(grant).toContainText('无权查看授权记录')
  const openAuthorization = grant.getByRole('button', { name: '前往数据授权' })
  await expect(openAuthorization).toHaveCount(0)
  await refresh.click()
  await expect(openAuthorization).toBeVisible()
  expect(reads).toBe(4)
  await page.route('**/system/engines/2?tab=data-authorization', route => route.fulfill({ contentType: 'text/html', body: '<main>Data authorization</main>' }))
  await openAuthorization.click()
  await expect(page).toHaveURL(/\/system\/engines\/2\?tab=data-authorization$/)
})

test('service source grants keep the binding visible to managers without grant read permission', async ({ page }) => {
  await openMapAccess(page, 'members', { source_revision: sourceRevision })
  await page.getByRole('tab', { name: '来源与配置' }).click()
  const grant = page.getByTestId('service-source-grant')
  await expect(grant).toContainText(sourceRevision)
  await expect(grant).toContainText('无权查看授权记录')
  await expect(grant.getByRole('button')).toHaveCount(0)
})

test('map manager can edit only the title and keeps input until explicitly reloading a conflict', async ({ page }) => {
  const writes = []
  await page.route('**/api/v1/service/maps/1/title', route => {
    expect(route.request().method()).toBe('PUT')
    writes.push(route.request().postDataJSON())
    if (writes.length === 2) return route.fulfill({ status: 409, json: { error_code: 'resource_version_conflict' } })
    Object.assign(map, { title: writes[0].title, version: 5 })
    return route.fulfill({ json: map })
  })
  const map = await openMapAccess(page, 'members', { version: 4, service_owner: false })
  const edit = page.getByRole('button', { name: '编辑基本信息' })
  const dialog = page.getByRole('dialog', { name: '编辑基本信息' })
  const title = dialog.getByRole('textbox', { name: '服务标题' })
  await edit.click()
  await title.fill('  ')
  await expect(dialog.getByRole('button', { name: '保存' })).toBeDisabled()
  await title.fill('地图 A')
  await dialog.getByRole('button', { name: '保存' }).click()
  await expect(page.getByRole('heading', { name: '地图 A' })).toBeVisible()
  await edit.click()
  await title.fill('地图 B')
  await dialog.getByRole('button', { name: '保存' }).click()
  await expect(dialog.getByText(/当前输入已保留/)).toBeVisible()
  await expect(title).toHaveValue('地图 B')
  await expect(dialog.getByRole('button', { name: '保存' })).toHaveCount(0)
  Object.assign(map, { title: '最新标题', version: 6 })
  await dialog.getByRole('button', { name: '重新加载' }).click()
  await expect(page.getByRole('heading', { name: '最新标题' })).toBeVisible()
  expect(writes).toEqual([{ version: 4, title: '地图 A' }, { version: 5, title: '地图 B' }])
})

test('editing query information excludes data, protocols, status and access', async ({ page }) => {
  const query = {
    id: 41, version: 7, can_manage: true, service_name: 'my_query', title: '示例', description: '测试',
    keywords: ['示例'], status: 'active', config_type: 'table', named_parameters: [], protocols: {}, endpoints: {}
  }
  await page.route('**/api/v1/system/engine-catalog/engines', route => route.fulfill({ json: [] }))
  await page.route('**/api/v1/service/query/41', route => {
    if (route.request().method() === 'GET') return route.fulfill({ json: query })
    expect(route.request().method()).toBe('PUT')
    const body = route.request().postDataJSON()
    expect(body).toEqual({ version: 7, title: '查询 A', description: '新的描述', keywords: ['示例', '数据'] })
    return route.fulfill({ json: { ...query, ...body, version: 8 } })
  })
  await page.goto(standaloneURL + '?access=members#/query-services/41')
  await page.getByRole('button', { name: '编辑基本信息' }).click()
  const dialog = page.getByRole('dialog', { name: '编辑基本信息' })
  await dialog.getByRole('textbox', { name: '服务标题' }).fill(' 查询 A ')
  await dialog.getByRole('textbox', { name: '服务描述' }).fill('新的描述')
  const keywords = dialog.getByRole('combobox')
  await keywords.fill('数据')
  await keywords.press('Enter')
  await dialog.getByRole('button', { name: '保存' }).click()
  await expect(page.getByRole('heading', { name: '查询 A' })).toBeVisible()
  await expect(page.getByText('新的描述', { exact: true })).toBeVisible()
})

test('stale offline action reloads explicitly without retrying the write', async ({ page }) => {
  const map = await openMapAccess(page, 'members', { version: 11 })
  let calls = 0
  await page.route('**/api/v1/service/maps/1/offline', route => {
    calls++
    expect(route.request().postDataJSON()).toEqual({ version: 11 })
    Object.assign(map, { version: 12, offline: true })
    return route.fulfill({ status: 409, json: { error: '版本冲突', error_code: 'resource_version_conflict' } })
  })
  await page.getByRole('button', { name: '停用', exact: true }).click()
  await page.getByRole('button', { name: '重新加载' }).click()
  await expect(page.getByRole('button', { name: '恢复', exact: true })).toBeVisible()
  expect(calls).toBe(1)
})

test('query drafts keep the live definition and require fresh scope and audience confirmation', async ({ page }) => {
  const query = {
    id: 41, version: 7, can_manage: true, service_name: 'my_query', title: '原服务', status: 'active',
    config_type: 'table', named_parameters: [], protocols: {}, endpoints: {},
    data_config: { allowed_fields: ['id'] },
    draft: { version: 7, revision: 'candidate', changes: { title: '新版本', public_access: true, data_config: { allowed_fields: ['id', 'name'] } } }
  }
  await page.route('**/api/v1/system/engine-catalog/engines', route => route.fulfill({ json: [] }))
  await page.route('**/api/v1/service/application-access/query/41', route => route.fulfill({ json: { can_manage: true, applications: [] } }))
  await page.route('**/api/v1/service/query/41', route => {
    expect(route.request().method()).toBe('GET')
    return route.fulfill({ json: query })
  })
  let reviews = 0
  let writes = 0
  await page.route('**/api/v1/service/query/41/draft/review', route => {
    expect(route.request().postDataJSON()).toEqual({ version: 7, revision: 'candidate' })
    return route.fulfill({ json: { expanded: true, members: 1, applications: 2, public: true, token: 'review-' + ++reviews } })
  })
  await page.route('**/api/v1/service/query/41/draft/publish', route => {
    expect(route.request().postDataJSON()).toEqual({
      version: 7, revision: 'candidate', token: 'review-' + reviews,
      confirm_scope: true, confirm_members: true, confirm_applications: true, confirm_public: true
    })
    if (++writes === 1) return route.fulfill({ status: 409, json: { error_code: 'resource_version_conflict' } })
    Object.assign(query, { version: 8, title: '新版本', draft: undefined })
    return route.fulfill({ status: 204 })
  })
  await page.goto(standaloneURL + '?access=both#/query-services/41')
  for (let i = 0; i < 2; i++) {
    await expect(page.getByRole('heading', { name: '原服务' })).toBeVisible()
    await page.getByRole('button', { name: '核对并发布' }).click()
    const dialog = page.getByRole('dialog', { name: '核对并发布' })
    const submit = dialog.getByRole('button', { name: '确认发布' })
    await expect(dialog.getByText('id', { exact: true })).toBeVisible()
    await expect(dialog.getByText('id, name', { exact: true })).toBeVisible()
    const boxes = dialog.getByRole('checkbox')
    await expect(boxes).toHaveCount(4)
    for (const checkbox of await boxes.all()) {
      await expect(checkbox).not.toBeChecked()
      await expect(submit).toBeDisabled()
      await checkbox.locator('xpath=ancestor::label').click()
    }
    await submit.click()
    if (!i) await expect(page.getByText(/授权名单已变化/)).toBeVisible()
  }
  await expect(page.getByRole('heading', { name: '新版本' })).toBeVisible()
  await expect(page.getByText('待发布草稿')).toHaveCount(0)
  expect(writes).toBe(2)
})

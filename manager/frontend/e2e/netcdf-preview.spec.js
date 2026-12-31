import { expect, test } from '@playwright/test'
import { managerAuthContext } from './managerAuthContext.js'

for (const lang of ['zh-cn', 'en']) test(`NetCDF slices preserve exact values, indices and source-change rejection (${lang})`, async ({ page }) => {
  const locator = 'addp://engine/14/path/grid.nc?type=file&item_id=30'
  const rootLocator = 'addp://engine/14/path/?type=server&node_id=1'
  const item = { id: locator, locator, label: 'grid.nc', type: 'file', hasChildren: false }
  const root = { id: rootLocator, locator: rootLocator, label: 'NetCDF fixture', type: 'server', hasChildren: true, children: [item] }
  const variable = { value_mode: 'raw_storage', name: '/temperature', type: 'Int64', dimensions: [{ name: '/time', size: '2' }, { name: '/y', size: '3' }, { name: '/x', size: '4' }], attributes: { units: { values: ['K'] }, calendar: { values: ['360_day'] } }, slice_supported: true }
  // Meta owns the canonical child name and removes duplicated protocol keys
  // from native. The Runtime's slice response still has a variable name.
  const { name: _name, ...nativeVariable } = variable
  const spatial = lang === 'en' ? { footprint: { type: 'Feature', properties: {}, geometry: { type: 'Polygon', coordinates: [[[117, 27], [117.001, 27], [117.001, 27.001], [117, 27.001], [117, 27]]] } } } : null
  let version = 'sha256:' + '1'.repeat(64)
  let viewState = { basic_preview: { table: { page_size: 40 } } }
  let failNext = false
  const slices = []
  const parentReads = []
  const errors = []
  const previewResponses = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('response', response => {
    const url = new URL(response.url())
    if (url.pathname.endsWith('/manager/preview')) {
      previewResponses.push({ status: response.status(), hasGridSlice: url.searchParams.has('grid_slice') })
    }
  })
  await page.addInitScript(lang => localStorage.setItem('addp-lang', lang), lang)
  const json = (route, body, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
  if (lang !== 'en') await page.route('**/plugins/manifest.json', route => json(route, { scripts: ['/plugins/grid-file-preview.js'] }))
  await page.route('**/api/v1/**', route => {
    const url = new URL(route.request().url()), path = url.pathname
    if (path.endsWith('/system/refresh')) return json(route, { access_token: 'netcdf-e2e', expires_in: 3600 })
    if (path.endsWith('/system/users/me')) return json(route, { id: '1', display_name: 'test', local_account: { username: 'test' } })
    if (path.endsWith('/system/auth/context')) return json(route, managerAuthContext)
    if (path.endsWith('/manager/engines')) return json(route, { data: [{ id: 14, name: root.label, engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online' }] })
    if (path.endsWith('/ancestors')) return json(route, { target_locator: locator, ancestors: [{ ...root, children: [] }, item] })
    if (path.endsWith('/meta/resource-tree/14') || path.endsWith('/meta/resource-tree/14/node')) return json(route, root)
    if (path.endsWith('/manager/preview-state/view-state')) {
      const patch = route.request().postDataJSON()
      expect(patch.locator).toBe(locator)
      expect(patch.view_state.basic_preview.table).toEqual({ page_size: 40 })
      viewState = patch.view_state
      return json(route, {})
    }
    if (path.endsWith('/manager/preview-state')) return json(route, { view_state: viewState })
    if (path.endsWith('/manager/preview')) {
      if (url.searchParams.has('grid_slice')) {
        expect([...url.searchParams.keys()].sort()).toEqual(['grid_slice', 'locator'])
        const selection = JSON.parse(url.searchParams.get('grid_slice')); slices.push(selection)
        if (failNext) return json(route, { error: lang === 'en' ? 'Source changed; refresh metadata' : '源文件已变化，请刷新元数据', error_code: 'preview_source_refresh_required' }, 409)
        const [row, column] = selection.axes
        const fixed = variable.dimensions.find(d => d.name !== row && d.name !== column).name
        const offsets = Array.from({ length: selection.height }, (_, y) => Array.from({ length: selection.width }, (_, x) => {
          const index = { [row]: selection.y + y, [column]: selection.x + x, [fixed]: selection.indices[0] }
          return index['/time'] * 12 + index['/y'] * 4 + index['/x']
        }))
        const values = offsets.map(row => row.map(i => String(9007199254740993n + BigInt(i))))
        const valid = offsets.map(row => row.map(i => i !== 6))
        return json(route, { preview_type: 'object', data: { mode: 'object', object: { content: { kind: 'grid_slice', json: { selection, values, valid, variable, spatial: row === '/y' && column === '/x' ? spatial : null, value_mode: 'raw_storage' } } } } })
      }
      parentReads.push(url.searchParams.get('child_name') || '')
      if (url.searchParams.has('child_name')) return json(route, { error: 'Array reads require an explicit grid_slice', error_code: 'grid_slice_selection_invalid' }, 400)
      return json(route, { preview_type: 'object', data: { mode: 'object', object: { attributes: { format_info: { netcdf: { source_version: version } }, item: { format: 'netcdf', data_type: 'container', layout: 'single' }, type_info: { container: { child_count: 1, children: [{ name: '/temperature', child_kind: 'array', data_type: 'media', native: nativeVariable }] } } }, content: { kind: 'container', json: { format: 'netcdf', default_child: lang === 'en' ? '/temperature' : '', children: [{ name: '/temperature', key: '/temperature', child_kind: 'array', data_type: 'media', native: nativeVariable }] } } } } })
    }
    if (path.endsWith('/quick-view')) return json(route, { is_scanned: true, data_type: 'container', format: 'netcdf', actions: [] })
    return json(route, {})
  })
  await page.goto('/data-explorer?locator=' + encodeURIComponent(locator))
  await expect(page.getByTestId('grid-variable-details')).toContainText('360_day')
  await page.getByTestId('read-grid-slice').click()
  await expect(page.locator('td[data-raw="9007199254740993"]')).toHaveText('9007199254740993')
  await expect(page.locator('td[data-raw="9007199254740999"]')).toHaveAttribute('data-valid', 'false')
  if (spatial) await expect(page.locator('.geojson-preview')).toBeVisible()
  else await expect(page.getByTestId('grid-no-location')).toBeVisible()
  const grid = page.getByTestId('grid-slice-result')
  expect(await grid.evaluate(element => element.clientHeight >= element.querySelector('table').getBoundingClientRect().height)).toBe(true)
  await grid.scrollIntoViewIfNeeded()
  await expect(grid.locator('td').last()).toBeInViewport()
  const indexInput = page.locator('.grid-controls .el-input-number').first().locator('input')
  await indexInput.fill('1'); await indexInput.press('Tab')
  await expect(page.getByTestId('grid-slice-result')).toHaveCount(0)
  await page.getByTestId('read-grid-slice').click()
  await expect(page.locator('td[data-raw="9007199254741005"]')).toHaveText('9007199254741005')
  expect(slices[1].indices).toEqual([1])
  await page.locator('.grid-controls select').first().selectOption('/time')
  await page.locator('.grid-controls select').last().selectOption('diverging')
  const opacity = page.locator('.grid-controls input[type=range]')
  await opacity.focus()
  await opacity.press('ArrowLeft')
  await page.getByTestId('read-grid-slice').click()
  await expect.poll(() => viewState.basic_preview.grid?.show_slice).toBe(true)
  const saved = structuredClone(viewState.basic_preview.grid)
  expect(saved.selection.axes).toEqual(['/time', '/x'])
  expect(saved.palette).toBe('diverging')
  expect(saved.opacity).toBe(99)
  expect(saved.source_version).toBe(version)
  const beforeReload = slices.length
  await page.reload()
  await expect(page.getByTestId('grid-slice-result')).toBeVisible()
  expect(slices.slice(beforeReload)).toEqual([saved.selection])
  await expect(page.locator('.grid-controls select').last()).toHaveValue('diverging')
  await expect(opacity).toHaveValue('99')
  failNext = true
  await page.getByTestId('read-grid-slice').click()
  await expect(page.getByTestId('grid-slice-result')).toHaveCount(0)
  await expect(page.locator('.grid-controls').locator('..')).toContainText(lang === 'en' ? 'Source changed' : '源文件已变化')
  version = 'sha256:' + '2'.repeat(64)
  const beforeReplacement = slices.length
  await page.reload()
  await expect(page.locator('.grid-controls select').first()).toHaveValue('/y')
  await expect(page.locator('.grid-controls select').last()).toHaveValue('sequential')
  await expect(page.getByTestId('grid-slice-result')).toHaveCount(0)
  expect(slices).toHaveLength(beforeReplacement)
  expect(parentReads).toEqual(['', '', ''])
  expect(previewResponses.filter(response => !response.hasGridSlice).every(response => response.status === 200)).toBe(true)
  expect(previewResponses.some(response => response.hasGridSlice && response.status === 200)).toBe(true)
  expect(previewResponses.some(response => response.hasGridSlice && response.status === 409)).toBe(true)
  expect(errors).toEqual([])
})

async function openGlobeFixture(page, depth = [400, 400.010009765625], compare = false, fine = false) {
  const locator = 'addp://engine/14/path/mantle.nc?type=file&item_id=31'
  const rootLocator = 'addp://engine/14/path/?type=server&node_id=1'
  const item = { id: locator, locator, label: 'mantle.nc', type: 'file', hasChildren: false }
  const root = { id: rootLocator, locator: rootLocator, label: 'Mantle fixture', type: 'server', hasChildren: true, children: [item] }
  const globe = { batch_supported: true, latitude: [-90, -30, 30, 90], longitude: [0, 90, 180, 270], depth }
  if (fine) {
    globe.latitude = Array.from({ length: 181 }, (_, i) => i - 90)
    globe.longitude = Array.from({ length: 360 }, (_, i) => i - 180)
  }
  const mantle = {
    preview: { view: 'mantle_sections', axis_roles: ['latitude', 'depth', 'longitude'] },
    type: 'Float32', value_mode: 'raw_storage', slice_supported: true,
    dimensions: [{ name: '/lat', size: String(globe.latitude.length) }, { name: '/z', size: String(depth.length) }, { name: '/lon', size: String(globe.longitude.length) }]
  }
  const children = [
    { name: '/vs', child_kind: 'array', data_type: 'media', native: mantle },
    { name: '/temperature', child_kind: 'array', data_type: 'media', native: { ...mantle, preview: { ...mantle.preview, view: 'geographic_map' } } }
  ]
  let state = {}
  let lastPoint
  const selections = [], batches = []
  const shaderErrors = []
  const treeReads = []
  page.on('console', message => {
    if (message.type() === 'error' && message.text().includes('THREE.WebGLProgram')) shaderErrors.push(message.text())
  })
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'en'))
  await page.route('**/plugins/manifest.json', route => route.fulfill({ json: { scripts: ['/plugins/grid-file-preview.js'] } }))
  await page.route('**/api/v1/**', route => {
    const request = route.request()
    const url = new URL(request.url()), path = url.pathname
    const send = json => route.fulfill({ json })
    if (path.endsWith('/system/refresh')) return send({ access_token: 'fixture', expires_in: 3600 })
    if (path.endsWith('/system/users/me')) return send({ id: '1', display_name: 'test', local_account: { username: 'test' } })
    if (path.endsWith('/system/auth/context')) return send(managerAuthContext)
    if (path.endsWith('/manager/engines')) return send({ data: [{ id: 14, name: root.label, engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online' }] })
    if (path.endsWith('/meta/items/by-catalog-path')) return send({
      engine_id: 14, id: 31, full_name: item.label, item_type: 'file', attributes: { item: { format: 'netcdf', layout: 'single' } }
    })
    if (path.includes('/meta/resource-tree/14')) treeReads.push([path.split('/').at(-1), url.searchParams.get('include_children')])
    if (path.endsWith('/ancestors')) return send({ target_locator: locator, ancestors: [root, item] })
    if (path.endsWith('/meta/resource-tree/14') || path.endsWith('/meta/resource-tree/14/node')) return send(root)
    if (path.endsWith('/manager/preview-state/view-state')) {
      state = request.postDataJSON().view_state
      return send({})
    }
    if (path.endsWith('/manager/preview-state')) return send({ view_state: state })
    if (path.endsWith('/manager/preview')) {
      const args = url.searchParams.get('grid_slice')
      if (args) {
        const request = JSON.parse(args)
        const source_version = 'sha256:' + '1'.repeat(64)
        const build = selection => {
          selections.push(selection)
          const { curtain, strides } = selection
          const width = curtain ? curtain.columns.length : selection.width
          const height = curtain ? curtain.depth_indices.length : selection.height
          const valueForLayer = (layer, col) => compare ? String((curtain ? curtain.columns[col][1] : selection.x) + layer / 10) : layer ? '0.042215000838041306' : '0.04221000149846077'
          const profile = !strides && !curtain && selection.axes[0] === '/z'
          if (!strides && !curtain && !profile) lastPoint = selection
          const values = Array.from({ length: height }, (_, row) => Array.from({ length: width }, (_, col) =>
            valueForLayer(curtain ? curtain.depth_indices[row] : profile ? selection.y + row : selection.indices[0], col)
          ))
          const valid = Array.from({ length: height }, () => Array(width).fill(true))
          return { selection, values, valid, source_version, value_mode: 'raw_storage', ...(strides ? { globe } : {}) }
        }
        if (request.batch) batches.push(request.batch)
        const json = request.batch ? { format: 'netcdf', schema_version: 'gdal.netcdf.batch/v1',
          source_version, slices: request.batch.map(build) } : build(request)
        return send({ preview_type: 'object', data: { mode: 'object', object: { content: { kind: 'grid_slice', json } } } })
      }
      return send({ preview_type: 'object', metadata: { locator }, data: { mode: 'object',
        item_meta: { full_name: item.label, item_type: 'file', attributes: [] }, object: {
        attributes: { item: { format: 'netcdf', data_type: 'container', layout: 'single' }, format_info: { netcdf: { source_version: 'sha256:' + '1'.repeat(64) } }, type_info: { container: { children } } },
        content: { kind: 'container', json: { format: 'netcdf', children } }
      } } })
    }
    return send({})
  })
  await page.goto('/data-explorer?locator=' + encodeURIComponent(locator))
  return { selections, batches, shaderErrors, treeReads, get state() { return state }, get lastPoint() { return lastPoint } }
}

test('NetCDF deep link and tree reselection reuse metadata without loading unrelated viewers', async ({ page }) => {
  const metadataReads = []
  const unrelatedViewers = []
  const deferred = new Set([
    'GaussianSplatPreview.vue', 'Model3DPreview.vue', 'PointCloudPreview.vue',
    'ThreeDTilesPreview.vue', 'S3MPreview.vue', 'LineageViewer.vue'
  ])
  page.on('request', request => {
    const path = new URL(request.url()).pathname
    if (path.endsWith('/meta/items/31')) metadataReads.push(request.url())
    const file = path.split('/').pop()
    if (deferred.has(file)) unrelatedViewers.push(file)
  })
  await openGlobeFixture(page)
  const globe = page.getByRole('button', { name: '3D globe' })
  await expect(globe).toBeVisible()
  const reread = page.waitForResponse(response => {
    const url = new URL(response.url())
    return url.pathname.endsWith('/manager/preview') && !url.searchParams.has('grid_slice')
  })
  await page.locator('.el-tree-node__content').filter({ hasText: 'mantle.nc' }).click()
  await (await reread).finished()
  await expect(globe).toBeVisible()
  expect(metadataReads).toEqual([])
  expect(unrelatedViewers).toEqual([])
})

for (const outcome of ['visible', 'hidden', 'revoked', 'switch', 'denied', 'stale']) {
  test(`direct NetCDF preview waits for the visible tree, one read per selection (${outcome})`, async ({ page }) => {
    await openGlobeFixture(page)
    await expect(page.getByRole('button', { name: '3D globe' })).toBeVisible()
    const tree = Promise.withResolvers()
    const reads = []
    const locator = 'addp://engine/14/path/mantle.nc?type=file&item_id=31'
    const other = 'addp://engine/14/path/other.nc?type=file&item_id=32'
    const routeFor = target => '/data-explorer?locator=' + encodeURIComponent(target)
    await page.route('**/api/v1/**', async route => {
      const url = new URL(route.request().url())
      const target = url.searchParams.get('locator')
      if (url.pathname.endsWith('/meta/items/by-catalog-path')) {
        if (outcome === 'denied') return route.fulfill({ status: 404, json: {} })
        if (outcome === 'stale') return route.fulfill({ json: {
          engine_id: 14, id: 33, full_name: 'mantle.nc', item_type: 'file',
          attributes: { item: { format: 'netcdf', layout: 'single' } }
        } })
      }
      if (url.pathname.endsWith('/ancestors')) {
        if (target === other) return route.fulfill({ status: 403, json: {} })
        await tree.promise
        if (outcome === 'hidden' || outcome === 'denied') return route.fulfill({ status: 404, json: {} })
      }
      if (url.pathname.endsWith('/manager/preview-state')) {
        reads.push('state')
        return route.fulfill({ json: { view_state: { basic_preview: { grid: { globe: {
          source_version: 'sha256:' + '1'.repeat(64), variable: '/vs', open: true, layer: 1,
          latitude: 30, longitude: 0, cell: [2, 0], sections: true
        } } } } } })
      }
      if (url.pathname.endsWith('/manager/preview')) {
        expect(target).toBe(locator)
        const request = JSON.parse(url.searchParams.get('grid_slice'))
        reads.push(request ? 'slice-' + (request.batch?.length ?? 1) : 'parent')
        if (outcome === 'revoked') return route.fulfill({ status: 404, json: {} })
      }
      return route.fallback()
    })
    const expected = outcome === 'denied' ? [] : ['parent', 'state']
    if (!['revoked', 'denied'].includes(outcome)) expected.push('slice-5')
    try {
      const checked = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/meta/items/by-catalog-path'))
      await page.reload()
      await (await checked).finished()
      if (outcome === 'stale') expect(reads).toEqual([])
      else await expect.poll(() => [...reads].sort()).toEqual(expected.sort())
      await expect(page.locator('.netcdf-globe')).toHaveCount(0)
      if (outcome === 'switch') {
        await page.evaluate(url => {
          history.pushState({ ...history.state, current: url }, '', url)
          window.dispatchEvent(new PopStateEvent('popstate', { state: history.state }))
        }, routeFor(other))
        await expect(page.getByTestId('preview-failure')).toContainText('No permission')
      }
    } finally {
      tree.resolve()
    }
    if (outcome === 'visible' || outcome === 'stale') {
      await expect(page.getByTestId('netcdf-globe-point')).toHaveText('0.042215000838041306 %')
      await expect(page.locator('.netcdf-globe .section-marker')).toHaveCount(2)
    } else {
      await expect(page.getByTestId('preview-failure')).toContainText(
        outcome === 'switch' ? 'No permission' : 'Resource unavailable')
      await expect(page.locator('.netcdf-globe')).toHaveCount(0)
    }
    expect([...reads].sort()).toEqual(expected.sort())
  })
}

for (const outcome of ['online', 'offline', 'error']) {
  test(`cold file URL overlaps ancestors with engine loading and gates preview (${outcome})`, async ({ page }) => {
    const fixture = await openGlobeFixture(page)
    const globe = page.getByRole('button', { name: '3D globe' })
    await expect(globe).toBeVisible()
    const engines = Promise.withResolvers()
    const reads = []
    let engineRequests = 0
    await page.route('**/manager/engines', async route => {
      engineRequests++
      await engines.promise
      if (outcome === 'online') return route.fallback()
      if (outcome === 'error') return route.fulfill({ status: 403, json: { error: 'denied' } })
      return route.fulfill({ json: { data: [{ id: 14, name: 'Mantle fixture', engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'offline' }] } })
    })
    page.on('request', request => {
      const url = new URL(request.url())
      if (url.pathname.endsWith('/manager/preview')) reads.push(url.searchParams.get('locator'))
    })
    try {
      await page.reload()
      await expect.poll(() => engineRequests).toBe(1)
      await expect.poll(() => fixture.treeReads).toEqual([['ancestors', 'true'], ['ancestors', 'true']])
      await expect(page.getByTestId('data-explorer')).toHaveAttribute('data-engine-load-state', 'loading')
      expect(reads).toEqual([])
    } finally {
      engines.resolve()
    }
    if (outcome === 'online') await expect(globe).toBeVisible()
    if (outcome === 'offline') await expect(page.locator('.engine-unavailable-panel')).toBeVisible()
    if (outcome === 'error') await expect(page.getByTestId('data-explorer')).toHaveAttribute('data-engine-load-state', 'error')
    expect(reads).toEqual(outcome === 'online' ? ['addp://engine/14/path/mantle.nc?type=file&item_id=31'] : [])
    expect(engineRequests).toBe(1)
  })
}

test('depth profile uses the exact grid column, updates the globe on click and follows the original layers', async ({ page }) => {
  const fixture = await openGlobeFixture(page)
  await page.getByRole('button', { name: '3D globe' }).click()
  const host = page.locator('.netcdf-globe')
  const chart = host.getByRole('slider', { name: 'Depth profile' })
  const point = page.getByTestId('netcdf-globe-point')
  const readout = host.locator('.profile-readout')
  const columns = () => fixture.selections.filter(s => !s.strides && s.axes?.[0] === '/z')
  await host.getByRole('button', { name: 'Read point' }).click()
  await expect(chart).toHaveAttribute('aria-valuenow', '400')
  expect(columns()).toEqual([{ variable: '/vs', axes: ['/z', '/lon'], indices: [2], x: 0, y: 0, width: 1, height: 2 }])
  const box = await chart.boundingBox()
  const nearBottom = { position: { x: box.width / 2, y: box.height - 4 } }
  await chart.hover(nearBottom)
  await expect(readout).toContainText('400.01 km')
  await expect(readout).toContainText('0.042215000838041306 %')
  await expect(point).toHaveText('0.04221000149846077 %')
  const beforeSeek = fixture.selections.length
  await chart.click(nearBottom)
  await expect(point).toHaveText('0.042215000838041306 %')
  await expect(host.locator('.depth-slider')).toHaveValue('1')
  await chart.press('ArrowUp')
  await expect(point).toHaveText('0.04221000149846077 %')
  const expected = [1, 0].map(index => [
    { variable: '/vs', axes: ['/lat', '/lon'], indices: [index], strides: [1, 1], x: 0, y: 0, width: 4, height: 4 },
    { variable: '/vs', axes: ['/lat', '/lon'], indices: [index], x: 0, y: 2, width: 1, height: 1 }
  ])
  expect(fixture.batches.slice(1)).toEqual(expected)
  expect(fixture.selections.slice(beforeSeek)).toEqual(expected.flat())
  await host.getByRole('button', { name: 'Play' }).click()
  await expect(chart).toHaveAttribute('aria-valuenow', '400.010009765625')
  await expect(point).toHaveText('0.042215000838041306 %')
  expect(columns()).toHaveLength(1)
  const lon = host.getByRole('spinbutton', { name: 'Longitude', exact: true })
  await lon.fill('180')
  await lon.press('Tab')
  await expect(chart).toHaveCount(0)
  await host.getByRole('button', { name: 'Read point' }).click()
  await expect(chart).toBeVisible()
  expect(columns().at(-1)).toMatchObject({ x: 2, indices: [2] })
  await page.reload()
  await expect(chart).toHaveAttribute('aria-valuenow', '400.010009765625')
  expect(columns()).toHaveLength(3)
  expect(fixture.batches).toHaveLength(5)
  expect(fixture.batches.at(-1)).toEqual([fixture.lastPoint, columns().at(-1)])
  expect(fixture.treeReads).toEqual([['ancestors', 'true'], ['ancestors', 'true']])
})

test('a later seek supersedes both windows of an in-flight layer', async ({ page }) => {
  await openGlobeFixture(page)
  await page.getByRole('button', { name: '3D globe' }).click()
  const host = page.locator('.netcdf-globe')
  const slider = host.locator('.depth-slider')
  const point = page.getByTestId('netcdf-globe-point')
  await host.getByRole('button', { name: 'Read point' }).click()
  await expect(point).toHaveText('0.04221000149846077 %')
  const pending = Promise.withResolvers()
  const requests = []
  await page.route('**/manager/preview?**', async route => {
    const selection = JSON.parse(new URL(route.request().url()).searchParams.get('grid_slice'))
    if (selection) {
      requests.push(selection)
      if (requests.length === 1) await pending.promise
    }
    return route.fallback()
  })
  try {
    await slider.fill('1')
    await expect.poll(() => requests.length).toBe(1)
    await expect(point).toHaveCount(0)
    await slider.fill('0')
    await expect(point).toHaveText('0.04221000149846077 %')
  } finally {
    pending.resolve()
  }
  expect(requests.map(r => r.batch.map(w => w.indices[0]))).toEqual([[1, 1], [0, 0]])
  await expect(slider).toHaveValue('0')
  await expect(point).toHaveText('0.04221000149846077 %')
})

test('a pending layer cannot publish an obsolete position or retry a denied batch', async ({ page }) => {
  await openGlobeFixture(page, undefined, true)
  await page.getByRole('button', { name: '3D globe' }).click()
  const host = page.locator('.netcdf-globe')
  const slider = host.locator('.depth-slider')
  const point = page.getByTestId('netcdf-globe-point')
  await host.getByRole('button', { name: 'Read point' }).click()
  await expect(point).toHaveText('0 %')
  const pending = Promise.withResolvers()
  const requests = []
  let denied = false
  await page.route('**/manager/preview?**', async route => {
    const selection = JSON.parse(new URL(route.request().url()).searchParams.get('grid_slice'))
    if (selection) {
      requests.push(selection)
      if (denied) return route.fulfill({ status: 403, json: { error: 'Access denied' } })
      if (requests.length === 1) await pending.promise
    }
    return route.fallback()
  })
  try {
    await slider.fill('1')
    await expect.poll(() => requests.length).toBe(1)
    expect(requests[0].batch[1]).toMatchObject({ x: 0, indices: [1] })
    const lon = host.getByRole('spinbutton', { name: 'Longitude', exact: true })
    await lon.fill('180')
    await lon.press('Tab')
    await expect(host.locator('.profile-readout')).toHaveCount(0)
  } finally {
    pending.resolve()
  }
  await expect(point).toHaveText('2.1 %')
  expect(requests[1].batch[0]).toMatchObject({ x: 2, indices: [1] })
  denied = true
  await slider.fill('0')
  await expect(host).toContainText('Access denied')
  await expect(slider).toHaveValue('1')
  await expect(point).toHaveCount(0)
  await expect(host.locator('.profile-readout')).toHaveCount(0)
  expect(requests).toHaveLength(3)
})

test('pinned grid cells share a depth axis, deduplicate, hide, restore and relocate without reloading columns', async ({ page }) => {
  const fixture = await openGlobeFixture(page, undefined, true)
  await page.getByRole('button', { name: '3D globe' }).click()
  const host = page.locator('.netcdf-globe')
  const button = name => host.getByRole('button', { name, exact: true })
  const columns = () => fixture.selections.filter(s => !s.strides && s.axes?.[0] === '/z').map(s => s.x)
  const lon = host.getByRole('spinbutton', { name: 'Longitude', exact: true })
  const curves = host.locator('.curve')
  const values = host.locator('.comparison-value')
  async function move(to) {
    await lon.fill(String(to))
    await lon.press('Tab')
    await button('Read point').click()
    await expect(host.locator('.profile-readout')).toBeVisible()
  }
  await move(0)
  await button('Pin current point').click()
  await move(360)
  await expect(button('Pinned')).toBeDisabled()
  await expect(curves).toHaveCount(1)
  for (const to of [90, 180]) {
    await move(to)
    await button('Pin current point').click()
  }
  await move(270)
  await expect(button('3 points pinned')).toBeDisabled()
  await expect(curves).toHaveCount(4)
  await expect(values.locator('b')).toHaveText(['-3', '-2', '-1'])
  await host.getByRole('slider', { name: 'Depth profile' }).press('End')
  await expect(values.locator('span')).toHaveText(['0.1 %', '1.1 %', '2.1 %'])
  await host.getByRole('checkbox', { name: 'Show point B' }).uncheck()
  await expect(curves).toHaveCount(3)
  expect(columns()).toEqual([0, 1, 2, 3])
  await expect.poll(() => fixture.state.basic_preview.grid.globe.pins).toEqual([
    { x: 0, y: 2, slot: 'A', hidden: false }, { x: 1, y: 2, slot: 'B', hidden: true }, { x: 2, y: 2, slot: 'C', hidden: false }
  ])
  await page.reload()
  await expect(values.locator('span')).toHaveText(['0.1 %', '2.1 %'])
  expect(columns()).toHaveLength(4)
  expect(fixture.selections.filter(s => s.curtain).map(s => s.curtain)).toEqual([
    { columns: [[2, 3], [2, 0], [2, 2]], depth_indices: [0, 1] }
  ])
  await host.getByRole('checkbox', { name: 'Show point B' }).check()
  await expect(curves).toHaveCount(4)
  await button('Remove point A').click()
  await host.getByRole('button', { name: 'Go to point B' }).click()
  const centered = host.locator('.pin-badge').filter({ hasText: 'B' })
  await expect(centered).toBeVisible()
  const badge = await centered.boundingBox()
  const viewport = await host.locator('.viewport').boundingBox()
  expect(Math.abs(badge.x + badge.width / 2 - viewport.x - viewport.width / 2)).toBeLessThan(2)
  expect(Math.abs(badge.y + badge.height / 2 - viewport.y - viewport.height / 2)).toBeLessThan(2)
  await expect(host.getByTestId('netcdf-globe-point')).toHaveText('1.1 %')
  await expect(values.locator('b')).toHaveText(['+1'])
  await expect(curves).toHaveCount(2)
  expect(columns().slice(4)).toEqual([1])
  expect(fixture.shaderErrors).toEqual([])
})

test('globe fullscreen, depth scrubbing and serial playback preserve the displayed layer and exact point', async ({ page }) => {
  const fixture = await openGlobeFixture(page)
  await page.getByRole('button', { name: '3D globe' }).click()
  const host = page.locator('.netcdf-globe')
  const slider = host.getByRole('slider', { name: 'Depth layer' })
  const depth = host.getByRole('combobox', { name: 'Depth', exact: true })
  const play = host.getByRole('button', { name: 'Play', exact: true })
  const point = page.getByTestId('netcdf-globe-point')
  await expect(slider).toHaveAttribute('aria-valuetext', '400.00 km')
  await host.getByRole('button', { name: 'Fullscreen', exact: true }).click()
  await expect(page.locator('.netcdf-globe:fullscreen .viewport canvas')).toBeVisible()
  await expect(slider).toBeInViewport()
  await host.getByRole('checkbox', { name: 'Meridian and parallel sections' }).check()
  await expect(page.getByLabel('Fixed-longitude section', { exact: true })).toBeInViewport()
  await host.getByRole('button', { name: 'Read point' }).click()
  await expect(point).toHaveText('0.04221000149846077 %')
  await slider.press('ArrowRight')
  await expect(depth).toHaveValue('1')
  await expect(slider).toHaveAttribute('aria-valuetext', '400.01 km')
  await expect(point).toHaveText('0.042215000838041306 %')
  await expect.poll(() => fixture.state.basic_preview?.grid?.globe?.layer).toBe(1)

  // Hold the second frame until pause. No intermediate layer should be persisted.
  let release
  const held = new Promise(resolve => { release = resolve })
  let pending = false
  await page.route('**/manager/preview?**', async route => {
    const selection = JSON.parse(new URL(route.request().url()).searchParams.get('grid_slice'))
    if (selection?.strides && selection.indices[0] === 1) {
      pending = true
      await held
    }
    await route.fallback()
  })
  await play.click()
  await expect.poll(() => pending).toBe(true)
  await expect(depth).toHaveValue('0')
  await expect(point).toHaveCount(0)
  expect(fixture.state.basic_preview.grid.globe.layer).toBe(1)
  await host.getByRole('button', { name: 'Pause', exact: true }).click()
  release()
  await expect(point).toHaveText('0.04221000149846077 %')
  await expect.poll(() => fixture.state.basic_preview.grid.globe.layer).toBe(0)
  await play.click()
  await expect(point).toHaveText('0.042215000838041306 %')
  await expect(play).toBeEnabled()
  await expect.poll(() => fixture.state.basic_preview.grid.globe.layer).toBe(1)
  await host.getByRole('button', { name: 'Exit fullscreen' }).click()
  await expect(page.locator('.netcdf-globe:fullscreen')).toHaveCount(0)
  await page.reload()
  await expect(slider).toHaveValue('1')
  await expect(play).toBeEnabled()
  await expect(point).toHaveText('0.042215000838041306 %')
  await host.getByRole('button', { name: 'Surface region', exact: true }).click()
  await expect(slider).toHaveCount(0)
  await expect(play).toHaveCount(0)
  await expect(host.getByRole('button', { name: 'Fullscreen', exact: true })).toBeVisible()
})

test('globe follows descending file order and stops on the last successful frame if the source changes', async ({ page }) => {
  const depths = Array.from({ length: 303 }, (_, i) => 3030 - i * 10)
  depths[262] = 400.010009765625
  const fixture = await openGlobeFixture(page, depths)
  await page.getByRole('button', { name: '3D globe' }).click()
  const host = page.locator('.netcdf-globe')
  const slider = host.getByRole('slider', { name: 'Depth layer' })
  await expect(slider).toHaveAttribute('max', '302')
  await slider.fill('262')
  await expect.poll(() => fixture.state.basic_preview?.grid?.globe?.layer).toBe(262)
  await expect(slider).toHaveAttribute('aria-valuetext', '400.01 km')
  await page.route('**/manager/preview?**', route => {
    const selection = JSON.parse(new URL(route.request().url()).searchParams.get('grid_slice'))
    if (selection?.indices?.[0] !== 264) return route.fallback()
    return route.fulfill({ status: 409, json: { error: 'Source changed', error_code: 'preview_source_refresh_required' } })
  })
  const play = host.getByRole('button', { name: 'Play', exact: true })
  await play.click()
  await expect(host).toContainText('Source changed')
  await expect(play).toBeEnabled()
  await expect(slider).toHaveAttribute('aria-valuetext', '400.00 km')
  await expect.poll(() => fixture.state.basic_preview.grid.globe.layer).toBe(263)
  expect(fixture.selections.map(slice => slice.indices)).toEqual([[0], [262], [263]])

  await slider.fill('302')
  await expect.poll(() => fixture.state.basic_preview.grid.globe.layer).toBe(302)
  await host.getByRole('checkbox', { name: 'Meridian and parallel sections' }).check()
  await expect(host.locator('.section-marker')).toHaveCount(2)
  await expect(host.locator('.section-depth span:first-child')).toHaveText(['10.00 km', '10.00 km'])
  expect(fixture.batches.map(batch => batch.length)).toEqual([4])
  expect(fixture.selections.filter(slice => slice.y === 302)).toEqual(expect.arrayContaining([
    expect.objectContaining({ axes: ['/z', '/lon'], height: 1, strides: [5, 1] }),
    expect.objectContaining({ axes: ['/z', '/lat'], height: 1, strides: [5, 1] })
  ]))
})

test('globe switches on the verified variable, restores a close depth layer and reads an exact point', async ({ page }) => {
  const fixture = await openGlobeFixture(page)
  const { selections, shaderErrors } = fixture
  const toolbar = page.locator('.grid-container-preview .child-toolbar')
  const toggle = toolbar.getByRole('button', { name: '3D globe' })
  const variable = toolbar.locator('.child-select')
  await expect(toggle).toBeVisible()
  const buttonBox = await toggle.boundingBox()
  const variableBox = await variable.boundingBox()
  expect(buttonBox.x).toBeGreaterThan(variableBox.x + variableBox.width)
  expect(Math.abs(buttonBox.y - variableBox.y)).toBeLessThan(5)
  const beforeFirstOpen = selections.length
  await toggle.click()
  const depth = page.getByRole('combobox', { name: 'Depth', exact: true })
  await expect(depth.locator('option')).toHaveText(['400.00 km', '400.01 km'])
  await expect(page.locator('.netcdf-globe .viewport canvas')).toBeVisible()
  expect(selections.slice(beforeFirstOpen).filter(slice => slice.width === 1 && slice.height === 1)).toEqual([])
  await depth.selectOption('1')
  await expect.poll(() => fixture.state.basic_preview?.grid?.globe?.layer).toBe(1)
  await expect.poll(() => selections.at(-1)?.indices).toEqual([1])
  expect(selections.at(-1).strides).toEqual([1, 1])
  await page.locator('.netcdf-globe .viewport canvas').click()
  await expect(page.getByTestId('netcdf-globe-point')).toHaveText('0.042215000838041306 %')
  expect(fixture.lastPoint).toMatchObject({ indices: [1], width: 1, height: 1 })
  const lat = page.getByRole('spinbutton', { name: 'Latitude', exact: true })
  await lat.fill('30')
  await lat.press('Tab')
  const lon = page.getByRole('spinbutton', { name: 'Longitude', exact: true })
  await lon.fill('180')
  await lon.press('Tab')
  await page.getByRole('button', { name: 'Read point' }).click()
  await expect(page.getByTestId('netcdf-globe-point')).toHaveText('0.042215000838041306 %')
  await expect.poll(() => fixture.lastPoint).toMatchObject({ axes: ['/lat', '/lon'], indices: [1], x: 2, y: 2, width: 1, height: 1 })
  expect(fixture.lastPoint).not.toHaveProperty('strides')
  await page.getByRole('checkbox', { name: 'Meridian and parallel sections' }).check()
  await expect(page.getByLabel('Fixed-latitude section', { exact: true })).toBeVisible()
  await expect(page.getByLabel('Fixed-longitude section', { exact: true })).toBeVisible()
  expect(selections.slice(-2)).toEqual(expect.arrayContaining([
    expect.objectContaining({ axes: ['/z', '/lon'], indices: [2], strides: [1, 1] }),
    expect.objectContaining({ axes: ['/z', '/lat'], indices: [2], strides: [1, 1] })
  ]))
  const beforePresentationChanges = selections.length
  const ranges = page.locator('.display-controls input[type="range"]')
  await ranges.last().fill('140')
  await expect(page.locator('.display-controls')).toContainText('140%')
  await page.getByLabel('Palette').selectOption('violetOrange')
  await page.getByLabel('Colour scale').selectOption('2')
  await expect(page.locator('.netcdf-globe .legend')).toContainText('-2%')
  expect(selections.length).toBe(beforePresentationChanges)
  await expect.poll(() => fixture.state.basic_preview?.grid?.globe).toMatchObject({
    layer: 1, latitude: 30, longitude: 180, palette: 'violetOrange', limit: 2, depth_scale: 140, sections: true
  })
  const beforeRestore = selections.length
  await page.reload()
  await expect(depth).toHaveValue('1')
  await expect(page.locator('.netcdf-globe .viewport canvas')).toBeVisible()
  await expect(page.getByLabel('Fixed-longitude section', { exact: true })).toBeVisible()
  await expect(page.getByTestId('netcdf-globe-point')).toHaveText('0.042215000838041306 %')
  expect(selections.slice(beforeRestore).filter(slice => slice.width === 1 && slice.height === 1)).toEqual([
    { variable: '/vs', axes: ['/lat', '/lon'], indices: [1], x: 2, y: 2, width: 1, height: 1 }
  ])
  await expect(page.getByLabel('Palette')).toHaveValue('violetOrange')
  await expect(ranges.last()).toHaveValue('140')
  await page.getByRole('button', { name: 'Surface region', exact: true }).click()
  const canvas = page.locator('.netcdf-globe .viewport canvas')
  await canvas.scrollIntoViewIfNeeded()
  const box = await canvas.boundingBox()
  const at = ([x, y]) => ({ position: { x: box.width / 2 + x, y: box.height / 2 + y } })
  for (const offset of [[-46, -35], [40, -36], [45, 37], [-40, 41]]) {
    await canvas.click(at(offset))
  }
  await expect(page.locator('.region-controls output')).toHaveText('4 vertices')
  await page.getByRole('button', { name: 'Undo last vertex' }).click()
  await expect(page.locator('.region-controls output')).toHaveText('3 vertices')
  await canvas.click(at([-40, 41]))
  await page.getByRole('button', { name: 'Close region', exact: true }).click()
  await expect.poll(() => selections.find(selection => selection.curtain)?.curtain.depth_indices).toEqual([0, 1])
  await expect(page.locator('.netcdf-globe .surface .el-loading-mask')).toHaveCount(0)
  await expect.poll(() => fixture.state.basic_preview?.grid?.globe?.region).toMatchObject({
    active: true, top: 0, bottom: 1, keep: 'inside'
  })
  await page.getByRole('combobox', { name: 'Retained area', exact: true }).selectOption('outside')
  await page.getByRole('combobox', { name: 'Visible faces', exact: true }).selectOption('bottomOnly')
  await expect.poll(() => fixture.state.basic_preview?.grid?.globe?.region).toMatchObject({ keep: 'outside', faces: 'bottomOnly' })
  expect(shaderErrors).toEqual([])
  expect(fixture.batches.some(batch => batch.length === 3 && batch[2].curtain)).toBe(true)
  await expect.poll(() => fixture.state.basic_preview.grid.globe.region.columns).toEqual(
    selections.find(selection => selection.curtain).curtain.columns
  )
  const beforeRegionRestore = selections.length
  await page.reload()
  await expect(page.getByRole('combobox', { name: 'Visible faces', exact: true })).toHaveValue('bottomOnly')
  await expect(page.getByRole('combobox', { name: 'Retained area', exact: true })).toHaveValue('outside')
  await expect(page.locator('.region-controls output')).toHaveText('4 vertices')
  await expect.poll(() => selections.slice(beforeRegionRestore).some(slice => slice.curtain)).toBe(true)
  await expect(page.locator('.netcdf-globe .surface .el-loading-mask')).toHaveCount(0)
  expect(selections.slice(beforeRegionRestore)).toHaveLength(4)
  expect(selections.slice(beforeRegionRestore).filter(slice => slice.width === 1 && slice.height === 1)).toEqual([])
  await toolbar.getByRole('button', { name: 'Slice table' }).click()
  await expect(page.getByTestId('read-grid-slice')).toBeVisible()
  await page.locator('.grid-container-preview .el-select').first().click()
  await page.getByRole('option', { name: '/temperature' }).click()
  await expect(page.getByRole('button', { name: '3D globe' })).toHaveCount(0)
})

test('draws an open path, samples all source layers and reopens at the locked distance and close depth', async ({ page }) => {
  const depth = Array.from({ length: 303 }, (_, i) => i * 10)
  depth[41] = 400.010009765625
  const fixture = await openGlobeFixture(page, depth, true, true)
  const button = name => page.getByRole('button', { name, exact: true })
  await button('3D globe').click()
  await button('Path section').click()
  const host = page.locator('.netcdf-globe')
  const canvas = host.locator('.viewport canvas')
  const box = await canvas.boundingBox()
  const click = (x, y) => canvas.click({ position: { x: box.width / 2 + x, y: box.height / 2 + y } })
  await click(-90, -10)
  await expect(button('Build section')).toBeDisabled()
  await click(15, -40)
  await click(85, 25)
  await button('Undo last vertex').click()
  await click(85, 30)
  await expect(host.locator('.path-controls output')).toHaveText('3 vertices')
  const curtains = () => fixture.selections.filter(s => s.curtain).map(s => s.curtain)
  expect(curtains()).toEqual([])
  await button('Build section').click()
  const plot = host.locator('.path-plot')
  await expect(host.locator('.path-section header small')).toContainText('303/303')
  expect(curtains().flatMap(c => c.depth_indices).sort((a, b) => a - b)).toEqual(depth.map((_, i) => i))
  expect(curtains().every(c => c.columns.length <= 96 && c.columns.length * c.depth_indices.length <= 4096)).toBe(true)
  await plot.click({ position: { x: 73, y: 40 } })
  await plot.press('ArrowRight')
  const select = host.locator('.path-section select')
  await select.selectOption('40')
  await plot.press('ArrowDown')
  await expect(select).toHaveValue('41')
  const readout = host.locator('.path-readout')
  const original = await readout.textContent()
  const state = () => fixture.state.basic_preview?.grid?.globe?.path
  await expect.poll(state).toMatchObject({ active: true, layer: 41, distance: expect.any(Number) })
  const saved = state()
  expect(saved.distance).toBeGreaterThan(0)
  expect(saved.vertices).toHaveLength(3)
  expect(Object.keys(saved).sort()).toEqual(['active', 'distance', 'layer', 'vertices'])
  const before = curtains().length
  await page.reload()
  await expect(host.locator('.path-section header small')).toContainText('303/303')
  await expect(select).toHaveValue('41')
  await expect(readout).toHaveText(original)
  expect(curtains().length).toBe(before * 2)
  expect(curtains()[before].depth_indices).toEqual(expect.arrayContaining([40, 41]))
  await button('Fullscreen').click()
  await expect(page.locator('.netcdf-globe:fullscreen .path-section')).toBeVisible()
  await button('Exit fullscreen').click()
  await expect(page.locator('.netcdf-globe:fullscreen')).toHaveCount(0)
  await page.setViewportSize({ width: 740, height: 850 })
  await expect(plot).toBeVisible()
  await expect.poll(() => host.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
  await button('Clear path').click()
  await expect(plot).toHaveCount(0)
  await expect.poll(state).toEqual({ active: true })
  await button('Back to coordinate sections').click()
  await expect.poll(state).toBeNull()
  expect(fixture.shaderErrors).toEqual([])
})

for (const denied of [false, true]) test(`restores all nine globe windows atomically (denied=${denied})`, async ({ page }) => {
  const depth = Array.from({ length: 303 }, (_, i) => i < 44 ? 13 + i * 9 : 400.010009765625 + (i - 44) * 9)
  const fixture = await openGlobeFixture(page, depth, false, true)
  await page.getByRole('button', { name: '3D globe' }).click()
  const host = page.locator('.netcdf-globe')
  await expect(host.locator('.depth-slider')).toBeVisible()
  await host.locator('.depth-slider').fill('44')
  await host.getByRole('checkbox', { name: 'Meridian and parallel sections' }).check()
  await expect(host.locator('.section-marker')).toHaveCount(2)
  await expect.poll(() => fixture.state.basic_preview.grid.globe).toMatchObject({
    cell: [120, 225], sections: true, layer: 44
  })
  const pending = Promise.withResolvers()
  const requests = []
  await page.route('**/manager/preview?**', async route => {
    const selection = JSON.parse(new URL(route.request().url()).searchParams.get('grid_slice'))
    if (selection) {
      requests.push(selection)
      await pending.promise
      if (denied) return route.fulfill({ status: 403, json: { error: 'Access denied' } })
    }
    await route.fallback()
  })
  // Record the first draw before any resize can hide an incorrectly sized frame.
  await page.addInitScript(() => {
    const clear = WebGL2RenderingContext.prototype.clear
    WebGL2RenderingContext.prototype.clear = function (...args) {
      const viewport = this.canvas.closest?.('.netcdf-globe .viewport')
      if (viewport && !window.firstGlobeDraw) {
        window.firstGlobeDraw = [this.canvas.clientWidth, this.canvas.clientHeight,
          viewport.clientWidth, viewport.clientHeight]
      }
      return clear.apply(this, args)
    }
  })
  const point = page.getByTestId('netcdf-globe-point')
  try {
    await page.reload()
    await expect.poll(() => requests.length).toBe(1)
    expect(requests[0].batch).toHaveLength(9)
    expect(requests[0].batch.reduce((cells, w) => cells + w.width * w.height, 0)).toBe(11466)
    await expect(point).toHaveCount(0)
    await expect(host.locator('.section-marker')).toHaveCount(0)
  } finally {
    pending.resolve()
  }
  if (denied) {
    await expect(host).toContainText('Access denied')
    await expect(point).toHaveCount(0)
    await expect(host.locator('.profile-readout')).toHaveCount(0)
    await expect(host.locator('.section-marker')).toHaveCount(0)
    expect(requests).toHaveLength(1)
    return
  }
  await expect(point).toHaveText('0.042215000838041306 %')
  await expect(host.locator('.profile-readout')).toBeVisible()
  await expect(host.locator('.section-marker')).toHaveCount(2)
  expect(requests).toHaveLength(1)
  expect(fixture.lastPoint).toMatchObject({ x: 225, y: 120, indices: [44] })

  await expect.poll(() => page.evaluate(() => window.firstGlobeDraw)).toBeDefined()
  const [width, height, expectedWidth, expectedHeight] = await page.evaluate(() => window.firstGlobeDraw)
  expect(width).toBeGreaterThan(0)
  expect(height).toBeGreaterThan(0)
  expect([width, height]).toEqual([expectedWidth, expectedHeight])

  // Separate Vue updates in one browser frame should only redraw this globe once.
  const draws = await host.evaluate(async element => {
    const frame = () => new Promise(resolve => requestAnimationFrame(resolve))
    await frame()
    const gl = element.querySelector('.viewport canvas').getContext('webgl2')
    const opacity = element.querySelector('.display-controls input[type="range"]')
    const clear = gl.clear
    let count = 0
    gl.clear = function (...args) {
      count++
      return clear.apply(this, args)
    }
    try {
      for (const value of ['75', '65']) {
        opacity.value = value
        opacity.dispatchEvent(new Event('input', { bubbles: true }))
        await Promise.resolve()
      }
      await frame()
      return count
    } finally {
      gl.clear = clear
    }
  })
  expect(draws).toBe(1)
  await expect(host.locator('.display-controls')).toContainText('65%')
  expect(requests).toHaveLength(1)
})

test('discards early profile data when the current overview is denied or changes version', async ({ page }) => {
  const fixture = await openGlobeFixture(page)
  await page.getByRole('button', { name: '3D globe' }).click()
  await expect.poll(() => fixture.state.basic_preview?.grid?.globe?.cell).toEqual([2, 0])
  const host = page.locator('.netcdf-globe')
  let denied = true
  await page.route('**/manager/preview?**', async route => {
    const selection = JSON.parse(new URL(route.request().url()).searchParams.get('grid_slice'))
    if (!selection?.strides) return route.fallback()
    if (denied) return route.fulfill({ status: 403, json: { error: 'Access denied' } })
    return route.fulfill({ json: { preview_type: 'object', data: { object: { content: {
      json: { source_version: 'changed', selection }
    } } } } })
  })
  for (const message of ['Access denied', 'Refresh metadata to continue previewing']) {
    const before = fixture.batches.length
    await page.reload()
    await expect(host).toContainText(message)
    await expect(page.getByTestId('netcdf-globe-point')).toHaveCount(0)
    await expect(host.locator('.profile-readout')).toHaveCount(0)
    expect(fixture.batches.length - before).toBeLessThanOrEqual(1)
    denied = false
  }
})

import { expect, request, test } from '@playwright/test'
import { createHash } from 'node:crypto'
import { writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { browserAPIFromResponse, identity, json, login } from './transfer-browser-support.js'

test.use({ locale: 'zh-CN' })

async function verifyTileService(page, api, evidence) {
  const serviceName = evidence.run_id.replaceAll('-', '_')
  const locator = `${evidence.target_locator}&item_id=${evidence.target_item_id}`
  const choices = await json(await api.get('/api/v1/service/serving-engines?service_type=tile'), 'list tile serving engines')
  const native = choices.data.filter(engine => engine.connection_status === 'online' &&
    engine.publications.some(p => p.source_type === 'pmtiles' && p.protocol === 'xyz'))
  expect(native).toHaveLength(1)
  const published = await json(await api.post('/api/v1/service/tile', { data: {
    serving_engine_id: native[0].id, service_name: serviceName, title: 'PMTiles 验收',
    protocols: { xyz: { enabled: true }, ogc_tiles: { enabled: true } },
    first_layer: { layer_name: evidence.layer, title: evidence.layer, layer_type: 'static', layer_config: { source: { locator } } }
  } }), 'publish PMTiles')
  expect(published.id).toBeGreaterThan(0)
  expect(published.status).toBe('active')
  expect(published.layers[0].layer_name).toBe(evidence.layer)
  const gateway = process.env.GATEWAY_URL
  const tileOrigin = process.env.ADDP_PUBLISHED_SERVICE_ORIGIN
  const tileURLs = {
    xyz: new URL(`/tiles/${serviceName}/${evidence.layer}/5/26/13.mvt`, tileOrigin).href,
    ogc_tiles: new URL(`/ogc/tiles/${serviceName}/tiles/${evidence.layer}/WebMercatorQuad/5/13/26`, tileOrigin).href
  }
  const capabilitiesURL = new URL(`/wmts/${serviceName}`, tileOrigin).href
  const report = { run_id: evidence.run_id, principal_id: evidence.principal_id, tenant_id: evidence.tenant_id,
    service_id: published.id, item_locator: locator, urls: { ...tileURLs, wmts_capabilities: capabilitiesURL }, archive_tile_sha256: evidence.tile_sha256, phases: [] }
  const reportPath = resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, 'pmtiles-service-lifecycle.json')
  const tileContentType = 'application/vnd.mapbox-vector-tile'
  const readOptions = { maxRedirects: 0, headers: { 'Cache-Control': 'no-cache' } }
  const verifyPhase = async (session, name, service, status, enabled) => {
    expect(service.id).toBe(published.id)
    expect(service.status).toBe(status)
    const phase = { name, service_status: service.status, reads: {} }
    report.phases.push(phase)
    const capabilities = await session.get(capabilitiesURL, readOptions)
    const xml = await capabilities.text()
    const metadata = await page.evaluate(({ xml, layerName }) => {
      const document = new DOMParser().parseFromString(xml, 'application/xml')
      const root = document.documentElement
      const child = (parent, name) => [...(parent?.children ?? [])].find(element => element.localName === name)
      const layer = [...(child(root, 'Contents')?.children ?? [])]
        .find(element => element.localName === 'Layer' && child(element, 'Identifier')?.textContent === layerName)
      const resource = child(layer, 'ResourceURL')
      return {
        root: root.localName,
        namespace: root.namespaceURI,
        version: root.getAttribute('version'),
        exception: child(root, 'Exception')?.getAttribute('exceptionCode'),
        matrix_set: child(child(layer, 'TileMatrixSetLink'), 'TileMatrixSet')?.textContent,
        resource_type: resource?.getAttribute('resourceType'),
        format: resource?.getAttribute('format'),
        template: resource?.getAttribute('template')
      }
    }, { xml, layerName: evidence.layer })
    const wmtsStatus = status === 'inactive' ? 503 : enabled.xyz ? 200 : 404
    const contentType = capabilities.headers()['content-type']
    phase.reads.wmts_capabilities = { status: capabilities.status(), content_type: contentType, ...metadata }
    writeFileSync(reportPath, JSON.stringify(report, null, 2))
    expect(capabilities.url()).toBe(capabilitiesURL)
    expect(capabilities.status(), `${name} WMTS Capabilities`).toBe(wmtsStatus)
    expect(contentType).toContain('application/xml')
    if (wmtsStatus === 200) {
      expect(metadata).toMatchObject({ root: 'Capabilities', namespace: 'http://www.opengis.net/wmts/1.0',
        version: '1.0.0', matrix_set: 'WebMercatorQuad', resource_type: 'tile', format: tileContentType })
      expect(metadata.template).toContain('{TileMatrix}/{TileCol}/{TileRow}.mvt')
      const tileURL = metadata.template.replace('{TileMatrix}', '5').replace('{TileCol}', '26').replace('{TileRow}', '13')
      expect(tileURL).toBe(tileURLs.xyz)
      report.urls.wmts_tile = tileURL
    } else {
      expect(metadata.root).toBe('ExceptionReport')
      expect(metadata.exception).toBe(wmtsStatus === 503 ? 'ServiceUnavailable' : 'ServiceNotFound')
    }
    // The advertised WMTS tile URL is the XYZ URL. Keep requesting it when Capabilities is unavailable.
    for (const protocol of Object.keys(tileURLs)) {
      const url = protocol === 'xyz' ? report.urls.wmts_tile : report.urls.ogc_tiles
      expect(service.protocols[protocol]).toEqual({ ...published.protocols[protocol], enabled: enabled[protocol] })
      const expectedStatus = status === 'inactive' ? 503 : enabled[protocol] ? 200 : 404
      const response = await session.get(url, readOptions)
      const read = { enabled: service.protocols[protocol].enabled, status: response.status(), content_type: response.headers()['content-type'] }
      if (read.status === 200) {
        const body = await response.body()
        read.bytes = body.length
        read.sha256 = createHash('sha256').update(body).digest('hex')
      }
      phase.reads[protocol] = read
      writeFileSync(reportPath, JSON.stringify(report, null, 2))
      expect(response.url()).toBe(url)
      expect(read.status, `${name} ${protocol}`).toBe(expectedStatus)
      if (expectedStatus === 200) {
        expect(read.content_type).toContain(tileContentType)
        expect(read.bytes).toBeGreaterThan(0)
        expect(read.sha256).toBe(evidence.tile_sha256)
      } else {
        expect((await response.json()).error).toBeTruthy()
      }
    }
  }

  const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
  const editButton = frame.locator('.service-detail header').getByRole('button', { name: '编辑', exact: true })
  const expectedUser = { principalID: evidence.principal_id, tenantID: evidence.tenant_id, permissions: evidence.permissions_verified }
  const both = { xyz: true, ogc_tiles: true }
  expect(published.endpoints.wmts).toBe(capabilitiesURL + '?request=GetCapabilities')
  expect(published.endpoints.xyz_tiles).toBe(`${tileOrigin}/tiles/${serviceName}/{layerName}/{z}/{x}/{y}.{format}`)
  expect(published.endpoints.ogc_tiles).toBe(`${tileOrigin}/ogc/tiles/${serviceName}`)
  const managementPath = `/api/v1/service/tile/${published.id}`
  const platform = process.env.ADDP_ONLINE_PMTILES_PLATFORM_ORIGIN
  const platformService = await json(await api.get(new URL(managementPath, platform).href, readOptions), 'platform tile service details')
  expect(platformService.id).toBe(published.id)
  report.isolation = {
    management_on_tile: (await api.get(new URL(managementPath, tileOrigin).href, readOptions)).status(),
    system_on_tile: (await api.get(new URL('/api/v1/system/auth/context', tileOrigin).href, readOptions)).status(),
    wmts_on_platform: (await api.get(new URL(new URL(capabilitiesURL).pathname, platform).href, readOptions)).status(),
    xyz_on_platform: (await api.get(new URL(new URL(tileURLs.xyz).pathname, platform).href, readOptions)).status(),
    ogc_tiles_on_platform: (await api.get(new URL(new URL(tileURLs.ogc_tiles).pathname, platform).href, readOptions)).status()
  }
  const machine = await request.newContext({ baseURL: platform, extraHTTPHeaders: { 'X-API-Key': 'addp_api_scope_check' } })
  try {
    const denied = await machine.get(managementPath, readOptions)
    report.isolation.api_key_on_platform = denied.status()
    report.isolation.api_key_error = (await denied.json()).error_code
  } finally {
    await machine.dispose()
  }
  writeFileSync(reportPath, JSON.stringify(report, null, 2))
  expect(report.isolation).toEqual({
    management_on_tile: 404, system_on_tile: 404, wmts_on_platform: 404, xyz_on_platform: 404,
    ogc_tiles_on_platform: 404, api_key_on_platform: 401, api_key_error: 'api_consumer_control_plane_denied'
  })
  const anonymous = await request.newContext()
  try {
    for (const url of [capabilitiesURL, tileURLs.xyz, tileURLs.ogc_tiles]) {
      expect((await anonymous.get(url, readOptions)).status()).toBe(401)
    }
  } finally {
    await anonymous.dispose()
  }
  const landing = await json(await api.get(published.endpoints.ogc_tiles, readOptions), 'OGC Tiles landing page')
  const tilesetsURL = landing.links.find(link => link.rel.endsWith('/tilesets-vector')).href
  expect(tilesetsURL).toBe(published.endpoints.ogc_tiles_tilesets)
  const tilesets = await json(await api.get(tilesetsURL, readOptions), 'OGC Tiles tilesets')
  const ogcTemplate = tilesets.tilesets.find(tileset => tileset.title === published.layers[0].title)?.links.find(link => link.rel === 'item')?.href
  report.urls.ogc_tiles = ogcTemplate?.replace('{tileMatrix}', '5').replace('{tileRow}', '13').replace('{tileCol}', '26')
  expect(report.urls.ogc_tiles).toBe(tileURLs.ogc_tiles)
  report.ogc_tile_template = ogcTemplate
  await verifyPhase(api, 'published', published, 'active', both)
  await page.goto(`/service/tile/${published.id}`)
  await frame.getByRole('tab', { name: '调用与测试' }).click()
  await frame.locator('.endpoint-item').filter({ hasText: 'WMTS GetCapabilities' }).getByRole('button', { name: '测试', exact: true }).click()
  const result = frame.getByRole('dialog')
  await expect(result).toContainText('HTTP 200')
  await expect(result).toContainText(evidence.layer)
  await result.locator('.el-dialog__headerbtn').click()
  const edits = [
    { name: 'inactive', field: 'status', value: false, status: 'inactive', enabled: both },
    { name: 'restored', field: 'status', value: true, status: 'active', enabled: both },
    { name: 'xyz-disabled', field: 'xyz', value: false, status: 'active', enabled: { ...both, xyz: false } },
    { name: 'xyz-restored', field: 'xyz', value: true, status: 'active', enabled: both },
    { name: 'ogc-disabled', field: 'ogc_tiles', value: false, status: 'active', enabled: { ...both, ogc_tiles: false } },
    { name: 'ogc-restored', field: 'ogc_tiles', value: true, status: 'active', enabled: both }
  ]
  for (const { name, field, value, status, enabled } of edits) {
    await editButton.click()
    if (field === 'status') {
      const control = frame.getByRole('switch', { name: '启用瓦片服务' })
      await expect(control).toBeChecked({ checked: !value })
      await frame.locator('.el-switch').filter({ has: control }).click()
    } else {
      const label = field === 'xyz' ? 'XYZ 瓦片协议' : 'OGC Tiles API'
      const control = frame.getByRole('checkbox', { name: label, exact: true })
      await expect(control).toBeChecked({ checked: !value })
      await frame.locator('label.el-checkbox').filter({ has: control }).click()
    }
    const saved = page.waitForResponse(resp => new URL(resp.url()).pathname === `/api/v1/service/tile/${published.id}` && resp.request().method() === 'PUT')
    await frame.getByRole('button', { name: '保存', exact: true }).click()
    const response = await saved
    const result = await json(response, `save ${name}`)
    const payload = response.request().postDataJSON()
    if (field === 'status') {
      expect(payload.status).toBe(status)
      expect(payload.protocols).toBeUndefined()
    } else {
      expect(payload.status).toBeUndefined()
      expect(payload.protocols).toEqual({ [field]: { ...published.protocols[field], enabled: value } })
    }
    await expect(editButton).toBeVisible()
    const session = await browserAPIFromResponse(response, gateway, expectedUser)
    try {
      await verifyPhase(session, name, result, status, enabled)
    } finally {
      await session.dispose()
    }
  }
}

test('PMTiles 真实生成与替换后地图、内容、身份一致', async ({ page }) => {
  const evidence = JSON.parse(process.env.ADDP_ONLINE_PMTILES_EVIDENCE || '{}')
  const serviceOnly = evidence.phase === 'service'
  const workflowFields = serviceOnly ? [] : ['execution_id', 'source_item_id']
  for (const field of ['run_id', 'principal_id', 'tenant_id', ...workflowFields, 'phase', 'target_item_id', 'target_locator', 'layer', 'feature_count', 'tile_sha256']) {
    expect(evidence[field], field).toBeTruthy()
  }
  const redirect = serviceOnly ? '/service/tile' : `/manager/data-explorer?locator=${encodeURIComponent(`${evidence.target_locator}&item_id=${evidence.target_item_id}`)}`
  // Observe only: no API routes or responses are mocked in Hosted acceptance.
  await page.addInitScript(() => {
    localStorage.setItem('addp-lang', 'zh-cn')
    window.pmtilesRequestCaches = []
    const nativeFetch = window.fetch
    window.fetch = (input, options) => {
      if (String(input).includes('/quick-view/tiles/')) window.pmtilesRequestCaches.push(options?.cache)
      return nativeFetch(input, options)
    }
  })
  const responses = []
  page.on('response', response => {
    if (new URL(response.url()).pathname.includes('/manager/quick-view/tiles/')) responses.push(response)
  })
  const token = await login(page, process.env.ADDP_ONLINE_TEST_USER_USERNAME, process.env.ADDP_ONLINE_TEST_USER_PASSWORD, redirect)
  const api = await request.newContext({ baseURL: process.env.GATEWAY_URL, extraHTTPHeaders: { Authorization: `Bearer ${token}` } })
  try {
    const auth = identity(await json(await api.get('/api/v1/system/auth/context'), 'PMTiles browser identity'))
    expect(auth.principalID).toBe(evidence.principal_id)
    expect(auth.tenantID).toBe(evidence.tenant_id)
    expect(auth.principalType).toBe('user')
    expect(auth.contextType).toBe('tenant')
    expect([...auth.permissions].sort()).toEqual(evidence.permissions_verified)
    if (serviceOnly) {
      await verifyTileService(page, api, evidence)
      writeFileSync(resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, 'pmtiles-service-browser.json'), JSON.stringify({
        ...evidence, schema_version: 'addp.pmtiles-browser/v1', result: 'passed'
      }))
      return
    }
    const preview = await json(await api.get(`/api/v1/manager/preview?locator=${encodeURIComponent(evidence.target_locator)}`), 'PMTiles preview')
    const content = preview.data.object.content
    expect(content.kind).toBe('vector_tile')
    expect(content.metadata.render_source).toBe('business_pmtiles')
    expect(content.metadata.min_zoom).toBe(0)
    expect(content.metadata.max_zoom).toBe(5)
    const tileURL = `/api/v1/manager/quick-view/tiles/5/26/13.mvt?locator=${encodeURIComponent(evidence.target_locator)}`
    const tile = await api.get(tileURL, { headers: { 'Cache-Control': 'no-cache' } })
    expect(tile.status()).toBe(200)
    expect(tile.headers()['cache-control']).toBe('no-store')
    expect(createHash('sha256').update(await tile.body()).digest('hex')).toBe(evidence.tile_sha256)
    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    const canvas = frame.locator('.vector-tile-preview .ol-viewport canvas').first()
    await expect(canvas).toBeVisible()
    await expect.poll(async () => canvas.evaluate(element => {
      const data = element.getContext('2d').getImageData(0, 0, element.width, element.height).data
      let count = 0
      for (let offset = 3; offset < data.length; offset += 4) if (data[offset]) count++
      return count
    })).toBeGreaterThan(30)
    await expect(frame.locator('.vector-tile-preview .error-banner')).toHaveCount(0)
    const badge = frame.locator('.vector-tile-preview .render-status-badge')
    await expect(badge).toHaveClass(/is-dynamic/)
    await badge.hover()
    await expect(frame.getByRole('tooltip').filter({ hasText: `当前渲染轮次要素数：${evidence.feature_count}` })).toBeVisible()
    await expect.poll(() => responses.length).toBeGreaterThan(0)
    const caches = await frame.locator('body').evaluate(() => window.pmtilesRequestCaches)
    expect(caches.length).toBeGreaterThan(0)
    expect(caches.every(value => value === 'no-store')).toBe(true)
    for (const response of responses) {
      const parsed = new URL(response.url())
      expect(Number(parsed.pathname.match(/tiles\/(\d+)\//)[1])).toBeLessThanOrEqual(5)
      expect(response.status()).toBe(200)
      expect((await response.allHeaders())['cache-control']).toBe('no-store')
    }
    await canvas.screenshot({ path: resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `pmtiles-${evidence.phase}-map.png`) })
    const execution = await json(await api.get(`/api/v1/monitor/executions/by-execution-id/${evidence.execution_id}`), 'PMTiles Monitor')
    expect(execution.status).toBe('success')
    expect(execution.module).toBe('develop')
    if (evidence.phase === 'replace') await verifyTileService(page, api, evidence)
    writeFileSync(resolve(process.env.ADDP_ONLINE_ARTIFACT_DIR, `pmtiles-${evidence.phase}-browser.json`), JSON.stringify({
      ...evidence, schema_version: 'addp.pmtiles-browser/v1', result: 'passed'
    }, null, 2))
  } finally {
    await api.dispose()
  }
})

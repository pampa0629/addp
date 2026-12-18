import { expect, test } from '@playwright/test'
import { managerAuthContext } from './managerAuthContext.js'
import { readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { expectColoredModel, modelPixels } from './model-preview-support.js'

const POSTGRES_ENGINE = {
  id: 11,
  name: 'Business PostgreSQL',
  engine_type: 'postgresql',
  lifecycle_state: 'active',
  connection_status: 'online'
}

const NFS_ENGINE = {
  id: 12,
  name: 'Business NFS',
  engine_type: 'nfs',
  lifecycle_state: 'active',
  connection_status: 'online'
}

const FARMLAND_LOCATOR = 'addp://engine/11/path/public/farmland?type=table&item_id=1101'
const RIVERS_LOCATOR = 'addp://engine/11/path/public/rivers?type=table&item_id=1102'
const DOC_LOCATOR = 'addp://engine/12/path/doc?type=directory&node_id=220'
const README_LOCATOR = 'addp://engine/12/path/doc/README.md?type=file&item_id=1201'
const SLIDES_LOCATOR = 'addp://engine/12/path/doc/slides.pptx?type=file&item_id=1202'
const TILES_LOCATOR = 'addp://engine/12/path/tiles?type=directory&node_id=230'
const TILE_SET_LOCATOR = 'addp://engine/12/path/tiles/farmland.pmtiles?type=file&item_id=1301'

for (const profile of [
  { id: '1', display_name: 'Local reader', local_account: { username: 'manager-e2e' } },
  { id: '1', display_name: 'External reader', local_account: null }
]) {
  test(`shows formal User Profile display name for ${profile.display_name}`, async ({ page }) => {
    await installMockBackend(page, { profile })
    await page.goto('/data-explorer')
    await expect(page.locator('.user-dropdown')).toContainText(profile.display_name)
  })
}

for (const native of [
  { facts: { native_type: 'string', length: 19, ttl_millis: -1 }, value: { encoding: 'utf8', value: '9223372036854775807', byte_length: 19 }, entries: [], truncated: false },
  { facts: { native_type: 'string', length: 2, ttl_millis: 5000 }, value: { encoding: 'base64', value: 'AP8=', byte_length: 2 }, entries: [], truncated: true },
  { facts: { native_type: 'hash', length: 1, ttl_millis: -1 }, entries: [{ field: { encoding: 'utf8', value: 'name' }, value: { encoding: 'utf8', value: '张三' } }], truncated: false },
  { facts: { native_type: 'list', length: 1, ttl_millis: -1 }, entries: [{ index: 0, value: { encoding: 'utf8', value: 'first' } }], truncated: false },
  { facts: { native_type: 'set', length: 1, ttl_millis: -1 }, entries: [{ value: { encoding: 'utf8', value: 'member' } }], truncated: false },
  { facts: { native_type: 'stream', length: 1, ttl_millis: -1 }, entries: [{ id: '1-0', fields: [{ name: { encoding: 'utf8', value: 'name' }, value: { encoding: 'utf8', value: 'first' } }, { name: { encoding: 'utf8', value: 'name' }, value: { encoding: 'utf8', value: 'second' } }] }], truncated: false },
  { facts: { native_type: 'zset', length: 1, ttl_millis: -1 }, entries: [{ value: { encoding: 'utf8', value: 'member' }, score: '1.2345678901234567' }], truncated: false }
]) {
  test(`previews native key ${native.facts.native_type} ${native.value?.encoding || 'entries'} without table semantics`, async ({ page }) => {
    const locator = 'addp://engine/12/path/keyspace?type=keyspace&item_id=1204'
    const backend = await installMockBackend(page, { recordSet: { type: 'keyspace', locator, rows: [] }, keyValue: native })
    await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
    await expect.poll(() => backend.previewLocators).toEqual([locator])
    const preview = page.getByTestId('key-value-preview')
    await expect(preview).toBeVisible()
    await expect(page.getByTestId('keyspace-keys')).toBeVisible()
    const inline = page.getByTestId('key-value-sample')
    await expect(page.getByTestId('keyspace-keys').getByRole('columnheader')).toHaveText(['键名', '原生类型', '值', '内容摘要', '剩余 TTL'])
    await expect(page.getByTestId('selected-key-name')).toHaveCount(0)
    if (native.value) await expect(inline).toContainText(native.value.encoding === 'base64' ? `Base64: ${native.value.value}` : JSON.stringify(native.value.value))
    if (native.facts.native_type === 'stream') await expect(inline).toHaveText('[1-0: [["name", "first"], ["name", "second"]]]')
    if (native.facts.native_type === 'zset') await expect(inline).toHaveText('["member" (1.2345678901234567)]')
    if (native.facts.native_type === 'hash') await expect(inline).toHaveText('{"name": "张三"}')
    if (native.facts.native_type === 'list') await expect(inline).toHaveText('["first"]')
    if (native.facts.native_type === 'set') await expect(inline).toHaveText('["member"]')
    if (native.truncated) await expect(inline).toContainText('…')
    expect(backend.previewQueries).toHaveLength(1)
    await page.getByTestId('keyspace-keys').getByRole('button', { name: '"sample"', exact: true }).click()
    await expect(preview).toContainText(native.facts.native_type)
    if (native.value) await expect(page.getByTestId('key-value-string')).toHaveText(native.value.value)
    if (native.facts.native_type === 'stream') {
      await expect(preview.locator('.stream-fields li')).toHaveCount(2)
      await expect(preview.locator('.stream-fields li').nth(0)).toContainText('UTF-8: name : UTF-8: first')
      await expect(preview.locator('.stream-fields li').nth(1)).toContainText('UTF-8: name : UTF-8: second')
    }
    if (native.facts.native_type === 'zset') await expect(preview).toContainText('1.2345678901234567')
    if (native.truncated) await expect(preview).toContainText('仅显示有限样本，内容已截断')
    await expect(page.getByRole('tab', { name: '数据剖析', exact: true })).toHaveCount(0)
    await expect(preview.locator('.el-pagination')).toHaveCount(0)
    await page.getByRole('tab', { name: '属性', exact: true }).click()
    await expect(page.getByText('key_value', { exact: true })).toBeVisible()
    await expect(page.getByText('行数', { exact: true })).toHaveCount(0)
  })
}

test('distinguishes nonterminal and terminal empty keyspace batches after a matching batch', async ({ page }) => {
  const locator = 'addp://engine/12/path/keyspace?type=keyspace&item_id=1204'
  const native = { facts: { native_type: 'string', length: 3, ttl_millis: -1 }, value: { encoding: 'utf8', value: '123', byte_length: 3 }, entries: [], truncated: false }
  await installMockBackend(page, { recordSet: { type: 'keyspace', locator, rows: [] }, keyValue: native,
    keyspacePages: {
     '': {
      '': { database: 0, keys: [], complete: false, next_cursor: '42' },
      '42': { database: 0, keys: [{ key: 'k:c2FtcGxl', name: { encoding: 'utf8', value: 'sample' }, ...native }], complete: false, next_cursor: '99' },
      '99': { database: 0, keys: [], complete: true, next_cursor: '0' }
     }
    }
  })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const next = page.getByRole('button', { name: '下一批', exact: true })
  const keys = page.getByTestId('keyspace-keys')
  await expect(keys).toContainText('当前批次没有可见键，扫描尚未结束，请点击“下一批”。')
  await expect(next).toBeEnabled()
  await next.click()
  await expect(keys.locator('.el-table__empty-block')).toHaveCount(0)
  await expect(next).toBeEnabled()
  await page.getByTestId('keyspace-keys').getByRole('button', { name: '"sample"', exact: true }).click()
  await expect(page.getByTestId('key-value-string')).toHaveText('123')
  await next.click()
  await expect(keys).toContainText('当前批次没有可见键，扫描已结束。')
  await expect(keys).not.toContainText('请点击“下一批”')
  await expect(next).toBeDisabled()
  await expect(page.getByTestId('key-value-string')).toHaveCount(0)
  await page.getByRole('button', { name: '刷新', exact: true }).last().click()
  await expect(next).toBeEnabled()
  await expect(keys).toContainText('扫描尚未结束，请点击“下一批”。')
  await expect(page.getByTestId('key-value-string')).toHaveCount(0)
})

test('applies literal key prefixes from the first cursor, retains them across batches and clears selection', async ({ page }) => {
  const locator = 'addp://engine/12/path/keyspace?type=keyspace&item_id=1204'
  const native = { facts: { native_type: 'string', length: 3, ttl_millis: -1 }, value: { encoding: 'utf8', value: '123', byte_length: 3 }, entries: [], truncated: false }
  const prefix = ' 客户:*?[]\\:'
  const summary = name => ({ key: `k:${Buffer.from(name).toString('base64url')}`, name: { encoding: 'utf8', value: name }, ...native })
  const backend = await installMockBackend(page, { recordSet: { type: 'keyspace', locator, rows: [] }, keyValue: native,
    keyspacePages: {
      '': { '': { database: 0, keys: [summary('sample')], complete: true, next_cursor: '0' } },
      [prefix]: {
        '': { database: 0, keys: [], complete: false, next_cursor: '7' },
        '7': { database: 0, keys: [summary(prefix + 'one')], complete: true, next_cursor: '0' }
      },
      'missing:': { '': { database: 0, keys: [], complete: true, next_cursor: '0' } }
    }
  })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const keys = page.getByTestId('keyspace-keys')
  await expect(keys.getByTestId('key-value-sample')).toHaveText('"123"')
  await keys.getByRole('button', { name: '"sample"', exact: true }).click()
  await expect(page.getByTestId('key-value-string')).toHaveText('123')
  const input = page.getByRole('textbox', { name: '键名前缀', exact: true })
  await input.fill(prefix)
  await input.press('Enter')
  await expect.poll(() => backend.previewQueries.at(-1)).toMatchObject({ locator, key_cursor: '', key_prefix: prefix })
  await expect(page.getByTestId('key-value-string')).toHaveCount(0)
  await expect(keys).toContainText('当前批次没有可见键，扫描尚未结束，请点击“下一批”。')
  await expect(keys.getByTestId('key-value-sample')).toHaveCount(0)
  // An edited draft must not change the active prefix during cursor browsing.
  await input.fill('missing:')
  await page.getByRole('button', { name: '下一批', exact: true }).click()
  await expect.poll(() => backend.previewQueries.at(-1)).toMatchObject({ key_cursor: '7', key_prefix: prefix })
  await expect(keys.getByTestId('key-value-sample')).toHaveText('"123"')
  await keys.getByRole('button', { name: JSON.stringify(prefix + 'one'), exact: true }).click()
  expect(backend.previewQueries.at(-1)).not.toHaveProperty('key_prefix')
  await expect(page.getByTestId('key-value-string')).toHaveText('123')
  await page.getByRole('button', { name: '刷新', exact: true }).last().click()
  await expect.poll(() => backend.previewQueries.at(-1)).toMatchObject({ key_cursor: '', key_prefix: prefix })
  await expect(page.getByTestId('key-value-string')).toHaveCount(0)
  await page.getByRole('button', { name: '筛选', exact: true }).click()
  await expect.poll(() => backend.previewQueries.at(-1)).toMatchObject({ key_cursor: '', key_prefix: 'missing:' })
  await expect(page.getByRole('button', { name: '下一批', exact: true })).toBeDisabled()
  await expect(keys).toContainText('当前批次没有可见键，扫描已结束。')
  await input.fill('')
  await input.press('Enter')
  await expect.poll(() => backend.previewQueries.at(-1)).toMatchObject({ key_cursor: '', key_prefix: '' })
  await expect(keys.getByRole('button', { name: '"sample"', exact: true })).toBeVisible()
})

for (const [type, rows] of [
  ['index', [{ order_id: '9007199254740993', customer: { name: 'customer-0' }, items: [{ sku: 'SKU-001', quantity: 1 }] }]],
  ['index', []],
  ['directory', [{ order_id: '9007199254740993' }]]
]) {
  test(`previews ${type} item identity with ${rows.length} records`, async ({ page }) => {
    const locator = `addp://engine/12/path/sample?type=${type}&item_id=1204`
    const backend = await installMockBackend(page, { recordSet: { type, locator, rows } })
    await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)

    await expect.poll(() => backend.previewLocators).toEqual([locator])
    if (rows.length) {
      await expect(page.getByText('9007199254740993', { exact: true }).first()).toBeVisible()
    } else {
      await expect(page.getByText('暂无数据', { exact: true })).toBeVisible()
    }
  })
}

// https://github.com/mrdoob/three.js/blob/r179/examples/models/fbx/vCube.fbx
// Exact source bytes and the upstream MIT notice live in fixtures/fbx.
const COLORED_FBX = readFileSync(new URL('./fixtures/fbx/vCube.fbx', import.meta.url))
const COLORED_FBX_SHA256 = 'c0c2d4a07aae2060d4c623e2642a7f9d576ff8f2dc595152ddcfc2a07d214304'

function selfContainedTriangleGLB() {
  const binary = Buffer.alloc(72)
  const values = [-1, -1, 0, 1, -1, 0, 0, 1, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1]
  values.forEach((value, index) => binary.writeFloatLE(value, index * 4))
  const json = Buffer.from(JSON.stringify({
    asset: { version: '2.0' }, scene: 0, scenes: [{ nodes: [0] }], nodes: [{ mesh: 0 }],
    meshes: [{ primitives: [{ attributes: { POSITION: 0, COLOR_0: 1 }, material: 0 }] }],
    materials: [{ doubleSided: true, extensions: { KHR_materials_unlit: {} } }],
    extensionsUsed: ['KHR_materials_unlit'], buffers: [{ byteLength: binary.length }],
    bufferViews: [{ buffer: 0, byteOffset: 0, byteLength: 36 }, { buffer: 0, byteOffset: 36, byteLength: 36 }],
    accessors: [
      { bufferView: 0, componentType: 5126, count: 3, type: 'VEC3', min: [-1, -1, 0], max: [1, 1, 0] },
      { bufferView: 1, componentType: 5126, count: 3, type: 'VEC3' }
    ]
  }))
  const paddedJSON = Buffer.alloc(Math.ceil(json.length / 4) * 4, 0x20)
  json.copy(paddedJSON)
  const header = Buffer.alloc(20)
  header.writeUInt32LE(0x46546c67, 0)
  header.writeUInt32LE(2, 4)
  header.writeUInt32LE(28 + paddedJSON.length + binary.length, 8)
  header.writeUInt32LE(paddedJSON.length, 12)
  header.writeUInt32LE(0x4e4f534a, 16)
  const binaryHeader = Buffer.alloc(8)
  binaryHeader.writeUInt32LE(binary.length, 0)
  binaryHeader.writeUInt32LE(0x004e4942, 4)
  return Buffer.concat([header, paddedJSON, binaryHeader, binary])
}

test('direct GLB canvas fits below the related files toolbar as the viewport resizes', async ({ page }) => {
  const locator = 'addp://engine/12/path/doc/model.glb?type=file&item_id=1203'
  await installMockBackend(page, { exchangeModel: {
    format: 'glb', locator, bytes: selfContainedTriangleGLB(), refs: [{ path: 'doc/model.glb', primary: true }]
  } })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const canvas = page.locator('.model-preview canvas')
  await expect(canvas).toBeVisible()
  await expect(page.locator('.preview-ref-toolbar')).toBeVisible()
  await expect(page.locator('.three-status')).toHaveCount(0)
  for (const [width, height] of [[1920, 1440], [1100, 600], [1440, 960]]) {
    await page.setViewportSize({ width, height })
    await expect.poll(() => canvas.evaluate(el => {
      const panel = el.closest('.preview-content').getBoundingClientRect()
      const rect = el.getBoundingClientRect()
      const toolbar = document.querySelector('.preview-ref-toolbar').getBoundingClientRect()
      return {
        belowToolbar: rect.top >= toolbar.bottom,
        fillsHeight: Math.abs(panel.bottom - rect.bottom) <= 2,
        fillsWidth: Math.abs(panel.width - rect.width) <= 2,
        bufferMatches: el.width === el.clientWidth && el.height === el.clientHeight
      }
    })).toEqual({ belowToolbar: true, fillsHeight: true, fillsWidth: true, bufferMatches: true })
  }
  await expectColoredModel(page, canvas, expect)
})

test('reads managed GLB with the current User and clears content after denial', async ({ page }) => {
  const locator = 'addp://engine/12/path/doc/model.ifc?type=file&item_id=1203'
  const backend = await installMockBackend(page, { exchangeModel: { format: 'ifc', locator, bytes: selfContainedTriangleGLB(), managed: true } })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const preview = page.locator('.model-preview')
  await expect(preview.locator('canvas')).toBeVisible()
  await expect(preview.locator('.three-status')).toHaveCount(0)
  await expectColoredModel(page, preview.locator('canvas'), expect)
  await page.context().addCookies([{ name: 'addp_rat_manager', value: 'must-not-be-used-for-glb', url: page.url() }])
  const cookieProbeStatus = await page.evaluate(async () => (await fetch('/api/v1/manager/model_3d_glb/91/content?cookie_probe=1', { credentials: 'include' })).status)
  expect(cookieProbeStatus).toBe(401)
  expect(backend.modelCookieProbe?.cookie).toContain('addp_rat_manager=must-not-be-used-for-glb')
  await page.reload()
  await expect(preview.locator('.three-status')).toHaveCount(0)
  await expectColoredModel(page, preview.locator('canvas'), expect)
  backend.managedModelDenied = true
  await page.reload()
  await expect(preview.locator('.three-status.is-error')).toHaveText('denied')
  expect(backend.modelSourceRequests).toHaveLength(3)
  for (const request of backend.modelSourceRequests) {
    expect(request.authorization).toBe('Bearer manager-e2e-token')
    expect(request.cookie).toBe('')
  }
})

test('renders the official colored FBX directly and keeps colors after orbit and reopening', async ({ page }, testInfo) => {
  expect(createHash('sha256').update(COLORED_FBX).digest('hex')).toBe(COLORED_FBX_SHA256)
  const browserErrors = []
  page.on('pageerror', error => browserErrors.push(error.message))
  page.on('console', message => { if (message.type() === 'error') browserErrors.push(message.text()) })
  const locator = 'addp://engine/12/path/doc/model.fbx?type=file&item_id=1203'
  const backend = await installMockBackend(page, { exchangeModel: { format: 'fbx', locator, bytes: COLORED_FBX } })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const preview = page.locator('.model-preview')
  const canvas = preview.locator('canvas')
  await expect(canvas).toBeVisible()
  await expect(preview.locator('.three-status')).toHaveCount(0)
  const initial = await expectColoredModel(page, canvas, expect, { minimumPrimaryColors: 3 })
  await testInfo.attach('official-fbx-initial', { body: await preview.screenshot(), contentType: 'image/png' })

  const box = await canvas.boundingBox()
  await page.mouse.move(box.x + box.width * 0.5, box.y + box.height * 0.5)
  await page.mouse.down()
  await page.mouse.move(box.x + box.width * 0.7, box.y + box.height * 0.6, { steps: 16 })
  await page.mouse.up()
  await expect.poll(async () => (await modelPixels(page, canvas)).checksum).not.toBe(initial.checksum)
  await expectColoredModel(page, canvas, expect)
  await testInfo.attach('official-fbx-orbited', { body: await preview.screenshot(), contentType: 'image/png' })

  await page.reload()
  await expect(canvas).toBeVisible()
  await expect(preview.locator('.three-status')).toHaveCount(0)
  await expectColoredModel(page, canvas, expect)
  await page.setViewportSize({ width: 900, height: 700 })
  await expectColoredModel(page, canvas, expect)
  expect(backend.modelSourceRequests).toEqual([
    { locator, storage_ref: 'doc/model.fbx' },
    { locator, storage_ref: 'doc/model.fbx' }
  ])
  expect(backend.quickViewActions).toEqual([])
  expect(browserErrors).toEqual([])
})

for (const format of ['dae', '3ds', 'max']) {
  test(`offers GLB generation for an unsupported direct ${format.toUpperCase()} preview`, async ({ page }) => {
    const locator = `addp://engine/12/path/doc/model.${format}?type=file&item_id=1203`
    const backend = await installMockBackend(page, { exchangeModel: { format, locator } })
    await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)

    await expect.poll(() => backend.capabilityLocators).toContain(locator)
    await expect(page.getByRole('button', { name: '生成 GLB 快显', exact: true })).toBeVisible()
  })
}

for (const locale of ['zh-cn', 'en']) {
  test(`confirms an existing unavailable GLB before any generation request in ${locale}`, async ({ page }) => {
    const locator = 'addp://engine/12/path/doc/model.3ds?type=file&item_id=1203'
    await installMockBackend(page, { locale, exchangeModel: { format: '3ds', locator } })
    const requests = []
    const browserErrors = []
    page.on('console', message => { if (message.type() === 'error') browserErrors.push(message.text()) })
    page.on('pageerror', error => browserErrors.push(error.message))
    await page.route('**/api/v1/manager/quick-view/capability?**', route => fulfillJSON(route, {
      locator, source_kind: 'model_3d', source_engine_id: 12,
      model_3d: { format: '3ds', has_current_result: true },
      can_use_quick_view: false, status: 'unavailable', unavailable_reason: 'requires_glb_generation',
      available_actions: ['generate_model_3d_glb']
    }))
    await page.route('**/api/v1/manager/quick-view/actions', route => {
      requests.push(route.request().postDataJSON())
      return fulfillJSON(route, {}, 202)
    })
    await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
    const generate = page.getByRole('button', { name: locale === 'zh-cn' ? '生成 GLB 快显' : 'Generate GLB Quick View', exact: true })
    const dialog = page.locator('.el-message-box')
    await generate.click()
    await expect(dialog).toBeVisible()
    expect(requests).toEqual([])
    await dialog.getByRole('button', { name: locale === 'zh-cn' ? '取消' : 'Cancel', exact: true }).click()
    await expect(generate).toBeEnabled()
    expect(requests).toEqual([])
    await generate.click()
    await expect(dialog).toBeVisible()
    expect(requests).toEqual([])
    await dialog.getByRole('button', { name: locale === 'zh-cn' ? '确认覆盖' : 'Overwrite', exact: true }).click()
    await expect(generate).toBeEnabled()
    expect(requests).toEqual([{ locator, action: 'generate_model_3d_glb', existing_result_action: 'overwrite' }])
    await expect(page.locator('.el-message--error')).toHaveCount(0)
    expect(browserErrors).toEqual([])
  })

  for (const failure of [
    { status: 403, code: 'source_authorization_required', text: ['无法取得源文件及关联文件的读取授权，请核对源数据读取权限。', 'Could not obtain read authorization for the source file and its related files. Check source data read permissions.'] },
    { status: 409, code: 'source_composition_incomplete', text: ['原始模型及关联文件的组成信息不完整，请重新扫描模型所在目录后再生成快显。', 'The original model and related file composition is incomplete. Rescan the model directory before generating a quick view.'] },
    { status: 403, code: '', text: ['没有生成快显所需的权限，请核对功能权限及原始数据读取授权。', 'Quick view generation is not permitted. Check functional permissions and source data read authorization.'] },
    { status: 403, code: 'source_authorization_required', overwrite: true, text: ['无法取得源文件及关联文件的读取授权，请核对源数据读取权限。', 'Could not obtain read authorization for the source file and its related files. Check source data read permissions.'] }
  ]) {
    test(`explains GLB source failure ${failure.status} ${failure.code || 'generic'} overwrite=${!!failure.overwrite} in ${locale}`, async ({ page }) => {
      const locator = 'addp://engine/12/path/doc/model.3ds?type=file&item_id=1203'
      const backend = await installMockBackend(page, { locale, exchangeModel: { format: '3ds', locator } })
      const requests = []
      await page.route('**/api/v1/manager/quick-view/actions', route => {
        requests.push(route.request().postDataJSON())
        if (failure.overwrite && requests.length === 1) {
          return fulfillJSON(route, { error: 'Existing result requires confirmation', code: 'existing_result_action_required' }, 409)
        }
        return fulfillJSON(route, { error: 'private upstream response detail', error_code: failure.code }, failure.status)
      })
      await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
      const generate = page.getByRole('button', { name: locale === 'zh-cn' ? '生成 GLB 快显' : 'Generate GLB Quick View', exact: true })
      await generate.click()
      if (failure.overwrite) {
        await page.locator('.el-message-box').getByRole('button', { name: locale === 'zh-cn' ? '确认覆盖' : 'Overwrite', exact: true }).click()
      }
      await expect(page.locator('.el-message--error')).toHaveText(failure.text[locale === 'zh-cn' ? 0 : 1])
      await expect(page.locator('.el-message--error')).not.toContainText('private upstream')
      await expect(generate).toBeEnabled()
      expect(requests).toEqual([
        { locator, action: 'generate_model_3d_glb' },
        ...(failure.overwrite ? [{ locator, action: 'generate_model_3d_glb', existing_result_action: 'overwrite' }] : [])
      ])
      expect(backend.quickViewActions).toEqual([])
    })
  }
}

test('hides GLB generation when FTP source capability excludes the format', async ({ page }) => {
  const locator = 'addp://engine/12/path/doc/model.max?type=file&item_id=1203'
  const backend = await installMockBackend(page, { exchangeModel: { format: 'max', locator } })
  await page.route('**/api/v1/manager/quick-view/capability?**', async route => {
    await fulfillJSON(route, {
      locator, source_kind: 'model_3d', source_engine_id: 12,
      model_3d: { format: 'max' }, can_use_quick_view: false,
      status: 'unavailable', unavailable_reason: 'model_3d_glb_source_not_supported',
      available_actions: []
    })
  })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const notice = page.locator('.quick-view-status-icon.is-info')
  await expect(notice).toBeVisible()
  await notice.hover()
  await expect(page.getByRole('tooltip')).toContainText('FTP 的 GLB 生成仅接受已确认完整组成的 IFC、3DS、DAE、OBJ、STL 模型。')
  await expect(page.getByRole('button', { name: '生成 GLB 快显', exact: true })).toHaveCount(0)
  expect(backend.quickViewActions).toEqual([])
})

for (const unit of ['', 'mm']) {
  test(`MAX GLB generation ${unit ? 'uses selected millimetres' : 'allows default metres without a selection'}`, async ({ page }) => {
    const locator = 'addp://engine/12/path/doc/model.max?type=file&item_id=1203'
    const backend = await installMockBackend(page, { exchangeModel: { format: 'max', locator } })
    await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
    const selector = page.getByRole('combobox', { name: 'MAX 源单位' })
    await expect(selector).toBeVisible()
    await expect(page.getByText('未选择时默认米（m）', { exact: true })).toBeVisible()
    if (unit) {
      await page.getByText('未选择时默认米（m）', { exact: true }).click()
      await page.getByRole('option', { name: '毫米（mm）', exact: true }).click()
    }
    await page.getByRole('button', { name: '生成 GLB 快显', exact: true }).click()
    await expect.poll(() => backend.quickViewActions).toEqual([{
      locator, action: 'generate_model_3d_glb', ...(unit ? { source_unit: unit } : {})
    }])
  })
}

test('MAX texture dialog validates declarations and submits them with default units', async ({ page }) => {
  const locator = 'addp://engine/12/path/doc/model.max?type=file&item_id=1203'
  const backend = await installMockBackend(page, { exchangeModel: { format: 'max', locator } })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  await page.getByRole('button', { name: '外部贴图（0）' }).click()
  const dialog = page.getByRole('dialog', { name: 'MAX 外部贴图' })
  await dialog.getByRole('button', { name: '添加贴图' }).click()
  const save = dialog.getByRole('button', { name: '保存', exact: true })
  await expect(save).toBeDisabled()
  await dialog.getByRole('textbox', { name: '第 1 项贴图引用' }).fill('C:\\old\\brick.png')
  await dialog.getByRole('textbox', { name: '第 1 项图片路径' }).fill('../brick.png')
  await expect(save).toBeDisabled()
  await dialog.getByRole('textbox', { name: '第 1 项图片路径' }).fill('textures/brick.png')
  await save.click()
  await expect(page.getByRole('button', { name: '外部贴图（1）' })).toBeVisible()
  await page.getByRole('button', { name: '生成 GLB 快显', exact: true }).click()
  await expect.poll(() => backend.quickViewActions).toEqual([{
    locator, action: 'generate_model_3d_glb', texture_files: { 'C:\\old\\brick.png': 'textures/brick.png' }
  }])
})

test('MAX task creation reuses conversion controls and keeps cancelled texture edits out of the request', async ({ page }) => {
  const locator = 'addp://engine/12/path/doc/model.max?type=file&item_id=1203'
  const backend = await installMockBackend(page, { exchangeModel: { format: 'max', locator } })
  await page.goto('/tasks/quick-view?task_type=model_3d_glb_generation&create=1')
  const creator = page.getByRole('dialog', { name: '新建快显任务' })
  await chooseEngine(page, creator, NFS_ENGINE.name)
  await treeNodeContent(creator, 'model.max').click()
  await creator.getByText('未选择时默认米（m）', { exact: true }).click()
  await page.getByRole('option', { name: '毫米（mm）', exact: true }).click()
  await creator.getByRole('button', { name: '外部贴图（0）' }).click()
  const textures = page.getByRole('dialog', { name: 'MAX 外部贴图' })
  await textures.getByRole('button', { name: '添加贴图' }).click()
  await textures.getByRole('textbox', { name: '第 1 项贴图引用' }).fill('old.png')
  await textures.getByRole('textbox', { name: '第 1 项图片路径' }).fill('textures/old.png')
  await textures.getByRole('button', { name: '取消', exact: true }).click()
  await expect(creator.getByRole('button', { name: '外部贴图（0）' })).toBeVisible()
  await creator.getByRole('button', { name: '生成并执行', exact: true }).click()
  await expect.poll(() => backend.quickViewActions).toEqual([{ locator, action: 'generate_model_3d_glb', source_unit: 'mm' }])
})

test('selects a spatial table through the shared picker and applies capability facts', async ({ page }) => {
  const backend = await installMockBackend(page)
  await page.goto('/tasks/spatial?task_type=vector_tile_set_generation&create=1')

  const dialog = page.getByRole('dialog', { name: '新建任务' })
  await expect(dialog).toBeVisible()
  await chooseEngine(page, dialog, POSTGRES_ENGINE.name)
  await expandTreeNode(dialog, 'public')
  await treeNodeContent(dialog, 'farmland').click()

  await expect(dialog.locator('.selection-summary')).toContainText('public.farmland')
  await expect(dialog.locator('.selection-summary')).toContainText('farmland')
  await expect(dialog.getByText('geometry', { exact: true }).first()).toBeVisible()
  await expect.poll(() => backend.capabilityLocators).toEqual([FARMLAND_LOCATOR])
})

test('a failed lazy directory load can be retried without changing engines', async ({ page }) => {
  await installMockBackend(page)
  let attempts = 0
  await page.route('**/api/v1/meta/resource-tree/11/node?**', async route => {
    const locator = new URL(route.request().url()).searchParams.get('locator') || ''
    if (!locator.includes('/path/public?')) return route.fallback()
    attempts += 1
    if (attempts === 1) return fulfillJSON(route, { error: '目录读取暂时失败' }, 500)
    return fulfillJSON(route, { children: postgresTree().children[0].children })
  })
  await page.goto('/tasks/spatial?task_type=vector_tile_set_generation&create=1')
  const dialog = page.getByRole('dialog', { name: '新建任务' })
  await chooseEngine(page, dialog, POSTGRES_ENGINE.name)
  await expandTreeNode(dialog, 'public')
  await expect(page.locator('.el-message--error')).toBeVisible()
  await expect(treeNodeContent(dialog, 'public').locator('..')).toHaveAttribute('aria-expanded', 'false')
  await expandTreeNode(dialog, 'public')
  await expect(treeNodeContent(dialog, 'farmland')).toBeVisible()
  expect(attempts).toBe(2)
})

test('a lazy directory stays collapsed when its delayed children arrive', async ({ page }) => {
  await installMockBackend(page)
  let releaseChildren
  let attempts = 0
  await page.route('**/api/v1/meta/resource-tree/11/node?**', async route => {
    const locator = new URL(route.request().url()).searchParams.get('locator') || ''
    if (!locator.includes('/path/public?')) return route.fallback()
    attempts += 1
    await new Promise(resolve => { releaseChildren = resolve })
    return fulfillJSON(route, { children: postgresTree().children[0].children })
  })
  await page.goto('/tasks/spatial?task_type=vector_tile_set_generation&create=1')
  const dialog = page.getByRole('dialog', { name: '新建任务' })
  await chooseEngine(page, dialog, POSTGRES_ENGINE.name)
  await expandTreeNode(dialog, 'public')
  await expect.poll(() => typeof releaseChildren).toBe('function')
  const content = treeNodeContent(dialog, 'public')
  await expect(content.locator('.el-tree-node__loading-icon')).toBeVisible()
  await content.locator(':scope > .el-tree-node__expand-icon').click()
  const response = page.waitForResponse(response => response.url().includes('/11/node') && response.url().includes('public'))
  releaseChildren()
  await response
  await expect(content.locator('.el-tree-node__loading-icon')).toHaveCount(0)
  await expect(content.locator('..')).toHaveAttribute('aria-expanded', 'false')
  await content.locator(':scope > .el-tree-node__expand-icon').click()
  await expect(treeNodeContent(dialog, 'farmland')).toBeVisible()
  expect(attempts).toBe(1)
})

test('restores the source table from the unified spatial task create URL', async ({ page }) => {
  const backend = await installMockBackend(page)
  await page.goto(`/tasks/spatial?task_type=vector_tile_set_generation&create=1&locator=${encodeURIComponent(FARMLAND_LOCATOR)}`)

  const dialog = page.getByRole('dialog', { name: '新建任务' })
  await expect(dialog).toBeVisible()
  await expect(dialog.locator('.selection-summary')).toContainText('public.farmland')
  await expect.poll(() => backend.capabilityLocators).toContain(FARMLAND_LOCATOR)
})

test('creates a managed quick-view task from one selected source without a target', async ({ page }) => {
  const backend = await installMockBackend(page)
  await page.goto('/tasks/quick-view?task_type=vector_tile_cache_generation&create=1')

  const dialog = page.getByRole('dialog', { name: '新建快显任务' })
  await expect(dialog).toBeVisible()
  await chooseEngine(page, dialog, POSTGRES_ENGINE.name)
  await expandTreeNode(dialog, 'public')
  await treeNodeContent(dialog, 'farmland').click()

  await expect(dialog.getByText('矢量瓦片缓存', { exact: true })).toBeVisible()
  await expect(dialog.getByText('目标', { exact: true })).toHaveCount(0)
  await dialog.getByRole('button', { name: '生成并执行' }).click()

  await expect.poll(() => backend.quickViewActions).toEqual([{
    locator: FARMLAND_LOCATOR,
    action: 'generate_vector_tile_cache'
  }])
})

test('opens the source preview when the selected source already has a current quick-view result', async ({ page }) => {
  const backend = await installMockBackend(page)
  await page.goto(`/tasks/quick-view?task_type=vector_tile_cache_generation&create=1&locator=${encodeURIComponent(RIVERS_LOCATOR)}`)

  const dialog = page.getByRole('dialog', { name: '新建快显任务' })
  await expect(dialog.getByText('当前源数据已存在可直接使用的快显结果，无需重复生成。')).toBeVisible()
  await expect(dialog.getByRole('button', { name: '生成并执行' })).toHaveCount(0)
  await dialog.getByRole('button', { name: '查看已有结果' }).click()

  await expect.poll(() => backend.preferredModeRequests).toEqual([{
    locator: RIVERS_LOCATOR,
    preferred_mode: 'map_quick_view'
  }])

  await expect.poll(() => {
    const url = new URL(page.url())
    return { pathname: url.pathname, locator: url.searchParams.get('locator') }
  }).toEqual({ pathname: '/data-explorer', locator: RIVERS_LOCATOR })
})

test('opens a managed quick-view task source from the task list without exposing infra result navigation', async ({ page }) => {
  const backend = await installMockBackend(page, { includeResultTask: true })
  await page.goto('/tasks/quick-view')

  const row = page.getByRole('row', { name: /public\.rivers 瓦片缓存/ })
  await expect(row.getByRole('button', { name: '结果', exact: true })).toHaveCount(0)
  await expect(row.getByText('可用', { exact: true })).toBeVisible()
  await row.getByRole('button', { name: '源数据', exact: true }).click()

  await expect.poll(() => {
    const url = new URL(page.url())
    return { pathname: url.pathname, locator: url.searchParams.get('locator') }
  }).toEqual({ pathname: '/data-explorer', locator: RIVERS_LOCATOR })
  expect(backend.taskDetailRequests).toEqual([])
  expect(backend.preferredModeRequests).toEqual([])
})

test('opens a spatial task target only after resolving the Meta data item', async ({ page }) => {
  const backend = await installMockBackend(page, { includeSpatialTask: true })
  await page.goto('/tasks/spatial')

  const row = page.getByRole('row', { name: /耕地矢量瓦片集/ })
  await row.getByRole('button', { name: '目标数据', exact: true }).click()

  await expect.poll(() => backend.targetItemLookups).toEqual([{
    engineID: '12',
    catalogPath: 'tiles/farmland.pmtiles'
  }])
  await expect.poll(() => {
    const url = new URL(page.url())
    return { pathname: url.pathname, locator: url.searchParams.get('locator') }
  }).toEqual({ pathname: '/data-explorer', locator: TILE_SET_LOCATOR })
})

test('filters failed generation tasks and deletes only the selected tasks', async ({ page }) => {
  const backend = await installMockBackend(page, { includeFailedTasks: true })
  await page.goto('/tasks/quick-view')

  await page.locator('.toolbar .el-select').nth(1).click()
  await page.getByRole('option', { name: '失败', exact: true }).click()

  await expect.poll(() => backend.taskListQueries.some(query => (
    query.category === 'managed_quick_view' && query.executionStatus === 'failed'
  ))).toBe(true)
  await expect.poll(() => new URL(page.url()).searchParams.get('execution_status')).toBe('failed')

  const farmlandRow = page.getByRole('row', { name: /失败任务 - farmland/ })
  const buildingRow = page.getByRole('row', { name: /失败任务 - building/ })
  await farmlandRow.locator('.el-checkbox').click()
  await buildingRow.locator('.el-checkbox').click()
  await page.getByRole('button', { name: '批量删除（2）', exact: true }).click()

  const dialog = page.getByRole('dialog', { name: '批量删除任务' })
  await expect(dialog).toContainText('确认删除已选择的 2 个任务定义？')
  await dialog.getByRole('button', { name: '确定', exact: true }).click()

  await expect.poll(() => [...backend.deletedTasks].sort()).toEqual([
    'model_3d_glb_generation/72',
    'vector_tile_cache_generation/71'
  ])
  await expect(page.getByText('已删除 2 个任务')).toBeVisible()
  await expect(page.getByText('暂无数据任务')).toBeVisible()
  expect(backend.tasks.map(task => task.id)).toEqual([73])
})

test('filters generation tasks with missing resource bindings and explains the issue', async ({ page }) => {
  const backend = await installMockBackend(page, { includeFailedTasks: true })
  await page.goto('/tasks/quick-view?binding_status=missing')

  await expect.poll(() => backend.taskListQueries.some(query => (
    query.category === 'managed_quick_view' && query.bindingStatus === 'missing'
  ))).toBe(true)
  await expect(page.getByText('失败任务 - farmland')).toBeVisible()
  await expect(page.getByText('失败任务 - building')).toBeVisible()
  await expect(page.getByText('成功任务 - rivers')).toHaveCount(0)
  await expect(page.getByText('源数据缺失', { exact: true })).toBeVisible()
  await expect(page.getByText('引擎已删除', { exact: true })).toBeVisible()
})

test('rebinds a missing managed quick-view task without starting an execution', async ({ page }) => {
  const backend = await installMockBackend(page, { includeFailedTasks: true })
  await page.goto('/tasks/quick-view?binding_status=missing')

  const row = page.getByRole('row', { name: /失败任务 - farmland/ })
  await row.getByRole('button', { name: '重新绑定', exact: true }).click()

  await expect.poll(() => {
    const url = new URL(page.url())
    return {
      taskType: url.searchParams.get('task_type'),
      rebindTaskID: url.searchParams.get('rebind_task_id')
    }
  }).toEqual({ taskType: 'vector_tile_cache_generation', rebindTaskID: '71' })
  await page.reload()

  const dialog = page.getByRole('dialog', { name: '重新绑定源资源' })
  await expect(dialog).toContainText('重新绑定不会自动执行任务')
  await chooseEngine(page, dialog, POSTGRES_ENGINE.name)
  await expandTreeNode(dialog, 'public')
  await treeNodeContent(dialog, 'rivers').click()
  await dialog.getByRole('button', { name: '确认重新绑定', exact: true }).click()

  await expect.poll(() => backend.rebindRequests).toEqual([{
    taskType: 'vector_tile_cache_generation',
    taskID: 71,
    body: { version: 1, locator: RIVERS_LOCATOR }
  }])
  expect(backend.quickViewActions).toEqual([])
  await expect(page.getByText('源资源已重新绑定，可按需执行任务')).toBeVisible()
  await expect(page.getByText('失败任务 - farmland')).toHaveCount(0)
})

test('creates a PPTX PDF quick-view task through its owner action', async ({ page }) => {
  const backend = await installMockBackend(page)
  await page.goto('/tasks/quick-view?task_type=pptx_pdf_generation&create=1')

  const dialog = page.getByRole('dialog', { name: '新建快显任务' })
  await chooseEngine(page, dialog, NFS_ENGINE.name)
  await expandTreeNode(dialog, 'doc')
  await treeNodeContent(dialog, 'slides.pptx').click()

  await expect(dialog.getByText('演示文稿 PDF', { exact: true })).toBeVisible()
  await dialog.getByRole('button', { name: '生成并执行' }).click()
  await expect.poll(() => backend.quickViewActions).toContainEqual({
    locator: SLIDES_LOCATOR,
    action: 'generate_pptx_pdf'
  })
})

test('keeps directory and file vectorization semantics in the shared picker', async ({ page }) => {
  await installMockBackend(page)
  await page.goto('/tasks/embedding?create=1')

  const dialog = page.getByRole('dialog', { name: '新建向量化任务' })
  await expect(dialog).toBeVisible()
  await chooseEngine(page, dialog, NFS_ENGINE.name)
  await treeNodeContent(dialog, 'doc').click()

  await expect(dialog.locator('.selected-resource')).toContainText('节点')
  await expect(dialog.locator('.selected-resource')).toContainText('Business NFS / doc')
  await expect(dialog.getByText('递归', { exact: true })).toBeVisible()

  await expandTreeNode(dialog, 'doc')
  await treeNodeContent(dialog, 'README.md').click()

  await expect(dialog.locator('.selected-resource')).toContainText('数据项')
  await expect(dialog.locator('.selected-resource')).toContainText('Business NFS / doc/README.md')
  await expect(dialog.getByText('递归', { exact: true })).toHaveCount(0)
})

test('keeps a deep resource-tree node selected and populated after a basic refresh', async ({ page }) => {
  const browserErrors = []
  page.on('console', message => {
    if (message.type() === 'error') browserErrors.push(message.text())
  })
  page.on('pageerror', error => browserErrors.push(error.message))

  const backend = await installMockBackend(page, { refreshRegression: true })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(DOC_LOCATOR)}`)

  const docContent = treeNodeContent(page, 'doc')
  const nodeRefresh = docContent.getByTitle('基础刷新：重新发现此节点下的新资源')
  await expect(docContent).toBeVisible()
  await expect(docContent.locator('..')).toHaveClass(/is-current/)
  await expect(page.getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'slides.pptx', exact: true })).toBeVisible()
  await expect(nodeRefresh).toBeVisible()

  await nodeRefresh.click()

  await expect.poll(() => backend.nodeRefreshRequests).toEqual([DOC_LOCATOR])
  await expect.poll(() => backend.scanExecutionRequests).toBe(1)
  await expect.poll(() => backend.treeRequests).toBe(1)
  await expect(docContent.locator('..')).toHaveClass(/is-current/)
  await expect(page.getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'slides.pptx', exact: true })).toBeVisible()

  await expandTreeNode(page, 'doc')
  await expect(page.getByTitle('深度刷新：重建当前数据项的完整元数据')).toHaveCount(2)
  expect(browserErrors).toEqual([])
})

async function chooseEngine(page, dialog, engineName) {
  await dialog.locator('.resource-tree-picker .el-select').first().click()
  await page.getByRole('option', { name: new RegExp(engineName) }).click()
}

function treeNodeContent(scope, label) {
  return scope.locator('.el-tree-node__content').filter({
    hasText: new RegExp(`^\\s*${escapeRegExp(label)}\\s*$`)
  }).first()
}

async function pickerNodeClasses(scope, label) {
  return treeNodeContent(scope, label).locator('.picker-node').evaluate(element => element.className)
}

async function expandTreeNode(scope, label) {
  const content = treeNodeContent(scope, label)
  const expandIcon = content.locator(':scope > .el-tree-node__expand-icon')
  await expect(expandIcon).toBeVisible()
  if (!(await expandIcon.getAttribute('class'))?.includes('expanded')) {
    await expandIcon.click()
  }
}

function escapeRegExp(value) {
  return String(value).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

async function installMockBackend(page, options = {}) {
  const recordSet = options.recordSet
  const recordNode = recordSet && {
    id: recordSet.locator, locator: recordSet.locator, label: 'sample', type: recordSet.type,
    children: [], metadata: { item_id: 1204, data_type: options.keyValue ? 'key_value' : 'table', layout: 'single' }
  }
  const recordTree = recordNode && { ...nfsTree(), children: [recordNode] }
  const exchangeModel = options.exchangeModel
  const modelNode = exchangeModel && {
    id: exchangeModel.locator,
    locator: exchangeModel.locator,
    label: `model.${exchangeModel.format}`,
    type: 'file',
    path: `doc/model.${exchangeModel.format}`,
    children: [],
    metadata: { item_id: 1203, data_type: 'model_3d', format: exchangeModel.format, layout: 'single' }
  }
  const modelDirectory = modelNode && { ...nfsDocNode(), children: [modelNode] }
  const modelTree = modelNode && { ...nfsTree(), children: [modelDirectory] }
  const tasks = options.includeFailedTasks
    ? failedTaskFixtures()
    : (options.includeResultTask ? [resultTask()] : (options.includeSpatialTask ? [spatialTask()] : []))
  const state = {
    previewLocators: [],
    previewQueries: [],
    capabilityLocators: [],
    quickViewActions: [],
    modelSourceRequests: [],
    managedModelDenied: false,
    preferredModeRequests: [],
    taskDetailRequests: [],
    taskListQueries: [],
    deletedTasks: [],
    rebindRequests: [],
    nodeRefreshRequests: [],
    scanExecutionRequests: 0,
    treeRequests: 0,
    targetItemLookups: [],
    tasks
  }

  await page.addInitScript(locale => {
    localStorage.setItem('addp-lang', locale)
    localStorage.setItem('theme-mode', 'light')
  }, options.locale || 'zh-cn')

  await page.route('**/plugins/manifest.json', route => fulfillJSON(route, { scripts: exchangeModel?.bytes ? ['/plugins/model-3d-preview.js'] : options.keyValue ? ['/plugins/key-value-preview.js'] : recordSet ? ['/plugins/table-preview.js'] : [] }))
  await page.route('**/api/v1/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname

    if (path === '/api/v1/system/refresh') {
      return fulfillJSON(route, { access_token: 'manager-e2e-token', expires_in: 3600 })
    }
    if (path === '/api/v1/system/users/me') {
      return fulfillJSON(route, options.profile || { id: '1', display_name: 'manager-e2e', local_account: { username: 'manager-e2e' } })
    }
    if (path === '/api/v1/system/auth/context') {
      return fulfillJSON(route, managerAuthContext)
    }
    if (path === '/api/v1/meta/engines') {
      return fulfillJSON(route, [POSTGRES_ENGINE, NFS_ENGINE])
    }
    if (path === '/api/v1/meta/items/by-catalog-path') {
      state.targetItemLookups.push({
        engineID: url.searchParams.get('engine_id') || '',
        catalogPath: url.searchParams.get('catalog_path') || ''
      })
      return fulfillJSON(route, {
        id: 1301,
        engine_id: NFS_ENGINE.id,
        item_type: 'file',
        full_name: 'tiles/farmland.pmtiles'
      })
    }
    if (path === `/api/v1/meta/resource-tree/${POSTGRES_ENGINE.id}`) {
      return fulfillJSON(route, postgresTree())
    }
    if (path === `/api/v1/meta/resource-tree/${POSTGRES_ENGINE.id}/node`) {
      const locator = url.searchParams.get('locator') || ''
      return fulfillJSON(route, {
        children: locator.includes('/path/public?')
          ? postgresTree().children[0].children
          : postgresTree().children
      })
    }
    if (path === `/api/v1/meta/resource-tree/${POSTGRES_ENGINE.id}/ancestors`) {
      return fulfillJSON(route, { ancestors: postgresAncestors(url.searchParams.get('locator')) })
    }
    if (path === `/api/v1/meta/resource-tree/${NFS_ENGINE.id}`) {
      state.treeRequests += 1
      return fulfillJSON(route, recordTree || modelTree || (options.refreshRegression ? nfsShallowTree() : nfsTree()))
    }
    if (path === `/api/v1/meta/resource-tree/${NFS_ENGINE.id}/ancestors`) {
      const locator = url.searchParams.get('locator') || ''
      if (recordSet) return fulfillJSON(route, { target_locator: recordSet.locator, ancestors: [recordTree, recordNode] })
      if (exchangeModel) {
        return fulfillJSON(route, {
          target_locator: exchangeModel.locator,
          ancestors: [modelTree, modelDirectory, modelNode]
        })
      }
      if (locator === TILE_SET_LOCATOR) {
        return fulfillJSON(route, {
          target_locator: TILE_SET_LOCATOR,
          ancestors: [nfsShallowTree(), nfsTilesNode(), nfsTileSetNode()]
        })
      }
      return fulfillJSON(route, {
        target_locator: DOC_LOCATOR,
        ancestors: [nfsShallowTree(), nfsDocNode()]
      })
    }
    if (path === `/api/v1/meta/resource-tree/${NFS_ENGINE.id}/refresh` && request.method() === 'POST') {
      state.nodeRefreshRequests.push(url.searchParams.get('locator') || '')
      return fulfillJSON(route, {
        run: {
          execution_id: 'node-refresh-execution-1',
          status: 'pending',
          progress: 10,
          current_step: 'queued'
        }
      }, 202)
    }
    if (path === '/api/v1/meta/executions/node-refresh-execution-1') {
      state.scanExecutionRequests += 1
      return fulfillJSON(route, {
        execution_id: 'node-refresh-execution-1',
        status: 'success',
        progress: 100,
        current_step: 'completed'
      })
    }
    if (path === `/api/v1/meta/resource-tree/${NFS_ENGINE.id}/node`) {
      const locator = url.searchParams.get('locator') || ''
      if (recordSet) return fulfillJSON(route, { children: [recordNode] })
      if (exchangeModel) return fulfillJSON(route, { children: [modelNode] })
      return fulfillJSON(route, locator === DOC_LOCATOR ? nfsDocNode() : nfsTree())
    }
    if (path === '/api/v1/manager/preview' && recordSet) {
      state.previewLocators.push(url.searchParams.get('locator'))
      state.previewQueries.push(Object.fromEntries(url.searchParams))
      return fulfillJSON(route, {
        preview_type: options.keyValue ? 'key_value' : 'table',
        data: options.keyValue ? { mode: 'key_value', total: 0, ...(url.searchParams.has('key_name') ? { key_value: options.keyValue } : { keyspace: options.keyspacePages?.[url.searchParams.get('key_prefix') || '']?.[url.searchParams.get('key_cursor') || ''] || { database: 0, keys: [{ key: 'k:c2FtcGxl', name: { encoding: 'utf8', value: 'sample' }, ...options.keyValue }], complete: true, next_cursor: '0' } }), columns: [], rows: [], item_meta: { attributes: [{ key: 'item', value: { data_type: 'key_value', layout: 'single' } }] } } : { mode: 'table', preview_kind: 'dynamic_schema_record_set', columns: ['order_id', 'customer', 'items'],
          rows: recordSet.rows, total: recordSet.rows.length, page: 1, page_size: 20 },
        metadata: { item_id: 1204, meta_scanned: true }
      })
    }
    if (path === '/api/v1/manager/model_3d_glb/91/content' && exchangeModel?.managed) {
      const headers = await request.allHeaders()
      if (url.searchParams.get('cookie_probe') === '1') {
        state.modelCookieProbe = { cookie: headers.cookie || '' }
        return fulfillJSON(route, { error: 'current User required' }, 401)
      }
      state.modelSourceRequests.push({ authorization: headers.authorization, cookie: headers.cookie || '' })
      if (state.managedModelDenied) return fulfillJSON(route, { error: 'denied' }, 403)
      return route.fulfill({ contentType: 'model/gltf-binary', body: exchangeModel.bytes })
    }
    if (path === '/api/v1/manager/storage-stream' && exchangeModel?.bytes) {
      state.modelSourceRequests.push(Object.fromEntries(url.searchParams))
      return route.fulfill({ contentType: 'application/octet-stream', body: exchangeModel.bytes })
    }
    if (path === '/api/v1/manager/preview' && exchangeModel) {
      return fulfillJSON(route, {
        preview_type: 'object',
        data: {
          mode: 'object',
          object: {
            name: modelNode.label,
            path: modelNode.path,
            extension: exchangeModel.format,
            attributes: { item: { data_type: 'model_3d', format: exchangeModel.format, layout: 'single' } },
            content: exchangeModel.bytes ? {
              kind: 'model_3d', frontend_renderer: 'model_3d', preview_material: 'url',
              url: exchangeModel.managed ? '/api/v1/manager/model_3d_glb/91/content' : '/api/v1/manager/storage-stream?' + new URLSearchParams({ locator: exchangeModel.locator, storage_ref: modelNode.path }),
              metadata: { format: exchangeModel.format, refs: exchangeModel.refs, ...(exchangeModel.managed ? { render_source: 'model_3d_glb' } : {}) }
            } : { kind: 'unsupported' }
          }
        }
      })
    }
    if (path === '/api/v1/manager/quick-view/actions' && request.method() === 'POST') {
      const payload = request.postDataJSON()
      state.quickViewActions.push(payload)
      const isPPTX = payload.action === 'generate_pptx_pdf'
      return fulfillJSON(route, {
        task_type: isPPTX ? 'pptx_pdf_generation' : 'vector_tile_cache_generation',
        task_id: isPPTX ? 52 : 51,
        execution_id: isPPTX ? 'pptx-execution-1' : 'quick-view-execution-1',
        status: 'pending'
      }, 202)
    }
    if (path === '/api/v1/manager/quick-view/capability') {
      const locator = url.searchParams.get('locator') || ''
      state.capabilityLocators.push(locator)
      if (exchangeModel) {
        return fulfillJSON(route, {
          locator,
          source_kind: 'model_3d',
          source_engine_id: NFS_ENGINE.id,
          item_fingerprint: `fingerprint-${exchangeModel.format}`,
          model_3d: { format: exchangeModel.format },
          can_use_quick_view: false,
          available_actions: ['generate_model_3d_glb']
        })
      }
      return fulfillJSON(route, quickViewCapability(locator))
    }
    if (path === '/api/v1/manager/preview-state/preferred-mode' && request.method() === 'PATCH') {
      state.preferredModeRequests.push(request.postDataJSON())
      return fulfillJSON(route, {})
    }
    if (path === '/api/v1/manager/engines') {
      return fulfillJSON(route, { data: [POSTGRES_ENGINE, NFS_ENGINE] })
    }
    if (path === '/api/v1/manager/tasks/vector_tile_set_generation/41') {
      return fulfillJSON(route, tileCacheTask())
    }
    const taskRebindMatch = path.match(/^\/api\/v1\/manager\/tasks\/([^/]+)\/(\d+)\/rebind$/)
    if (taskRebindMatch && request.method() === 'POST') {
      const taskType = decodeURIComponent(taskRebindMatch[1])
      const taskID = Number(taskRebindMatch[2])
      state.rebindRequests.push({ taskType, taskID, body: request.postDataJSON() })
      state.tasks = state.tasks.filter(task => task.id !== taskID)
      return fulfillJSON(route, { task_type: taskType, task_id: 81, replaced_task_id: taskID })
    }
    const taskMemberMatch = path.match(/^\/api\/v1\/manager\/tasks\/([^/]+)\/(\d+)$/)
    if (taskMemberMatch && request.method() === 'GET') {
      const taskType = decodeURIComponent(taskMemberMatch[1])
      const taskID = Number(taskMemberMatch[2])
      const task = state.tasks.find(task => task.task_type === taskType && task.id === taskID) || {}
      if (taskType === 'vector_tile_cache_generation' && taskID === 61) {
        state.taskDetailRequests.push('vector_tile_cache_generation/61')
        return fulfillJSON(route, { ...task, has_current_result: options.resultExists !== false })
      }
      return fulfillJSON(route, task)
    }
    if (taskMemberMatch && request.method() === 'DELETE') {
      const taskKey = `${decodeURIComponent(taskMemberMatch[1])}/${taskMemberMatch[2]}`
      state.deletedTasks.push(taskKey)
      state.tasks = state.tasks.filter(task => `${task.task_type}/${task.id}` !== taskKey)
      return fulfillJSON(route, {})
    }
    if (path === '/api/v1/manager/tasks') {
      const executionStatus = url.searchParams.get('execution_status') || ''
      const bindingStatus = url.searchParams.get('binding_status') || ''
      state.taskListQueries.push({
        category: url.searchParams.get('category') || '',
        executionStatus,
        bindingStatus
      })
      let items = executionStatus
        ? state.tasks.filter(task => task.last_execution_status === executionStatus)
        : state.tasks
      if (bindingStatus) items = items.filter(task => task.binding_status === bindingStatus)
      return fulfillJSON(route, { items, total: items.length, page: 1, page_size: 20 })
    }
    if (path === '/api/v1/manager/vector_tile_cache') {
      return fulfillJSON(route, { data: [], total: 0 })
    }
    if (path === '/api/v1/manager/embedding_tasks' || path === '/api/v1/manager/embeddings') {
      return fulfillJSON(route, { data: [], total: 0 })
    }

    return fulfillJSON(route, {})
  })

  return state
}

function postgresTree() {
  return {
    id: 'addp://engine/11/path/?type=database&node_id=100',
    locator: 'addp://engine/11/path/?type=database&node_id=100',
    label: POSTGRES_ENGINE.name,
    type: 'database',
    children: [{
      id: 'addp://engine/11/path/public?type=schema&node_id=101',
      locator: 'addp://engine/11/path/public?type=schema&node_id=101',
      label: 'public',
      type: 'schema',
      children: [spatialTable('farmland', FARMLAND_LOCATOR, 1101), spatialTable('rivers', RIVERS_LOCATOR, 1102)]
    }]
  }
}

function spatialTable(label, locator, itemID) {
  return {
    id: locator,
    locator,
    label,
    type: 'table',
    children: [],
    metadata: {
      item_id: itemID,
      data_type: 'table',
      item_fingerprint: `fingerprint-${label}`,
      spatial: {
        geometry_columns: ['geometry'],
        primary_geometry_column: 'geometry'
      }
    }
  }
}

function postgresAncestors(locator) {
  const tree = postgresTree()
  const target = tree.children[0].children.find(node => node.locator === locator)
  return target ? [tree, tree.children[0], target] : []
}

function nfsTree() {
  return {
    id: 'addp://engine/12/path/?type=root&node_id=200',
    locator: 'addp://engine/12/path/?type=root&node_id=200',
    label: NFS_ENGINE.name,
    type: 'root',
    children: [nfsDocNode()]
  }
}

function nfsShallowTree() {
  return {
    ...nfsTree(),
    children: []
  }
}

function nfsDocNode() {
  return {
    id: DOC_LOCATOR,
    locator: DOC_LOCATOR,
    label: 'doc',
    type: 'directory',
    hasChildren: true,
    loaded: true,
    metadata: { item_count: 2, scanned_at: '2026-09-11T04:18:56Z' },
    children: [{
      id: README_LOCATOR,
      locator: README_LOCATOR,
      label: 'README.md',
      type: 'file',
      path: 'doc/README.md',
      children: [],
      metadata: { item_id: 1201, data_type: 'document', format: 'markdown' }
    }, {
      id: SLIDES_LOCATOR,
      locator: SLIDES_LOCATOR,
      label: 'slides.pptx',
      type: 'file',
      path: 'doc/slides.pptx',
      children: [],
      metadata: { item_id: 1202, data_type: 'document', format: 'pptx' }
    }]
  }
}

function nfsTilesNode() {
  return {
    id: TILES_LOCATOR,
    locator: TILES_LOCATOR,
    label: 'tiles',
    type: 'directory',
    hasChildren: true,
    loaded: true,
    children: [nfsTileSetNode()]
  }
}

function nfsTileSetNode() {
  return {
    id: TILE_SET_LOCATOR,
    locator: TILE_SET_LOCATOR,
    label: 'farmland.pmtiles',
    type: 'file',
    path: 'tiles/farmland.pmtiles',
    children: [],
    metadata: { item_id: 1301, data_type: 'file', format: 'pmtiles' }
  }
}

function quickViewCapability(locator) {
  if (locator === SLIDES_LOCATOR) {
    return {
      locator,
      source_kind: 'document',
      source_engine_id: NFS_ENGINE.id,
      item_fingerprint: 'fingerprint-slides',
      available_actions: ['generate_pptx_pdf'],
      pptx_pdf: { format: 'pptx', status: 'missing' }
    }
  }
  const parsedTable = locator === RIVERS_LOCATOR ? 'rivers' : 'farmland'
  return {
    locator,
    source_engine_id: POSTGRES_ENGINE.id,
    source_schema: 'public',
    source_table: parsedTable,
    item_fingerprint: `fingerprint-${parsedTable}`,
    quick_view: {
      geometry_column: 'geometry',
      geometry_columns: ['geometry'],
      min_zoom: 4,
      max_zoom: 12,
      target_srid: 3857
    },
    render_facts: {
      source_srid: 4326,
      render_extent: [108.5, 24.5, 114.3, 30.2],
      render_extent_srid: 4326,
      zoom_recommendation: { min_zoom: 4, max_zoom: 12, tile_budget: 10000 }
    },
    optimization: { available: true, status: 'ready' },
    realtime_tile: { performance_mode: 'native_mvt' },
    default_vector_tile_cache_id: locator === RIVERS_LOCATOR ? 61 : 0,
    available_actions: locator === RIVERS_LOCATOR ? [] : ['generate_vector_tile_cache']
  }
}

function tileCacheTask() {
  return {
    id: 41,
    name: 'public.farmland 瓦片缓存',
    description: '',
    enabled: true,
    config: {
      target: {
        source_engine_id: POSTGRES_ENGINE.id,
        source_kind: 'table',
        full_name: 'public/farmland',
        schema: 'public',
        table: 'farmland',
        item_id: 1101,
        item_fingerprint: 'fingerprint-farmland',
        locator: FARMLAND_LOCATOR
      },
      tile: {
        archive_format: 'pmtiles',
        tile_type: 'mvt',
        tile_matrix_set: 'WebMercatorQuad',
        min_zoom: 4,
        max_zoom: 12,
        source_srid: 4326,
        target_srid: 3857,
        extent_srid: 4326,
        extent: [108.5, 24.5, 114.3, 30.2]
      },
      storage: {},
      options: { geometry_column: 'geometry' }
    }
  }
}

function resultTask() {
  return {
    id: 61,
    task_type: 'vector_tile_cache_generation',
    category: 'managed_quick_view',
    name: 'public.rivers 瓦片缓存',
    enabled: true,
    has_current_result: true,
    current_result_status: 'ready',
    last_execution_status: 'success',
    last_execution_id: 'result-execution-61',
    updated_at: '2026-09-08T12:00:00Z',
    config: {
      target: {
        source_engine_id: POSTGRES_ENGINE.id,
        item_locator: RIVERS_LOCATOR
      }
    }
  }
}

function spatialTask() {
  return {
    id: 62,
    task_type: 'vector_tile_set_generation',
    category: 'spatial_business',
    name: '耕地矢量瓦片集',
    enabled: true,
    last_execution_status: 'success',
    last_execution_id: 'spatial-execution-62',
    updated_at: '2026-09-08T13:00:00Z',
    config: {
      source: {
        source_engine_id: POSTGRES_ENGINE.id,
        locator: FARMLAND_LOCATOR,
        item_id: 1101
      },
      target: {
        engine_id: NFS_ENGINE.id,
        storage_locator: 'addp://engine/12/path/tiles?type=directory&node_id=230',
        name: 'farmland.pmtiles'
      }
    }
  }
}

function failedTaskFixtures() {
  return [{
    id: 71,
    version: 1,
    task_type: 'vector_tile_cache_generation',
    category: 'managed_quick_view',
    name: '失败任务 - farmland',
    enabled: true,
    last_execution_status: 'failed',
    binding_status: 'missing',
    binding_issue: 'missing_source',
    updated_at: '2026-09-09T12:00:00Z',
    config: { target: { source_engine_id: POSTGRES_ENGINE.id, item_locator: FARMLAND_LOCATOR } }
  }, {
    id: 72,
    version: 1,
    task_type: 'model_3d_glb_generation',
    category: 'managed_quick_view',
    name: '失败任务 - building',
    enabled: true,
    last_execution_status: 'failed',
    binding_status: 'missing',
    binding_issue: 'missing_engine',
    updated_at: '2026-09-09T12:01:00Z',
    config: { source: { source_engine_id: NFS_ENGINE.id, item_locator: README_LOCATOR } }
  }, {
    id: 73,
    version: 1,
    task_type: 'vector_tile_cache_generation',
    category: 'managed_quick_view',
    name: '成功任务 - rivers',
    enabled: true,
    last_execution_status: 'success',
    binding_status: 'active',
    binding_issue: '',
    updated_at: '2026-09-09T12:02:00Z',
    config: { target: { source_engine_id: POSTGRES_ENGINE.id, item_locator: RIVERS_LOCATOR } }
  }]
}

async function fulfillJSON(route, body, status = 200) {
  await route.fulfill({
    status,
    contentType: 'application/json',
    body: JSON.stringify(body)
  })
}

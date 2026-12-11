import { expect, test } from '@playwright/test'
import { createHash } from 'node:crypto'
import { readFileSync, writeFileSync } from 'node:fs'
import { browserAPIFromNavigation, identity, json, login } from './transfer-browser-support.js'
import { modelPixels, installModelDownloadAttributeObserver, modelDownloadAttributes } from '../../../../manager/frontend/e2e/model-preview-support.js'
import { resolve } from 'node:path'

const required = name => {
  if (!process.env[name]) throw new Error(`missing Online environment: ${name}`)
  return process.env[name]
}

const permissions = ['system.engine_catalog.read', 'meta.catalog.read', 'meta.scan_task.execute', 'meta.scan_task.read',
  'manager.data_item.read', 'manager.content.read', 'manager.derived_artifact.create', 'manager.derived_artifact.read',
  'manager.derived_artifact.delete', 'manager.data_item.update']
const managerPageResponse = response => response.request().method() === 'GET' &&
  new URL(response.url()).pathname === '/api/v1/manager/engines'

async function downloadModelSource(page, frame, model) {
    const bundled = model.composition.length > 1
    const expectedName = model.full_name.split('/').at(-1) + (bundled ? '.zip' : '')
    const priorAttributes = await modelDownloadAttributes(frame)
    const [source, download] = await Promise.all([
      page.waitForResponse(response => {
        const url = new URL(response.url())
        return response.request().method() === 'GET' && url.pathname === '/api/v1/manager/downloads/file' &&
          url.searchParams.get('locator') === model.locator
      }),
      page.waitForEvent('download'),
      frame.getByRole('button', { name: /^(下载|Download)$/i }).click({ timeout: 30_000 })
    ])
    expect(source.status()).toBe(200)
    expect(await source.finished()).toBeNull()
    const headers = await source.request().allHeaders()
    expect(/^Bearer addp_at_/.test(headers.authorization || '')).toBe(true)
    expect(Object.hasOwn(headers, 'cookie')).toBe(false)
    expect([...new URL(source.url()).searchParams.keys()]).toEqual(['locator'])
    expect(await download.failure()).toBeNull()
    // The persisted download is the evidence. Chromium's response observer can
    // expose an empty attachment body even when the page saved the full file.
    // The runner independently compares these saved bytes to every seed member.
    const original = readFileSync(await download.path())
    const sourceArtifact = `ftp-${model.format}-source.${bundled ? 'zip' : model.format}`
    writeFileSync(resolve(required('ADDP_ONLINE_ARTIFACT_DIR'), sourceArtifact), original)
    const sourceDownload = { artifact: sourceArtifact, status: source.status(), size: original.length,
      sha256: createHash('sha256').update(original).digest('hex'),
      content_type: source.headers()['content-type'] || '',
      content_disposition: source.headers()['content-disposition'] || '',
      browser_download: { clicked: true, current_user: true, no_cookie: true,
        download_attribute: (await modelDownloadAttributes(frame)).slice(priorAttributes.length),
        suggested_filename: download.suggestedFilename(), saved_file_read: true } }
    // Preserve the actual saved logical object before checking it. The runner
    // verifies every bundle member against the confirmed composition and seed.
    writeFileSync(resolve(required('ADDP_ONLINE_ARTIFACT_DIR'), `ftp-${model.format}-source.json`), JSON.stringify(sourceDownload, null, 2))
    if (bundled) {
      expect(sourceDownload.content_type).toBe('application/zip')
    } else {
      expect(original.length).toBe(model.size)
      expect(sourceDownload.sha256).toBe(model.sha256)
    }
    expect(sourceDownload.browser_download.download_attribute).toEqual([{ name: expectedName, blob: true }])
    // This is the observed Chromium result for the fixed source corpus, not a
    // filename normalization rule in the product. Header and DOM remain exact.
    const expectedSuggestion = expectedName === ' 原名 %.GLB' ? '_原名 %.GLB' : expectedName
    expect(download.suggestedFilename()).toBe(expectedSuggestion)
    return sourceDownload
}

async function generateModel(page, expectedIdentity, model) {
  const route = `/manager/data-explorer?locator=${encodeURIComponent(model.locator)}`
  const sourceEngine = new URL(model.locator).pathname.split('/')[1]
  const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
  let generationRequests = 0
  const pageContents = []
  const sourceContents = []
  let basicPreview
  let api
  const observe = requestEvent => {
    if (requestEvent.method() !== 'POST') return
    const path = new URL(requestEvent.url()).pathname
    if (path === '/api/v1/manager/quick-view/actions') {
      const body = requestEvent.postDataJSON()
      if (body.locator === model.locator && body.action === 'generate_model_3d_glb') generationRequests++
    } else if (/^\/api\/v1\/manager\/(?:task-provider\/)?tasks\/model_3d_glb_generation(?:\/[1-9]\d*\/execute)?$/.test(path)) {
      generationRequests++
    }
  }
  // Keep response events synchronous: cancelled native requests can outlive
  // a switch to the generated GLB. Await only the selected proof inside the test.
  const observeContent = response => {
    const sourceURL = new URL(response.url())
    if (/^\/api\/v1\/manager\/model_3d_glb\/[1-9]\d*\/content$/.test(sourceURL.pathname)) pageContents.push(response)
    if (model.format === 'stl' && ((sourceURL.pathname === '/api/v1/manager/storage-stream' &&
      sourceURL.searchParams.get('locator') === model.locator && sourceURL.searchParams.get('storage_ref') === model.full_name) ||
      sourceURL.pathname === `/api/v1/manager/storage-assets/${sourceEngine}/items/${model.item_id}/${model.full_name}`)) sourceContents.push(response)
  }
  page.on('request', observe)
  page.on('response', observeContent)
  try {
    api = await browserAPIFromNavigation(page, required('GATEWAY_URL'), expectedIdentity,
      () => page.goto(route), managerPageResponse)
    if (model.format === 'stl') {
      await expect.poll(() => sourceContents.length, { timeout: 60_000 }).toBeGreaterThan(0)
      const native = sourceContents[0]
      expect(await native.finished()).toBeNull()
      expect(native.status()).toBe(200)
      expect(new URL(native.url()).origin).toBe(new URL(native.request().frame().url()).origin)
      expect(new URL(native.url()).searchParams.has('ticket')).toBe(false)
      const headers = await native.request().allHeaders()
      expect(/^Bearer addp_at_/.test(headers.authorization || '')).toBe(true)
      expect(Object.hasOwn(headers, 'cookie')).toBe(false)
      const bytes = await native.body()
      expect(bytes.length).toBe(model.size)
      expect(createHash('sha256').update(bytes).digest('hex')).toBe(model.sha256)
      const basic = frame.locator('.model-preview')
      await expect(basic.locator('canvas')).toBeVisible()
      await expect(basic.locator('.three-status')).toHaveCount(0)
      await expect.poll(async () => {
        const pixels = await modelPixels(page, basic.locator('canvas'))
        return (model.format === 'fbx' ? pixels.colored : pixels.neutralSolid) / pixels.total
      }).toBeGreaterThan(0.01)
      expect(generationRequests).toBe(0)
      await basic.screenshot({ path: resolve(required('ADDP_ONLINE_ARTIFACT_DIR'), `ftp-${model.format}-basic.png`) })
      writeFileSync(resolve(required('ADDP_ONLINE_ARTIFACT_DIR'), `ftp-${model.format}-basic-source.${model.format}`), bytes)
      basicPreview = { status: 200, size: bytes.length, sha256: model.sha256, rendered: true,
        user_bearer: true, cookie_sent: false, ticket_sent: false, generation_requests: 0 }

    }
    const generated = page.waitForResponse(response => {
      if (new URL(response.url()).pathname !== '/api/v1/manager/quick-view/actions' || response.request().method() !== 'POST') return false
      const body = response.request().postDataJSON()
      return body.locator === model.locator && body.action === 'generate_model_3d_glb'
    })
    await frame.getByRole('button', { name: /生成 GLB 快显|Generate GLB Quick View/ }).click()
    const response = await generated
    expect(response.status()).toBe(202)
    const started = await json(response, 'FTP model UI generation')
    expect(started.task_type).toBe('model_3d_glb_generation')
    expect(Number.isSafeInteger(started.task_id) && started.task_id > 0).toBe(true)
    expect(started.execution_id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/)
    await expect.poll(async () => {
      const execution = await json(await api.get(`/api/v1/manager/executions/${started.execution_id}`), 'FTP model execution')
      expect(execution.execution_id).toBe(started.execution_id)
      if (['failed', 'timeout', 'cancelled'].includes(execution.status)) throw new Error(`FTP ${model.format} model execution failed`)
      return execution.status
    }, { timeout: 120_000 }).toBe('success')
    const capabilityPath = `/api/v1/manager/quick-view/capability?${new URLSearchParams({ locator: model.locator })}`
    const ready = await json(await api.get(capabilityPath), 'FTP model ready capability')
    expect(ready.can_use_quick_view).toBe(true)
    expect(ready.render_source).toBe('model_3d_glb')
    const result = ready.model_3d
    expect(Number.isSafeInteger(result.result_id) && result.result_id > 0).toBe(true)
    expect(result.task_id).toBe(started.task_id)
    expect(result.last_execution_id).toBe(started.execution_id)
    expect(result.format).toBe(model.format)
    const contentPath = `/api/v1/manager/model_3d_glb/${result.result_id}/content`
    expect(result.preview_url).toBe(contentPath)
    const content = await api.get(contentPath)
    expect(content.status()).toBe(200)
    expect(content.headers()['content-type']).toContain('model/gltf-binary')
    const binary = await content.body()
    expect(binary.subarray(0, 4).toString()).toBe('glTF')
    const checksum = createHash('sha256').update(binary).digest('hex')
    const verifyPageContent = async loaded => {
      expect(await loaded.finished()).toBeNull()
      expect(new URL(loaded.url()).pathname).toBe(contentPath)
      expect(new URL(loaded.url()).origin).toBe(new URL(loaded.request().frame().url()).origin)
      expect(new URL(loaded.url()).search.length).toBe(0)
      expect(loaded.status()).toBe(200)
      const headers = await loaded.request().allHeaders()
      // Failed diagnostics must never print a Bearer, Cookie or ticket value.
      expect(/^Bearer addp_at_/.test(headers.authorization || '')).toBe(true)
      expect(Object.hasOwn(headers, 'cookie')).toBe(false)
      const bytes = await loaded.body()
      expect(bytes.length).toBe(binary.length)
      expect(createHash('sha256').update(bytes).digest('hex')).toBe(checksum)
      return bytes
    }
    await expect.poll(() => pageContents.filter(value => new URL(value.url()).pathname === contentPath).length,
      { timeout: 60_000 }).toBeGreaterThan(0)
    const actualPageBytes = await verifyPageContent(pageContents.find(value => new URL(value.url()).pathname === contentPath))
    writeFileSync(resolve(required('ADDP_ONLINE_ARTIFACT_DIR'), `ftp-${model.format}.glb`), actualPageBytes)
    const assertOnlyOriginalExecution = async () => {
      const task = await json(await api.get(`/api/v1/manager/tasks/model_3d_glb_generation/${started.task_id}`), 'FTP model task execution summary')
      expect(task.id).toBe(started.task_id)
      expect(task.task_type).toBe('model_3d_glb_generation')
      expect(task.semantic_key).toBe(model.fingerprint)
      expect(task.last_execution_id).toBe(started.execution_id)
      expect(task.last_execution_status).toBe('success')
    }
    const viewer = frame.locator('.model-preview')
    const rendered = async () => {
      await expect(viewer.locator('canvas')).toBeVisible({ timeout: 60_000 })
      await expect(viewer.locator('.three-status')).toHaveCount(0, { timeout: 60_000 })
      let pixels
      if (['3ds', 'dae', 'obj', 'gltf'].includes(model.format)) {
        await expect.poll(async () => {
          pixels = await modelPixels(page, viewer.locator('canvas'))
          return pixels.red / pixels.total
        }).toBeGreaterThan(0.001)
        expect(pixels.red / pixels.total).toBeLessThan(0.85)
        if (['obj','gltf'].includes(model.format)) {
          await expect.poll(async () => (await modelPixels(page, viewer.locator('canvas'))).blue / pixels.total).toBeGreaterThan(0.001)
        }
      } else if (model.format === 'fbx') {
        await expect.poll(async () => { pixels = await modelPixels(page, viewer.locator('canvas')); return pixels.colored / pixels.total }).toBeGreaterThan(0.01)
        expect(pixels.colored / pixels.total).toBeLessThan(0.85)
      } else {
        await expect.poll(async () => {
          pixels = await modelPixels(page, viewer.locator('canvas'))
          return pixels.neutralSolid / pixels.total
        }).toBeGreaterThan(0.01)
        expect(pixels.neutralSolid / pixels.total).toBeLessThan(0.85)
      }
    }
    await rendered()
    await viewer.screenshot({ path: resolve(required('ADDP_ONLINE_ARTIFACT_DIR'), `ftp-${model.format}-rendered.png`) })
    expect(generationRequests).toBe(1)
    await assertOnlyOriginalExecution()
    const contentCount = pageContents.length
    await api.dispose()
    api = null
    api = await browserAPIFromNavigation(page, required('GATEWAY_URL'), expectedIdentity,
      () => page.reload(), managerPageResponse)
    await expect.poll(() => pageContents.slice(contentCount).filter(value => new URL(value.url()).pathname === contentPath).length,
      { timeout: 60_000 }).toBeGreaterThan(0)
    const reused = pageContents.slice(contentCount).find(value => new URL(value.url()).pathname === contentPath)
    await verifyPageContent(reused)
    await rendered()
    expect(generationRequests).toBe(1)
    await assertOnlyOriginalExecution()
    const current = await json(await api.get(capabilityPath), 'FTP model cached capability')
    expect(current.model_3d.result_id).toBe(result.result_id)
    expect(current.model_3d.last_execution_id).toBe(started.execution_id)
    let sourceRange
    if (model.format === 'fbx') {
      const ranged = await api.get(`/api/v1/manager/storage-stream?${new URLSearchParams({locator:model.locator,storage_ref:model.full_name})}`, {headers:{Range:'bytes=4-7'}})
      expect(ranged.status()).toBe(206)
      const slice = await ranged.body()
      expect(slice.equals(Buffer.from('ara '))).toBe(true)
      sourceRange = {status:206,size:slice.length,sha256:createHash('sha256').update(slice).digest('hex'),content_range:ranged.headers()['content-range']}
    }
    const sourceDownload = await downloadModelSource(page, frame, model)
    return { format: model.format, item_id: model.item_id, task_id: started.task_id,
      execution_id: started.execution_id, result_id: result.result_id,
      size: actualPageBytes.length, sha256: checksum,
      source_download: sourceDownload, rendered: true, reopened: true, cached_without_execution: true,
      ...(basicPreview ? { basic_preview: basicPreview } : {}), ...(sourceRange ? {source_range:sourceRange} : {}) }
  } finally {
    page.off('request', observe)
    page.off('response', observeContent)
    await api?.dispose()
  }
}

async function directGLB(page, expectedIdentity, model) {
  const frame=page.frameLocator('iframe[data-testid="module-iframe"]')
  const received=[], creations=[]
  const observe=response=>{
    const url=new URL(response.url())
    if ((url.pathname==='/api/v1/manager/storage-stream' && url.searchParams.get('locator')===model.locator) ||
      (url.pathname.startsWith('/api/v1/manager/storage-assets/') && decodeURIComponent(url.pathname).endsWith(`/items/${model.item_id}/${model.full_name}`))) received.push(response)
  }
  const requested=request=>{
    if(request.method()==='POST' && /\/(quick-view\/actions|(?:task-provider\/)?tasks\/model_3d_glb_generation)/.test(new URL(request.url()).pathname)) creations.push(request)
  }
  page.on('response',observe);page.on('request',requested)
  let api
  try {
    api=await browserAPIFromNavigation(page,required('GATEWAY_URL'),expectedIdentity,
      ()=>page.goto(`/manager/data-explorer?locator=${encodeURIComponent(model.locator)}`),managerPageResponse)
    await expect.poll(()=>received.length,{timeout:60_000}).toBeGreaterThan(0)
    const response=received[0];expect(response.status()).toBe(200);expect(await response.finished()).toBeNull()
    const headers=await response.request().allHeaders()
    expect(/^Bearer addp_at_/.test(headers.authorization||'')).toBe(true)
    expect(Object.hasOwn(headers,'cookie')).toBe(false);expect(new URL(response.url()).searchParams.has('ticket')).toBe(false)
    const bytes=await response.body()
    expect(bytes.length).toBe(model.size);expect(createHash('sha256').update(bytes).digest('hex')).toBe(model.sha256)
    const viewer=frame.locator('.model-preview');await expect(viewer.locator('canvas')).toBeVisible()
    await expect(viewer.locator('.three-status')).toHaveCount(0)
    await expect.poll(async()=>{const pixels=await modelPixels(page,viewer.locator('canvas'));return pixels.neutralSolid/pixels.total}).toBeGreaterThan(0.01)
    await expect(frame.getByRole('button',{name:/生成 GLB 快显|Generate GLB Quick View/})).toHaveCount(0)
    writeFileSync(resolve(required('ADDP_ONLINE_ARTIFACT_DIR'),'ftp-glb-direct.glb'),bytes)
    await viewer.screenshot({path:resolve(required('ADDP_ONLINE_ARTIFACT_DIR'),'ftp-glb-direct.png')})
    const ranged=await api.get(`/api/v1/manager/storage-stream?${new URLSearchParams({locator:model.locator,storage_ref:model.full_name})}`,{headers:{Range:'bytes=4-7'}})
    expect(ranged.status()).toBe(206);const slice=await ranged.body();expect(slice.equals(bytes.subarray(4,8))).toBe(true)
    const sourceDownload=await downloadModelSource(page,frame,model)
    expect(creations).toHaveLength(0)
    return {format:'glb',item_id:model.item_id,size:bytes.length,sha256:model.sha256,rendered:true,
      user_bearer:true,cookie_sent:false,ticket_sent:false,generation_requests:0,
      range:{status:206,size:slice.length,sha256:createHash('sha256').update(slice).digest('hex'),content_range:ranged.headers()['content-range']},
      source_download:sourceDownload}
  }finally{page.off('response',observe);page.off('request',requested);await api?.dispose()}
}

async function withdrawnModel(page, expectedIdentity, model, published, latest) {
  const contentPath = `/api/v1/manager/model_3d_glb/${published.result_id}/content`
  const deniedResponses = []
  let api
  let contentSuccesses = 0
  let generationRequests = 0
  const isPreview = url => url.pathname === '/api/v1/manager/preview' && url.searchParams.get('locator') === model.locator
  const observeResponse = response => {
    const url = new URL(response.url())
    if (url.pathname === contentPath && response.status() === 200) contentSuccesses++
    if ((url.pathname === contentPath || isPreview(url)) && response.status() === 403) deniedResponses.push(response)
  }
  const observeRequest = event => {
    if (event.method() !== 'POST') return
    const path = new URL(event.url()).pathname
    if (path === '/api/v1/manager/quick-view/actions' || /^\/api\/v1\/manager\/(?:task-provider\/)?tasks\/model_3d_glb_generation(?:\/[1-9]\d*\/execute)?$/.test(path)) generationRequests++
  }
  page.on('response', observeResponse)
  page.on('request', observeRequest)
  try {
    api = await browserAPIFromNavigation(page, required('GATEWAY_URL'), expectedIdentity,
      () => page.goto(`/manager/data-explorer?locator=${encodeURIComponent(model.locator)}`), managerPageResponse)
    await expect.poll(() => deniedResponses.length, { timeout: 60_000 }).toBeGreaterThan(0)
    const denied = deniedResponses[0]
    const payload = await denied.json()
    expect(typeof payload.error).toBe('string')
    expect(payload.error.length).toBeGreaterThan(0)
    expect(payload.error_code).not.toBe('security_protection_required')
    expect(Object.keys(payload).every(key => ['error', 'error_code'].includes(key))).toBe(true)
    const frame = page.frameLocator('iframe[data-testid="module-iframe"]')
    await expect(frame.locator('[data-testid="preview-failure"], .model-preview .three-status.is-error').first()).toBeVisible()
    if (new URL(denied.url()).pathname === contentPath) {
      const headers = await denied.request().allHeaders()
      expect(/^Bearer addp_at_/.test(headers.authorization || '')).toBe(true)
      expect(Object.hasOwn(headers, 'cookie')).toBe(false)
      expect(new URL(denied.url()).search).toBe('')
    }
    const task = await json(await api.get(`/api/v1/manager/tasks/model_3d_glb_generation/${published.task_id}`), 'FTP withdrawn task execution summary')
    expect(task.last_execution_id).toBe(latest.execution_id)
    expect(task.last_execution_status).toBe(latest.status)
    await page.screenshot({ path: resolve(required('ADDP_ONLINE_ARTIFACT_DIR'), `ftp-${model.format}-withdrawn.png`) })
    expect(contentSuccesses).toBe(0)
    expect(generationRequests).toBe(0)
    return { format: model.format, item_id: model.item_id, result_id: published.result_id,
      status: 403, error_visible: true, content_successes: 0, generation_requests: 0,
      unchanged_execution_id: latest.execution_id, unchanged_execution_status: latest.status }
  } finally {
    page.off('response', observeResponse)
    page.off('request', observeRequest)
    await api?.dispose()
  }
}

test('FTP account root, scoped rescan, shared previews and byte-exact downloads through Console', async ({ page }) => {
  test.setTimeout(480_000)
  await installModelDownloadAttributeObserver(page)
  const expected = JSON.parse(required('ADDP_ONLINE_FTP_EXPECTATIONS'))
  const expectedIdentity = { principalID: expected.principal_id, tenantID: String(expected.tenant_id), permissions }
  const api = await browserAPIFromNavigation(page, required('GATEWAY_URL'), expectedIdentity,
    () => login(page, required('ADDP_ONLINE_TEST_USER_USERNAME'), required('ADDP_ONLINE_TEST_USER_PASSWORD'), `/meta/scan?engine_id=${expected.engine_id}`),
    response => response.request().method() === 'GET' && new URL(response.url()).pathname === '/api/v1/meta/engines')
  try {
    const auth = identity(await json(await api.get('/api/v1/system/auth/context'), 'FTP browser identity'))
    expect(auth.principalType).toBe('user')
    expect(auth.contextType).toBe('tenant')
    expect(auth.tenantID).toBe(String(expected.tenant_id))
    expect(auth.principalID).toBe(expected.principal_id)
    expect([...auth.permissions].sort()).toEqual([...permissions].sort())
    if (expected.browser_phase === 'withdrawn') {
      const models = []
      for (const model of expected.models) {
        const published = expected.browser.models.find(value => value.format === model.format)
        const latest = expected.denied_generations?.findLast(row => row.format === model.format) ??
          (expected.failed_generation?.format === model.format ? expected.failed_generation :
            { execution_id: published.execution_id, status: 'success' })
        models.push(await withdrawnModel(page, expectedIdentity, model, published, latest))
      }
      writeFileSync(required('ADDP_ONLINE_FTP_BROWSER_REPORT'), JSON.stringify({
        run_id: expected.run_id, engine_id: expected.engine_id, tenant_id: expected.tenant_id,
        principal_id: auth.principalID, browser_phase: 'withdrawn', models
      }))
      return
    }
    const meta = page.frameLocator('iframe[data-testid="module-iframe"]')
    await expect(meta.locator('.left-panel .el-table__body-wrapper tr').filter({ hasText: ({ ftp: 'Hosted FTP', nfs: 'Hosted NFS', minio: 'Hosted MinIO' })[expected.source_engine_type || 'ftp'] })).toHaveCount(1)
    const scanScope = expected.source_engine_type === 'minio' ? 'model-source' : 'examples'
    const examples = meta.locator('.right-panel .el-table__body-wrapper tr').filter({ hasText: scanScope })
    await expect(examples).toHaveCount(1)
    await examples.getByRole('button', { name: /^(扫描|Scan|重新扫描|Rescan)$/i }).click()
    const dialog = meta.getByRole('dialog', { name: /^(确认扫描范围与深度|Confirm scan scope and depth)$/i })
    await expect(dialog).toBeVisible()
    await expect(dialog).toContainText(scanScope)
    const submitted = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/meta/scan/run/manual' && response.request().method() === 'POST')
    await dialog.getByRole('button', { name: /^(确认并开始扫描|Confirm and start scan)$/i }).click()
    const response = await submitted
    const scanType = expected.source_engine_type === 'minio' ? 'bucket' : 'directory'
    const scanPayload = response.request().postDataJSON()
    expect(scanPayload.targets).toEqual([`addp://engine/${expected.engine_id}/path/${scanScope}?type=${scanType}`])
    expect(scanPayload).not.toHaveProperty('catalog_paths')
    const scan = await json(response, 'FTP UI scan')
    await expect.poll(async () => {
      const execution = await json(await api.get(`/api/v1/meta/executions/${encodeURIComponent(scan.execution_id)}`), 'FTP UI execution')
      if (['failed', 'timeout', 'cancelled'].includes(execution.status)) throw new Error('FTP UI scan failed')
      return execution.status
    }, { timeout: 120_000 }).toBe('success')
    await expect(meta.locator('.scan-status')).toContainText(/所选范围扫描已完成|The selected scope has been scanned/i)
    const items = await json(await api.get(`/api/v1/meta/engines/${expected.engine_id}/items`), 'FTP rescanned files')
    const downloads = []
    for (const sample of expected.samples) {
      expect(items.filter(item => item.full_name === sample.full_name).map(item => item.id)).toEqual([sample.item_id])
      const received = page.waitForResponse(value => new URL(value.url()).pathname === '/api/v1/manager/preview' && new URL(value.url()).searchParams.get('locator') === sample.locator)
      await page.goto(`/manager/data-explorer?locator=${encodeURIComponent(sample.locator)}`)
      const preview = await json(await received, 'FTP file preview')
      expect(preview.preview_type).toBe('table')
      expect(preview.data.columns.slice().sort()).toEqual(['amount', 'id', 'name'])
      expect(preview.data.rows).toHaveLength(3)
      const manager = page.frameLocator('iframe[data-testid="module-iframe"]')
      const rows = manager.locator('.table-preview .el-table__body-wrapper tr')
      await expect(rows).toHaveCount(3)
      const observed = []
      for (const row of await rows.all()) {
        const cells = row.locator('td .scalar-cell')
        await expect(cells).toHaveCount(3)
        const values = await cells.allTextContents()
        const record = Object.fromEntries(preview.data.columns.map((column, i) => [column, values[i]]))
        observed.push({ id: Number(record.id), name: record.name, amount: Number(record.amount) })
      }
      expect(observed.sort((a, b) => a.id - b.id)).toEqual([
        { id: 1, name: '长沙客户', amount: 100.25 }, { id: 2, name: '株洲客户', amount: 200.5 }, { id: 3, name: '湘潭客户', amount: 300.75 }
      ])
      const downloaded = page.waitForEvent('download')
      await manager.getByRole('button', { name: /^(下载|Download)$/i }).click()
      const download = await downloaded
      expect(await download.failure()).toBeNull()
      expect(download.suggestedFilename()).toBe(sample.full_name.split('/').at(-1))
      const binary = readFileSync(await download.path())
      expect(binary.length).toBe(sample.size)
      expect(createHash('sha256').update(binary).digest('hex')).toBe(sample.sha256)
      downloads.push(Object.fromEntries(['format', 'item_id', 'size', 'sha256'].map(key => [key, sample[key]])))
    }
    const direct = await directGLB(page, expectedIdentity, expected.direct_glb)
    const models = []
    expect(expected.models.map(model => model.format)).toEqual(['ifc', '3ds', 'dae', 'obj', 'stl', 'gltf', 'fbx'])
    for (const model of expected.models) models.push(await generateModel(page, expectedIdentity, model))
    writeFileSync(required('ADDP_ONLINE_FTP_BROWSER_REPORT'), JSON.stringify({
      run_id: expected.run_id, engine_id: expected.engine_id, tenant_id: expected.tenant_id,
      principal_id: auth.principalID, meta_ui_scan: true, previews: 3, downloads, models, direct_glb: direct
    }))
  } finally {
    await api.dispose()
  }
})

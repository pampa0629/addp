import { expect, test } from '@playwright/test'

const provider = {
  id: 'fixture-provider', name: 'Fixture provider', endpoint: 'https://provider.example.test/v1',
  scope_type: 'tenant', adapter_type: 'openai_compatible', status: 'active', credential: { configured: false }
}
const template = {
  code: 'custom-openai-compatible', category: 'custom', adapter_type: 'openai_compatible',
  model_discovery: 'openai_models', credential_mode: 'optional', suggested_models: []
}
const modelID = 'manual-chat-model'

function collectThinkingModeWarnings(page) {
  const warnings = []
  page.on('console', message => {
    if (message.type() === 'warning' && message.text().includes('inference.deployment.thinkingModes.')) {
      warnings.push(message.text())
    }
  })
  return warnings
}

async function openSettings(page, canDiscover, language = 'en', platform = false, providerTemplate = template) {
  const calls = []
  const unexpected = []
  const deployments = []
  const profiles = []
  const context = platform ? { type: 'platform' } : { type: 'tenant', tenant_id: '3' }
  const providers = platform ? [] : [provider]
  const permissions = [
    'inference.provider.read', 'inference.deployment.read', 'inference.profile.read',
    'inference.deployment.create', 'inference.profile.create'
  ]
  if (platform) permissions.push('inference.provider.create', 'inference.provider_credential.update', 'inference.deployment.update')
  if (canDiscover) permissions.push('inference.deployment.execute')
  await page.addInitScript(lang => localStorage.setItem('addp-lang', lang), language)
  await page.route('**/api/v1/**', route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const method = request.method()
    const reply = json => route.fulfill({ json })
    if (path === '/api/v1/system/refresh' && method === 'POST') return reply({ access_token: 'isolated-inference-token', expires_in: 300 })
    if (path === '/api/v1/system/users/me' && method === 'GET') return reply({ id: '32', display_name: 'Fixture user' })
    if (path === '/api/v1/system/auth/context' && method === 'GET') {
      return reply({ context, authorization: { role_assignments: [{ scope: context, permissions }] } })
    }
    if (path === '/api/v1/inference/provider-templates' && method === 'GET') return reply([providerTemplate])
    if (path === '/api/v1/inference/provider-connections' && method === 'GET') return reply({ data: providers })
    if (path === '/api/v1/inference/model-deployments' && method === 'GET') return reply({ data: deployments })
    if (path === '/api/v1/inference/model-profiles' && method === 'GET') return reply({ data: profiles })
    if (method === 'POST' && path.startsWith('/api/v1/inference/')) {
      calls.push({ path, data: request.postDataJSON() })
      if (path === '/api/v1/inference/provider-connections/fixture-provider/discover-models' && canDiscover) {
        return reply({ models: [{ id: 'discovered-chat-model' }] })
      }
      if (platform && path === '/api/v1/inference/provider-connections') {
        const cpu = { ...request.postDataJSON(), id: 'fixture-cpu' }
        providers.push(cpu)
        return reply(cpu)
      }
      if (platform && path === '/api/v1/inference/model-deployments/fixture-deployment/probe') {
        if (deployments[0].operations[0] === 'oriented_detection') {
          const digest = deployments[0].upstream_model
          deployments[0].verified_cpu = { digest, oriented_detection: true }
          return reply({ reachable: true, detection: {
            revision: 'fixture-version', targets: ['small', 'large'], threshold: 0.25, step: 768,
            width: 1024, height: 1024, digest, reused: true
          } })
        }
        deployments[0].verified_cpu = { digest: deployments[0].upstream_model, instance_markers: false, building_foreground: true }
        return reply({ reachable: true, cpu: {
          revision: 'fixture-version', label: 'building', threshold: 0.5, step: 192,
          width: 256, height: 256, digest: deployments[0].upstream_model, reused: true
        } })
      }
      if (path === '/api/v1/inference/model-deployments') {
        const deployment = { ...request.postDataJSON(), id: 'fixture-deployment' }
        deployments.push(deployment)
        return reply(deployment)
      }
      if (path === '/api/v1/inference/model-profiles') {
        const profile = { ...request.postDataJSON(), id: 'fixture-profile' }
        profiles.push(profile)
        return reply(profile)
      }
    }
    unexpected.push({ method, path })
    return route.fulfill({ status: 403, json: { error: 'unexpected_request' } })
  })
  await page.goto('/module-ui/inference/settings/models')
  return { calls, unexpected, deployments, providers, profiles }
}

test('deployment thinking modes render without translation warnings on empty and populated tabs', async ({ page }) => {
  const warnings = collectThinkingModeWarnings(page)
  const { deployments, calls, unexpected } = await openSettings(page, false, 'zh-cn')
  await page.getByRole('tab', { name: '高级设置' }).click()
  await page.getByRole('tab', { name: 'Model Deployment' }).click()
  const table = page.getByRole('tabpanel', { name: 'Model Deployment' })
  await expect(table.getByRole('columnheader', { name: '对话思考控制' })).toBeVisible()
  await expect(table.getByRole('cell')).toHaveCount(0)

  for (const mode of ['upstream_default', 'disabled']) {
    deployments.push({ id: mode, name: mode, provider_connection_id: provider.id, chat_thinking_mode: mode, status: 'active' })
  }
  await page.getByRole('button', { name: '刷新' }).click()
  await page.getByRole('tab', { name: '模型服务' }).click()
  await page.getByRole('tab', { name: '高级设置' }).click()
  for (const [mode, label] of [['upstream_default', '使用上游默认'], ['disabled', '显式关闭思考']]) {
    const row = table.getByRole('row').filter({ has: page.getByRole('cell', { name: mode, exact: true }) })
    await expect(row.getByRole('cell', { name: label, exact: true })).toBeVisible()
  }
  expect(warnings).toEqual([])
  expect(calls).toEqual([])
  expect(unexpected).toEqual([])
})

test('a tenant model creator without execution permission manually creates a deployment and profile without discovery', async ({ page }) => {
  const warnings = collectThinkingModeWarnings(page)
  const { calls, unexpected } = await openSettings(page, false)
  await page.getByRole('button', { name: 'Add model', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('Select a suggested model or enter an upstream model identifier.')).toBeVisible()
  const upstream = dialog.getByRole('combobox').first()
  await upstream.fill(modelID)
  await page.getByRole('option', { name: modelID, exact: true }).click()
  await dialog.getByRole('textbox', { name: 'Model profile code' }).fill('manual-chat')
  await dialog.getByRole('button', { name: 'Add to enabled models' }).click()
  const selected = dialog.getByRole('row').filter({ hasText: 'manual-chat' })
  await expect(selected.getByRole('cell', { name: 'Use upstream default', exact: true })).toBeVisible()
  expect(warnings).toEqual([])
  await dialog.getByRole('button', { name: 'Create models and profiles' }).click()
  await expect(dialog.getByText('Model service connected', { exact: true })).toBeVisible()
  expect(calls).toEqual([
    { path: '/api/v1/inference/model-deployments', data: {
      provider_connection_id: provider.id, name: modelID, upstream_model: modelID, operations: ['chat'],
      modalities: ['text'], dimension: 0, chat_max_output_tokens_parameter: 'max_tokens',
      chat_temperature_mode: 'configurable', chat_thinking_mode: 'upstream_default', status: 'active'
    } },
    { path: '/api/v1/inference/model-profiles', data: {
      name: modelID + ' - Default chat', code: 'manual-chat', scope_type: 'tenant',
      model_deployment_id: 'fixture-deployment', status: 'active'
    } }
  ])
  expect(unexpected).toEqual([])
})

test('the same discoverable provider requests its model list with execution permission', async ({ page }) => {
  const { calls, unexpected } = await openSettings(page, true)
  await page.getByRole('button', { name: 'Add model', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('Connected and discovered 1 models', { exact: true })).toBeVisible()
  await dialog.getByRole('combobox').first().fill('discovered')
  await expect(page.getByRole('option', { name: 'discovered-chat-model', exact: true })).toBeVisible()
  expect(calls.map(call => call.path)).toEqual(['/api/v1/inference/provider-connections/fixture-provider/discover-models'])
  expect(unexpected).toEqual([])
})

for (const matches of [false, true]) {
  test(`Strata only preselects a model returned by discovery (match=${matches})`, async ({ page }) => {
    const id = matches ? 'discovered-chat-model' : 'qwen4-35b-a3b-balanced'
    const { calls, unexpected } = await openSettings(page, true, 'en', false, {
      ...template, code: 'strata', category: 'local', default_endpoint: provider.endpoint,
      suggested_models: [{ upstream_model: id, profile_code: 'local-chat', capability_preset: 'chat_default' }]
    })
    await page.getByRole('button', { name: 'Add model', exact: true }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByText('Connected and discovered 1 models', { exact: true })).toBeVisible()
    await expect(dialog.getByRole('row').filter({ hasText: 'local-chat' })).toHaveCount(matches ? 1 : 0)
    const submit = dialog.getByRole('button', { name: 'Create models and profiles' })
    if (matches) {
      await submit.click()
      await expect(dialog.getByText('Model service connected', { exact: true })).toBeVisible()
      expect(calls[1].data).toMatchObject({ upstream_model: id, operations: ['chat'], modalities: ['text'] })
      expect(calls[2].data).toMatchObject({ code: 'local-chat', model_deployment_id: 'fixture-deployment' })
    } else {
      await expect(submit).toBeDisabled()
      expect(calls).toHaveLength(1)
    }
    expect(unexpected).toEqual([])
  })
}

for (const operation of ['semantic_segment', 'oriented_detection']) {
  test(`platform CPU provider pins a ${operation} package without credentials or remote discovery`, async ({ page }) => {
    await checkCPU(page, operation)
  })
}

async function checkCPU(page, operation) {
  const detection = operation === 'oriented_detection'
  const { calls, deployments, unexpected } = await openSettings(page, true, 'en', true)
  await page.getByRole('tab', { name: 'Advanced settings' }).click()
  await page.getByRole('button', { name: 'New Provider' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('textbox', { name: 'Name' }).fill('Private CPU')
  await dialog.getByText('OpenAI Compatible', { exact: true }).click()
  await page.getByRole('option', { name: 'Local ONNX inference (CPU)' }).click()
  await expect(dialog.getByRole('switch')).not.toBeChecked()
  await expect(dialog.getByRole('textbox', { name: 'Endpoint' })).toHaveCount(0)
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toHaveCount(0)
  expect(calls[0].data).toMatchObject({ endpoint: 'local://cpu', adapter_type: 'local_onnx_cpu', allow_all_tenants: false })
  await page.getByRole('tab', { name: 'Model Services' }).click()
  await expect(page.getByRole('button', { name: 'Set credential' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Add model', exact: true }).click()
  await dialog.getByRole('textbox', { name: 'Name' }).fill('Roofs')
  const digest = dialog.getByRole('textbox', { name: 'Package SHA-256' })
  if (detection) await dialog.getByText('Oriented detection (AI Workflow)').click()
  await digest.fill('not-a-hash')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Enter a 64-character lowercase hexadecimal digest.')).toBeVisible()
  await digest.fill('a'.repeat(64))
  await dialog.getByRole('button', { name: 'Save' }).click()
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await expect(digest).toBeDisabled()
  await expect(dialog.getByRole('radio').first()).toBeDisabled()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  expect(deployments[0]).toMatchObject({ operations: [operation], modalities: ['image'], upstream_model: 'a'.repeat(64) })
  await page.getByRole('tab', { name: 'Model catalog' }).click()
  const catalog = page.getByRole('tabpanel', { name: 'Model catalog' })
  await expect(catalog.getByText(detection ? 'Oriented detection (AI Workflow)' : 'Batch segmentation (AI Workflow)')).toBeVisible()
  await expect(catalog.getByText('No visible profiles')).toBeVisible()
  await expect(catalog.getByText('Probe required')).toBeVisible()
  await page.getByRole('tab', { name: 'Advanced settings' }).click()
  await page.getByRole('button', { name: 'Probe' }).click()
  await expect(page.getByText(detection ? /Process reused.*small, large.*fixture-version/ : /Process reused.*building.*fixture-version/)).toBeVisible()
  await page.locator('.el-message-box__btns button').last().click()
  await page.getByRole('tab', { name: 'Model catalog' }).click()
  await expect(catalog.getByText(detection ? 'Oriented detection verified' : 'Semantic segmentation verified')).toBeVisible()
  await expect(catalog.getByText('Building candidate review')).toHaveCount(detection ? 0 : 1)
  await expect(catalog.getByText('Instance segmentation')).toHaveCount(0)
  expect(calls.map(call => call.path)).toEqual([
    '/api/v1/inference/provider-connections', '/api/v1/inference/model-deployments',
    '/api/v1/inference/model-deployments/fixture-deployment/probe'
  ])
  expect(unexpected).toEqual([])
}

test('catalog joins visible model profiles across pages and separates interactive from batch inference', async ({ page }) => {
  const { calls, unexpected, deployments, providers, profiles } = await openSettings(page, false, 'zh-cn')
  await page.getByRole('tab', { name: '模型目录' }).click()
  const catalog = page.getByRole('tabpanel', { name: '模型目录' })
  await expect(catalog.getByText('暂无可见的模型部署')).toBeVisible()
  providers[0] = { ...provider, name: '示例对话服务', status: 'disabled' }
  providers.push(
    { ...provider, id: 'sam', name: '本机 SAM 3', adapter_type: 'local_image_segmentation' },
    { ...provider, id: 'onnx', name: '离线推理 · CPU', adapter_type: 'local_onnx_cpu', scope_type: 'platform' }
  )
  deployments.push(
    { id: 'a', name: 'SAM 3 本机影像分割', provider_connection_id: 'sam', upstream_model: 'sam3', operations: ['segmentation'], status: 'active' },
    { id: 'b', name: '建筑物分割', provider_connection_id: 'onnx', upstream_model: '1'.repeat(64), verified_cpu: { digest: '1'.repeat(64), instance_markers: true, building_foreground: true }, operations: ['semantic_segment'], status: 'active' },
    { id: 'c', name: '建筑候选复核', provider_connection_id: 'onnx', upstream_model: '2'.repeat(64), verified_cpu: { digest: '1'.repeat(64), instance_markers: true, building_foreground: true }, operations: ['semantic_segment'], status: 'disabled' },
    { id: 'd', name: '对话模型', provider_connection_id: provider.id, upstream_model: 'chat-model', operations: ['chat'], status: 'active' }
  )
  profiles.push(
    { id: '1', name: '交互式圈选', model_deployment_id: 'a', code: 'select-roof', scope_type: 'tenant', version: 1, status: 'active' },
    { id: '2', name: '建筑提取', model_deployment_id: 'b', code: 'roofs', scope_type: 'platform', version: 3, status: 'active' }
  )
  const second = { id: '3', name: '历史方案', model_deployment_id: 'b', code: 'roof-old', scope_type: 'tenant', version: 2, status: 'disabled' }
  await page.route('**/api/v1/inference/model-profiles?*', route => {
    const number = new URL(route.request().url()).searchParams.get('page')
    return route.fulfill({ json: { data: number === '1' ? profiles : [second], total_pages: 2 } })
  })
  await page.getByRole('button', { name: '刷新' }).click()
  const batch = catalog.getByRole('row').filter({ hasText: '建筑物分割' })
  await expect(batch).toHaveCount(1)
  await expect(batch).toContainText('离线推理 · CPU')
  await expect(batch).toContainText('批量分割（AI Workflow）')
  await expect(batch).toContainText('实例分割')
  await expect(batch).toContainText('建筑候选复核')
  await expect(batch).toContainText('roofs · v3')
  await expect(batch).toContainText('历史方案 · 租户 · 禁用')
  await expect(catalog.getByRole('row').filter({ hasText: 'SAM 3 本机影像分割' })).toContainText('交互分割（Manager）')
  const pending = catalog.getByRole('row').filter({ hasText: '部署已禁用' })
  await expect(pending).toContainText('建筑候选复核')
  await expect(pending).toContainText('待探测')
  await expect(pending).not.toContainText('实例分割')
  await expect(catalog.getByRole('row').filter({ hasText: '对话模型' })).toContainText('服务已禁用')
  await expect(catalog.getByRole('button', { name: /探测|编辑|删除/ })).toHaveCount(0)
  await expect(catalog.getByText('SHA-256 · 111111111111…')).toBeVisible()
  await catalog.getByText('全部能力', { exact: true }).click()
  await page.getByRole('option', { name: '批量分割（AI Workflow）' }).click()
  await expect(catalog.getByText('SAM 3 本机影像分割')).toHaveCount(0)
  await catalog.getByRole('textbox').fill(' ROOF-OLD ')
  await expect(batch).toBeVisible()
  await expect(pending).toHaveCount(0)
  await expect(page.getByRole('option', { name: '批量分割（AI Workflow）' })).toBeHidden()
  await page.setViewportSize({ width: 690, height: 900 })
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await catalog.getByRole('textbox').fill('sam3')
  await expect(catalog.getByText('没有符合条件的模型')).toBeVisible()
  expect(calls).toEqual([])
  expect(unexpected).toEqual([])
})

test('a failed refresh hides the previous catalog instead of showing stale model status', async ({ page }) => {
  const { deployments, unexpected, calls } = await openSettings(page, false)
  await page.getByRole('tab', { name: 'Model catalog' }).click()
  const catalog = page.getByRole('tabpanel', { name: 'Model catalog' })
  await expect(catalog.getByText('No visible model deployments')).toBeVisible()
  deployments.push({ id: 'd', name: 'Old model', provider_connection_id: provider.id, operations: ['chat'], status: 'active' })
  await page.getByRole('button', { name: 'Refresh' }).click()
  await expect(catalog.getByText('Old model')).toBeVisible()
  await page.route('**/api/v1/inference/model-profiles?*', route => route.fulfill({ status: 403, json: { error: 'denied' } }))
  await page.getByRole('button', { name: 'Refresh' }).click()
  await expect(catalog.getByText('Could not load the model catalog. Refresh to try again.')).toBeVisible()
  await expect(catalog.getByText('Old model')).toHaveCount(0)
  expect(calls).toEqual([])
  expect(unexpected).toEqual([])
})

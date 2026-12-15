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

async function openSettings(page, canDiscover, language = 'en', platform = false) {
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
    if (path === '/api/v1/inference/provider-templates' && method === 'GET') return reply([template])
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
  return { calls, unexpected, deployments }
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

test('platform CPU provider pins a package without credentials or remote discovery', async ({ page }) => {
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
  await digest.fill('not-a-hash')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Enter a 64-character lowercase hexadecimal digest.')).toBeVisible()
  await digest.fill('a'.repeat(64))
  await dialog.getByRole('button', { name: 'Save' }).click()
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await expect(digest).toBeDisabled()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  expect(deployments[0]).toMatchObject({ operations: ['semantic_segment'], modalities: ['image'], upstream_model: 'a'.repeat(64) })
  await page.getByRole('button', { name: 'Probe' }).click()
  await expect(page.getByText(/Process reused.*building.*fixture-version/)).toBeVisible()
  expect(calls.map(call => call.path)).toEqual([
    '/api/v1/inference/provider-connections', '/api/v1/inference/model-deployments',
    '/api/v1/inference/model-deployments/fixture-deployment/probe'
  ])
  expect(unexpected).toEqual([])
})

import { expect, test } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { browserTestOrigin } from '../../../common-frontend/basic/src/utils/browserTestIsolation.mjs'
import { monitorManagerGLBSmoke } from './fixtures/monitor-manager-glb-smoke.js'

const { executionID, taskName, itemID, engineID, outputPath, outputName, outputLocator, resolvedLocator } = monitorManagerGLBSmoke
const glbBytes = readFileSync(new URL('../../../business/fixtures/manager/addp_online_model_fixture.glb', import.meta.url))

const authContext = {
  context: { type: 'tenant', tenant_id: '1' },
  authorization: {
    role_assignments: [{
      scope: { type: 'tenant', tenant_id: '1' },
      permissions: [
        'monitor.execution.read',
        'manager.data_item.read',
        'manager.content.read',
        'meta.catalog.read'
      ]
    }]
  }
}

const outputNode = {
  id: resolvedLocator,
  locator: resolvedLocator,
  label: outputName,
  type: 'file',
  children: [],
  metadata: { item_id: itemID, data_type: 'model_3d', format: 'glb', layout: 'single' }
}
const exportsNode = {
  id: 'addp://engine/14/path/exports?type=directory&node_id=1402',
  locator: 'addp://engine/14/path/exports?type=directory&node_id=1402',
  label: 'exports', type: 'directory', children: []
}
const dateNode = {
  id: 'addp://engine/14/path/exports/kowloon-20261217?type=directory&node_id=1403',
  locator: 'addp://engine/14/path/exports/kowloon-20261217?type=directory&node_id=1403',
  label: 'kowloon-20261217', type: 'directory', children: [outputNode]
}
const nfsTree = {
  id: 'addp://engine/14/path/?type=root&node_id=1401',
  locator: 'addp://engine/14/path/?type=root&node_id=1401',
  label: 'Business NFS', type: 'root', children: [exportsNode]
}
const execution = {
  id: 1,
  execution_id: executionID,
  module: 'develop',
  task_type: 'workflow',
  source: 'orchestrator',
  source_task_id: '52',
  source_task_name: taskName,
  status: 'success',
  progress: 100,
  current_step: 'completed',
  created_at: '2026-12-29T11:24:17Z',
  started_at: '2026-12-29T11:24:17Z',
  completed_at: '2026-12-29T11:24:19Z',
  metadata: {
    lineage_facts: {
      schema_version: 'addp.lineage-facts/v1',
      inputs: [],
      outputs: [{ locator: outputLocator, port: 'output.model', write_mode: 'create' }],
      operations: []
    }
  },
  steps: []
}

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
}

async function installBackend(page) {
  const calls = []
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/plugins/manifest.json', route => json(route, { scripts: ['/plugins/model-3d-preview.js'] }))
  await page.route('**/api/v1/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    calls.push({ path, method: request.method(), query: Object.fromEntries(url.searchParams) })

    if (path === '/api/v1/system/refresh') return json(route, { access_token: 'monitor-manager-glb-e2e', expires_in: 3600 })
    if (path === '/api/v1/system/users/me') return json(route, { id: 1, username: 'monitor-manager-glb-e2e' })
    if (path === '/api/v1/system/auth/context') return json(route, authContext)

    if (path === '/api/v1/monitor/task-providers') return json(route, [])
    if (path === '/api/v1/monitor/executions') return json(route, { executions: [execution], total: 1, page: 1, page_size: 20 })
    if (path === `/api/v1/monitor/executions/by-execution-id/${executionID}/tree`) {
      return json(route, { execution, children: [], truncated: false })
    }
    if (path === `/api/v1/monitor/executions/by-execution-id/${executionID}/events`) {
      return json(route, { items: [], next_cursor: 0, has_more: false, retained_after: '2026-11-29T15:12:00Z' })
    }

    if (path === '/api/v1/manager/engines') {
      return json(route, { data: [{ id: 14, name: 'Business NFS', engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online' }] })
    }
    if (path === '/api/v1/meta/engines') {
      return json(route, [{ id: 14, name: 'Business NFS', engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online' }])
    }
    if (path === '/api/v1/meta/items/by-catalog-path') {
      expect(url.searchParams.get('engine_id')).toBe(String(engineID))
      expect(url.searchParams.get('catalog_path')).toBe(outputPath)
      return json(route, { id: itemID, engine_id: engineID, item_type: 'file', full_name: outputPath })
    }
    if (path === '/api/v1/meta/resource-tree/14') return json(route, nfsTree)
    if (path === '/api/v1/meta/resource-tree/14/ancestors') {
      expect(url.searchParams.get('locator')).toBe(resolvedLocator)
      return json(route, { target_locator: resolvedLocator, ancestors: [
        { ...nfsTree, children: [{ ...exportsNode, children: [{ ...dateNode, children: [outputNode] }] }] },
        { ...exportsNode, children: [{ ...dateNode, children: [outputNode] }] },
        { ...dateNode, children: [outputNode] },
        outputNode
      ] })
    }
    if (path === '/api/v1/meta/resource-tree/14/node') return json(route, { children: [] })

    if (path === '/api/v1/manager/resource-actions') return json(route, { actions: {} })
    if (path === '/api/v1/manager/preview') {
      expect(url.searchParams.get('locator')).toBe(resolvedLocator)
      return json(route, {
        preview_type: 'object',
        data: {
          mode: 'object',
          object: {
            name: outputName,
            path: outputPath,
            extension: 'glb',
            attributes: { item: { data_type: 'model_3d', format: 'glb', layout: 'single' } },
            content: {
              kind: 'model_3d',
              frontend_renderer: 'model_3d',
              preview_material: 'url',
              url: '/api/v1/manager/storage-stream?' + new URLSearchParams({ locator: resolvedLocator, storage_ref: outputPath }),
              metadata: {
                format: 'glb',
                model_3d: {
                  model_kind: 'mesh_scene',
                  vertex_count: 2426,
                  triangle_count: 398
                }
              }
            }
          },
          item_meta: { id: itemID, full_name: outputPath }
        }
      })
    }
    if (path === '/api/v1/manager/storage-stream') {
      expect(url.searchParams.get('locator')).toBe(resolvedLocator)
      return route.fulfill({ status: 200, contentType: 'model/gltf-binary', body: glbBytes })
    }

    // Keep unrelated module initialization harmless while making the tested
    // requests above strict and observable.
    return json(route, {})
  })
  return { calls }
}

test('Monitor output opens the path locator, resolves Meta item_id, and renders the GLB in Manager', async ({ page }) => {
  const backend = await installBackend(page)
  const monitorOrigin = browserTestOrigin('monitor')
  await page.goto(`${monitorOrigin}/executions?execution_id=${executionID}`)

  const executionRows = page.locator('.execution-list .el-table__body-wrapper tbody tr')
  await expect(executionRows).toHaveCount(1)
  await expect(executionRows.first()).toContainText(taskName)
  await expect(executionRows.first()).toContainText('develop')
  await expect(executionRows.first()).toContainText('成功')
  const listCall = backend.calls.find(call => call.path === '/api/v1/monitor/executions')
  expect(listCall?.query.execution_id).toBe(executionID)

  const outputCard = page.locator('article.execution-lineage__card[data-lineage-direction="output"]')
    .filter({ hasText: outputName })
  await expect(outputCard).toHaveCount(1)
  await expect(outputCard).toHaveAttribute('data-resource-locator', outputLocator)
  await expect(page.locator('.execution-detail-identity code')).toHaveText(executionID)
  const outputButton = outputCard.getByRole('button', { name: '在数据探查中查看', exact: true })
  await expect(outputButton).toHaveCount(1)
  await outputButton.click()

  await expect.poll(() => new URL(page.url()).pathname).toBe('/manager/data-explorer')
  expect(new URL(page.url()).searchParams.get('locator')).toBe(outputLocator)
  const managerFrame = page.frameLocator('iframe.module-iframe')
  await expect(page.locator('iframe.module-iframe')).toHaveAttribute('src', new RegExp('/module-ui/manager/data-explorer\\?locator='))
  await expect(managerFrame.locator('.model-preview canvas')).toBeVisible()
  await expect(managerFrame.locator('.model-preview .three-status')).toHaveCount(0)
  await expect(managerFrame.locator('.model-preview .three-summary')).toContainText('Kind: mesh_scene')
  await expect(managerFrame.locator('.model-preview .three-summary')).toContainText('Vertices: 2,426')
  await expect(managerFrame.locator('.model-preview .three-summary')).toContainText('Triangles: 398')
  await expect(managerFrame.locator('.explorer-node-label__text').filter({ hasText: outputName })).toBeVisible()

  const managerFrameURL = new URL(page.frames().find(frame => frame.url().includes('/module-ui/manager/'))?.url() || '')
  expect(managerFrameURL.searchParams.get('locator')).toBe(resolvedLocator)
  const metaLookup = backend.calls.find(call => call.path === '/api/v1/meta/items/by-catalog-path')
  expect(metaLookup?.query).toMatchObject({
    engine_id: String(engineID),
    catalog_path: outputPath
  })
  const previewCall = backend.calls.find(call => call.path === '/api/v1/manager/preview')
  expect(previewCall?.query.locator).toBe(resolvedLocator)
  const storageCall = backend.calls.find(call => call.path === '/api/v1/manager/storage-stream')
  expect(storageCall?.query.locator).toBe(resolvedLocator)
})

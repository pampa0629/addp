import { expect, test } from '@playwright/test'
import { managerAuthContext } from './managerAuthContext.js'

const ENGINE = {
  id: 12,
  name: 'Business MinIO',
  engine_type: 'minio',
  lifecycle_state: 'active',
  connection_status: 'online'
}

const ROOT_LOCATOR = 'addp://engine/12/path/?type=root&node_id=200'
const DOC_LOCATOR = 'addp://engine/12/path/addp/doc?type=prefix&node_id=290'
const FILE_NAME = 'er-diagram-outdoor.md'
const FILE_LOCATOR = `addp://engine/12/path/addp/doc/${FILE_NAME}?type=object&item_id=52977`
const MARKDOWN = `# ADDP Entity Relationship Diagram

普通 **Markdown** 正文。

\`\`\`sql
SELECT '<tag>';
\`\`\`

<img src="data:," onerror="window.markdownUnsafe = true">

\`\`\`mermaid
erDiagram
  %% addp:document {"format":"addp.model.er/v2","scope":"domain","domain_code":"outdoor"}
  outdoor {
    string activity_id PK
  }
  member {
    string id PK
  }
  outdoor ||--o{ member : contains
\`\`\`
`

test('renders Mermaid blocks in Manager Markdown preview and keeps raw source opt-in', async ({ page }) => {
  await installMockBackend(page)
  await page.goto(`/data-explorer?locator=${encodeURIComponent(FILE_LOCATOR)}`)

  await expect(page.getByRole('heading', { name: 'ADDP Entity Relationship Diagram', exact: true })).toBeVisible()
  await expect(page.locator('.markdown-body strong')).toHaveText('Markdown')
  await expect(page.locator('.markdown-body code.language-sql')).toContainText("SELECT '<tag>';")
  await expect(page.locator('.markdown-body img')).not.toHaveAttribute('onerror')
  await expect(page.locator('.markdown-body .mermaid-diagram svg')).toBeVisible()
  await expect(page.locator('.markdown-body .mermaid-error')).toHaveCount(0)
  await expect(page.locator('.markdown-body')).not.toContainText('```mermaid')
  await expect(page.locator('.markdown-body')).not.toContainText('%% addp:document')

  await page.getByRole('button', { name: '原始文本', exact: true }).click()
  await expect(page.locator('.markdown-raw')).toContainText('```mermaid')
  await expect(page.locator('.markdown-raw')).toContainText('%% addp:document')
  await expect(page.getByRole('button', { name: 'MD 渲染', exact: true })).toBeVisible()
})

test('Markdown images use their own visible item and reload after raw mode', async ({ page }) => {
  const text = '![Allowed](./doc/ok.png)\n![Duplicate](./doc/ok.png)\n![Hidden](./doc/hidden.png)\n![Denied](./doc/denied.png)'
  const segments = [
    { term: 'service', kind: 'service', name: '' },
    { term: 'namespace', kind: 'namespace', name: 'team' },
    { term: 'repository', kind: 'repository', name: 'repo' },
    { term: 'ref', kind: 'branch', name: 'main' },
    { term: 'file', kind: 'file', name: 'README.md' }
  ]
  const catalog = { version: 'catalog.path/v1', engine_id: ENGINE.id, segments }
  const locator = 'addp://engine/12/path/team/repo/main/README.md?type=file&item_id=52977&catalog_path=' +
    Buffer.from(JSON.stringify(catalog)).toString('base64url')
  await installMockBackend(page, { locator, text, engineType: 'git' })
  const reads = []
  await page.route('**/api/v1/meta/items/by-catalog-path?*', route => {
    const full_name = new URL(route.request().url()).searchParams.get('catalog_path')
    if (!['team/repo/branch:main/doc/ok.png', 'team/repo/branch:main/doc/denied.png'].includes(full_name)) return fulfillJSON(route, {}, 404)
    const id = full_name === 'team/repo/branch:main/doc/ok.png' ? 81 : 82
    return fulfillJSON(route, { id, full_name, engine_id: ENGINE.id, item_type: 'file' })
  })
  await page.route('**/api/v1/manager/storage-**', route => {
    const url = new URL(route.request().url())
    const path = url.searchParams.get('storage_ref')
    reads.push(url)
    if (path !== 'team/repo/main/doc/ok.png') return fulfillJSON(route, {}, 403)
    return route.fulfill({
      contentType: 'image/png',
      body: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=', 'base64')
    })
  })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const image = alt => page.locator(`.markdown-body img[alt="${alt}"]`)
  for (let pass = 1; pass <= 2; pass++) {
    await expect(image('Allowed')).toHaveJSProperty('naturalWidth', 1)
    await expect(image('Duplicate')).toHaveJSProperty('naturalWidth', 1)
    await expect(image('Hidden')).toHaveAttribute('data-markdown-error', 'true')
    await expect(image('Denied')).toHaveAttribute('data-markdown-error', 'true')
    await expect(image('Denied')).not.toHaveAttribute('src')
    await expect(image('Hidden')).not.toHaveAttribute('src')
    await expect.poll(() => reads.length).toBe(pass * 2)
    if (pass === 1) {
      await page.getByRole('button', { name: '原始文本', exact: true }).click()
      await expect(page.locator('.markdown-raw')).toContainText('![Allowed]')
      await page.getByRole('button', { name: 'MD 渲染', exact: true }).click()
    }
  }
  for (const url of reads) {
    expect(url.pathname).toBe('/api/v1/manager/storage-stream')
    const target = new URL(url.searchParams.get('locator'))
    const name = url.searchParams.get('storage_ref').split('/').at(-1)
    expect(target.searchParams.get('item_id')).toBe({ 'ok.png': '81', 'denied.png': '82' }[name])
    expect(url.searchParams.get('storage_ref')).toBe(`team/repo/main/doc/${name}`)
    expect(JSON.parse(Buffer.from(target.searchParams.get('catalog_path'), 'base64url'))).toEqual({
      ...catalog, segments: [...segments.slice(0, -1), { term: 'directory', kind: 'directory', name: 'doc' }, { term: 'file', kind: 'file', name }]
    })
  }
})

async function installMockBackend(page, { locator = FILE_LOCATOR, text = MARKDOWN, engineType = ENGINE.engine_type } = {}) {
  const fileNode = {
    id: locator,
    locator,
    engineType,
    label: FILE_NAME,
    type: 'file',
    path: `addp/doc/${FILE_NAME}`,
    children: [],
    metadata: {
      item_id: 52977,
      data_type: 'document',
      format: 'markdown'
    }
  }
  const docNode = {
    id: DOC_LOCATOR,
    locator: DOC_LOCATOR,
    label: 'doc',
    type: 'prefix',
    path: 'addp/doc',
    hasChildren: true,
    loaded: true,
    children: [fileNode]
  }
  const rootNode = {
    id: ROOT_LOCATOR,
    locator: ROOT_LOCATOR,
    label: ENGINE.name,
    type: 'root',
    hasChildren: true,
    loaded: true,
    children: [docNode]
  }

  await page.addInitScript(() => {
    localStorage.setItem('addp-lang', 'zh-cn')
    localStorage.setItem('theme-mode', 'light')
  })

  await page.route('**/plugins/manifest.json', route => fulfillJSON(route, {
    scripts: ['/plugins/markdown-preview.js']
  }))
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname

    if (path === '/api/v1/system/refresh') {
      return fulfillJSON(route, { access_token: 'manager-e2e-token', expires_in: 3600 })
    }
    if (path === '/api/v1/system/users/me') {
      return fulfillJSON(route, { id: '1', display_name: 'manager-e2e', local_account: { username: 'manager-e2e' } })
    }
    if (path === '/api/v1/system/auth/context') {
      return fulfillJSON(route, managerAuthContext)
    }
    if (path === '/api/v1/manager/engines') {
      return fulfillJSON(route, { data: [{ ...ENGINE, engine_type: engineType }] })
    }
    if (path === `/api/v1/meta/resource-tree/${ENGINE.id}`) {
      return fulfillJSON(route, rootNode)
    }
    if (path === `/api/v1/meta/resource-tree/${ENGINE.id}/ancestors`) {
      return fulfillJSON(route, {
        target_locator: locator,
        ancestors: [rootNode, docNode, fileNode]
      })
    }
    if (path === `/api/v1/meta/resource-tree/${ENGINE.id}/node`) {
      return fulfillJSON(route, {
        parent_locator: DOC_LOCATOR,
        children: [fileNode]
      })
    }
    if (path === '/api/v1/manager/preview') {
      return fulfillJSON(route, {
        preview_type: 'object',
        data: {
          mode: 'object',
          object: {
            name: FILE_NAME,
            path: `addp/doc/${FILE_NAME}`,
            extension: 'md',
            size_bytes: Buffer.byteLength(text),
            content: {
              kind: 'markdown',
              frontend_renderer: 'markdown',
              preview_material: 'markdown',
              text,
              metadata: { format: 'markdown' }
            }
          }
        }
      })
    }

    return fulfillJSON(route, {})
  })
}

async function fulfillJSON(route, body, status = 200) {
  await route.fulfill({
    status,
    contentType: 'application/json',
    body: JSON.stringify(body)
  })
}

test('Git history uses the selected commit for Markdown and images and clears revoked content', async ({ page }) => {
  const segments = [
    { term: 'service', kind: 'service', name: '' },
    { term: 'namespace', kind: 'namespace', name: 'team' },
    { term: 'repository', kind: 'repository', name: 'repo' },
    { term: 'ref', kind: 'branch', name: 'main' },
    { term: 'file', kind: 'file', name: 'README.md' }
  ]
  const catalog = { version: 'catalog.path/v1', engine_id: ENGINE.id, segments }
  const locator = 'addp://engine/12/path/team/repo/main/README.md?type=file&item_id=52977&catalog_path=' +
    Buffer.from(JSON.stringify(catalog)).toString('base64url')
  await installMockBackend(page, { locator, text: '# Current', engineType: 'git' })
  const requests = []
  const directImages = []
  await page.route('**/unversioned.png', route => {
    directImages.push(route.request().url())
    return route.abort()
  })
  let revoked = false
  await page.route('**/api/v1/meta/items/by-catalog-path?*', route => fulfillJSON(route, {
    id: 81, full_name: 'team/repo/branch:main/doc/ok.png', engine_id: ENGINE.id, item_type: 'file'
  }))
  await page.route('**/api/v1/manager/git-history**', route => {
    const url = new URL(route.request().url())
    const params = url.searchParams
    const number = Number(params.get('page'))
    const sha = String(number).repeat(40)
    requests.push(url)
    if (revoked) return fulfillJSON(route, {}, 403)
    if (url.pathname.endsWith('/git-history')) return fulfillJSON(route, {
      items: [{ sha, message: 'Revision ' + number, author: 'Jane', committed_at: '2026-12-01T12:00:00Z' }], has_more: number === 1
    })
    if (params.get('revision') !== sha || params.get('locator') !== locator) return fulfillJSON(route, {}, 403)
    if (params.has('image_locator')) {
      if (!params.get('image_locator').includes('item_id=81')) return fulfillJSON(route, {}, 403)
      return route.fulfill({ contentType: 'image/png', body: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=', 'base64') })
    }
    return route.fulfill({ contentType: 'text/plain', body: '# Past ' + number + '\n![Snapshot](doc/ok.png)\n![Unpinned](/unversioned.png)\n<img alt="Unpinned HTML" src="/unversioned.png">' })
  })
  await page.goto('/data-explorer?locator=' + encodeURIComponent(locator))
  await expect(page.getByRole('heading', { name: 'Current' })).toBeVisible()
  expect(requests).toHaveLength(0)
  await page.getByRole('tab', { name: '历史版本' }).click()
  for (const i of [1, 2]) {
    await page.getByRole('button', { name: 'Revision ' + i }).click()
    await expect(page.getByRole('heading', { name: 'Past ' + i })).toBeVisible()
    await expect(page.getByAltText('Snapshot')).toHaveJSProperty('naturalWidth', 1)
    if (i === 1) await page.getByRole('button', { name: '下一页' }).click()
  }
  expect(directImages).toEqual([])
  expect(requests.filter(url => url.searchParams.has('image_locator'))).toHaveLength(2)
  revoked = true
  await page.getByRole('button', { name: 'Revision 2' }).click()
  await expect(page.getByText('未获得历史读取授权，或授权已失效。')).toBeVisible()
  await expect(page.getByAltText('Snapshot')).toHaveCount(0)
  await expect(page.getByText('Past 2')).toHaveCount(0)
})

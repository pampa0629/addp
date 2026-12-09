import { expect, test } from '@playwright/test'
import { managerAuthContext } from './managerAuthContext.js'

test('switches workbook schemas and refreshes the container while preserving the selected sheet and page', async ({ page }) => {
  const locator = 'addp://engine/2/path/doc/sheets.xlsx?type=file&item_id=8'
  const rootLocator = 'addp://engine/2/path/?type=server&node_id=1'
  const item = { id: locator, locator, label: 'sheets.xlsx', type: 'file', hasChildren: false }
  const root = { id: rootLocator, locator: rootLocator, label: 'Workbook test engine', type: 'server', hasChildren: true, children: [item] }
  const requests = []
  let refreshCount = 0
  const browserErrors = []
  page.on('pageerror', error => browserErrors.push(error.message))
  page.on('console', message => {
    if (message.type() === 'error') browserErrors.push(message.text())
  })
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/plugins/manifest.json', route => json(route, { scripts: ['/plugins/container-preview.js', '/plugins/table-preview.js'] }))
  await page.route('**/api/v1/**', route => {
    const url = new URL(route.request().url())
    const path = url.pathname
    if (path.endsWith('/system/refresh')) return json(route, { access_token: 'sheet-e2e-token', expires_in: 3600 })
    if (path.endsWith('/system/users/me')) return json(route, { id: '1', display_name: 'sheet-e2e', local_account: { username: 'sheet-e2e' } })
    if (path.endsWith('/system/auth/context')) return json(route, managerAuthContext)
    if (path.endsWith('/manager/engines')) return json(route, { data: [{ id: 2, name: root.label, engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online' }] })
    if (path.endsWith('/ancestors')) return json(route, { target_locator: locator, ancestors: [{ ...root, children: [] }, item] })
    if (path.endsWith('/meta/resource-tree/2') || path.endsWith('/meta/resource-tree/2/node')) return json(route, root)
    if (path.endsWith('/manager/engines/2/items/refresh')) {
      refreshCount += 1
      return json(route, { status: 'completed' })
    }
    if (path.endsWith('/manager/preview')) {
      const child = url.searchParams.get('child_name') || ''
      const currentPage = Number(url.searchParams.get('page') || 1)
      const pageSize = Number(url.searchParams.get('page_size') || 20)
      requests.push({ child, page: currentPage })
      if (!child) return json(route, { preview_type: 'object', data: { object: { content: { kind: 'container', json: {
        format: 'excel', default_child: 'Cities', active_child: 'Cities',
        children: ['Cities', 'Readings', 'Empty'].map(name => ({ name, key: name, child_kind: 'sheet', data_type: 'table', column_count: name === 'Empty' ? (refreshCount >= 2 ? 0 : 1) : 2 })),
        summary: { child_count: 3, sampled_children: 3 }
      } } } } })
      const data = child === 'Cities'
        ? { columns: ['city_id', 'city_name'], total: null, has_more: currentPage * pageSize < 25, rows: Array.from({ length: Math.min(pageSize, 25 - (currentPage - 1) * pageSize) }, (_, i) => ({ city_id: (currentPage - 1) * pageSize + i + 1, city_name: `City-${(currentPage - 1) * pageSize + i + 1}` })) }
        : child === 'Readings'
          ? { columns: ['sensor', 'temperature'], total: 1, rows: [{ sensor: 'Sensor-A', temperature: 18.5 }] }
          : { columns: [], total: 0, rows: [] }
      return json(route, { preview_type: 'table', data: { mode: 'table', page: currentPage, page_size: pageSize, ...data } })
    }
    return json(route, {})
  })

  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const container = page.locator('.container-preview')
  await expect(container.getByRole('cell', { name: 'City-1', exact: true })).toBeVisible()
  await expect(container.locator('.el-pagination__total')).toHaveCount(0)
  await expect(container.locator('.el-pager')).toHaveCount(0)
  await container.getByRole('button', { name: '下一页', exact: true }).click()
  await expect(container.getByRole('cell', { name: 'City-21', exact: true })).toBeVisible()
  await expect(container.getByRole('cell', { name: 'City-25', exact: true })).toBeVisible()
  await expect(container.getByRole('button', { name: '下一页', exact: true })).toBeDisabled()
  await page.getByRole('treeitem', { name: 'sheets.xlsx', exact: true }).locator('[title="深度刷新：重建当前数据项的完整元数据"]').click()
  await expect.poll(() => requests.slice(-2)).toEqual([{ child: '', page: 2 }, { child: 'Cities', page: 2 }])
  await expect(container.getByRole('cell', { name: 'City-21', exact: true })).toBeVisible()
  await container.getByRole('button', { name: '上一页', exact: true }).click()
  await expect(container.getByRole('cell', { name: 'City-1', exact: true })).toBeVisible()

  await container.locator('.child-select').click()
  await page.getByRole('option', { name: 'Readings', exact: true }).click()
  await expect(container.getByRole('cell', { name: 'Sensor-A', exact: true })).toBeVisible()
  await expect(container.getByRole('columnheader', { name: 'temperature', exact: true })).toBeVisible()
  await expect(container.getByRole('columnheader', { name: 'city_name', exact: true })).toHaveCount(0)
  expect(requests.at(-1)).toEqual({ child: 'Readings', page: 1 })

  await container.locator('.child-select').click()
  await page.getByRole('option', { name: 'Empty', exact: true }).click()
  await expect(container.locator('.el-table__empty-block')).toBeVisible()
  await expect(container.getByRole('cell', { name: 'Sensor-A', exact: true })).toHaveCount(0)
  await expect(container.getByRole('columnheader', { name: 'temperature', exact: true })).toHaveCount(0)
  await expect(container.getByRole('button', { name: '下一页', exact: true })).toHaveCount(0)
  expect(requests.at(-1)).toEqual({ child: 'Empty', page: 1 })
  const emptyColumnCount = container.locator('.child-meta').getByRole('cell', { name: '列数', exact: true }).locator('+ td')
  await expect(emptyColumnCount).toHaveText('1')
  await page.getByRole('treeitem', { name: 'sheets.xlsx', exact: true }).locator('[title="深度刷新：重建当前数据项的完整元数据"]').click()
  await expect.poll(() => requests.slice(-2)).toEqual([{ child: '', page: 1 }, { child: 'Empty', page: 1 }])
  await expect(container.locator('.child-select')).toContainText('Empty')
  await expect(emptyColumnCount).toHaveText('0')

  await container.locator('.child-select').click()
  await page.getByRole('option', { name: /^Cities/ }).click()
  await expect(container.getByRole('cell', { name: 'City-1', exact: true })).toBeVisible()
  expect(requests.at(-1)).toEqual({ child: 'Cities', page: 1 })
  expect(browserErrors).toEqual([])
})

function json(route, body) {
  return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) })
}

test('basic FileGDB index is unknown rather than empty and does not request a child read', async ({ page }) => {
  const locator = 'addp://engine/14/path/exports/public_test.gdb?type=file&item_id=44740'
  const rootLocator = 'addp://engine/14/path/?type=server&node_id=1'
  const item = { id: locator, locator, label: 'public_test.gdb', type: 'file', hasChildren: false }
  const root = { id: rootLocator, locator: rootLocator, label: 'FileGDB test engine', type: 'server', hasChildren: true, children: [item] }
  const reads = [], writes = []
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/plugins/manifest.json', route => json(route, { scripts: ['/plugins/container-preview.js'] }))
  await page.route('**/api/v1/**', route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname
    if (req.method() !== 'GET') writes.push(path)
    if (path.endsWith('/system/refresh')) return json(route, {access_token:'filegdb-fixture',expires_in:3600})
    if (path.endsWith('/system/users/me')) return json(route, {id:'1',display_name:'FileGDB fixture'})
    if (path.endsWith('/system/auth/context')) return json(route,managerAuthContext)
    if (path.endsWith('/manager/engines')) return json(route,{data:[{id:14,name:root.label,engine_type:'nfs',lifecycle_state:'active',connection_status:'online'}]})
    if (path.endsWith('/ancestors')) return json(route,{target_locator:locator,ancestors:[{...root,children:[]},item]})
    if (path.endsWith('/meta/resource-tree/14') || path.endsWith('/meta/resource-tree/14/node')) return json(route,root)
    if (path.endsWith('/manager/preview')) {
      reads.push(url.searchParams.get('child_name') || '')
      return json(route,{preview_type:'object',data:{object:{path:'exports/public_test.gdb',content:{kind:'container',json:{format:'filegdb',children:[],summary:{index_available:false,size_bytes:24909470}}}}}})
    }
    return json(route,{})
  })
  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  const container = page.locator('.container-preview')
  await expect(container).toContainText('尚未采集内部子项索引')
  await expect(container).toContainText('--')
  await expect(container.locator('.child-select')).toHaveCount(0)
  expect(reads).toEqual([''])
  expect(writes.filter(path => !path.endsWith('/system/refresh'))).toEqual([])
})

test('FileGDB child rows render after the independent child response arrives', async ({ page }) => {
  const locator = 'addp://engine/14/path/exports/public_test.gdb?type=file&item_id=44740'
  const rootLocator = 'addp://engine/14/path/?type=server&node_id=1'
  const item = { id: locator, locator, label: 'public_test.gdb', type: 'file', hasChildren: false }
  const root = { id: rootLocator, locator: rootLocator, label: 'FileGDB test engine', type: 'server', hasChildren: true, children: [item] }
  const reads = [], pageReads = [], errors = []
  let releaseChild
  const childResponse = new Promise(resolve => { releaseChild = resolve })
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/plugins/manifest.json', route => json(route, { scripts: ['/plugins/container-preview.js', '/plugins/table-preview.js'] }))
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url()), path = url.pathname
    if (path.endsWith('/system/refresh')) return json(route, { access_token: 'filegdb-fixture', expires_in: 3600 })
    if (path.endsWith('/system/users/me')) return json(route, { id: '1', display_name: 'FileGDB fixture' })
    if (path.endsWith('/system/auth/context')) return json(route, managerAuthContext)
    if (path.endsWith('/manager/engines')) return json(route, { data: [{ id: 14, name: root.label, engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online' }] })
    if (path.endsWith('/ancestors')) return json(route, { target_locator: locator, ancestors: [{ ...root, children: [] }, item] })
    if (path.endsWith('/meta/resource-tree/14') || path.endsWith('/meta/resource-tree/14/node')) return json(route, root)
    if (path.endsWith('/manager/preview')) {
      const child = url.searchParams.get('child_name') || ''
      reads.push(child)
      if (!child) return json(route, { preview_type: 'object', data: { mode: 'object', object: { content: { kind: 'container', json: {
        format: 'filegdb', default_child: 'initial_points', children: [
          { name: 'initial_points', key: 'initial_points', data_type: 'table', row_count: 2, column_count: 2 },
          { name: 'added_points', key: 'added_points', data_type: 'table', row_count: 1, column_count: 2 },
          { name: 'paging_points', key: 'paging_points', data_type: 'table', row_count: 23, column_count: 2 }
        ], summary: { child_count: 3, sampled_children: 3 }
      } } } } })
      await childResponse
      const pageNumber = Number(url.searchParams.get('page')), pageSize = Number(url.searchParams.get('page_size'))
      pageReads.push({ child, page: pageNumber, page_size: pageSize })
      const allRows = child === 'initial_points'
        ? [{ label: 'initial_points_0', value: 1 }, { label: 'initial_points_1', value: 2 }]
        : child === 'paging_points' ? Array.from({ length: 23 }, (_, i) => ({ label: `paging_points_${i}`, value: i + 1 }))
        : [{ label: 'added_points_0', value: 1 }]
      const rows = allRows.slice((pageNumber - 1) * pageSize, pageNumber * pageSize)
      return json(route, { preview_type: 'table', data: { mode: 'table', columns: ['label', 'value'], rows, total: allRows.length, page: pageNumber, page_size: pageSize } })
    }
    return json(route, {})
  })
  try {
    await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
    const container = page.locator('.container-preview')
    const count = label => container.locator('.child-meta').getByRole('cell', { name: label, exact: true }).locator('+ td')
    await expect.poll(() => reads).toEqual(['', 'initial_points'])
    await expect(count('总行数')).toHaveText('2')
    await expect(count('当前页行数')).toHaveText('0')
    releaseChild()
    await expect(container.getByRole('cell', { name: 'initial_points_0', exact: true })).toBeVisible()
    await expect(container.getByRole('cell', { name: 'initial_points_1', exact: true })).toBeVisible()
    await expect(count('当前页行数')).toHaveText('2')
    await container.locator('.child-select').click()
    await page.getByRole('option', { name: /^added_points/ }).click()
    await expect(container.getByRole('cell', { name: 'added_points_0', exact: true })).toBeVisible()
    await expect(count('当前页行数')).toHaveText('1')
    await expect(container.getByRole('cell', { name: 'initial_points_0', exact: true })).toHaveCount(0)
    expect(reads).toEqual(['', 'initial_points', 'added_points'])
    const select = async child => {
      await container.locator('.child-select').click()
      await page.getByRole('option', { name: new RegExp('^' + child) }).click()
    }
    const pager = container.locator('.child-preview .data-pagination')
    const verify = async (child, offset, size, total, number) => {
      await expect(count('当前页行数')).toHaveText(String(size))
      await expect(count('总行数')).toHaveText(String(total))
      const rows = container.locator('.child-preview .el-table__body-wrapper tr.el-table__row')
      await expect(rows).toHaveCount(size)
      for (let i = 0; i < size; i++) {
        await expect(rows.nth(i).getByText(`${child}_${i + offset}`, { exact: true })).toBeVisible()
        await expect(rows.nth(i).locator('.scalar-cell').filter({ hasText: new RegExp('^' + (i + offset + 1) + '$') })).toBeVisible()
      }
      await expect(pager.locator('.el-pager li.is-active')).toHaveText(String(number))
    }
    await select('paging_points')
    await verify('paging_points', 0, 20, 23, 1)
    await pager.locator('.btn-next').click()
    await verify('paging_points', 20, 3, 23, 2)
    await expect(container.getByText('paging_points_0', { exact: true })).toHaveCount(0)
    await pager.locator('.btn-prev').click()
    await verify('paging_points', 0, 20, 23, 1)
    await pager.locator('.btn-next').click()
    await verify('paging_points', 20, 3, 23, 2)
    await select('added_points')
    await verify('added_points', 0, 1, 1, 1)
    await expect(pager.locator('.btn-next')).toBeDisabled()
    await expect(container.getByText('paging_points_20', { exact: true })).toHaveCount(0)
    await select('paging_points')
    await verify('paging_points', 0, 20, 23, 1)
    expect(pageReads).toEqual([
      ['initial_points', 1], ['added_points', 1], ['paging_points', 1], ['paging_points', 2],
      ['paging_points', 1], ['paging_points', 2], ['added_points', 1], ['paging_points', 1]
    ].map(([child, page]) => ({ child, page, page_size: 20 })))
    expect(errors).toEqual([])
  } finally {
    releaseChild()
  }
})

test('opens the complete GeoPackage elevation profile with metric axes and separate lines', async ({ page }) => {
  const locator = 'addp://engine/2/path/outputs/profile.gpkg?type=file&item_id=8'
  const rootLocator = 'addp://engine/2/path/?type=server&node_id=1'
  const child = 'Elevation samples'
  const item = { id: locator, locator, label: 'profile.gpkg', type: 'file', hasChildren: false }
  const root = { id: rootLocator, locator: rootLocator, label: 'Profile engine', type: 'server', hasChildren: true, children: [item] }
  const columns = ['route_id', 'distance_m', 'elevation_m', 'sample_status']
  const fullReads = []
  const saved = [
    ['north',0,-3.048,'ok'], ['north',2,0,'ok'], ['north',5,null,'nodata'], ['north',10,9,'ok'], ['north',12.5,14,'ok'],
    ['south',0,3,'ok'], ['south',3,5,'ok'], ['south',7,null,'outside'], ['south',8,0,'ok'], ['south',11,4,'ok'],
  ].map(([route_id,distance_m,elevation_m,sample_status]) => ({ route_id,distance_m,elevation_m,sample_status }))
  let incomplete = false
  await page.addInitScript(() => localStorage.setItem('addp-lang', 'zh-cn'))
  await page.route('**/plugins/manifest.json', route => json(route, { scripts: ['/plugins/container-preview.js', '/plugins/table-preview.js'] }))
  await page.route('**/api/v1/**', route => {
    const url = new URL(route.request().url()), path = url.pathname
    if (path.endsWith('/system/refresh')) return json(route, { access_token: 'profile-e2e', expires_in: 3600 })
    if (path.endsWith('/system/users/me')) return json(route, { id: '1', display_name: 'Profile viewer' })
    if (path.endsWith('/system/auth/context')) return json(route, managerAuthContext)
    if (path.endsWith('/manager/engines')) return json(route, { data: [{ id: 2, name: root.label, engine_type: 'nfs', lifecycle_state: 'active', connection_status: 'online' }] })
    if (path.endsWith('/ancestors')) return json(route, { target_locator: locator, ancestors: [{ ...root, children: [] }, item] })
    if (path.endsWith('/meta/resource-tree/2') || path.endsWith('/meta/resource-tree/2/node')) return json(route, root)
    if (path.endsWith('/manager/preview')) {
      const selected = url.searchParams.get('child_name')
      if (!selected) return json(route, { preview_type: 'object', data: { mode: 'object', object: {
        content: { kind: 'container', format: 'geopackage', json: {
          format: 'geopackage', default_child: child, active_child: child,
          children: [{ name: child, key: child, child_kind: 'layer', data_type: 'table', row_count: saved.length }],
          summary: { child_count: 1, sampled_children: 1 }
        } }
      } } })
      const pageSize = Number(url.searchParams.get('page_size'))
      if (pageSize === 1000) fullReads.push([route.request().method(), ...['locator','child_name','page','page_size'].map(key => url.searchParams.get(key))])
      return json(route, { preview_type: 'table', data: { mode: 'table', page: 1, page_size: pageSize,
        columns, rows: saved, total: saved.length, has_more: pageSize === 1000 && incomplete } })
    }
    return json(route, {})
  })

  await page.goto(`/data-explorer?locator=${encodeURIComponent(locator)}`)
  await page.getByRole('button',{name:'高程剖面',exact:true}).click()
  const dialog = page.getByRole('dialog',{name:'高程剖面'})
  await dialog.getByRole('combobox',{name:'选择线编号字段'}).press('Enter')
  await page.getByRole('option',{name:'route_id',exact:true}).click()
  const plot = dialog.getByRole('img',{name:'高程剖面'}).locator('svg')
  for (const text of ['沿线距离（m）','高程（m）','north','south']) {
    await expect(plot.getByText(text,{exact:true})).toBeVisible()
  }
  const svgBounds = await plot.boundingBox()
  const elevationLabel = await plot.getByText('高程（m）',{exact:true}).boundingBox()
  expect(elevationLabel.x).toBeGreaterThanOrEqual(svgBounds.x)
  // Each series should draw two independent line segments separated by its invalid sample.
  const lines = plot.locator('path[stroke-linejoin="bevel"]')
  await expect(lines).toHaveCount(2)
  for (const line of await lines.all()) {
    await expect(line).toHaveAttribute('d', /^M[^ML]+L[^ML]+M[^ML]+L[^ML]+$/)
  }
  await dialog.getByRole('button', { name: '关闭此对话框' }).click()
  await expect(dialog).not.toBeVisible()
  incomplete = true
  await page.getByRole('button',{name:'高程剖面',exact:true}).click()
  await expect(dialog.getByRole('alert')).toContainText('无法取得完整剖面样点')
  await expect(plot).toHaveCount(0)
  expect(fullReads).toEqual(Array.from({length:2},() => ['GET',locator,child,'1','1000']))
})

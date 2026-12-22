import { expect } from '@playwright/test'
import { managerAuthContext } from './managerAuthContext.js'

const engines = [25, 29].map(id => ({
  id, name: `Expansion engine ${id}`, engine_type: 'postgresql',
  lifecycle_state: 'active', connection_status: 'online'
}))
const rootKey = id => `addp://engine/${id}/path/?type=server&node_id=${id * 10}`
const branchKey = id => `addp://engine/${id}/path/business?type=schema&node_id=${id * 10 + 1}`
const customerKey = id => `addp://engine/${id}/path/business/customers?type=table&item_id=${id * 10 + 2}`
const branch = (id, loaded = false) => ({
  id: branchKey(id), locator: branchKey(id), label: `schema ${id}`, type: 'schema', hasChildren: true,
  children: loaded ? [{
    id: customerKey(id),
    locator: customerKey(id),
    label: `customers ${id}`, type: 'table', hasChildren: false, children: [],
    metadata: { item_id: id * 10 + 2, has_children: false }
  }] : []
})
const root = id => ({ id: rootKey(id), locator: rootKey(id), label: `Expansion engine ${id}`,
  type: 'server', hasChildren: true, children: [branch(id)] })
const row = (page, label) => page.locator('.el-tree-node__content').filter({ hasText: new RegExp(`^\\s*${label}\\s*$`) }).first()
const arrow = (page, label) => row(page, label).locator(':scope > .el-tree-node__expand-icon')
const expanded = (page, label, value) => expect(row(page, label).locator('..')).toHaveAttribute('aria-expanded', String(value))

async function installBackend(page) {
  const state = {
    holdChildren: false, releaseChildren: null, rootRequests: [], rootGates: new Map(),
    searchGates: new Map(), searchRequests: [], ancestorGates: new Map(),
    engines, nodeRequests: [], childGates: new Map(), root, node: id => branch(id, true), writes: []
  }
  await page.route('**/plugins/manifest.json', route => route.fulfill({ json: { scripts: [] } }))
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const send = json => route.fulfill({ json })
    if (route.request().method() !== 'GET' && /^\/api\/v1\/(meta|manager)\//.test(url.pathname)) {
      state.writes.push(url.pathname)
    }
    if (url.pathname === '/api/v1/system/refresh') return send({ access_token: 'expansion-test', expires_in: 3600 })
    if (url.pathname === '/api/v1/system/users/me') return send({ id: '1', display_name: 'expansion-test' })
    if (url.pathname === '/api/v1/system/auth/context') return send(managerAuthContext)
    if (url.pathname === '/api/v1/manager/engines') return send({ data: state.engines })
    const match = url.pathname.match(/^\/api\/v1\/meta\/resource-tree\/(25|29)(\/\w+)?$/)
    if (match) {
      const id = Number(match[1])
      if (match[2] === '/search') {
        const keyword = url.searchParams.get('q')
        state.searchRequests.push(`${id}:${keyword}`)
        const gate = state.searchGates.get(`${id}:${keyword}`)
        if (gate) await new Promise(resolve => { gate.release = resolve })
        if (gate?.fail) return route.fulfill({ status: 500, json: { error: '旧搜索失败' } })
        return send({ results: [{ ...branch(id), label: `${keyword} ${id}` }] })
      }
      if (match[2] === '/ancestors') {
        const gate = state.ancestorGates.get(id)
        if (gate) await new Promise(resolve => { gate.release = resolve })
        return send({ ancestors: [root(id), branch(id)], target_locator: branchKey(id) })
      }
      if (match[2] === '/node') {
        const locator = url.searchParams.get('locator')
        state.nodeRequests.push(locator)
        const node = state.node(id, locator)
        const gate = state.childGates.get(locator)
        if (gate) await new Promise(resolve => { gate.release = resolve })
        if (state.holdChildren) await new Promise(resolve => { state.releaseChildren = resolve })
        return send(node)
      }
      state.rootRequests.push(id)
      const gate = state.rootGates.get(id)
      if (gate) await new Promise(resolve => { gate.release = resolve })
      if (gate?.fail) return route.fulfill({ status: 500, json: { error: '引擎目录读取失败' } })
      return send(state.root(id))
    }
    return send({})
  })
  return state
}

export { engines, rootKey, branchKey, customerKey, branch, root, row, arrow, expanded, installBackend }

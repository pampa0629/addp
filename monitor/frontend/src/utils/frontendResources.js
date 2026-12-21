import { isTargetUUID } from './monitoringTargets.js'
import { resourceErrorKey } from './nodeResources.js'

function validateNodes(nodes) {
  if (!Array.isArray(nodes) || nodes.length > 100 ||
      nodes.some(node => !isTargetUUID(node?.node_id) || !node.display_name?.trim() || typeof node.enabled !== 'boolean') ||
      new Set(nodes.map(node => node.node_id)).size !== nodes.length) throw new Error('invalid_resource_response')
}

function validScrapeTime(stamp, queried) {
  if (typeof stamp !== 'string' || typeof queried !== 'string') return false
  const age = Date.parse(queried) - Date.parse(stamp)
  return age >= 0 && age <= 30000
}

function validateObservation(result, node) {
  if (result.node?.node_id !== node.node_id || !['collecting', 'not_connected', 'disabled', 'no_sample'].includes(result.source_state) ||
      !Array.isArray(result.data) || new Set(result.data.map(row => row.module)).size !== result.data.length ||
      result.data.some(row => (row.sampled_at != null && !validScrapeTime(row.sampled_at, result.queried_at)) ||
        typeof row.module !== 'string' || !/^[a-z][a-z0-9_-]{0,49}$/.test(row.module) || !['vite', 'compose', 'kubernetes'].includes(row.mode) ||
        [row.cpu_cores, row.memory_bytes].some(value => value != null && (!Number.isFinite(value) || value < 0)))) {
    throw new Error('invalid_resource_response')
  }
}

// Keep each node's inventory until its projected samples arrive. A missing sample
// must not shrink the denominator, and a module need not run on every node.
export async function readFrontendNodes(api, requests, ticket, view, modules, inventory, previousSources) {
  const sources = []
  try {
    if (!inventory) {
      const { data } = await requests.request(api.frontendNodes)
      validateNodes(data)
      // A missing inventory has unknown coverage. Carry names only, never old samples.
      const previous = new Map((previousSources || []).map(source => [source.node.node_id, source.modules]))
      inventory = data.map(node => ({
        node, data: [], modules: previous.get(node.node_id) || [],
        status: node.enabled ? '' : 'monitor.frontend.states.disabled'
      }))
    }
    // Serial reads share the observation budget with instance and totals requests.
    for (const source of inventory) {
      if (!requests.current(ticket)) return
      const { node, status } = source
      const expected = source.data.filter(row => modules?.includes(row.module))
      const selected = view === 'cards' ? expected.map(row => row.module) : modules
      const item = { node, status, modules: source.modules, data: view === 'cards' ? expected.map(({ module, mode }) => ({ module, mode })) : [] }
      sources.push(item)
      if (status || selected?.length === 0) continue
      try {
        const result = await requests.request(config => api.frontend(node.node_id, view, selected, config))
        validateObservation(result, node)
        if (result.source_state !== 'collecting') {
          item.status = 'monitor.frontend.states.' + result.source_state
        } else if (view === 'cards') {
          const observed = new Map(result.data.map(row => [row.module, row]))
          item.data = item.data.map(row => observed.get(row.module) ?? row)
        } else {
          item.data = result.data.filter(row => !selected || selected.includes(row.module))
          item.modules = item.data.map(row => row.module)
        }
      } catch (error) {
        if ([401, 403, 404].includes(error.response?.status)) throw error
        item.status = resourceErrorKey(error)
      }
    }
    return { sources, error: sources.length ? '' : 'monitor.frontend.noConfiguredNodes' }
  } catch (error) {
    return { sources: [], error: resourceErrorKey(error), blocked: [401, 403, 404].includes(error.response?.status) }
  }
}

export function frontendMetrics(rows = []) {
  const sum = key => rows.length && rows.every(row => row[key] != null)
    ? rows.reduce((total, row) => total + row[key], 0) : null
  const mixed = new Set(rows.map(row => row.mode === 'vite')).size > 1
  const cpu = sum('cpu_cores'), memory = mixed ? null : sum('memory_bytes')
  return {
    cpu, memory, mixed,
    waiting: cpu == null && rows.length > 0 && rows.every(row => row.memory_bytes != null),
    incomplete: rows.length > 1 && rows.some(row => row.cpu_cores == null || row.memory_bytes == null)
  }
}

// Keep collection gaps attached to the modules that were present on the
// affected node. A failure on one node must not label unrelated module cards.
export function frontendIssuesByModule(sources = [], detailModule = '') {
  const issues = new Set()
  for (const source of sources) {
    if (!source?.status) continue
    const modules = new Set((Array.isArray(source.modules) ? source.modules : (Array.isArray(source.data) ? source.data.map(row => row?.module) : [])).filter(Boolean))
    if (!modules.size && detailModule) modules.add(detailModule)
    for (const module of modules) issues.add(module)
  }
  return issues
}

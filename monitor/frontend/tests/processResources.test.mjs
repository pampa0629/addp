import test from 'node:test'
import assert from 'node:assert/strict'
import { frontendIssuesByModule, frontendMetrics, readFrontendNodes } from '../src/utils/frontendResources.js'
import { resolveProcessRoute, processInstanceParameters, validateProcessInstances, validateProcessSummaries, processMetrics, processRoleLabelKey, processTrendParameters, validateProcessTrend } from '../src/utils/processResources.js'

const owner = { id: 7, module_name: 'monitor', instance_id: 'native-a', role: 'worker', status: 'up', node_id: '', process_metrics_declared: true }
const stamp = '2026-10-10T00:00:00Z'
const response = () => ({ data: [{ subject: { kind: 'module_instance', id: 7, module_name: 'monitor', instance_id: 'native-a', role: 'worker' }, node_id: '', policy_version: 1, lookback_seconds: 300, queried_at: stamp, collection: { state: 'collecting', sampled_at: stamp }, series: processMetrics.map(metric => ({ metric_key: metric.key, unit: metric.unit, window_seconds: metric.windowSeconds, dimensions: {}, points: [{ evaluated_at: stamp, sampled_at: stamp, value: metric.name === 'cpu' ? 1.5 : 4096, data_state: 'valid' }] })) }] })
test('worker purpose comes only from known runtime metadata and never replaces a different formal role', () => {
  for (const runtime of ['scan', 'sync', 'continuous_sync']) {
    assert.equal(processRoleLabelKey({ ...owner, metadata: { runtime_name: runtime } }), `monitor.process.workerTypes.${runtime}`)
    for (const role of ['backend', 'scheduler', 'ingress']) assert.equal(processRoleLabelKey({ ...owner, role, metadata: { runtime_name: runtime } }), `monitor.process.roles.${role}`)
  }
  for (const metadata of [undefined, null, {}, 'scan', { runtime_name: null }, { runtime_name: ['scan'] }, { runtime_name: 1 }, { runtime_name: 'future_worker' }, { runtime_name: ' scan' }, { runtime_name: '__proto__' }]) {
    assert.equal(processRoleLabelKey({ ...owner, module_name: 'meta', instance_id: 'continuous_sync', runtime_hostname: 'scan', metadata }), 'monitor.process.roles.worker')
  }
})
test('process trend scope stays separate from System list filters and rejects foreign, off-grid or invented samples', () => {
  const route = resolveProcessRoute({ instance_id: '7', range: '1h', role: 'worker' })
  assert.deepEqual(route.query, { role: 'worker', instance_id: '7', range: '1h' })
  assert.equal(route.params.instance_id, undefined)
  assert.deepEqual(resolveProcessRoute({ instance_id: '01', range: '7d' }).query, {})
  assert.deepEqual(resolveProcessRoute({ instance_id: '7', range: ['1h'] }).query, { instance_id: '7' })
  assert.throws(() => processTrendParameters(7, ['5m'], stamp), /invalid_resource_response/)
  const params = processTrendParameters(7, '5m', stamp)
  const start = '2026-10-09T23:59:45Z'
  const trendOwner = { ...owner, process_started_at: start }
  const history = () => ({ subject: response().data[0].subject, node_id: '', policy_version: 1, lookback_seconds: 300, queried_at: stamp, start, end: stamp, step_seconds: 15, series: processMetrics.slice(0, 2).map(metric => ({ metric_key: metric.key, unit: metric.unit, window_seconds: metric.windowSeconds, dimensions: {}, points: [{ evaluated_at: start, sampled_at: start, value: 0, data_state: 'valid' }, { evaluated_at: stamp, sampled_at: null, value: null, data_state: 'no_data' }] })) })
  assert.equal(validateProcessTrend(history(), trendOwner, params).series[0].points[0].value, 0)
  for (const change of [v => { v.subject.instance_id = 'previous' }, v => { v.series[0].points[1].value = 0 }, v => { v.start = '2026-10-08T23:59:45Z' }, v => { v.series[0].points[1].evaluated_at = start }, v => { v.series[1].metric_key = v.series[0].metric_key }, v => { v.series[0].unit = 'percent' }]) {
    const invalid = history(); change(invalid); assert.throws(() => validateProcessTrend(invalid, trendOwner, params), /invalid_resource_response/)
  }
  const submillisecond = { ...owner, process_started_at: '2026-10-09T23:59:44.000001Z' }
  assert.equal(validateProcessTrend(history(), submillisecond, params).start, start)
})
test('service route has bounded, canonical System filters', () => {
  assert.deepEqual(resolveProcessRoute({ page: '2', module_name: 'monitor', role: 'worker' }).query, { page: '2', module_name: 'monitor', role: 'worker' })
  assert.deepEqual(resolveProcessRoute({ page: '01', role: 'other', status: 'invalid', source: 'private' }).query, {})
  assert.deepEqual(resolveProcessRoute({ status: 'up', process_metrics_declared: 'true' }).query, {})
  assert.deepEqual(resolveProcessRoute().params, { page: 1, page_size: 20, status: 'up', process_metrics_declared: 'true' })
  assert.deepEqual(resolveProcessRoute({ status: 'all', process_metrics_declared: 'all' }).params, { page: 1, page_size: 20 })
  assert.deepEqual(resolveProcessRoute({ status: 'down', process_metrics_declared: 'false', page: '2' }).params, { page: 2, page_size: 20, status: 'down', process_metrics_declared: 'false' })
  assert.equal(validateProcessInstances({ data: [owner], total: 1, page: 1, page_size: 20 }, 1).data[0], owner)
  for (const filters of [{ status: 'down' }, { process_metrics_declared: 'false' }]) assert.throws(() => validateProcessInstances({ data: [owner], total: 1, page: 1, page_size: 20 }, 1, filters), /invalid_resource_response/)
})
test('process resource evidence binds exact owner and accepts multi-core and true zero', () => {
  const input = response()
  assert.equal(validateProcessSummaries(input, [owner]).get(7).series[0].points[0].value, 1.5)
  input.data[0].series[0].points[0].value = 0
  assert.equal(validateProcessSummaries(input, [owner]).get(7).series[0].points[0].value, 0)
  for (const change of [row => { row.subject.instance_id = 'foreign' }, row => { row.node_id = 'inferred-host' }, row => { row.series[0].unit = 'percent' }, row => { row.series[0].points[0].value = NaN }, row => { row.collection.state = 'identity_mismatch' }, row => { row.queried_at = '2026-10-10T00:01:01Z' }]) {
    const invalid = response(); change(invalid.data[0]); assert.throws(() => validateProcessSummaries(invalid, [owner]), /invalid_resource_response/)
  }
})

test('refresh is bounded, canonical, retained with trend scope and never sent to System', () => {
  for (const refresh of ['10', '30', '60', 'off']) {
    const resolved = resolveProcessRoute({ refresh, role: 'worker', instance_id: '7', range: '1h' })
    assert.equal(resolved.refresh, refresh)
    assert.equal(resolved.query.refresh, refresh)
    assert.equal(resolved.params.refresh, undefined)
    assert.equal(resolved.params.instance_id, undefined)
  }
  for (const refresh of [undefined, '15', '1', '0', '-1', ['10'], 'OFF', '60.0']) {
    assert.equal(resolveProcessRoute({ refresh }).refresh, '15')
    assert.deepEqual(resolveProcessRoute({ refresh }).query, {})
  }
})


test('registered endpoint host stays in canonical list scope without leaking into trend queries', () => {
  const state = resolveProcessRoute({ registered_host: '  DB.INTERNAL  ', page: '2', role: 'backend', instance_id: '7', range: '1h', refresh: 'off' })
  assert.equal(state.registeredHost, 'db.internal')
  assert.equal(state.params.registered_host, 'db.internal')
  assert.equal(state.query.registered_host, 'db.internal')
  assert.equal(state.changed, true)
  assert.equal(resolveProcessRoute(state.query).changed, false)
  assert.equal(processTrendParameters(7, state.range, stamp).registered_host, undefined)
  for (const registered_host of ['192.168.1.7', '2001:db8::7', 'service.internal']) {
    assert.equal(resolveProcessRoute({ registered_host }).params.registered_host, registered_host)
  }
  for (const registered_host of [null, ['private.example'], {}, 'a'.repeat(256), 'host\nforeign', 'host\u0000', '']) {
    assert.equal(resolveProcessRoute({ registered_host }).params.registered_host, undefined)
  }
})


test('instance list time uses the shared System contract and never rewrites status or trend bounds', () => {
  const state = resolveProcessRoute({ status: 'all', time_basis: 'offline', time_period: '1h', registered_host: 'db.internal', page: '2', instance_id: '7', range: '1h' })
  assert.equal(state.changed, false)
  const params = processInstanceParameters(state, Date.parse('2026-10-22T10:00:00Z'))
  assert.deepEqual(params, { page: 2, page_size: 20, registered_host: 'db.internal', process_metrics_declared: 'true', time_basis: 'offline', time_from: '2026-10-22T09:00:00.000Z', time_to: '2026-10-22T10:00:00.000Z' })
  assert.equal(params.instance_id, undefined); assert.equal(params.time_period, undefined)
  assert.equal(processInstanceParameters(resolveProcessRoute({ time_basis: 'offline' })).status, 'up')
  assert.equal(processTrendParameters(7, state.range, stamp).time_basis, undefined)
  assert.deepEqual(resolveProcessRoute({ time_period: 'custom', time_from: 'invalid', time_to: stamp }).query, {})
})


test('stop reason reuses System current offline scope without changing status, time or trend', () => {
  for (const reason of ['graceful', 'lease_expired']) {
    const state = resolveProcessRoute({ stop_reason: reason, status: 'all', time_basis: 'offline', time_period: '1h', page: '2', instance_id: '7', range: '1h', refresh: 'off' })
    assert.equal(state.stopReason, reason)
    assert.equal(state.params.stop_reason, reason)
    assert.equal(state.query.stop_reason, reason)
    assert.equal(state.changed, false)
    assert.equal(processInstanceParameters(state, Date.parse(stamp)).stop_reason, reason)
    assert.equal(processTrendParameters(7, state.range, stamp).stop_reason, undefined)
    assert.equal(resolveProcessRoute({ stop_reason: reason }).params.status, 'up')
    assert.equal(resolveProcessRoute({ stop_reason: reason }).timeBasis, 'registered')
    const offline = { ...owner, status: 'down', stop_reason: reason }
    assert.equal(validateProcessInstances({ data: [offline], total: 1, page: 2, page_size: 20 }, 2, state.params).data[0], offline)
    for (const row of [owner, { ...offline, stop_reason: 'foreign' }, { ...offline, status: 'up' }, { ...offline, stop_reason: undefined }]) {
      assert.throws(() => validateProcessInstances({ data: [row], total: 1, page: 2, page_size: 20 }, 2, state.params), /invalid_resource_response/)
    }
  }
  for (const stop_reason of [undefined, null, '', [], ['graceful'], {}, 'unknown', 'GRACEFUL']) {
    const state = resolveProcessRoute({ stop_reason })
    assert.equal(state.stopReason, '')
    assert.equal(state.params.stop_reason, undefined)
    assert.equal(state.query.stop_reason, undefined)
  }
  assert.equal(resolveProcessRoute({ stop_reason: ' graceful ' }).query.stop_reason, 'graceful')
})


test('host IP is a System-owned exact query, independent of endpoint and trend filters', () => {
  for (const node_ip of ['192.0.2.7', '2001:0DB8:0:0:0:0:0:7', '::ffff:192.0.2.7']) {
    const state = resolveProcessRoute({ node_ip: `  ${node_ip}  `, registered_host: 'db.internal', status: 'all', stop_reason: 'graceful', time_basis: 'offline', page: '2', instance_id: '7' })
    assert.equal(state.nodeIP, node_ip)
    assert.equal(state.query.node_ip, node_ip)
    assert.equal(state.params.node_ip, node_ip)
    assert.equal(state.params.registered_host, 'db.internal')
    assert.equal(state.params.stop_reason, 'graceful')
    assert.equal(state.params.status, undefined)
    assert.equal(state.changed, true)
    assert.equal(resolveProcessRoute(state.query).changed, false)
    assert.equal(processInstanceParameters(state, Date.parse(stamp)).node_ip, node_ip)
    assert.equal(processTrendParameters(7, '5m', stamp).node_ip, undefined)
  }
  for (const node_ip of [null, undefined, '', '   ', ['192.0.2.7'], {}, ['192.0.2.7', '192.0.2.8']]) {
    assert.equal(resolveProcessRoute({ node_ip }).query.node_ip, undefined)
    assert.equal(resolveProcessRoute({ node_ip }).params.node_ip, undefined)
  }
  // Invalid single values reach System for its authoritative 400 response;
  // silently dropping them would widen the user's query.
  for (const node_ip of ['host.internal', '192.0.2.7:9100', '192.0.2.0/24', 'fe80::1%en0', '192.0.2.007']) {
    assert.equal(resolveProcessRoute({ node_ip }).params.node_ip, node_ip)
  }
})

test('host or runtime name preserves System matching scope across list queries and route restoration', () => {
  const state = resolveProcessRoute({ node_name: '  Deployment-HOST  ', node_ip: '192.0.2.7', registered_host: 'db.internal', role: 'worker', status: 'all', stop_reason: 'graceful', time_basis: 'offline', time_period: '1h', page: '2', instance_id: '7', refresh: 'off' })
  assert.equal(state.nodeName, 'Deployment-HOST')
  assert.equal(state.query.node_name, 'Deployment-HOST')
  assert.equal(state.changed, true)
  assert.equal(resolveProcessRoute(state.query).changed, false)
  assert.deepEqual(processInstanceParameters(state, Date.parse('2026-10-22T10:00:00Z')), {
    page: 2, page_size: 20, node_name: 'Deployment-HOST', node_ip: '192.0.2.7', registered_host: 'db.internal', role: 'worker', stop_reason: 'graceful', process_metrics_declared: 'true', time_basis: 'offline', time_from: '2026-10-22T09:00:00.000Z', time_to: '2026-10-22T10:00:00.000Z'
  })
  assert.equal(processTrendParameters(7, '5m', stamp).node_name, undefined)
  for (const node_name of [null, undefined, '', '   ', ['host'], ['host', 'other'], {}]) {
    const resolved = resolveProcessRoute({ node_name })
    assert.equal(resolved.nodeName, '')
    assert.equal(resolved.params.node_name, undefined)
    assert.equal(resolved.query.node_name, undefined)
  }
})

test('module details read every role with their own history page and preserve list filters for return', () => {
  const list = { role: 'worker', node_name: 'worker-host', module_name: 'meta', status: 'all', page: '3' }
  const state = resolveProcessRoute({ ...list, detail_module: 'meta', detail_page: '2' })
  assert.deepEqual(processInstanceParameters(state), { page: 2, page_size: 20, module_name: 'meta' })
  assert.equal(state.query.page, '3')
  assert.equal(state.query.node_name, 'worker-host')
  assert.throws(() => validateProcessInstances({ data: [owner], page: 2, page_size: 20, total: 1 }, 2, processInstanceParameters(state)), /invalid_resource_response/)
  assert.deepEqual(processInstanceParameters(resolveProcessRoute({ role: 'worker', detail_module: 'meta', detail_page: '2' })), { page: 1, page_size: 20, module_name: 'meta', status: 'up' })
  assert.deepEqual(resolveProcessRoute({ detail_module: '../meta', detail_page: '2' }).query, {})
})

test('frontend CPU and memory coverage are independent across container deployments', () => {
  const compose = { mode: 'compose', cpu_cores: 0, memory_bytes: 1024 }
  const k8s = { mode: 'kubernetes', cpu_cores: 0.25, memory_bytes: 2048 }
  const warming = frontendMetrics([compose, { ...k8s, cpu_cores: null }])
  assert.equal(warming.cpu, null)
  assert.equal(warming.waiting, true)
  assert.equal(warming.memory, 3072)
  const missing = frontendMetrics([compose, { ...k8s, memory_bytes: null }])
  assert.equal(missing.cpu, 0.25)
  assert.equal(missing.memory, null)
  assert.equal(missing.incomplete, true)
})

test('frontend collection gaps stay attached to affected modules', () => {
  const sources = [
    { status: '', data: [{ module: 'console' }] },
    { status: 'monitor.frontend.states.no_sample', data: [{ module: 'monitor' }] }
  ]
  const issues = frontendIssuesByModule(sources)
  assert.equal(issues.has('console'), false)
  assert.equal(issues.has('monitor'), true)
  assert.equal(frontendIssuesByModule([{ status: 'monitor.frontend.states.disabled', data: [] }], 'console').has('console'), true)
})

test('frontend detail rejects invalid scrape times without substituting the query clock', async () => {
  const node = { node_id: '10000000-0000-4000-8000-000000000001', display_name: 'A', enabled: true }
  const requests = { request: work => work({}), current: () => true }
  for (const [sampled_at, valid] of [[stamp, true], ['2026-10-10T00:00:01Z', false], ['2026-10-09T23:59:29Z', false], ['bad', false]]) {
    const api = {
      frontendNodes: async () => ({ data: [node] }),
      frontend: async () => ({ node, source_state: 'collecting', queried_at: stamp,
        data: [{ module: 'monitor', mode: 'vite', cpu_cores: 0, sampled_at }] })
    }
    const { sources: [source] } = await readFrontendNodes(api, requests, 1, 'detail', ['monitor'])
    assert.equal(source.status, valid ? '' : 'monitor.resources.errors.invalidResponse')
    assert.equal(source.data.length, valid ? 1 : 0)
  }
})

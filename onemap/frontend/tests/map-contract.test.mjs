import test from 'node:test'
import assert from 'node:assert/strict'
import {
  createMapServiceAdapter,
  normalizeMapServiceSummary,
} from '../src/map/serviceAdapter.js'
import {
  addMapLayer,
  createMapLayer,
  removeMapLayer,
  updateMapLayer,
} from '../src/map/layerState.js'

const tileSummary = {
  ref: { service_type: 'tile', service_id: 12 },
  title: '底图',
  description: '受控地图服务',
  consumption_state: 'authorized',
  render_modes: ['2d', '3d'],
}

test('map adapter normalizes only the stable consumer summary', () => {
  const summary = normalizeMapServiceSummary(tileSummary)
  assert.deepEqual(summary.ref, { service_type: 'tile', service_id: 12 })
  assert.equal(summary.consumptionState, 'authorized')
  assert.deepEqual(summary.renderModes, ['2d'])
  assert.equal('url' in summary, false)
})

test('map adapter delegates discovery and keeps access action explicit', async () => {
  const calls = []
  const adapter = createMapServiceAdapter({
    listServices: filters => {
      calls.push(['list', filters])
      return [tileSummary]
    },
    getDescriptor: ref => ({ ref, render_modes: ['2d'], layers: [] }),
    requestAccess: ref => ({ ref, state: 'request_pending' }),
  })

  const services = await adapter.listServices({ search: '底图' })
  assert.equal(services[0].ref.service_id, 12)
  assert.deepEqual(calls, [['list', { search: '底图' }]])
  assert.deepEqual(await adapter.getDescriptor(tileSummary.ref), { ref: tileSummary.ref, render_modes: ['2d'], layers: [] })
  assert.deepEqual(await adapter.requestAccess(tileSummary.ref), { ref: tileSummary.ref, state: 'request_pending' })
})

test('map layer state supports add, update, replace and remove without service URLs', () => {
  const first = createMapLayer(normalizeMapServiceSummary(tileSummary), { opacity: 2 })
  assert.equal(first.opacity, 1)
  assert.equal(first.key, 'tile:12')

  let layers = addMapLayer([], normalizeMapServiceSummary(tileSummary))
  layers = updateMapLayer(layers, 'tile:12', { visible: false, opacity: -1 })
  assert.equal(layers[0].visible, false)
  assert.equal(layers[0].opacity, 0)

  layers = addMapLayer(layers, { ...normalizeMapServiceSummary(tileSummary), title: '更新后的底图' })
  assert.equal(layers.length, 1)
  assert.equal(layers[0].title, '更新后的底图')
  assert.equal('url' in layers[0], false)
  assert.deepEqual(removeMapLayer(layers, 'tile:12'), [])
})

test('map adapter rejects malformed references and malformed list responses', async () => {
  assert.throws(() => normalizeMapServiceSummary({ title: 'invalid' }), /ref is invalid/)
  const adapter = createMapServiceAdapter({ listServices: () => ({}) })
  await assert.rejects(adapter.listServices(), /must be an array/)
})

test('map adapter treats an authorized consumer summary without state as authorized', () => {
  const summary = normalizeMapServiceSummary({
    ref: { service_type: 'tile', service_id: 18 },
    title: '默认授权服务',
  })
  assert.equal(summary.consumptionState, 'authorized')
})

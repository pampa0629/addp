import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildSourceReadRequestPayload,
  sourceReadAuthorizationRequired,
  sourceUnavailable,
  sourceReadRequestStatusLabel
} from '../src/sourceReadRequest.js'

test('builds a source-read request only for an exact file or object item', () => {
  const locator = 'addp://engine/39/path/docs/manual.pdf?type=file&item_id=49855'
  assert.deepEqual(buildSourceReadRequestPayload({
    locator,
    library: '12',
    purpose: 'knowledge.read',
    reason: '建立知识库索引'
  }), {
    engine_id: '39', item_id: '49855', locator, library_id: '12',
    purpose: 'knowledge.read', reason: '建立知识库索引'
  })
  assert.equal(buildSourceReadRequestPayload({ locator: locator.replace('type=file', 'type=directory'), library: '12', reason: 'x' }), null)
  assert.equal(buildSourceReadRequestPayload({ locator, library: '', reason: 'x' }), null)
  assert.equal(buildSourceReadRequestPayload({ locator: locator.replace('item_id=49855', 'node_id=7'), library: '12', reason: 'x' }), null)
})

test('recognizes only the stable source authorization error', () => {
  assert.equal(sourceReadAuthorizationRequired({ response: { data: { error_code: 'source_authorization_required' } } }), true)
  assert.equal(sourceReadAuthorizationRequired({ response: { data: new TextEncoder().encode('{\"error_code\":\"source_authorization_required\"}').buffer } }), true)
  assert.equal(sourceReadAuthorizationRequired({ response: { status: 403, data: {} } }), true)
  assert.equal(sourceReadAuthorizationRequired({ response: { data: { error_code: 'denied' } } }), false)
  assert.equal(sourceReadAuthorizationRequired({ response: { status: 503, data: {} } }), false)
  assert.equal(sourceReadAuthorizationRequired(new Error('no response')), false)
})

test('recognizes provider unavailability without treating it as authorization denial', () => {
  assert.equal(sourceUnavailable({ response: { data: { error_code: 'source_unavailable' } } }), true)
  assert.equal(sourceUnavailable({ response: { data: { error_code: 'source_authorization_required' } } }), false)
})

test('normalizes request status without turning unknown values into approval', () => {
  assert.equal(sourceReadRequestStatusLabel('pending'), 'pending')
  assert.equal(sourceReadRequestStatusLabel('unavailable'), 'unavailable')
  assert.equal(sourceReadRequestStatusLabel('approved'), 'approved')
  assert.equal(sourceReadRequestStatusLabel('granted'), 'unknown')
})

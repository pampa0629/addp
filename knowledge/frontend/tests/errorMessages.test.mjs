import test from 'node:test'
import assert from 'node:assert/strict'
import { knowledgeActionMessage } from '../src/errorMessages.js'

test('maps source authorization denial to the actionable message', () => {
  assert.equal(knowledgeActionMessage({ response: {
    status: 403,
    data: { error_code: 'source_authorization_required' }
  } }), 'sourceAuthorizationRequired')
})

test('keeps generic status mappings stable', () => {
  assert.equal(knowledgeActionMessage({ response: { status: 403, data: {} } }), 'denied')
  assert.equal(knowledgeActionMessage({ response: { status: 409, data: {} } }), 'conflict')
  assert.equal(knowledgeActionMessage({ response: { status: 503, data: {} } }), 'error')
})

test('maps source provider failure to a non-authority message', () => {
  assert.equal(knowledgeActionMessage({ response: {
    status: 503,
    data: { error_code: 'source_unavailable' }
  } }), 'sourceUnavailable')
})

import test from 'node:test'
import assert from 'node:assert/strict'
import { knowledgeActionMessage, searchErrorMessage } from '../src/errorMessages.js'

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

test('version mismatch is distinct from cursor conflicts and permission denial', () => {
  const changed = { response: { status: 409, data: { error_code: 'source_version_changed' } } }
  assert.equal(knowledgeActionMessage(changed), 'sourceVersionChanged')
  assert.equal(searchErrorMessage(changed), 'sourceVersionChanged')
  assert.equal(searchErrorMessage({ response: { status: 409 } }), 'searchChanged')
  assert.equal(searchErrorMessage({ response: { status: 403 } }, true), 'denied')
})

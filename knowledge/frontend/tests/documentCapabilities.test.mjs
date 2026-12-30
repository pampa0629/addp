import test from 'node:test'
import assert from 'node:assert/strict'
import { isKnowledgeDocument } from '../src/documentCapabilities.js'

const meta = (format, overrides = {}) => ({
  metadata: { data_type: 'document', layout: 'single', format, ...overrides }
})

test('accepts only canonical document items supported by the Knowledge reader', () => {
  assert.equal(isKnowledgeDocument({ ...meta('pdf') }, { locator: { type: 'object' } }), true)
  assert.equal(isKnowledgeDocument({ ...meta('text') }, { locator: { type: 'file' } }), true)
  assert.equal(isKnowledgeDocument({ ...meta('markdown') }, { locator: { type: 'object' } }), true)
  assert.equal(isKnowledgeDocument({ ...meta('csv') }, { locator: { type: 'object' } }), false)
  assert.equal(isKnowledgeDocument({ ...meta('pdf', { data_type: 'table' }) }, { locator: { type: 'object' } }), false)
  assert.equal(isKnowledgeDocument({ ...meta('pdf', { layout: 'multi' }) }, { locator: { type: 'object' } }), false)
})

test('does not treat containers or malformed locators as selectable documents', () => {
  assert.equal(isKnowledgeDocument({ ...meta('pdf') }, { locator: { type: 'root' } }), false)
  assert.equal(isKnowledgeDocument({ ...meta('pdf') }, { locator: null }), false)
})

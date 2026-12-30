import test from 'node:test'
import assert from 'node:assert/strict'
import { buildSearchPayload } from '../src/searchFilters.js'

test('builds a scoped search payload from supported filters', () => {
  assert.deepEqual(buildSearchPayload('  terms  ', {
    format: 'markdown',
    status: 'active',
    directory: '12',
  }), {
    query: 'terms', format: 'markdown', status: 'active', directory: 12,
  })
})

test('omits empty filters so the server keeps the default active scope', () => {
  assert.deepEqual(buildSearchPayload('terms'), { query: 'terms' })
})

test('rejects unsupported or unsafe search filters', () => {
  assert.throws(() => buildSearchPayload('terms', { format: 'docx' }), /invalid_search_format/)
  assert.throws(() => buildSearchPayload('terms', { status: 'building' }), /invalid_search_status/)
  assert.throws(() => buildSearchPayload('terms', { directory: '1.5' }), /invalid_search_directory/)
})

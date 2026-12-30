import test from 'node:test'
import assert from 'node:assert/strict'
import { tenantCitationPath, tenantHitKey } from '../src/tenantSearch.js'

test('builds a citation path for a tenant-wide search hit', () => {
  const hit = { library_id: 12, engine_id: 39, item_id: 49869, generation: 'g', part: 2 }
  assert.equal(tenantCitationPath(hit), '/12/engines/39/items/49869')
  assert.equal(tenantHitKey(hit), '12:39:49869:g:2')
})

test('rejects invalid tenant-wide hit identities before opening a citation', () => {
  for (const hit of [
    { library_id: 0, engine_id: 39, item_id: 1 },
    { library_id: 1, engine_id: 0, item_id: 1 },
    { library_id: 1, engine_id: 39, item_id: 0 },
    { library_id: '1?x', engine_id: 39, item_id: 1 },
  ]) assert.throws(() => tenantCitationPath(hit))
})

import test from 'node:test'
import assert from 'node:assert/strict'
import { listServiceSourceGrants, sourceGrantState } from '../src/api/serviceSourceGrants.js'

const record = {
  engine_id: 2, item_id: 53, service_type: 'map', service_id: 1,
  revision: '68d7a5a0-32c8-43fc-bb12-2f5aee8e687c', issued_at: '2026-01-01T00:00:00Z'
}

test('a source grant list cannot mix engines, items or ambiguous versions', async () => {
  const list = rows => listServiceSourceGrants({ get: async () => rows }, '2', '53')
  assert.deepEqual(await list([record]), [record])
  for (const invalid of [
    { engine_id: 3 }, { item_id: 54 }, { service_type: 'other' }, { service_id: 0 },
    { revision: '../' }, { expires_at: 'unknown' }, { revoked_at: '' }, { service_type: 'query' }
  ]) {
    await assert.rejects(list([record, { ...record, ...invalid }]), /Invalid service source grant response/)
  }
})

test('source grants expire at the boundary and a recorded revocation takes precedence', () => {
  const expires_at = '2026-01-02T00:00:00Z'
  const time = Date.parse(expires_at)
  assert.equal(sourceGrantState(record, time), 'issued')
  assert.equal(sourceGrantState({ ...record, expires_at }, time - 1), 'issued')
  assert.equal(sourceGrantState({ ...record, expires_at }, time), 'expired')
  assert.equal(sourceGrantState({ ...record, expires_at, revoked_at: expires_at }, time), 'revoked')
})

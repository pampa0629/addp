import assert from 'node:assert/strict'
import test from 'node:test'

import { buildOrchestrationPayload } from '../src/utils/orchestrationPayload.js'

test('orchestration writes include only user-editable fields', () => {
  assert.deepEqual(buildOrchestrationPayload({
    id: 42,
    tenant_id: 99,
    name: 'daily',
    description: 'sync data',
    steps: [{ id: 'scan' }],
    editor_layout: {
      nodes: { scan: { x: 10, y: 20 } },
      viewport: { zoom: 1, translate_x: 0, translate_y: 0 }
    },
    enabled: true,
    schedule: '0 2 * * *',
    created_by: 7,
    last_execution_status: 'success'
  }), {
    name: 'daily',
    description: 'sync data',
    steps: [{ id: 'scan' }],
    editor_layout: {
      nodes: { scan: { x: 10, y: 20 } }
    },
    enabled: true,
    schedule: '0 2 * * *'
  })
})

test('only editable calendar fields are submitted, never batch or execution identities', () => {
  const data = buildOrchestrationPayload({
    business_period: 'day', business_timezone: 'Asia/Shanghai', schedule: '0 2 * * *',
    business_batch: { id: 'forged' }, first_due_at: '2026-01-01T00:00:00Z'
  })
  assert.equal(data.business_period, 'day')
  assert.equal(data.business_timezone, 'Asia/Shanghai')
  assert.equal('business_batch' in data, false)
  assert.equal('first_due_at' in data, false)
  const cleared = buildOrchestrationPayload({ ...data, business_period: '' })
  assert.equal('business_timezone' in cleared, false)
  assert.equal('business_period' in cleared, false)
})

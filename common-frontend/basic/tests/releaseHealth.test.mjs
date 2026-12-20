import test from 'node:test'
import assert from 'node:assert/strict'
import { releaseSamples } from '../src/utils/releaseHealth.mjs'

const run = (status, duration_ms) => ({ status, duration_ms, execution_id: status, created_at: '2026-01-03T00:00:00Z' })
test('release health separates unsettled and cancelled runs, missing duration and zero duration', () => {
  const recent = [run('success', 0), run('failed', 400), run('timeout'), run('cancelled', 900), run('pending'), run('running')]
  const [now, before] = releaseSamples({
    current: { number: 3, revision: 1, recent, first: run('failed', 999) },
    previous: { number: 2, revision: 1, recent: [] }
  }, 3, 1)
  assert.deepEqual([now.rate, now.total, now.average, now.timed, now.cancelled, now.active], [33.3, 3, 200, 2, 1, 2])
  assert.equal(before.rate, null)
  assert.equal(before.average, null)
})
test('release health rejects responses for a different release, incomplete samples and unknown statuses', () => {
  const current = { number: 3, revision: 1, recent: [] }
  assert.throws(() => releaseSamples({ current }, 4))
  assert.throws(() => releaseSamples({ current }, 3, 2))
  assert.throws(() => releaseSamples({ current, previous: current }, 3))
  assert.throws(() => releaseSamples({ current: { ...current, recent: [run('success')] } }, 3))
  assert.throws(() => releaseSamples({ current: { ...current, first: run('unknown'), recent: [run('unknown')] } }, 3))
})

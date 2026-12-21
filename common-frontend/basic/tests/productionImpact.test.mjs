import test from 'node:test'
import assert from 'node:assert/strict'
import { inspectImpact } from '../src/utils/productionImpact.mjs'

const row = { id: 24, release_number: 4, target_number: 1, target_revision: 1 }
const target = { module: 'develop', taskId: 42, releaseNumber: 3, revision: 1 }
const old = { module: 'develop', task_id: '42', task_type: 'query', number: '1', revision: '1' }
const latest = { ...old, number: '3' }

function fixture() {
  const history = {
    task: { id: 24, release_number: 4, online: true }, releases: [{ number: 4, revision: 2 }],
    draft: { pins: { s: old } }, latest: { s: latest }
  }
  const snapshot = { definition: { steps: [{ id: 's', name: 'Read' }] }, pins: { s: old }, checks: { s: 'newer' } }
  const api = {
    async versions(id) { assert.equal(id, 24); return history },
    async version(id, n) { assert.deepEqual([id, n], [24, 2]); return snapshot }
  }
  return { history, snapshot, api, check: () => inspectImpact(api, row, target, () => true) }
}

test('rollback creates a different release even for the same revision, with independent step selections', async () => {
  const { history, snapshot, check } = fixture()
  for (const [id, draft] of [['selected', latest], ['changed', { ...old, task_id: '43' }], ['blocked', old]]) {
    snapshot.definition.steps.push({ id })
    snapshot.pins[id] = old
    snapshot.checks[id] = 'newer'
    history.draft.pins[id] = draft
    if (id !== 'blocked') history.latest[id] = latest
  }
  assert.deepEqual((await check()).map(s => s.status), ['available', 'selected', 'changed', 'blocked'])
})

test('a nested reference cannot be upgraded on an unrelated direct step', async () => {
  const { snapshot, check } = fixture()
  snapshot.pins.s = { ...old, module: 'orchestrator', task_type: 'orchestration' }
  assert.deepEqual(await check(), [])
})

test('manual restrictions, changing releases and missing facts never advertise an upgrade', async () => {
  const { history, snapshot, check } = fixture()
  history.latest.s = { ...latest, manual_only: true }
  assert.equal((await check())[0].status, 'blocked')
  history.latest.s = { ...latest, number: '4' }
  assert.equal((await check())[0].status, 'unverified')
  history.latest.s = latest
  snapshot.checks.s = 'withdrawn'
  assert.equal((await check())[0].status, 'unverified')
  snapshot.pins.s = { ...old, number: '2' }
  await assert.rejects(check, /unmatched production dependency/)
  delete snapshot.pins.s
  await assert.rejects(check, /missing production pin/)
  history.task.release_number++
  await assert.rejects(check, /stale production dependency/)
})

test('losing read scope while history is pending prevents the second request', async () => {
  const { api } = fixture()
  api.version = () => assert.fail('unexpected version lookup')
  await inspectImpact(api, row, target, () => false)
})

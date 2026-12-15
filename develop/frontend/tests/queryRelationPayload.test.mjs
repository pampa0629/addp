import test from 'node:test'
import assert from 'node:assert/strict'

import { toQueryDevTaskPayload } from '../src/utils/queryTaskPayload.mjs'

test('saved relation query keeps an optional default table in the unified query parameter', () => {
  const payload = toQueryDevTaskPayload({
    name: 'person_metric',
    engine_id: 2,
	query: 'SELECT * FROM person',
    query_type: 'sql',
	query_parameters: [{
	  name: 'person', type: 'relation',
	  default: { locator: 'addp://engine/2/path/public/person?type=table' }
	}]
  })
	assert.deepEqual(payload.content.query_parameters, [{
	  name: 'person', type: 'relation',
	  default: { locator: 'addp://engine/2/path/public/person?type=table' }
	}])
	assert.equal('relation_inputs' in payload.content, false)
  assert.equal(payload.content.target_locator, undefined)
  assert.deepEqual(payload.execution_config, { engine_id: 2 })
})

 test('query task saves only explicit masking references and detaches the draft', () => {
 const choices=[{target:{owner_module:'meta',resource_type:'data_item',resource_identity:'one'},component_key:'phone',selection:{policy_id:'policy',assessment_revision:1,policy_revision:2,option_id:'hash'}}]
 const payload=toQueryDevTaskPayload({name:'mask choice',engine_id:2,query:'SELECT phone FROM person',protection_choices:choices})
 assert.deepEqual(payload.content.protection_choices,choices)
 payload.content.protection_choices[0].selection.option_id='other'
 assert.equal(choices[0].selection.option_id,'hash')
 assert.deepEqual(toQueryDevTaskPayload({}).content.protection_choices,[])
 })

test('query and export methods are independent saved snapshots', () => {
  const source = { target: { owner_module: 'meta', resource_type: 'data_item', resource_identity: 'one' }, component_key: 'phone' }
  const query = [{ ...source, selection: { policy_id: 'query', option_id: 'mask', policy_revision: 1, assessment_revision: 1 } }]
  const exported = [{ ...source, selection: { policy_id: 'export', option_id: 'hash', policy_revision: 2, assessment_revision: 1 } }]
  const saved = toQueryDevTaskPayload({ query: 'SELECT phone FROM person', protection_choices: query, export_protection_choices: exported })
  assert.deepEqual(saved.content.protection_choices, query)
  assert.deepEqual(saved.content.export_protection_choices, exported)
  saved.content.export_protection_choices[0].selection.option_id = 'changed'
  assert.equal(exported[0].selection.option_id, 'hash')
  assert.equal(query[0].selection.option_id, 'mask')
  assert.deepEqual(toQueryDevTaskPayload({ protection_choices: query }).content.export_protection_choices, [])
})

test('revision comparison aligns workflow nodes by id and preserves parameter changes', async () => {
  const { compareTaskDrafts } = await import('../src/utils/taskRevisionDiff.mjs')
  const draft = tasks => ({ content: { workflow_definition: { tasks } } })
  const old = draft([{ id: 'A', params: { d: 50 } }, { id: 'B' }, { id: 'C' }])
  const next = draft([{ id: 'D' }, { id: 'C' }, { params: { d: 100 }, id: 'A' }])
  assert.deepEqual(compareTaskDrafts(old, next).filter(row => row.key.startsWith('node/')).map(row => row.status),
    ['modified', 'removed', 'same', 'added'])
})

test('production mappings are compared separately from the development query', async () => {
  const { compareTaskDrafts } = await import('../src/utils/taskRevisionDiff.mjs')
  const before = { content: { query: 'SELECT 1' } }
  const after = { ...before, production_bindings: [{ role: 'engine', field: 'engine_id', development: { engine_id: 7 }, production: { engine_id: 8 } }] }
  const changes = compareTaskDrafts(before, after).filter(row => row.status !== 'same')
  assert.deepEqual(changes.map(row => [row.key, row.status]), [['bindings', 'added']])
})

test('aligned SQL preserves blank and repeated lines and bounds large replacements', async () => {
  const { sqlLines } = await import('../../../common-frontend/basic/src/utils/definitionComparison.mjs')
  for (const [before, after, grouped] of [
    ['a\na\nb\n', 'a\n\na\nb\n', false], ['a\nb\nc', 'a\nc', false],
    ['a\n'.repeat(1200), 'b\n'.repeat(1200), true], [undefined, 'SELECT 1', false]
  ]) {
    const diff = sqlLines(before, after)
    assert.equal(diff.grouped, grouped)
    for (const [side, text] of [before, after].entries()) {
      assert.equal(diff.rows.map(pair => pair[side]).filter(line => line !== undefined).join('\n'), text ?? '')
    }
  }
  assert.deepEqual(sqlLines('A\nB', 'A\nnew\nB').rows, [['A','A'], [undefined,'new'], ['B','B']])
})

test('reconnected dependencies and typed parameters remain visible independently', async () => {
  const { compareTaskDrafts } = await import('../src/utils/taskRevisionDiff.mjs')
  const draft = (id, value) => ({ content: { workflow_definition: { tasks: [
    { id: 'end', depends_on: [id], params: { size: value, stable: 7 } }
  ] } } })
  const rows = compareTaskDrafts(draft('a', 1), draft('b', '1'))
  assert.deepEqual(rows.filter(r => r.key.startsWith('edge/')).map(r => [r.status, r.before ?? r.after]),
    [['removed', 'a → end'], ['added', 'b → end']])
  assert.deepEqual(rows[0].params, [{ key: 'size', status: 'modified', before: '1', after: '"1"' }])
})

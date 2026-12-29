import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'

const root = resolve(import.meta.dirname, '../../..')
const source = path => readFileSync(resolve(root, path), 'utf8')

test('ResourceTreePicker can defer roots for all-engine views', () => {
  const picker = source('common-frontend/basic/src/components/ResourceTreePicker.vue')
  assert.match(picker, /deferEngineRoots:\s*\{/)
  assert.match(picker, /defaultExpandRoot:\s*\{/)
  assert.match(picker, /:default-expand-root="defaultExpandRoot"/)
  assert.match(picker, /if \(props\.deferEngineRoots\) \{[\s\S]*deferredEngineRoot\(engineId\)/)
  assert.match(picker, /if \(props\.deferEngineRoots && data\.deferredEngineRoot\)/)
  assert.match(picker, /engineRootLocator\(engine\)/)
  assert.match(picker, /catalogRootTypeForEngine\(engine\)/)
  assert.match(picker, /getTreeRoot\(engineId, \{ expandDepth: 1 \}\)/)
})

test('Knowledge document picker lists engines without expanding every root', () => {
  const panel = source('knowledge/frontend/src/views/DocumentPanel.vue')
  assert.match(panel, /engine-multiple\s+select-all-engines-by-default/)
  assert.match(panel, /defer-engine-roots\s+:default-expand-root="false"/)
  assert.match(panel, /width="min\(960px, 96vw\)"/)
  assert.match(panel, /tree-height="520px"/)
})

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'

const root = resolve(import.meta.dirname, '../../..')
const source = path => readFileSync(resolve(root, path), 'utf8')

test('ResourceTreePicker keeps the tree loading while engines are being discovered', () => {
  const picker = source('common-frontend/basic/src/components/ResourceTreePicker.vue')
  assert.match(picker, /:loading="loadingTree \|\| loadingEngines"/)

  const tree = source('common-frontend/basic/src/components/ResourceTree.vue')
  assert.match(tree, /v-if="!hasTreeData && !loading"/)
})

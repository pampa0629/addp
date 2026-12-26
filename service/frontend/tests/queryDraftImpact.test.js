import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'

const panel = readFileSync(new URL('../src/components/QueryDraftPanel.vue', import.meta.url), 'utf8')

test('query draft review states both changed and unchanged consumer contracts', () => {
  assert.match(panel, /review\.impact\?\.contract_changed/)
  assert.match(panel, /text\('contractChanged'\)/)
  assert.match(panel, /text\('contractUnchanged'\)/)
  assert.match(panel, /review\.impact\.added_output_fields/) 
  assert.match(panel, /review\.impact\.removed_output_fields/)
})

import test from 'node:test'
import assert from 'node:assert/strict'
import { documentPath } from '../src/document.js'

test('binds the library and scanned object without reusing names or paths', () => {
  const locator = 'addp://engine/4/path/water/a%20b.pdf?type=object&item_id=7'
  assert.equal(documentPath('9007199254740993', locator), '/9007199254740993/engines/4/items/7')
  for (const invalid of ['../2', '0', ' 1', '1?x']) assert.throws(() => documentPath(invalid, locator))
  for (const bad of ['node_id=7', 'item_id=9007199254740993', 'item_id=0', 'item_id=7abc', 'item_id=7&item_id=9', '']) {
    assert.throws(() => documentPath('1', locator.replace('item_id=7', bad)))
  }
  assert.throws(() => documentPath('1', locator.replace('type=object', 'type=table')))
})

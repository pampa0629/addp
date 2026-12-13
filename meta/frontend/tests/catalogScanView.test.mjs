import assert from 'node:assert/strict'
import test from 'node:test'

import {
  isDirectLeafCatalog,
  selectLiveCatalogTopEntries,
  selectScannedCatalogTopEntries,
  selectScannedIcebergTables
} from '../src/utils/catalogScanView.js'

const directResource = { catalog_top_term: 'topic', catalog_leaf_term: 'topic' }
const branchResource = { catalog_top_term: 'schema', catalog_leaf_term: 'table' }

test('direct leaf catalog is derived from catalog terms', () => {
  assert.equal(isDirectLeafCatalog(directResource), true)
  assert.equal(isDirectLeafCatalog(branchResource), false)
  assert.equal(isDirectLeafCatalog({ catalog_leaf_term: 'topic' }), false)
})

test('live top entries select leaf or branch from the same catalog model rule', () => {
  const entries = [
    { name: 'public', role: 'branch' },
    { name: 'orders', role: 'leaf' }
  ]
  assert.deepEqual(selectLiveCatalogTopEntries(entries, directResource), [entries[1]])
  assert.deepEqual(selectLiveCatalogTopEntries(entries, branchResource), [entries[0]])
})

test('scanned direct leaves are read from root items while branch engines use child nodes', () => {
  const tree = {
    top_nodes: [{ id: 7, full_name: '' }],
    child_nodes: [{ id: 8, parent_node_id: 7, name: 'public', scan_status: 'completed', item_count: 37 }],
    items: [{ id: 9, node_id: 7, name: 'orders', full_name: 'orders', item_type: 'topic', scanned_at: '2026-08-03T16:00:00Z' }]
  }

  assert.deepEqual(selectScannedCatalogTopEntries(tree, directResource), [{
    id: 9,
    name: 'orders',
    item_type: 'topic',
    path: 'orders',
    role: 'leaf',
    scan_status: 'completed',
    scanned_depth: '',
    scanned_at: '2026-08-03T16:00:00Z',
    size_bytes: 0
  }])
  const branch = selectScannedCatalogTopEntries(tree, branchResource)[0]
  assert.equal(branch.name, 'public')
  assert.equal(branch.item_count, 37)
  const leaf = selectScannedCatalogTopEntries(tree, directResource)[0]
  for (const key of ['item_count', 'node_type', 'total_size_bytes']) {
    assert.equal(Object.hasOwn(leaf, key), false)
  }
})

test('scanned Iceberg tables retain distinct item IDs for names shared across namespaces', () => {
  const item = (id, path, uuid) => ({
    id, item_type: 'table', name: 'daily', full_name: path,
    attributes: { item: { format: 'iceberg' }, type_info: { table: { native: { table_uuid: uuid } } } }
  })
  const first = item(41, 'survey.v2/daily', '708ea94b-b58b-4d41-a413-7c54c24031d1')
  const second = item(42, 'survey/v2/daily', '541e3762-2e34-430e-8ac2-bc68dfca5cbb')
  assert.deepEqual(selectScannedIcebergTables([
    first, { item_type: 'namespace' }, item(43, 'draft/daily'), second
  ]), [first, second])
  assert.deepEqual(selectScannedIcebergTables([]), [])
})

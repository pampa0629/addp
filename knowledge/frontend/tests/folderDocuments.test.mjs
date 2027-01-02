import test from 'node:test'
import assert from 'node:assert/strict'
import { backgroundEntries, batchLimit, discoverFolderDocuments, selectableFolder } from '../src/folderDocuments.js'
import { selectionFromResourceTreeNode } from '../../../common-frontend/basic/src/utils/resourceSelection.js'
import { parseLocator } from '../../../common-frontend/basic/src/types/resourceLocator.js'

function directory(id, name, count, type = 'dir') {
  return {
    locator: 'addp://engine/6/path/' + name + '?type=' + type + '&node_id=' + id,
    metadata: { item_count: count, node_id: id }, children: []
  }
}
function item(id, name, format = 'pdf') {
  return {
    locator: 'addp://engine/6/path/' + name + '?type=file&item_id=' + id,
    label: name.split('/').at(-1),
    metadata: { item_id: id, format, layout: 'single', data_type: 'document' }
  }
}
function discover(node, read, signal = new AbortController().signal) {
  const engine = { name: 'Documents', id: 6, engine_type: 'nfs' }
  return discoverFolderDocuments('3', { raw: { node, engine } }, read, signal)
}

test('only a concrete source folder is selectable, never the whole engine', () => {
  for (const type of ['bucket', 'dir', 'directory', 'prefix', 'root', 'schema']) {
    const node = directory(1, 'docs', 0, type)
    assert.equal(selectableFolder(node, { locator: parseLocator(node.locator) }), !['root', 'schema'].includes(type))
  }
  const root = directory(1, '', 4, 'bucket')
  assert.equal(selectableFolder(root, { locator: parseLocator(root.locator) }), false)
})

test('folder discovery verifies unfiltered counts and only lists canonical searchable files', async () => {
  const root = directory(7, 'docs', 4)
  const sub = directory(8, 'docs/2026', 2)
  const truncated = item(12, 'docs/2026/partial.pdf')
  truncated.metadata.capabilities = { extraction: { text_truncated: true } }
  const calls = []
  const rows = await discover(root, (engine, locator) => {
    calls.push([engine, locator])
    if (locator === root.locator) return { ...root, children: [
      sub, directory(9, 'docs/empty', 0), item(10, 'docs/source.pdf', 'csv'), item(11, 'docs/no-extension', 'text')
    ] }
    return { ...sub, children: [truncated, item(13, 'docs/2026/manual.md', 'markdown')] }
  })
  assert.deepEqual(calls, [[6, root.locator], [6, sub.locator]])
  assert.deepEqual(rows.map(row => row.identity.item_id), [11, 13])
  assert.deepEqual(await discover(directory(7, 'docs', 0), () => directory(7, 'docs', 0)), [])
})

test('rejects short responses, count drift, repeated identities and targets outside the folder', async () => {
  const root = directory(7, 'docs', 2)
  const first = item(11, 'docs/one.pdf')
  for (const second of [null, first, item(12, 'docs-other/foreign.pdf'), directory(7, 'docs/loop', 1),
    directory(8, 'docs/unknown', 1, 'unknown'),
    { ...first, locator: 'addp://engine/5/path/docs/two.pdf?type=object&item_id=12' }]) {
    await assert.rejects(discover(root, () => ({ ...root, children: [first, second].filter(Boolean) })), /incompleteFolder/)
  }
  const sub = directory(8, 'docs/sub', 1)
  await assert.rejects(discover(root, (_, locator) => locator === root.locator
    ? { ...root, children: [first, sub] } : directory(8, 'docs/sub', 0)), /incompleteFolder/)
  await assert.rejects(discover(root, () => ({ ...root, locator: sub.locator })), /incompleteFolder/)
})

test('returns no partial review when the batch or traversal budget is exceeded', async () => {
  const children = Array.from({ length: batchLimit + 1 }, (_, i) => item(i + 1, 'docs/file' + i))
  const root = directory(7, 'docs', children.length)
  await assert.rejects(discover(root, () => ({ ...root, children })), /folderLimit/)
  const folders = children.map((_, i) => directory(i + 50, 'docs/folder' + i, 1))
  await assert.rejects(discover(root, () => ({ ...root, children: folders })), /folderLimit/)
  const boundary = directory(7, 'docs', batchLimit)
  assert.equal((await discover(boundary, () => ({ ...boundary, children: children.slice(1) }))).length, batchLimit)
})

test('background indexing uses only reviewed identities and decoded leaf names without partial submission', () => {
  const engine = { id: 6, engine_type: 'nfs' }
  const select = (id, path, format = 'text') => selectionFromResourceTreeNode(item(id, path, format), engine)
  const settings = { enabled: true, pdf: false }
  const text = select(7, 'docs/%E6%96%87%20A')
  const pdf = select(8, 'dir/manual.pdf', 'pdf')
  assert.deepEqual(backgroundEntries([text], settings), [{ engine_id: 6, item: 7, relative_path: '文 A' }])
  assert.deepEqual(backgroundEntries([text, pdf], { enabled: true, pdf: true })[1],
    { engine_id: 6, item: 8, relative_path: 'manual.pdf' })
  for (const capabilities of [undefined, {}, { enabled: true }, { enabled: 'true', pdf: true }, { enabled: false, pdf: true }]) {
    assert.equal(backgroundEntries([text], capabilities), null)
  }
  const git = selectionFromResourceTreeNode(item(9, 'docs/git.md', 'markdown'), { ...engine, engine_type: 'git' })
  for (const other of [pdf, git, text, select(8, 'dir/文%20A'), select(8, 'docs/x%2Fy'),
    select(8, 'docs/x%5Cy'), select(8, 'docs/file.pdf', 'csv'), select(8, 'docs/' + 'a'.repeat(121))]) {
    assert.equal(backgroundEntries([text, other], settings), null)
  }
})

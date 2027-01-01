import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildMarkdownImageURL,
  resolveMarkdownImageTarget,
  isRelativeMarkdownImageReference,
  resolveMarkdownImagePath
} from '../src/utils/markdownImageResolver.mjs'

test('relative Markdown image paths resolve next to the source file', () => {
  assert.deepEqual(
    resolveMarkdownImagePath(['pampa0629', 'gischain', 'main', 'docs', 'README.md'], './images/简单.png', 3),
    { path: ['pampa0629', 'gischain', 'main', 'docs', 'images', '简单.png'], catalogPath: 'pampa0629/gischain/main/docs/images/简单.png' }
  )
  assert.deepEqual(
    resolveMarkdownImagePath(['pampa0629', 'gischain', 'main', 'docs', 'README.md'], '../assets/图.png', 3),
    { path: ['pampa0629', 'gischain', 'main', 'assets', '图.png'], catalogPath: 'pampa0629/gischain/main/assets/图.png' }
  )
})

test('relative Git image paths cannot cross the repository/ref boundary', () => {
  assert.equal(resolveMarkdownImagePath(['pampa0629', 'gischain', 'main', 'README.md'], '../../../secret.png', 3), null)
})

test('external and root references are left to the existing Markdown renderer', () => {
  assert.equal(isRelativeMarkdownImageReference('https://example.com/a.png'), false)
  assert.equal(isRelativeMarkdownImageReference('data:image/png;base64,abc'), false)
  assert.equal(isRelativeMarkdownImageReference('/assets/a.png'), false)
  assert.equal(isRelativeMarkdownImageReference('./assets/a.png'), true)
})

test('image streams use the exact Meta item, never an object-valued storage ref', () => {
  const target = resolveMarkdownImageTarget('addp://engine/49/path/bucket/README.md?type=object&item_id=37', 'minio', './图%201.png')
  const item = { engine_id: 49, id: 55, full_name: 'bucket/图 1.png', item_type: 'object', attributes: { storage: { catalog_path: {} } } }
  const url = new URL(buildMarkdownImageURL(target, item), 'https://example.test')
  assert.equal(url.pathname, '/api/v1/manager/storage-stream')
  assert.equal(url.searchParams.get('storage_ref'), item.full_name)
  assert.equal(url.searchParams.get('locator'), 'addp://engine/49/path/bucket/%E5%9B%BE%201.png?type=object&item_id=55')
  for (const mismatch of [{ id: 0 }, { engine_id: 50 }, { item_type: 'file' }, { full_name: 'other.png' }]) {
    assert.equal(buildMarkdownImageURL(target, { ...item, ...mismatch }), '')
  }
})

test('nested namespaces and slash-containing Git refs keep their typed boundary', () => {
  const locator = 'addp://engine/49/path/team/sub/repo/feature%2Fapi/docs/README.md?type=file&item_id=37'
  assert.equal(resolveMarkdownImageTarget(locator, 'git', './ok.png'), null)
  for (const kind of ['branch', 'tag']) {
    const segments = [
      ['service', ''], ['namespace', 'team'], ['namespace', 'sub'], ['repository', 'repo'],
      ['ref', 'feature/api'], ['directory', 'docs'], ['file', 'README.md']
    ].map(([term, name]) => ({ term, name, kind: term === 'ref' ? kind : term }))
    const catalog = { version: 'catalog.path/v1', engine_id: 49, segments }
    const source = locator + '&catalog_path=' + Buffer.from(JSON.stringify(catalog)).toString('base64url')
    assert.equal(resolveMarkdownImageTarget(source, 'git', '../../other.png'), null)
    const target = resolveMarkdownImageTarget(source, 'git', '../图.png')
    assert.equal(target.catalogPath, `team/sub/repo/${kind}:feature%2Fapi/图.png`)
    const item = { id: 41, engine_id: 49, full_name: target.catalogPath, item_type: 'file' }
    const url = new URL(buildMarkdownImageURL(target, item), 'https://example.test')
    assert.equal(url.searchParams.get('storage_ref'), 'team/sub/repo/feature/api/图.png')
    assert.equal(buildMarkdownImageURL(target, { ...item, full_name: 'team/sub/repo/feature/api/图.png' }), '')
    assert.deepEqual(target.catalog.segments, [...segments.slice(0, 5), { term: 'file', kind: 'file', name: '图.png' }])
  }
})

test('Git image metadata escapes literal percent before ref separators and rejects unknown kinds', () => {
  const locator = 'addp://engine/49/path/team/repo/fix%252F%2Fv1/README.md?type=file&item_id=37'
  const source = kind => {
    const segments = [
      ['service', ''], ['namespace', 'team'], ['repository', 'repo'], ['ref', 'fix%2F/v1'], ['file', 'README.md']
    ].map(([term, name]) => ({ term, name, kind: term === 'ref' ? kind : term }))
    return locator + '&catalog_path=' + Buffer.from(JSON.stringify({ version: 'catalog.path/v1', engine_id: 49, segments })).toString('base64url')
  }
  assert.equal(resolveMarkdownImageTarget(source('branch'), 'git', 'pic.png').catalogPath, 'team/repo/branch:fix%252F%2Fv1/pic.png')
  assert.equal(resolveMarkdownImageTarget(source('unknown'), 'git', 'pic.png'), null)
})

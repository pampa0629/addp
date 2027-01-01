import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildStorageAssetURL,
  isRelativeMarkdownImageReference,
  resolveMarkdownImagePath
} from '../src/utils/markdownImageResolver.mjs'

test('relative Markdown image paths resolve next to the source file', () => {
  assert.deepEqual(
    resolveMarkdownImagePath(['pampa0629', 'gischain', 'main', 'docs', 'README.md'], './images/简单.png', 'git'),
    { path: ['pampa0629', 'gischain', 'main', 'docs', 'images', '简单.png'], catalogPath: 'pampa0629/gischain/main/docs/images/简单.png' }
  )
  assert.deepEqual(
    resolveMarkdownImagePath(['pampa0629', 'gischain', 'main', 'docs', 'README.md'], '../assets/图.png', 'git'),
    { path: ['pampa0629', 'gischain', 'main', 'assets', '图.png'], catalogPath: 'pampa0629/gischain/main/assets/图.png' }
  )
})

test('relative Git image paths cannot cross the repository/ref boundary', () => {
  assert.equal(resolveMarkdownImagePath(['pampa0629', 'gischain', 'main', 'README.md'], '../../../secret.png', 'git'), null)
})

test('external and root references are left to the existing Markdown renderer', () => {
  assert.equal(isRelativeMarkdownImageReference('https://example.com/a.png'), false)
  assert.equal(isRelativeMarkdownImageReference('data:image/png;base64,abc'), false)
  assert.equal(isRelativeMarkdownImageReference('/assets/a.png'), false)
  assert.equal(isRelativeMarkdownImageReference('./assets/a.png'), true)
})

test('storage asset URLs encode each path segment', () => {
  assert.equal(
    buildStorageAssetURL(49, 50006, 'pampa0629/gischain/main/assets/图 1.png'),
    '/api/v1/manager/storage-assets/49/items/50006/pampa0629/gischain/main/assets/%E5%9B%BE%201.png'
  )
})

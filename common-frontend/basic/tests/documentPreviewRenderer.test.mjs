import test from 'node:test'
import assert from 'node:assert/strict'
import { resolveDocumentPreviewRenderer } from '../src/utils/documentPreviewRenderer.mjs'

test('uses explicit frontend renderer before format fallbacks', () => {
  assert.equal(resolveDocumentPreviewRenderer({
    frontend_renderer: 'pdf',
    object: { format: 'markdown', content: { kind: 'markdown' } }
  }), 'pdf')
})

test('maps Knowledge document formats to shared renderers', () => {
  assert.equal(resolveDocumentPreviewRenderer({ object: { content: { kind: 'markdown' } } }), 'markdown')
  assert.equal(resolveDocumentPreviewRenderer({ object: { format: 'pdf' } }), 'pdf')
  assert.equal(resolveDocumentPreviewRenderer({ format: 'text' }), 'text')
})

test('fails closed for unknown materials', () => {
  assert.equal(resolveDocumentPreviewRenderer({ object: { content: { kind: 'raw_binary' } } }), 'unsupported')
})

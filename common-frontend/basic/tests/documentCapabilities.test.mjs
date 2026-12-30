import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'
import {
  documentCapabilityFacts,
  isRecognizedDocument,
  isSearchableDocument
} from '../src/utils/documentCapabilities.mjs'

const basicIndex = readFileSync(resolve(dirname(fileURLToPath(import.meta.url)), '../src/index.js'), 'utf8')

const extracted = format => ({
  metadata: {
    data_type: 'document',
    layout: 'single',
    format,
    capabilities: {
      extraction: {
        status: 'completed',
        extractor_available: true,
        text_extracted: true,
        text_truncated: false
      }
    }
  }
})

test('uses canonical Meta facts and Common extraction facts', () => {
  const facts = documentCapabilityFacts(extracted('DOCX'))
  assert.deepEqual(facts, {
    format: 'docx',
    dataType: 'document',
    layout: 'single',
    recognized: true,
    extracted: true,
    truncated: false,
    searchable: true
  })
  assert.equal(isRecognizedDocument(extracted('docx')), true)
  assert.equal(isSearchableDocument(extracted('docx')), true)
})

test('exports document capability facts from the shared basic entrypoint', () => {
  assert.match(basicIndex, /export \* from ['"]\.\/utils\/documentCapabilities\.mjs['"]/)
})

test('fails closed when format facts or extraction are incomplete', () => {
  assert.equal(isRecognizedDocument({ metadata: { format: 'pdf', layout: 'single' } }), false)
  assert.equal(isSearchableDocument({ metadata: { data_type: 'document', layout: 'single', format: 'pdf' } }), false)
  assert.equal(isSearchableDocument({ metadata: { ...extracted('docx').metadata, capabilities: { extraction: { status: 'unsupported' } } } }), false)
})

test('rejects truncated extraction and allows a separately proven reader contract', () => {
  const truncated = extracted('docx')
  truncated.metadata.capabilities.extraction.text_truncated = true
  assert.equal(isSearchableDocument(truncated), false)
  assert.equal(isSearchableDocument({ metadata: { data_type: 'document', layout: 'single', format: 'pdf' } }, {
    readerCapability: facts => facts.format === 'pdf'
  }), true)
  assert.equal(isSearchableDocument({ metadata: { data_type: 'document', layout: 'single', format: 'pdf' } }, {
    readerCapability: () => false
  }), false)
})


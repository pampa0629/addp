import { isSearchableDocument } from '../../../common-frontend/basic/src/utils/documentCapabilities.mjs'

// This is the Knowledge parser/ingest contract, not a second format registry.
// Meta remains the only authority for data_type, layout and canonical format.
const knowledgeReaderFormats = new Set(['pdf', 'text', 'markdown'])

export function isKnowledgeDocument(node, { locator } = {}) {
  if (!['object', 'file'].includes(locator?.type)) return false
  return isSearchableDocument(node, {
    readerCapability: facts => knowledgeReaderFormats.has(facts.format)
  })
}

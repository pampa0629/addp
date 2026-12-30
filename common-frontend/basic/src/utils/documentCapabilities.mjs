/**
 * Shared document capability facts projected by Meta/Common.
 *
 * The resource tree deliberately carries canonical item facts and extraction
 * facts. Consumers must use those facts instead of inferring a document from
 * a filename, MIME value, or a private extension table. A module that has an
 * additional reader (for example an external PDF reader) may supply its
 * readerCapability callback. That callback is the only place where the
 * external reader contract is joined to the shared facts.
 */

const normalize = value => String(value ?? '').trim().toLowerCase()

const objectOrEmpty = value => value && typeof value === 'object' && !Array.isArray(value)
  ? value
  : {}

/**
 * Normalize a resource-tree node's canonical document and extraction facts.
 *
 * `metadata` is accepted directly as well as a full tree node. Meta currently
 * projects item facts at the top level of `metadata` and keeps extraction
 * facts under `metadata.capabilities.extraction`. The nested `item` form is
 * accepted for callers using a raw Meta item projection.
 */
export function documentCapabilityFacts(source) {
  const node = objectOrEmpty(source)
  const metadata = objectOrEmpty(node.metadata || node)
  const item = objectOrEmpty(metadata.item)
  const capabilities = objectOrEmpty(metadata.capabilities || item.capabilities)
  const extraction = objectOrEmpty(capabilities.extraction)
  const format = normalize(metadata.format || item.format)
  const dataType = normalize(metadata.data_type || item.data_type)
  const layout = normalize(metadata.layout || item.layout)
  const recognized = dataType === 'document' && layout === 'single' && Boolean(format)
  const extracted = extraction.status === 'completed' &&
    extraction.extractor_available === true &&
    extraction.text_extracted === true
  const truncated = extraction.text_truncated === true
  return Object.freeze({
    format,
    dataType,
    layout,
    recognized,
    extracted,
    truncated,
    searchable: recognized && extracted && !truncated
  })
}

/**
 * Whether the canonical Meta facts identify a single document.
 *
 * This intentionally does not claim that the document is readable or
 * searchable. A document identity and an executable reader are separate
 * capabilities.
 */
export function isRecognizedDocument(source) {
  return documentCapabilityFacts(source).recognized
}

/**
 * Whether a document has a complete searchable-text capability.
 *
 * `readerCapability` is optional for module-owned readers that are not part of
 * Meta's extraction projection. It receives the normalized facts and must
 * return true only when that reader can parse and index the canonical format.
 * Without it, the shared Common/Meta extraction result is authoritative.
 */
export function isSearchableDocument(source, { readerCapability } = {}) {
  const facts = documentCapabilityFacts(source)
  if (!facts.recognized || facts.truncated) return false
  if (typeof readerCapability === 'function') {
    return readerCapability(facts) === true
  }
  return facts.searchable
}


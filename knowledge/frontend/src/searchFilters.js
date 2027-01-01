const SEARCH_FORMATS = new Set(['pdf', 'text', 'markdown'])

export function buildSearchPayload(query, { format = '', status = '', directory = '' } = {}) {
  const value = String(query ?? '').trim()
  if (!value) throw new Error('empty_search_query')
  const payload = { query: value }
  if (format) {
    if (!SEARCH_FORMATS.has(format)) throw new Error('invalid_search_format')
    payload.format = format
  }
  if (status) {
    if (status !== 'active') throw new Error('invalid_search_status')
    payload.status = status
  }
  if (directory !== '' && directory != null) {
    const value = Number(directory)
    if (!Number.isSafeInteger(value) || value <= 0) throw new Error('invalid_search_directory')
    payload.directory = value
  }
  return payload
}

// A stale page identifies no particular document. Earlier pages may still
// contain that document, so keep only the hits verified in this response.
export function mergeSearchHits(previous, result) {
  const current = Array.isArray(result?.data) ? result.data : []
  return result?.page?.stale_index ? current : previous.concat(current)
}

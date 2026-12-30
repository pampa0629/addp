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

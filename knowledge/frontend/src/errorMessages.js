export function knowledgeActionMessage(error) {
  const code = error?.response?.data?.error_code
  if (code === 'source_authorization_required') return 'sourceAuthorizationRequired'
  if (code === 'source_version_changed') return 'sourceVersionChanged'
  if (code === 'source_unavailable') return 'sourceUnavailable'
  const status = error?.response?.status
  if (status === 403) return 'denied'
  if (status === 409) return 'conflict'
  if (status === 410) return 'searchExpired'
  return 'error'
}

export function invalidatesSearchResults(error) {
  return [401, 403, 409, 410].includes(error?.response?.status)
}

export function searchErrorMessage(error, citation = false) {
  const status = error?.response?.status
  // PDF citation failures arrive as a Blob, without a parsed error_code.
  if (status === 409) return citation || error?.response?.data?.error_code === 'source_version_changed'
    ? 'sourceVersionChanged' : 'searchChanged'
  if (status === 410) return 'searchExpired'
  // A collection denial does not identify a file. Never use the selected
  // document as the target for a request covering another search result.
  const message = knowledgeActionMessage(error)
  return message === 'sourceAuthorizationRequired' ? 'searchSourceDenied' : message
}

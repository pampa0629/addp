export function knowledgeActionMessage(error) {
  const code = error?.response?.data?.error_code
  if (code === 'source_authorization_required') return 'sourceAuthorizationRequired'
  if (code === 'source_unavailable') return 'sourceUnavailable'
  const status = error?.response?.status
  if (status === 403) return 'denied'
  if (status === 409) return 'conflict'
  if (status === 410) return 'searchExpired'
  return 'error'
}

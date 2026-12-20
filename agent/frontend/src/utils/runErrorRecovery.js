const RETRYABLE_ERROR_CODES = new Set([
  'client_disconnected',
  'inference_upstream_unavailable'
])

const NEW_REQUEST_ERROR_CODES = new Set([
  'manager_search_isolated',
  'platform_condition_unsatisfied',
  'owner_api_unavailable',
  'owner_api_error',
  'invalid_owner_response'
])

export function runErrorRecoveryAction(code) {
  if (RETRYABLE_ERROR_CODES.has(code)) return 'retry'
  if (NEW_REQUEST_ERROR_CODES.has(code)) return 'new_request'
  return 'inspect'
}

export function canRetryRunError(code) {
  return runErrorRecoveryAction(code) === 'retry'
}

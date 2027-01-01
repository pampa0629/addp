import { parseLocatorSafe } from '../../../common-frontend/basic/src/types/resourceLocator.js'

export const SOURCE_READ_AUTHORIZATION_ERROR = 'source_authorization_required'
export const SOURCE_UNAVAILABLE_ERROR = 'source_unavailable'

/**
 * Build the narrow System request payload from a canonical Meta locator.
 * A node or directory locator is rejected. The request never contains source
 * bytes or credentials and cannot be used as a read grant.
 */
export function buildSourceReadRequestPayload({ locator, library, purpose = 'knowledge.read', reason }) {
  const parsed = parseLocatorSafe(locator)
  const libraryId = String(library ?? '').trim()
  const requestReason = String(reason ?? '').trim()
  if (!['file', 'object'].includes(parsed.type) || !parsed.engineId || !parsed.itemId || !libraryId || !requestReason) {
    return null
  }
  return {
    engine_id: String(parsed.engineId),
    item_id: String(parsed.itemId),
    locator,
    library_id: libraryId,
    purpose: String(purpose).trim() || 'knowledge.read',
    reason: requestReason
  }
}

function errorCodeFromPayload(payload) {
  if (payload && typeof payload === 'object' && typeof payload.error_code === 'string') {
    return payload.error_code
  }
  let bytes = null
  if (payload instanceof ArrayBuffer) bytes = new Uint8Array(payload)
  else if (ArrayBuffer.isView(payload)) bytes = new Uint8Array(payload.buffer, payload.byteOffset, payload.byteLength)
  if (!bytes) return ''
  try {
    const decoded = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes))
    return typeof decoded?.error_code === 'string' ? decoded.error_code : ''
  } catch {
    return ''
  }
}

export function sourceReadAuthorizationRequired(error) {
  if (errorCodeFromPayload(error?.response?.data) === SOURCE_READ_AUTHORIZATION_ERROR) return true
  // System's source-stream endpoint is the narrow origin for this classifier.
  // Some gateways preserve the status but omit the structured error body. A
  // bare 403 there still means the current principal lacks source-read access,
  // so keep the permission-request path available instead of showing a generic
  // preview failure.
  return error?.response?.status === 403
}

export function sourceUnavailable(error) {
  return errorCodeFromPayload(error?.response?.data) === SOURCE_UNAVAILABLE_ERROR
}

export function sourcePreviewError(error) {
  if (error?.response?.status === 409) return 'sourceConflict'
  if (sourceReadAuthorizationRequired(error)) return 'sourceAuthorizationRequired'
  if (sourceUnavailable(error)) return 'sourceUnavailable'
  return 'previewFailed'
}

export function sourceReadRequestStatusLabel(status) {
  const normalized = String(status ?? '').trim().toLowerCase()
  return ['pending', 'approved', 'rejected', 'expired', 'cancelled', 'unavailable'].includes(normalized)
    ? normalized
    : 'unknown'
}

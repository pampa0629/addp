import { parseLocatorSafe } from '../../../common-frontend/basic/src/types/resourceLocator.js'

export const SOURCE_READ_AUTHORIZATION_ERROR = 'source_authorization_required'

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

export function sourceReadAuthorizationRequired(error) {
  return error?.response?.data?.error_code === SOURCE_READ_AUTHORIZATION_ERROR
}

export function sourceReadRequestStatusLabel(status) {
  const normalized = String(status ?? '').trim().toLowerCase()
  return ['pending', 'approved', 'rejected', 'expired', 'cancelled', 'unavailable'].includes(normalized)
    ? normalized
    : 'unknown'
}

import { parseLocator } from '../../../common-frontend/basic/src/types/resourceLocator.js'

export function documentPath(library, locator) {
  const { type, engineId, itemId, nodeId } = parseLocator(locator)
  const url = new URL(locator)
  if (url.pathname.split('/')[1] !== String(engineId) ||
      url.searchParams.getAll('item_id').length !== 1 || url.searchParams.get('item_id') !== String(itemId) ||
      typeof library !== 'string' || !/^[1-9]\d*$/.test(library) || !['object', 'file'].includes(type) || nodeId ||
      ![engineId, itemId].every(id => Number.isSafeInteger(id) && id > 0)) {
    throw new Error('invalid_document_identity')
  }
  return documentPathFromIds(library, engineId, itemId)
}

export function documentPathFromIds(library, engineId, itemId) {
  if (typeof library !== 'string' || !/^[1-9]\d*$/.test(library) ||
      ![engineId, itemId].every(id => Number.isSafeInteger(id) && id > 0)) {
    throw new Error('invalid_document_identity')
  }
  return `/${library}/engines/${engineId}/items/${itemId}`
}

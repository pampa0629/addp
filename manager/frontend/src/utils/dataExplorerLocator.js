import { buildLocator, getResourceItemByCatalogPath, parseLocator } from '@addp/common-frontend'

// Execution lineage may carry a durable business path before the asynchronous
// Meta scan has returned its DataItem ID. Resolve that path through Meta using
// the current user's catalog visibility, then canonicalize the locator for the
// resource-tree identity contract.
export async function resolveLocatorIdentity(locator, lookup = getResourceItemByCatalogPath) {
  const parsed = parseLocator(locator)
  if (parsed.itemId || parsed.nodeId || !parsed.engineId || parsed.path.length === 0) return locator

  const item = await lookup('/api/v1/meta', {
    engine_id: parsed.engineId,
    catalog_path: parsed.path.join('/')
  })
  const itemID = Number(item?.id || 0)
  if (!Number.isInteger(itemID) || itemID <= 0 || Number(item?.engine_id || 0) !== parsed.engineId) return locator

  const itemType = String(item?.item_type || '').trim().toLowerCase()
  if (itemType && itemType !== String(parsed.type || '').trim().toLowerCase()) return locator

  return buildLocator({ ...parsed, nodeId: undefined, itemId: itemID })
}

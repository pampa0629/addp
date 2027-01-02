import { resolveCanonicalTabRouteState } from '@common-ui/utils/recoverableRouteState'

export const DATA_EXPLORER_DEFAULT_TAB = 'preview'
export const DATA_EXPLORER_TABS = new Set(['preview', 'profile', 'attributes', 'lineage', 'history'])
export const DATA_EXPLORER_PREVIEW_MODES = new Set(['embedded'])

const queryValue = value => {
  const firstValue = Array.isArray(value) ? value[0] : value
  return firstValue == null ? '' : String(firstValue).trim()
}

const repairNestedLocatorIdentity = (locator, routeQuery = {}) => {
  if (!locator || /[?&](?:item_id|node_id)=\d+/.test(locator)) return locator
  const itemID = queryValue(routeQuery.item_id)
  const nodeID = queryValue(routeQuery.node_id)
  const identity = itemID ? `item_id=${encodeURIComponent(itemID)}` :
    nodeID ? `node_id=${encodeURIComponent(nodeID)}` : ''
  if (!identity || !locator.includes('?')) return locator
  return `${locator}&${identity}`
}

export function normalizeDataExplorerTab(tab) {
  const normalized = String(tab || '').trim().toLowerCase()
  return DATA_EXPLORER_TABS.has(normalized) ? normalized : DATA_EXPLORER_DEFAULT_TAB
}

export function buildDataExplorerQuery(locator, tab = DATA_EXPLORER_DEFAULT_TAB, preview = '') {
  const normalizedLocator = String(locator || '').trim()
  const normalizedTab = normalizeDataExplorerTab(tab)
  const normalizedPreview = DATA_EXPLORER_PREVIEW_MODES.has(String(preview || '').trim().toLowerCase())
    ? String(preview).trim().toLowerCase()
    : ''
  return {
    locator: normalizedLocator || undefined,
    tab: normalizedLocator && normalizedTab !== DATA_EXPLORER_DEFAULT_TAB ? normalizedTab : undefined,
    ...(normalizedLocator && normalizedPreview ? { preview: normalizedPreview } : {})
  }
}

export function resolveDataExplorerRouteState(routeQuery = {}) {
  const locator = repairNestedLocatorIdentity(queryValue(routeQuery.locator), routeQuery)
  const rawTab = queryValue(routeQuery.tab)
  const normalizedTab = rawTab.toLowerCase()
  const rawPreview = queryValue(routeQuery.preview).toLowerCase()
  const preview = DATA_EXPLORER_PREVIEW_MODES.has(rawPreview) ? rawPreview : ''
  const normalizedRouteQuery = { ...routeQuery }
  if (normalizedTab) normalizedRouteQuery.tab = normalizedTab
  else delete normalizedRouteQuery.tab
  if (locator && preview) normalizedRouteQuery.preview = preview
  else delete normalizedRouteQuery.preview
  const routeState = resolveCanonicalTabRouteState({
    allowedTabs: locator ? [...DATA_EXPLORER_TABS] : [DATA_EXPLORER_DEFAULT_TAB],
    defaultTab: DATA_EXPLORER_DEFAULT_TAB,
    routeQuery: normalizedRouteQuery,
    preservedQuery: locator ? { locator, ...(preview ? { preview } : {}) } : {}
  })

  return {
    ...routeState,
    locator,
    ...(preview ? { preview } : {}),
    changed: routeState.changed || Array.isArray(routeQuery.tab) || rawTab !== normalizedTab ||
      Array.isArray(routeQuery.preview) || rawPreview !== preview
  }
}

export function buildCatalogEntryConsoleRoute(entryId) {
  const normalizedEntryId = String(entryId || '').trim()
  return normalizedEntryId
    ? `/catalog/entries/${encodeURIComponent(normalizedEntryId)}`
    : '/catalog/entries'
}

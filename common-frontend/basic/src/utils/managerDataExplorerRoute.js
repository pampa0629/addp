export function buildManagerDataExplorerRoute(locator, options = {}) {
  const normalizedLocator = String(locator || '').trim()
  if (!normalizedLocator) return '/manager/data-explorer'

  const query = new URLSearchParams({ locator: normalizedLocator })
  if (options.preview === 'embedded') query.set('preview', 'embedded')
  return `/manager/data-explorer?${query.toString()}`
}

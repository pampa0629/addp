export function parseEngineCapabilities(engineOrCapabilities) {
  const raw = engineOrCapabilities?.capabilities ?? engineOrCapabilities
  if (!raw) return null
  if (typeof raw === 'object' && !Array.isArray(raw)) return raw
  if (typeof raw !== 'string') return null
  try {
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : null
  } catch {
    return null
  }
}

export function engineCapabilityFamily(engine) {
  return String(parseEngineCapabilities(engine)?.engine_family || '').trim().toLowerCase()
}

export function hasDeclaredStorageCapability(engine) {
  const storage = parseEngineCapabilities(engine)?.storage
  return Boolean(storage && typeof storage === 'object' && !Array.isArray(storage))
}

// Catalog-backed scanning requires the same native facts as System selectors.
export function hasLiveEngineCatalogCapability(engine) {
  const storage = parseEngineCapabilities(engine)?.storage
  const model = storage?.catalog_model
  return Boolean(model && typeof model === 'object' && !Array.isArray(model) &&
    storage?.catalog?.supported === true && storage.catalog.real_time === true)
}

export function isNativeTableStorageEngine(engine) {
  return hasDeclaredStorageCapability(engine) && engineCapabilityFamily(engine) === 'tabular'
}

export function isContentStorageEngine(engine) {
  return hasDeclaredStorageCapability(engine) && ['file', 'object'].includes(engineCapabilityFamily(engine))
}

// Document association needs a visible catalog and a whole-content stream.
// Keep this decision on the shared capability contract so consumers do not
// maintain a separate engine-type allowlist.
export function isDocumentReadableStorageEngine(engine) {
  const capabilities = parseEngineCapabilities(engine)
  const storage = capabilities?.storage
  const semantics = Array.isArray(storage?.semantics)
    ? storage.semantics.map(value => String(value || '').trim().toLowerCase())
    : []
  return isContentStorageEngine(engine) &&
    hasLiveEngineCatalogCapability(engine) &&
    storage?.store?.stream_read === true &&
    semantics.includes('stream_read')
}

export function supportsQueryLanguage(engine, language) {
  const query = parseEngineCapabilities(engine)?.compute?.query
  const normalizedLanguage = String(language || '').trim().toLowerCase()
  return query?.supported === true && (query.languages || [])
    .some(value => String(value || '').trim().toLowerCase() === normalizedLanguage)
}

export function queryFederationCapability(engine) {
  const federation = parseEngineCapabilities(engine)?.compute?.query?.federation
  if (federation?.supported !== true) return null
  return {
    sourceEngineTypes: new Set((federation.source_engine_types || [])
      .map(value => String(value || '').trim().toLowerCase())
      .filter(Boolean)),
    objectFormats: new Set((federation.object_formats || [])
      .map(value => String(value || '').trim().toLowerCase())
      .filter(Boolean))
  }
}

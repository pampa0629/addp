import assert from 'node:assert/strict'
import test from 'node:test'

import {
  engineCapabilityFamily,
  hasDeclaredStorageCapability,
  hasLiveEngineCatalogCapability,
  isDocumentReadableStorageEngine,
  isContentStorageEngine,
  isNativeTableStorageEngine,
  parseEngineCapabilities,
  queryFederationCapability,
  supportsQueryLanguage
} from '../src/utils/engineCapabilities.mjs'

const openGauss = {
  engine_type: 'opengauss',
  capabilities: JSON.stringify({
    schema_version: 'engine.capabilities/v1',
    engine_type: 'opengauss',
    engine_family: 'tabular',
    storage: { catalog: { supported: true }, store: { table_read_session: true } },
    compute: { query: { supported: true, languages: ['sql'] } }
  })
}

test('engine classification uses structured capabilities instead of engine type names', () => {
  assert.equal(engineCapabilityFamily(openGauss), 'tabular')
  assert.equal(hasDeclaredStorageCapability(openGauss), true)
  assert.equal(isNativeTableStorageEngine(openGauss), true)
  assert.equal(isContentStorageEngine(openGauss), false)
  assert.equal(supportsQueryLanguage(openGauss, 'SQL'), true)
  assert.equal(isNativeTableStorageEngine({ engine_type: 'postgresql' }), false)
})

test('federation source compatibility is read from the runtime contract', () => {
  const runtime = {
    capabilities: {
      compute: {
        query: {
          federation: {
            supported: true,
            source_engine_types: ['opengauss', 'minio'],
            object_formats: ['parquet']
          }
        }
      }
    }
  }
  const federation = queryFederationCapability(runtime)
  assert.equal(federation.sourceEngineTypes.has('opengauss'), true)
  assert.equal(federation.objectFormats.has('parquet'), true)
  assert.equal(parseEngineCapabilities('{invalid'), null)
})


test('metadata scanning follows native catalog capability rather than engine names or registration groups', () => {
  const capabilities = { storage: { catalog_model: {}, catalog: { supported: true, real_time: true } } }
  assert.equal(hasLiveEngineCatalogCapability({ engine_type: 'unknown_vendor', registration_group: 'compute', capabilities }), true)
  assert.equal(hasLiveEngineCatalogCapability({ engine_type: 'postgresql', registration_group: 'tabular', capabilities: { compute: {} } }), false)
  for (const storage of [null, {}, { catalog_model: {}, catalog: { supported: true } }, { catalog_model: {}, catalog: { supported: false, real_time: true } }]) {
    assert.equal(hasLiveEngineCatalogCapability({ capabilities: { storage } }), false)
  }
})

test('document-readable storage follows catalog, stream, and semantics capabilities', () => {
  const objectStorage = {
    engine_type: 'rustfs',
    capabilities: {
      schema_version: 'engine.capabilities/v1',
      engine_family: 'object',
      storage: {
        catalog_model: { path_version: 'catalog.path/v1', root_term: 'bucket' },
        catalog: { supported: true, real_time: true },
        store: { stream_read: true },
        semantics: ['bucket', 'object', 'stream_read']
      }
    }
  }
  assert.equal(isDocumentReadableStorageEngine(objectStorage), true)
  assert.equal(isDocumentReadableStorageEngine({
    engine_type: 'vendor_specific_object_store',
    capabilities: objectStorage.capabilities
  }), true)
  assert.equal(isDocumentReadableStorageEngine({
    engine_type: 'vendor_specific_file_store',
    capabilities: {
      ...objectStorage.capabilities,
      engine_family: 'file',
      storage: {
        ...objectStorage.capabilities.storage,
        catalog_model: { path_version: 'catalog.path/v1', root_term: 'root' },
        semantics: ['root', 'directory', 'file', 'stream_read']
      }
    }
  }), true)
  assert.equal(isDocumentReadableStorageEngine({ ...objectStorage, engine_type: 'postgresql', capabilities: {
    ...objectStorage.capabilities, engine_family: 'tabular'
  } }), false)
  for (const storage of [
    { ...objectStorage.capabilities.storage, store: { stream_read: false } },
    { ...objectStorage.capabilities.storage, semantics: ['bucket', 'object'] },
    { ...objectStorage.capabilities.storage, catalog: { supported: true, real_time: false } }
  ]) {
    assert.equal(isDocumentReadableStorageEngine({ ...objectStorage, capabilities: {
      ...objectStorage.capabilities, storage
    } }), false)
  }
})

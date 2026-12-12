import { parseEngineCapabilities } from '../../../../common-frontend/basic/src/utils/engineCapabilities.mjs'
import { buildLocator } from '../../../../common-frontend/basic/src/types/resourceLocator.js'

export function getResourceBinding(parameter) {
  return parameter?.ui_config?.resource_binding || null
}

export function isTargetResourceBinding(parameter) {
  return getResourceBinding(parameter)?.mode === 'target'
}

export function isResourceFormatSupported(parameter, node) {
  const nodeType = String(node?.type || '').toLowerCase()
  if (!['file', 'object'].includes(nodeType)) return true
  const formats = (parameter?.ui_config?.file_formats || []).map(value => String(value).toLowerCase())
  if (formats.length === 0) return true
  const explicitFormat = String(node?.metadata?.format || '').toLowerCase().replace(/^\./, '')
  if (explicitFormat) return formats.includes(explicitFormat)
  const label = String(node?.label || node?.name || '')
  const extension = label.includes('.') ? label.split('.').pop().toLowerCase() : ''
  return extension ? formats.includes(extension) : false
}

export function isResourceDataTypeSupported(parameter, node) {
  const nodeType = String(node?.type || '').toLowerCase()
  if (['engine', 'schema', 'database', 'bucket', 'directory', 'dir', 'prefix', 'root', 'service', 'server'].includes(nodeType)) return true
  const dataTypes = (parameter?.ui_config?.data_types || []).map(value => String(value).toLowerCase())
  if (dataTypes.length === 0) return true
  const dataType = String(node?.data_type || node?.metadata?.data_type || node?.attributes?.data_type || '').toLowerCase()
  return dataType ? dataTypes.includes(dataType) : false
}

export function resourceBindingTargetExtension(parameter) {
  return String(parameter?.ui_config?.target_name_extension || '')
}

export function resourceBindingTargetNameKind(parameter) {
  return String(parameter?.ui_config?.target_name_kind || 'file')
}

export function resourceBindingNameParam(parameter) {
  return getResourceBinding(parameter)?.name_param || ''
}

export function resourceBindingGeometryColumnParam(parameter) {
  return getResourceBinding(parameter)?.geometry_column_param || ''
}

export function resourceBindingInitialLocator(parameter, formData) {
  const binding = getResourceBinding(parameter)
  if (!binding) return ''
  const paramName = binding.mode === 'target' ? binding.parent_locator_param : binding.locator_param
  return paramName ? (formData[paramName] || '') : ''
}

export function applyResourceBindingSelection(parameter, formData, locator, resourceType) {
  const binding = getResourceBinding(parameter)
  if (!binding) return { ...formData }

  const next = { ...formData }
  const locatorParam = binding.mode === 'target' ? binding.parent_locator_param : binding.locator_param
  if (locatorParam) next[locatorParam] = locator || null

  if (binding.type_param) {
    next[binding.type_param] = binding.type_values?.[String(resourceType || '').toLowerCase()] || null
  }
  if (binding.mode === 'target' && binding.name_param && next[binding.name_param] == null) {
    next[binding.name_param] = ''
  }
  for (const [name, value] of Object.entries(binding.default_params || {})) {
    if (next[name] === undefined || next[name] === null || next[name] === '') next[name] = value
  }
  return next
}

export function clearResourceBindingSelection(parameter, formData) {
  const binding = getResourceBinding(parameter)
  if (!binding) return { ...formData }

  const next = { ...formData }
  for (const name of [binding.locator_param, binding.parent_locator_param, binding.name_param, binding.type_param, binding.geometry_column_param]) {
    if (name) next[name] = null
  }
  return next
}

export function missingResourceBindingParams(parameters, formData) {
  const missing = []
  for (const parameter of parameters || []) {
    const binding = getResourceBinding(parameter)
    if (!binding) continue
    const locatorParam = binding.mode === 'target' ? binding.parent_locator_param : binding.locator_param
    if (locatorParam && !formData[locatorParam]) missing.push(locatorParam)
    if (binding.mode === 'target' && binding.name_param && !formData[binding.name_param]) missing.push(binding.name_param)
  }
  return [...new Set(missing)]
}

export function collectResourceBindingParams(parameters, formData) {
  const result = {}
  for (const parameter of parameters || []) {
    const binding = getResourceBinding(parameter)
    if (!binding) continue
    for (const name of [binding.locator_param, binding.parent_locator_param, binding.name_param, binding.type_param, binding.geometry_column_param]) {
      if (name && formData[name] !== undefined && formData[name] !== null && formData[name] !== '') {
        result[name] = formData[name]
      }
    }
  }
  return result
}

export function isResourceEngineSupported(parameter, engine) {
  const engineTypes = parameter?.ui_config?.engine_types
  if (Array.isArray(engineTypes) && !engineTypes.includes(engine?.engine_type)) return false
  const operation = parameter?.ui_config?.storage_operation
  if (!operation) return true
  const store = parseEngineCapabilities(engine)?.storage?.store
  if (operation === 'read') return store?.stream_read === true || store?.batch_read === true || store?.table_read_session === true || store?.record_read_session === true
  if (operation === 'write') return store?.stream_write === true || store?.batch_write === true || store?.table_write_session === true
  return false
}

export function createDirectoryChoices(response, now) {
  if (!Array.isArray(response)) throw new TypeError('Invalid create directories')
  return response.flatMap(entry => {
    const { engine_id, engine_name, catalog_path, expires_at } = entry || {}
    const segments = catalog_path?.segments
    const expiry = Date.parse(expires_at)
    if (catalog_path?.version !== 'catalog.path/v1' || catalog_path.engine_id !== engine_id ||
      !Number.isSafeInteger(engine_id) || engine_id <= 0 || typeof engine_name !== 'string' || !engine_name ||
      !Array.isArray(segments) || segments.length < 2 || segments[0]?.term !== 'root' ||
      !Number.isFinite(expiry) || expiry <= now) return []
    const directories = segments.slice(1)
    if (!directories.every(segment => segment?.term === 'directory' && segment.kind === 'directory' &&
      typeof segment.name === 'string' && segment.name && !['.', '..'].includes(segment.name) &&
      !segment.name.includes('/') && !segment.name.includes('\\') && !segment.name.includes('\0'))) return []
    const path = directories.map(segment => segment.name)
    return [{
      locator: buildLocator({ engineId: engine_id, type: 'directory', path }),
      label: engine_name + ' / ' + path.join('/')
    }]
  })
}

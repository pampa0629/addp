import { serializeEngineCatalogTarget, approvedBoundaryFields, safePickerEngineID } from '@common-ui'
import { approvalPathLabel, isGrantNodePath } from './engineApprovalCatalog'

function decimal(value) {
  if (typeof value === 'number' && !Number.isSafeInteger(value)) throw new Error('invalidGrant')
  const result = String(value)
  if (!/^[1-9]\d{0,18}$/.test(result) || BigInt(result) > 9223372036854775807n) throw new Error('invalidGrant')
  return result
}

// Keep the original metadata identity when issuing metadata_read.
export function independentGrantBinding(observed, engineType, action) {
  const { binding, readBinding } = observed
  if (action !== 'read' || !readBinding) return binding
  if (engineType === 'kafka' && readBinding.native_target?.segments?.at(-1)?.term === 'topic') return readBinding
  if (engineType === 'redis' && readBinding.native_target?.segments?.at(-1)?.term === 'keyspace') return readBinding
  if (engineType === 'elasticsearch' && readBinding.native_target?.segments?.at(-1)?.term === 'index') return readBinding
  if (['hdfs', 'ftp'].includes(engineType) && readBinding.file_composition) return readBinding
  if (engineType === 'minio' && readBinding.scope) return readBinding
  return binding
}

// Only a validated content binding can enable read. System repeats admission on issue.
export function grantReadLimit(binding, engineType) {
  const metadata = binding?.metadata_target
  const composition = binding?.file_composition
  if ((composition || metadata)?.format === 'gim') {
    const term = (composition?.refs?.[0]?.target || metadata?.target)?.segments?.at(-1)?.term
    if (!(engineType === 'nfs' && term === 'file') && !(engineType === 'minio' && term === 'object')) return 'noContent'
  }
  if (engineType === 'ftp' && (composition || metadata)) {
    const model = composition
      ? composition.refs.some(ref => ref.primary && ['model', 'manifest'].includes(ref.role))
      : metadata.data_type === 'model_3d'
    if (!model && !['csv', 'json', 'parquet', 'jpeg', 'geojson', 'tiff'].includes((composition || metadata).format)) return 'ftpUnsupported'
  }
  if (!metadata) return ''
  if (!['file', 'object'].includes(metadata.target.segments.at(-1).term)) return 'noContent'
  if (engineType === 'minio' && ['geopackage', 'netcdf', 'kml', 'kmz'].includes(metadata.format)) return 'nfsOnly'
  if (metadata.layout === 'multi' || ['obj', 'gltf', '3ds', 'dae', 'tiff', 'envi', 'udb'].includes(metadata.format)) return 'checkCompanions'
  if (engineType === 'ftp' && ['csv', 'json', 'parquet'].includes(metadata.format)) return 'checkTable'
  if (metadata.format === 'glb') return 'checkGLB'
  if (['fbx', 'stl', 'ifc', 'gim', 'netcdf', 'grib', 'geopackage'].includes(metadata.format)) return 'checkFile'
  return 'noContent'
}

export function supportsDirectoryCreate(engineType, requirement) {
  return engineType === 'nfs' && requirement.node_recursive === false && requirement.catalog_path?.segments?.at(-1)?.kind === 'directory'
}

const rowActions = ['insert', 'update', 'delete', 'overwrite']
const structureActions = ['alter_schema', 'drop']

export function tableGrantActions(engineType, requirement, choices) {
  const path = requirement.catalog_path
  const parts = path?.segments
  const parent = typeof requirement.node_recursive === 'boolean'
  if (!['mysql', 'postgresql'].includes(engineType) || requirement.metadata_only ||
      requirement.binding?.metadata_target || requirement.binding?.scope || requirement.binding?.file_composition ||
      parts?.[0]?.term !== 'server' || (parent ? !isGrantNodePath(path, requirement.engine_id) || parts.length > 2
        : parts.length !== 3 || parts[2].term !== 'table' || parts[2].kind !== 'table') ||
      (parts.length > 1 && parts[1].term !== (engineType === 'mysql' ? 'database' : 'schema'))) return []
  return [
    ...(choices.includes('structure') && parent ? ['create'] : []),
    ...(choices.includes('write') ? rowActions : []),
    ...(choices.includes('structure') ? structureActions : [])
  ]
}

export function captureIndependentGrant(engineID, requirement, form, candidates, now = Date.now()) {
  const id = String(safePickerEngineID(engineID)), path = requirement?.catalog_path
  const leaf = path?.segments?.at(-1), node = typeof requirement?.node_recursive === 'boolean'
  if (String(requirement.engine_id) !== id || String(path?.engine_id) !== id ||
    !(node ? !requirement.binding && isGrantNodePath(path, id) : (requirement.binding?.metadata_target || requirement.binding?.scope ||
      (['table', 'collection', 'index', 'topic', 'keyspace', 'file', 'object'].includes(leaf?.term) && leaf.kind === leaf.term)))) throw new Error('invalidGrant')
  if (form.action !== 'metadata_read' && grantReadLimit(requirement.binding, requirement.engine_type)) throw new Error('invalidGrant')
  const candidate = candidates.find(row => row.id === form.recipientID)
  const reason = form.reason?.trim()
  const tableAction = tableGrantActions(requirement.engine_type, requirement, ['structure', 'write']).includes(form.action)
  if (tableAction) {
    if (node && !requirement.node_recursive) throw new Error('invalidGrant')
  } else if (form.action === 'create') {
    if (!supportsDirectoryCreate(requirement.engine_type, requirement) || form.recipientType !== 'user' || form.expiryMode !== 'at_time') throw new Error('invalidGrant')
  } else if (!['read', 'metadata_read'].includes(form.action)) throw new Error('invalidGrant')
  if (!['user', 'department', 'project_group'].includes(form.recipientType) || !candidate || !reason || Array.from(reason).length > 2000 ||
    !['at_time', 'until_revoked'].includes(form.expiryMode)) throw new Error('invalidGrant')
  let expiresAt = null
  if (form.expiryMode === 'at_time') {
    if (!(form.expiresAt instanceof Date) || !Number.isFinite(form.expiresAt.getTime()) || form.expiresAt.getTime() <= now) throw new Error('invalidGrant')
    expiresAt = form.expiresAt.toISOString()
  }
  const versionScope = requirement.engine_type === 'git' && form.action === 'read' ? form.versionScope ?? 'current' : undefined
  if (versionScope !== undefined && !['current', 'history'].includes(versionScope)) throw new Error('invalidGrant')
  const fields = { version_scope: versionScope, ...(node ? { node_recursive: requirement.node_recursive } : approvedBoundaryFields(path, requirement.binding)), request_id: crypto.randomUUID(), recipient_type: form.recipientType,
    recipient_id: decimal(candidate.id), action: form.action, ...(form.action === 'drop' ? { confirm_drop_grant: true } : {}), expiry_mode: form.expiryMode, expires_at: expiresAt, reason }
  const encoded = JSON.stringify(fields)
  return Object.freeze({ versionScope, action: fields.action, requestID: fields.request_id, payload: `${encoded.slice(0, -1)},"catalog_path":${serializeEngineCatalogTarget({ ...path, engine_id: id })}}`,
    targetLabel: approvalPathLabel(path) || requirement.engine_name || id, recipientLabel: candidate.name,
    recipientType: fields.recipient_type, recipientID: fields.recipient_id, expiresAt, expiryMode: form.expiryMode,
    nodeRecursive: node ? requirement.node_recursive : undefined, engineRoot: node && path.segments.length === 1, wholeScope: !!requirement.binding?.scope,
    compositionPaths: Object.freeze((requirement.binding?.file_composition?.refs || []).map(ref => ref.target.segments.filter(segment => segment.name).map(segment => segment.name).join(' / '))) })
}

import { gitStorageName } from './gitCatalogIdentity.mjs'

// The backend accepts a numeric int64 Engine ID inside the structured path.
// Serialize its canonical decimal spelling directly, never through Number.
export function serializeEngineCatalogTarget(target) {
  const id = target?.engine_id
  if (typeof id !== 'string' || !/^[1-9]\d{0,18}$/.test(id) || BigInt(id) > 9223372036854775807n ||
      typeof target.version !== 'string' || !target.version || !Array.isArray(target.segments) || !target.segments.length) {
    throw new Error('invalidEngineCatalogTarget')
  }
  return `{"engine_id":${id},"version":${JSON.stringify(target.version)},"segments":${JSON.stringify(target.segments)}}`
}

// Protocol validation only. Owner facts are always fetched by the caller;
// neither a browser candidate fingerprint nor a tree selection proves access.
export function approvedBoundaryFields(target, binding) {
  if (icebergPath(target) ? !validTableUUID(binding?.table_uuid) || !metadataPath(target) || !binding?.native_target : binding?.table_uuid !== undefined) throw new Error('invalidDataItemBoundary')
  if (binding?.metadata_target !== undefined) {
    const metadata = binding.metadata_target
    if (!/^[0-9a-f]{64}$/.test(binding.item_fingerprint || '') || !/^[0-9a-f]{64}$/.test(binding.boundary_hash || '') ||
      binding.scope !== undefined || binding.native_target !== undefined || binding.file_composition !== undefined || !metadataBoundary(metadata) || !samePath(metadata.target, target)) throw new Error('invalidDataItemBoundary')
    return { item_fingerprint: binding.item_fingerprint, expected_boundary_hash: binding.boundary_hash }
  }
  const file = ['file', 'object'].includes(target?.segments?.at(-1)?.term)
  const whole = binding?.scope?.format === 'native_dataset' || ['directory', 'bucket', 'prefix'].includes(target?.segments?.at(-1)?.term)
  const nativeObject = target?.segments?.at(-1)?.term === 'object' && binding?.native_target !== undefined
  const nativeFile = file && gitPath(target) && binding?.native_target !== undefined
  const composedFile = file && !nativeObject && !nativeFile
  const path = whole ? wholeScopeRoot(binding?.scope) : composedFile ? fileCompositionPrimary(binding?.file_composition) : binding?.native_target
  if (!/^[0-9a-f]{64}$/.test(binding?.item_fingerprint || '') || !/^[0-9a-f]{64}$/.test(binding?.boundary_hash || '') ||
      (whole ? binding?.native_target !== undefined || binding?.file_composition !== undefined : binding?.scope !== undefined || (composedFile ? binding?.native_target !== undefined : binding?.file_composition !== undefined)) ||
      (nativeObject && !modelPath(path)) || !samePath(path, target)) {
    throw new Error('invalidDataItemBoundary')
  }
  return { item_fingerprint: binding.item_fingerprint, expected_boundary_hash: binding.boundary_hash }
}

const boundaryError = () => { throw new Error('invalidDataItemBoundary') }
const icebergPath = path => path?.segments?.[0]?.term === 'server' && path?.segments?.[0]?.kind === 'server' && path?.segments?.[1]?.term === 'namespace'
const gitPath = path => {
  const segments = path?.segments
  if (!Array.isArray(segments) || segments.length < 5 || segments[0]?.term !== 'service' || segments[0]?.kind !== 'service' || segments[0]?.name !== '') return false
  const validName = (value, allowSlash = false) => typeof value === 'string' && value.length > 0 && value !== '.' && value !== '..' && value.isWellFormed() && !value.includes('\0') && (allowSlash ? !value.includes('\\') : !/[\\/]/.test(value))
  let index = 1
  while (segments[index]?.term === 'namespace' && segments[index]?.kind === 'namespace') {
    if (!validName(segments[index].name)) return false
    index++
  }
  if (index < 2 || segments[index]?.term !== 'repository' || segments[index]?.kind !== 'repository' || !validName(segments[index].name)) return false
  index++
  if (!['branch', 'tag', 'commit'].includes(segments[index]?.kind) || segments[index]?.term !== 'ref' || !validName(segments[index].name, true)) return false
  index++
  while (index < segments.length - 1) {
    if (segments[index]?.term !== 'directory' || segments[index]?.kind !== 'directory' || !validName(segments[index].name)) return false
    index++
  }
  const leaf = segments.at(-1)
  return leaf?.term === 'file' && leaf?.kind === 'file' && validName(leaf.name)
}
const validTableUUID = value => typeof value === 'string' && /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(value) && value !== '00000000-0000-0000-0000-000000000000'

// Match net/url.PathEscape, which escapes literal '/' inside a namespace.
function escapeCatalogSegment(name) {
  return Array.from(new TextEncoder().encode(name), byte => {
    const char = String.fromCharCode(byte)
    return /^[A-Za-z0-9$&+.\-:=@_~]$/.test(char) ? char : '%' + byte.toString(16).toUpperCase().padStart(2, '0')
  }).join('')
}
function metadataPath(path) {
  const id = typeof path?.engine_id === 'number' ? Number.isSafeInteger(path.engine_id) ? String(path.engine_id) : '' : path?.engine_id
  const git = gitPath(path)
  return path?.version === 'catalog.path/v1' && typeof id === 'string' && /^[1-9]\d{0,18}$/.test(id) && BigInt(id)<=9223372036854775807n &&
    Array.isArray(path.segments) && path.segments.length>=2 && path.segments.length<=64 &&
    (!icebergPath(path) || (path.segments[0]?.term === 'server' && path.segments.at(-1)?.term === 'table' &&
      path.segments.at(-1)?.kind === 'table' && path.segments.slice(1,-1).every(part => part?.term === 'namespace' && part.kind === 'namespace'))) &&
    path.segments.every((p,i) => p && Object.keys(p).sort().join(',')==='kind,name,term' && typeof p.name==='string' && !p.name.includes('\0') && p.name.isWellFormed() &&
      (i===0 ? ['server','service','root'].includes(p.term) && p.kind===p.term && p.name==='' : p.name.length>0 && new TextEncoder().encode(p.name).length<=4096 &&
        (i===path.segments.length-1 ? ['table','collection','graph','index','keyspace','topic','file','object','directory','bucket','prefix'].includes(p.term) && (p.kind===p.term || (p.term==='table' && ['view','materialized_view','external_table'].includes(p.kind))) :
        git ? (p.term === 'namespace' ? p.kind === 'namespace' : p.term === 'repository' ? p.kind === 'repository' : p.term === 'ref' ? ['branch', 'tag', 'commit'].includes(p.kind) : p.term === 'directory' && p.kind === 'directory') :
        ['schema','database','catalog','namespace'].includes(p.term) ? p.kind==='namespace' && (p.term!=='namespace' || icebergPath(path)) : ['directory','bucket','prefix'].includes(p.term) && p.kind===p.term)))
}
function metadataBoundary(value) {
  return value && Object.keys(value).sort().join(',')==='composition_digest,data_type,format,layout,target' &&
    metadataPath(value.target) && ['single','multi','whole'].includes(value.layout) && (['file','object','directory','bucket','prefix'].includes(value.target.segments.at(-1).kind) || value.layout==='single') && (['directory','bucket','prefix'].includes(value.target.segments.at(-1).kind) === (value.layout==='whole')) && /^[0-9a-f]{64}$/.test(value.composition_digest) &&
    [value.data_type,value.format].every(v=>typeof v==='string' && new TextEncoder().encode(v).length<=64 && !v.includes('\0') && v.isWellFormed())
}
function samePath(left, right) {
  return !!left && !!right && String(left.engine_id) === String(right.engine_id) && left.version === right.version &&
    Array.isArray(left.segments) && left.segments.length === right.segments?.length &&
    left.segments.every((part, index) => ['term', 'kind', 'name'].every(key => part?.[key] === right.segments[index]?.[key]))
}
function modelPath(path) {
  if (path?.version !== 'catalog.path/v1' || !Number.isSafeInteger(Number(path.engine_id)) || Number(path.engine_id) <= 0 ||
      !Array.isArray(path.segments) || path.segments.length < 2 || path.segments.length > 64) return false
  const object = path.segments.at(-1)?.term === 'object'
  if (object && path.segments.length < 3) return false
  return path.segments.every((part, index) => {
    const term = object ? (index === 0 ? 'service' : index === 1 ? 'bucket' : index === path.segments.length - 1 ? 'object' : 'prefix') :
      (index === 0 ? 'root' : index === path.segments.length - 1 ? 'file' : 'directory')
    return part?.term === term && part.kind === term && typeof part.name === 'string' &&
      (index === 0 ? part.name === '' : part.name && part.name !== '.' && part.name !== '..' &&
        part.name.isWellFormed() && !/[/\\\p{Cc}]/u.test(part.name) && new TextEncoder().encode(part.name).length <= 4096)
  }) && new TextEncoder().encode(path.segments.slice(1).map(part => part.name).join('/')).length <= 4096
}
function wholeScopeRoot(scope) {
  if (!scope || Object.keys(scope).sort().join(',') !== 'format,root,rule_version' || scope.rule_version !== 1) return boundaryError()
  const root = scope.root, last = root?.segments?.at(-1)
  if (scope.format === 'native_dataset') {
    if (!metadataPath(root) || root.segments.length !== 3 || root.segments[0].term !== 'server' ||
        root.segments[1].term !== 'schema' || last.term !== 'table' || last.kind !== 'table') return boundaryError()
    return root
  }
  if (scope.format === 'parquet') {
    if (!last || last.kind !== last.term || !['bucket', 'prefix'].includes(last.term)) return boundaryError()
    const segments = last.term === 'bucket'
      ? [...root.segments, { term: 'object', kind: 'object', name: '_' }]
      : [...root.segments.slice(0, -1), { ...last, term: 'object', kind: 'object' }]
    if (!modelPath({ ...root, segments })) return boundaryError()
    return root
  }
  if (scope.format !== 'filegdb') return boundaryError()
  if (last?.term !== 'directory' || last.kind !== 'directory' || !last.name?.toLowerCase().endsWith('.gdb')) return boundaryError()
  const file = { ...root, segments: root.segments.map((segment, index) => index === root.segments.length - 1 ? { ...segment, term: 'file', kind: 'file' } : segment) }
  if (!modelPath(file)) return boundaryError()
  return root
}
// Only validate the owner response for display/command binding. The server
// independently rereads Meta and computes the approved boundary on submission.
function fileCompositionPrimary(composition) {
  const tiff = composition?.format === 'tiff'
  const singleMainFile = ['csv', 'json', 'parquet', 'html'].includes(composition?.format)
  const singleModelFile = composition?.format === 'gim'
  const exactContainer = ['kml', 'kmz', 'netcdf', 'geopackage', 'grib'].includes(composition?.format)
  if (!composition || Object.keys(composition).sort().join(',') !== (tiff ? 'format,refs,source_layout' : 'format,refs') ||
      (!singleMainFile && !singleModelFile && !exactContainer && !['ifc', '3ds', 'dae', 'obj', 'stl', 'glb', 'gltf', 'fbx', 'envi', 'tiff', 'geojson', 'jpeg', 'smwu', 'udb'].includes(composition.format)) || !Array.isArray(composition.refs) ||
      !composition.refs.length || composition.refs.length > 200 || new TextEncoder().encode(JSON.stringify(composition)).length > 65536) return boundaryError()
  if (tiff && (!['single', 'multi'].includes(composition.source_layout) || (composition.source_layout === 'single') !== (composition.refs.length === 1))) return boundaryError()
  const seen = new Set(), gltfRoles = new Set(), primary = composition.refs.filter(ref => ref?.primary === true)
  const primaryRole = singleMainFile ? 'main' : exactContainer ? 'container' : { tiff: 'image', jpeg: 'image', geojson: 'data', envi: 'raster', gltf: 'manifest', smwu: 'main', udb: 'main' }[composition.format] || 'model'
  if (primary.length !== 1 || primary[0].required !== true || primary[0].role !== primaryRole) return boundaryError()
  const target = primary[0].target
  if (!modelPath(target) || ((exactContainer || singleMainFile || singleModelFile) && (composition.refs.length !== 1 || (!singleModelFile && composition.format !== 'grib' && target.segments.at(-1).term !== 'file')))) return boundaryError()
  const primaryName = target.segments.at(-1).name
  const name = primaryName.toLowerCase()
  if (composition.format === 'netcdf' ? !/\.(nc|cdf|nc4)$/.test(name) :
    composition.format === 'geopackage' ? !/\.gpkg$/.test(name) :
    composition.format === 'grib' ? !/\.gri?b[12]?$/.test(name) :
    tiff ? !/\.tiff?$/.test(name) : composition.format === 'jpeg' ? !/\.jpe?g$/.test(name) : composition.format === 'envi' ? name.endsWith('.hdr') : !name.endsWith(`.${composition.format}`)) return boundaryError()
  if (['ifc', 'stl', 'glb', 'fbx', 'geojson', 'jpeg', 'smwu'].includes(composition.format) && composition.refs.length !== 1) return boundaryError()
  if (composition.format === 'udb' && composition.refs.length !== 2) return boundaryError()
  const parent = target.segments.slice(0, -1)
  for (const ref of composition.refs) {
    if (!ref || Object.keys(ref).sort().join(',') !== 'primary,required,role,target' || typeof ref.required !== 'boolean' ||
        typeof ref.primary !== 'boolean' || !/^[a-z0-9_]{1,64}$/.test(ref.role) || !modelPath(ref.target) ||
        ref.target.segments.at(-1).term !== target.segments.at(-1).term || String(ref.target.engine_id) !== String(target.engine_id) || ref.target.segments.length <= parent.length ||
        !parent.every((part, index) => ['term', 'kind', 'name'].every(key => part[key] === ref.target.segments[index]?.[key]))) return boundaryError()
    if (tiff && !ref.primary && (ref.target.segments.length !== target.segments.length ||
      !['world_file', 'crs', 'header', 'auxiliary_metadata', 'overview', 'mask'].includes(ref.role))) return boundaryError()
    if (composition.format === 'envi' && (composition.refs.length !== 2 || !ref.required || ref.target.segments.length !== target.segments.length ||
      (ref.primary ? ref.role !== 'raster' : ref.role !== 'header' || !ref.target.segments.at(-1).name.toLowerCase().endsWith('.hdr')))) return boundaryError()
    if (composition.format === 'udb' && !ref.primary) {
      const memberName = ref.target.segments.at(-1).name
      if (!ref.required || ref.role !== 'attributes' || ref.target.segments.length !== target.segments.length ||
        !memberName.toLowerCase().endsWith('.udd') || memberName.slice(0, -4) !== primaryName.slice(0, -4)) return boundaryError()
    }
    if (composition.format === 'gltf' && (!ref.required || gltfRoles.has(ref.role) || (!ref.primary && !/^(buffer|image)(_[1-9][0-9]*)?$/.test(ref.role)))) return boundaryError()
    gltfRoles.add(ref.role)
    const key = JSON.stringify(ref.target.segments.map(({ term, kind, name }) => [term, kind, name]))
    if (seen.has(key)) return boundaryError()
    seen.add(key)
  }
  return target
}
function freeze(value) {
  if (value && typeof value === 'object') { Object.values(value).forEach(freeze); Object.freeze(value) }
  return value
}

export async function readNativeApprovalFacts(target, readFacts) {
  // Native paths use numeric Engine IDs. Normalize only exactly representable
  // numbers; never stringify an already rounded large identifier as identity.
  const id = typeof target?.engine_id === 'number' && Number.isSafeInteger(target.engine_id) ? String(target.engine_id) : target?.engine_id
  target = { ...target, engine_id: id }
  serializeEngineCatalogTarget(target)
  const file = ['file', 'object'].includes(target.segments.at(-1)?.term)
  const whole = ['directory','bucket','prefix'].includes(target.segments.at(-1)?.term)
  if (!metadataPath(target)) throw new Error('invalidDataItemBoundary')
  const iceberg = icebergPath(target)
  const name = target.segments.slice(1).map(part => iceberg ? escapeCatalogSegment(part.name) : gitStorageName(part)).join(file || whole || iceberg ? '/' : '.')
  const key = `${target.engine_id}:${name}`
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(key))
  const candidate = Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('')
  const facts = await readFacts(target.engine_id, candidate)
  if (facts?.schema_version !== 'meta.data_item_authorization_facts/v1' || facts.item_fingerprint !== candidate ||
      !['complete', 'incomplete', 'needs_refresh', 'unsupported'].includes(facts.basis_state)) throw new Error('invalidDataItemBoundary')
  if (facts.basis_state !== 'complete') {
    if (facts.boundary !== null || facts.boundary_hash !== null) throw new Error('invalidDataItemBoundary')
    return Object.freeze({ state: facts.basis_state, binding: null })
  }
  if (iceberg && (!validTableUUID(facts.table_uuid) || String(facts.engine_id) !== target.engine_id || facts.item_type !== 'table' || facts.full_name !== name || facts.boundary?.layout !== 'single' || Object.keys(facts.boundary).sort().join(',') !== 'layout,native_target')) throw new Error('invalidDataItemBoundary')
  if (facts.boundary?.metadata_target !== undefined) {
    const metadata=facts.boundary.metadata_target
    if (Object.keys(facts.boundary).sort().join(',')!=='layout,metadata_target' || !metadataBoundary(metadata) || facts.boundary.layout!==metadata.layout ||
      String(facts.engine_id)!==target.engine_id || facts.item_type!==(whole ? target.segments.at(-1).term==='directory' ? 'file' : 'object' : target.segments.at(-1).term) || facts.full_name!==name) throw new Error('invalidDataItemBoundary')
    const binding={item_fingerprint:facts.item_fingerprint,boundary_hash:facts.boundary_hash,metadata_target:structuredClone(metadata)}
    approvedBoundaryFields(target,binding)
    const nativeReads = [facts.index_read, facts.keyspace_read, facts.topic_read].filter(value => value !== undefined)
    if (nativeReads.length) {
      const [readBinding] = nativeReads
      const [root, term, dataType] = facts.topic_read !== undefined ? ['service', 'topic', 'unknown'] :
        facts.keyspace_read !== undefined ? ['server', 'keyspace', 'key_value'] : ['service', 'index', 'table']
      if (nativeReads.length !== 1 || facts.single_file_read !== undefined || facts.whole_table_read !== undefined ||
          metadata.layout !== 'single' || target.segments.length !== 2 || metadata.data_type !== dataType ||
          target.segments[0].term !== root || target.segments[1].term !== term ||
          (term === 'keyspace' && target.segments[1].name !== 'keyspace') ||
          !readBinding?.native_target || readBinding.item_fingerprint !== binding.item_fingerprint) return boundaryError()
      approvedBoundaryFields(target, readBinding)
      return Object.freeze({ state: 'complete', binding: Object.freeze(binding), readBinding: structuredClone(readBinding) })
    }
    if (facts.single_file_read !== undefined) {
      const readBinding = facts.single_file_read
      if (facts.whole_table_read !== undefined || metadata.layout !== 'single' || metadata.data_type !== 'table' ||
          !['csv', 'json', 'parquet'].includes(metadata.format) || readBinding?.file_composition?.format !== metadata.format ||
          readBinding.item_fingerprint !== binding.item_fingerprint) return boundaryError()
      approvedBoundaryFields(target, readBinding)
      return Object.freeze({state: 'complete', binding: freeze(binding), readBinding: freeze(structuredClone(readBinding))})
    }
    const readBinding = facts.whole_table_read
    if (readBinding !== undefined) {
      if (metadata.layout !== 'whole' || metadata.data_type !== 'table' || metadata.format !== 'parquet' ||
          readBinding?.scope?.format !== 'parquet' || readBinding.item_fingerprint !== binding.item_fingerprint) return boundaryError()
      approvedBoundaryFields(target, readBinding)
      return Object.freeze({ state: 'complete', binding: freeze(binding), readBinding: freeze(structuredClone(readBinding)) })
    }
    return Object.freeze({state:'complete',binding:freeze(binding)})
  }
  const composition = facts.boundary?.file_composition
  const nativeDataset = facts.boundary?.scope?.format === 'native_dataset'
  if (nativeDataset && (Object.keys(facts.boundary).sort().join(',') !== 'layout,scope' || facts.boundary.layout !== 'whole' ||
      String(facts.engine_id) !== target.engine_id || facts.item_type !== 'table' || facts.full_name !== name)) return boundaryError()
  const nativeObject = target.segments.at(-1)?.term === 'object' && facts.boundary?.native_target !== undefined
  const nativeFile = file && gitPath(target) && facts.boundary?.native_target !== undefined
  if ((nativeObject || nativeFile) && (Object.keys(facts.boundary).sort().join(',') !== 'layout,native_target' || facts.full_name !== name || facts.boundary.layout !== 'single')) throw new Error('invalidDataItemBoundary')
  const fileLayout = composition?.format === 'tiff' ? composition.source_layout : ['gltf', 'envi', 'udb'].includes(composition?.format) ? 'multi' : 'single'
  if (file && (String(facts.engine_id) !== target.engine_id || facts.item_type !== target.segments.at(-1).term || facts.boundary?.layout !== fileLayout ||
      (!nativeObject && !nativeFile && facts.boundary?.native_target !== undefined))) throw new Error('invalidDataItemBoundary')
  if (whole && (String(facts.engine_id) !== target.engine_id || facts.item_type !== 'file' || facts.full_name !== name || facts.boundary?.layout !== 'whole' || facts.boundary?.native_target !== undefined || facts.boundary?.file_composition !== undefined)) throw new Error('invalidDataItemBoundary')
  const binding = { item_fingerprint: facts.item_fingerprint, boundary_hash: facts.boundary_hash,
    ...(iceberg ? {table_uuid: facts.table_uuid} : {}),
    ...(whole || nativeDataset ? {scope: structuredClone(facts.boundary?.scope)} : file && !nativeObject && !nativeFile ? { file_composition: structuredClone(facts.boundary?.file_composition) } : { native_target: structuredClone(facts.boundary?.native_target) }) }
  approvedBoundaryFields(target, binding)
  return Object.freeze({ state: 'complete', binding: freeze(binding) })
}

export async function observeNativeApprovalBinding(target, readFacts) {
  const observation = await readNativeApprovalFacts(target, readFacts)
  if (observation.state !== 'complete') throw new Error('invalidDataItemBoundary')
  return observation.binding
}

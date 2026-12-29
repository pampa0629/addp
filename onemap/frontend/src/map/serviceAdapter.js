/**
 * 一张图的服务消费适配边界。
 *
 * 适配器只接收 Portal/Service 提供的消费摘要和描述，不拼接服务 URL，
 * 不保存凭据，也不绕过 Service 的授权判定。真实的 Tile descriptor 接入
 * 后由宿主注入 listServices、getDescriptor 和 requestAccess 实现。
 */

export const MAP_CONSUMPTION_STATES = Object.freeze([
  'authorized',
  'request_required',
  'request_pending',
  'expired',
  'revoked',
  'unavailable',
])

export const MAP_RENDER_MODES = Object.freeze(['2d'])

const stateSet = new Set(MAP_CONSUMPTION_STATES)

export function normalizeMapServiceSummary(raw) {
  if (!raw || typeof raw !== 'object') {
    throw new TypeError('map service summary must be an object')
  }

  const sourceRef = raw.ref && typeof raw.ref === 'object' ? raw.ref : raw
  const serviceType = String(sourceRef.service_type ?? sourceRef.serviceType ?? '').trim()
  const serviceId = Number(sourceRef.service_id ?? sourceRef.serviceId)
  if (!serviceType || !Number.isSafeInteger(serviceId) || serviceId <= 0) {
    throw new TypeError('map service summary ref is invalid')
  }

  // Service Consumer Catalog currently returns only resources authorized for
  // the caller. An omitted state therefore represents the authorized catalog
  // projection. Future request-state projections may provide the field.
  const state = String(raw.consumption_state ?? raw.consumptionState ?? raw.status ?? 'authorized')
  return {
    ref: { service_type: serviceType, service_id: serviceId },
    title: String(raw.title ?? '').trim(),
    description: String(raw.description ?? '').trim(),
    consumptionState: stateSet.has(state) ? state : 'unavailable',
    accessMode: String(raw.access_mode ?? raw.accessMode ?? '').trim(),
    renderModes: normalizeRenderModes(raw.render_modes ?? raw.renderModes),
    portalPath: normalizePortalPath(raw.portal_path ?? raw.portalPath),
  }
}

/**
 * 将 Portal 的申请投影转换为 OneMap 的显示状态。
 *
 * 这不是授权判定。Service Consumer Catalog 仍然决定哪些服务可消费，
 * 申请投影只补充目录中不存在的申请中、失效或撤销记录及其导航入口。
 */
export function normalizeMapAccessState(raw, now = new Date()) {
  if (!raw || typeof raw !== 'object') {
    throw new TypeError('map access state must be an object')
  }

  const targetModule = String(raw.target_module ?? raw.targetModule ?? '').trim()
  const targetResourceType = String(raw.target_resource_type ?? raw.targetResourceType ?? '').trim()
  if (targetModule !== 'service' || targetResourceType !== 'tile_service') return null

  const serviceId = Number(raw.target_resource_id ?? raw.targetResourceId)
  if (!Number.isSafeInteger(serviceId) || serviceId <= 0) {
    throw new TypeError('map access state ref is invalid')
  }

  const applicationStatus = String(raw.status ?? '').trim()
  const authorizationStatus = String(raw.auth_status ?? raw.authStatus ?? '').trim()
  let consumptionState = 'unavailable'
  if (applicationStatus === 'pending') {
    consumptionState = 'request_pending'
  } else if (applicationStatus === 'rejected') {
    consumptionState = 'request_required'
  } else if (authorizationStatus === 'revoked' || authorizationStatus === 'revocation_pending' || applicationStatus === 'revoked') {
    consumptionState = 'revoked'
  } else if (authorizationStatus === 'pending') {
    consumptionState = 'request_pending'
  } else if (authorizationStatus === 'effective') {
    const expiresAt = String(raw.auth_expires_at ?? raw.authExpiresAt ?? '').trim()
    if (!expiresAt) {
      consumptionState = 'authorized'
    } else {
      const expiry = new Date(expiresAt)
      if (Number.isNaN(expiry.getTime())) {
        consumptionState = 'unavailable'
      } else {
        consumptionState = expiry > now ? 'authorized' : 'expired'
      }
    }
  }

  const assetId = Number(raw.asset_id ?? raw.assetId)
  const explicitPortalPath = raw.open_path ?? raw.openPath
  const portalPath = normalizePortalPath(
    explicitPortalPath || (consumptionState === 'request_required' && Number.isSafeInteger(assetId) && assetId > 0
      ? `/portal/assets/${assetId}`
      : '/portal/my/applications')
  )

  return {
    ref: { service_type: 'tile', service_id: serviceId },
    title: String(raw.asset_name ?? raw.assetName ?? '').trim(),
    description: '',
    consumptionState,
    accessMode: '',
    renderModes: [],
    portalPath,
  }
}

export function mergeMapServiceSummaries(summaries, accessStates) {
  if (!Array.isArray(summaries) || !Array.isArray(accessStates)) {
    throw new TypeError('map service summaries and access states must be arrays')
  }
  const result = summaries.map(summary => ({ ...summary }))
  const known = new Set(result.map(summary => `${summary.ref.service_type}:${summary.ref.service_id}`))
  for (const access of accessStates) {
    if (!access) continue
    const key = `${access.ref.service_type}:${access.ref.service_id}`
    // The Service catalog is authoritative for currently consumable services.
    if (known.has(key)) continue
    result.push(access)
    known.add(key)
  }
  return result
}

function normalizeRenderModes(value) {
  if (!Array.isArray(value)) return []
  return [...new Set(value.map(item => String(item).trim()).filter(item => MAP_RENDER_MODES.includes(item)))]
}

function normalizePortalPath(value) {
  const path = String(value ?? '').trim()
  return path.startsWith('/') ? path : ''
}

export function createMapServiceAdapter({ listServices, getDescriptor, requestAccess, listAccessStates } = {}) {
  const listServicesFn = listServices ?? (() => [])
  const listAccessStatesFn = listAccessStates ?? (() => [])
  const getDescriptorFn = getDescriptor ?? (() => {
    throw new Error('map_service_descriptor_unavailable')
  })
  const requestAccessFn = requestAccess ?? (() => {
    throw new Error('map_access_request_unavailable')
  })

  return Object.freeze({
    async listServices(filters = {}) {
      const result = await listServicesFn(filters)
      if (!Array.isArray(result)) throw new TypeError('map service list must be an array')
      return result.map(normalizeMapServiceSummary)
    },
    async listAccessStates() {
      const result = await listAccessStatesFn()
      if (!Array.isArray(result)) throw new TypeError('map access state list must be an array')
      return result.map(normalizeMapAccessState).filter(Boolean)
    },
    async getDescriptor(ref) {
      return getDescriptorFn(ref)
    },
    async requestAccess(ref) {
      return requestAccessFn(ref)
    },
  })
}

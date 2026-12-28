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
  }
}

function normalizeRenderModes(value) {
  if (!Array.isArray(value)) return []
  return [...new Set(value.map(item => String(item).trim()).filter(item => MAP_RENDER_MODES.includes(item)))]
}

export function createMapServiceAdapter({ listServices, getDescriptor, requestAccess } = {}) {
  const listServicesFn = listServices ?? (() => [])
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
    async getDescriptor(ref) {
      return getDescriptorFn(ref)
    },
    async requestAccess(ref) {
      return requestAccessFn(ref)
    },
  })
}

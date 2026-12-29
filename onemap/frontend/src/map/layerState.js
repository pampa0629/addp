/**
 * 二维图层会话状态。它只保存用户当前的一张图会话，不代表 Asset 或
 * Service 的授权事实。授权状态必须来自服务消费摘要并在加载前重新核验。
 */

export function createMapLayer(summary, options = {}) {
  if (!summary?.ref?.service_type || !summary?.ref?.service_id) {
    throw new TypeError('map layer requires a service reference')
  }
  return {
    key: `${summary.ref.service_type}:${summary.ref.service_id}`,
    ref: { ...summary.ref },
    title: summary.title || `${summary.ref.service_type} ${summary.ref.service_id}`,
    visible: options.visible ?? true,
    opacity: clampOpacity(options.opacity ?? 1),
    zIndex: Number.isFinite(options.zIndex) ? options.zIndex : 0,
    consumptionState: summary.consumptionState || 'unavailable',
    portalPath: summary.portalPath || '',
  }
}

export function addMapLayer(layers, summary, options = {}) {
  const layer = createMapLayer(summary, options)
  const existing = layers.findIndex(item => item.key === layer.key)
  if (existing >= 0) {
    const next = layers.slice()
    next[existing] = { ...next[existing], ...layer }
    return next
  }
  return [...layers, layer]
}

export function updateMapLayer(layers, key, patch) {
  return layers.map(layer => layer.key === key
    ? { ...layer, ...patch, opacity: patch.opacity === undefined ? layer.opacity : clampOpacity(patch.opacity) }
    : layer)
}

export function removeMapLayer(layers, key) {
  return layers.filter(layer => layer.key !== key)
}

function clampOpacity(value) {
  const opacity = Number(value)
  if (!Number.isFinite(opacity)) return 1
  return Math.min(1, Math.max(0, opacity))
}

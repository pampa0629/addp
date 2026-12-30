import { documentPathFromIds } from './document.js'

export function tenantCitationPath(hit) {
  if (!hit || typeof hit !== 'object') throw new Error('invalid_tenant_hit')
  return documentPathFromIds(String(hit.library_id), hit.engine_id, hit.item_id)
}

export function tenantHitKey(hit) {
  return [hit?.library_id, hit?.engine_id, hit?.item_id, hit?.generation, hit?.part].join(':')
}

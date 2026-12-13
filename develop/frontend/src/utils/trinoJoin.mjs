export function isGeometryField(field) {
  return String(field.type?.name ?? field.type).toLowerCase() === 'geometry'
}

export function joinDefaults(fields, spatial) {
  const geometries = fields.filter(isGeometryField)
  const values = fields.filter(field => !isGeometryField(field))
  return {
    key: spatial && geometries.length === 1 ? geometries[0].name : '',
    result: values.find(field => field.primary_key)?.name || values[0]?.name || ''
  }
}

export function joinParams(left, right, kind, distance) {
  if (!left.key.trim() || !right.key.trim() || !right.locator) return null
  if (kind === 'distance' && (!Number.isFinite(distance) || distance <= 0)) return null
  return {
    join_locator: right.locator,
    join_kind: kind,
    left_field: left.key,
    right_field: right.key,
    left_result: left.result || left.key,
    right_result: right.result || right.key,
    ...(kind === 'distance' ? { distance } : {})
  }
}

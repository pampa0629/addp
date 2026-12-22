// A grant is a record for one published revision, not a live data-source probe.
export async function listServiceSourceGrants(client, engineId, itemId) {
  const rows = await client.get('/system/engines/' + encodeURIComponent(engineId) + '/access_grants/service-sources', {
    params: { item_id: itemId }
  })
  if (!Array.isArray(rows) || rows.some(row =>
    String(row.engine_id) !== String(engineId) || String(row.item_id) !== String(itemId) ||
    !['map', 'query'].includes(row.service_type) || !Number.isSafeInteger(row.service_id) || row.service_id <= 0 ||
    row.revision === '00000000-0000-0000-0000-000000000000' ||
    !/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/.test(row.revision) ||
    !Number.isFinite(Date.parse(row.issued_at)) ||
    [row.expires_at, row.revoked_at].some(value => value != null && !Number.isFinite(Date.parse(value)))
  ) || new Set(rows.map(row => row.revision)).size !== rows.length) throw new Error('Invalid service source grant response')
  return rows
}

export function sourceGrantState(row, now = Date.now()) {
  if (row.revoked_at) return 'revoked'
  if (row.expires_at && Date.parse(row.expires_at) <= now) return 'expired'
  return 'issued'
}

export function memberLabel(row) {
  return [row.display_name, row.username, row.membership_id].filter(Boolean).join(' · ')
}

// Access routes use decimal strings parsed as uint32.
export function validMemberId(id) {
  return typeof id === 'string' && /^[1-9]\d*$/.test(id) && Number(id) <= 0xffffffff
}

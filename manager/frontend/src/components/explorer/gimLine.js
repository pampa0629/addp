// Only scoped, independently verified model endpoints can form a span.
// Direction and original tower numbers remain on each individual record.
export function lineLayout(rows) {
  const towers = new Map()
  for (const row of rows) {
    if (row.kind === 'tower' && row.detail?.offset_dm) towers.set(row.id, row)
  }
  const spans = new Map()
  let same = 0, omitted = 0, crossing = 0
  for (const wire of rows) {
    if (wire.kind !== 'wire') continue
    const ends = wire.detail?.ends
    if (!ends || !ends.every(id => towers.has(id))) {
      omitted++
    } else if (ends[0] === ends[1]) {
      same++
    } else {
      const key = [...ends].sort().join('/')
      if (!spans.has(key)) spans.set(key, { key, ends, wires: [] })
      spans.get(key).wires.push(wire)
      crossing++
    }
  }
  return { towers, spans, same, omitted, crossing }
}

// BLHA A is the local +Y direction in degrees from east in this line profile.
export function towerRotation(row) {
  return row.detail.axis_mdeg == null ? 0 : (row.detail.axis_mdeg / 1000 - 90) * Math.PI / 180
}

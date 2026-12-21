// Compare stable identities. Keep the original node intact, including port references.
export function nodeSections(nodes) {
  const sections = new Map()
  for (const node of nodes) {
    sections.set('node/' + node.id, node)
    for (const source of node.depends_on || []) {
      sections.set('edge/' + JSON.stringify([source, node.id]), source + ' → ' + node.id)
    }
  }
  return sections
}

function format(value) {
  return JSON.stringify(value, (_, child) =>
    child && typeof child === 'object' && !Array.isArray(child)
      ? Object.fromEntries(Object.keys(child).sort().map(key => [key, child[key]]))
      : child, 2)
}

function compareValues(left, right) {
  return [...new Set([...left.keys(), ...right.keys()])].map(key => {
    const a = left.get(key), b = right.get(key)
    const before = format(a), after = format(b)
    const status = before === after ? 'same' : !left.has(key) ? 'added' : !right.has(key) ? 'removed' : 'modified'
    return { key, status, before, after }
  })
}

export function compareSections(left, right) {
  return compareValues(left, right).map(row => {
    const { key, status } = row
    const a = left.get(key), b = right.get(key)
    if (key === 'query' || key.startsWith('edge/')) Object.assign(row, { before: a, after: b })
    if (key.startsWith('node/') && status === 'modified') {
      const params = node => new Map(Object.entries(node.params ?? node.parameters ?? {}))
      row.params = compareValues(params(a), params(b)).filter(p => p.status !== 'same')
    }
    return row
  })
}

// Trim identical ends first. Bound both matrix size and rendered rows for large scripts.
export function sqlLines(before, after) {
  const split = text => text === undefined ? [] : text.split('\n')
  const a = split(before), b = split(after)
  let start = 0, endA = a.length, endB = b.length
  while (start < endA && start < endB && a[start] === b[start]) start++
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB-- }
  const rows = []
  const width = endB - start + 1, cells = (endA - start + 1) * width
  if (cells > 1000000 || a.length + b.length > 10000) {
    const block = (lines, end) => end === start ? undefined : lines.slice(start, end).join('\n')
    if (start) rows.push([a.slice(0, start).join('\n'), b.slice(0, start).join('\n')])
    if (endA > start) rows.push([block(a, endA), undefined])
    if (endB > start) rows.push([undefined, block(b, endB)])
    if (endA < a.length) rows.push([a.slice(endA).join('\n'), b.slice(endB).join('\n')])
    return { grouped: true, rows }
  }
  const lengths = new Uint32Array(cells)
  const at = (i, j) => (i - start) * width + j - start
  for (let i = endA - 1; i >= start; i--) {
    for (let j = endB - 1; j >= start; j--) {
      lengths[at(i, j)] = a[i] === b[j] ? 1 + lengths[at(i + 1, j + 1)]
        : Math.max(lengths[at(i + 1, j)], lengths[at(i, j + 1)])
    }
  }
  for (let i = 0; i < start; i++) rows.push([a[i], b[i]])
  let i = start, j = start
  while (i < endA || j < endB) {
    if (i < endA && j < endB && a[i] === b[j]) rows.push([a[i++], b[j++]])
    else if (j === endB || (i < endA && lengths[at(i + 1, j)] >= lengths[at(i, j + 1)])) rows.push([a[i++], undefined])
    else rows.push([undefined, b[j++]])
  }
  while (i < a.length) rows.push([a[i++], b[j++]])
  return { grouped: false, rows }
}

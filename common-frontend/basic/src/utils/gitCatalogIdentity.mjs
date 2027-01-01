// Match EngineCatalogSegment.GitRefStorageName. Escape literal percent first.
export function gitStorageName(segment) {
  if (segment.term !== 'ref') return segment.name
  return segment.kind + ':' + segment.name.replaceAll('%', '%25').replaceAll('/', '%2F')
}

// Only Meta's node name is length limited. File fingerprints use the full storage path.
export async function gitNodeName(segment) {
  const name = gitStorageName(segment)
  if (segment.term !== 'ref' || Array.from(name).length <= 255) return name
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(segment.name))
  return segment.kind + '::' + Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('')
}

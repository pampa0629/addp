const IMAGE_SCHEME = /^[a-z][a-z\d+.-]*:/i

/** Only relative references are resolved against the current catalog item. */
export function isRelativeMarkdownImageReference(reference) {
  const value = String(reference || '').trim()
  return Boolean(value) && !value.startsWith('#') && !value.startsWith('/') &&
    !value.startsWith('//') && !IMAGE_SCHEME.test(value)
}

function decodePath(value) {
  try {
    return decodeURIComponent(value)
  } catch {
    return null
  }
}

/** Resolve a relative Markdown image without crossing a Git repository/ref root. */
export function resolveMarkdownImagePath(sourcePath, reference, engineType = '') {
  if (!isRelativeMarkdownImageReference(reference)) return null
  const raw = String(reference).trim().split(/[?#]/, 1)[0]
  const decoded = decodePath(raw.replace(/\\/g, '/'))
  if (decoded === null || decoded === '') return null

  const base = Array.isArray(sourcePath)
    ? sourcePath.map(value => String(value)).filter(Boolean)
    : String(sourcePath || '').split('/').filter(Boolean)
  if (base.length === 0) return null
  base.pop()

  const minimumDepth = String(engineType || '').toLowerCase() === 'git' ? 3 : 0
  for (const segment of decoded.split('/')) {
    if (!segment || segment === '.') continue
    if (segment === '..') {
      if (base.length <= minimumDepth) return null
      base.pop()
      continue
    }
    base.push(segment)
  }
  if (base.length <= minimumDepth) return null
  return { path: base, catalogPath: base.join('/') }
}

export function buildStorageAssetURL(engineId, itemId, storageRef) {
  const engine = Number(engineId)
  const item = Number(itemId)
  const ref = String(storageRef || '').replaceAll('\\', '/').replace(/^\/+|\/+$/g, '')
  if (!Number.isInteger(engine) || engine <= 0 || !Number.isInteger(item) || item <= 0 || !ref) return ''
  const encodedRef = ref.split('/').filter(Boolean).map(part => encodeURIComponent(part)).join('/')
  return `/api/v1/manager/storage-assets/${engine}/items/${item}/${encodedRef}`
}

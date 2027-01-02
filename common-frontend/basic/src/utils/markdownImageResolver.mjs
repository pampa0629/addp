import { gitStorageName } from './gitCatalogIdentity.mjs'
import { buildLocator, parseLocator } from '../types/resourceLocator.js'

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
export function resolveMarkdownImagePath(sourcePath, reference, minimumDepth = 0) {
  if (!isRelativeMarkdownImageReference(reference)) return null
  const raw = String(reference).trim().split(/[?#]/, 1)[0]
  const decoded = decodePath(raw.replace(/\\/g, '/'))
  if (decoded === null || decoded === '') return null

  const base = Array.isArray(sourcePath)
    ? sourcePath.map(value => String(value)).filter(Boolean)
    : String(sourcePath || '').split('/').filter(Boolean)
  if (base.length === 0) return null
  base.pop()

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

// A Git ref can contain slashes, and GitLab can have nested namespaces.
// Keep the exact typed prefix from the source locator for the Manager read.
export function resolveMarkdownImageTarget(locator, engineType, reference) {
  const source = parseLocator(locator)
  const encoded = new URL(locator).searchParams.get('catalog_path')
  let catalog
  if (encoded) {
    const binary = atob(encoded.replaceAll('-', '+').replaceAll('_', '/'))
    catalog = JSON.parse(new TextDecoder().decode(Uint8Array.from(binary, c => c.charCodeAt(0))))
  }
  const ref = catalog?.segments?.findIndex(segment => segment.term === 'ref') ?? -1
  const git = engineType?.toLowerCase() === 'git' || ref >= 0
  let path = source.path
  if (git) {
    if (ref < 1 || catalog.version !== 'catalog.path/v1' || catalog.engine_id !== source.engineId ||
        catalog.segments.at(-1).term !== 'file') return null
    path = catalog.segments.slice(1).map(segment => segment.name)
    if (path.join('/') !== source.path.join('/')) return null
  }
  const resolved = resolveMarkdownImagePath(path, reference, git ? ref : 0)
  if (!resolved) return null
  const target = { ...resolved, engineId: source.engineId, type: source.type }
  if (git) {
    // Meta keys the ref by kind and escaped name. The locator and storage
    // stream keep the provider path, including any slash in the original ref.
    const { kind } = catalog.segments[ref]
    if (!['branch', 'tag', 'commit'].includes(kind)) return null
    const names = [...resolved.path]
    names[ref - 1] = gitStorageName(catalog.segments[ref])
    target.catalogPath = names.join('/')
    const children = resolved.path.slice(ref).map((name, i, parts) => {
      const term = i === parts.length - 1 ? 'file' : 'directory'
      return { term, kind: term, name }
    })
    target.catalog = { ...catalog, segments: [...catalog.segments.slice(0, ref + 1), ...children] }
  }
  return target
}

export function buildMarkdownImageLocator(target, item) {
  if (!Number.isSafeInteger(item?.id) || item.id <= 0 || item.engine_id !== target.engineId ||
      item.full_name !== target.catalogPath || item.item_type !== target.type ||
      !['file', 'object'].includes(item.item_type)) return ''
  let locator = buildLocator({ engineId: target.engineId, path: target.path, type: target.type, itemId: item.id })
  if (target.catalog) {
    const bytes = new TextEncoder().encode(JSON.stringify(target.catalog))
    const encoded = btoa(String.fromCharCode(...bytes)).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '')
    locator += '&catalog_path=' + encoded
  }
  return locator
}

export function buildMarkdownImageURL(target, item) {
  const locator = buildMarkdownImageLocator(target, item)
  if (!locator) return ''
  return '/api/v1/manager/storage-stream?' + new URLSearchParams({ locator, storage_ref: target.path.join('/') })
}

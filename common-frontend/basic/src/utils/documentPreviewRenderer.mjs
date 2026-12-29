/**
 * Resolve the shared basic document renderer from the Manager preview protocol.
 *
 * This only chooses a renderer. Fetching preview material and enforcing source
 * authorization remain the responsibility of the owning module.
 */
const RENDERER_ALIASES = new Map([
  ['pdf', 'pdf'],
  ['text', 'text'],
  ['plain_text', 'text'],
  ['markdown', 'markdown'],
  ['md', 'markdown'],
  ['office', 'office'],
  ['doc', 'office'],
  ['docx', 'office'],
  ['rtf', 'office'],
  ['wps', 'office'],
  ['pptx', 'pptx'],
  ['image', 'image'],
  ['video', 'video'],
  ['json', 'json'],
  ['container', 'container'],
  ['key_value', 'key-value'],
  ['unsupported', 'unsupported']
])

const normalize = value => String(value || '').trim().toLowerCase().replace(/[-\s]+/g, '_')

const alias = value => RENDERER_ALIASES.get(normalize(value)) || ''

/**
 * Return one of the shared basic renderer names.
 *
 * `frontend_renderer` is preferred because it is an explicit Manager protocol
 * fact. Format/kind fallbacks are limited to the document formats already
 * understood by the shared components and otherwise fail closed.
 */
export function resolveDocumentPreviewRenderer(data = {}) {
  const object = data?.object || {}
  const content = object?.content || {}
  const explicit = [
    data?.frontend_renderer,
    data?.frontendRenderer,
    content?.frontend_renderer,
    content?.frontendRenderer
  ].map(alias).find(Boolean)
  if (explicit) return explicit

  const candidates = [
    content?.kind,
    content?.metadata?.format,
    object?.format,
    object?.extension,
    data?.format
  ]
  for (const candidate of candidates) {
    const resolved = alias(candidate)
    if (resolved) return resolved
  }
  return 'unsupported'
}

export const sharedDocumentPreviewRenderers = Object.freeze([
  'pdf', 'text', 'markdown', 'office', 'pptx', 'image', 'video', 'json', 'container', 'key-value', 'unsupported'
])

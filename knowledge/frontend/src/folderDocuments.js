import { parseLocator } from '../../../common-frontend/basic/src/types/resourceLocator.js'
import { documentCapabilityFacts, isSearchableDocument } from '../../../common-frontend/basic/src/utils/documentCapabilities.mjs'
import { selectionFromResourceTreeNode } from '../../../common-frontend/basic/src/utils/resourceSelection.js'
import { documentPath } from './document.js'

export const batchLimit = 100
export const supportedFormats = new Set(['pdf', 'text', 'markdown'])

export function selectableDocument(node, { locator }) {
  return ['file', 'object'].includes(locator.type) &&
    isSearchableDocument(node, { readerCapability: facts => supportedFormats.has(facts.format) })
}

export function selectableFolder(node, { locator }) {
  return ['bucket', 'prefix', 'directory', 'dir'].includes(locator.type) &&
    locator.path?.length > 0 && Number.isSafeInteger(locator.nodeId) && locator.nodeId > 0
}

function verify(condition) {
  if (!condition) throw new Error('incompleteFolder')
}

function countItems(node) {
  const count = node.metadata?.item_count
  verify(Number.isSafeInteger(count) && count >= 0)
  return count
}

// Meta's user resource-tree/node returns all visible direct children, without a
// cursor. item_count covers the entire visible subtree, including non-documents.
// Re-read each nonempty folder instead of relying on lazy/filtered picker data.
export async function discoverFolderDocuments(library, selection, readNode, signal) {
  const { engine, node } = selection.raw
  const root = parseLocator(node.locator)
  verify(selectableFolder(node, { locator: root }) && String(engine.id) === String(root.engineId))
  const folders = [node], visited = new Set([root.nodeId]), items = new Set(), documents = []
  for (const folder of folders) {
    signal.throwIfAborted()
    const current = await readNode(root.engineId, folder.locator)
    signal.throwIfAborted()
    verify(current?.locator === folder.locator && Array.isArray(current.children))
    const total = countItems(current)
    verify(total === countItems(folder))
    const parent = parseLocator(current.locator)
    let observed = 0
    for (const child of current.children) {
      const locator = parseLocator(child.locator)
      verify(locator.engineId === root.engineId && locator.path.length > parent.path.length &&
        parent.path.every((part, index) => part === locator.path[index]))
      if (locator.nodeId) {
        verify(!visited.has(locator.nodeId))
        visited.add(locator.nodeId)
        const count = countItems(child)
        observed += count
        if (!count) continue
        verify(selectableFolder(child, { locator }))
        if (folders.length >= batchLimit) throw new Error('folderLimit')
        folders.push(child)
      } else {
        verify(locator.itemId && !items.has(locator.itemId))
        items.add(locator.itemId)
        observed++
        if (!selectableDocument(child, { locator })) continue
        documentPath(library, child.locator)
        if (documents.length >= batchLimit) throw new Error('folderLimit')
        documents.push(selectionFromResourceTreeNode(child, engine))
      }
    }
    verify(observed === total)
  }
  return documents
}

// A background batch has a single destination (the library root). Never
// silently drop a file, rename a collision or flatten a typed Git identity.
export function backgroundEntries(selections, capabilities) {
  if (capabilities?.enabled !== true || typeof capabilities.pdf !== 'boolean' ||
      !selections.length || selections.length > batchLimit) return null
  const entries = [], names = new Set(), ids = new Set()
  for (const selection of selections) {
    const { engine, node } = selection.raw
    const locator = parseLocator(selection.identity.locator)
    const name = locator.path.at(-1)
    const type = engine?.engine_type?.trim().toLowerCase()
    if (!type || type === 'git' || node.metadata?.storage?.catalog_path !== undefined ||
        !Number.isSafeInteger(locator.itemId) || locator.itemId <= 0 ||
        String(engine.id) !== String(locator.engineId) || node.locator !== selection.identity.locator ||
        !selectableDocument(node, { locator }) || (!capabilities.pdf && documentCapabilityFacts(node).format === 'pdf') ||
        !name || name !== name.trim() || name === '.' || name === '..' || [...name].length > 120 ||
        /[\\/\p{C}]/u.test(name) || names.has(name) || ids.has(locator.itemId)) return null
    names.add(name)
    ids.add(locator.itemId)
    entries.push({ engine_id: locator.engineId, item: locator.itemId, relative_path: name })
  }
  return entries
}

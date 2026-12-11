import { parseLocator } from '../../../../common-frontend/basic/src/types/resourceLocator.js'

// Freeze the exact scope reviewed by the user; never infer an engine scan from
// an empty picker or turn a leaf locator into a parent catalog path.
export function prepareManualScan({ engine, scope = null, selection = null, scanDepth = 'basic', force = false }) {
  if (!Number.isSafeInteger(engine?.id) || engine.id <= 0 ||
      !['basic', 'deep'].includes(scanDepth) || typeof force !== 'boolean' || (scope && selection)) {
    throw new Error('invalid_manual_scan')
  }
  const payload = { engine_id: engine.id, scan_depth: scanDepth, force, trigger_type: 'manual', source: 'meta' }
  if (scope?.kind === 'engine') return Object.freeze(payload)

  let targets = []
  if (scope?.kind === 'catalog' && Array.isArray(scope.entries)) {
    targets = scope.entries.map(entry => entry.locator)
  } else if (!scope && selection?.identity?.locator) {
    targets = [selection.identity.locator]
  }
  if (!targets.length || targets.some(locator => parseLocator(locator).engineId !== engine.id)) {
    throw new Error('invalid_manual_scan')
  }
  payload.targets = Object.freeze(targets)
  return Object.freeze(payload)
}

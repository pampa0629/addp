// The reverse index includes nested pins. Only the online snapshot can tell us
// which direct steps are candidates. A saved draft may have since diverged.
export async function inspectImpact(api, row, target, isCurrent) {
  const history = await api.versions(row.id)
  if (!isCurrent()) return []
  const head = history.releases[0]
  if (!history.task.online || history.task.id !== row.id || history.task.release_number !== row.release_number ||
      head?.number !== row.release_number || !Number.isSafeInteger(head.revision) || head.revision < 1) {
    throw new Error('stale production dependency')
  }
  const live = await api.version(row.id, head.revision)
  const matches = (pin, number, revision) =>
    pin?.module === target.module && pin.task_id === String(target.taskId) &&
    pin.number === String(number) && pin.revision === String(revision)
  const results = []
  let nested = false
  for (const step of live.definition.steps) {
    const pin = live.pins[step.id]
    if (!pin) throw new Error('missing production pin')
    if (pin.module === 'orchestrator' && pin.task_type === 'orchestration') nested = true
    if (!matches(pin, row.target_number, row.target_revision)) continue
    const current = history.latest[step.id]
    const draft = history.draft.pins[step.id]
    let status
    if (!draft || draft.module !== pin.module || draft.task_id !== pin.task_id || draft.task_type !== pin.task_type) {
      status = 'changed'
    } else if (!current || current.manual_only) {
      status = 'blocked'
    } else if (current.task_type !== pin.task_type || !matches(current, target.releaseNumber, target.revision) ||
               live.checks[step.id] !== 'newer') {
      status = 'unverified'
    } else if (matches(draft, target.releaseNumber, target.revision)) {
      status = 'selected'
    } else {
      status = matches(draft, row.target_number, row.target_revision) ? 'available' : 'changed'
    }
    results.push({ id: step.id, name: step.name || step.id, status })
  }
  if (!results.length && !nested) throw new Error('unmatched production dependency')
  return results
}

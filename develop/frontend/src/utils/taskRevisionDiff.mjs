// Compare by stable node id so a single addition doesn't shift every following node.
function sections(draft) {
  const { workflow_definition: workflow, query, ...inputs } = draft.content
  const result = new Map()
  if (query !== undefined) result.set('query', query)
  if (workflow) {
    const { tasks, ...configuration } = workflow
    for (const task of tasks) result.set('node/' + task.id, task)
    result.set('workflow', { ...configuration, order: tasks.map(task => task.id) })
  }
  result.set('inputs', inputs)
  result.set('execution', { ...draft.execution_config, timeout: draft.timeout })
  if (draft.production_bindings?.length) result.set('bindings', draft.production_bindings)
  result.set('layout', draft.editor_layout)
  return result
}

function format(value) {
  if (typeof value === 'string') return value
  return JSON.stringify(value, (_, child) =>
    child && typeof child === 'object' && !Array.isArray(child)
      ? Object.fromEntries(Object.keys(child).sort().map(key => [key, child[key]]))
      : child, 2)
}

export function compareTaskDrafts(from, to) {
  const left = sections(from)
  const right = sections(to)
  return [...new Set([...left.keys(), ...right.keys()])].map(key => {
    const before = format(left.get(key))
    const after = format(right.get(key))
    const status = before === after ? 'same' : before === undefined ? 'added' : after === undefined ? 'removed' : 'modified'
    return { key, before, after, status }
  })
}

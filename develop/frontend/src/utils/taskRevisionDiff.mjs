import { compareSections, nodeSections } from '../../../../common-frontend/basic/src/utils/definitionComparison.mjs'

function sections(draft) {
  if (!draft) return new Map()
  const { workflow_definition: workflow, query, ...inputs } = draft.content
  const result = nodeSections(workflow?.tasks ?? [])
  if (query !== undefined) result.set('query', query)
  if (workflow) {
    const { tasks, ...configuration } = workflow
    result.set('workflow', { ...configuration, order: tasks.map(task => task.id) })
  }
  result.set('inputs', inputs)
  result.set('execution', { ...draft.execution_config, timeout: draft.timeout })
  if (draft.production_bindings?.length) result.set('bindings', draft.production_bindings)
  if (draft.editor_layout != null) result.set('layout', draft.editor_layout)
  return result
}

export function compareTaskDrafts(from, to) {
  return compareSections(sections(from), sections(to))
}

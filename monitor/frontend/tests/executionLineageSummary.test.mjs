import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'

const repositoryRoot = resolve(import.meta.dirname, '../../..')
const source = relativePath => readFileSync(resolve(repositoryRoot, relativePath), 'utf8')

test('execution detail delegates structured lineage rendering to its single component', () => {
  const executionList = source('monitor/frontend/src/views/ExecutionList.vue')
  const component = source('monitor/frontend/src/components/ExecutionLineageSummary.vue')

  assert.match(executionList, /import ExecutionLineageSummary from '@\/components\/ExecutionLineageSummary\.vue'/)
  assert.match(executionList, /<ExecutionLineageSummary[\s\S]*:metadata="currentExecutionMetadata"[\s\S]*:execution-result-route="professionalRoute"/)
  assert.doesNotMatch(executionList, /lineage_facts\.(?:inputs|outputs)/)
  assert.match(component, /buildExecutionLineageSummary/)
  assert.match(component, /buildManagerDataExplorerRoute/)
  assert.match(component, /openConsoleRoute/)
  assert.match(component, /resource\.explorable/)
  assert.doesNotMatch(component, /resource\.direction === 'input' && resource\.explorable/)
  assert.match(component, /monitor\.execution\.detail\.lineage\.open_in_data_explorer/)
  assert.match(component, /executionResultRoute: \{ type: String, default: '' \}/)
  assert.match(component, /resource\.direction === 'output' && resource\.platformInternal && props\.executionResultRoute/)
  assert.match(component, /monitor\.execution\.detail\.lineage\.open_execution_result/)
  assert.match(component, /monitor\.execution\.detail\.lineage\.inputs/)
  assert.match(component, /monitor\.execution\.detail\.lineage\.outputs/)
  assert.match(component, /resource\.platformInternal/)
  assert.match(component, /monitor\.execution\.detail\.lineage\.platform_internal_artifact/)
  assert.doesNotMatch(component, /temporary_artifact/)
})

test('execution detail exposes structured evidence without raw metadata or result preview', () => {
  const executionList = source('monitor/frontend/src/views/ExecutionList.vue')
  assert.match(executionList, /<ExecutionSteps/)
  assert.doesNotMatch(executionList, /metadataExpandedPanels|executionMetadataText|hasWorkflowResultPreview|currentExecution\.result/)
})

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'

const executionListSource = readFileSync(resolve('src/views/ExecutionList.vue'), 'utf8')

test('execution route filters restore the complete task scope without clearing task type', () => {
  assert.match(executionListSource, /const nextSourceTaskID = firstQueryValue\(query\.source_task_id\)/)
  assert.match(executionListSource, /filters\.value\.source_task_id = nextSourceTaskID/)
  assert.match(executionListSource, /v-model="filters\.module"[\s\S]*@change="handleModuleChange"/)
  assert.doesNotMatch(executionListSource, /watch\(\s*\(\) => filters\.value\.module/)
})

test('execution route filters include exact UUID, task name and pagination state', () => {
  assert.match(executionListSource, /const nextTaskName = firstQueryValue\(query\.task_name\)/)
  assert.match(executionListSource, /const nextExecutionID = firstQueryValue\(query\.execution_id\)/)
  assert.match(executionListSource, /filters\.value\.task_name = nextTaskName/)
  assert.match(executionListSource, /filters\.value\.execution_id = nextExecutionID/)
  assert.match(executionListSource, /query\.page = String\(pagination\.value\.page\)/)
  assert.match(executionListSource, /query\.page_size = String\(pagination\.value\.page_size\)/)
})

test('execution tree node selection writes the selected UUID to the canonical route', () => {
  assert.match(executionListSource, /execution_id: node\.execution\.execution_id/)
  assert.match(executionListSource, /openExecutionTree\(data, executionID\)/)
})

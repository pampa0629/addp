import {
  createDevTask,
  executeDevTask,
  updateDevTask
} from './devTask'
import { buildWorkflowDevTaskPayload } from '@/utils/workflowDevTaskPayload'

export const saveWorkflowTask = (taskData) => {
  return createDevTask(buildWorkflowDevTaskPayload(taskData))
}

export const updateWorkflowTask = (id, taskData, version) => {
  return updateDevTask(id, { ...buildWorkflowDevTaskPayload({
    ...taskData,
    includeDevType: false
  }), version })
}

export const executeWorkflowTask = (id, inputs = {}) => {
  return executeDevTask(id, inputs)
}

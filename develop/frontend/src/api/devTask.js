import client from './client'

// 开发任务列表
export const listDevTasks = (params) => client.get('/develop/task-definitions', { params })

// 创建开发任务
export const createDevTask = (data) => client.post('/develop/task-definitions', data)

// 获取开发任务详情
export const getDevTask = (id) => client.get(`/develop/task-definitions/${id}`)

// 更新开发任务
export const updateDevTask = (id, data) => client.put(`/develop/task-definitions/${id}`, data)

// 获取算子工作流 content 中的存储引擎绑定
export const getWorkflowStorageEngineBindings = (id) => (
  client.get(`/develop/task-definitions/${id}/storage-engine-bindings`)
)

// 原子替换算子工作流 content 中指向旧引擎的全部 ResourceLocator
export const rebindWorkflowStorageEngine = (id, sourceEngineId, targetEngineId, version) => (
  client.put(`/develop/task-definitions/${id}/storage-engine-bindings/${sourceEngineId}`, {
    version, target_engine_id: targetEngineId
  })
)

// 删除开发任务
export const deleteDevTask = (id) => client.delete(`/develop/task-definitions/${id}`)

// 执行开发任务
export const executeDevTask = (id, parameters = {}) => (
  client.post(`/develop/task-definitions/${id}/execute`, { parameters })
)

// 获取可用资源列表
export const listEngines = (params) => client.get('/develop/engines', { params })

// A readable definition is not necessarily executable.
export const requireDevTaskExecutionContract = (task, unavailableMessage) => {
  if (!task?.execution_contract || task.execution_contract_error) {
    throw new Error(task?.execution_contract_error?.error || unavailableMessage)
  }
  return task.execution_contract
}

export const listTaskRevisions = (id, params) => client.get(`/develop/task-definitions/${id}/revisions`, { params })
export const getTaskRevision = (id, number) => client.get(`/develop/task-definitions/${id}/revisions/${number}`)
export const submitTaskRevision = (id, version, message) => client.post(`/develop/task-definitions/${id}/revisions`, { version, message })
export const restoreTaskRevision = (id, number, version) => client.post(`/develop/task-definitions/${id}/revisions/${number}/restore`, { version })

export const getTaskEnvironment = id => client.get(`/develop/task-definitions/${id}/environment-bindings`)
export const checkTaskEnvironment = (id, request) => client.post(`/develop/task-definitions/${id}/environment-binding-checks`, request)
export const saveTaskEnvironment = (id, request) => client.put(`/develop/task-definitions/${id}/environment-bindings`, request)

export const getReleaseHealth = (id, number) => client.get(`/develop/task-definitions/${id}/releases/${number}/health`)
export const listTaskReleases = (id, params) => client.get(`/develop/task-definitions/${id}/releases`, { params })
export const checkTaskRelease = (id, request) => client.post(`/develop/task-definitions/${id}/release-checks`, request)
export const changeTaskRelease = (id, request) => client.post(
  `/develop/task-definitions/${id}/${request.action === 'offline' ? 'release-withdrawals' : 'releases'}`, request)
export const runTaskRelease = (id, number) => client.post(`/develop/task-definitions/${id}/releases/${number}/executions`, {})

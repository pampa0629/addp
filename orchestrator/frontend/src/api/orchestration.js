import { createOrchestrationAPI } from '@common-ui'
import client from './client'

export default {
  ...createOrchestrationAPI(client),

  versions(id, before) {
    return client.get(`/orchestrator/orchestrations/${id}/versions`, { params: { before } })
  },
  version(id, number) {
    return client.get(`/orchestrator/orchestrations/${id}/versions/${number}`)
  },
  changeVersion(id, command) {
    return client.post(`/orchestrator/orchestrations/${id}/versions`, command)
  },
  runProduction(id, number) {
    return client.post(`/orchestrator/orchestrations/${id}/production/${number}`)
  },

  // 创建编排
  create(data) {
    return client.post('/orchestrator/orchestrations', data)
  },

  // 更新编排
  update(id, data) {
    return client.put(`/orchestrator/orchestrations/${id}`, data)
  },

  // 删除编排
  delete(id) {
    return client.delete(`/orchestrator/orchestrations/${id}`)
  },

  // 获取执行列表
  listExecutions(id, params) {
    return client.get(`/orchestrator/orchestrations/${id}/executions`, { params })
  },

  getExecutionByUUID(executionID, options) {
    return client.get(`/orchestrator/executions/${executionID}`, options)
  },

  // 获取执行详情
  getExecution(id, options = {}) {
    return client.get(`/orchestrator/orch-executions/${id}`, options)
  }
}

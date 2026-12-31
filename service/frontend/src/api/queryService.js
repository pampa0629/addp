import client from './client'
import queryExecutionClient from './queryExecutionClient'

export default {
  // 查询服务管理 API

  getProtectionOptions(source) {
    return client.post('/service/query-protection-options', source)
  },

  // 获取查询服务列表
  listServices(params) {
    return client.get('/service/query', { params })
  },

  // 搜索查询服务
  searchServices(params) {
    return client.get('/service/query', { params })
  },

  // 获取查询服务详情
  getService(id) {
    return client.get(`/service/query/${id}`)
  },

  previewExecutionQuery(id, request) {
    return client.post(`/service/query/${id}/execution-query`, request)
  },

  // 创建查询服务
  createService(data) {
    return client.post('/service/query', data)
  },

  // 更新查询服务
  updateService(id, data) {
    return client.put(`/service/query/${id}`, data)
  },

  saveDraft(id, data) {
    return client.put(`/service/query/${id}/draft`, data)
  },

  reviewDraft(id, data) {
    return client.post(`/service/query/${id}/draft/review`, data)
  },

  publishDraft(id, data) {
    return client.post(`/service/query/${id}/draft/publish`, data)
  },

  discardDraft(id, data) {
    return client.post(`/service/query/${id}/draft/discard`, data)
  },

  rebindMetricSource(id, data) {
    return client.put(`/service/query/${id}/metric-source`, data)
  },

  // 删除查询服务
  deleteService(id, version) {
    return client.delete(`/service/query/${id}`, { data: { version } })
  },

  checkSourceSnapshot(id) {
    return client.get(`/service/query/${id}/source-snapshot-diff`)
  },

  refreshSourceSnapshot(id, version) {
    return client.post(`/service/query/${id}/refresh-source-snapshot`, { version })
  },

  reissueSourceGrant(id, version) {
    return client.post(`/service/query/${id}/source-grant/reissue`, { version })
  },

  // REST 查询端点测试 API

  testQuery(endpoint, request) {
    return queryExecutionClient.post(endpoint, request)
  },

  testFeatures(endpoint) {
    return queryExecutionClient.get(endpoint)
  },

  // 数据源相关 API

  // 检测 SQL 查询结果的空间元数据
  detectSQLOutputContract(data) {
    return client.post('/service/sql/output-contract', data)
  },

  getQueryEngineSample(engineId) {
    return client.get(`/service/query-engines/${engineId}/sample-query`)
  },

  // 跨模块 API: 获取存储引擎列表（来自 System 模块）
  getStorageEngines() {
    return client.get('/system/engine-catalog/engines')
  }
}

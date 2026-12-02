import client from './client'

export default {
  // 瓦片服务管理 API

  listServingEngines() {
    return client.get('/service/tile/serving-engines')
  },

  // 获取瓦片服务列表
  listServices(params) {
    return client.get('/service/tile', { params })
  },

  // 搜索瓦片服务
  searchServices(params) {
    return client.get('/service/tile', { params })
  },

  // 获取瓦片服务详情
  getService(id) {
    return client.get(`/service/tile/${id}`)
  },

  // 创建瓦片服务
  createService(data) {
    return client.post('/service/tile', data)
  },

  // 更新瓦片服务
  updateService(id, data) {
    return client.put(`/service/tile/${id}`, data)
  },

  // 删除瓦片服务
  deleteService(id) {
    return client.delete(`/service/tile/${id}`)
  },

  // 图层管理 API

  // 添加图层
  addLayer(serviceId, data) {
    return client.post(`/service/tile-layers/${serviceId}`, data)
  },

  // 更新图层
  updateLayer(serviceId, layerId, data) {
    return client.put(`/service/tile-layers/${serviceId}/${layerId}`, data)
  },

  // 删除图层
  deleteLayer(serviceId, layerId) {
    return client.delete(`/service/tile-layers/${serviceId}/${layerId}`)
  },

  // 跨模块 API: 获取存储引擎列表（来自 System 模块）
  getStorageEngines() {
    return client.get('/system/engine-catalog/engines')
  }
}

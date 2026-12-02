import client from './client'
import { assertQueryOperation } from '../utils/serviceOperation.mjs'
export const listConsumerServices = (params) => client.get('/api/v1/service/consumer/services', { params })
export const getConsumerDescriptor = (ref) => client.get(`/api/v1/service/consumer/services/${ref.service_type}/${ref.service_id}`)
export const executeDescriptorOperation = (descriptor, body, options = {}) => {
  const queryOperation = assertQueryOperation(descriptor.operations.find(item => item.key === 'query'))
  return client.post(new URL(queryOperation.path, descriptor.published_origin).href, body, {
    headers: { 'X-ADDP-Query-Intent': options.intent || 'query' },
    responseType: options.responseType
  })
}

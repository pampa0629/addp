import { createAPIClient } from '@common-ui'
import { useAuthStore } from '../store/auth'
import { buildSourceReadRequestPayload } from '../sourceReadRequest'

// System 持有 Business 原件读取权限。Knowledge 只传当前用户令牌和资源定位，
// 不保存引擎凭据，也不绕过 System/Meta 的实时授权复核。
export const knowledgeSource = createAPIClient(useAuthStore, {
  moduleName: 'Knowledge',
  baseURL: '/api/v1/system',
  timeout: 30_000
})

export function createSourceReadRequest(payload, options) {
  const request = buildSourceReadRequestPayload(payload)
  if (!request) throw new Error('invalid_source_read_request')
  return knowledgeSource.post('/source-read-requests', request, options)
}

export function getSourceReadRequest(requestId, options) {
  return knowledgeSource.get('/source-read-requests/' + encodeURIComponent(requestId), options)
}

export function cancelSourceReadRequest(requestId, options) {
  return knowledgeSource.delete('/source-read-requests/' + encodeURIComponent(requestId), options)
}

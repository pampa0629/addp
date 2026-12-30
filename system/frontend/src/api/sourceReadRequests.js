import client from './client'

export const sourceReadRequestsAPI = {
  list: (params = {}) => client.get('/system/source-read-requests', { params }),
  approve: (requestID, reason) => client.post(`/system/source-read-requests/${encodeURIComponent(requestID)}/approve`, { reason }),
  reject: (requestID, reason) => client.post(`/system/source-read-requests/${encodeURIComponent(requestID)}/reject`, { reason })
}


import { createAPIClient } from '@common-ui'
import { useAuthStore } from '../store/auth'

const client = createAPIClient(() => useAuthStore(), {
  moduleName: 'OneMap',
  baseURL: '',
  extractData: false,
})

export const listConsumerServices = (params) => client.get('/api/v1/service/consumer/services', { params })
export const getConsumerDescriptor = (ref) => client.get(`/api/v1/service/consumer/services/${ref.service_type}/${ref.service_id}`)
export const listPortalApplications = () => client.get('/api/v1/portal/my/applications')
export const getPortalAssetDetail = (assetId) => client.get(`/api/v1/portal/assets/${assetId}`)

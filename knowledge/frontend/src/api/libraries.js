import { createAPIClient } from '@common-ui'
import { useAuthStore } from '../store/auth'

export const libraries = createAPIClient(useAuthStore, {
  moduleName: 'Knowledge',
  baseURL: '/api/v1/knowledge/libraries'
})

import { createAPIClient } from '@common-ui'
import { useAuthStore } from '../store/auth'

export const libraries = createAPIClient(useAuthStore, {
  moduleName: 'Knowledge',
  baseURL: '/api/v1/knowledge/libraries'
})

export function linkDocument(path, format, options) {
  if (!['pdf', 'text', 'markdown'].includes(format)) throw new Error('unsupported_document_format')
  const target = format === 'pdf' ? path : path + '/text-link'
  return libraries.post(target, null, { ...options, timeout: 120000 })
}

export function currentLibraryRole(members, context) {
  const id = context?.context?.tenant_membership_id
  if (id == null || !Array.isArray(members)) return
  return members.find(row => String(row.membership) === String(id))?.role
}

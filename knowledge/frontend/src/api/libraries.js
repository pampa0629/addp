import { createAPIClient } from '@common-ui'
import { useAuthStore } from '../store/auth'

const libraryAPI = {
  moduleName: 'Knowledge',
  baseURL: '/api/v1/knowledge/libraries'
}

export const libraries = createAPIClient(useAuthStore, libraryAPI)

// Never replay a one-shot submission after a 401. The user can check the batch first.
const submissions = createAPIClient(useAuthStore, { ...libraryAPI, enableRefresh: false })

export function submitBackgroundIndex(library, body, options) {
  return submissions.post('/' + library + '/background-indexing', body, {
    ...options, timeout: 120000, validateStatus: status => status === 202
  })
}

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

export function publishGitSync(path, generation, options) {
  return submissions.post(path + '/generations/' + generation + '/git-publication', null, {
    ...options, timeout: 120000, validateStatus: status => status === 201
  })
}

export function stopGitSync(path, revision, options) {
  return submissions.delete(path + '/git-publication/' + revision, {
    ...options, validateStatus: status => status === 204
  })
}

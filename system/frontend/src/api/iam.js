import client, { explicitWriteClient } from './client'

function list(path, params) {
  return client.get(path, { params })
}

async function listAll(path, params = {}) {
  const rows = []
  let page = 1
  let totalPages = 1
  do {
    const result = await list(path, { ...params, page, page_size: 100 })
    rows.push(...(result.data || []))
    totalPages = result.total_pages || 1
    page += 1
  } while (page <= totalPages)
  return rows
}

function exportAudit(path, params) {
  return client.get(path, { params, responseType: 'blob' })
}

const emergencyPath = scope => `/system/${scope}/emergency_session_requests`

export const iamAPI = {
  self: {
    organization: () => client.get('/system/users/me/organization'),
    changePassword: (data) => client.put('/system/users/me/password', data)
  },
  mfa: {
    status: () => client.get('/system/auth/mfa'),
    beginEnrollment: (currentPassword) => client.post('/system/auth/mfa/totp-enrollments', {
      current_password: currentPassword
    }, { withCredentials: true }),
    completeEnrollment: (enrollmentToken, code) => client.post('/system/auth/mfa/totp-enrollment-verifications', {
      enrollment_token: enrollmentToken,
      code
    }, { withCredentials: true }),
    beginStepUp: (signal) => explicitWriteClient.post('/system/auth/mfa/step-up-challenges', null, { withCredentials: true, signal }),
    completeStepUp: (challengeToken, code, signal) => explicitWriteClient.post('/system/auth/mfa/step-up-verifications', {
      challenge_token: challengeToken,
      code
    }, { withCredentials: true, signal })
  },
  platformTenants: {
    list: (params) => list('/system/platform/tenants', params),
    listAdministratorCandidates: (params) => list('/system/platform/tenant_administrator_candidates', params),
    create: (data) => client.post('/system/platform/tenants', data),
    initialize: (id, initialAdministratorPrincipalId) => client.post(`/system/platform/tenants/${id}/initialization`, {
      initial_administrator_principal_id: initialAdministratorPrincipalId
    }),
    update: (id, data) => client.put(`/system/platform/tenants/${id}`, data),
    suspend: (id, reason) => client.post(`/system/platform/tenants/${id}/suspend`, { reason }),
    restore: (id, reason) => client.post(`/system/platform/tenants/${id}/restore`, { reason }),
    close: (id, reason) => client.post(`/system/platform/tenants/${id}/close`, { reason })
  },
  platformUsers: {
    list: (params) => list('/system/platform/users', params),
    create: (data) => client.post('/system/platform/users', data),
    update: (id, data) => client.put(`/system/platform/users/${id}`, data),
    resetPassword: (id, data) => client.post(`/system/platform/users/${id}/reset-password`, data),
    resetMFA: (id, data) => client.post(`/system/platform/users/${id}/reset-mfa`, data),
    securityLock: (id, data) => explicitWriteClient.post(`/system/platform/users/${id}/security-lock`, data),
    securityUnlock: (id, data) => explicitWriteClient.post(`/system/platform/users/${id}/security-unlock`, data),
    suspend: (id, data) => client.post(`/system/platform/users/${id}/suspend`, data),
    reactivate: (id, data) => client.post(`/system/platform/users/${id}/reactivate`, data)
  },
  administratorChanges: {
    candidates: (params) => list('/system/platform/administrator_changes/candidates', params),
    list: (params) => list('/system/platform/administrator_changes', params),
    create: (data) => client.post('/system/platform/administrator_changes', data),
    approve: (id, version, reason) => client.post(`/system/platform/administrator_changes/${id}/approve`, { version, reason }),
    reject: (id, version, reason) => client.post(`/system/platform/administrator_changes/${id}/reject`, { version, reason }),
    cancel: (id, version, reason) => client.post(`/system/platform/administrator_changes/${id}/cancel`, { version, reason })
  },
  emergencySessions: {
    list: (scope, params) => list(emergencyPath(scope), params),
    get: (scope, id) => client.get(`${emergencyPath(scope)}/${id}`),
    create: (payload, signal) => explicitWriteClient.post(emergencyPath('tenant'), payload, { signal }),
    approve: (id, payload, signal) => explicitWriteClient.post(`${emergencyPath('platform')}/${id}/approve`, payload, { signal }),
    reject: (id, payload, signal) => explicitWriteClient.post(`${emergencyPath('platform')}/${id}/reject`, payload, { signal }),
    revoke: (id, payload, signal) => explicitWriteClient.post(`${emergencyPath('platform')}/${id}/revoke`, payload, { signal }),
    cancel: (id, payload, signal) => explicitWriteClient.post(`${emergencyPath('tenant')}/${id}/cancel`, payload, { signal }),
    execute: (id, payload, signal) => explicitWriteClient.post(`${emergencyPath('tenant')}/${id}/execute`, payload, { signal })
  },
  memberships: {
    list: (params) => list('/system/tenant/memberships', params),
    listAll: (params) => listAll('/system/tenant/memberships', params),
    update: (id, expiresAt) => client.put(`/system/tenant/memberships/${id}`, { expires_at: expiresAt }),
    suspend: (id, reason) => client.post(`/system/tenant/memberships/${id}/suspend`, { reason }),
    restore: (id, reason) => client.post(`/system/tenant/memberships/${id}/restore`, { reason }),
    close: (id, reason) => client.post(`/system/tenant/memberships/${id}/close`, { reason })
  },
  departments: {
    list: (params) => list('/system/tenant/departments', params),
    listAll: (params) => listAll('/system/tenant/departments', params),
    get: (id) => client.get(`/system/tenant/departments/${id}`),
    create: (data) => client.post('/system/tenant/departments', data),
    update: (id, data) => client.put(`/system/tenant/departments/${id}`, data),
    disable: (id, version, reason) => client.post(`/system/tenant/departments/${id}/disable`, { version, reason }),
    restore: (id, version, reason) => client.post(`/system/tenant/departments/${id}/restore`, { version, reason }),
    listMemberships: (id, params) => list(`/system/tenant/departments/${id}/memberships`, params),
    createMembership: (id, data) => client.post(`/system/tenant/departments/${id}/memberships`, data),
    updateMembership: (id, membershipId, data) => client.put(`/system/tenant/departments/${id}/memberships/${membershipId}`, data),
    closeMembership: (id, membershipId, version, reason) => client.post(`/system/tenant/departments/${id}/memberships/${membershipId}/close`, { version, reason })
  },
  projectGroups: {
    list: (params) => list('/system/tenant/project_groups', params),
    listAll: (params) => listAll('/system/tenant/project_groups', params),
    get: (id) => client.get(`/system/tenant/project_groups/${id}`),
    create: (data) => client.post('/system/tenant/project_groups', data),
    update: (id, data) => client.put(`/system/tenant/project_groups/${id}`, data),
    close: (id, version, reason) => client.post(`/system/tenant/project_groups/${id}/close`, { version, reason }),
    listMemberships: (id, params) => list(`/system/tenant/project_groups/${id}/memberships`, params),
    createMembership: (id, data) => client.post(`/system/tenant/project_groups/${id}/memberships`, data),
    updateMembership: (id, membershipId, data) => client.put(`/system/tenant/project_groups/${id}/memberships/${membershipId}`, data),
    closeMembership: (id, membershipId, version, reason) => client.post(`/system/tenant/project_groups/${id}/memberships/${membershipId}/close`, { version, reason })
  },
  oauthClients: {
    list: (params) => list('/system/tenant/oauth_clients', params),
    get: (clientId) => client.get(`/system/tenant/oauth_clients/${clientId}`),
    create: (data) => client.post('/system/tenant/oauth_clients', data),
    update: (clientId, data) => client.put(`/system/tenant/oauth_clients/${clientId}`, data),
    suspend: (clientId, version, reason) => client.post(`/system/tenant/oauth_clients/${clientId}/suspend`, { version, reason }),
    restore: (clientId, version, reason) => client.post(`/system/tenant/oauth_clients/${clientId}/restore`, { version, reason })
  },
  serviceAccounts: {
    list: (params) => list('/system/tenant/service_accounts', params),
    get: (id) => client.get(`/system/tenant/service_accounts/${id}`),
    create: (data) => client.post('/system/tenant/service_accounts', data),
    update: (id, data) => client.put(`/system/tenant/service_accounts/${id}`, data),
    suspend: (id, version, reason) => client.post(`/system/tenant/service_accounts/${id}/suspend`, { version, reason }),
    restore: (id, version, reason) => client.post(`/system/tenant/service_accounts/${id}/restore`, { version, reason }),
    rotateSecret: (id, version, reason) => client.post(`/system/tenant/service_accounts/${id}/rotate-secret`, { version, reason })
  },
  invitations: {
    list: (params) => list('/system/tenant/invitations', params),
    create: (email) => client.post('/system/tenant/invitations', { email }),
    revoke: (id) => client.post(`/system/tenant/invitations/${id}/revoke`)
  },
  tenantRoles: {
    list: () => list('/system/tenant/roles'),
    listAssignablePermissions: () => list('/system/tenant/role_permissions'),
    create: (data) => client.post('/system/tenant/roles', data),
    update: (id, data) => client.put(`/system/tenant/roles/${id}`, data),
    remove: (id, reason) => client.delete(`/system/tenant/roles/${id}`, { data: { reason } })
  },
  tenantRoleAssignments: {
    list: (params) => list('/system/tenant/role_assignments', params),
    listAll: (params) => listAll('/system/tenant/role_assignments', params),
    get: (id) => client.get(`/system/tenant/role_assignments/${id}`),
    create: (data) => client.post('/system/tenant/role_assignments', data),
    revoke: (id, reason) => client.post(`/system/tenant/role_assignments/${id}/revoke`, { reason })
  },
  audit: {
    list: (scope, params) => list(`/system/${scope}/audit/events`, params),
    summary: (scope, params) => client.get(`/system/${scope}/audit/events/summary`, { params }),
    trends: (scope, params) => client.get(`/system/${scope}/audit/events/trends`, { params }),
    export: (scope, params) => exportAudit(`/system/${scope}/audit/events/export`, params)
  }
}

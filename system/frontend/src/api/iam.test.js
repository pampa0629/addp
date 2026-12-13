import { beforeEach, describe, expect, it, vi } from 'vitest'

const client = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn()
}))

const explicitWriteClient = vi.hoisted(() => ({ post: vi.fn() }))

vi.mock('./client', () => ({ default: client, explicitWriteClient }))

import { iamAPI } from './iam'

describe('IAM management API contract', () => {
  beforeEach(() => vi.clearAllMocks())

  it('current organization never sends a client-selected identity', () => {
    iamAPI.self.organization()
    expect(client.get).toHaveBeenCalledWith('/system/users/me/organization')
  })

  it('collects all assignment pages with member and validity filters without returning partial failures', async () => {
    const filters = { membership_id: '9', principal_type: 'user', effective_state: 'effective' }
    client.get.mockResolvedValueOnce({ data: [{ id: '1' }], total_pages: 2 })
      .mockResolvedValueOnce({ data: [{ id: '2' }], total_pages: 2 })
    await expect(iamAPI.tenantRoleAssignments.listAll(filters)).resolves.toEqual([{ id: '1' }, { id: '2' }])
    for (const page of [1, 2]) expect(client.get).toHaveBeenNthCalledWith(page, '/system/tenant/role_assignments', {
      params: { ...filters, page, page_size: 100 }
    })
    client.get.mockResolvedValueOnce({ data: [{ id: '1' }], total_pages: 2 }).mockRejectedValueOnce(new Error('page failed'))
    await expect(iamAPI.tenantRoleAssignments.listAll(filters)).rejects.toThrow('page failed')
  })

  it('collects every tenant membership page for member selectors', async () => {
    client.get
      .mockResolvedValueOnce({ data: [{ id: '1' }], total_pages: 2 })
      .mockResolvedValueOnce({ data: [{ id: '2' }], total_pages: 2 })

    await expect(iamAPI.memberships.listAll({ status: 'active' })).resolves.toEqual([{ id: '1' }, { id: '2' }])
    expect(client.get).toHaveBeenNthCalledWith(1, '/system/tenant/memberships', {
      params: { status: 'active', page: 1, page_size: 100 }
    })
    expect(client.get).toHaveBeenNthCalledWith(2, '/system/tenant/memberships', {
      params: { status: 'active', page: 2, page_size: 100 }
    })
  })

  it('collects every organization page for assignment scope selectors', async () => {
    client.get
      .mockResolvedValueOnce({ data: [{ id: '3', code: 'research' }], total_pages: 2 })
      .mockResolvedValueOnce({ data: [{ id: '4', code: 'operations' }], total_pages: 2 })
      .mockResolvedValueOnce({ data: [{ id: '5', code: 'joint_project' }], total_pages: 1 })

    await expect(iamAPI.departments.listAll()).resolves.toEqual([
      { id: '3', code: 'research' },
      { id: '4', code: 'operations' }
    ])
    await expect(iamAPI.projectGroups.listAll()).resolves.toEqual([{ id: '5', code: 'joint_project' }])

    expect(client.get).toHaveBeenNthCalledWith(1, '/system/tenant/departments', {
      params: { page: 1, page_size: 100 }
    })
    expect(client.get).toHaveBeenNthCalledWith(2, '/system/tenant/departments', {
      params: { page: 2, page_size: 100 }
    })
    expect(client.get).toHaveBeenNthCalledWith(3, '/system/tenant/project_groups', {
      params: { page: 1, page_size: 100 }
    })
  })

  it('creates and initializes tenants through the platform tenant path', () => {
    iamAPI.platformTenants.listAdministratorCandidates({ search: 'alice' })
    iamAPI.platformTenants.create({
      code: 'research',
      name: 'Research',
      initial_administrator_principal_id: '42'
    })
    iamAPI.platformTenants.initialize('1', '42')

    expect(client.get).toHaveBeenCalledWith('/system/platform/tenant_administrator_candidates', {
      params: { search: 'alice' }
    })
    expect(client.post).toHaveBeenNthCalledWith(1, '/system/platform/tenants', {
      code: 'research',
      name: 'Research',
      initial_administrator_principal_id: '42'
    })
    expect(client.post).toHaveBeenNthCalledWith(2, '/system/platform/tenants/1/initialization', {
      initial_administrator_principal_id: '42'
    })
  })

  it('uses the single tenant role and assignment API family', () => {
    const role = { role_key: 'custom.reader', permission_keys: ['asset.category.read'] }
    iamAPI.tenantRoles.list()
    iamAPI.tenantRoles.listAssignablePermissions()
    iamAPI.tenantRoles.create(role)
    iamAPI.tenantRoles.update('7', role)
    iamAPI.tenantRoles.remove('7', 'retired')
    iamAPI.tenantRoleAssignments.list({ membership_id: '9', effective_state: 'effective' })
    iamAPI.tenantRoleAssignments.get('11')
    iamAPI.tenantRoleAssignments.create({ membership_id: '9', role_ids: ['7', '8'] })
    iamAPI.tenantRoleAssignments.revoke('11', 'rotation')

    expect(client.get).toHaveBeenNthCalledWith(1, '/system/tenant/roles', { params: undefined })
    expect(client.get).toHaveBeenNthCalledWith(2, '/system/tenant/role_permissions', { params: undefined })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/roles', role)
    expect(client.put).toHaveBeenCalledWith('/system/tenant/roles/7', role)
    expect(client.delete).toHaveBeenCalledWith('/system/tenant/roles/7', { data: { reason: 'retired' } })
    expect(client.get).toHaveBeenNthCalledWith(3, '/system/tenant/role_assignments', {
		params: { membership_id: '9', effective_state: 'effective' }
    })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/role_assignments', {
      membership_id: '9', role_ids: ['7', '8']
    })
    expect(client.get).toHaveBeenCalledWith('/system/tenant/role_assignments/11')
    expect(client.post).toHaveBeenCalledWith('/system/tenant/role_assignments/11/revoke', { reason: 'rotation' })
  })

  it('uses the versioned tenant organization API families', () => {
    iamAPI.departments.list({ status: 'active' })
    iamAPI.departments.update('3', { parent_id: null, name: 'Research', version: 2 })
    iamAPI.departments.disable('3', 3, 'reorganization')
    iamAPI.departments.createMembership('3', { tenant_membership_id: '9', membership_type: 'primary', relation_role: 'leader' })
    iamAPI.departments.closeMembership('3', '12', 4, 'transfer')
    iamAPI.projectGroups.list({ status: 'active' })
    iamAPI.projectGroups.update('5', { name: 'Joint Project', description: '', status: 'active', version: 2 })
    iamAPI.projectGroups.close('5', 3, 'completed')
    iamAPI.projectGroups.createMembership('5', { tenant_membership_id: '9', relation_role: 'member' })
    iamAPI.projectGroups.closeMembership('5', '14', 2, 'completed')

    expect(client.get).toHaveBeenNthCalledWith(1, '/system/tenant/departments', { params: { status: 'active' } })
    expect(client.put).toHaveBeenCalledWith('/system/tenant/departments/3', { parent_id: null, name: 'Research', version: 2 })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/departments/3/disable', { version: 3, reason: 'reorganization' })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/departments/3/memberships', { tenant_membership_id: '9', membership_type: 'primary', relation_role: 'leader' })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/departments/3/memberships/12/close', { version: 4, reason: 'transfer' })
    expect(client.get).toHaveBeenNthCalledWith(2, '/system/tenant/project_groups', { params: { status: 'active' } })
    expect(client.put).toHaveBeenCalledWith('/system/tenant/project_groups/5', { name: 'Joint Project', description: '', status: 'active', version: 2 })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/project_groups/5/close', { version: 3, reason: 'completed' })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/project_groups/5/memberships', { tenant_membership_id: '9', relation_role: 'member' })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/project_groups/5/memberships/14/close', { version: 2, reason: 'completed' })
  })

  it('uses the tenant-owned external OAuth client API family', () => {
    const definition = { display_name: 'Research BI', redirect_uris: ['https://bi.example.com/oauth/callback'] }
    iamAPI.oauthClients.list({ status: 'active' })
    iamAPI.oauthClients.create(definition)
    iamAPI.oauthClients.update('addp_ext_client', { ...definition, version: 2 })
    iamAPI.oauthClients.suspend('addp_ext_client', 3, 'connector retired')
    iamAPI.oauthClients.restore('addp_ext_client', 4, 'connector approved again')

    expect(client.get).toHaveBeenCalledWith('/system/tenant/oauth_clients', { params: { status: 'active' } })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/oauth_clients', definition)
    expect(client.put).toHaveBeenCalledWith('/system/tenant/oauth_clients/addp_ext_client', { ...definition, version: 2 })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/oauth_clients/addp_ext_client/suspend', { version: 3, reason: 'connector retired' })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/oauth_clients/addp_ext_client/restore', { version: 4, reason: 'connector approved again' })
  })

  it('uses the tenant-owned service account aggregate API family', () => {
    const definition = { name: 'Nightly Loader', description: 'Imports research files' }
    iamAPI.serviceAccounts.list({ status: 'active' })
    iamAPI.serviceAccounts.create(definition)
    iamAPI.serviceAccounts.update('41', { ...definition, version: 2 })
    iamAPI.serviceAccounts.suspend('41', 3, 'pipeline paused')
    iamAPI.serviceAccounts.restore('41', 4, 'pipeline resumed')
    iamAPI.serviceAccounts.rotateSecret('41', 5, 'scheduled rotation')

    expect(client.get).toHaveBeenCalledWith('/system/tenant/service_accounts', { params: { status: 'active' } })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/service_accounts', definition)
    expect(client.put).toHaveBeenCalledWith('/system/tenant/service_accounts/41', { ...definition, version: 2 })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/service_accounts/41/suspend', { version: 3, reason: 'pipeline paused' })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/service_accounts/41/restore', { version: 4, reason: 'pipeline resumed' })
    expect(client.post).toHaveBeenCalledWith('/system/tenant/service_accounts/41/rotate-secret', { version: 5, reason: 'scheduled rotation' })
  })

  it('binds security decisions to the observed user version without token replay', () => {
    const payload = { reason: 'incident', authorization_version: '19' }
    iamAPI.platformUsers.securityLock('4', payload)
    iamAPI.platformUsers.securityUnlock('4', payload)
    expect(explicitWriteClient.post).toHaveBeenCalledWith('/system/platform/users/4/security-lock', payload)
    expect(explicitWriteClient.post).toHaveBeenCalledWith('/system/platform/users/4/security-unlock', payload)
    expect(client.post).not.toHaveBeenCalled()
  })

  it('resets an ordinary local account through the governed platform path', () => {
    const request = { new_password: 'new-secret', reason: 'user lost password' }

    iamAPI.platformUsers.resetPassword('4', request)

    expect(client.post).toHaveBeenCalledWith('/system/platform/users/4/reset-password', request)
  })

  it('resets an ordinary user authenticator through the governed platform path', () => {
    const request = { reason: 'user lost authenticator' }

    iamAPI.platformUsers.resetMFA('4', request)

    expect(client.post).toHaveBeenCalledWith('/system/platform/users/4/reset-mfa', request)
  })

  it('uses the single authenticated MFA enrollment and step-up path', () => {
    iamAPI.mfa.status()
    iamAPI.mfa.beginEnrollment('current-password')
    iamAPI.mfa.completeEnrollment('addp_mfe_token', '123456')
    iamAPI.mfa.beginStepUp()
    iamAPI.mfa.completeStepUp('addp_mfc_token', '654321')

    expect(client.get).toHaveBeenCalledWith('/system/auth/mfa')
    expect(client.post).toHaveBeenNthCalledWith(1, '/system/auth/mfa/totp-enrollments', {
      current_password: 'current-password'
    }, { withCredentials: true })
    expect(client.post).toHaveBeenNthCalledWith(2, '/system/auth/mfa/totp-enrollment-verifications', {
      enrollment_token: 'addp_mfe_token', code: '123456'
    }, { withCredentials: true })
    expect(explicitWriteClient.post).toHaveBeenNthCalledWith(1, '/system/auth/mfa/step-up-challenges', null, { withCredentials: true, signal: undefined })
    expect(explicitWriteClient.post).toHaveBeenNthCalledWith(2, '/system/auth/mfa/step-up-verifications', {
      challenge_token: 'addp_mfc_token', code: '654321'
    }, { withCredentials: true, signal: undefined })
  })
})

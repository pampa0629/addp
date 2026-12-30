import { beforeEach, describe, expect, it, vi } from 'vitest'

import client from './client'
import { sourceReadRequestsAPI } from './sourceReadRequests'

vi.mock('./client', () => ({
  default: { get: vi.fn(), post: vi.fn() }
}))

describe('source read requests API', () => {
  beforeEach(() => {
    client.get.mockReset()
    client.post.mockReset()
  })

  it('lists requests with the selected engine and status', async () => {
    const params = { engine_id: '39', status: 'pending', page: 1, page_size: 20 }
    await sourceReadRequestsAPI.list(params)
    expect(client.get).toHaveBeenCalledWith('/system/source-read-requests', { params })
  })

  it('uses canonical approve and reject endpoints', async () => {
    await sourceReadRequestsAPI.approve('request-1', 'verified')
    await sourceReadRequestsAPI.reject('request-2', 'insufficient basis')
    expect(client.post.mock.calls).toEqual([
      ['/system/source-read-requests/request-1/approve', { reason: 'verified' }],
      ['/system/source-read-requests/request-2/reject', { reason: 'insufficient basis' }]
    ])
  })
})


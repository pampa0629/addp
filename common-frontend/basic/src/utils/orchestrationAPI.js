// Public Orchestrator API; authentication and language belong to the host client.
export const createOrchestrationAPI = client => ({
  versions(id, before) {
    return client.get(`/orchestrator/orchestrations/${id}/versions`, { params: { before } })
  },
  version(id, number) {
    return client.get(`/orchestrator/orchestrations/${id}/versions/${number}`)
  },
  impacts: (module, id) => client.get(`/orchestrator/production-dependencies/${module}/${id}`),
  list: () => client.get('/orchestrator/orchestrations'),
  get: id => client.get(`/orchestrator/orchestrations/${id}`),
  execute: id => client.post(`/orchestrator/orchestrations/${id}/execute`)
})

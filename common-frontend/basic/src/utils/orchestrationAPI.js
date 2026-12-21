// Public Orchestrator API; authentication and language belong to the host client.
export const createOrchestrationAPI = client => ({
  versions(id, before) {
    return client.get(`/orchestrator/orchestrations/${id}/versions`, { params: { before } })
  },
  version(id, number) {
    return client.get(`/orchestrator/orchestrations/${id}/versions/${number}`)
  },
  releaseHealth: (id, number) => client.get(`/orchestrator/orchestrations/${id}/releases/${number}/health`),
  upgradeRelease: (id, command) => client.post(`/orchestrator/orchestrations/${id}/release-upgrades`, command),
  impacts: (module, id) => client.get(`/orchestrator/production-dependencies/${module}/${id}`),
  list: () => client.get('/orchestrator/orchestrations'),
  get: id => client.get(`/orchestrator/orchestrations/${id}`),
  execute: id => client.post(`/orchestrator/orchestrations/${id}/execute`)
})

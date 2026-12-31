import client from './client'

const base = '/api/v1/workbench/application_workspaces'

export const createApplicationWorkspace = (body) => client.post(base, body)
export const validateApplicationArtifact = (workspaceID, body) => client.post(`${base}/${encodeURIComponent(workspaceID)}/artifacts/validate`, body)
export const importApplicationArtifact = (workspaceID, body) => client.post(`${base}/${encodeURIComponent(workspaceID)}/artifacts/import`, body)

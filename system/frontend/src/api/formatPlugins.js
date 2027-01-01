import client, { explicitWriteClient } from './client'

const releasesPath = '/system/platform/format-releases'
const activationsPath = '/system/tenant/format-activations'

export const formatPluginsAPI = {
  listReleases: (params, signal) => client.get(releasesPath, { params, signal }),
  registerHost: body => explicitWriteClient.post(`${releasesPath}/hosts`, body),
  listHosts: signal => client.get(`${releasesPath}/hosts`, { signal }),
  listPlatformCapabilities: signal => client.get('/system/platform/format-releases/capabilities', { signal }),
  listChoices: (params, signal) => client.get(activationsPath, { params, signal }),
  listTenantCapabilities: signal => client.get('/system/tenant/format-activations/capabilities', { signal }),
  approve: body => explicitWriteClient.put(releasesPath, body),
  withdraw: (pluginID, version) => explicitWriteClient.delete(`${releasesPath}/${encodeURIComponent(pluginID)}`, { params: { version } }),
  enable: (formatID, body) => explicitWriteClient.put(`${activationsPath}/${encodeURIComponent(formatID)}`, body),
  disable: formatID => explicitWriteClient.delete(`${activationsPath}/${encodeURIComponent(formatID)}`)
}

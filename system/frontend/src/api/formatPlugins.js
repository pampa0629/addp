import client, { explicitWriteClient } from './client'

const releasesPath = '/system/platform/format-releases'
const activationsPath = '/system/tenant/format-activations'

export const formatPluginsAPI = {
  listReleases: (params, signal) => client.get(releasesPath, { params, signal }),
  listHosts: signal => client.get(`${releasesPath}/hosts`, { signal }),
  listChoices: (params, signal) => client.get(activationsPath, { params, signal }),
  approve: body => explicitWriteClient.put(releasesPath, body),
  withdraw: (pluginID, version) => explicitWriteClient.delete(`${releasesPath}/${encodeURIComponent(pluginID)}`, { params: { version } }),
  enable: (formatID, body) => explicitWriteClient.put(`${activationsPath}/${encodeURIComponent(formatID)}`, body),
  disable: formatID => explicitWriteClient.delete(`${activationsPath}/${encodeURIComponent(formatID)}`)
}

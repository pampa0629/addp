import client from './client'

export const listServingEngines = serviceType =>
  client.get('/service/serving-engines', { params: { service_type: serviceType } })

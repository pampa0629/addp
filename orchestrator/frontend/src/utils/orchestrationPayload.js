export function buildOrchestrationPayload(source = {}) {
  return {
    name: source.name || '',
    description: source.description || '',
    steps: Array.isArray(source.steps) ? source.steps : [],
    editor_layout: source.editor_layout?.nodes ? { nodes: source.editor_layout.nodes } : {},
    enabled: source.enabled === true,
    schedule: source.schedule || '',
    ...(source.business_period ? {
      business_period: source.business_period,
      business_timezone: source.business_timezone
    } : {})
  }
}

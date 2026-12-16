import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listSemanticProfiles } from '@/api/operator'
import { useAuthStore } from '@/store/auth'

export const semanticScales = [1, 2, 4]

export const segmentationOperators = ['semantic_segment', 'instance_segment']

export function segmentationTemplate(operator) {
  const segmentId = `${operator}_1`
  return { tasks: [
    { id: 'raster_load_1', operator: 'raster_load', depends_on: [], params: {} },
    {
      id: segmentId, operator, depends_on: ['raster_load_1'],
      params: { image: { $ref: 'raster_load_1', port: 'result' }, scale: 1 }
    },
    {
      id: 'raster_save_1', operator: 'raster_save', depends_on: [segmentId],
      params: { input_raster: { $ref: segmentId, port: 'result' }, write_mode: 'create' }
    }
  ] }
}

export function useSemanticWorkflow(engine, operators, workflow, resetValidation) {
  const auth = useAuthStore()
  const { t } = useI18n()
  const enabled = computed(() => engine.value?.engine_type === 'ai_workflow')
  const templates = computed(() => {
    if (!enabled.value || workflow.value.tasks.length) return []
    const available = name => operators.value.some(op => op.name === name && op.engine_type === 'ai_workflow')
    return available('raster_load') && available('raster_save') ? segmentationOperators.filter(available) : []
  })
  const canRead = computed(() => auth.hasPermission('inference.model_label.read'))
  const tenant = computed(() => auth.authContext?.context?.tenant_id)
  const profiles = ref([])
  const status = ref('')
  let revision = 0

  async function refresh() {
    const request = ++revision
    profiles.value = []
    status.value = ''
    if (!enabled.value) return
    resetValidation()
    if (!tenant.value || !canRead.value) {
      status.value = 'denied'
      return
    }
    status.value = 'loading'
    try {
      const result = await listSemanticProfiles()
      if (request !== revision) return
      if (!Array.isArray(result)) throw new TypeError()
      profiles.value = result
      status.value = result.length ? '' : 'empty'
    } catch (error) {
      if (request === revision) status.value = error.response?.status === 403 ? 'denied' : 'failed'
    }
  }

  watch([() => enabled.value && engine.value.id, tenant, canRead], refresh, { immediate: true })

  const catalog = computed(() => enabled.value ? { profiles: profiles.value, status: status.value } : null)

  function semanticIssues(definition) {
    const issues = []
    if (!enabled.value) return issues
    definition.tasks.forEach(({ operator, params }, index) => {
      if (!segmentationOperators.includes(operator)) return
      function issue(name, code) {
        issues.push({
          code, path: `workflow_definition.tasks[${index}].params.${name}`,
          message: t(`develop.semantic.${code}`)
        })
      }
      if (params.model_profile_id && !profiles.value.some(p => p.id === params.model_profile_id)) {
        issue('model_profile_id', status.value || 'unavailable')
      }
      if (params.scale !== undefined && !semanticScales.includes(params.scale)) issue('scale', 'invalidScale')
      if (params.threshold !== undefined && !(typeof params.threshold === 'number' && params.threshold > 0 && params.threshold < 1)) {
        issue('threshold', 'invalidThreshold')
      }
    })
    return issues
  }

  return { templates, catalog, refresh, semanticIssues }
}

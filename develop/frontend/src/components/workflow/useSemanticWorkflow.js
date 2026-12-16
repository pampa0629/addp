import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listSemanticProfiles } from '@/api/operator'
import { useAuthStore } from '@/store/auth'

export const semanticScales = [1, 2, 4]

export const segmentationOperators = ['semantic_segment', 'instance_segment', 'building_review']

export function segmentationTemplate(operator) {
  const review = operator === 'building_review'
  const segmentId = `${operator}_1`
  const save = review ? 'candidate_save' : 'raster_save'
  const loaders = review ? ['raster_load', 'candidate_load'] : ['raster_load']
  const refTo = id => ({ $ref: id, port: 'result' })
  return { tasks: [
    ...loaders.map(name => ({ id: `${name}_1`, operator: name, depends_on: [], params: {} })),
    {
      id: segmentId, operator, depends_on: loaders.map(name => `${name}_1`),
      params: { image: refTo('raster_load_1'), ...(review ? { candidates: refTo('candidate_load_1') } : {}), scale: 1 }
    },
    {
      id: `${save}_1`, operator: save, depends_on: [segmentId],
      params: { [review ? 'reviewed' : 'input_raster']: refTo(segmentId), write_mode: 'create' }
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
    return segmentationOperators.filter(op => segmentationTemplate(op).tasks.every(task => available(task.operator)))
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

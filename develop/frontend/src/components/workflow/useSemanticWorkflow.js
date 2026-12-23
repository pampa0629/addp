import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listSemanticProfiles, listDetectionProfiles, listPromptProfiles } from '@/api/operator'
import { useAuthStore } from '@/store/auth'

export const semanticScales = [1, 2, 4]

export function promptTargets(values) {
  return ['building', 'building_instances', 'road', 'tree', 'car'].filter(key => values?.includes(key))
}

export const segmentationOperators = ['prompt_segment', 'semantic_segment', 'instance_segment', 'building_review', 'oriented_object_detect']

export function profileField(operator, key) {
  if (operator === 'prompt_segment' && key === 'model_profile_id') return 'promptModel'
  if (operator === 'oriented_object_detect') {
    if (key === 'model_profile_id') return 'detectionModel'
    if (key === 'threshold') return 'detectionThreshold'
  }
  return key
}

// The picker, node summary and preflight must agree even after a profile is rebound.
export function semanticSelection(catalog, operator, id) {
  const detection = operator === 'oriented_object_detect'
  const prompt = operator === 'prompt_segment'
  const { profiles, status } = prompt ? catalog.prompt : detection ? catalog.detection : catalog
  const choices = profiles.filter(profile => {
    if (prompt) return true
    if (!profile.verified) return false
    if (operator === 'instance_segment') return profile.instance_markers
    if (operator === 'building_review') return profile.building_foreground
    return detection || operator === 'semantic_segment'
  })
  const selected = choices.find(profile => profile.id === id)
  const issue = profile => profile.verified ? 'incompatible' : 'unverified'
  let problem = status
  if (!problem && id && !selected) {
    const current = profiles.find(profile => profile.id === id)
    problem = current ? issue(current) : 'unavailable'
  }
  if (!problem && !choices.length) {
    problem = profiles.some(profile => !profile.verified) ? 'unverified' : 'noMatch'
  }
  if (prompt && problem === 'empty') problem = 'promptEmpty'
  if (detection && problem === 'empty') problem = 'detectionEmpty'
  return { choices, selected, problem, status }
}

const continuations = {
  resume_detection: 'oriented_object_detect',
  resume_prompt: 'prompt_segment',
  resume_semantic: 'semantic_segment',
  resume_instance: 'instance_segment'
}

export function segmentationTemplate(template) {
  const resume = Object.hasOwn(continuations, template)
  const operator = resume ? continuations[template] : template
  const review = operator === 'building_review'
  const segmentId = `${operator}_1`
  const vector = review || operator === 'oriented_object_detect'
  const save = vector ? 'candidate_save' : 'raster_save'
  const loaders = ['raster_load']
  if (review || resume) loaders.push(vector ? 'candidate_load' : 'partition_load')
  const refTo = id => ({ $ref: id, port: 'result' })
  return { tasks: [
    ...loaders.map(name => ({ id: `${name}_1`, operator: name, depends_on: [], params: {} })),
    {
      id: segmentId, operator, depends_on: loaders.map(name => `${name}_1`),
      params: { image: refTo('raster_load_1'), ...(operator === 'prompt_segment' ? { target: 'building' } : {}), scale: 1,
        ...(review || (resume && vector) ? { candidates: refTo('candidate_load_1') } : {}),
        ...(resume && !vector ? { previous: refTo('partition_load_1') } : {}),
        ...(resume ? { partition_count: 2, partition_index: 2 } : {}) }
    },
    {
      id: `${save}_1`, operator: save, depends_on: [segmentId],
      params: { [vector ? 'reviewed' : 'input_raster']: refTo(segmentId), write_mode: 'create' }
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
    const choices = [...segmentationOperators]
    for (const [template, operator] of Object.entries(continuations)) {
      const op = operators.value.find(item => item.engine_type === 'ai_workflow' && item.name === operator)
      const port = operator === 'oriented_object_detect' ? 'candidates' : 'previous'
      if (['partition_count', 'partition_index', port].every(name =>
        op?.public_parameters?.some(p => p.name === name))) choices.push(template)
    }
    return choices.filter(op => segmentationTemplate(op).tasks.every(task => available(task.operator)))
  })
  const canRead = computed(() => auth.hasPermission('inference.model_label.read'))
  const tenant = computed(() => auth.authContext?.context?.tenant_id)
  const promptAvailable = computed(() => operators.value.some(op =>
    op.name === 'prompt_segment' && op.engine_type === 'ai_workflow'))
  const prompt = ref({ profiles: [], status: '' })
  const detectionAvailable = computed(() => operators.value.some(op =>
    op.name === 'oriented_object_detect' && op.engine_type === 'ai_workflow'))
  const segmentation = ref({ profiles: [], status: '' })
  const detection = ref({ profiles: [], status: '' })
  let revision = 0

  async function load(target, list, request) {
    target.value = { profiles: [], status: 'loading' }
    try {
      const profiles = await list()
      if (request !== revision) return
      if (!Array.isArray(profiles) || !profiles.every(profile =>
        typeof profile?.id === 'string' && profile.id && typeof profile.name === 'string' &&
        (target === prompt || typeof profile.verified === 'boolean' && typeof profile.instance_markers === 'boolean' &&
        typeof profile.building_foreground === 'boolean')
      )) throw new TypeError()
      target.value = { profiles, status: profiles.length ? '' : 'empty' }
    } catch (error) {
      if (request === revision) target.value = { profiles: [], status: error.response?.status === 403 ? 'denied' : 'failed' }
    }
  }

  async function refresh() {
    const request = ++revision
    const status = tenant.value && canRead.value ? '' : 'denied'
    segmentation.value = { profiles: [], status }
    prompt.value = { profiles: [], status: status || 'unavailable' }
    detection.value = { profiles: [], status: status || 'unavailable' }
    if (!enabled.value) return
    resetValidation()
    if (status) return
    await Promise.all([
      load(segmentation, listSemanticProfiles, request),
      promptAvailable.value && load(prompt, listPromptProfiles, request),
      detectionAvailable.value && load(detection, listDetectionProfiles, request)
    ])
  }

  watch([() => enabled.value && engine.value.id, tenant, canRead, detectionAvailable, promptAvailable], refresh, { immediate: true })

  const catalog = computed(() => enabled.value ? { ...segmentation.value, detection: detection.value, prompt: prompt.value } : null)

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
      if (operator === 'prompt_segment') {
        const op = operators.value.find(item => item.name === operator && item.engine_type === 'ai_workflow')
        const field = op?.public_parameters?.find(p => p.name === 'target')
        if (!promptTargets(field?.enum).includes(params.target)) issue('target', 'invalidTarget')
        if (!params.model_profile_id) issue('model_profile_id', 'choose')
      }
      if (params.model_profile_id) {
        const { problem } = semanticSelection(catalog.value, operator, params.model_profile_id)
        if (problem) issue('model_profile_id', problem)
      }
      if (operator !== 'building_review') {
        const { partition_count: count, partition_index: part } = params
        const candidates = operator === 'oriented_object_detect' ? params.candidates : params.previous
        if (count !== undefined || part !== undefined || candidates !== undefined) {
          if (!Number.isInteger(count) || count < 2 || count > 64) issue('partition_count', 'invalidCount')
          if (!Number.isInteger(part) || part < 1 || part > count || (part > 1) !== Boolean(candidates)) {
            issue('partition_index', 'invalidPart')
          }
        }
      }
      if (params.window_m !== undefined && (operator !== 'oriented_object_detect' || params.scale !== undefined ||
          !Number.isFinite(params.window_m) || params.window_m < 1)) issue('window_m', 'invalidWindow')
      if (params.scale !== undefined && !semanticScales.includes(params.scale)) issue('scale', 'invalidScale')
      if (params.threshold !== undefined && !(typeof params.threshold === 'number' && params.threshold > 0 && params.threshold < 1)) {
        issue('threshold', 'invalidThreshold')
      }
    })
    return issues
  }

  return { templates, catalog, refresh, semanticIssues }
}

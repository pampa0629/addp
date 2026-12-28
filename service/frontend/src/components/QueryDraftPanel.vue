<template>
  <section class="draft" v-loading="busy">
    <div class="row">
      <el-tag type="warning">{{ text('pending') }}</el-tag>
      <span>{{ text(stale ? 'stale' : 'hint') }}</span>
      <el-button v-if="canEdit" link type="danger" @click="discard">{{ text('discard') }}</el-button>
      <el-button v-if="canPublish" type="primary" :disabled="stale" @click="inspect">{{ text('review') }}</el-button>
    </div>
    <el-alert v-if="error" type="error" :closable="false" :title="error">
      <el-button link @click="emit('reload')">{{ t('service.query.reloadDefinition') }}</el-button>
    </el-alert>
    <el-dialog v-model="visible" :title="text('review')" width="min(640px, 94vw)" destroy-on-close>
      <template v-if="review">
        <p>{{ text('address', { name: service.service_name, version: service.version }) }}</p>
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item v-for="change in changes" :key="change.label" :label="change.label">
            <template v-if="change.before !== undefined && change.before !== change.value">
              <span class="previous">{{ change.before }}</span> →
            </template>
            <span>{{ change.value }}</span>
          </el-descriptions-item>
        </el-descriptions>
        <el-alert v-if="missing" type="error" :closable="false" :title="text('missing')" />
        <el-alert v-else-if="review.expanded" type="warning" :closable="false" :title="text('warning')" />
        <el-alert v-if="review.impact?.workbench_review_required || review.impact?.contract_changed" type="warning" :closable="false" :title="review.impact?.contract_changed ? text('contractChanged') : text('workbenchImpact')">
          <ul v-if="review.impact.ogc_features_changed || review.impact.added_output_fields?.length || review.impact.removed_output_fields?.length" class="impact-fields">
            <li v-if="review.impact.ogc_features_changed">{{ text('ogcFeaturesImpact') }}</li>
            <li v-if="review.impact.added_output_fields?.length">{{ text('addedOutputFields', { fields: review.impact.added_output_fields.join(', ') }) }}</li>
            <li v-if="review.impact.removed_output_fields?.length">{{ text('removedOutputFields', { fields: review.impact.removed_output_fields.join(', ') }) }}</li>
          </ul>
        </el-alert>
        <el-alert v-else-if="review.impact" type="success" :closable="false" :title="text('contractUnchanged')" />
        <el-checkbox v-for="entry in checks" :key="entry.key" v-model="confirmed[entry.key]" :disabled="missing">
          {{ entry.label }}
        </el-checkbox>
      </template>
      <template #footer>
        <el-button @click="visible = false">{{ t('service.common.cancel') }}</el-button>
        <el-button type="primary" :loading="busy" :disabled="!review || missing || checks.some(entry => !confirmed[entry.key])" @click="publish">{{ text('publish') }}</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '@/api/queryService'
import { useAuthStore } from '../store/auth'

const props = defineProps({ service: { type: Object, required: true } })
const emit = defineEmits(['reload'])
const { t } = useI18n()
const text = (key, values = {}) => t('service.query.draft.' + key, values)
const auth = useAuthStore()
const canEdit = computed(() => auth.hasPermission('service.definition.update'))
const canPublish = computed(() => canEdit.value && auth.hasPermission('service.definition.publish'))
const draft = computed(() => props.service.draft)
const stale = computed(() => draft.value.version !== props.service.version)
const busy = ref(false)
const visible = ref(false)
const error = ref('')
const confirmed = ref({})
const review = ref(null)
const missing = computed(() => Boolean(
  (review.value?.members && !auth.hasPermission('service.query_access.update')) ||
  (review.value?.applications && !auth.hasPermission('service.application_access.update'))
))
const checks = computed(() => {
  const items = []
  const r = review.value
  if (r?.expanded) items.push({ key: 'confirm_scope', label: text('scope') })
  if (r?.members) items.push({ key: 'confirm_members', label: text('members', { count: r.members }) })
  if (r?.applications) items.push({ key: 'confirm_applications', label: text('applications', { count: r.applications }) })
  if (r?.public) items.push({ key: 'confirm_public', label: text('public') })
  return items
})

const changes = computed(() => {
  const items = []
  const add = (label, value, before) => items.push({ label, value, before })
  const current = props.service
  const original = current.data_config || {}
  const list = values => values?.join(', ') || '—'
  const protocols = config => list(Object.entries(config).filter(([, value]) => value.enabled).map(([key]) => key === 'rest_api' ? 'REST' : 'OGC Features'))
  const protection = choices => list(choices?.map(choice => [choice.component_key, choice.selection?.option_id].filter(Boolean).join(' / ')))
  const d = draft.value
  const patch = d.changes || {}
  const data = patch.data_config || {}
  if (d.refresh) add(t('service.query.snapshotRefresh'), d.dependency_hash)
  if (d.metric_source) add(t('service.query.rebindMetricSource'), [d.metric_source.implementation_id, d.metric_source.revision_id, d.metric_source.result_kind].filter(Boolean).join(' / '))
  for (const [key, label] of [['allowed_fields', 'allowedFieldsLabel'], ['default_fields', 'defaultFieldsLabel'], ['filterable_fields', 'filterableFieldsLabel']]) {
    if (data[key]) add(t('service.query.' + label), list(data[key]), list(original[key]))
  }
  if (patch.title) add(t('service.query.labelTitle'), patch.title, current.title)
  if (patch.max_features) add(t('service.query.maxFeaturesLabel'), patch.max_features, current.max_features)
  if (patch.public_access !== undefined) add(t('service.query.publicAccessLabel'), text(patch.public_access ? 'yes' : 'no'), text(current.public_access ? 'yes' : 'no'))
  if (patch.protocols) add(text('protocols'), protocols({ ...current.protocols, ...patch.protocols }), protocols(current.protocols || {}))
  if (data.protection_choices) add(text('protection'), protection(data.protection_choices), protection(original.protection_choices))
  for (const [name, value] of Object.entries(patch.named_parameter_defaults || {})) {
    const before = current.named_parameters?.find(parameter => parameter.name === name)?.default
    add(text('defaults') + ' · ' + name, JSON.stringify(value), JSON.stringify(before))
  }
  return items
})

async function run(action) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await action({ version: props.service.version, revision: draft.value.revision })
  } catch (e) {
    visible.value = false
    error.value = text(e.response?.status === 409 ? 'conflict' : e.response?.status === 403 ? 'denied' : 'failed')
  } finally {
    busy.value = false
  }
}

const inspect = () => run(async ref => {
  confirmed.value = {}
  review.value = await api.reviewDraft(props.service.id, ref)
  visible.value = true
})

const publish = () => run(async ref => {
  await api.publishDraft(props.service.id, { ...ref, token: review.value.token, ...confirmed.value })
  visible.value = false
  ElMessage.success(text('done'))
  emit('reload')
})

async function discard() {
  try {
    await ElMessageBox.confirm(text('discardQuestion'), text('discard'), { type: 'warning' })
  } catch { return }
  await run(async ref => {
    await api.discardDraft(props.service.id, ref)
    emit('reload')
  })
}
</script>

<style scoped>
.draft { padding: 12px 16px; margin-bottom: 16px; border: 1px solid var(--el-border-color); border-radius: var(--el-border-radius-base); }
.row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.row > span:nth-child(2) { flex: 1 1 260px; }
.el-checkbox { display: flex; height: auto; margin: 12px 0; white-space: normal; }
.el-alert { margin-top: 12px; }
.previous { color: var(--el-text-color-secondary); }
.el-descriptions { overflow-wrap: anywhere; }
.impact-fields { margin: 6px 0 0; padding-left: 20px; }
</style>

<template>
  <el-drawer v-model="open" :title="task.name + ' · ' + label('title')" class="addp-drawer"
    size="min(820px, 100vw)" :before-close="close" @closed="emit('close')">
    <div v-loading="busy" class="releases">
      <el-alert type="info" :closable="false" :title="review('scope')" />
      <div class="actions">
        <el-tag :type="online ? 'success' : 'info'">
          {{ online ? label('online') + ' · V' + latest.revision_number + ' · #' + latest.number : label('notOnline') }}
        </el-tag>
        <el-button v-if="online && executable" :disabled="stale" type="primary" @click="run">{{ label('run') }}</el-button>
        <el-button v-if="online && editable" @click="select('offline')">{{ label('withdraw') }}</el-button>
        <el-button @click="refresh">{{ label('reload') }}</el-button>
      </div>
      <ProductionHealth v-if="online && !stale && auth.hasPermission('develop.data_read.execute')" personal
        :task-id="id" :number="latest.number" :revision="latest.revision_number" :read="getReleaseHealth" />
      <ProductionImpact v-if="online && !stale" :release-number="latest.number" :revision="latest.revision_number"
        :candidate="preview?.release.revision_number" :manual-only="preview?.release.manual_only" :api="orchestration" module="develop" :task-id="id"
        :can-upgrade="auth.hasPermission('orchestrator.workflow.update') && auth.hasPermission('orchestrator.workflow.execute')" @busy="busy = $event"
        :can-read="auth.hasPermission('orchestrator.workflow.read')" />
      <el-alert v-if="error" type="error" :closable="false" :title="error" />
      <el-alert v-if="receipt" type="success" :closable="false" :title="label('accepted') + ' ' + receipt" />
      <template v-if="editable && (executable || action === 'offline')">
        <div class="actions">
          <strong>{{ label(action) }}{{ from ? ' · #' + from.number + ' → V' + from.revision_number : '' }}</strong>
          <el-button v-if="action !== 'publish'" link @click="select('publish')">{{ label('cancel') }}</el-button>
        </div>
        <template v-if="action === 'publish'">
          <el-select v-model="revision" :placeholder="label('revision')" @change="invalidate">
            <el-option v-for="v in versions" :key="v.revision_number" :value="v.revision_number"
              :label="'V' + v.revision_number + ' · ' + v.message" />
          </el-select>
          <el-pagination v-if="total > 20" layout="prev, pager, next" :total="total" :page-size="20"
            :current-page="page" @current-change="changePage" />
          <small>{{ label('evidence') }}</small>
          <el-input v-model.trim="testId" :placeholder="label('test')" clearable @input="invalidate" />
        </template>
        <el-input v-model="message" maxlength="500" :placeholder="label('message')" @input="invalidate" />
        <template v-if="action !== 'offline'">
          <small>{{ label('scope') }}</small>
          <el-button :disabled="!canCheck" @click="check">{{ label('check') }}</el-button>
          <template v-if="preview">
            <strong>{{ label('plan') }} · V{{ preview.release.revision_number }}</strong>
            <strong>{{ review('delta') }}</strong>
            <DefinitionComparison :rows="preview.changes" changes-only
              :from="online ? review('live') + ' V' + latest.revision_number : review('empty')"
              :to="'V' + preview.release.revision_number" />
            <strong>{{ review('production') }}</strong>
            <div>{{ label('effects') }} · {{ preview.effects.map(effect => label(effect)).join(' / ') }}</div>
            <div>{{ label('test') }} · {{ preview.release.test_execution_id }}</div>
            <el-alert v-if="preview.release.manual_only" type="info" :closable="false" :title="label('manualOnly')" />
            <el-alert v-if="preview.table_write" type="warning" :closable="false" :title="label('tableWrite.title')">
              <div v-if="preview.table_write.target">{{ preview.table_write.node }} · {{ preview.table_write.target }}</div>
              <div v-if="preview.table_write.mode">{{ label('tableWrite.' + preview.table_write.mode) }}</div>
              <div>{{ label('tableWrite.' + preview.table_write.blocker) }}</div>
            </el-alert>
            <div v-for="(slot, index) in preview.slots" :key="index" class="resource">
              <strong>{{ slot.node || label(slot.role) }} · {{ slot.field }}</strong>
              <span>{{ label(sameResource(slot) ? 'sharedResource' : 'mapped') }}</span>
              <span>{{ location(slot.development) }} → {{ location(slot.production) }}</span>
              <el-alert v-if="slot.shared_write" type="warning" :closable="false" :title="label('shared')" />
            </div>
          </template>
        </template>
        <el-alert v-else type="warning" :title="label('stopScope')" :closable="false" />
        <el-button v-if="action === 'offline' || preview" :disabled="!message.trim() || stale"
          :type="action === 'offline' ? 'danger' : 'primary'" @click="commit">{{ label('confirm') }} · {{ label(action) }}</el-button>
      </template>
      <strong>{{ label('history') }}</strong>
      <small v-if="!rows.length">{{ label('empty') }}</small>
      <section v-for="row in rows" :key="row.number">
        <div class="actions">
          <strong>#{{ row.number }} · {{ label(row.action) }} · V{{ row.revision_number }}</strong>
          <small>{{ new Date(row.created_at).toLocaleString() }} · {{ label('by') }} {{ row.actor_id }}</small>
          <el-button v-if="editable && executable && row.action !== 'offline' && row.number !== latest.number"
            link type="primary" @click="select('rollback', row)">{{ label('rollback') }}</el-button>
        </div>
        <div>{{ row.message }}</div>
        <details><summary>{{ label('details') }}</summary>
          <div v-if="row.rollback_from">{{ label('from') }} #{{ row.rollback_from }}</div>
          <div>{{ label('test') }} · {{ row.test_execution_id }}</div>
          <div>{{ label('plan') }} · SHA-256 · {{ row.plan_hash }}</div>
        </details>
      </section>
      <el-button v-if="more" @click="older">{{ label('older') }}</el-button>
    </div>
  </el-drawer>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { getReleaseHealth, getTaskRevision, listTaskRevisions, listTaskReleases, checkTaskRelease, changeTaskRelease, runTaskRelease } from '@/api/devTask'

import { compareTaskDrafts } from '@/utils/taskRevisionDiff.mjs'
import { DefinitionComparison, ProductionHealth, ProductionImpact, createOrchestrationAPI } from '@common-ui'
import client from '@/api/client'
import { useAuthStore } from '@/store/auth'

const auth = useAuthStore()
const orchestration = createOrchestrationAPI(client)
const props = defineProps({ task: { type: Object, required: true }, editable: Boolean, executable: Boolean })
const emit = defineEmits(['changed', 'close'])
const { t } = useI18n()
const review = key => t('common.versionReview.' + key)
const label = key => t('develop.releases.' + key)
const id = props.task.id
const open = ref(true)
const busy = ref(false)
const stale = ref(true)
const error = ref('')
const receipt = ref('')
const rows = ref([])
const versions = ref([])
const page = ref(1)
const total = ref(0)
const more = ref(false)
const action = ref('publish')
const revision = ref()
const from = ref()
const preview = ref()
const message = ref('')
const testId = ref(props.task.last_execution_id || '')
const latest = computed(() => rows.value[0])
const online = computed(() => latest.value && latest.value.action !== 'offline')
const canCheck = computed(() => !stale.value && message.value.trim() && (from.value || (revision.value && testId.value)))

function close(done) {
  if (!busy.value) done()
}
function sameResource({ development, production }) {
  return ['engine_id', 'locator', 'name'].every(key => development[key] === production[key])
}
function location(resource) {
  return resource.engine_id ? label('engine') + ' #' + resource.engine_id : [resource.locator, resource.name].filter(Boolean).join(' / ')
}
function invalidate() {
  preview.value = null
}
function select(value, source) {
  invalidate()
  action.value = value
  from.value = source
  message.value = ''
}
async function perform(fn) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  receipt.value = ''
  try {
    await fn()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    invalidate()
    if (err.response?.data?.error_code === 'release_conflict') stale.value = true
    error.value = err.response?.data?.error || label('failed')
  } finally {
    busy.value = false
  }
}
async function loadVersions(number) {
  const result = await listTaskRevisions(id, { page: number, page_size: 20 })
  versions.value = result.data
  total.value = result.total
  page.value = number
  revision.value = versions.value[0]?.revision_number
  invalidate()
}
function changePage(number) {
  return perform(() => loadVersions(number))
}
async function load() {
  stale.value = true
  select('publish')
  const result = await listTaskReleases(id)
  rows.value = result.data
  more.value = result.data.length === 20
  if (props.editable && props.executable) await loadVersions(1)
  stale.value = false
}
function refresh() {
  return perform(load)
}
function older() {
  return perform(async () => {
    const result = await listTaskReleases(id, { before: rows.value.at(-1).number })
    rows.value.push(...result.data)
    more.value = result.data.length === 20
  })
}
function request() {
  const data = { action: action.value, expected_head: latest.value?.number || 0, message: message.value.trim() }
  if (from.value) data.rollback_from = from.value.number
  if (action.value === 'publish') Object.assign(data, { revision_number: revision.value, test_execution_id: testId.value })
  return data
}
function check() {
  return perform(async () => {
    invalidate()
    const data = request()
    const expectedRevision = from.value?.revision_number ?? data.revision_number
    const plan = await checkTaskRelease(id, data)
    const number = plan.release.revision_number
    if (number !== expectedRevision || !plan.release.plan_hash) throw new Error()
    const current = online.value ? latest.value.revision_number : null
    const candidateRequest = getTaskRevision(id, number)
    const [candidate, base] = await Promise.all([
      candidateRequest, current === number ? candidateRequest : current ? getTaskRevision(id, current) : null
    ])
    if (candidate.revision_number !== number || !candidate.draft ||
      (current && (base?.revision_number !== current || !base.draft))) throw new Error()
    if (JSON.stringify(request()) !== JSON.stringify(data)) return
    preview.value = { ...plan, changes: compareTaskDrafts(base?.draft, candidate.draft) }
  })
}
function commit() {
  return perform(async () => {
    const data = request()
    if (preview.value) data.plan_hash = preview.value.release.plan_hash
    await changeTaskRelease(id, data)
    emit('changed')
    await load()
  })
}
function run() {
  return perform(async () => {
    const number = latest.value.number
    await ElMessageBox.confirm(label('confirmRun') + ' #' + number + ' · V' + latest.value.revision_number,
      label('run'), { type: 'warning', customClass: 'addp-message-box', confirmButtonText: label('run'), cancelButtonText: label('cancel') })
    const result = await runTaskRelease(id, number)
    receipt.value = result.execution_id
    emit('changed')
  })
}
onMounted(refresh)
</script>

<style scoped>
.releases { display: flex; flex-direction: column; gap: 14px; overflow-wrap: anywhere; }
.actions { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
.actions .el-button { margin-left: 0; }
section, .resource { border-top: 1px solid var(--el-border-color); padding-top: 12px; display: grid; gap: 6px; }
small, .resource span, details { color: var(--el-text-color-secondary); }
summary { cursor: pointer; }
</style>

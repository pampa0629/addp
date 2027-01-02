<template>
  <el-button text :icon="List" @click="open()">{{ t('knowledge.imports.title') }}</el-button>
  <el-dialog v-model="visible" class="addp-dialog" destroy-on-close :title="t('knowledge.imports.title')"
             width="min(780px, calc(100vw - 24px))"
             :close-on-click-modal="!saving" :close-on-press-escape="!saving" :show-close="!saving" @close="reset">
    <div class="toolbar">
      <el-button v-if="target" text :disabled="busy" @click="load()">{{ t('knowledge.imports.back') }}</el-button>
      <span v-else>{{ t('knowledge.imports.recent') }}</span>
      <el-button :loading="busy" @click="load(target)">{{ t('knowledge.imports.refresh') }}</el-button>
    </div>
    <form v-if="!target" class="lookup" @submit.prevent="lookup">
      <el-input v-model="query" :aria-label="t('knowledge.imports.batchId')" :placeholder="t('knowledge.imports.batchId')"
                :disabled="busy" clearable />
      <el-button native-type="submit" :disabled="busy || !validQuery">{{ t('knowledge.imports.lookup') }}</el-button>
    </form>
    <el-alert v-if="error" :title="t('knowledge.' + error)" type="warning" :closable="false" />
    <el-skeleton v-else-if="busy" :rows="4" animated />
    <template v-else-if="detail">
      <div class="summary">
        <strong>{{ t('knowledge.imports.' + detail.state) }}</strong>
        <span>{{ progress(detail) }}</span>
        <small>{{ detail.batch }}</small>
      </div>
      <el-alert v-if="detail.unknown_remote_writes" :title="t('knowledge.imports.unsettled')" type="warning" :closable="false" />
      <el-alert v-if="detail.cancel_requested && detail.state === 'running'" :title="t('knowledge.imports.stopping')" type="info" :closable="false" />
      <div class="filters" role="group" :aria-label="t('knowledge.imports.filter')">
        <el-button v-for="filter in filters" :key="filter.status" size="small"
                   :type="selected === filter.status ? 'primary' : 'default'"
                   :aria-pressed="selected === filter.status" :disabled="confirming"
                   @click="selected = filter.status">
          {{ t('knowledge.imports.count', { status: t(filter.label), count: filter.count }) }}
        </el-button>
      </div>
      <ul :key="selected">
        <li v-for="entry in entries" :key="entry.idempotency_key">
          <span>{{ entry.relative_path }}</span>
          <el-tag :type="tone(detail.item_states[entry.idempotency_key])">
            {{ t('knowledge.imports.' + detail.item_states[entry.idempotency_key]) }}
          </el-tag>
        </li>
      </ul>
      <div v-if="canCancel" class="toolbar">
        <template v-if="confirming">
          <span>{{ t('knowledge.imports.warning') }}</span>
          <el-button @click="confirming = false">{{ t('knowledge.imports.keep') }}</el-button>
          <el-button type="danger" @click="load(detail.batch, true)">{{ t('knowledge.imports.confirm') }}</el-button>
        </template>
        <el-button v-else plain type="danger" @click="confirmCancel">{{ t('knowledge.imports.cancel') }}</el-button>
      </div>
    </template>
    <ul v-else-if="rows.length">
      <li v-for="record in rows" :key="record.batch">
        <el-tag :type="tone(record.state)">{{ t('knowledge.imports.' + record.state) }}</el-tag>
        <span>{{ formatDate(record.updated_at) }} · {{ record.batch.slice(0, 8) }}</span>
        <span>{{ progress(record) }}</span>
        <el-button text type="primary" @click="load(record.batch)">{{ t('knowledge.imports.details') }}</el-button>
      </li>
    </ul>
    <el-empty v-else :description="t('knowledge.imports.empty')" :image-size="70" />
  </el-dialog>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { List } from '@element-plus/icons-vue'
import { createLatestRequestScope, formatDate } from '@common-ui'
import { useAuthStore } from '../store/auth'
import { libraries, currentLibraryRole } from '../api/libraries'
import { knowledgeActionMessage } from '../errorMessages'

const props = defineProps({ library: { type: String, required: true }, canEdit: Boolean })
const { t } = useI18n()
const scope = createLatestRequestScope()
const auth = useAuthStore()
const role = ref('')
const visible = ref(false), busy = ref(false), confirming = ref(false), saving = ref(false)
const rows = ref([]), detail = ref(null), error = ref('')
const selected = ref('')
const target = ref(''), query = ref('')
const validQuery = computed(() => /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(query.value.trim()))

function lookup() {
  if (validQuery.value) load(query.value.trim().toLowerCase())
}
const itemStatuses = ['failed', 'building', 'pending', 'succeeded', 'skipped', 'canceled']
const filters = computed(() => {
  const states = Object.values(detail.value.item_states)
  return [
    { status: '', label: 'knowledge.allStatuses', count: states.length },
    ...itemStatuses.map(status => ({
      status, label: 'knowledge.imports.' + status, count: states.filter(value => value === status).length
    })).filter(option => option.count)
  ]
})
const entries = computed(() => {
  const { plan, item_states } = detail.value
  return plan.entries.filter(entry => !selected.value || item_states[entry.idempotency_key] === selected.value)
})
const cancelable = record => !record.cancel_requested && ['planned', 'running'].includes(record.state)
const canCancel = computed(() => props.canEdit && ['owner', 'editor'].includes(role.value) &&
  detail.value && cancelable(detail.value))

function tone(state) {
  if (state === 'succeeded') return 'success'
  if (state === 'failed' || state === 'partial_failed') return 'danger'
  return ['building', 'running'].includes(state) ? 'primary' : 'info'
}

function progress(record) {
  const states = Object.values(record.item_states)
  const done = states.filter(s => !['pending', 'building'].includes(s)).length
  return t('knowledge.batchProgress', { done, total: states.length })
}

function confirmCancel() {
  // Cancellation always targets the whole batch, including hidden pending documents.
  selected.value = ''
  confirming.value = true
}

function reset() {
  const ticket = scope.invalidate()
  selected.value = ''
  target.value = query.value = ''
  role.value = ''
  rows.value = []
  detail.value = null
  error.value = ''
  confirming.value = busy.value = saving.value = false
  return ticket
}

function open(id) {
  visible.value = true
  load(id)
}

defineExpose({ open })

async function load(id, cancel = false) {
  if (busy.value || (cancel && (!canCancel.value || !confirming.value || id !== detail.value.batch))) return
  const previous = id && detail.value?.batch === id ? selected.value : ''
  const ticket = reset()
  busy.value = true
  saving.value = cancel
  // Keep refresh on the requested batch even if the first lookup failed.
  if (id && !cancel) target.value = id
  const base = props.library + '/batches'
  try {
    const result = await scope.request(options => {
      if (!id) return libraries.get(base, { ...options, params: { limit: 20 } })
      const path = base + '/' + encodeURIComponent(id)
      return cancel ? libraries.post(path + '/cancel', null, options) : libraries.get(path, options)
    })
    if (!scope.current(ticket)) return
    if (id) {
      if (result?.batch !== id || String(result.library) !== props.library) throw new Error('unexpected_batch')
      if (!cancel && props.canEdit && cancelable(result)) {
        const members = await scope.request(options => libraries.get(props.library + '/members', options))
        if (!scope.current(ticket)) return
        role.value = currentLibraryRole(members, auth.authContext)
      }
      target.value = id
      detail.value = result
      if (previous && filters.value.some(option => option.status === previous)) selected.value = previous
    } else {
      if (!Array.isArray(result?.data)) throw new Error('invalid_batch_page')
      rows.value = result.data
    }
  } catch (e) {
    if (!scope.current(ticket)) return
    if (e.response?.status === 409) error.value = 'imports.changed'
    else if (cancel && (!e.response || e.response.status >= 500)) error.value = 'imports.unknown'
    else error.value = knowledgeActionMessage(e)
  } finally {
    if (scope.current(ticket)) busy.value = saving.value = false
  }
}

onBeforeUnmount(() => scope.dispose())
</script>

<style scoped>
.lookup { display: flex; gap: 8px; margin-bottom: 12px; }
.toolbar, .summary, .filters, li { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.toolbar { justify-content: space-between; margin-bottom: 12px; }
.summary, .filters { margin: 12px 0; }
.filters .el-button { margin: 0; }
small { overflow-wrap: anywhere; color: var(--addp-text-secondary); }
ul { list-style: none; padding: 0; max-height: 48vh; overflow-y: auto; }
li { padding: 10px 0; border-bottom: 1px solid var(--addp-border-color); }
li span:first-child, li span:nth-child(2) { overflow-wrap: anywhere; }
li > :last-child { margin-left: auto; }
</style>

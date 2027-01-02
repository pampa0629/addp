<template>
  <el-button :disabled="disabled" @click="open">{{ label('title') }}</el-button>
  <el-dialog v-model="visible" append-to-body destroy-on-close width="min(760px, 94vw)"
             :title="label('title') + ' · ' + name" @close="scope.invalidate()">
    <el-skeleton v-if="busy" :rows="4" animated />
    <el-alert v-else-if="error" type="error" :title="error" :closable="false" show-icon />
    <template v-else-if="publication">
      <el-descriptions :column="1" border>
        <el-descriptions-item :label="label('revision')">
          <code>{{ publication.revision }}</code>
        </el-descriptions-item>
        <el-descriptions-item :label="label('approval')">
          <el-tag :type="approval === 'verified' ? 'success' : 'warning'">{{ label(approval) }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="label('worker')">
          {{ label(history ? (history.enabled ? 'enabled' : 'disabled') : 'unknown') }}
        </el-descriptions-item>
      </el-descriptions>
      <details>
        <summary>{{ label('scopeDetails') }}</summary>
        <dl>
          <dt>{{ label('target') }}</dt>
          <dd>{{ library }} / {{ publication.engine_id }} / {{ publication.item_id }} · {{ publication.source_format }}</dd>
          <dt>{{ label('initial') }}</dt>
          <dd><code>{{ publication.initial_generation }}</code></dd>
          <dt>{{ label('fingerprint') }}</dt>
          <dd><code>{{ publication.item_fingerprint }}</code></dd>
        </dl>
      </details>
      <p>{{ label('scope') }}</p>
      <h4>{{ label('history') }}</h4>
      <el-alert v-if="!history?.items" type="warning" :closable="false"
                :title="label(history ? 'missing' : 'unavailable')" />
      <el-table v-else :data="history.items" :empty-text="label('empty')" max-height="300" size="small">
        <el-table-column :label="label('start')" min-width="160">
          <template #default="{ row }">{{ new Date(row.started_at).toLocaleString(locale) }}</template>
        </el-table-column>
        <el-table-column :label="label('trigger')" min-width="120">
          <template #default="{ row }">{{ label(row.trigger_type) }}</template>
        </el-table-column>
        <el-table-column :label="label('result')" min-width="110">
          <template #default="{ row }">{{ label(row.result || row.status) }}</template>
        </el-table-column>
        <el-table-column :label="label('duration')" min-width="95">
          <template #default="{ row }">{{ row.duration_ms ?? '—' }}</template>
        </el-table-column>
        <el-table-column prop="execution_id" :label="label('job')" min-width="115" show-overflow-tooltip />
      </el-table>
    </template>
    <el-alert v-else type="info" :title="label('unpublished')" :closable="false" />
    <template #footer>
      <template v-if="confirming">
        <el-alert type="warning" :title="label(publication ? 'stopHint' : 'publishHint')" :closable="false" />
        <el-button @click="confirming = false">{{ t('knowledge.cancel') }}</el-button>
        <el-button :type="publication ? 'danger' : 'primary'" @click="load(true)">
          {{ label(publication ? 'confirmStop' : 'confirmPublish') }}
        </el-button>
      </template>
      <template v-else>
        <el-button :disabled="busy" @click="load(false)">{{ label('refresh') }}</el-button>
        <el-button v-if="!error && !busy" :type="publication ? 'danger' : 'primary'" @click="confirming = true">
          {{ label(publication ? 'stop' : 'publish') }}
        </el-button>
      </template>
    </template>
  </el-dialog>
</template>

<script setup>
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { createLatestRequestScope } from '@common-ui'
import { libraries, publishGitSync, stopGitSync } from '../api/libraries'
import { documentPath } from '../document'
import { knowledgeActionMessage } from '../errorMessages'

const props = defineProps({
  library: { type: String, required: true },
  locator: { type: String, required: true },
  generation: { type: String, required: true },
  name: { type: String, required: true },
  disabled: Boolean
})
const { t, locale } = useI18n()
const label = key => t('knowledge.gitSync.' + key)
const scope = createLatestRequestScope()
const visible = ref(false), busy = ref(false), confirming = ref(false)
const error = ref(''), publication = ref(null), approval = ref(''), history = ref(null)
onBeforeUnmount(() => scope.dispose())

function open() {
  visible.value = true
  load(false)
}

async function load(change) {
  const ticket = scope.invalidate()
  const revision = publication.value?.revision
  busy.value = true
  confirming.value = false
  error.value = ''
  publication.value = history.value = null
  try {
    const path = documentPath(props.library, props.locator)
    if (change) {
      await scope.request(options => revision
        ? stopGitSync(path, revision, options)
        : publishGitSync(path, props.generation, options))
      if (!scope.current(ticket)) return
    }
    const current = await scope.request(options => libraries.get(path + '/git-publication', options))
    if (!scope.current(ticket) || !current) return
    const base = path + '/git-publication/' + current.revision
    const [check, runs] = await Promise.allSettled([
      scope.request(options => libraries.post(base + '/check', null, { ...options, validateStatus: status => status === 204 })),
      scope.request(options => libraries.get(base + '/executions', options))
    ])
    if (!scope.current(ticket)) return
    if (runs.status === 'rejected' && [401, 403, 409].includes(runs.reason?.response?.status)) throw runs.reason
    const status = check.reason?.response?.status
    if (status === 401) throw check.reason
    approval.value = check.status === 'fulfilled' ? 'verified' : ({ 403: 'unverified', 409: 'changed' }[status] || 'unknown')
    publication.value = current
    history.value = runs.status === 'fulfilled' ? runs.value : null
  } catch (err) {
    if (!scope.current(ticket)) return
    const key = knowledgeActionMessage(err)
    error.value = key === 'conflict' ? label('changed') : t('knowledge.' + key)
  } finally {
    if (scope.current(ticket)) busy.value = false
  }
}
</script>

<style scoped>
code { overflow-wrap: anywhere; user-select: all; }
summary { cursor: pointer; margin-top: 12px; }
dd { margin: 4px 0 10px; }
.el-tag { height: auto; white-space: normal; line-height: 1.6; }
.el-alert { margin-bottom: 12px; }
</style>

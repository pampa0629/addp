<template>
  <section class="batch" :aria-label="t('knowledge.batchLink')">
    <header>
      <strong>{{ t('knowledge.batchLink') }}</strong>
      <span v-if="!background" aria-live="polite">{{ t('knowledge.batchProgress', { done, total: rows.length }) }}</span>
    </header>
    <el-alert v-if="background" :closable="false" show-icon
              :type="background === 'submitted' ? 'success' : ['unknown', 'rejected'].includes(background) ? 'warning' : 'info'"
              :title="t('knowledge.background.' + background, { library, count: entries.length, batch: batchId })" />
    <p v-else-if="!started">{{ t('knowledge.batchWarning', { library }) }}</p>
    <el-progress v-else :percentage="Math.floor(done * 100 / rows.length)" :show-text="false" />
    <ul>
      <li v-for="row in rows" :key="row.item.identity.locator">
        <div class="entry">
          <div class="file">
            <strong>{{ row.item.display.label }}</strong>
            <small>{{ row.item.display.engine_name }} · {{ row.item.display.path }}</small>
          </div>
          <el-button v-if="!started && !batchId" text @click="emit('preview', row.item.raw.node)">{{ t('knowledge.preview') }}</el-button>
          <el-button v-if="!running && !blocked && row.retryable" text type="primary" @click="retry(row)">
            {{ t('knowledge.batchRetryItem') }}
          </el-button>
          <el-tag v-if="batchId && row.status === 'batchWaiting'" type="info">
            {{ t('knowledge.background.' + background + 'Item') }}
          </el-tag>
          <el-tag v-else :type="row.error ? 'danger' : row.status === 'batchLinked' ? 'success' : 'info'">
            {{ t('knowledge.' + row.status) }}
          </el-tag>
        </div>
        <p v-if="row.error">{{ t('knowledge.' + row.error) }}</p>
        <SourceReadRequest v-if="row.error === 'sourceAuthorizationRequired'" :library="library"
                           :locator="row.item.identity.locator" :name="row.item.display.label" />
      </li>
    </ul>
    <footer>
      <template v-if="background === 'review'">
        <el-button @click="background = ''">{{ t('knowledge.background.back') }}</el-button>
        <el-button type="primary" @click="submit">{{ t('knowledge.background.confirm') }}</el-button>
      </template>
      <el-button v-else-if="background === 'sending'" loading>{{ t('knowledge.background.sendingItem') }}</el-button>
      <template v-else-if="batchId">
        <el-button @click="emit('close')">{{ t('knowledge.closeBatch') }}</el-button>
        <el-button v-if="background === 'submitted' || background === 'unknown'" type="primary"
                   @click="emit('view-batch', batchId)">{{ t('knowledge.background.view') }}</el-button>
      </template>
      <el-button v-else-if="running" :disabled="stopping" @click="stopping = true">{{ t('knowledge.stopBatch') }}</el-button>
      <template v-else>
        <el-button @click="emit('close')">{{ t(started ? 'knowledge.closeBatch' : 'knowledge.cancel') }}</el-button>
        <el-button v-if="!blocked && remaining.length" type="primary" @click="resume">
          {{ t('knowledge.batchResume', { count: remaining.length }) }}
        </el-button>
        <el-button v-if="!started && entries" @click="background = 'review'">
          {{ t('knowledge.background.action') }}
        </el-button>
        <el-button v-if="!started" type="primary" :disabled="done === rows.length" @click="start">
          {{ t('knowledge.confirmBatch', { count: rows.length - done }) }}
        </el-button>
      </template>
    </footer>
  </section>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { createLatestRequestScope, documentCapabilityFacts } from '@common-ui'
import { libraries, linkDocument, submitBackgroundIndex } from '../api/libraries'
import { documentPath, documentPathFromIds } from '../document'
import { backgroundEntries } from '../folderDocuments'
import { knowledgeActionMessage } from '../errorMessages'
import SourceReadRequest from './SourceReadRequest.vue'

const props = defineProps({
  library: { type: String, required: true },
  selections: { type: Array, required: true },
  documents: { type: Array, required: true }
})
const emit = defineEmits(['preview', 'finished', 'close', 'view-batch'])
const { t } = useI18n()
const scope = createLatestRequestScope()
const started = ref(false), running = ref(false), stopping = ref(false), blocked = ref(false)

// Freeze the reviewed targets. The visible list may be filtered or paginated;
// the server still checks every new link, including conflicts and current grants.
const library = props.library
const known = new Set(props.documents.filter(doc => ['active', 'building'].includes(doc.status))
  .map(doc => documentPathFromIds(library, doc.engine_id, doc.item_id)))
const rows = ref(props.selections.map(item => {
  try {
    const path = documentPath(library, item.identity.locator)
    const status = known.has(path) ? 'batchSkipped' : 'batchWaiting'
    known.add(path)
    return { item, path, status }
  } catch {
    return { item, status: 'batchInvalid' }
  }
}))
const done = computed(() => rows.value.filter(row => !['batchWaiting', 'status_building'].includes(row.status)).length)

const remaining = computed(() => rows.value.filter(row => row.status === 'batchStopped'))

const entries = ref(null), background = ref(''), batchId = ref('')
onMounted(async () => {
  const waiting = rows.value.filter(row => row.status === 'batchWaiting')
  if (!waiting.length || typeof globalThis.crypto?.randomUUID !== 'function') return
  const ticket = scope.invalidate()
  try {
    const capabilities = await scope.request(options => libraries.get('/' + library + '/background-indexing', options))
    if (scope.current(ticket)) entries.value = backgroundEntries(waiting.map(row => row.item), capabilities)
  } catch {
    // Missing or unavailable background support must not block online linking.
    entries.value = null
  }
})

async function submit() {
  if (background.value !== 'review' || batchId.value || started.value || props.library !== library) return
  batchId.value = crypto.randomUUID()
  background.value = 'sending'
  const ticket = scope.invalidate()
  try {
    const body = { batch: batchId.value, entries: entries.value }
    const result = await scope.request(options => submitBackgroundIndex(library, body, options))
    if (!scope.current(ticket)) return
    const accepted = result?.batch === batchId.value && typeof result.execution_id === 'string' &&
      /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(result.execution_id)
    background.value = accepted ? 'submitted' : 'unknown'
  } catch (error) {
    if (!scope.current(ticket)) return
    background.value = [400, 401, 403].includes(error?.response?.status) ? 'rejected' : 'unknown'
  }
}

function start() {
  if (started.value || background.value) return
  started.value = true
  return dispatch(rows.value.filter(row => row.status === 'batchWaiting'))
}

function resume() {
  return dispatch(remaining.value)
}

function retry(row) {
  if (row.retryable) return dispatch([row])
}

async function dispatch(targets) {
  if (running.value || blocked.value || props.library !== library || !targets.length) return
  running.value = true
  stopping.value = false
  for (const row of targets) row.status = 'batchWaiting'
  const ticket = scope.invalidate()
  for (const row of targets) {
    if (!scope.current(ticket) || props.library !== library) return
    if (stopping.value) {
      row.status = 'batchStopped'
      continue
    }
    row.retryable = false
    row.status = 'status_building'
    try {
      const { format } = documentCapabilityFacts(row.item.raw.node)
      const result = await scope.request(options => linkDocument(row.path, format, options))
      if (!scope.current(ticket)) return
      row.error = ''
      row.status = result?.generation ? 'batchLinked' : 'batchUnknown'
    } catch (error) {
      if (!scope.current(ticket)) return
      row.error = knowledgeActionMessage(error)
      const status = error?.response?.status
      row.status = status ? 'batchFailed' : 'batchUnknown'
      // Only a typed per-source denial permits a user-initiated retry.
      // A timeout or missing receipt cannot establish whether the write finished.
      row.retryable = status === 403 && row.error === 'sourceAuthorizationRequired'
      if (status === 401 || (status === 403 && !row.retryable)) blocked.value = stopping.value = true
    }
  }
  running.value = false
  emit('finished')
}

onBeforeUnmount(() => scope.dispose())
</script>

<style scoped>
.batch { padding: 16px; margin: 14px 0; border: 1px solid var(--addp-border-color); border-radius: 8px; }
header, footer, .entry { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
header { justify-content: space-between; margin-bottom: 10px; }
footer { justify-content: flex-end; }
ul { max-height: 40vh; overflow-y: auto; padding: 0; list-style: none; }
li { padding: 10px 0; border-bottom: 1px solid var(--addp-border-color); }
.file { flex: 1 1 160px; min-width: 0; overflow-wrap: anywhere; }
small { display: block; margin-top: 4px; color: var(--addp-text-secondary); }
p { margin: 6px 0; line-height: 1.6; }
</style>

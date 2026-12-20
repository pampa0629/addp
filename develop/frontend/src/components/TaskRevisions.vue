<template>
  <el-drawer append-to-body v-model="open" :title="task.name + ' · ' + label('title')" class="addp-drawer"
    size="min(960px, 100vw)" :before-close="close" @closed="emit('close')">
    <div class="history" v-loading="busy">
      <el-alert type="info" :closable="false" :title="editor ? review('readonly') : label('scope')">
        {{ dirty ? review('unsaved') : review('scope') }}
      </el-alert>
      <div v-if="editor && draft" class="actions">
        <el-button v-if="latest" @click="preview(latest)">{{ review('latest') }} · V{{ latest.revision_number }}</el-button>
        <span v-else>{{ review('uncommitted') }}</span>
        <el-button v-if="live" type="success" plain @click="preview(live)">
          {{ review('live') }} · V{{ live.revision_number }} · #{{ live.number }}
        </el-button>
        <span v-else>{{ review('empty') }}</span>
      </div>
      <details v-if="draft">
        <summary>{{ label('draft') }} · {{ draft.name }}</summary>
        <pre>{{ JSON.stringify({ content: draft.content, execution_config: draft.execution_config,
          timeout: draft.timeout, editor_layout: draft.editor_layout, production_bindings: draft.production_bindings }, null, 2) }}</pre>
      </details>
      <div class="actions">
        <template v-if="editable">
          <el-input v-model="message" maxlength="500" :placeholder="label('message')" clearable />
          <el-button type="primary" :disabled="!message.trim() || !draft" @click="submit">{{ label('submit') }}</el-button>
        </template>
        <el-button @click="refresh">{{ label('reload') }}</el-button>
      </div>
      <el-alert v-if="error" type="error" :title="error" :closable="false" />
      <el-table v-if="draft" :data="rows" highlight-current-row :empty-text="label('empty')" @row-click="preview">
        <el-table-column :label="label('number')" width="100">
          <template #default="{ row }"><el-button link type="primary" @click.stop="preview(row)">V{{ row.revision_number }}</el-button></template>
        </el-table-column>
        <el-table-column prop="message" :label="label('message')" min-width="170" />
        <el-table-column prop="submitted_by" :label="label('author')" width="110" />
        <el-table-column :label="label('time')" width="185">
          <template #default="{ row }">{{ new Date(row.submitted_at).toLocaleString() }}</template>
        </el-table-column>
      </el-table>
      <el-pagination v-if="draft && total > size" layout="prev, pager, next" :page-size="size" :total="total"
        :current-page="page" @current-change="loadPage" />
      <template v-if="selected && draft">
        <div class="actions">
          <strong>V{{ selected.revision_number }}</strong>
          <span>{{ label('compare') }}</span>
          <el-select v-model="against" class="compare" @change="compare">
            <el-option :label="label('draft')" :value="0" />
            <el-option v-for="row in rows" :key="row.revision_number" :value="row.revision_number"
              :label="'V' + row.revision_number" :disabled="row.revision_number === selected.revision_number" />
          </el-select>
          <el-button v-if="editable" class="restore" @click="restore">{{ label('restore') }}</el-button>
        </div>
        <small class="digest">SHA-256 · {{ selected.content_hash }}</small>
        <DefinitionComparison v-if="comparison" :rows="sections" :from="'V' + selected.revision_number"
          :to="against ? 'V' + against : label('draft')" />
      </template>
    </div>
  </el-drawer>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getDevTask, getTaskRevision, listTaskReleases, listTaskRevisions, restoreTaskRevision, submitTaskRevision } from '@/api/devTask'
import { DefinitionComparison } from '@common-ui'
import { compareTaskDrafts } from '@/utils/taskRevisionDiff.mjs'

const props = defineProps({ task: { type: Object, required: true }, editable: Boolean, editor: Boolean, dirty: Boolean })
const emit = defineEmits(['changed', 'close'])
const { t } = useI18n()
const label = key => t('develop.revisions.' + key)
const id = props.task.id
const size = 8
const review = key => t('common.versionReview.' + key)
const latest = ref()
const live = ref()
const open = ref(true)
const busy = ref(false)
const error = ref('')
const draft = ref(null)
const rows = ref([])
const page = ref(1)
const total = ref(0)
const selected = ref(null)
const against = ref(0)
const comparison = ref(null)
const message = ref('')
const sections = computed(() => compareTaskDrafts(selected.value.draft, comparison.value))

function close(done) {
  if (!busy.value) done()
}

async function perform(action) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await action()
  } catch (err) {
    if (err !== 'cancel' && err !== 'close') error.value = err.response?.data?.error || label('failed')
  } finally {
    busy.value = false
  }
}

async function history(number) {
  const list = await listTaskRevisions(id, { page: number, page_size: size })
  rows.value = list.data
  total.value = list.total
  page.value = number
}

function loadPage(number) {
  return perform(() => history(number))
}

async function load() {
  selected.value = null
  draft.value = null
  rows.value = []
  total.value = 0
  const [task, releases] = await Promise.all([
    getDevTask(id), props.editor ? listTaskReleases(id) : null, history(1)
  ])
  latest.value = rows.value[0]
  const head = releases?.data[0]
  live.value = head && head.action !== 'offline' ? head : null
  draft.value = task
}

function refresh() {
  return perform(load)
}

function preview(row) {
  return perform(async () => {
    selected.value = null
    selected.value = await getTaskRevision(id, row.revision_number)
    against.value = 0
    comparison.value = draft.value
  })
}

function compare(number) {
  return perform(async () => {
    comparison.value = null
    comparison.value = number ? (await getTaskRevision(id, number)).draft : draft.value
  })
}

function submit() {
  return perform(async () => {
    await submitTaskRevision(id, draft.value.version, message.value.trim())
    message.value = ''
    ElMessage.success(label('submitted'))
    emit('changed')
    await load()
  })
}

function restore() {
  return perform(async () => {
    const number = selected.value.revision_number
    await ElMessageBox.confirm(t('develop.revisions.warning', { number }), label('restore'), {
      customClass: 'addp-message-box', type: 'warning',
      confirmButtonText: label('restore'), cancelButtonText: label('keep')
    })
    await restoreTaskRevision(id, number, draft.value.version)
    ElMessage.success(label('restored'))
    emit('changed')
    await load()
  })
}

onMounted(refresh)
</script>

<style scoped>
summary { cursor: pointer; }
details pre { max-height: 35vh; overflow: auto; }
.history { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; }
.actions { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; }
.actions .el-input { flex: 1; min-width: 190px; }
.actions .el-button { margin: 0; }
.actions .restore { margin-left: auto; }
.compare { width: 170px; }
.digest { color: var(--addp-text-secondary); overflow-wrap: anywhere; }
pre { margin: 6px 0 0; background: var(--addp-bg-secondary); border: 1px solid var(--addp-border-color); padding: 12px; border-radius: 6px; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>

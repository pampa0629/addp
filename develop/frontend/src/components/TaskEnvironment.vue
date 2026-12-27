<template>
  <el-drawer v-model="open" :title="task.name + ' · ' + label('title')" size="min(940px, 100vw)"
    class="addp-drawer" :before-close="close" @closed="emit('close')">
    <div v-loading="busy" class="settings">
      <el-alert type="info" :title="label('scope')" :closable="false" />
      <template v-if="view">
        <div class="toolbar">
          <span v-if="view.runtime_id">{{ label('runtime') }} #{{ view.runtime_id }}</span>
          <el-button v-if="editable && rows.length" text type="primary" :disabled="busy" @click="shareAll">{{ label('shareAll') }}</el-button>
        </div>
        <el-alert v-if="task.dev_type === 'query'" type="info" :title="label('sql')" :closable="false" />
        <el-alert v-if="task.dev_type === 'query' && relationRuntimeRows" type="info" :title="label('relationRuntime')" :closable="false" />
        <el-alert v-if="view.incomplete" type="warning" :title="label('incomplete')" :closable="false" />
        <section v-if="view.stale?.length" class="stale">
          <el-alert type="error" :closable="false" :title="label('stale')" />
          <p v-for="(entry, index) in view.stale" :key="index">{{ caption(entry) }} · {{ describe(entry.production) }}</p>
          <el-checkbox v-if="editable" v-model="discard">{{ label('discard') }}</el-checkbox>
        </section>
        <el-alert v-if="sharedWrites" :title="label('sharedWrite')" type="warning" :closable="false" />
        <section v-for="(row, index) in rows" :key="index" class="resource">
          <div class="toolbar">
            <strong>{{ caption(row) }}</strong>
            <el-checkbox v-if="editable" v-model="row.shared" :aria-label="caption(row) + ' ' + label('shared')"
              @change="changed">{{ label('shared') }}</el-checkbox>
            <el-tag v-else-if="row.shared" type="info">{{ label('shared') }}</el-tag>
          </div>
          <div class="pair">
            <div><small>{{ label('development') }}</small><p>{{ describe(row.development) }}</p></div>
            <div>
              <small>{{ label('production') }}</small>
              <p v-if="row.shared || !editable">{{ describe(row.shared ? row.development : row.production) }}</p>
              <el-select v-else-if="row.role === 'engine'" v-model="row.production.engine_id" :aria-label="label('engine')" @change="changed">
                <el-option v-for="id in view.query_engine_ids" :key="id" :label="engineName(id)" :value="id" :disabled="!isEngineSelectable(engine(id))" />
              </el-select>
              <template v-else-if="relationRuntimeRow(row)">
                <p>{{ describe(row.production) }}</p>
              </template>
              <template v-else>
                <p>{{ describe({ locator: row.production.locator }) }}</p>
                <el-button size="small" @click="pick(row)">{{ label(row.role === 'target' ? 'selectParent' : 'select') }}</el-button>
                <el-input v-if="row.role === 'target'" v-model="row.production.name" :aria-label="label('name')" :placeholder="label('name')" @input="changed" />
              </template>
            </div>
          </div>
        </section>
        <el-empty v-if="!rows.length" :description="label('empty')" :image-size="48" />
      </template>
    </div>
    <template #footer>
      <el-alert v-if="feedback" class="feedback" :title="feedback" :type="failed ? 'error' : 'success'" :closable="false" />
      <div class="toolbar foot">
        <el-button :disabled="busy" @click="reload">{{ label('reload') }}</el-button>
        <el-button v-if="view && rows.length" :disabled="busy || stale" @click="apply(false)">{{ label('check') }}</el-button>
        <el-button v-if="view && editable" type="primary" :disabled="busy || stale || !dirty" @click="apply(true)">{{ label('save') }}</el-button>
      </div>
    </template>
    <el-dialog v-model="picking" append-to-body destroy-on-close width="min(680px, calc(100vw - 24px))" :title="label('select')" class="addp-dialog">
      <ResourceTreePicker v-if="active" api-base-url="/api/v1/meta" :show-engine-selector="true"
        :initial-locator="active.production.locator || ''" :selectable-filter="selectable" tree-height="340px"
        @update:model-value="selection => chosen = selection?.identity?.locator || ''" />
      <template #footer>
        <el-button @click="picking = false">{{ t('common.cancel') }}</el-button>
        <el-button type="primary" :disabled="!chosen" @click="choose">{{ t('common.confirm') }}</el-button>
      </template>
    </el-dialog>
  </el-drawer>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { ResourceTreePicker, parseLocatorSafe, isEngineSelectable } from '@common-ui'
import { getTaskEnvironment, checkTaskEnvironment, saveTaskEnvironment } from '@/api/devTask'

const props = defineProps({ task: { type: Object, required: true }, editable: Boolean })
const emit = defineEmits(['changed', 'close'])
const { t } = useI18n()
const label = key => t('develop.environment.' + key)
const open = ref(true)
const busy = ref(false)
const view = ref(null)
const rows = ref([])
const feedback = ref('')
const failed = ref(false)
const edited = ref(false)
const discard = ref(false)
const active = ref(null)
const picking = ref(false)
const chosen = ref('')
const dirty = computed(() => edited.value || discard.value)
const stale = computed(() => view.value?.stale?.length && !discard.value)
const engine = id => view.value.engines.find(item => item.id === id)
const engineName = id => engine(id)?.name || '#' + id
const caption = row => [row.node, label(row.role), row.role === 'input' ? row.field : ''].filter(Boolean).join(' · ')

function describe(value) {
  if (value.engine_id) return engineName(value.engine_id)
  const loc = parseLocatorSafe(value.locator)
  if (!loc.engineId) return value.locator || label('unset')
  return [engineName(loc.engineId), ...loc.path, value.name].filter(Boolean).join(' / ')
}

function equal(a, b) {
  if (a.engine_id !== b.engine_id || a.name !== b.name) return false
  if (a.locator === b.locator) return true
  const left = parseLocatorSafe(a.locator)
  const right = parseLocatorSafe(b.locator)
  return Boolean(left.engineId && left.engineId === right.engineId && left.type === right.type &&
    left.path.length === right.path.length && left.path.every((part, index) => part === right.path[index]))
}

const sharedWrites = computed(() => rows.value.some(row =>
  ['target', 'engine'].includes(row.role) && (row.shared || equal(row.development, row.production))))
const relationRuntimeRow = row => props.task.dev_type === 'query' && ['input', 'result'].includes(row.role)
const relationRuntimeRows = computed(() => rows.value.some(relationRuntimeRow))

function show(data) {
  view.value = data
  rows.value = data.slots.map(slot => ({ ...slot, shared: equal(slot.development, slot.production) }))
  edited.value = false
  discard.value = false
}

function changed() {
  feedback.value = ''
  edited.value = true
}

function shareAll() {
  for (const row of rows.value) row.shared = true
  changed()
}

function pick(row) {
  active.value = row
  chosen.value = ''
  picking.value = true
}

function selectable(node) {
  return node?.type === active.value?.resource_type
}

function choose() {
  active.value.production.locator = chosen.value
  picking.value = false
  changed()
}

async function confirmDiscard() {
  if (busy.value) return false
  if (!dirty.value) return true
  try {
    await ElMessageBox.confirm(label('lose'), label('title'), { customClass: 'addp-message-box',
      confirmButtonText: label('abandon'), cancelButtonText: t('common.cancel'), type: 'warning' })
    return true
  } catch { return false }
}

async function close(done) {
  if (await confirmDiscard()) done()
}

async function run(action) {
  if (busy.value) return
  busy.value = true
  feedback.value = ''
  failed.value = false
  try { await action() } catch (error) {
    failed.value = true
    feedback.value = error.response?.data?.error || label('failed')
  } finally { busy.value = false }
}

async function reload() {
  if (await confirmDiscard()) await run(async () => show(await getTaskEnvironment(props.task.id)))
}

function apply(save) {
  return run(async () => {
    const bindings = rows.value.filter(row => !row.shared).map(({ node, operator, field, role, development, production }) =>
      ({ node, operator, field, role, development, production }))
    const request = { version: view.value.version, bindings }
    const response = await (save ? saveTaskEnvironment : checkTaskEnvironment)(props.task.id, request)
    if (save) {
      show(response)
      emit('changed')
      feedback.value = label('saved')
    } else {
      feedback.value = label(response.incomplete ? 'partial' : 'checked')
    }
  })
}

onMounted(reload)
</script>

<style scoped>
.settings { display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; }
.toolbar { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; }
.resource, .stale { padding: 14px; border: 1px solid var(--addp-border-color); border-radius: 8px; }
.pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; margin-top: 10px; }
.pair > div { min-width: 0; }
p { margin: 6px 0; overflow-wrap: anywhere; }
small { display: block; color: var(--addp-text-secondary); margin-bottom: 6px; }
.el-input { margin-top: 8px; }
.foot { justify-content: flex-end; }
.foot .el-button { margin-left: 0; }
.feedback { margin-bottom: 8px; text-align: left; }
@media (max-width: 640px) { .pair { grid-template-columns: minmax(0, 1fr); } }
</style>

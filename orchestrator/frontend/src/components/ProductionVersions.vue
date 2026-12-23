<template>
  <el-drawer v-if="id != null" append-to-body v-model="visible" @closed="id = null" :title="tr('title') + ' · ' + name" size="min(860px, 100%)" destroy-on-close
    :close-on-click-modal="false" :before-close="close">
    <div v-loading="busy" class="versions">
      <el-alert v-if="error" type="error" :closable="false" :title="error">
        <el-button link @click="refresh">{{ tr('reload') }}</el-button>
      </el-alert>
      <template v-if="history">
        <el-alert type="info" :closable="false" :title="review(editor ? 'readonly' : 'scope')">
          {{ dirty ? review('unsaved') : '' }}
        </el-alert>
        <div class="actions">
          <el-button v-if="history.revisions.length" link type="primary" @click="inspect(history.revisions[0])">
            {{ review('latest') }} · V{{ history.revisions[0].number }}
          </el-button>
          <span v-else>{{ review('uncommitted') }}</span>
          <el-button v-if="task.online" link type="success" @click="inspect(head)">
            {{ review('live') }} · V{{ head.revision }}
          </el-button>
          <el-tag :type="task.online ? 'success' : 'info'">{{ task.online ? tr('online') + ' #' + task.release_number : tr('notOnline') }}</el-tag>
          <span v-if="task.production_schedule">{{ task.production_schedule }} · {{ task.production_enabled ? tr('scheduled') : tr('paused') }}</span>
          <el-button v-if="task.online && canRun" type="primary" @click="act('run', head)">{{ tr('run') }}</el-button>
          <template v-if="task.online && canManage">
            <el-button v-if="task.production_schedule && (task.production_enabled || history.resumable)"
              @click="act(task.production_enabled ? 'pause' : 'resume', head)">{{ tr(task.production_enabled ? 'pause' : 'resume') }}</el-button>
            <el-button type="danger" plain @click="act('offline', head)">{{ tr('offline') }}</el-button>
          </template>
        </div>
        <ProductionHealth v-if="task.online && auth.hasPermission('orchestrator.workflow.read')"
          :task-id="task.id" :number="task.release_number" :revision="head.revision" :read="api.releaseHealth" />
        <ProductionImpact v-if="task.online" :release-number="task.release_number" :revision="head.revision"
          :candidate="comparison === 'production' && selected ? selected.revision || selected.number : undefined" :api="api" module="orchestrator" :task-id="task.id"
          :can-upgrade="canManage" @busy="busy = $event"
          :can-read="auth.hasPermission('orchestrator.workflow.read')" />
        <el-tabs v-model="tab">
          <el-tab-pane name="draft" :label="tr('draft')">
            <p>{{ tr('hint') }}</p>
            <el-table :data="task.steps">
              <el-table-column prop="name" :label="tr('step')" />
              <el-table-column :label="tr('target')">
                <template #default="{row}">{{ row.provider }}/{{ row.task_type }} #{{ row.task_id }}</template>
              </el-table-column>
              <el-table-column :label="tr('pinned')">
                <template #default="{row}">{{ label(history.draft.pins[row.id]) }}</template>
              </el-table-column>
              <el-table-column :label="tr('latest')">
                <template #default="{row}">
                  <span v-if="!history.latest[row.id]">{{ tr('unsupported') }}</span>
                  <el-checkbox v-else-if="history.latest[row.id].number !== history.draft.pins[row.id]?.number && canManage"
                    v-model="upgrades[row.id]">{{ label(history.latest[row.id]) }}</el-checkbox>
                  <span v-else>{{ label(history.latest[row.id]) }}</span>
                </template>
              </el-table-column>
            </el-table>
            <p v-if="canManage"><el-button type="primary" @click="act('submit')">{{ tr('submit') }}</el-button></p>
          </el-tab-pane>
          <el-tab-pane v-for="kind in ['revisions','releases']" :key="kind" :label="tr(kind)" :name="kind">
            <el-table :data="history[kind]" row-key="number">
              <el-table-column width="145" :label="tr('number')">
                <template #default="{row}">{{ row.action ? '#' : 'V' }}{{ row.number }} <span v-if="row.action">· {{ tr(row.action) }} V{{ row.revision }}</span></template>
              </el-table-column>
              <el-table-column prop="message" :label="tr('message')" />
              <el-table-column :label="tr('actor')" width="185">
                <template #default="{row}">#{{ row.actor_id }} · {{ new Date(row.created_at).toLocaleString() }}</template>
              </el-table-column>
              <el-table-column width="170">
                <template #default="{row}">
                  <el-button link type="primary" @click="inspect(row)">{{ tr('inspect') }}</el-button>
                  <el-button v-if="row.first_due_at" link type="primary" @click="readBatches(row.number)">{{ periodText('batches') }}</el-button>
                  <el-button v-if="!row.action && canManage" link @click="act('restore', row)">{{ tr('restore') }}</el-button>
                </template>
              </el-table-column>
            </el-table>
            <el-button v-if="more[kind]" link @click="older(kind)">{{ tr('older') }}</el-button>
            <template v-if="kind === 'releases' && batches">
              <h4>{{ periodText('batches') }} #{{ batches.number }}</h4>
              <p>{{ periodText('notice') }}</p>
              <el-table :data="batches.items" row-key="planned_at">
                <el-table-column :label="periodText('label')" width="145">
                  <template #default="{ row }">{{ row.business_date }} · {{ periodText(row.period) }}<br>{{ row.timezone }}</template>
                </el-table-column>
                <el-table-column :label="periodText('interval')" min-width="205">
                  <template #default="{ row }">
                    {{ row.start }}<br>{{ row.end }}<br>{{ periodText('planned') }} {{ row.planned_at }}
                  </template>
                </el-table-column>
                <el-table-column :label="periodText('result')" min-width="205">
                  <template #default="{ row }">
                    <el-tag :type="row.status === 'missed' ? 'warning' : 'info'">{{ batchStatus(row.status) }}</el-tag>
                    <template v-if="row.id">
                      #{{ row.release_number }}<br>{{ periodText('batch') }} {{ row.id }}<br>{{ periodText('execution') }} {{ row.execution_id }}
                    </template>
                  </template>
                </el-table-column>
              </el-table>
              <el-button v-if="batches.before" link @click="readBatches(batches.number, batches.before)">{{ tr('older') }}</el-button>
            </template>
          </el-tab-pane>
        </el-tabs>
        <template v-if="selected">
          <div class="actions">
            <strong>{{ tr('review') }} V{{ selected.revision || selected.number }}</strong>
            <el-select :model-value="comparison" :disabled="busy" style="width: 180px" @change="compare">
              <el-option :label="review('saved')" :value="0" />
              <el-option :label="baseLabel" value="production" />
              <el-option v-for="r in history.revisions" :key="r.number" :value="r.number" :label="'V' + r.number" />
            </el-select>
            <el-button v-if="canManage && comparison !== 'production' && selected !== head" link type="primary"
              @click="compare('production')">{{ review('delta') }}</el-button>
            <el-button v-if="canManage && !selected.action" type="primary" :disabled="!publishable" @click="act('publish', selected)">{{ tr('publish') }}</el-button>
            <el-button v-if="canManage && selected.action && selected.action !== 'offline' && selected.number < task.release_number"
              :disabled="!publishable" @click="act('rollback', selected)">{{ tr('rollback') }}</el-button>
          </div>
          <p v-if="comparison === 'production'">
            {{ review('production') }} · {{ snapshot.definition.schedule || t('schedule.manualTrigger') }}
            <template v-if="snapshot.definition.business_period"> · {{ periodText(snapshot.definition.business_period) }} · {{ snapshot.definition.business_timezone }}</template>
            <template v-if="snapshot.definition.schedule"> · {{ tr(snapshot.definition.enabled ? 'scheduled' : 'paused') }}</template>
          </p>
          <p v-if="!complete">{{ tr('blocked') }}</p>
          <p v-for="s in snapshot.definition.steps" :key="s.id">{{ s.name }} · {{ s.provider }}/{{ s.task_type }} #{{ s.task_id }} · {{ label(snapshot.pins[s.id]) }}
            <el-tag :type="valid(s.id) ? 'success' : 'warning'">{{ tr('checks.' + (snapshot.checks?.[s.id] || 'unknown')) }}</el-tag>
          </p>
          <DefinitionComparison v-if="other !== undefined" :key="comparison" :rows="sections"
            :from="comparison === 'production' ? baseLabel : comparison ? 'V' + comparison : review('saved')"
            :to="'V' + (selected.revision || selected.number)" :changes-only="comparison === 'production'" />
        </template>
      </template>
    </div>
  </el-drawer>
</template>
<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useAuthStore } from '../store/auth'
import api from '../api/orchestration'
import { DefinitionComparison, compareSections, nodeSections, ProductionHealth, ProductionImpact } from '@common-ui'

const props = defineProps({ editor: Boolean, dirty: Boolean })
const emit = defineEmits(['changed'])
const { t } = useI18n()
const review = key => t('common.versionReview.' + key)
const tr = (key, values) => t('orchestrator.versions.' + key, values)
const auth = useAuthStore()
const canRun = computed(() => !props.editor && auth.hasPermission('orchestrator.workflow.execute'))
const canManage = computed(() => canRun.value && auth.hasPermission('orchestrator.workflow.update'))
const visible = ref(false), busy = ref(false), error = ref(''), name = ref(''), id = ref()
const history = ref(), selected = ref(), snapshot = ref(), other = ref(), comparison = ref(0)
const upgrades = ref({}), more = ref({}), tab = ref('draft')
const task = computed(() => history.value.task)
const head = computed(() => history.value.releases[0])
const valid = id => snapshot.value.pins[id] && ['pinned', 'newer'].includes(snapshot.value.checks?.[id])
const complete = computed(() => snapshot.value.definition.steps.every(s => valid(s.id)))
const publishable = computed(() => complete.value && comparison.value === 'production' && other.value !== undefined)
const baseLabel = computed(() => task.value.online ? review('live') + ' V' + head.value.revision : review('empty'))
function groups(content) {
  if (!content) return new Map()
  const { steps, editor_layout, ...settings } = content.definition
  const result = nodeSections(steps)
  result.set('definition', { ...settings, order: steps.map(s => s.id) })
  result.set('pins', content.pins)
  if (editor_layout != null) result.set('layout', editor_layout)
  return result
}
const sections = computed(() => compareSections(groups(other.value), groups(snapshot.value)))
const label = pin => pin ? '#' + pin.number + ' · v' + pin.revision : '—'
function close(done) { if (!busy.value) done() }
async function guard(fn) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try { await fn() } catch (e) {
    if (e !== 'cancel' && e !== 'close') error.value = e.response?.data?.error || tr('failed')
  } finally { busy.value = false }
}
const batches = ref()
const periodText = key => t('orchestrator.period.' + key)
function batchStatus(status) {
  if (['due', 'missed', 'unavailable'].includes(status)) return periodText(status)
  return t('orchestrator.executionList.status' + status.charAt(0).toUpperCase() + status.slice(1))
}
function readBatches(number, before) {
  return guard(async () => {
    if (!before) batches.value = null
    const page = await api.batches(id.value, number, before)
    batches.value = { number, items: before ? [...batches.value.items, ...page.items] : page.items, before: page.before }
  })
}
async function load() {
  batches.value = null
  const h = await api.versions(id.value)
  history.value = h
  selected.value = null
  more.value = { revisions: h.revisions.length === 20, releases: h.releases.length === 20 }
  upgrades.value = Object.fromEntries(Object.keys(h.latest).map(key => [key, !h.draft.pins[key]]))
}
function refresh() { return guard(load) }
function open(row) {
  id.value = row.id
  name.value = row.name
  history.value = null
  tab.value = 'draft'
  visible.value = true
  return refresh()
}
defineExpose({ open })
function older(kind) {
  return guard(async () => {
    const list = history.value[kind]
    const h = await api.versions(id.value, list.at(-1).number)
    if (h.task.version !== task.value.version) throw new Error()
    list.push(...h[kind])
    more.value[kind] = h[kind].length === 20
  })
}
function inspect(row) {
  return guard(async () => {
    selected.value = null
    snapshot.value = await api.version(id.value, row.revision || row.number)
    selected.value = row
    await loadComparison(props.editor || row === head.value ? 0 : 'production')
  })
}
async function loadComparison(value) {
  comparison.value = value
  other.value = undefined
  if (value === 0) {
    other.value = history.value.draft
    return
  }
  if (value === 'production' && !task.value.online) {
    other.value = null
    return
  }
  const number = value === 'production' ? head.value.revision : value
  const current = selected.value.revision || selected.value.number
  const source = number === current ? snapshot.value : await api.version(id.value, number)
  if (!source?.definition) throw new Error()
  other.value = source
}
function compare(n) {
  return guard(() => loadComparison(n))
}
function act(action, row) {
  return guard(async () => {
    const title = tr(action) + ' · ' + task.value.name + (row ? (row.action ? ' #' : ' V') + row.number : '')
    const command = { action, version: task.value.version, number: row?.number, digest: row?.digest }
    if (action === 'run' || action === 'restore') {
      await ElMessageBox.confirm(tr(action + 'Hint'), title, { customClass: 'addp-message-box', confirmButtonText: tr(action), cancelButtonText: t('common.orchestration.cancel'), type: 'warning' })
    } else {
      const prompt = await ElMessageBox.prompt(tr('message'), title, { customClass: 'addp-message-box', confirmButtonText: tr(action), cancelButtonText: t('common.orchestration.cancel'), inputValidator: s => Boolean(s?.trim()) && s.length <= 500, inputErrorMessage: tr('required') })
      command.message = prompt.value.trim()
    }
    if (action === 'run') {
      const run = await api.runProduction(id.value, row.number)
      ElMessage.success(tr('started', { id: run.execution_id }))
      return
    }
    if (action === 'submit') {
      command.upgrade = Object.fromEntries(Object.entries(upgrades.value).filter(([, use]) => use).map(([key]) => [key, Number(history.value.latest[key].number)]))
    }
    await api.changeVersion(id.value, command)
    ElMessage.success(tr('done'))
    emit('changed')
    tab.value = action === 'submit' ? 'revisions' : action === 'restore' ? 'draft' : 'releases'
    history.value = null
    await load()
  })
}
</script>
<style scoped>
.versions { min-height: 180px }
.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 12px }
.actions :deep(.el-button) { margin: 0 }
.versions > * + * { margin-top: 12px; }
</style>

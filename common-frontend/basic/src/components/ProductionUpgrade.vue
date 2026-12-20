<template>
  <el-button link type="primary" @click="open">{{ label('open') }}</el-button>
  <el-dialog v-model="visible" append-to-body destroy-on-close width="min(700px, 94vw)"
    :title="label('open')" :show-close="!busy" :close-on-click-modal="false" :close-on-press-escape="!busy"
    @closed="finish">
    <section class="upgrade" :aria-busy="busy">
      <strong>{{ module }} · ID {{ taskId }} · #{{ releaseNumber }} / V{{ revision }}</strong>
      <p>{{ label('scope') }}</p>
      <div v-for="owner in owners" :key="owner.id" class="owner">
        <el-checkbox v-model="owner.selected" :disabled="busy || complete" @change="invalidate">
          {{ owner.name }} (ID {{ owner.id }}) · #{{ owner.release_number }}
        </el-checkbox>
        <div>{{ owner.enabled ? label('scheduled', { schedule: owner.schedule }) : label('inactive') }}</div>
        <strong v-if="rollback && owner.preview">{{ label('restore', owner.preview) }}</strong>
        <div v-for="step in owner.preview?.changes" :key="step.id">
          {{ step.name }} ({{ step.id }}) · {{ changeText(step) }}
        </div>
        <el-tag v-if="owner.receipt" type="success">{{ label('success', owner.receipt) }}</el-tag>
        <div v-else-if="owner.problem" role="alert">{{ label(owner.problem) }}</div>
        <el-tag v-else-if="owner.selected" :type="owner.preview ? 'success' : 'info'">
          {{ label(owner.state || 'pending') }}
        </el-tag>
      </div>
      <template v-if="checked && !complete && ready.length">
        <p>{{ label('confirm', { count: ready.length }) }}</p>
        <el-input v-model="message" :disabled="busy" maxlength="500" :placeholder="label('message')" />
      </template>
    </section>
    <template #footer>
      <el-button :disabled="busy" @click="visible = false">{{ label('close') }}</el-button>
      <el-button v-if="!complete && !checked" type="primary" :disabled="busy || !selected.length" @click="run(false)">
        {{ label('check', { count: selected.length }) }}
      </el-button>
      <el-button v-if="!complete && checked && ready.length" type="primary" :disabled="busy || !message.trim()" @click="run(true)">
        {{ label('apply', { count: ready.length }) }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  rollback: Boolean, api: { type: Object, required: true }, rows: { type: Array, required: true },
  module: { type: String, required: true }, taskId: { type: [Number, String], required: true },
  releaseNumber: { type: Number, required: true }, revision: { type: Number, required: true }
})
const emit = defineEmits(['busy', 'refresh'])
const { t } = useI18n()
const label = (key, params) => {
  const variant = props.rollback && ['open', 'scope', 'confirm', 'message', 'apply'].includes(key) ? 'rollback_' + key : key
  return t('common.orchestration.upgrade.' + variant, params)
}
const owners = ref([])
const selected = computed(() => owners.value.filter(o => o.selected))
const ready = computed(() => selected.value.filter(o => o.preview))
const visible = ref(false), busy = ref(false), checked = ref(false), complete = ref(false)
const message = ref('')
let disposed = false
onBeforeUnmount(() => {
  disposed = true
  if (busy.value) emit('busy', false)
})

function changeText(step) {
  const pins = [`#${step.number} / V${step.revision}`, `#${props.releaseNumber} / V${props.revision}`]
  return (props.rollback ? pins.reverse() : pins).join(' → ')
}
function open() {
  const candidates = props.rows.filter(row => props.rollback ? row.upgraded && row.target_number === props.releaseNumber : row.target_number < props.releaseNumber)
  owners.value = Array.from(new Map(candidates.map(row => [row.id, row])).values(), row => ({
    id: row.id, name: row.name, release_number: row.release_number, version: row.version,
    enabled: row.enabled, schedule: row.schedule, selected: false
  }))
  checked.value = complete.value = false
  message.value = ''
  visible.value = true
}

function invalidate() {
  checked.value = false
  for (const owner of owners.value) Object.assign(owner, { preview: null, problem: '', state: '' })
}

function finish() {
  if (complete.value) emit('refresh')
}

function problem(error, apply) {
  const status = error.response?.status
  if (status === 403 && error.response.data?.error_code === 'upgrade_schedule') return 'upgrade_schedule'
  if ([401, 403, 404].includes(status)) return 'denied'
  if (status === 409) {
    const code = error.response.data?.error_code
    return ['rollback_unavailable', 'upgrade_draft', 'upgrade_indirect', 'upgrade_target', 'resource_version_conflict'].includes(code) ? code : 'blocked'
  }
  return apply && (!status || status >= 500) ? 'unknown' : 'failed'
}

async function run(apply) {
  if (busy.value || complete.value || apply !== checked.value) return
  const batch = apply ? ready.value : selected.value
  if (!batch.length || (apply && !message.value.trim())) return
  busy.value = true
  emit('busy', true)
  try {
    for (const owner of batch) {
      if (disposed) return
      const command = {
        action: (apply ? 'apply' : 'check') + (props.rollback ? '_rollback' : ''), version: owner.version, release_number: owner.release_number,
        module: props.module, task_id: Number(props.taskId), number: props.releaseNumber, revision: props.revision
      }
      if (apply) Object.assign(command, { digest: owner.preview.digest, message: message.value.trim() })
      owner.state = apply ? 'applying' : 'checking'
      try {
        const result = await props.api.upgradeRelease(owner.id, command)
        if (apply) {
          const row = result.release
          if (result.version !== command.version + 1 || row?.task_id !== owner.id || row.number !== command.release_number + 1 ||
              row.digest !== command.digest || !Number.isSafeInteger(row.revision) || row.revision < 1) throw new Error()
          if (props.rollback && (row.action !== 'rollback' || row.rollback_from !== owner.preview.restore_number ||
              row.revision !== owner.preview.restore_revision)) throw new Error()
          owner.receipt = row
        } else {
          if (result.version !== command.version || !/^[a-f0-9]{64}$/.test(result.digest) ||
              !Array.isArray(result.changes) || !result.changes.length) throw new Error()
          if (props.rollback && (result.restore_number !== owner.release_number - 1 ||
              !Number.isSafeInteger(result.restore_revision) || result.restore_revision < 1)) throw new Error()
          owner.preview = result
          owner.state = 'ready'
        }
      } catch (error) {
        owner.problem = problem(error, apply)
        if (error.response?.status === 401) {
          for (const rest of batch.slice(batch.indexOf(owner) + 1)) rest.problem = 'skipped'
          break
        }
      }
    }
    if (apply) complete.value = true
    else checked.value = true
  } finally {
    busy.value = false
    if (!disposed) emit('busy', false)
  }
}
</script>

<style scoped>
.upgrade { overflow-wrap: anywhere; }
.owner { border-top: 1px solid var(--el-border-color); padding: 8px 0; }
.owner :deep(.el-checkbox) { white-space: normal; height: auto; margin-block: 6px; }
.owner [role=alert] { color: var(--el-color-danger); }
</style>

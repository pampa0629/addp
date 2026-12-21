<template>
  <section v-if="execution.status === 'failed' && taskId && (canEdit || canRun)" class="run-actions">
    <el-button v-if="canEdit" :disabled="busy" @click="emit('edit', taskId)">{{ label('editDraft') }}</el-button>
    <template v-if="canRun">
      <span v-if="execution.parent_execution_id">{{ label('fromParent') }}</span>
      <template v-else-if="validRelease">
        <el-button v-if="state === 'idle' || state === 'unavailable'" type="primary" plain @click="check">
          {{ label('checkRun') }} #{{ number }} · V{{ revision }}
        </el-button>
        <span v-if="state === 'checking'" role="status">{{ label('checking') }}</span>
        <template v-else-if="state === 'confirm' || state === 'sending'">
          <el-alert :closable="false" type="warning" :title="label('confirmRun', { number, revision })" />
          <el-button :disabled="busy" @click="state = 'idle'">{{ label('cancelRun') }}</el-button>
          <el-button type="primary" :loading="busy" @click="submit">{{ label('startRun') }}</el-button>
        </template>
        <span v-else-if="state === 'accepted'" role="status">{{ label('submitted', { id: receipt }) }}</span>
        <span v-else-if="state !== 'idle'" role="alert">{{ label(state) }}</span>
      </template>
    </template>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  execution: { type: Object, required: true },
  number: Number, revision: Number, canRun: Boolean, canEdit: Boolean,
  readLive: { type: Function, required: true }, start: { type: Function, required: true }
})
const emit = defineEmits(['edit'])
const { t } = useI18n()
const label = (key, values) => t('common.versionReview.' + key, values)
const taskId = computed(() => /^[1-9]\d*$/.test(props.execution.source_task_id) ? props.execution.source_task_id : null)
const validRelease = computed(() => [props.number, props.revision].every(n => Number.isSafeInteger(n) && n > 0))
const state = ref('idle')
const receipt = ref('')
const busy = computed(() => ['checking', 'sending'].includes(state.value))
let generation = 0
watch(() => props.canRun, () => {
  generation++
  if (['confirm', 'checking'].includes(state.value)) state.value = 'idle'
})

async function check() {
  if (busy.value || !props.canRun) return
  const request = ++generation
  state.value = 'checking'
  try {
    const live = await props.readLive(taskId.value)
    if (request !== generation) return
    state.value = live?.number === props.number && live.revision === props.revision ? 'confirm' : 'replaced'
  } catch {
    if (request === generation) state.value = 'unavailable'
  }
}

async function submit() {
  if (state.value !== 'confirm' || !props.canRun || props.execution.parent_execution_id) return
  state.value = 'sending'
  try {
    // Always send the execution's original number. The owner rechecks it under lock.
    const result = await props.start(taskId.value, props.number)
    receipt.value = result?.execution_id
    state.value = receipt.value ? 'accepted' : 'unconfirmed'
  } catch (error) {
    const status = error.response?.status
    state.value = status >= 400 && status < 500 ? 'rejected' : 'unconfirmed'
  }
}
</script>

<style scoped>
.run-actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin: 12px 0; overflow-wrap: anywhere; }
.run-actions :deep(.el-button) { margin: 0; }
</style>

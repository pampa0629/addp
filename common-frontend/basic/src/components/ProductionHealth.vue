<template>
  <details class="release-health" @toggle="toggle">
    <summary>{{ label('title') }} · #{{ number }}</summary>
    <small>{{ label(personal ? 'personal' : 'visible') }} {{ label('scope') }}</small>
    <el-button link type="primary" :loading="loading" @click="load">{{ label('refresh') }}</el-button>
    <p v-if="failed" role="alert">{{ label('unavailable') }}</p>
    <div v-else-if="samples.length" class="samples">
      <section v-for="(sample, index) in samples" :key="sample.number">
        <strong>{{ label(index ? 'previous' : 'current') }} · #{{ sample.number }} / V{{ sample.revision }}</strong>
        <p v-if="!sample.first">{{ label('empty') }}</p>
        <template v-else>
          <p>{{ label('first') }} · {{ describe(sample.first) }}</p>
          <strong>{{ sample.rate == null ? label('unsettled') : label('rate', sample) }}</strong>
          <p>{{ label('counts', sample) }}</p>
          <p>{{ sample.average == null ? label('untimed') : label('average', sample) }}</p>
          <details>
            <summary>{{ label('runs', { count: sample.recent.length }) }}</summary>
            <div v-for="run in sample.recent" :key="run.execution_id" class="run">
              {{ describe(run) }}
              <div v-if="run.failure_category">{{ t('common.executionFailure.' + run.failure_category) }} {{ run.error_code }}</div>
              <small>{{ run.execution_id }}</small>
            </div>
          </details>
        </template>
      </section>
      <small v-if="samples.length === 1">{{ label('noPrevious') }}</small>
    </div>
  </details>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { releaseSamples } from '../utils/releaseHealth.mjs'

const props = defineProps({
  taskId: { type: [Number, String], required: true }, number: { type: Number, required: true },
  revision: Number, read: { type: Function, required: true }, personal: Boolean
})
const { t, locale } = useI18n()
const label = (key, values) => t('common.orchestration.health.' + key, values)
const samples = ref([]), loading = ref(false), failed = ref(false)
let expanded = false, generation = 0
function describe(run) {
  const parts = [new Date(run.created_at).toLocaleString(locale.value), label(run.status)]
  if (Number.isSafeInteger(run.duration_ms) && run.duration_ms >= 0) parts.push(label('duration', { ms: run.duration_ms }))
  return parts.join(' · ')
}
function toggle(event) {
  expanded = event.target.open
  if (expanded) load()
}
async function load() {
  const request = ++generation
  samples.value = []
  failed.value = false
  loading.value = true
  try {
    const result = await props.read(props.taskId, props.number)
    if (generation === request) samples.value = releaseSamples(result, props.number, props.revision)
  } catch {
    if (generation === request) failed.value = true
  } finally {
    if (generation === request) loading.value = false
  }
}
watch(() => [props.taskId, props.number, props.revision], () => {
  generation++
  samples.value = []
  if (expanded) load()
})
</script>

<style scoped>
.release-health { margin-block: 8px; overflow-wrap: anywhere; }
summary { cursor: pointer; color: var(--el-color-primary); }
.samples { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(230px, 100%), 1fr)); gap: 10px; margin-block: 8px; }
.samples section { border: 1px solid var(--el-border-color); border-radius: var(--el-border-radius-base); padding: 10px; }
.samples p, .run { margin: 6px 0; }
small { color: var(--el-text-color-secondary); }
</style>

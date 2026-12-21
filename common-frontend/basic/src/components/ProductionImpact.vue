<template>
  <section class="production-impact" :aria-busy="loading">
    <div class="heading">
      <strong>{{ label('title') }}</strong>
      <el-button v-if="canRead && !loading && !failed" link type="primary" @click="load">{{ label('refresh') }}</el-button>
    </div>
    <p v-if="!canRead">{{ label('denied') }}</p>
    <p v-else-if="loading">{{ label('loading') }}</p>
    <div v-else-if="failed" role="alert">
      {{ label('failed') }}
      <el-button link type="primary" @click="load">{{ t('common.orchestration.retry') }}</el-button>
    </div>
    <p v-else-if="!rows.length">{{ label('empty') }}</p>
    <template v-else>
      <p>{{ label('count', summary) }}</p>
      <p>{{ label('guard') }}</p>
      <el-alert v-if="candidate" :closable="false" :type="manualOnly ? 'warning' : 'info'"
        :title="label(manualOnly ? 'manual' : 'candidate', { revision: candidate })" />
      <ProductionUpgrade v-if="canUpgrade && !candidate && summary.older"
        :key="module + '/' + taskId + '/' + releaseNumber" :rows="rows" :api="api" :module="module" :task-id="taskId"
        :release-number="releaseNumber" :revision="revision" @busy="emit('busy', $event)" @refresh="load" />
      <ProductionUpgrade v-if="canUpgrade && !candidate && rows.some(r => r.upgraded && r.target_number === releaseNumber)"
        rollback :key="'rollback/' + module + '/' + taskId + '/' + releaseNumber" :rows="rows" :api="api" :module="module" :task-id="taskId"
        :release-number="releaseNumber" :revision="revision" @busy="emit('busy', $event)" @refresh="load" />
      <ul>
        <li v-for="(row, index) in rows" :key="row.id + '/' + row.target_number">
          <div class="heading">
            <strong>{{ row.name }} (ID {{ row.id }}) · #{{ row.release_number }}</strong>
            <span>{{ row.enabled ? row.schedule : label('inactive') }}</span>
          </div>
          <span>{{ label('uses') }} #{{ row.target_number }} / V{{ row.target_revision }}</span>
          <el-tag size="small" :type="row.target_number === releaseNumber ? 'success' : 'info'">
            {{ label(row.target_number === releaseNumber ? 'current' : 'earlier') }}
          </el-tag>
          <span v-if="candidate">{{ label(row.target_revision === candidate ? 'same' : 'different') }}</span>
          <el-button v-if="row.target_number < releaseNumber" link type="primary"
            :loading="row.checking" @click="inspect(row)">{{ label('inspect') }} #{{ releaseNumber }}</el-button>
          <ProductionHealth v-if="rows[index - 1]?.id !== row.id" :task-id="row.id" :number="row.release_number" :read="api.releaseHealth" />
          <p v-if="row.problem" role="alert">{{ label('unverified') }}</p>
          <p v-else-if="row.steps?.length === 0">{{ label('nested') }}</p>
          <p v-for="step in row.steps" :key="step.id">
            {{ step.name }} · {{ label(step.status, { number: releaseNumber, revision }) }}
          </p>
        </li>
      </ul>
    </template>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ProductionHealth from './ProductionHealth.vue'
import ProductionUpgrade from './ProductionUpgrade.vue'
import { inspectImpact } from '../utils/productionImpact.mjs'

const props = defineProps({
  api: { type: Object, required: true }, canRead: Boolean, canUpgrade: Boolean,
  module: { type: String, required: true }, taskId: { type: [Number, String], required: true },
  releaseNumber: { type: Number, required: true }, revision: { type: Number, required: true },
  candidate: Number, manualOnly: Boolean
})
const emit = defineEmits(['busy'])
const { t } = useI18n()
const label = (key, params) => t('common.orchestration.impact.' + key, params)
const loading = ref(false)
const failed = ref(false)
const rows = ref([])
const summary = computed(() => ({
  owners: new Set(rows.value.map(r => r.id)).size,
  pins: rows.value.length,
  older: rows.value.filter(r => r.target_number < props.releaseNumber).length
}))
let generation = 0

async function load() {
  const current = ++generation
  rows.value = []
  failed.value = false
  loading.value = props.canRead
  if (!props.canRead) return
  try {
    const data = await props.api.impacts(props.module, props.taskId)
    if (!Array.isArray(data) || data.some(row =>
      ![row.id, row.release_number, row.target_number, row.target_revision].every(n => Number.isSafeInteger(n) && n > 0) ||
      row.target_number > props.releaseNumber ||
      (row.target_number === props.releaseNumber && row.target_revision !== props.revision)
    )) throw new Error('invalid production dependency')
    if (generation === current) rows.value = data.map(row => ({ ...row, steps: null, checking: false, problem: false }))
  } catch {
    if (generation === current) failed.value = true
  } finally {
    if (generation === current) loading.value = false
  }
}

async function inspect(row) {
  if (row.checking || !props.canRead) return
  const current = generation
  row.steps = null
  row.problem = false
  row.checking = true
  try {
    row.steps = await inspectImpact(props.api, row, props, () => current === generation && props.canRead)
  } catch {
    row.problem = true
  } finally {
    row.checking = false
  }
}

watch(() => [props.module, props.taskId, props.canRead, props.releaseNumber, props.revision], load, { immediate: true })
</script>

<style scoped>
.production-impact { background: var(--el-fill-color-light); padding: 12px; border-radius: var(--el-border-radius-base); overflow-wrap: anywhere; }
.heading { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px; }
.production-impact p, .production-impact ul { margin: 6px 0 0; }
.production-impact ul { padding: 0; list-style: none; }
.production-impact li { padding: 8px 0; border-top: 1px solid var(--el-border-color); }
.production-impact li > span { margin-inline-end: 8px; }
</style>

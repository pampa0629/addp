<template>
  <section class="production-impact" :aria-busy="loading">
    <strong>{{ label('title') }}</strong>
    <p v-if="!canRead">{{ label('denied') }}</p>
    <p v-else-if="loading">{{ label('loading') }}</p>
    <div v-else-if="failed" role="alert">
      {{ label('failed') }}
      <el-button link type="primary" @click="load">{{ t('common.orchestration.retry') }}</el-button>
    </div>
    <p v-else-if="!rows.length">{{ label('empty') }}</p>
    <template v-else>
      <p>{{ label('guard') }}</p>
      <ul>
        <li v-for="row in rows" :key="row.id + '/' + row.target_number">
          {{ row.name }} (ID {{ row.id }}) · #{{ row.release_number }}
          · {{ label('uses') }} #{{ row.target_number }} / V{{ row.target_revision }}
          · {{ row.enabled ? row.schedule : label('inactive') }}
        </li>
      </ul>
    </template>
  </section>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
const props = defineProps({
  api: { type: Object, required: true }, canRead: Boolean,
  module: { type: String, required: true }, taskId: { type: [Number, String], required: true }
})
const { t } = useI18n()
const label = key => t('common.orchestration.impact.' + key)
const loading = ref(false)
const failed = ref(false)
const rows = ref([])
let generation = 0

async function load() {
  const current = ++generation
  rows.value = []
  failed.value = false
  loading.value = props.canRead
  if (!props.canRead) return
  try {
    const data = await props.api.impacts(props.module, props.taskId)
    if (!Array.isArray(data)) throw new Error()
    if (generation === current) rows.value = data
  } catch {
    if (generation === current) failed.value = true
  } finally {
    if (generation === current) loading.value = false
  }
}
watch(() => [props.module, props.taskId, props.canRead], load, { immediate: true })
</script>

<style scoped>
.production-impact { background: var(--el-fill-color-light); padding: 12px; border-radius: var(--el-border-radius-base); overflow-wrap: anywhere; }
.production-impact p, .production-impact ul { margin: 6px 0 0; }
.production-impact ul { padding-inline-start: 18px; }
</style>

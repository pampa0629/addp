<template>
  <div v-loading="loading" data-testid="trino-sources">
    <div class="source-info">
      <span>{{ t('system.engine.trinoSources.scope') }}</span>
      <el-button :disabled="loading" @click="load">{{ t('system.engine.actions.refresh') }}</el-button>
    </div>
    <el-alert v-if="failed" :title="t('system.engine.trinoSources.failed')" type="error" :closable="false" />
    <el-table v-else :data="sources" :empty-text="t('system.engine.trinoSources.empty')">
      <el-table-column prop="id" label="ID" width="80" />
      <el-table-column prop="name" :label="t('system.engine.columns.name')" min-width="160" />
      <el-table-column prop="engine_type" :label="t('system.engine.columns.type')" min-width="120" />
      <el-table-column :label="t('system.engine.trinoSources.catalog')" min-width="150">
        <template #default="{ row }"><code>{{ row.catalog_name }}</code></template>
      </el-table-column>
      <el-table-column :label="t('system.engine.trinoSources.binding')" width="150">
        <template #default><el-tag type="success">{{ t('system.engine.trinoSources.matched') }}</el-tag></template>
      </el-table-column>
    </el-table>
  </div>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { createLatestRequestScope, listSourceEngines } from '@common-ui'

const props = defineProps({ engineId: { type: [Number, String], required: true } })
const { t } = useI18n()
const sources = ref([])
const loading = ref(false)
const failed = ref(false)
const requests = createLatestRequestScope()

async function load() {
  const ticket = requests.invalidate()
  sources.value = []
  failed.value = false
  loading.value = true
  try {
    const visible = await requests.request(options => listSourceEngines(props.engineId, options))
    if (requests.current(ticket)) sources.value = visible
  } catch {
    if (requests.current(ticket)) failed.value = true
  } finally {
    if (requests.current(ticket)) loading.value = false
  }
}
onMounted(load)
onBeforeUnmount(() => requests.dispose())
</script>

<style scoped>
.source-info { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 12px; color: var(--addp-text-secondary); }
</style>

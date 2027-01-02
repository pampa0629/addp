<template>
  <section class="gim" :aria-label="t('manager.gim.title')">
    <header>
      <h3>{{ t('manager.gim.title') }}</h3>
      <span>{{ t('manager.gim.summary', { nodes: summary.node_count, edges: summary.edge_count }) }}</span>
    </header>
    <el-alert v-if="summary.missing_child_count" type="warning" :closable="false"
      :title="t('manager.gim.missing', { count: summary.missing_child_count })" />
    <div class="controls">
      <el-radio-group v-model="kind" :aria-label="t('manager.gim.title')">
        <el-radio-button v-for="type in ['tower', 'wire']" :key="type" :value="type">
          {{ t('manager.gim.' + type) }} ({{ counts[type] }})
        </el-radio-button>
      </el-radio-group>
      <el-input v-model="search" clearable :placeholder="t('manager.gim.search')" :aria-label="t('manager.gim.search')" />
    </div>
    <el-table :data="pageRows" row-key="id" height="100%" stripe>
      <el-table-column v-for="(field, index) in fields" :key="field" :label="t('manager.gim.' + field)"
        :min-width="index === 0 ? 170 : 125" show-overflow-tooltip>
        <template #default="{ row }">{{ row[keys[index]] || '—' }}</template>
      </el-table-column>
    </el-table>
    <el-pagination v-if="filtered.length > limit" v-model:current-page="page" :page-size="limit"
      :total="filtered.length" layout="prev, pager, next" :pager-count="5" />
    <small>{{ t('manager.gim.note') }}</small>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({ data: { type: Object, required: true } })
const { t } = useI18n()
const limit = 20
const kind = ref('tower')
const search = ref('')
const page = ref(1)
const keys = ['id', 'label', 'parameter', 'measure']
const fields = computed(() => kind.value === 'tower'
  ? ['id', 'number', 'nominal', 'height'] : ['id', 'phase', 'bundle', 'length'])
const summary = computed(() => props.data.item_meta?.attributes?.find(a => a.key === 'format_info')?.value?.gim || {})
const rows = computed(() => props.data.rows || [])
const counts = computed(() => ({ tower: rows.value.filter(r => r.kind === 'tower').length,
  wire: rows.value.filter(r => r.kind === 'wire').length }))
const filtered = computed(() => {
  const query = search.value.trim().toLowerCase()
  return rows.value.filter(row => row.kind === kind.value && keys.some(key => String(row[key] || '').toLowerCase().includes(query)))
})
const pageRows = computed(() => filtered.value.slice((page.value - 1) * limit, page.value * limit))
watch([search, kind], () => { page.value = 1 })
watch(kind, () => { search.value = '' })
watch(rows, () => {
  kind.value = counts.value.tower || !counts.value.wire ? 'tower' : 'wire'
  search.value = ''
  page.value = 1
}, { immediate: true })
</script>

<style scoped>
.gim {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 18px;
  flex: 1;
  min-height: 0;
  min-width: 0;
  overflow: auto;
}
header, .controls { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
h3 { margin: 0; font-size: 16px; font-weight: 600; }
header span, small { font-size: 13px; line-height: 1.6; color: var(--el-text-color-secondary); }
.el-input { max-width: 250px; }
.el-table { flex: 1; min-height: 180px; }
.el-pagination { align-self: flex-end; }
</style>

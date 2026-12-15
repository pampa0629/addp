<template>
  <section class="service-list" :data-load-state="loading ? 'loading' : error ? 'error' : 'loaded'">
    <header>
      <h1>{{ t(isMap ? 'service.map.title' : prefix + 'listTitle') }}</h1>
      <el-button v-if="canCreate" type="primary" @click="emit('create')">{{ t(isMap ? 'service.map.create' : prefix + 'createBtn') }}</el-button>
    </header>
    <form class="filters" @submit.prevent="search">
      <el-input v-model="keyword" :aria-label="placeholder" :placeholder="placeholder" clearable @clear="search" />
      <slot name="filters" />
      <el-button v-if="!isMap" native-type="submit" type="primary" plain>{{ t('service.common.search') }}</el-button>
      <el-button :loading="loading" @click="reload">{{ t('service.common.refresh') }}</el-button>
    </form>
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <slot name="feedback" />
    <el-table v-loading="loading" :data="rows" :empty-text="t(isMap ? 'service.common.noData' : prefix + 'emptyText')" row-key="id">
      <el-table-column :label="t('service.map.serviceTitle')" min-width="175">
        <template #default="{ row }">
          <strong :title="row.title">{{ row.title || row.service_name || row.name }}</strong>
          <small :title="row.service_name || row.name" v-if="row.title && row.title !== (row.service_name || row.name)">{{ row.service_name || row.name }}</small>
        </template>
      </el-table-column>
      <slot />
      <el-table-column :label="t(kind === 'registered' ? 'service.registered.colHealthStatus' : 'service.common.status')" width="116">
        <template #default="{ row }"><ServiceStatus :kind="kind" :service="row" /></template>
      </el-table-column>
      <el-table-column v-if="!isMap" :label="t('service.common.createdAt')" width="125">
        <template #default="{ row }">{{ row.created_at ? new Date(row.created_at).toLocaleDateString(locale) : '—' }}</template>
      </el-table-column>
      <el-table-column :label="t('service.common.actions')" fixed="right" :width="locale.startsWith('zh') ? 174 : 226">
        <template #default="{ row }">
          <div class="actions">
            <el-button link type="primary" @click="emit('detail', row.id)">{{ t('service.common.detail') }}</el-button>
            <slot name="actions" :row="row" />
          </div>
        </template>
      </el-table-column>
    </el-table>
    <el-pagination v-if="total > 0" v-model:current-page="state.page" v-model:page-size="state.limit"
      :total="total" :page-sizes="[10, 20, 50, 100]" layout="total, sizes, prev, pager, next" :pager-count="5" @change="!isMap && reload()" />
  </section>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ServiceStatus from './ServiceStatus.vue'
import { useListFilters } from '../store/listFilters'

const props = defineProps({
  kind: { type: String, required: true },
  rows: { type: Array, required: true },
  total: { type: Number, required: true },
  loading: Boolean, canCreate: Boolean, error: String
})
const emit = defineEmits(['load', 'detail', 'create'])
const { t, locale } = useI18n()
const prefix = 'service.' + props.kind + '.'
const isMap = props.kind === 'map'
const placeholder = computed(() => t(isMap ? 'service.map.search' : prefix + 'searchPlaceholder'))
const state = useListFilters()[props.kind]
const keyword = ref(state.search)
function reload() {
  emit('load', state)
}
function search() {
  state.search = keyword.value.trim()
  // A page change already triggers the pagination event.
  if (state.page !== 1 && props.total > 0) state.page = 1
  else {
    state.page = 1
    if (!isMap) reload()
  }
}
if (isMap) watch(keyword, search)
else onMounted(reload)
</script>

<style scoped>
.service-list { padding: 24px; display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; }
header, .filters, .actions { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
header { justify-content: space-between; }
h1 { font-size: 22px; line-height: 32px; margin: 0; color: var(--addp-text-primary); }
.filters .el-input { width: min(320px, 100%); }
.actions { flex-wrap: nowrap; white-space: nowrap; }
.service-list :deep(.el-button + .el-button) { margin-left: 0; }
strong, small { display: block; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
strong { color: var(--addp-text-primary); font-weight: 500; }
small { color: var(--addp-text-secondary); font-size: 12px; }
.el-pagination { justify-content: flex-end; flex-wrap: wrap; row-gap: 8px; }
@media (max-width: 700px) { .service-list { padding: 16px; } }
</style>

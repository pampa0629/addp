<template>
  <ServiceList :kind="kind" :data-testid="kind + '-service-list'" :rows="rows" :total="total"
    :loading="loading" :error="error" :can-create="canWrite('create')" @load="load"
    @create="open('create')" @detail="open">
    <template v-if="kind === 'query'">
      <el-table-column :label="t('service.query.colConfigType')" min-width="112">
        <template #default="{ row }">{{ configTypes[row.config_type] || row.config_type }}</template>
      </el-table-column>
      <el-table-column :label="t('service.query.colDataSource')" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">{{ row.config_type === 'table' ? [row.schema_name, row.table_name].filter(Boolean).join('.') : configTypes[row.config_type] }}</template>
      </el-table-column>
      <el-table-column :label="t('service.query.colProtocols')" min-width="145">
        <template #default="{ row }">{{ getEnabledProtocols(row).map(p => p.name).join(' · ') || '—' }}</template>
      </el-table-column>
    </template>
    <template v-else-if="kind === 'tile'">
      <el-table-column :label="t('service.tile.colLayers')" min-width="110">
        <template #default="{ row }">{{ t('service.serviceCard.layerCount', { count: row.layers?.length || 0 }) }}</template>
      </el-table-column>
      <el-table-column :label="t('service.tile.colProtocols')" min-width="145">
        <template #default="{ row }">{{ getTileProtocolTypes(row).map(key => key === 'ogc_api' ? 'OGC Tiles' : key.toUpperCase()).join(' · ') || '—' }}</template>
      </el-table-column>
    </template>
    <template v-else>
      <el-table-column :label="t('service.graph.colConfigType')" min-width="140">
        <template #default="{ row }">{{ t(row.config_type === 'shape' ? 'service.graph.shapeMode' : 'service.graph.cypherMode') }}</template>
      </el-table-column>
      <el-table-column :label="t('service.graph.colNodeShape')" min-width="180" show-overflow-tooltip>
        <template #default="{ row }">{{ row.config_type === 'shape' ? row.node_shape : row.cypher_query }}</template>
      </el-table-column>
    </template>
    <el-table-column v-if="kind !== 'tile'" :label="t('service.query.colAccess')" width="110">
      <template #default="{ row }">{{ t(row.public_access ? 'service.common.public' : 'service.common.private') }}</template>
    </el-table-column>
    <template #actions="{ row }">
      <el-button v-if="(kind !== 'query' || row.can_manage) && canWrite('update')" link type="primary" @click="open(row.id + '/edit')">{{ t('service.common.edit') }}</el-button>
      <el-button v-if="(kind !== 'query' || row.service_owner) && auth.hasPermission('service.definition.delete')" link type="danger" :disabled="deleting" @click="remove(row)">{{ t('service.common.delete') }}</el-button>
    </template>
  </ServiceList>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useI18n } from 'vue-i18n'
import ServiceList from '../components/ServiceList.vue'
import { useAuthStore } from '../store/auth'
import { useListFilters } from '../store/listFilters'
import { navigateServiceRoute } from '../utils/moduleNavigation'
import { getEnabledProtocols, getTileProtocolTypes } from '../utils/serviceHelper'
import query from '../api/queryService'
import graph from '../api/graphQueryService'
import tile from '../api/tileService'

const { kind } = defineProps({ kind: { type: String, required: true } })
const api = { query, graph, tile }[kind]
const router = useRouter()
const auth = useAuthStore()
const { t } = useI18n()
const state = useListFilters()[kind]
const rows = ref([])
const loading = ref(true)
const deleting = ref(false)
const error = ref('')
const total = ref(0)
const configTypes = computed(() => ({
  table: t('service.query.configTypeTable'), sql: t('service.query.configTypeSql'), analytical: t('service.query.configTypeAnalytical')
}))
const canWrite = action => auth.hasPermission('service.definition.' + action) &&
  (kind === 'tile' || auth.hasPermission('system.engine_catalog.read'))
const open = suffix => navigateServiceRoute(router, router.currentRoute.value.path.replace(/\/$/, '') + '/' + suffix)

function list({ page, limit, search }) {
  if (kind === 'tile') {
    const params = { offset: (page - 1) * limit, limit }
    return search ? tile.searchServices({ ...params, keyword: search }) : tile.listServices(params)
  }
  const params = kind === 'graph' ? { page, page_size: limit } : { page, limit }
  if (search) params.search = search
  return api.listServices(params)
}

let request = 0
async function load() {
  const current = ++request
  loading.value = true
  error.value = ''
  try {
    const result = await list(state)
    if (current !== request) return
    rows.value = result.data || []
    total.value = result.total || 0
  } catch (failure) {
    if (current !== request) return
    rows.value = []
    error.value = t('service.' + kind + '.loadFailed') + ' · ' + failure.message
  } finally {
    if (current === request) loading.value = false
  }
}

async function remove(row) {
  if (deleting.value) return
  deleting.value = true
  try {
    await ElMessageBox.confirm(t('service.' + kind + '.deleteConfirm', { name: row.service_name }), t('service.common.deleteConfirmTitle'), {
      type: 'warning', customClass: 'addp-message-box', autofocus: false,
      confirmButtonText: t('service.common.delete'), cancelButtonText: t('service.common.cancel'), confirmButtonClass: 'el-button--danger'
    })
    if (kind === 'query') await query.deleteService(row.id, row.version)
    else await api.deleteService(row.id)
    ElMessage.success(t('service.' + kind + '.deleteSuccess'))
    if (rows.value.length === 1 && state.page > 1) state.page--
    else await load()
  } catch (failure) {
    if (failure !== 'cancel' && failure !== 'close') ElMessage.error(t('service.' + kind + '.deleteFailed') + ' · ' + failure.message)
  } finally {
    deleting.value = false
  }
}
</script>

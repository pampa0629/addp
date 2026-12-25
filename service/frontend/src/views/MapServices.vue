<template>
  <section class="map-services">
    <ServiceList v-if="!route.params.id" kind="map" :rows="pageRows" :total="filteredServices.length"
      :can-create="mayCreate" :loading="loading" :error="error" @load="load" @create="openCreate"
      @detail="id => navigateServiceRoute(router, `/maps/${id}`)">
      <template #filters>
        <el-select v-model="filters.status" style="width: 150px" :aria-label="t('service.map.status')" @change="filters.page = 1">
          <el-option :label="t('service.map.allStatuses')" value="all" />
          <el-option v-for="status in ['draft', 'published', 'offlineStatus']" :key="status" :label="t('service.map.' + status)" :value="status" />
        </el-select>
      </template>
      <template #feedback>
        <el-alert v-if="publicationError" type="error" show-icon :title="publicationError.title"
          :description="publicationError.message" @close="publicationError = null">
          <el-button v-if="publicationError.conflict" link type="primary" @click="load">{{ t('service.query.reloadDefinition') }}</el-button>
        </el-alert>
      </template>
      <el-table-column prop="map_name" :label="t('service.map.object')" min-width="165" show-overflow-tooltip />
      <el-table-column :label="t('service.map.address')" min-width="260">
        <template #default="{ row }"><el-input v-if="row.wms_url" :model-value="row.wms_url" readonly /></template>
      </el-table-column>
      <template #actions="{ row }">
        <MapActions :row="row" inline :busy="active === row.id" @change="changePublication" @preview="preview" />
      </template>
    </ServiceList>
    <ServiceDetail v-else kind="map" :aria-label="t('service.map.detailTitle')" :service="detail" :loading="loading"
      :edit-disabled="active !== null" @saved="Object.assign(detail, $event)" @reload="load"
      :empty-text="error || t('service.map.notFound')" @back="navigateServiceRoute(router, '/maps', { history: 'replace' })">
      <template #actions>
        <MapActions :row="detail" :busy="active === detail.id" @change="changePublication" @preview="preview" />
      </template>
      <template #feedback>
        <el-alert v-if="error && detail" type="error" :closable="false" :title="error" />
        <el-alert v-if="publicationError" type="error" show-icon :title="publicationError.title"
          :description="publicationError.message" @close="publicationError = null">
          <el-button v-if="publicationError.conflict" link type="primary" @click="load">{{ t('service.query.reloadDefinition') }}</el-button>
        </el-alert>
      </template>
      <template #overview>
        <el-descriptions :column="1" border>
          <el-descriptions-item :label="t('service.map.name')">{{ detail.name }}</el-descriptions-item>
          <el-descriptions-item :label="t('service.map.object')">{{ detail.map_name }}</el-descriptions-item>
          <el-descriptions-item v-if="detailEngine" :label="t('service.tile.servingEngine')">{{ detailEngine.name }}</el-descriptions-item>
          <el-descriptions-item :label="t('service.management.engineId')">{{ detail.serving_engine_id }}</el-descriptions-item>
        </el-descriptions>
      </template>
      <template #configuration>
        <ServiceSourceGrant v-if="detail.published || detail.source_revision" kind="map" :service="detail" :engine-id="detailSource?.engineId" :item-id="detail.source_item_id" />
        <el-descriptions :column="1" border>
          <el-descriptions-item v-if="detailSource?.engineId" :label="t('service.map.sourceEngineName')">{{ detailSource.engineName || '—' }}</el-descriptions-item>
          <el-descriptions-item v-if="detailSource?.engineId" :label="t('service.map.sourceEngineId')">{{ detailSource.engineId }}</el-descriptions-item>
          <el-descriptions-item v-if="detailSource?.path" :label="t('service.map.source')">{{ detailSource.path }}</el-descriptions-item>
          <el-descriptions-item :label="t('service.map.sourceItemId')">{{ detail.source_item_id }}</el-descriptions-item>
        </el-descriptions>
        <el-descriptions :column="1" border>
          <el-descriptions-item :label="t('service.map.consumerContract')"><code>{{ detail.consumer_impact?.contract_fingerprint || '—' }}</code></el-descriptions-item>
          <el-descriptions-item :label="t('service.map.addressImpact')">{{ t(detail.consumer_impact?.address_stable ? 'service.map.addressStable' : 'service.map.addressMayChange') }}</el-descriptions-item>
          <el-descriptions-item :label="t('service.map.titleImpact')">{{ t(detail.consumer_impact?.title_change_affects_consumers ? 'service.map.titleAffectsConsumers' : 'service.map.titleDoesNotAffectConsumers') }}</el-descriptions-item>
          <el-descriptions-item :label="t('service.map.lifecycleImpact')">{{ t('service.map.offlineAffectsConsumers') }}</el-descriptions-item>
          <el-descriptions-item :label="t('service.map.sourceGrantImpact')">{{ t('service.map.sourceGrantStopsMap') }}</el-descriptions-item>
        </el-descriptions>
      </template>
      <template v-if="detail?.wms_url" #invoke>
        <el-card :header="t('service.map.address')">
          <el-input :model-value="detail.wms_url" :aria-label="t('service.map.address')" readonly>
            <template #append><el-button @click="copyURL">{{ t('service.common.copy') }}</el-button></template>
          </el-input>
          <el-button v-if="detail.published && !detail.offline && !detail.can_manage && auth.hasPermission('service.data_read.execute')"
            class="member-preview" type="primary" :loading="active === detail.id" @click="preview(detail)">
            {{ t('service.map.memberPreview') }}
          </el-button>
        </el-card>
      </template>
    </ServiceDetail>

    <el-dialog class="addp-dialog" v-model="creating" :title="t('service.map.create')" width="min(720px, 94vw)" @closed="reset">
      <el-alert v-if="formError" type="error" :closable="false" :title="formError" />
      <el-form label-position="top" @submit.prevent="save">
        <el-form-item :label="t('service.map.name')" required :error="nameError">
          <template #label>
            {{ t('service.map.name') }}
            <span class="name-hint">{{ t('service.map.nameRule') }}</span>
          </template>
          <el-input v-model="form.name" :aria-invalid="Boolean(nameError)" @input="nameTouched = true" @blur="nameTouched = true" />
        </el-form-item>
        <el-form-item :label="t('service.map.titleLabel')" required><el-input v-model.trim="form.title" /></el-form-item>
        <el-form-item :label="t('service.tile.servingEngine')" required>
          <el-select v-model="form.serving_engine_id" @change="selectSource(null)">
            <el-option v-for="engine in engines" :key="engine.id" :label="engine.name" :value="engine.id" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="isPostgisPublication" :label="t('service.map.delegation')">
          <el-tag :type="currentEngine.delegation_ready ? 'success' : 'info'">
            {{ t(currentEngine.delegation_ready ? 'service.map.delegationReady' : 'service.map.delegationPending') }}
          </el-tag>
        </el-form-item>
        <el-form-item v-if="currentEngine" :label="t(isPostgisPublication ? 'service.map.postgisTable' : 'service.map.workspace')" required>
          <ResourceTreePicker
            v-if="creating"
            :key="form.serving_engine_id"
            api-base-url="/api/v1/meta"
            mode="item"
            :engine-filter="isPostgisPublication ? isBoundPostgres : isNFS"
            :node-filter="isPostgisPublication ? isNativeTableVisibleNode : isWorkspaceVisible"
            :selectable-filter="isPostgisPublication ? isNativeTableNode : isWorkspace"
            search-selectable-only
            :show-selection-summary="true"
            @update:model-value="selectSource"
          />
        </el-form-item>
        <el-form-item v-if="currentEngine && !isPostgisPublication" :label="t('service.map.mapName')" required>
          <el-select v-model="form.map_name" :loading="reading" :no-data-text="t('service.map.noMaps')">
            <el-option v-for="name in mapNames" :key="name" :label="name" :value="name" />
          </el-select>
        </el-form-item>
        <el-button type="primary" native-type="submit" :loading="saving" :disabled="!canSave">{{ t('service.map.save') }}</el-button>
      </el-form>
    </el-dialog>

    <el-dialog class="addp-dialog" v-model="previewOpen" :title="previewTitle" width="min(1000px, 96vw)">
      <el-input :model-value="previewURL" :aria-label="t('service.map.address')" readonly />
      <WmsPreview v-if="previewOpen" :url="previewURL" :extent="previewExtent" :srs="previewSRS" :title="previewTitle" @failed="previewFailed" />
    </el-dialog>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ResourceTreePicker } from '@common-ui'
import { navigateServiceRoute } from '../utils/moduleNavigation'
import { isNativeTableNode, isNativeTableVisibleNode } from '../utils/resourceSelection'
import { ElMessage } from 'element-plus'
import ServiceList from '../components/ServiceList.vue'
import ServiceSourceGrant from '../components/ServiceSourceGrant.vue'
import ServiceDetail from '../components/ServiceDetail.vue'
import MapActions from '../components/MapActions.vue'
import { useListFilters } from '../store/listFilters'
import { copyToClipboard } from '../utils/serviceHelper'
import WmsPreview from '../components/WmsPreview.vue'
import client from '../api/client'
import { listServingEngines } from '../api/servingEngines'
import { useAuthStore } from '../store/auth'

const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const mayCreate = computed(() => auth.hasPermission('service.definition.create'))
const services = ref([])
const filters = useListFilters().map
const mapStatus = row => row.offline ? 'offlineStatus' : row.published ? 'published' : 'draft'
const filteredServices = computed(() => {
  const keyword = filters.search.toLowerCase()
  return services.value.filter(row =>
    (filters.status === 'all' || mapStatus(row) === filters.status) &&
    (!keyword || [row.name, row.title, row.map_name].some(value => value?.toLowerCase().includes(keyword)))
  )
})
const pageRows = computed(() => filteredServices.value.slice((filters.page - 1) * filters.limit, filters.page * filters.limit))
const detail = computed(() => services.value.find(row => String(row.id) === route.params.id))
const detailSource = ref(null)
const publicationError = ref(null)
const engines = ref([])
const detailEngine = computed(() => engines.value.find(engine => engine.id === detail.value?.serving_engine_id))
const mapNames = ref([])
const form = reactive({ name: '', title: '', serving_engine_id: null, source_item_id: null, map_name: '' })
const loading = ref(true)
const creating = ref(false)
const saving = ref(false)
const reading = ref(false)
const previewOpen = ref(false)
const previewTitle = ref('')
const active = ref(null)
const error = ref('')
const formError = ref('')
const previewURL = ref('')
const previewExtent = ref([])
const previewSRS = ref('')
const nameTouched = ref(false)
const rejectedName = ref('')
const validName = computed(() => /^[a-z][a-z0-9-]{0,62}$/.test(form.name))
const duplicateName = computed(() => validName.value && (
  form.name === rejectedName.value || services.value.some(row => row.name === form.name)
))
const nameError = computed(() => {
  if (nameTouched.value && !validName.value) return t('service.map.nameError')
  return duplicateName.value ? t('service.map.nameConflict') : ''
})
const canSave = computed(() => validName.value && !duplicateName.value && !reading.value && Object.values(form).every(Boolean))

const currentEngine = computed(() => engines.value.find(engine => engine.id === form.serving_engine_id))
const isPostgisPublication = computed(() => currentEngine.value?.publications?.some(publication =>
  publication.source_type === 'postgresql' && publication.object_type === 'table' && publication.protocol === 'wms'
))
const isBoundPostgres = engine => engine.engine_type === 'postgresql' && Number(engine.id) === currentEngine.value?.source_engine_id
const isWorkspaceVisible = node => ['root', 'directory', 'dir'].includes(node.type) || isWorkspace(node)
const isNFS = engine => engine.engine_type === 'nfs' && !engine.is_builtin
const isWorkspace = node => node?.type === 'file' &&
  (node.metadata?.format || node.metadata?.attributes?.item?.format) === 'smwu'

async function load() {
  loading.value = true
  error.value = ''
  try {
    services.value = (await client.get('/service/maps')).data
    publicationError.value = null
  } catch {
    error.value = t('service.map.failed')
  } finally {
    loading.value = false
  }
}

async function copyURL() {
  if (await copyToClipboard(detail.value.wms_url)) ElMessage.success(t('service.common.copied'))
  else ElMessage.error(t('service.common.copyFailed'))
}

watch(detail, async (row, _, onCleanup) => {
  detailSource.value = null
  if (!row?.can_manage) return
  let activeDetail = true
  onCleanup(() => { activeDetail = false })
  if (mayCreate.value && !detailEngine.value) {
    listServingEngines('map').then(result => { engines.value = result.data }).catch(() => {})
  }
  try {
    const item = await client.get('/meta/items/' + row.source_item_id)
    if (activeDetail) {
      detailSource.value = { path: item.full_name || item.name, engineId: item.engine_id, engineName: item.engine_name }
    }
  } catch {
    // The existing data-item ID remains visible when Meta withholds its path.
  }
})

async function openCreate() {
  creating.value = true
  try {
    engines.value = (await listServingEngines('map')).data
    if (engines.value.length === 1) form.serving_engine_id = engines.value[0].id
  } catch {
    formError.value = t('service.map.failed')
  }
}

let selection = 0
function reset() {
  selection += 1
  nameTouched.value = false
  rejectedName.value = ''
  Object.assign(form, { name: '', title: '', serving_engine_id: null, source_item_id: null, map_name: '' })
  mapNames.value = []
  formError.value = ''
  reading.value = false
}

async function selectSource(resource) {
  const current = ++selection
  const id = resource?.identity?.item_id
  form.source_item_id = id || null
  form.map_name = ''
  mapNames.value = []
  formError.value = ''
  reading.value = Boolean(id)
  if (!id) return
  try {
    const item = await client.get('/meta/items/' + id)
    if (current !== selection) return
    if (isPostgisPublication.value) {
      form.map_name = item.name || ''
      return
    }
    mapNames.value = item.attributes?.format_info?.smwu?.map_names || []
    if (mapNames.value.length === 1) form.map_name = mapNames.value[0]
  } catch {
    if (current === selection) formError.value = t('service.map.failed')
  } finally {
    if (current === selection) reading.value = false
  }
}

async function save() {
  if (!canSave.value || saving.value) return
  saving.value = true
  formError.value = ''
  const requestedName = form.name
  try {
    await client.post('/service/maps', { ...form, serving_engine_id: Number(form.serving_engine_id), source_item_id: Number(form.source_item_id) })
    creating.value = false
    await load()
  } catch (failure) {
    if (failure.response?.status === 409) {
      rejectedName.value = requestedName
    } else {
      formError.value = failure.response?.data?.error || t('service.map.failed')
    }
  } finally {
    saving.value = false
  }
}

async function changePublication(row, action) {
  if (active.value !== null) return
  active.value = row.id
  error.value = ''
  publicationError.value = null
  const verb = action === 'offline' ? 'offline' : row.offline ? 'resume' : 'publish'
  try {
    await client.post('/service/maps/' + row.id + '/' + action, { version: row.version }, { timeout: 90_000 })
    await load()
  } catch (failure) {
    publicationError.value = {
      conflict: failure.response?.data?.error_code === 'resource_version_conflict',
      title: t('service.map.actionFailed', { title: row.title, action: t('service.map.' + verb) }),
      message: failure.response?.data?.error || t('service.map.failed')
    }
  } finally {
    active.value = null
  }
}

async function preview(row) {
  if (active.value !== null) return
  active.value = row.id
  error.value = ''
  publicationError.value = null
  const base = { SERVICE: 'WMS', VERSION: '1.1.1' }
  try {
    const caps = await client.get(row.wms_url, { params: { ...base, REQUEST: 'GetCapabilities' }, responseType: 'text' })
    const box = new DOMParser().parseFromString(caps, 'application/xml').querySelector('Capability > Layer > BoundingBox')
    if (!box) throw new Error(t('service.map.failed'))
    previewExtent.value = ['minx', 'miny', 'maxx', 'maxy'].map(key => Number(box.getAttribute(key)))
    previewSRS.value = box.getAttribute('SRS')
    previewURL.value = row.wms_url
    previewTitle.value = row.title
    previewOpen.value = true
  } catch (failure) {
    previewFailed(failure)
  } finally {
    active.value = null
  }
}

function previewFailed(failure) {
  previewOpen.value = false
  const denied = detail.value && !detail.value.can_manage ? 'service.map.memberDenied' : 'service.map.denied'
  error.value = failure.response?.status === 403 ? t(denied) : t('service.map.failed')
}

onMounted(load)
</script>

<style scoped>
.member-preview { margin-top: 12px; }
.name-hint { margin-inline-start: 0.5em; color: var(--el-text-color-secondary); }
</style>

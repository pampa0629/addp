<template>
  <section class="map-services" v-loading="loading">
    <div class="map-heading">
      <h2>{{ t('service.map.title') }}</h2>
      <el-button v-if="mayCreate" type="primary" @click="openCreate">{{ t('service.map.create') }}</el-button>
    </div>
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <el-table :data="services" row-key="id">
      <el-table-column prop="title" :label="t('service.map.serviceTitle')" />
      <el-table-column prop="map_name" :label="t('service.map.mapName')" />
      <el-table-column :label="t('service.map.status')">
        <template #default="{ row }">{{ t(row.published ? 'service.map.published' : 'service.map.draft') }}</template>
      </el-table-column>
      <el-table-column :label="t('service.map.address')" min-width="260">
        <template #default="{ row }"><el-input v-if="row.wms_url" :model-value="row.wms_url" readonly /></template>
      </el-table-column>
      <el-table-column :label="t('service.map.actions')" width="130">
        <template #default="{ row }">
          <el-button v-if="!row.published && mayPublish" text type="primary" :loading="active === row.id" @click="publish(row)">
            {{ t('service.map.publish') }}
          </el-button>
          <el-button v-if="row.publisher_self && mayPreview" text type="primary" :loading="active === row.id" @click="preview(row)">
            {{ t('service.map.preview') }}
          </el-button>
        </template>
      </el-table-column>
    </el-table>

    <el-dialog v-model="creating" :title="t('service.map.create')" width="min(720px, 94vw)" @closed="reset">
      <el-alert v-if="formError" type="error" :closable="false" :title="formError" />
      <el-form label-position="top" @submit.prevent="save">
        <el-form-item :label="t('service.map.name')" required><el-input v-model.trim="form.name" /></el-form-item>
        <el-form-item :label="t('service.map.serviceTitle')" required><el-input v-model.trim="form.title" /></el-form-item>
        <el-form-item :label="t('service.tile.servingEngine')" required>
          <el-select v-model="form.serving_engine_id">
            <el-option v-for="engine in engines" :key="engine.id" :label="engine.name" :value="engine.id" />
          </el-select>
        </el-form-item>
        <el-form-item :label="t('service.map.workspace')" required>
          <ResourceTreePicker
            v-if="creating"
            api-base-url="/api/v1/meta"
            mode="item"
            :engine-filter="isNFS"
            :selectable-filter="isWorkspace"
            :show-selection-summary="true"
            @update:model-value="selectWorkspace"
          />
        </el-form-item>
        <el-form-item :label="t('service.map.mapName')" required>
          <el-select v-model="form.map_name" :loading="reading" :no-data-text="t('service.map.noMaps')">
            <el-option v-for="name in mapNames" :key="name" :label="name" :value="name" />
          </el-select>
        </el-form-item>
        <el-button type="primary" native-type="submit" :loading="saving" :disabled="!canSave">{{ t('service.map.save') }}</el-button>
      </el-form>
    </el-dialog>

    <el-dialog v-model="previewOpen" :title="previewTitle" width="min(900px, 96vw)" @closed="clearImage">
      <img v-if="imageURL" class="map-preview" :src="imageURL" :alt="previewTitle" />
    </el-dialog>
  </section>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ResourceTreePicker } from '@common-ui'
import client from '../api/client'
import { listServingEngines } from '../api/servingEngines'
import { useAuthStore } from '../store/auth'

const { t } = useI18n()
const auth = useAuthStore()
const mayCreate = computed(() => auth.hasPermission('service.definition.create'))
const mayPublish = computed(() => auth.hasPermission('service.definition.publish'))
const mayPreview = computed(() => auth.hasPermission('service.data_read.execute'))
const services = ref([])
const engines = ref([])
const mapNames = ref([])
const form = reactive({ name: '', title: '', serving_engine_id: null, workspace_item_id: null, map_name: '' })
const loading = ref(false)
const creating = ref(false)
const saving = ref(false)
const reading = ref(false)
const previewOpen = ref(false)
const previewTitle = ref('')
const active = ref(null)
const error = ref('')
const formError = ref('')
const imageURL = ref('')
const canSave = computed(() => !reading.value && Object.values(form).every(Boolean))

const isNFS = engine => engine.engine_type === 'nfs' && !engine.is_builtin
const isWorkspace = node => node?.type === 'file' &&
  (node.metadata?.format || node.metadata?.attributes?.item?.format) === 'smwu'

async function load() {
  loading.value = true
  error.value = ''
  try {
    services.value = (await client.get('/service/maps')).data
  } catch {
    error.value = t('service.map.failed')
  } finally {
    loading.value = false
  }
}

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
  Object.assign(form, { name: '', title: '', serving_engine_id: null, workspace_item_id: null, map_name: '' })
  mapNames.value = []
  formError.value = ''
  reading.value = false
}

async function selectWorkspace(resource) {
  const current = ++selection
  const id = resource?.identity?.item_id
  form.workspace_item_id = id || null
  form.map_name = ''
  mapNames.value = []
  formError.value = ''
  reading.value = Boolean(id)
  if (!id) return
  try {
    const item = await client.get('/meta/items/' + id)
    if (current !== selection) return
    const facts = item.attributes?.format_info?.smwu?.maps || {}
    mapNames.value = Object.keys(facts).filter(name => {
      const sources = Object.values(facts[name].sources || {})
      return facts[name].direct_sources_resolved && sources.length && sources.every(source => source.read_only && source.catalog_path)
    })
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
  try {
    await client.post('/service/maps', { ...form, serving_engine_id: Number(form.serving_engine_id), workspace_item_id: Number(form.workspace_item_id) })
    creating.value = false
    await load()
  } catch (failure) {
    formError.value = failure.response?.data?.error || t('service.map.failed')
  } finally {
    saving.value = false
  }
}

async function publish(row) {
  if (active.value !== null) return
  active.value = row.id
  error.value = ''
  try {
    await client.post('/service/maps/' + row.id + '/publish', {}, { timeout: 90_000 })
    await load()
  } catch (failure) {
    error.value = failure.response?.data?.error || t('service.map.failed')
  } finally {
    active.value = null
  }
}

function clearImage() {
  if (imageURL.value) URL.revokeObjectURL(imageURL.value)
  imageURL.value = ''
}

async function preview(row) {
  if (active.value !== null) return
  active.value = row.id
  error.value = ''
  const base = { SERVICE: 'WMS', VERSION: '1.1.1' }
  try {
    const caps = await client.get(row.wms_url, { params: { ...base, REQUEST: 'GetCapabilities' }, responseType: 'text' })
    const extent = new DOMParser().parseFromString(caps, 'application/xml').querySelector('LatLonBoundingBox')
    if (!extent) throw new Error(t('service.map.failed'))
    const BBOX = ['minx', 'miny', 'maxx', 'maxy'].map(key => extent.getAttribute(key)).join(',')
    const params = { ...base, REQUEST: 'GetMap', LAYERS: 'map', STYLES: '', SRS: 'EPSG:4326', BBOX, WIDTH: 800, HEIGHT: 500, FORMAT: 'image/png' }
    const raster = await client.get(row.wms_url, { params, responseType: 'blob' })
    clearImage()
    imageURL.value = URL.createObjectURL(raster)
    previewTitle.value = row.title
    previewOpen.value = true
  } catch (failure) {
    error.value = failure.response?.status === 403 ? t('service.map.denied') : t('service.map.failed')
  } finally {
    active.value = null
  }
}

onMounted(load)
onUnmounted(clearImage)
</script>

<style scoped>
.map-services { padding: 20px; }
.map-heading { display: flex; align-items: center; justify-content: space-between; margin-bottom: 16px; }
.map-preview { display: block; width: 100%; height: auto; }
</style>

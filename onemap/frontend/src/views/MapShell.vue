<template>
  <main class="onemap-shell" aria-labelledby="onemap-title">
    <header class="onemap-header">
      <div>
        <p class="eyebrow">ADDP</p>
        <h1 id="onemap-title">{{ t('onemap.title') }}</h1>
      </div>
      <el-tag type="info">{{ t('onemap.status') }}</el-tag>
    </header>
    <MapWorkspace
      :layers="layers"
      :loading="loading"
      :error="error"
      :selected-descriptor="selectedDescriptor"
      :descriptor-loading="descriptorLoading"
      @refresh="loadServices"
      @select-layer="selectLayer"
      @open-access="openAccess"
    />
  </main>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { openConsoleRoute } from '@common-ui'
import MapWorkspace from '../components/MapWorkspace.vue'
import { listConsumerServices, getConsumerDescriptor, listPortalApplications, getPortalAssetDetail } from '../api/services'
import { createMapServiceAdapter, mergeMapServiceSummaries } from '../map/serviceAdapter'
import { addMapLayer } from '../map/layerState'
const { t } = useI18n()

const layers = ref([])
const loading = ref(false)
const error = ref('')
const selectedDescriptor = ref(null)
const descriptorLoading = ref(false)

const adapter = createMapServiceAdapter({
  listServices: async (filters) => {
    const { data } = await listConsumerServices(filters)
    return data?.data || []
  },
  getDescriptor: async (ref) => {
    const { data } = await getConsumerDescriptor(ref)
    return data
  },
  listAccessStates: async () => {
    const { data } = await listPortalApplications()
    const applications = data?.data || []
    const pendingTileApplications = applications.filter(application => (
      !application.target_resource_id &&
      (application.status === 'pending' || application.status === 'rejected') &&
      Number(application.asset_id) > 0
    ))
    if (!pendingTileApplications.length) return applications

    const details = await Promise.all(pendingTileApplications.map(async application => {
      try {
        const response = await getPortalAssetDetail(application.asset_id)
        const detail = response.data?.data || response.data || {}
        const offering = (detail.offerings || []).find(item => (
          item?.offering_key === 'tile' &&
          item?.provider_module === 'service' &&
          item?.resource_type === 'tile_service' &&
          item?.status === 'active'
        ))
        if (!offering?.resource_identity) return application
        return {
          ...application,
          target_module: 'service',
          target_resource_type: 'tile_service',
          target_resource_id: offering.resource_identity,
        }
      } catch {
        // An offline or inaccessible asset cannot be presented as a map access state.
        return application
      }
    }))
    const byApplicationID = new Map(details.map(item => [item.id, item]))
    return applications.map(application => byApplicationID.get(application.id) || application)
  },
})

async function loadServices() {
  loading.value = true
  error.value = ''
  try {
    const summaries = await adapter.listServices({ service_type: 'tile', page: 1, page_size: 100 })
    let accessStates = []
    try {
      accessStates = await adapter.listAccessStates()
    } catch (accessError) {
      // A user may have catalog permission without application-read permission.
      // The authorized Service catalog remains usable in that case.
      if (accessError?.response?.status !== 403) console.warn('读取 Portal 申请投影失败', accessError)
    }
    layers.value = mergeMapServiceSummaries(summaries, accessStates)
      .reduce((current, summary) => addMapLayer(current, summary), [])
    selectedDescriptor.value = null
  } catch (err) {
    layers.value = []
    error.value = err?.response?.data?.error || t('onemap.catalogLoadFailed')
  } finally {
    loading.value = false
  }
}

async function selectLayer(layer) {
  if (layer.consumptionState !== 'authorized') return
  descriptorLoading.value = true
  try {
    selectedDescriptor.value = await adapter.getDescriptor(layer.ref)
  } catch (err) {
    selectedDescriptor.value = null
    ElMessage.error(err?.response?.data?.error || t('onemap.descriptorLoadFailed'))
  } finally {
    descriptorLoading.value = false
  }
}

async function openAccess(layer) {
  if (!layer.portalPath) return
  await openConsoleRoute(layer.portalPath, { source: 'addp-onemap' })
}

onMounted(loadServices)
</script>

<style scoped>
.onemap-shell { min-height: 100vh; padding: 32px; background: var(--addp-bg-primary); color: var(--addp-text-primary); box-sizing: border-box; }
.onemap-header { display: flex; align-items: center; justify-content: space-between; max-width: 1200px; margin: 0 auto 24px; }
.eyebrow { margin: 0 0 4px; color: var(--el-color-primary); font-size: 12px; letter-spacing: .12em; }
h1, h2 { margin: 0; }
</style>

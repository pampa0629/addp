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
    />
  </main>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import MapWorkspace from '../components/MapWorkspace.vue'
import { listConsumerServices, getConsumerDescriptor } from '../api/services'
import { createMapServiceAdapter } from '../map/serviceAdapter'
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
})

async function loadServices() {
  loading.value = true
  error.value = ''
  try {
    const summaries = await adapter.listServices({ service_type: 'tile', page: 1, page_size: 100 })
    layers.value = summaries.reduce((current, summary) => addMapLayer(current, summary), [])
    selectedDescriptor.value = null
  } catch (err) {
    layers.value = []
    error.value = err?.response?.data?.error || t('onemap.catalogLoadFailed')
  } finally {
    loading.value = false
  }
}

async function selectLayer(layer) {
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

onMounted(loadServices)
</script>

<style scoped>
.onemap-shell { min-height: 100vh; padding: 32px; background: var(--addp-bg-primary); color: var(--addp-text-primary); box-sizing: border-box; }
.onemap-header { display: flex; align-items: center; justify-content: space-between; max-width: 1200px; margin: 0 auto 24px; }
.eyebrow { margin: 0 0 4px; color: var(--el-color-primary); font-size: 12px; letter-spacing: .12em; }
h1, h2 { margin: 0; }
</style>

<template>
  <el-dialog
    :model-value="true"
    :title="engine.name + ' · ' + t('meta.iceberg.tables')"
    width="min(800px, 94vw)"
    @close="emit('close')"
  >
    <div v-loading="loading" class="scanned-tables">
      <el-alert v-if="failed" type="error" :closable="false" :title="t('meta.iceberg.error')" />
      <template v-else-if="tables.length">
        <el-select v-model="selectedId" filterable :aria-label="t('meta.iceberg.select')">
          <el-option v-for="item in tables" :key="item.id" :value="item.id" :label="item.full_name" />
        </el-select>
        <template v-if="selected">
          <span v-if="selected.scanned_at" class="scanned-at">
            {{ t('meta.scan.lastScanTime', { time: new Date(selected.scanned_at).toLocaleString(locale) }) }}
          </span>
          <IcebergTableStructure :table="selected.attributes.type_info.table" />
        </template>
      </template>
      <el-empty v-else-if="!loading" :description="t('meta.iceberg.empty')" />
    </div>
  </el-dialog>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { IcebergTableStructure } from '@common-ui'
import metaApi from '../api/meta'
import { selectScannedIcebergTables } from '../utils/catalogScanView'

const props = defineProps({ engine: { type: Object, required: true } })
const emit = defineEmits(['close'])
const { t, locale } = useI18n()
const loading = ref(true)
const failed = ref(false)
const tables = ref([])
const selectedId = ref()
const selected = computed(() => tables.value.find(item => item.id === selectedId.value))

onMounted(async () => {
  try {
    const items = await metaApi.listScannedItems(props.engine.id)
    tables.value = selectScannedIcebergTables(items)
    selectedId.value = tables.value[0]?.id
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
.scanned-tables { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; min-height: 90px; max-height: 65vh; overflow: auto; }
.scanned-at { color: var(--el-text-color-secondary); font-size: 13px; }
</style>

<template>
  <el-button size="small" @click="openProfile">{{ t('common.elevationProfile.title') }}</el-button>
  <el-dialog v-model="visible" :title="t('common.elevationProfile.title')" width="min(760px, 90vw)"
    destroy-on-close @close="clear">
    <section v-loading="loading" class="profile-content">
      <el-alert v-if="problem" type="error" :closable="false" :title="t(problem)" />
      <template v-else-if="table">
        <p v-if="table.rows.length === 0">{{ t('common.elevationProfile.empty') }}</p>
        <template v-else>
          <el-select v-model="lineField" :placeholder="t('manager.explorer.profileLineField')"
            :aria-label="t('manager.explorer.profileLineField')">
            <el-option v-for="column in lineFields" :key="column" :label="column" :value="column" />
          </el-select>
          <ElevationProfileChart v-if="lineField" :rows="table.rows" :line-field="lineField" />
        </template>
      </template>
    </section>
  </el-dialog>
</template>

<script setup>
import { computed, defineAsyncComponent, onBeforeUnmount, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { createLatestRequestScope } from '@addp/common-frontend'
import { ELEVATION_PROFILE_FIELDS, ELEVATION_PROFILE_LIMIT } from '@common-ui-chart/elevationProfile.mjs'
import client from '@/api/client'

const ElevationProfileChart = defineAsyncComponent(() => import('@common-ui-chart/ElevationProfileChart.vue'))
const props = defineProps({
  locator: { type: String, required: true },
  childName: { type: String, required: true },
})
const { t } = useI18n()
const visible = ref(false)
const loading = ref(false)
const problem = ref('')
const lineField = ref('')
const table = shallowRef(null)
const requests = createLatestRequestScope()
const lineFields = computed(() => (table.value?.columns || []).filter(column =>
  !ELEVATION_PROFILE_FIELDS.includes(column) && !table.value.geometry_columns?.includes(column)))

function clear() {
  const ticket = requests.invalidate()
  table.value = null
  problem.value = ''
  lineField.value = ''
  loading.value = false
  return ticket
}

async function openProfile() {
  const ticket = clear()
  visible.value = true
  loading.value = true
  try {
    const response = await requests.request(({ signal }) => client.get('/manager/preview', {
      params: { locator: props.locator, child_name: props.childName, page: 1, page_size: ELEVATION_PROFILE_LIMIT },
      signal,
    }))
    if (!requests.current(ticket)) return
    const data = response?.data
    if (response?.preview_type !== 'table' || !Array.isArray(data?.columns) ||
        !ELEVATION_PROFILE_FIELDS.every(field => data.columns.includes(field))) {
      problem.value = 'manager.explorer.profileUnreadable'
    } else if (!Array.isArray(data.rows) || data.page !== 1 || data.has_more !== false ||
        data.rows.length > ELEVATION_PROFILE_LIMIT ||
        (data.total !== null && data.total !== data.rows.length)) {
      problem.value = 'manager.explorer.profileIncomplete'
    } else {
      table.value = data
      if (data.rows.length && !lineFields.value.length) {
        problem.value = 'manager.explorer.profileUnreadable'
      }
    }
  } catch {
    if (requests.current(ticket)) problem.value = 'manager.explorer.profileUnreadable'
  } finally {
    if (requests.current(ticket)) loading.value = false
  }
}

onBeforeUnmount(() => requests.dispose())
</script>

<style scoped>
.profile-content { min-height: 64px; }
.profile-content :deep(.el-select) { width: min(100%, 280px); margin-bottom: 12px; }
</style>

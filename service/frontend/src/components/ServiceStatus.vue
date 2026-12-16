<template>
  <el-tag :type="tone" effect="light" size="small">{{ label }}</el-tag>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({ kind: { type: String, required: true }, service: { type: Object, required: true } })
const { t } = useI18n()
const status = computed(() => props.kind === 'map'
  ? (props.service.offline ? 'offlineStatus' : props.service.published ? 'published' : 'draft')
  : props.service.status)
const tone = computed(() => ({
  active: 'success', published: 'success', error: 'danger', offlineStatus: 'warning'
}[status.value] || 'info'))
const label = computed(() => {
  if (props.kind === 'map') return t('service.map.' + status.value)
  const key = { active: props.kind === 'graph' ? 'statusRunning' : 'statusActive', inactive: 'statusInactive', error: 'statusError' }[status.value]
  return key ? t('service.' + props.kind + '.' + key) : status.value || t('service.common.unknown')
})
</script>

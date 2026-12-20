<template>
  <small class="sample-time">
    {{ t('monitor.sample.lastValid') }}
    <time v-if="lastValid" :datetime="lastValid">{{ formatFieldPresentationValue(lastValid, { temporal_format: 'datetime' }, locale) }}</time>
    <span v-else>{{ t('monitor.sample.unknown') }}</span>
  </small>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatFieldPresentationValue } from '../../../../common-frontend/basic/src/utils/fieldPresentation.mjs'

const { t, locale } = useI18n()
const props = defineProps({ sampledAt: String, mode: String })
const lastValid = ref('')
// The parent keys this field by source and metric. Keep only the timestamp
// during a gap in this detail view, never a value from an earlier refresh.
let previousMode
watch(() => [props.sampledAt, props.mode], ([stamp, mode]) => {
  if (mode && previousMode !== mode) {
    previousMode = mode
    lastValid.value = ''
  }
  if (stamp && (!lastValid.value || Date.parse(stamp) > Date.parse(lastValid.value))) lastValid.value = stamp
}, { immediate: true })
</script>

<style scoped>
.sample-time { display: block; margin-top: 4px; font-size: 12px; color: var(--addp-text-secondary); }
</style>

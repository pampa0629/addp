<template>
  <el-descriptions :column="1" border>
    <el-descriptions-item :label="t('service.consumerImpact.contract')">
      <code>{{ impact?.contract_fingerprint || '—' }}</code>
    </el-descriptions-item>
    <el-descriptions-item :label="t('service.consumerImpact.protocols')">
      {{ protocolSummary }}
    </el-descriptions-item>
    <el-descriptions-item :label="t('service.consumerImpact.address')">
      {{ t(impact?.address_stable ? 'service.consumerImpact.addressStable' : 'service.consumerImpact.addressMayChange') }}
    </el-descriptions-item>
    <el-descriptions-item :label="t('service.consumerImpact.titleChange')">
      {{ t(impact?.title_change_affects_consumers ? 'service.consumerImpact.titleAffectsConsumers' : 'service.consumerImpact.titleDoesNotAffectConsumers') }}
    </el-descriptions-item>
    <el-descriptions-item :label="t('service.consumerImpact.lifecycle')">
      {{ t(impact?.offline_temporarily_unavailable ? 'service.consumerImpact.offlineUnavailable' : 'service.consumerImpact.offlineUnaffected') }}
    </el-descriptions-item>
    <el-descriptions-item :label="t('service.consumerImpact.sourceGrant')">
      {{ t(impact?.source_grant_revocation_stops_query || impact?.source_grant_revocation_stops_map ? 'service.consumerImpact.sourceGrantStops' : 'service.consumerImpact.sourceGrantUnaffected') }}
    </el-descriptions-item>
  </el-descriptions>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({ impact: { type: Object, default: null } })
const { t } = useI18n()
const protocolSummary = computed(() => {
  if (!props.impact) return '—'
  const protocols = []
  if (props.impact.rest_enabled) protocols.push('REST')
  if (props.impact.ogc_features_enabled) protocols.push('OGC API Features')
  return protocols.length ? protocols.join(' / ') : t('service.consumerImpact.noProtocols')
})
</script>

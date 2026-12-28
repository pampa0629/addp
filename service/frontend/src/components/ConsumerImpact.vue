<template>
  <el-descriptions :column="1" border>
    <el-descriptions-item :label="t('service.consumerImpact.contract')">
      <code>{{ impact?.contract_fingerprint || '—' }}</code>
    </el-descriptions-item>
    <el-descriptions-item :label="t('service.consumerImpact.protocols')">
      {{ protocolSummary }}
    </el-descriptions-item>
    <el-descriptions-item v-if="impact?.protocol_fingerprints?.rest_api" :label="t('service.consumerImpact.restFingerprint')">
      <code>{{ impact.protocol_fingerprints.rest_api }}</code>
    </el-descriptions-item>
    <el-descriptions-item v-if="impact?.protocol_fingerprints?.ogc_features" :label="t('service.consumerImpact.ogcFingerprint')">
      <code>{{ impact.protocol_fingerprints.ogc_features }}</code>
    </el-descriptions-item>
    <el-descriptions-item v-if="impact?.protocol_capabilities" :label="t('service.consumerImpact.capabilities')">
      <div v-for="(capability, protocol) in impact.protocol_capabilities" :key="protocol">
        <code>{{ protocol }}</code> · {{ capability.version }} · <code>{{ capability.path }}</code>
      </div>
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
  if (props.impact.rest_enabled) protocols.push(t('service.consumerImpact.addpRest'))
  if (props.impact.ogc_features_enabled) protocols.push(t('service.consumerImpact.ogcFeatures'))
  if (!protocols.length && !props.impact.rest_enabled && !props.impact.ogc_features_enabled && props.impact.source_grant_revocation_stops_map) {
    protocols.push(t('service.consumerImpact.mapWms'))
  }
  return protocols.length ? protocols.join(' / ') : t('service.consumerImpact.noProtocols')
})
</script>

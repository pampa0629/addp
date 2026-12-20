<template>
  <section class="frontend-detail">
    <h4>{{ t('monitor.frontend.title') }}</h4>
    <p class="source-status">
      <MonitoredHostLink :node-id="row.node.node_id" :host="row.node" allowed />
      · {{ t(row.status || 'monitor.frontend.states.collecting') }}
    </p>
    <dl class="instance-metrics">
      <div v-for="[label, value] in fields" :key="label === memoryLabel ? 'memory' : label">
        <dt>{{ t(`monitor.frontend.${label}`) }}</dt>
        <dd>
          {{ value }}
          <MetricSampleTime v-if="label === 'cpu' || label === memoryLabel"
            :mode="row.mode" :sampled-at="(label === 'cpu' ? row.cpu_cores : row.memory_bytes) != null ? row.sampled_at : null" />
        </dd>
      </div>
    </dl>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatBytes } from '../../../../common-frontend/basic/src/utils/formatters.js'
import { formatFieldPresentationValue } from '../../../../common-frontend/basic/src/utils/fieldPresentation.mjs'
import MetricSampleTime from './MetricSampleTime.vue'
import MonitoredHostLink from './MonitoredHostLink.vue'

const props = defineProps({ row: { type: Object, required: true } })
const memoryLabel = computed(() => props.row.mode === 'vite' ? 'rss' : props.row.mode ? 'workingSet' : 'memory')
const { t, locale } = useI18n()
const reachability = value => t(`monitor.frontend.states.${value === true ? 'up' : value === false ? 'down' : 'unknown'}`)
const fields = computed(() => {
  const row = props.row
  const missing = t('monitor.process.states.no_data')
  if (row.status) return [['cpu', '—'], [memoryLabel.value, '—']]
  return [
    ['runtime', t(`monitor.frontend.modes.${row.mode}`)],
    ['restarts', row.mode === 'vite' ? t('monitor.sample.notApplicable') : row.restart_count ?? missing],
    ['entry', reachability(row.entry_up)], ['asset', reachability(row.asset_up)],
    ['cpu', row.cpu_cores == null ? (row.memory_bytes == null ? missing : t('monitor.frontend.cpuPending')) : formatFieldPresentationValue(row.cpu_cores, { precision: 2, unit: t('monitor.processTotals.cores') }, locale.value)],
    [memoryLabel.value, row.memory_bytes == null ? missing : formatBytes(row.memory_bytes, 2, locale.value)]
  ]
})
</script>

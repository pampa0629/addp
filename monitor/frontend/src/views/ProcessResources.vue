<template>
  <section class="process-resources" :aria-busy="loading">
    <div class="process-toolbar">
      <el-button v-if="state.detailModule" data-testid="back-to-modules" @click="backToModules">{{ t('monitor.process.backToModules') }}</el-button>
      <h2 ref="pageTitle" tabindex="-1">{{ state.detailModule ? t('monitor.process.moduleDetail', { module: state.detailModule }) : t('monitor.process.title') }}</h2>
      <AutoRefreshControl v-if="canRead" :model-value="state.refresh" :status="refreshStatus" test-id="process-refresh" @update:model-value="selectRefresh" />
      <el-button :disabled="!canRead" :loading="loading" @click="reload({ refreshModules: true })">{{ t('common.refresh') }}</el-button>
    </div>
    <el-alert v-if="!canRead" :title="t('monitor.process.denied')" type="warning" :closable="false" />
    <template v-if="canRead">
      <section v-if="!state.detailModule" class="process-totals" data-testid="process-totals">
        <h3 class="process-total-title">{{ t('monitor.processTotals.title') }} <FieldHelp :content="t('monitor.processTotals.scope')" /></h3>
        <el-alert v-if="totalsError" :title="t(totalsError)" type="warning" :closable="false" />
        <template v-else-if="totals">
          <dl class="process-total-values">
            <div v-for="metric in totalMetrics" :key="metric">
              <dt>{{ t(`monitor.processTotals.${metric}`) }} <FieldHelp v-if="metric === 'rss'" :content="t('monitor.processTotals.rssHint')" /></dt>
              <dd :data-testid="`process-total-${metric}`">{{ totalValue(totals.total[metric], metric) }}</dd>
              <p>{{ t('monitor.processTotals.coverage', { valid: totals.total[metric].valid, expected: expectedFor(totals.total, metric) }) }}</p>
            </div>
          </dl>
          <p v-if="totals.unknown_frontend_nodes > 0">{{ t('monitor.processTotals.unknown', { count: totals.unknown_frontend_nodes }) }}</p>
          <p v-if="totals.unknown_frontend_nodes === null">{{ t('monitor.processTotals.processOnly') }}</p>
          <table class="role-totals">
            <thead><tr><th>{{ t('monitor.process.role') }}</th><th v-for="metric in totalMetrics" :key="metric">{{ t(`monitor.processTotals.${metric}`) }}</th></tr></thead>
            <tbody><tr v-for="role in totalRoles" :key="role">
              <th>{{ t(role === 'frontend' ? 'monitor.frontend.title' : `monitor.process.roles.${role}`) }}</th>
              <td v-for="metric in totalMetrics" :key="metric">
                {{ totalValue(totals.roles[role][metric], metric) }}
                <small v-if="expectedFor(totals.roles[role], metric) > totals.roles[role][metric].valid">{{ t('monitor.processTotals.missing', { count: expectedFor(totals.roles[role], metric) - totals.roles[role][metric].valid }) }}</small>
              </td>
            </tr></tbody>
          </table>
          <details v-if="totals.modules.length">
            <summary>{{ t('monitor.processTotals.modules') }}</summary>
            <el-table :data="totals.modules" size="small">
              <el-table-column prop="module_name" :label="t('monitor.process.module')" />
              <el-table-column v-for="metric in totalMetrics" :key="metric" :label="t(`monitor.processTotals.${metric}`)">
                <template #default="{ row }">
                  {{ totalValue(row[metric], metric) }} · {{ t('monitor.processTotals.coverage', { valid: row[metric].valid, expected: expectedFor(row, metric) }) }}
                </template>
              </el-table-column>
            </el-table>
          </details>
        </template>
      </section>
      <el-alert v-if="displayedFailures.length" :title="t('monitor.process.startupFailures.title')" type="warning" :closable="false" data-testid="process-startup-failures">
        <ul>
          <li v-for="failure in displayedFailures" :key="failure.module_name">
            {{ failure.module_name }} · {{ t(`monitor.process.startupFailures.${failure.reason}`) }} · {{ date(failure.failed_at) }}
          </li>
        </ul>
      </el-alert>
      <form v-if="!state.detailModule" class="process-filters" @submit.prevent="filter">
        <ModuleNameSelect :model-value="moduleName" :identity="identity" :suspended="refreshBlocked" :revision="moduleRevision" @update:model-value="selectModule" />
        <div class="endpoint-filter">
          <el-input v-model="registeredHost" :placeholder="t('monitor.process.addressFilter')" :aria-label="t('monitor.process.addressFilter')" maxlength="255" clearable @input="queueFilter" @keydown.enter="filterInput.enter" @clear="filter" />
          <FieldHelp :content="t('monitor.process.addressHint')" />
        </div>
        <div class="host-name-filter">
          <el-input v-model="nodeName" :placeholder="t('monitor.process.hostNameFilter')" :aria-label="t('monitor.process.hostNameFilter')" clearable @input="queueFilter" @keydown.enter="filterInput.enter" @clear="filter" />
          <FieldHelp :content="t('monitor.process.hostNameHint')" />
        </div>
        <div class="host-ip-filter">
          <el-input v-model="nodeIP" :placeholder="t('monitor.process.hostIPFilter')" :aria-label="t('monitor.process.hostIPFilter')" clearable @input="queueFilter" @keydown.enter="filterInput.enter" @clear="filter" />
          <FieldHelp :content="t('monitor.process.hostIPHint')" />
        </div>
        <el-select v-model="role" :placeholder="t('monitor.process.role')" :aria-label="t('monitor.process.role')" clearable @change="filter">
          <el-option v-for="item in processRoles" :key="item" :value="item" :label="t(`monitor.process.roles.${item}`)" />
        </el-select>
        <el-select v-model="status" :aria-label="t('monitor.process.online')" @change="filter">
          <el-option value="all" :label="t('monitor.process.allStatuses')" />
          <el-option v-for="item in ['up', 'down']" :key="item" :value="item" :label="t(`monitor.process.status.${item}`)" />
        </el-select>
        <RuntimeInstanceStopReasonSelect v-model="stopReason" @change="filter" />
        <div class="collection-filter">
          <el-select v-model="declared" :aria-label="t('monitor.process.collectionConfig')" @change="filter">
            <el-option v-for="item in ['true', 'false', 'all']" :key="item" :value="item" :label="t(`monitor.process.declarations.${item}`)" />
          </el-select>
          <FieldHelp :content="t('monitor.process.declarationHint')" />
        </div>
        <RuntimeInstanceTimeFilter v-model:time-basis="timeBasis" v-model:period="period" v-model:custom-range="customRange" @change="filter" />
        <el-button @click="resetFilters">{{ t('common.reset') }}</el-button>
        <el-button v-if="!showCoverage" :disabled="!validTimeDraft" @click="setScope('coverage')">{{ t('monitor.process.coverage.action') }}</el-button>
        <el-button :disabled="!validTimeDraft" @click="setScope('all')">{{ t('monitor.process.allInstances') }}</el-button>
        <el-button :disabled="!validTimeDraft" v-if="state.status !== 'up' || state.declared !== 'true'" @click="setScope('current')">{{ t('monitor.process.currentInstances') }}</el-button>
      </form>
      <p v-if="state.detailModule && !errorKey" class="process-hint">
        {{ t('monitor.sample.window') }}
        <span v-if="absentRoles.length">{{ t('monitor.sample.absent', { roles: absentRoles.join(' / ') }) }}</span>
      </p>
      <p v-if="canReadHost && moduleView && frontendStatus" class="process-hint" role="status" data-testid="frontend-status">{{ frontendStatus }}</p>
      <el-alert v-if="errorKey || summaryErrorKey" :title="t(errorKey || summaryErrorKey)" type="warning" :closable="false" data-testid="process-error" />
      <section v-if="!state.detailModule && showCoverage && instances.length" class="process-coverage" :aria-label="t('monitor.process.coverage.title')">
        <div class="process-toolbar">
          <h3>{{ t('monitor.process.coverage.title') }}</h3>
          <el-select v-model="collectionFilter" :aria-label="t('monitor.process.coverage.filter')">
            <el-option value="all" :label="t('monitor.process.coverage.all')" />
            <el-option v-for="item in ['not_connected', 'collecting', 'no_sample', 'stale', 'failed', 'identity_mismatch', 'unavailable']" :key="item" :value="item" :label="collectionLabel(item)" />
          </el-select>
        </div>
        <el-table :data="coverage" size="small" data-testid="process-coverage">
          <el-table-column prop="module" :label="t('monitor.process.module')" />
          <el-table-column :label="t('monitor.process.role')"><template #default="{ row }">{{ t(`monitor.process.roles.${row.role}`) }}</template></el-table-column>
          <el-table-column prop="online" :label="t('monitor.process.coverage.online')" />
          <el-table-column prop="declared" :label="t('monitor.process.coverage.configured')" />
          <el-table-column :label="t('monitor.process.coverage.sampled')"><template #default="{ row }">{{ row.unknown ? '—' : row.sampled }}</template></el-table-column>
        </el-table>
      </section>
      <div v-loading="loading && !instances.length" data-testid="process-list">
        <el-empty v-if="!loading && !visibleInstances.length && !frontendModules.length" :description="t(showCoverage && collectionFilter !== 'all' ? 'monitor.process.coverage.empty' : 'monitor.process.empty')" />
        <ModuleInstanceCards :detail-module="state.detailModule" @select="openModule" :instances="visibleInstances" :frontend-modules="frontendModules" test-prefix="process">
          <template #overview="{ moduleName: name, rows }">
            <div class="role-metrics">
              <span></span><span>{{ t('monitor.frontend.cpu') }}</span><span>{{ t('monitor.frontend.memory') }}</span>
              <template v-for="group in roleMetrics(rows, frontendRows.get(name), name)" :key="group.label">
                <strong :title="group.reason">{{ t(group.label) }}<small v-if="group.badge">{{ group.badge }}</small></strong>
                <span :title="group.cpu == null ? group.reason : undefined">{{ group.waiting ? t('monitor.frontend.pending') : comparisonValue(group.cpu, headlineMetrics[0]) }}</span>
                <span :title="group.memory == null && !group.mixed ? group.reason : undefined">{{ group.mixed ? t('monitor.frontend.byType') : comparisonValue(group.memory, headlineMetrics[1]) }}</span>
              </template>
            </div>
          </template>
          <template #frontend="{ moduleName: name }">
            <FrontendResources v-for="row in frontendRows.get(name)" :key="row.node.node_id" :row="row" />
          </template>
          <template #default="{ row }">
            <p class="process-hint">
              <span data-testid="process-endpoint">{{ getRegisteredEndpoint(row) || t('monitor.process.noEndpoint') }}</span>
              · <MonitoredHostLink data-testid="process-host" :node-id="row.node_id" :host="hostReferences[row.node_id]" :allowed="canReadHost" />
            </p>
            <p class="process-hint">
              <strong>{{ collectionState(row) }}</strong>
              <span v-if="pausedScopes.has(row.id)" data-testid="collection-pause">
                · {{ t('monitor.sample.pauseConfigured') }} · {{ t(`monitor.targets.automatic.states.${pausedScopes.get(row.id)}`) }}
              </span>
              <span v-if="sampledAt(row)"> · {{ sampledAt(row) }}</span>
            </p>
            <p v-if="row.status === 'down'" class="process-hint" data-testid="process-stop-reason">{{ stopReasonLabel(row) }}</p>
            <p v-if="row.status === 'down' && row.stop_reason === 'lease_expired'" class="process-hint">{{ t('common.runtimeInstanceStopReason.leaseExpiredHint') }}</p>
            <dl class="instance-metrics">
              <div v-for="metric in headlineMetrics" :key="metric.key">
                <dt>{{ t(`monitor.process.metrics.${metric.name}`) }} <FieldHelp :content="t(`monitor.process.hints.${metric.name}`)" /></dt>
                <dd>
                  <strong>{{ value(row, metric) }}</strong>
                  <p v-if="point(row, metric)?.data_state !== 'valid'" class="process-hint">{{ pointState(row, metric) }}</p>
                  <MetricSampleTime v-if="state.detailModule" :key="[row.instance_id, row.process_started_at, row.node_id, collectionStatus(row) === 'identity_mismatch'].join('/')"
                    :sampled-at="point(row, metric)?.data_state === 'valid' ? point(row, metric).sampled_at : null" />
                </dd>
              </div>
            </dl>
            <dl class="instance-metrics">
              <div>
                <dt>{{ t('monitor.process.metrics.uptime') }} <FieldHelp :content="t('monitor.process.hints.uptime')" /></dt>
                <dd><strong>{{ value(row, uptimeMetric) }}</strong><p v-if="point(row, uptimeMetric)?.data_state !== 'valid'" class="process-hint">{{ pointState(row, uptimeMetric) }}</p></dd>
              </div>
              <div>
                <dt>{{ t(`common.runtimeInstanceTime.${state.timeBasis}Time`) }}</dt>
                <dd>{{ row[instanceTimeField] ? date(row[instanceTimeField]) : '—' }}</dd>
              </div>
            </dl>
            <el-button text type="primary" :disabled="row.status !== 'up' || !row.process_metrics_declared || loading" @click="selectTrend(row.id)">{{ t('monitor.resources.filesystem.viewTrend') }}</el-button>
          </template>
        </ModuleInstanceCards>
      </div>
      <el-pagination v-if="(!state.detailModule || state.historyDetail) && !errorKey && (instances.length || !loading)" :current-page="state.detailModule ? state.detailPage : state.page" :page-size="20" :total="total" layout="total, prev, pager, next" @current-change="changePage" />
      <el-dialog :model-value="Boolean(state.instanceID)" :title="t('monitor.process.trend.title')" width="min(960px, calc(100vw - 32px))" destroy-on-close @close="closeTrend">
        <div v-loading="loading && !trend" :aria-busy="loading" data-testid="process-trend">
          <p v-if="selectedInstance" class="process-trend-subject">{{ selectedInstance.module_name }} · {{ t(processRoleLabelKey(selectedInstance)) }} · {{ selectedInstance.instance_id }}</p>
          <div class="process-toolbar">
            <div class="process-trend-range"><el-select :model-value="state.range" :aria-label="t('monitor.resources.range')" @update:model-value="range => selectTrend(state.instanceID, range)"><el-option v-for="(_, key) in resourceRanges" :key="key" :value="key" :label="t(`monitor.resources.ranges.${key}`)" /></el-select><FieldHelp :content="t('monitor.process.trend.scope')" /></div>
            <el-checkbox :model-value="state.compare" :disabled="!supportsProcessComparison(state.range)" data-testid="process-compare" @change="selectComparison">{{ t('monitor.resources.comparison.enable') }}</el-checkbox>
            <AutoRefreshControl :model-value="state.refresh" :status="refreshStatus" test-id="process-trend-refresh" @update:model-value="selectRefresh" />
            <el-button :loading="loading" @click="reload">{{ t('common.refresh') }}</el-button>
          </div>
          <p v-if="state.range === '7d'" class="process-hint" data-testid="process-compare-retention">{{ t('monitor.resources.comparison.retention') }}</p>
          <ContainerResources :value="container" :error-key="containerErrorKey" />
          <el-alert v-if="trendErrorKey" :title="t(trendErrorKey)" type="warning" :closable="false" data-testid="process-trend-error" />
          <template v-if="trend">
            <p class="process-hint">{{ t('monitor.resources.window', { start: date(comparisons?.[processMetrics[0].key]?.current.start || trend.start), end: date(trend.end), step: trend.step_seconds }) }}</p>
            <section v-for="chart in trendCharts" :key="chart.metric.key">
              <h3 class="process-metric-heading" :data-testid="`process-heading-${chart.metric.name}`"><span>{{ t(`monitor.process.metrics.${chart.metric.name}`) }}</span><FieldHelp :content="trendHelp(chart)" /></h3>
              <ResourcePeriodComparison v-if="chart.comparison" :comparison="chart.comparison" :title="t(`monitor.process.comparison.${chart.metric.name}`)" :format-value="numeric => comparisonValue(numeric, chart.metric)" :change="comparisonChange(chart.comparison, chart.metric)" :prefix="`process-compare-${chart.metric.name}`" :test-id="`process-comparison-${chart.metric.name}`" />
              <div class="process-trend-chart" role="img" :aria-label="t(`monitor.process.metrics.${chart.metric.name}`)" :data-testid="`process-trend-${chart.metric.name}`"><ChartRenderer :rows="chart.rows" :config="chart.config" zoomable :initial-zoom="trendZoom[chart.metric.key] || null" @zoom-change="trendZoom[chart.metric.key] = $event" @invalid="invalidTrend" /></div>
            </section>
          </template>
        </div>
      </el-dialog>
    </template>
  </section>
</template>

<script setup>
import { frontendIssuesByModule, frontendMetrics, readFrontendNodes } from '../utils/frontendResources'
import MetricSampleTime from '../components/MetricSampleTime.vue'
import { automaticCollectionAPI } from '../api/monitoringTargets'
import FrontendResources from '../components/FrontendResources.vue'
import ModuleInstanceCards from '../components/ModuleInstanceCards.vue'
import ModuleNameSelect from '../components/ModuleNameSelect.vue'
import ContainerResources from '../components/ContainerResources.vue'
import { validateContainerObservation } from '../utils/containerResources'
import ResourcePeriodComparison from '../components/ResourcePeriodComparison.vue'
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import RuntimeInstanceStopReasonSelect from '../../../../common-frontend/basic/src/components/RuntimeInstanceStopReasonSelect.vue'
import { runtimeInstanceStopReasonLabelKey } from '../../../../common-frontend/basic/src/utils/runtimeInstanceStopReason.mjs'
import RuntimeInstanceTimeFilter from '../../../../common-frontend/basic/src/components/RuntimeInstanceTimeFilter.vue'
import { validRuntimeInstanceRange } from '../../../../common-frontend/basic/src/utils/runtimeInstanceTime.mjs'
import FieldHelp from '../../../../common-frontend/basic/src/components/FieldHelp.vue'
import { createAutoFilter } from '../../../../common-frontend/basic/src/utils/autoFilter.mjs'
import AutoRefreshControl from '../../../../common-frontend/basic/src/components/AutoRefreshControl.vue'
import { createAutoRefresh } from '../../../../common-frontend/basic/src/utils/autoRefresh.mjs'
import { createLatestRequestScope } from '../../../../common-frontend/basic/src/utils/latestRequestScope.mjs'
import { formatBytes, formatDurationSeconds, scaleByteValue } from '../../../../common-frontend/basic/src/utils/formatters.js'
import ChartRenderer from '../../../../common-frontend/chart/src/ChartRenderer.vue'
import { formatFieldPresentationValue } from '../../../../common-frontend/basic/src/utils/fieldPresentation.mjs'
import { useAuthStore } from '../store/auth'
import { processResourcesAPI as api } from '../api/processResources'
import { nodeResourcesAPI as hostsAPI } from '../api/nodeResources'
import { loadHostReferences } from '../utils/hostReferences'
import MonitoredHostLink from '../components/MonitoredHostLink.vue'
import { getRegisteredEndpoint } from '../../../../common-frontend/basic/src/utils/moduleRuntimeEndpoint.mjs'
import { processMetrics, processRoles, processRoleLabelKey, resolveProcessRoute, processInstanceParameters, validateProcessInstances, validateProcessSummaries, processTrendParameters, validateProcessTrend, processTrendComparisons, supportsProcessComparison } from '../utils/processResources'
import { currentResourceValue, resourceErrorKey, resourceRanges, resourceChartRows } from '../utils/nodeResources'
import { navigateMonitorRoute } from '../utils/moduleNavigation'

const { t, locale } = useI18n(), auth = useAuthStore(), route = useRoute(), router = useRouter()
const canRead = computed(() => auth.contextType === 'platform' && auth.authContext?.principal?.type === 'user' && !auth.authContext?.delegation && auth.hasPermission('monitor.resource_observation.read') && auth.hasPermission('platform.module.read'))
const canReadHost = computed(() => canRead.value && auth.hasPermission('platform.host_node.read'))
const identity = computed(() => JSON.stringify([auth.authContext?.principal, auth.authContext?.context, auth.authContext?.delegation, auth.permissions]))
const state = computed(() => resolveProcessRoute(route.query))
const instances = ref([]), summaries = ref(new Map()), total = ref(0), loading = ref(false), errorKey = ref(''), summaryErrorKey = ref('')
const totals = ref(null), totalsError = ref('')
const totalMetrics = computed(() => totals.value?.total.container_expected ? ['cpu','rss','working_set'] : ['cpu','rss'])
const totalRoles = computed(() => totals.value?.unknown_frontend_nodes === null ? ['backend', 'worker'] : ['backend','frontend','worker'])
function expectedFor(row, metric) {
  if (metric === 'working_set') return row.container_expected
  return metric === 'rss' ? row.expected - row.container_expected : row.expected
}
function totalValue(reading, metric) {
  if (reading.value === null) return '—'
  if (metric !== 'cpu') return formatBytes(reading.value, 2, locale.value)
  return formatFieldPresentationValue(reading.value, { precision: 2, unit: t('monitor.processTotals.cores') }, locale.value)
}
async function loadTotals(ticket) {
  try {
    const value = await requests.request(config => api.totals(config))
    if (!requests.current(ticket)) return
    const valid = row => Number.isSafeInteger(row?.expected) && row.expected >= 0 && Number.isSafeInteger(row.container_expected) && row.container_expected >= 0 && row.container_expected <= row.expected && ['cpu', 'rss', 'working_set'].every(metric => {
      const item = row[metric]
      return Number.isSafeInteger(item?.valid) && item.valid >= 0 && item.valid <= expectedFor(row, metric) &&
        (item.valid ? typeof item.value === 'number' && Number.isFinite(item.value) && item.value >= 0 : item.value === null)
    })
    if (!valid(value?.total) || !['backend','frontend','worker'].every(role => valid(value.roles?.[role])) ||
        !(value.unknown_frontend_nodes === null || (Number.isSafeInteger(value.unknown_frontend_nodes) && value.unknown_frontend_nodes >= 0)) || !Array.isArray(value?.modules) || value.modules.some(row => !valid(row) || typeof row.module_name !== 'string')) {
      throw new Error('invalid_resource_response')
    }
    totals.value = value
  } catch (error) {
    if (!requests.current(ticket)) return
    totals.value = null
    totalsError.value = processErrorKey(error)
    if ([401, 403].includes(error.response?.status)) refreshBlocked.value = true
  }
}
const collectionFilter = ref('all')
const showCoverage = computed(() => state.value.status === 'up' && state.value.declared === 'all')
const visibleInstances = computed(() => !state.value.detailModule && showCoverage.value && collectionFilter.value !== 'all'
  ? instances.value.filter(row => collectionStatus(row) === collectionFilter.value)
  : instances.value)
const absentRoles = computed(() => {
  if (loading.value || state.value.historyDetail || errorKey.value) return []
  const labels = []
  if (!instances.value.some(row => row.role !== 'worker')) labels.push(t('monitor.process.roles.backend'))
  if (!instances.value.some(row => row.role === 'worker')) labels.push(t('monitor.process.roles.worker'))
  return labels
})
const headlineMetrics = processMetrics.slice(0, 2)
const uptimeMetric = processMetrics[2]
// Registration history and endpoint filters apply to System instances only.
const moduleView = computed(() => state.value.moduleOverview || Boolean(state.value.detailModule))
const frontend = ref(null)
const frontendIssues = computed(() => frontend.value?.sources.filter(source => source.status) || [])
const frontendModuleIssues = computed(() => frontendIssuesByModule(frontend.value?.sources, state.value.detailModule))
const frontendStatus = computed(() => {
  if (frontend.value?.error) return t(frontend.value.error)
  if (state.value.detailModule || !frontendIssues.value.length) return ''
  const issues = frontendIssues.value.map(({ node, status }) => node.display_name + ' · ' + t(status))
  return [t('monitor.frontend.coverage'), ...issues].join(' / ')
})
const frontendRows = computed(() => {
  const grouped = new Map()
  if (canReadHost.value && moduleView.value) {
    for (const name of frontend.value?.unobserved || []) grouped.set(name, [])
    for (const { node, data, status } of frontend.value?.sources || []) {
      const detail = state.value.detailModule
      if (detail && !data.length) {
        // A node may be paused or have no evidence for this module. Do not
        // count it as a deployment or manufacture a zero resource value.
        if (!grouped.has(detail)) grouped.set(detail, [])
        grouped.get(detail).push({ node, status: status || 'monitor.sample.notObserved' })
      }
      for (const row of data) {
        if (!grouped.has(row.module)) grouped.set(row.module, [])
        grouped.get(row.module).push({ ...row, node })
      }
    }
  }
  return grouped
})
const frontendModules = computed(() => [...frontendRows.value.keys()])
function roleMetrics(rows, samples, moduleName) {
  const sum = (instances, metric) => {
    const values = instances.map(row => currentResourceValue(point(row, metric)))
    return values.length && values.every(n => n !== null) ? values.reduce((total, n) => total + n, 0) : null
  }
  const processGroup = (label, instances) => {
    const cpu = sum(instances, headlineMetrics[0]), memory = sum(instances, headlineMetrics[1])
    if (cpu !== null && memory !== null) return { label, cpu, memory }
    if (!instances.length) return { label, cpu, memory, reason: t('monitor.sample.noInstance') }
    const reasons = new Set(instances.flatMap(row => headlineMetrics
      .filter(metric => currentResourceValue(point(row, metric)) === null)
      .map(metric => pointStateKey(row, metric))))
    const key = reasons.size === 1 ? [...reasons][0] : 'monitor.sample.multiple'
    return { label, cpu, memory, reason: t(key), badge: compactReason(key) }
  }
  const front = frontendMetrics(samples)
  const unknown = frontendModuleIssues.value.has(moduleName)
  const issue = frontendIssues.value.find(item => item.modules.includes(moduleName))
  const reason = front.cpu != null && (front.memory != null || front.mixed) && !unknown ? ''
    : !canReadHost.value ? t('monitor.sample.restricted')
    : !moduleView.value ? t('monitor.sample.filtered')
    : frontend.value?.error ? t(frontend.value.error)
    : issue ? t(issue.status)
    : !samples?.length ? t('monitor.sample.notObserved')
    : front.waiting ? t('monitor.frontend.cpuPending') : t('monitor.process.states.no_data')
  return [
    processGroup('monitor.process.roles.backend', rows.filter(row => row.role !== 'worker')),
    { label: 'monitor.frontend.title', ...front, reason,
      badge: front.incomplete ? t('monitor.frontend.partial') : unknown && samples?.length ? t('monitor.frontend.knownOnly')
        : issue ? compactReason(issue.status) : '' },
    processGroup('monitor.process.roles.worker', rows.filter(row => row.role === 'worker'))
  ]
}
const instanceTimeField = computed(() => state.value.timeBasis === 'offline' ? 'stopped_at' : 'registered_at')
const coverage = computed(() => {
  const groups = new Map()
  for (const row of instances.value) {
    const key = `${row.module_name}:${row.role}`
    if (!groups.has(key)) groups.set(key, { module: row.module_name, role: row.role, online: 0, declared: 0, sampled: 0, unknown: false })
    const group = groups.get(key)
    group.online++
    if (row.process_metrics_declared) {
      group.declared++
      const summary = summaries.value.get(row.id)
      if (!summary) group.unknown = true
      else if (summary.series.some(series => series.points[0].data_state === 'valid')) group.sampled++
    }
  }
  return [...groups.values()]
})
const hostReferences = ref({}), startupFailures = ref([])
const pausedScopes = ref(new Map())
async function loadPausedScopes(rows, observed, ticket) {
  if (!state.value.detailModule || !canReadHost.value || !auth.hasPermission('monitor.monitoring_target.read')) return
  const gaps = rows.filter(row => row.status === 'up' && row.process_metrics_declared &&
    observed.has(row.id) && observed.get(row.id).collection.state !== 'collecting')
  if (!gaps.length) return
  const result = await requests.request(automaticCollectionAPI.list).catch(() => null)
  if (!requests.current(ticket) || !Array.isArray(result?.data)) return
  const paused = result.data.filter(scope => scope?.kind === 'service' && scope.enabled === false)
  const matched = new Map()
  for (const row of gaps) {
    const runtime = row.role === 'worker' ? row.metadata?.runtime_name : ''
    if (row.role === 'worker' && !runtime) continue
    const scope = paused.find(item => item.module_name === row.module_name && item.role === row.role &&
      (item.runtime_name || '') === runtime)
    if (scope) matched.set(row.id, ['stopping', 'stopped'].includes(scope.observation) ? scope.observation : 'unknown')
  }
  pausedScopes.value = matched
}
const displayedFailures = computed(() => startupFailures.value.filter(item => !state.value.detailModule || item.module_name === state.value.detailModule))
const stopReason = ref('')
const timeBasis = ref('registered'), period = ref('all'), customRange = ref(null)
const validTimeDraft = computed(() => period.value !== 'custom' || validRuntimeInstanceRange(customRange.value))
const comparisons = ref(null)
const trend = ref(null), trendErrorKey = ref('')
const trendZoom = ref({})
const container = ref(null), containerErrorKey = ref('')
const pageVisible = ref(!document.hidden), refreshBlocked = ref(false)
const refreshStatus = computed(() => state.value.refresh === 'off' ? 'manual' : refreshBlocked.value ? 'stopped' : !pageVisible.value ? 'paused' : 'automatic')
let disposed = false, dataContext = ''
const selectedInstance = computed(() => instances.value.find(row => row.id === state.value.instanceID))
const date = value => formatFieldPresentationValue(value, { temporal_format: 'datetime' }, locale.value)
const trendCharts = computed(() => !trend.value ? [] : headlineMetrics.map(metric => {
  const series = trend.value.series.find(item => item.metric_key === metric.key)
  const comparison = comparisons.value?.[metric.key]
  const points = series.points.filter(point => !comparison || Date.parse(point.evaluated_at) > Date.parse(comparison.current.start))
  const scale = metric.unit === 'bytes' ? scaleByteValue(Math.max(0, ...points.map(point => currentResourceValue(point) ?? 0))) : null
  return { metric, comparison, rows: resourceChartRows({ points }).map(row => ({ ...row, value: row.value === null ? null : row.value / (scale?.divisor || 1) })), config: { chart_type: 'line', dimension: 'evaluated_at', measures: ['value'], field_presentations: [{ field: 'evaluated_at', label: t('monitor.resources.evaluatedAt'), temporal_format: 'datetime' }, { field: 'value', label: t(`monitor.process.metrics.${metric.name}`), unit: scale?.unit || t('monitor.resources.units.cores'), precision: 2 }] } }
}))
function invalidTrend() { trend.value = null; comparisons.value = null; trendErrorKey.value = 'monitor.resources.errors.invalidResponse' }
function trendHelp(chart) {
  return [t(`monitor.process.hints.${chart.metric.name}`), chart.metric.windowSeconds ? t('monitor.process.comparison.cpuWindow') : '', t('monitor.resources.gaps'), t('monitor.process.trend.zoomHint'), chart.comparison && !chart.comparison.complete ? t('monitor.process.comparison.launch') : ''].filter(Boolean).join(' ')
}
const moduleName = ref(''), registeredHost = ref(''), nodeName = ref(''), nodeIP = ref(''), role = ref(''), status = ref('up'), declared = ref('true'), requests = createLatestRequestScope()
const moduleRevision = ref(0)
const point = (row, metric) => summaries.value.get(row.id)?.series.find(item => item.metric_key === metric.key)?.points[0]
function value(row, metric) {
  const numeric = currentResourceValue(point(row, metric))
  if (numeric === null) return '—'
  if (metric.unit === 'bytes') return formatBytes(numeric, 2, locale.value)
  if (metric.unit === 'seconds') return formatDurationSeconds(numeric, locale.value)
  return t('monitor.process.cores', { value: new Intl.NumberFormat(locale.value, { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(numeric) })
}
function comparisonValue(numeric, metric) {
  if (numeric === null) return '—'
  if (metric.unit === 'bytes') return formatBytes(numeric, 2, locale.value)
  return t('monitor.process.cores', { value: formatFieldPresentationValue(numeric, { precision: 2 }, locale.value) })
}
function comparisonChange(comparison, metric) {
  if (!comparison.complete) return ''
  const delta = comparison.delta
  if (delta === 0) return t('monitor.resources.comparison.unchanged')
  if (Math.round(Math.abs(delta) * 100) === 0) return t(`monitor.process.comparison.${metric.unit === 'cores' ? 'smallCPUChange' : 'smallMemoryChange'}`)
  return t(`monitor.process.comparison.${delta > 0 ? 'increased' : 'decreased'}`, { value: comparisonValue(Math.abs(delta), metric) })
}
const gapLabels = {
  'monitor.resources.errors.timeout': 'monitor.sample.timeout',
  'monitor.frontend.states.disabled': 'monitor.sample.paused',
  'monitor.process.waiting': 'monitor.frontend.pending',
  'monitor.process.collectionStates.stale': 'monitor.sample.stale',
  'monitor.process.states.stale': 'monitor.sample.stale',
  'monitor.process.collectionStates.failed': 'monitor.sample.failed',
  'monitor.process.collectionStates.not_active': 'monitor.sample.offline',
  'monitor.process.collectionStates.not_connected': 'monitor.sample.notConnected'
}
function compactReason(key) {
  return t(gapLabels[key] || 'monitor.frontend.partial')
}
function pointStateKey(row, metric) {
  const data = point(row, metric)
  if (!data && summaryErrorKey.value) return summaryErrorKey.value
  const state = collectionStatus(row)
  if (state === 'unavailable') return 'monitor.process.unavailable'
  if (state !== 'collecting') return `monitor.process.collectionStates.${state}`
  if (data?.data_state === 'no_data' && metric.name === 'cpu') return 'monitor.process.waiting'
  return `monitor.process.states.${data?.data_state || 'no_data'}`
}
function pointState(row, metric) { return t(pointStateKey(row, metric)) }
function collectionStatus(row) {
  return summaries.value.get(row.id)?.collection.state ?? (row.status === 'down' ? 'not_active' : row.process_metrics_declared ? 'unavailable' : 'not_connected')
}
function collectionLabel(value) {
  return t(value === 'unavailable' ? 'monitor.process.unavailable' : `monitor.process.collectionStates.${value}`)
}
function collectionState(row) {
  if (!summaries.value.has(row.id) && summaryErrorKey.value) return t(summaryErrorKey.value)
  return collectionLabel(collectionStatus(row))
}
function sampledAt(row) {
  const stamp = summaries.value.get(row.id)?.collection.sampled_at
  return stamp ? `${t('monitor.sample.attempt')} ${date(stamp)}` : ''
}
const pageTitle = ref(null)
let returnCard = null
function openModule(name) {
  returnCard = { name, scrollY: window.scrollY }
  return navigate({ ...state.value.query, detail_module: name }, 'push')
}
function backToModules() {
  const { detail_module, detail_page, instance_id, range, compare, ...query } = state.value.query
  return navigate(query)
}
const navigate = (query, history = 'replace') => {
  const target = { path: '/service-resources', query }
  if (router.resolve(target).fullPath === route.fullPath) { refreshCycle.schedule(); return }
  return navigateMonitorRoute(router, target, { history })
}
async function loadHosts(rows, ticket) {
  if (!canReadHost.value) return
  const current = () => requests.current(ticket) && canReadHost.value
  const value = await loadHostReferences(rows.map(row => row.node_id), id => requests.request(config => hostsAPI.node(id, config)), current)
  if (current()) hostReferences.value = value
}
function selectRefresh(refresh) { return navigate(resolveProcessRoute({ ...state.value.query, refresh }).query) }
function selectTrend(instanceID, range = '5m') { return navigate(resolveProcessRoute({ ...state.value.query, compare: instanceID === state.value.instanceID ? state.value.query.compare : undefined, instance_id: String(instanceID), range }).query) }
function selectComparison(enabled) { return navigate(resolveProcessRoute({ ...state.value.query, compare: enabled ? 'previous' : undefined }).query) }
function closeTrend() { if (!state.value.instanceID) return; const { instance_id, range, compare, ...query } = state.value.query; return navigate(query) }
const filterInput = createAutoFilter({ apply: applyFilters, enabled: () => !disposed && route.name === 'ProcessResources' && canRead.value, visible: () => pageVisible.value, pause: () => refreshCycle.stop() })
const cancelFilter = () => filterInput.cancel()
const queueFilter = () => filterInput.queue()
const filter = () => filterInput.submit()
function selectModule(name) { moduleName.value = name; return filter() }
function applyFilters() {
  if (!validTimeDraft.value) { refreshCycle.schedule(); return }
  const query = resolveProcessRoute({ ...timeDraft(), refresh: state.value.refresh, module_name: moduleName.value, registered_host: registeredHost.value, node_name: nodeName.value, node_ip: nodeIP.value, role: role.value, stop_reason: stopReason.value, status: status.value, process_metrics_declared: declared.value }).query
  return navigate(query)
}
function setScope(scope) {
  cancelFilter()
  if (!validTimeDraft.value) return
  const coverageScope = scope === 'coverage'
  return navigate(resolveProcessRoute({
    ...(coverageScope && timeBasis.value === 'offline' ? {} : timeDraft()),
    refresh: state.value.refresh, module_name: moduleName.value,
    registered_host: registeredHost.value, node_name: nodeName.value, node_ip: nodeIP.value, role: role.value,
    stop_reason: coverageScope ? undefined : stopReason.value,
    status: scope === 'all' ? 'all' : 'up', process_metrics_declared: scope === 'current' ? 'true' : 'all'
  }).query)
}
function stopReasonLabel(row) {
  const key = row.status === 'down' ? runtimeInstanceStopReasonLabelKey(row.stop_reason) : ''
  return key ? t(key) : '—'
}
function timeDraft() {
  return { time_basis: timeBasis.value, time_period: period.value, ...(period.value === 'custom' && validTimeDraft.value ? { time_from: new Date(customRange.value[0]).toISOString(), time_to: new Date(customRange.value[1]).toISOString() } : {}) }
}
function resetFilters() {
  cancelFilter()
  collectionFilter.value = 'all'
  stopReason.value = ''
  timeBasis.value = 'registered'; period.value = 'all'; customRange.value = null
  moduleName.value = ''; registeredHost.value = ''; nodeName.value = ''; nodeIP.value = ''; role.value = ''; status.value = 'up'; declared.value = 'true'
  return navigate(resolveProcessRoute({ refresh: state.value.refresh }).query)
}
function changePage(page) {
  const detail = Boolean(state.value.detailModule)
  if (loading.value || page === (detail ? state.value.detailPage : state.value.page)) return
  const { instance_id, range, compare, ...query } = state.value.query
  return navigate({ ...query, [detail ? 'detail_page' : 'page']: page === 1 ? undefined : String(page) })
}
function processErrorKey(error) {
 if (error.response?.status === 400) return 'monitor.process.invalidQuery'
 const key = resourceErrorKey(error)
 return key.endsWith('.denied') ? 'monitor.process.denied' : key.endsWith('.notFound') ? 'monitor.process.notFound' : key
}
const refreshCycle = createAutoRefresh({
  interval: () => state.value.refresh,
  enabled: () => canRead.value && route.name === 'ProcessResources' && !state.value.changed && !refreshBlocked.value && !loading.value && !filterInput.pending,
  refresh: () => reload({ automatic: true }),
  pause: () => { requests.invalidate(); loading.value = false; totals.value = null },
  visibilityChanged: visible => { pageVisible.value = visible; filterInput.visibilityChanged(visible) }
})
async function reload({ automatic = false, refreshModules = false } = {}) {
  if (disposed || route.name !== 'ProcessResources') { refreshCycle.stop(); requests.invalidate(); return }
  if (automatic && (loading.value || !canRead.value || !pageVisible.value || refreshBlocked.value)) return
  refreshCycle.stop()
  const ticket = requests.invalidate()
  pausedScopes.value = new Map()
  containerErrorKey.value = ''
  if (!automatic) cancelFilter()
  const context = JSON.stringify([{ ...state.value.query, refresh: undefined }, identity.value])
  if (context !== dataContext) {
    frontend.value = null
    dataContext = context
    totals.value = null
    startupFailures.value = []
    instances.value = []; summaries.value = new Map(); hostReferences.value = {}; total.value = 0; trend.value = null; comparisons.value = null; container.value = null
  }
  if (!automatic) { refreshBlocked.value = false }
  errorKey.value = ''; summaryErrorKey.value = ''; trendErrorKey.value = ''; loading.value = false
  totalsError.value = ''
  if (!canRead.value) return
  if (state.value.changed) { await navigate(state.value.query); return }
  if (!automatic) { stopReason.value = state.value.stopReason; timeBasis.value = state.value.timeBasis; period.value = state.value.period; customRange.value = state.value.period === 'custom' ? [new Date(state.value.from), new Date(state.value.to)] : null; moduleName.value = state.value.module; registeredHost.value = state.value.registeredHost; nodeName.value = state.value.nodeName; nodeIP.value = state.value.nodeIP; role.value = state.value.role; status.value = state.value.status; declared.value = state.value.declared }
  loading.value = true
  const cards = state.value.moduleOverview && !state.value.detailModule
  const readFrontend = canReadHost.value && moduleView.value && !(automatic && frontend.value?.blocked)
  const frontendLoad = readFrontend ? readFrontendNodes(api, requests, ticket, cards ? 'inventory' : 'detail', cards ? undefined : [state.value.detailModule], undefined, frontend.value?.sources) : null
  if (refreshModules) moduleRevision.value++
  try {
    const listParams = processInstanceParameters(state.value)
    const list = await requests.request(config => api.instances(listParams, config))
    if (!requests.current(ticket)) return
    validateProcessInstances(list, listParams.page, listParams)
    if (moduleView.value && !state.value.historyDetail) {
      const byID = new Map(list.data.map(row => [row.id, row]))
      for (let page = 2; page <= Math.ceil(list.total / listParams.page_size); page++) {
        const more = await requests.request(config => api.instances({ ...listParams, page }, config))
        if (!requests.current(ticket)) return
        validateProcessInstances(more, page, listParams)
        for (const row of more.data) byID.set(row.id, row)
      }
      list.data = [...byID.values()]
    }
    let snapshot = await frontendLoad
    if (!requests.current(ticket)) return
    if (cards) {
      // Keep previously discovered frontend-only modules reachable during
      // a gap, without inserting a stale deployment into the resource totals.
      const names = snapshot?.sources.flatMap(source => source.modules) || []
      const available = names.filter(name => !state.value.module || name === state.value.module)
      const modules = [...new Set([...list.data.map(row => row.module_name), ...available])].sort((a, b) => a.localeCompare(b))
      const lastPage = Math.max(1, Math.ceil(modules.length / 20))
      if (state.value.page > lastPage) {
        await navigate({ ...state.value.query, page: lastPage === 1 ? undefined : String(lastPage) })
        return
      }
      const offset = (state.value.page - 1) * 20
      const pageModules = new Set(modules.slice(offset, offset + 20))
      list.data = list.data.filter(row => pageModules.has(row.module_name))
      list.total = modules.length
      if (snapshot?.sources.length) {
        snapshot = await readFrontendNodes(api, requests, ticket, 'cards', [...pageModules], snapshot.sources)
        if (!requests.current(ticket)) return
        const missing = frontendIssuesByModule(snapshot.sources)
        snapshot.unobserved = [...pageModules].filter(name => missing.has(name))
      }
    }
    if (readFrontend) frontend.value = snapshot
    void loadStartupFailures(ticket)
    if (!instances.value.length) { instances.value = list.data; total.value = list.total }
    let currentSummaries = new Map(), currentTrend = null, currentComparisons = null
    if (list.data.length) {
      try {
        for (let offset = 0; offset < list.data.length; offset += 20) {
          const batch = list.data.slice(offset, offset + 20)
          const observed = await requests.request(config => api.summaries(batch.map(row => row.id), config, cards))
          if (!requests.current(ticket)) return
          for (const [id, summary] of validateProcessSummaries(observed, batch, cards ? headlineMetrics : processMetrics)) currentSummaries.set(id, summary)
        }
      } catch (error) {
        if (!requests.current(ticket)) return
        if ([401, 403, 404].includes(error.response?.status)) throw error
        summaryErrorKey.value = processErrorKey(error)
      }
    }
    if (state.value.instanceID) {
      const owner = list.data.find(row => row.id === state.value.instanceID), observed = currentSummaries.get(owner?.id)
      if (!owner || owner.status !== 'up' || !owner.process_metrics_declared) { container.value = null; trendErrorKey.value = 'monitor.process.trend.reselect' }
      else if (!observed) { container.value = null; trendErrorKey.value = summaryErrorKey.value || 'monitor.resources.errors.unavailable' }
      else {
        try {
          const value = await requests.request(config => api.container(owner.id, config))
          if (!requests.current(ticket)) return
          container.value = validateContainerObservation(value, owner)
        } catch (error) {
          if (!requests.current(ticket)) return
          container.value = null
          containerErrorKey.value = processErrorKey(error)
          if ([401, 403, 404].includes(error.response?.status)) throw error
        }
        try {
          const params = processTrendParameters(owner.id, state.value.range, observed.queried_at, state.value.compare)
          const history = await requests.request(config => api.trend(params, config))
          if (!requests.current(ticket)) return
          currentTrend = validateProcessTrend(history, owner, params)
          if (state.value.compare) currentComparisons = processTrendComparisons(history, owner, params, state.value.range)
        } catch (error) {
          if (!requests.current(ticket)) return
          currentTrend = null; currentComparisons = null
          trendErrorKey.value = processErrorKey(error)
          if ([401, 403, 404].includes(error.response?.status)) throw error
        }
      }
    }
    instances.value = list.data; total.value = list.total; summaries.value = currentSummaries; trend.value = currentTrend; comparisons.value = currentComparisons
    void loadPausedScopes(list.data, currentSummaries, ticket)
    hostReferences.value = Object.fromEntries(Object.entries(hostReferences.value).filter(([id]) => list.data.some(row => row.node_id === id))); void loadHosts(list.data, ticket)
  } catch (error) {
    if (!requests.current(ticket)) return
    container.value = null
    errorKey.value = processErrorKey(error)
    if ([401, 403, 404].includes(error.response?.status)) {
      refreshBlocked.value = true
    }
    trend.value = null; comparisons.value = null; trendErrorKey.value = errorKey.value
    startupFailures.value = []
    instances.value = []; frontend.value = null; summaries.value = new Map(); hostReferences.value = {}; total.value = 0
  } finally {
    await Promise.all([frontendLoad, requests.current(ticket) && !refreshBlocked.value && !state.value.detailModule ? loadTotals(ticket) : null])
    if (requests.current(ticket)) {
      if (refreshBlocked.value) totals.value = null
      loading.value = false
      refreshCycle.schedule()
    }
  }
}
async function loadStartupFailures(ticket) {
  const result = await requests.request(config => api.startupFailures(config)).catch(() => null)
  if (!requests.current(ticket) || errorKey.value) return
  startupFailures.value = Array.isArray(result?.data) ? result.data.filter(row =>
    typeof row?.module_name === 'string' && ['build_failed', 'process_exited', 'readiness_timeout'].includes(row.reason) &&
    typeof row.failed_at === 'string' && Number.isFinite(Date.parse(row.failed_at))) : []
}
watch([() => JSON.stringify({ ...state.value.query, refresh: undefined }), identity], () => { trendZoom.value = {} }, { flush: 'sync' })
watch([errorKey, trendErrorKey], ([error, trendError]) => { if (error || trendError) trendZoom.value = {} }, { flush: 'sync' })
watch(() => state.value.detailModule, async name => {
  if (name) {
    await nextTick()
    pageTitle.value?.focus({ preventScroll: true })
    window.scrollTo(0, 0)
  }
})
watch(loading, async busy => {
  if (busy || state.value.detailModule || !returnCard) return
  const { name, scrollY } = returnCard
  returnCard = null
  await nextTick()
  // The list filters are interactive before resource sampling finishes.
  if (document.activeElement !== document.body && document.activeElement !== pageTitle.value) return
  const card = document.querySelector(`.module-group[data-module="${CSS.escape(name)}"] .module-summary`)
  card?.focus({ preventScroll: true })
  window.scrollTo(0, scrollY)
}, { flush: 'post' })
watch([() => route.fullPath, identity], reload, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => { disposed = true; filterInput.dispose(); refreshCycle.dispose(); requests.dispose() })
</script>

<style scoped>
.role-metrics { display: grid; grid-template-rows: 23px repeat(3, 36px); grid-template-columns: minmax(62px, 1fr) repeat(2, minmax(0, 1fr)); align-items: center; font-size: 13px; line-height: 19px; font-variant-numeric: tabular-nums; }
.role-metrics > span { text-align: end; }
.role-metrics strong { min-width: 0; white-space: nowrap; text-overflow: ellipsis; overflow: hidden; }
.role-metrics small { display: block; overflow: hidden; text-overflow: ellipsis; font-size: 11px; line-height: 14px; color: var(--addp-text-secondary); }
.role-metrics > span:nth-child(-n+3) { color: var(--addp-text-secondary); font-size: 12px; }
.process-totals { padding: 16px 20px; border: 1px solid var(--addp-border-color); border-radius: 8px; background: var(--addp-bg-secondary); margin-bottom: 16px; }
.process-totals h3 { margin: 0 0 12px; font-size: 16px; }
.process-total-title { display: flex; align-items: center; gap: 4px; }
.process-total-values { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 200px), 1fr)); gap: 12px; margin: 0; }
.process-total-values dt { display: flex; align-items: center; gap: 4px; }
.process-total-values dd { margin: 6px 0 0; font-size: 22px; }
.process-total-values p { margin: 4px 0 12px; font-size: 13px; color: var(--addp-text-secondary); }
.process-totals summary { cursor: pointer; }
.process-resources { padding: 24px; color: var(--addp-text-primary); min-width: 0; }
.process-toolbar, .process-filters { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 16px; }
.process-toolbar .el-checkbox { height: auto; max-width: 100%; }
.process-toolbar :deep(.el-checkbox__label) { white-space: normal; }
.process-toolbar h2 { flex: 1; }
.process-filters .el-input, .process-filters .el-select { width: 200px; max-width: 100%; }
.collection-filter, .endpoint-filter, .host-name-filter, .host-ip-filter { display: flex; align-items: center; gap: 4px; max-width: 100%; }
.process-hint { margin: 4px 0; font-size: 12px; line-height: 1.5; color: var(--addp-text-secondary); }
@media (max-width: 600px) { .process-toolbar h2 { flex-basis: 100%; } .process-filters > .runtime-instance-time-filter { width: 100%; } }
.el-pagination { margin-top: 16px; }
.process-coverage { margin: 12px 0 20px; }
.process-coverage .el-select { width: min(100%, 220px); }
.process-trend-chart { display: flex; min-width: 0; }
.process-trend-range, .process-metric-heading { display: flex; align-items: center; gap: 4px; min-width: 0; max-width: 100%; }
.process-trend-range { flex: 1 1 200px; }
.process-metric-heading { overflow-wrap: anywhere; }
.process-trend-subject { overflow-wrap: anywhere; color: var(--addp-text-primary); }
.role-totals { border-collapse: collapse; margin-block: 12px; }
.role-totals td, .role-totals th { text-align: start; padding: 4px 20px 4px 0; }
.role-totals small { color: var(--el-text-color-secondary); }
</style>

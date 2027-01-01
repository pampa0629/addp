<template>
  <section v-if="scope" class="format-plugins">
    <header class="format-plugins__header">
      <div class="format-plugins__heading">
        <span class="format-plugins__eyebrow">{{ t('system.formatPlugins.eyebrow') }}</span>
        <h2>{{ t('system.formatPlugins.title') }}</h2>
        <p>{{ t('system.formatPlugins.subtitle') }}</p>
      </div>
      <div class="format-plugins__actions">
        <el-button :loading="loading" :disabled="saving" @click="loadList">
          {{ t('system.module.refresh') }}
        </el-button>
        <el-button v-if="platform" type="primary" :disabled="saving" @click="openApproval">
          {{ t('system.formatPlugins.approve') }}
        </el-button>
      </div>
    </header>

    <form class="format-plugins__filters" @submit.prevent="submitSearch">
      <el-input
        v-model="searchDraft"
        :placeholder="t('system.formatPlugins.search')"
        :aria-label="t('system.formatPlugins.search')"
        clearable
        maxlength="128"
        class="format-plugins__search"
      />
      <el-button native-type="submit" type="primary">{{ t('common.search') }}</el-button>
      <el-button :disabled="!search && !searchDraft" @click="resetSearch">{{ t('common.reset') }}</el-button>
      <span class="format-plugins__result-count" role="status" aria-live="polite">
        {{ t('system.formatPlugins.unifiedSummary', { total: visibleTotal }) }}
      </span>
    </form>

    <el-alert v-if="listError" :title="listError" type="error" :closable="false" show-icon />

    <section class="format-plugins__overview" :aria-label="t('system.formatPlugins.overview')">
      <article class="format-plugins__stat-card format-plugins__stat-card--blue">
        <span class="format-plugins__stat-label">{{ t('system.formatPlugins.runtimeHealth') }}</span>
        <strong>{{ runtimeAvailableCount }}/{{ systemCapabilityRows.length || 0 }}</strong>
        <small>{{ t('system.formatPlugins.runtimeHealthHint') }}</small>
      </article>
      <article class="format-plugins__stat-card format-plugins__stat-card--green">
        <span class="format-plugins__stat-label">{{ t('system.formatPlugins.availableFormats') }}</span>
        <strong>{{ availableFormatCount }}</strong>
        <small>{{ t('system.formatPlugins.availableFormatsHint') }}</small>
      </article>
      <article class="format-plugins__stat-card format-plugins__stat-card--purple">
        <span class="format-plugins__stat-label">{{ t('system.formatPlugins.releaseCount') }}</span>
        <strong>{{ total }}</strong>
        <small>{{ t('system.formatPlugins.releaseCountHint') }}</small>
      </article>
      <article class="format-plugins__stat-card format-plugins__stat-card--orange">
        <span class="format-plugins__stat-label">{{ t('system.formatPlugins.enabledCount') }}</span>
        <strong>{{ enabledCount }}</strong>
        <small>{{ t('system.formatPlugins.enabledCountHint') }}</small>
      </article>
    </section>

    <el-tabs v-model="activeTab" class="format-plugins__tabs" stretch>
    <el-tab-pane name="builtin">
      <template #label>
        <span class="format-plugins__tab-label">{{ t('system.formatPlugins.builtinTitle') }}<el-tag size="small" effect="plain">{{ builtinSearchRows.length }}</el-tag></span>
      </template>
    <section class="format-plugins__panel format-plugins__builtins" aria-labelledby="builtin-formats-title">
      <div class="format-plugins__section-header">
        <div>
          <h3 id="builtin-formats-title">{{ t('system.formatPlugins.builtinTitle') }}</h3>
          <p>{{ t('system.formatPlugins.builtinHint') }}</p>
        </div>
      <el-tag type="info" effect="plain">{{ builtinSearchRows.length }}</el-tag>
      </div>
      <el-table v-loading="loading" :data="builtinSearchRows" border stripe class="format-plugins__builtin-table">
        <el-table-column prop="format_id" :label="t('system.formatPlugins.format')" min-width="150" show-overflow-tooltip />
        <el-table-column :label="t('system.formatPlugins.dataType')" min-width="120">
          <template #default="{ row }">{{ row.descriptor?.data_type || '—' }}</template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.layouts')" min-width="130">
          <template #default="{ row }">{{ Array.isArray(row.descriptor?.layouts) && row.descriptor.layouts.length ? row.descriptor.layouts.join(', ') : '—' }}</template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.capabilityScope')" min-width="250">
          <template #default="{ row }">
            <div class="format-plugins__capability-tags">
              <el-tag v-for="capability in row.runtime_capabilities || []" :key="`${row.format_id}-${capability}`" size="small" effect="plain">
                {{ runtimeCapabilityLabel(capability) }}
              </el-tag>
              <span v-if="!row.runtime_capabilities || !row.runtime_capabilities.length" class="format-plugins__muted">{{ t('system.formatPlugins.coreCapability') }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.runtime')" width="150">
          <template #default="{ row }"><el-tag type="info" size="small">{{ t('system.formatPlugins.notRequired') }}</el-tag></template>
        </el-table-column>
      </el-table>
    </section>
    </el-tab-pane>

    <el-tab-pane name="system">
      <template #label>
        <span class="format-plugins__tab-label">{{ t('system.formatPlugins.systemPluginTitle') }}<el-tag size="small" effect="plain">{{ systemSearchRows.length }}</el-tag></span>
      </template>
    <section class="format-plugins__panel" aria-labelledby="system-format-plugins-title">
      <div class="format-plugins__section-header">
        <div>
          <h3 id="system-format-plugins-title">{{ t('system.formatPlugins.systemPluginTitle') }}</h3>
          <p>{{ t('system.formatPlugins.systemPluginHint') }}</p>
        </div>
        <el-tag :type="runtimeAvailableCount ? 'success' : 'warning'" effect="plain">{{ runtimeAvailableCount ? t('system.formatPlugins.runtimeOnline') : t('system.formatPlugins.runtimeUnavailable') }}</el-tag>
      </div>
      <div class="format-plugins__capability-toolbar" role="group" :aria-label="t('system.formatPlugins.capabilityFilters')">
        <el-select v-model="capabilityFilter" size="small" clearable :placeholder="t('system.formatPlugins.capabilityFilter')" class="format-plugins__capability-filter">
          <el-option v-for="value in capabilityFilterOptions" :key="value" :label="runtimeCapabilityLabel(value)" :value="value" />
        </el-select>
        <el-select v-model="runtimeFilter" size="small" :aria-label="t('system.formatPlugins.runtimeFilter')" class="format-plugins__capability-filter">
          <el-option :label="t('system.formatPlugins.allRuntimeStates')" value="all" />
          <el-option :label="runtimeState('available')" value="available" />
          <el-option :label="runtimeState('offline')" value="offline" />
        </el-select>
        <el-button v-if="hasCapabilityFilters" text size="small" @click="resetCapabilityFilters">
          {{ t('common.reset') }}
        </el-button>
        <span class="format-plugins__capability-count" role="status" aria-live="polite">
          {{ t('system.formatPlugins.capabilitySummary', { visible: filteredCapabilityRows.length, total: systemSearchRows.length }) }}
        </span>
      </div>
      <div v-loading="loading" class="format-plugins__capability-grid">
        <article v-for="row in filteredCapabilityRows" :key="row.format_id" class="format-plugins__capability-card">
          <div class="format-plugins__capability-top">
            <div>
              <code>{{ row.format_id }}</code>
              <span>{{ row.descriptor?.i18n_key || t('system.formatPlugins.builtinFormat') }}</span>
            </div>
            <el-tag :type="row.runtime_available ? 'success' : 'warning'" size="small">
              {{ runtimeState(row.runtime_status) }}
            </el-tag>
          </div>
          <div class="format-plugins__capability-label">{{ t('system.formatPlugins.capabilityScope') }}</div>
          <div class="format-plugins__capability-tags">
            <el-tag
              v-for="capability in row.runtime_capabilities || []"
              :key="`${row.format_id}-${capability}`"
              size="small"
              effect="plain"
            >{{ runtimeCapabilityLabel(capability) }}</el-tag>
            <span v-if="!row.runtime_capabilities || !row.runtime_capabilities.length" class="format-plugins__muted">—</span>
          </div>
          <div class="format-plugins__capability-host">
            <span class="format-plugins__host-dot" :class="{ 'is-offline': !row.runtime_available }" />
            <span v-if="row.runtime_hosts && row.runtime_hosts.length">{{ row.runtime_hosts[0].engine_name }} (#{{ row.runtime_hosts[0].engine_id }})</span>
            <span v-else>{{ t('system.formatPlugins.noRuntimeHost') }}</span>
          </div>
          <el-button text class="format-plugins__details-button" @click="openCapabilityDetails(row)">
            {{ t('system.formatPlugins.details') }}
          </el-button>
        </article>
        <el-empty v-if="!loading && !filteredCapabilityRows.length" :description="systemCapabilityRows.length ? t('system.formatPlugins.runtimeBoundFilteredEmpty') : t('system.formatPlugins.systemPluginEmpty')" :image-size="56" />
      </div>
    </section>
    </el-tab-pane>

    <el-tab-pane name="external">
      <template #label>
        <span class="format-plugins__tab-label">{{ t('system.formatPlugins.externalTitle') }}<el-tag size="small" effect="plain">{{ total }}</el-tag></span>
      </template>
    <section class="format-plugins__panel format-plugins__releases" aria-labelledby="external-formats-title">
      <div class="format-plugins__section-header">
        <div>
          <h3 id="external-formats-title">{{ t('system.formatPlugins.externalTitle') }}</h3>
          <p>{{ t('system.formatPlugins.externalHint') }}</p>
        </div>
      </div>
      <el-table v-loading="loading" :data="rows" border stripe :row-key="rowKey" class="format-plugins__release-table">
        <el-table-column prop="format_id" :label="t('system.formatPlugins.format')" min-width="120" show-overflow-tooltip />
        <el-table-column :label="t('system.formatPlugins.plugin')" min-width="190" show-overflow-tooltip>
          <template #default="{ row }">
            <div class="format-plugins__plugin-cell">
              <strong>{{ row.plugin_id }}</strong>
              <small>v{{ row.release_version || '—' }}</small>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.extensions')" min-width="130" show-overflow-tooltip>
          <template #default="{ row }">{{ Array.isArray(row.extensions) && row.extensions.length ? row.extensions.join(', ') : '—' }}</template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.host')" min-width="190" show-overflow-tooltip>
          <template #default="{ row }">
            <div>{{ runtimeHostName(row) }}</div>
            <small class="format-plugins__muted">{{ runtimeLabel(row) }}</small>
          </template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.state')" min-width="130">
          <template #default="{ row }">
            <el-tag :type="platform ? (row.approved && row.runtime_available ? 'success' : 'info') : (row.selected && row.available ? 'success' : 'info')">
              {{ t(`system.formatPlugins.states.${rowState(row)}`) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.actions')" width="176">
          <template #default="{ row }">
            <div class="format-plugins__row-actions">
              <el-button text class="format-plugins__details-button" @click="openReleaseDetails(row)">
                {{ t('system.formatPlugins.details') }}
              </el-button>
              <el-button
                v-if="platform ? row.approved : row.selected || row.available"
                text
                :type="platform || row.selected ? 'danger' : 'primary'"
                :disabled="saving || loading"
                @click="confirmChange(row)"
              >
                {{ t(`system.formatPlugins.${rowAction(row)}`) }}
              </el-button>
            </div>
          </template>
        </el-table-column>
        <template #empty><el-empty :description="t('system.formatPlugins.empty')" :image-size="72" /></template>
      </el-table>
      <el-pagination
        v-if="total > pageSize"
        v-model:current-page="page"
        v-model:page-size="pageSize"
        :page-sizes="[10, 20, 50, 100]"
        :total="total"
        layout="total, sizes, prev, pager, next"
        class="format-plugins__pagination"
      />
    </section>
    </el-tab-pane>
    </el-tabs>

    <el-drawer v-model="capabilityDetailsOpen" :title="capabilityDetailsTitle" size="min(520px, calc(100vw - 24px))">
      <template v-if="selectedCapability">
        <div class="format-plugins__detail-hero">
          <div>
            <code>{{ selectedCapability.format_id }}</code>
            <p>{{ selectedCapability.descriptor?.i18n_key || t('system.formatPlugins.builtinFormat') }}</p>
          </div>
          <el-tag :type="selectedCapability.runtime_available ? 'success' : 'warning'">
            {{ runtimeState(selectedCapability.runtime_status) }}
          </el-tag>
        </div>
        <p class="format-plugins__detail-hint">{{ t('system.formatPlugins.detailsHint') }}</p>

        <section class="format-plugins__detail-section">
          <h4>{{ t('system.formatPlugins.capabilityScope') }}</h4>
          <div class="format-plugins__capability-tags">
            <el-tag
              v-for="capability in selectedCapability.runtime_capabilities || []"
              :key="`detail-${selectedCapability.format_id}-${capability}`"
              effect="plain"
            >{{ runtimeCapabilityLabel(capability) }}</el-tag>
            <span v-if="!selectedCapability.runtime_capabilities || !selectedCapability.runtime_capabilities.length" class="format-plugins__muted">—</span>
          </div>
        </section>

        <el-descriptions :column="1" border size="small">
          <el-descriptions-item :label="t('system.formatPlugins.format')">{{ selectedCapability.format_id }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.runtimeBound')">
            {{ selectedCapability.runtime_bound ? t('system.formatPlugins.supported') : t('system.formatPlugins.notSupported') }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.externalTableOverride')">
            {{ selectedCapability.external_table_override ? t('system.formatPlugins.supported') : t('system.formatPlugins.notSupported') }}
          </el-descriptions-item>
        </el-descriptions>

        <section class="format-plugins__detail-section">
          <h4>{{ t('system.formatPlugins.runtimeHosts') }}</h4>
          <div v-if="selectedCapability.runtime_hosts && selectedCapability.runtime_hosts.length" class="format-plugins__detail-hosts">
            <div v-for="host in selectedCapability.runtime_hosts" :key="`${selectedCapability.format_id}-${host.engine_id}`" class="format-plugins__detail-host">
              <div>
                <strong>{{ host.engine_name }} (#{{ host.engine_id }})</strong>
                <small>{{ host.lifecycle_state || '—' }} · {{ host.connection_status || '—' }}</small>
              </div>
              <el-tag size="small" :type="host.available ? 'success' : 'warning'">{{ runtimeState(host.status) }}</el-tag>
            </div>
          </div>
          <el-empty v-else :description="t('system.formatPlugins.noRuntimeHost')" :image-size="52" />
        </section>
      </template>
    </el-drawer>

    <el-drawer v-model="releaseDetailsOpen" :title="releaseDetailsTitle" size="min(520px, calc(100vw - 24px))">
      <template v-if="selectedRelease">
        <div class="format-plugins__detail-hero">
          <div>
            <code>{{ selectedRelease.format_id }}</code>
            <p>{{ selectedRelease.plugin_id }} · v{{ selectedRelease.release_version || '—' }}</p>
          </div>
          <el-tag :type="selectedRelease.runtime_available ? 'success' : 'warning'">
            {{ runtimeState(selectedRelease.runtime_status) }}
          </el-tag>
        </div>
        <p class="format-plugins__detail-hint">{{ t('system.formatPlugins.releaseDetailsHint') }}</p>
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item :label="t('system.formatPlugins.plugin')">{{ selectedRelease.plugin_id }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.version')">{{ selectedRelease.release_version || '—' }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.extensions')">
            {{ Array.isArray(selectedRelease.extensions) && selectedRelease.extensions.length ? selectedRelease.extensions.join(', ') : '—' }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.host')">{{ runtimeHostName(selectedRelease) }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.state')">{{ t(`system.formatPlugins.states.${rowState(selectedRelease)}`) }}</el-descriptions-item>
        </el-descriptions>
        <section class="format-plugins__detail-section">
          <h4>{{ t('system.formatPlugins.runtimeHosts') }}</h4>
          <div v-if="selectedRelease.runtime_hosts && selectedRelease.runtime_hosts.length" class="format-plugins__detail-hosts">
            <div v-for="host in selectedRelease.runtime_hosts" :key="`${selectedRelease.format_id}-${host.engine_id}`" class="format-plugins__detail-host">
              <div>
                <strong>{{ host.engine_name }} (#{{ host.engine_id }})</strong>
                <small>{{ host.lifecycle_state || '—' }} · {{ host.connection_status || '—' }}</small>
              </div>
              <el-tag size="small" :type="host.available ? 'success' : 'warning'">{{ runtimeState(host.status) }}</el-tag>
            </div>
          </div>
          <div v-else class="format-plugins__detail-host">
            <strong>{{ runtimeHostName(selectedRelease) }}</strong>
            <el-tag size="small" :type="selectedRelease.runtime_available ? 'success' : 'warning'">{{ runtimeLabel(selectedRelease) }}</el-tag>
          </div>
        </section>
      </template>
    </el-drawer>

    <el-dialog v-if="platform" v-model="approvalOpen" :title="t('system.formatPlugins.approve')" width="min(640px, calc(100vw - 24px))"
      :show-close="!saving" :close-on-click-modal="!saving" :close-on-press-escape="!saving">
      <el-form label-position="top" :disabled="saving" @submit.prevent="submitApproval">
        <el-form-item :label="t('system.formatPlugins.engine')" required>
          <el-select v-model="approval.engineID" filterable :loading="hostsLoading" :placeholder="t('system.formatPlugins.selectEngine')" class="format-plugins__engine-select">
            <el-option v-for="host in hosts" :key="host.id" :label="`${host.name} (#${host.id}) · ${host.connection_status}`" :value="host.id" />
          </el-select>
          <div v-if="!hostsLoading && !hosts.length" class="format-plugins__hint">
            {{ hostsError || t('system.formatPlugins.noHosts') }}
          </div>
        </el-form-item>
        <el-form-item :label="t('system.formatPlugins.digest')" required>
          <el-input v-model.trim="approval.digest" maxlength="71" />
        </el-form-item>
        <el-form-item :label="t('system.formatPlugins.manifest')" required>
          <el-input v-model="approval.manifest" type="textarea" :rows="7" maxlength="65536" show-word-limit />
        </el-form-item>
        <el-descriptions v-if="manifestDescriptor" :title="t('system.formatPlugins.manifestPreview')" :column="2" border size="small">
          <el-descriptions-item :label="t('system.formatPlugins.preview.plugin')">{{ manifestDescriptor.id || '—' }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.preview.version')">{{ manifestDescriptor.version || '—' }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.preview.format')">{{ manifestDescriptor.format || '—' }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.preview.extensions')">{{ manifestExtensions }}</el-descriptions-item>
        </el-descriptions>
        <el-checkbox v-model="approval.verified">{{ t('system.formatPlugins.verified') }}</el-checkbox>
        <el-alert v-if="approvalError" :title="approvalError" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="approvalOpen = false">{{ t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" :disabled="!approvalReady" @click="submitApproval">
          {{ t('system.formatPlugins.approve') }}
        </el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { allowsConsoleRoute } from '@common-ui'
import { useAuthStore } from '../store/auth'
import { formatPluginsAPI } from '../api/formatPlugins'

const { t } = useI18n()
const auth = useAuthStore()
const platform = computed(() => auth.contextType === 'platform')
const canManage = computed(() => allowsConsoleRoute('/system/format-plugins', auth.contextType, auth.permissions))
const scope = computed(() => {
  const context = auth.authContext
  if (!canManage.value || context?.principal?.type !== 'user' || context.delegation) return null
  return [auth.contextType, context.context?.tenant_id, context.principal.id].join('/')
})

const page = ref(1)
const pageSize = ref(20)
const activeTab = ref('builtin')
const searchDraft = ref('')
const search = ref('')
const total = ref(0)
const rows = ref([])
const capabilityRows = ref([])
const loading = ref(false)
const listError = ref('')
const saving = ref(false)
const approvalOpen = ref(false)
const approvalError = ref('')
const capabilityDetailsOpen = ref(false)
const selectedCapability = ref(null)
const releaseDetailsOpen = ref(false)
const selectedRelease = ref(null)
const capabilityFilter = ref('')
const runtimeFilter = ref('all')
const hosts = ref([])
const hostsLoading = ref(false)
const hostsError = ref('')
const emptyApproval = () => ({ engineID: undefined, digest: '', manifest: '', verified: false })
const approval = ref(emptyApproval())
const manifestDescriptor = computed(() => {
  try {
    const value = JSON.parse(approval.value.manifest)
    if (!value || typeof value !== 'object' || Array.isArray(value) || !value.descriptor || typeof value.descriptor !== 'object') return null
    return value.descriptor
  } catch {
    return null
  }
})
const manifestExtensions = computed(() => {
  const extensions = manifestDescriptor.value?.identification?.extensions
  return Array.isArray(extensions) ? extensions.join(', ') : '—'
})
const approvalReady = computed(() => approval.value.verified && Number.isSafeInteger(approval.value.engineID) &&
  approval.value.engineID > 0 && /^sha256:[0-9a-f]{64}$/.test(approval.value.digest) && !!approval.value.manifest.trim())
const capabilityKind = row => row?.management_kind || (row?.runtime_bound ? 'format_plugin' : 'builtin')
const builtinRows = computed(() => capabilityRows.value.filter(row => capabilityKind(row) === 'builtin'))
const systemCapabilityRows = computed(() => capabilityRows.value.filter(row => capabilityKind(row) === 'format_plugin' && (row?.origin || 'system') === 'system'))
const normalizedSearch = computed(() => search.value.trim().toLowerCase())
function matchesSearch(row) {
  if (!normalizedSearch.value) return true
  const values = [
    row?.format_id,
    row?.plugin_id,
    row?.release_version,
    row?.descriptor?.i18n_key,
    row?.descriptor?.format,
    ...(Array.isArray(row?.descriptor?.identification?.extensions) ? row.descriptor.identification.extensions : []),
    ...(Array.isArray(row?.extensions) ? row.extensions : []),
    ...(Array.isArray(row?.runtime_capabilities) ? row.runtime_capabilities : [])
  ]
  return values.some(value => String(value || '').toLowerCase().includes(normalizedSearch.value))
}
const builtinSearchRows = computed(() => builtinRows.value.filter(matchesSearch))
const systemSearchRows = computed(() => systemCapabilityRows.value.filter(matchesSearch))
const visibleTotal = computed(() => builtinSearchRows.value.length + systemSearchRows.value.length + total.value)
const runtimeAvailableCount = computed(() => systemCapabilityRows.value.filter(row => row.runtime_available).length)
const availableFormatCount = computed(() => builtinRows.value.length + runtimeAvailableCount.value)
const enabledCount = computed(() => rows.value.filter(row => row.selected && row.available).length)
const capabilityFilterOptions = computed(() => [...new Set(systemCapabilityRows.value.flatMap(row => Array.isArray(row.runtime_capabilities) ? row.runtime_capabilities : []))].sort())
const filteredCapabilityRows = computed(() => systemSearchRows.value.filter(row => {
  const matchesCapability = !capabilityFilter.value || (Array.isArray(row.runtime_capabilities) && row.runtime_capabilities.includes(capabilityFilter.value))
  const matchesRuntime = runtimeFilter.value === 'all' || (runtimeFilter.value === 'available' ? row.runtime_available : !row.runtime_available)
  return matchesCapability && matchesRuntime
}))
const hasCapabilityFilters = computed(() => !!capabilityFilter.value || runtimeFilter.value !== 'all')
const capabilityDetailsTitle = computed(() => selectedCapability.value
  ? t('system.formatPlugins.detailsTitle', { format: selectedCapability.value.format_id })
  : t('system.formatPlugins.details'))
const releaseDetailsTitle = computed(() => selectedRelease.value
  ? t('system.formatPlugins.releaseDetailsTitle', { format: selectedRelease.value.format_id })
  : t('system.formatPlugins.details'))

let read
let requestID = 0
function message(error) {
  return error?.response?.data?.error || t('system.formatPlugins.requestFailed')
}

async function loadList() {
  if (!scope.value) return
  const ticket = ++requestID
  read?.abort()
  const request = new AbortController()
  read = request
  loading.value = true
  listError.value = ''
  try {
    const params = { page: page.value, page_size: pageSize.value, ...(search.value ? { search: search.value } : {}) }
    const response = await (platform.value ? formatPluginsAPI.listReleases : formatPluginsAPI.listChoices)(params, request.signal)
    const capabilityResponse = await (platform.value
      ? formatPluginsAPI.listPlatformCapabilities(request.signal)
      : formatPluginsAPI.listTenantCapabilities(request.signal))
    if (request.signal.aborted || ticket !== requestID) return
    if (!response || !Array.isArray(response.data) || !Number.isInteger(response.total) || response.total < 0) throw new Error('invalid_response')
    if (!Array.isArray(capabilityResponse)) throw new Error('invalid_response')
    total.value = response.total
    capabilityRows.value = capabilityResponse
    const last = Math.max(1, Number.isInteger(response.total_pages) ? response.total_pages : Math.ceil(response.total / pageSize.value))
    if (page.value > last) page.value = last
    else rows.value = response.data
  } catch (error) {
    if (!request.signal.aborted && ticket === requestID) listError.value = message(error)
  } finally {
    if (!request.signal.aborted && ticket === requestID) loading.value = false
  }
}

watch(scope, () => {
  requestID++
  read?.abort()
  loading.value = false
  listError.value = ''
  approvalOpen.value = false
  rows.value = []
  capabilityRows.value = []
  total.value = 0
  searchDraft.value = ''
  search.value = ''
  activeTab.value = 'builtin'
  capabilityFilter.value = ''
  runtimeFilter.value = 'all'
  pageSize.value = 20
  if (page.value !== 1) page.value = 1
  else loadList()
}, { immediate: true })
watch([page, pageSize, search], loadList)
onBeforeUnmount(() => read?.abort())

function submitSearch() {
  const next = searchDraft.value.trim()
  if (next === search.value && page.value === 1) return loadList()
  search.value = next
  page.value = 1
}
function resetSearch() {
  searchDraft.value = ''
  if (!search.value && page.value === 1) return
  search.value = ''
  page.value = 1
}
function resetCapabilityFilters() {
  capabilityFilter.value = ''
  runtimeFilter.value = 'all'
}
function rowKey(row) {
  return [row.format_id, row.plugin_id, row.release_version, row.engine_id || ''].join('/')
}

function rowState(row) {
  if (platform.value) {
    if (!row.approved) return 'withdrawn'
    return row.runtime_available ? 'approved' : 'approvedUnavailable'
  }
  if (row.selected) return row.available ? 'enabled' : 'selectedUnavailable'
  return row.available ? 'available' : 'unavailable'
}
function rowAction(row) {
  if (platform.value) return 'withdraw'
  return row.selected ? 'pause' : 'start'
}
function runtimeState(status) {
  return t(`system.formatPlugins.runtimeStates.${status || 'unknown'}`)
}
function runtimeLabel(row) {
  return runtimeState(row.runtime_status)
}
function runtimeHostName(row) {
  const host = row.runtime_hosts?.[0]
  if (host?.engine_name) return `${host.engine_name}${host.engine_id ? ` (#${host.engine_id})` : ''}`
  if (row.engine_name) return `${row.engine_name}${row.engine_id ? ` (#${row.engine_id})` : ''}`
  return t('system.formatPlugins.noRuntimeHost')
}
function runtimeCapabilityLabel(value) {
  return t(`system.formatPlugins.runtimeCapabilities.${value}`, value)
}
function openCapabilityDetails(row) {
  selectedCapability.value = row
  capabilityDetailsOpen.value = true
}
function openReleaseDetails(row) {
  selectedRelease.value = row
  releaseDetailsOpen.value = true
}

async function confirmChange(row) {
  const targetScope = scope.value
  const action = rowAction(row)
  if (saving.value || !targetScope) return
  try {
    await ElMessageBox.confirm(t(`system.formatPlugins.confirm.${action}`, {
      plugin: row.plugin_id, version: row.release_version, format: row.format_id, host: row.engine_name
    }), t(`system.formatPlugins.${action}`), {
      confirmButtonText: t(`system.formatPlugins.${action}`),
      cancelButtonText: t('common.cancel'),
      type: 'warning'
    })
  } catch {
    return
  }
  if (scope.value !== targetScope || saving.value) return
  saving.value = true
  try {
    if (action === 'withdraw') await formatPluginsAPI.withdraw(row.plugin_id, row.release_version)
    else if (action === 'pause') await formatPluginsAPI.disable(row.format_id)
    else await formatPluginsAPI.enable(row.format_id, { engine_id: row.engine_id, plugin_id: row.plugin_id })
    if (targetScope === scope.value) {
      ElMessage.success(t('system.formatPlugins.saved'))
      await loadList()
    }
  } catch (error) {
    if (targetScope === scope.value) ElMessage.error(message(error))
  } finally {
    saving.value = false
  }
}

function openApproval() {
  approval.value = emptyApproval()
  approvalError.value = ''
  hosts.value = []
  hostsError.value = ''
  approvalOpen.value = true
  loadHosts()
}
async function loadHosts() {
  if (!platform.value) return
  hostsLoading.value = true
  try {
    const response = await formatPluginsAPI.listHosts()
    if (!Array.isArray(response)) throw new Error('invalid_response')
    hosts.value = response.filter(host => Number.isSafeInteger(host?.id) && host.id > 0 && typeof host.name === 'string')
  } catch (error) {
    hostsError.value = message(error)
  } finally {
    hostsLoading.value = false
  }
}
async function submitApproval() {
  const targetScope = scope.value
  if (!targetScope || !platform.value || !approvalReady.value || saving.value) return
  let manifest
  try {
    manifest = JSON.parse(approval.value.manifest)
    if (!manifest || typeof manifest !== 'object' || Array.isArray(manifest)) throw new SyntaxError()
  } catch {
    approvalError.value = t('system.formatPlugins.invalidManifest')
    return
  }
  approvalError.value = ''
  saving.value = true
  try {
    await formatPluginsAPI.approve({
      engine_id: approval.value.engineID, manifest_digest: approval.value.digest, manifest
    })
    if (targetScope === scope.value) {
      approvalOpen.value = false
      ElMessage.success(t('system.formatPlugins.saved'))
      await loadList()
    }
  } catch (error) {
    if (targetScope === scope.value) approvalError.value = message(error)
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.format-plugins {
  display: grid;
  gap: 18px;
  min-width: 0;
  max-width: 1480px;
  padding-bottom: 24px;
}
.format-plugins__header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  flex-wrap: wrap;
  gap: 20px;
  padding: 4px 0 2px;
}
.format-plugins__heading {
  display: grid;
  gap: 6px;
}
.format-plugins__eyebrow {
  color: var(--el-color-primary);
  font-size: 12px;
  font-weight: 600;
  letter-spacing: .04em;
  text-transform: uppercase;
}
.format-plugins__header h2 {
  margin: 0;
  color: var(--addp-text-primary);
  font-size: 28px;
  line-height: 1.2;
}
.format-plugins__heading p,
.format-plugins__section-header p {
  margin: 0;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  line-height: 1.6;
}
.format-plugins__actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.format-plugins__filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  background: var(--el-bg-color-overlay);
}
.format-plugins__search {
  width: min(380px, 100%);
}
.format-plugins__result-count {
  margin-left: auto;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.format-plugins__overview {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}
.format-plugins__stat-card {
  position: relative;
  display: grid;
  gap: 5px;
  overflow: hidden;
  min-height: 106px;
  padding: 16px 18px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
  background: var(--el-bg-color-overlay);
}
.format-plugins__stat-card::after {
  position: absolute;
  right: -22px;
  bottom: -28px;
  width: 92px;
  height: 92px;
  border-radius: 50%;
  background: currentColor;
  opacity: .08;
  content: '';
}
.format-plugins__stat-card--blue { color: var(--el-color-primary); }
.format-plugins__stat-card--green { color: var(--el-color-success); }
.format-plugins__stat-card--purple { color: #9b7df6; }
.format-plugins__stat-card--orange { color: var(--el-color-warning); }
.format-plugins__stat-label {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.format-plugins__stat-card strong {
  color: var(--addp-text-primary);
  font-size: 26px;
  line-height: 1;
}
.format-plugins__stat-card small {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.format-plugins__panel {
  display: grid;
  gap: 14px;
  min-width: 0;
  padding: 18px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
  background: var(--el-bg-color-overlay);
}
.format-plugins__tabs {
  min-width: 0;
}
.format-plugins__tabs :deep(.el-tabs__header) {
  margin: 0 0 12px;
}
.format-plugins__tabs :deep(.el-tabs__nav-wrap) {
  padding: 0 8px;
}
.format-plugins__tabs :deep(.el-tabs__item) {
  height: 44px;
  color: var(--el-text-color-secondary);
  font-size: 14px;
}
.format-plugins__tabs :deep(.el-tabs__item.is-active) {
  color: var(--el-color-primary);
  font-weight: 650;
}
.format-plugins__tab-label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
.format-plugins__builtin-table :deep(.el-table__cell) {
  padding: 9px 0;
}
.format-plugins__builtin-table :deep(.el-table__header-wrapper th) {
  background: var(--el-fill-color-light);
}
.format-plugins__section-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
}
.format-plugins__section-header h3 {
  margin: 0 0 4px;
  color: var(--addp-text-primary);
  font-size: 17px;
}
.format-plugins__capability-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 9px;
  background: var(--el-fill-color-lighter);
}
.format-plugins__capability-filter {
  width: 180px;
}
.format-plugins__capability-count {
  margin-left: auto;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.format-plugins__capability-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  min-height: 110px;
}
.format-plugins__capability-card {
  display: grid;
  gap: 11px;
  min-width: 0;
  padding: 14px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  background: var(--el-fill-color-lighter);
  transition: border-color .18s ease, transform .18s ease;
}
.format-plugins__capability-card:hover {
  border-color: var(--el-color-primary-light-5);
  transform: translateY(-1px);
}
.format-plugins__capability-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}
.format-plugins__capability-top > div {
  display: grid;
  gap: 4px;
  min-width: 0;
}
.format-plugins__capability-top code {
  color: var(--addp-text-primary);
  font-size: 15px;
  font-weight: 700;
}
.format-plugins__capability-top span {
  overflow: hidden;
  color: var(--el-text-color-secondary);
  font-size: 11px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.format-plugins__capability-label {
  color: var(--el-text-color-secondary);
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
}
.format-plugins__capability-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  min-height: 24px;
}
.format-plugins__capability-host {
  display: flex;
  align-items: center;
  gap: 7px;
  padding-top: 8px;
  border-top: 1px solid var(--el-border-color-lighter);
  color: var(--el-text-color-regular);
  font-size: 12px;
}
.format-plugins__details-button {
  justify-self: start;
  padding: 0;
  color: var(--el-color-primary);
  font-size: 12px;
}
.format-plugins__row-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  white-space: nowrap;
}
.format-plugins__detail-hero {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
.format-plugins__detail-hero code {
  color: var(--addp-text-primary);
  font-size: 19px;
  font-weight: 700;
}
.format-plugins__detail-hero p,
.format-plugins__detail-hint {
  margin: 6px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  line-height: 1.6;
}
.format-plugins__detail-hint {
  margin: 16px 0 20px;
}
.format-plugins__detail-section {
  display: grid;
  gap: 10px;
  margin-top: 20px;
}
.format-plugins__detail-section h4 {
  margin: 0;
  color: var(--addp-text-primary);
  font-size: 14px;
}
.format-plugins__detail-hosts {
  display: grid;
  gap: 8px;
}
.format-plugins__detail-host {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  background: var(--el-fill-color-lighter);
}
.format-plugins__detail-host > div {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.format-plugins__detail-host small {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.format-plugins__host-dot {
  width: 7px;
  height: 7px;
  flex: 0 0 7px;
  border-radius: 50%;
  background: var(--el-color-success);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--el-color-success) 16%, transparent);
}
.format-plugins__host-dot.is-offline {
  background: var(--el-color-warning);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--el-color-warning) 16%, transparent);
}
.format-plugins__plugin-cell {
  display: grid;
  gap: 2px;
}
.format-plugins__plugin-cell small,
.format-plugins__muted {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.format-plugins__release-table :deep(.el-table__cell) {
  padding: 11px 0;
}
.format-plugins__release-table :deep(.el-table__header-wrapper th) {
  background: var(--el-fill-color-light);
}
.format-plugins__pagination {
  justify-content: flex-end;
  margin-top: 2px;
}
.format-plugins__engine-select {
  width: min(560px, 100%);
}
.format-plugins__hint {
  margin-top: 6px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
@media (max-width: 1120px) {
  .format-plugins__overview { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .format-plugins__capability-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 680px) {
  .format-plugins__header { gap: 12px; }
  .format-plugins__header h2 { font-size: 24px; }
  .format-plugins__filters { align-items: stretch; }
  .format-plugins__search { width: 100%; }
  .format-plugins__result-count { width: 100%; margin-left: 0; }
  .format-plugins__capability-toolbar { align-items: stretch; }
  .format-plugins__capability-filter { width: 100%; }
  .format-plugins__capability-count { width: 100%; margin-left: 0; }
  .format-plugins__overview,
  .format-plugins__capability-grid { grid-template-columns: 1fr; }
  .format-plugins__panel { padding: 14px; }
  .format-plugins__section-header { align-items: flex-start; flex-direction: column; }
}
</style>

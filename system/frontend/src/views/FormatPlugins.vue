<template>
  <section v-if="scope" class="format-plugins">
    <header class="format-plugins__header">
      <div class="format-plugins__heading">
        <h2>{{ t('system.formatPlugins.title') }}</h2>
        <p>{{ t('system.formatPlugins.subtitle') }}</p>
      </div>
      <div class="format-plugins__actions">
        <el-button :loading="loading" :disabled="saving" @click="loadList">
          {{ t('system.module.refresh') }}
        </el-button>
        <el-button v-if="canRegister" :disabled="saving" @click="openRegistration">
          {{ t('system.formatPlugins.register') }}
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
        @clear="resetSearch"
        maxlength="128"
        class="format-plugins__search"
      />
      <el-button native-type="submit" type="primary">{{ t('common.search') }}</el-button>
      <el-button :disabled="!search && !searchDraft && !hasCapabilityFilters" @click="resetSearch">{{ t('common.reset') }}</el-button>
      <span class="format-plugins__result-count" role="status" aria-live="polite">
        {{ t('system.formatPlugins.unifiedSummary', { total: visibleTotal }) }}
      </span>
    </form>

    <el-alert v-if="listError" :title="listError" type="error" :closable="false" show-icon />

    <el-tabs v-model="activeTab" class="format-plugins__tabs">
      <el-tab-pane v-for="tab in tabs" :key="tab.name" :name="tab.name" lazy>
        <template #label>
          <span class="format-plugins__tab-label">
            {{ tab.title }}<span class="format-plugins__count">{{ tab.total }}</span>
          </span>
        </template>
        <section class="format-plugins__panel" :aria-label="tab.title">
          <div class="format-plugins__toolbar">
            <p>{{ tab.hint }}</p>
            <div v-if="tab.name === 'system'" class="format-plugins__filters-inline" role="group" :aria-label="t('system.formatPlugins.capabilityFilters')">
              <el-select v-model="capabilityFilter" size="small" clearable :aria-label="t('system.formatPlugins.capabilityFilter')" :placeholder="t('system.formatPlugins.capabilityFilter')" class="format-plugins__capability-filter">
                <el-option v-for="value in capabilityFilterOptions" :key="value" :label="runtimeCapabilityLabel(value)" :value="value" />
              </el-select>
              <el-select v-model="runtimeFilter" size="small" :aria-label="t('system.formatPlugins.runtimeFilter')" class="format-plugins__capability-filter">
                <el-option :label="t('system.formatPlugins.allRuntimeStates')" value="all" />
                <el-option :label="t('system.formatPlugins.states.runtimeReady')" value="available" />
                <el-option :label="t('system.formatPlugins.states.partial')" value="partial" />
                <el-option :label="t('system.formatPlugins.states.unavailable')" value="unavailable" />
              </el-select>
              <el-button v-if="hasCapabilityFilters" text size="small" @click="resetCapabilityFilters">{{ t('common.reset') }}</el-button>
              <span class="format-plugins__muted" role="status">
                {{ t('system.formatPlugins.capabilitySummary', { visible: tab.total, total: systemSearchRows.length }) }}
              </span>
            </div>
          </div>

          <el-table v-loading="loading" :data="tab.items" :row-key="rowKey" class="format-plugins__table" stripe>
            <el-table-column :label="t('system.formatPlugins.format')" min-width="176" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="format-plugins__identity">
                  <strong>{{ row.format_id }}</strong>
                  <small v-if="row.plugin_id || row.descriptor?.id" class="format-plugins__muted">
                    <span>{{ row.plugin_id || row.descriptor.id }}</span><span v-if="row.release_version"> · v{{ row.release_version }}</span>
                  </small>
                </div>
              </template>
            </el-table-column>
            <el-table-column :label="t('system.formatPlugins.extensions')" min-width="134" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="format-plugins__identity">
                  <span>{{ extensions(row) }}</span>
                  <small class="format-plugins__muted">{{ shapeLabel(row) }}</small>
                </div>
              </template>
            </el-table-column>
            <el-table-column :label="t('system.formatPlugins.capabilityScope')" align="center">
              <el-table-column
                v-for="key in operationKeys" :key="key" :label="t('system.formatPlugins.operations.' + key)"
                :min-width="key === 'metadata' ? 96 : 76" align="center" class-name="format-plugins__operation"
              >
                <template #default="{ row }">
                  <div class="format-plugins__method" :title="operationDescription(row, key)">
                    <span :class="{ 'format-plugins__muted': !hasMethod(row, key) }">{{ methodLabel(row, key) }}</span>
                    <small v-if="row.operations?.[key]?.runtime_required" :class="{ 'is-unavailable': !isReady(row, key) }">
                      {{ isReady(row, key) ? t('system.formatPlugins.operations.runtime') : operationStatus(row, key) }}
                    </small>
                  </div>
                </template>
              </el-table-column>
            </el-table-column>
            <el-table-column :label="t('system.formatPlugins.host')" min-width="148" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="format-plugins__identity">
                  <span>{{ runtimeHostName(row) }}</span>
                  <small v-if="tab.name === 'external'" class="format-plugins__muted">{{ runtimeLabel(row) }}</small>
                </div>
              </template>
            </el-table-column>
            <el-table-column :label="t('system.formatPlugins.state')" min-width="128" class-name="format-plugins__state">
              <template #default="{ row }">
                <el-tag :type="stateType(row)" size="small" effect="light">{{ t(`system.formatPlugins.states.${rowState(row)}`) }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="t('system.formatPlugins.actions')" width="150" fixed="right">
              <template #default="{ row }">
                <div class="format-plugins__row-actions">
                  <el-button link type="primary" @click="openDetails(row)">{{ t('system.formatPlugins.details') }}</el-button>
                  <el-button
                    v-if="tab.name === 'external' && (platform ? row.approved : row.selected || row.available)"
                    link :type="platform || row.selected ? 'danger' : 'primary'" :disabled="saving || loading"
                    @click="confirmChange(row)"
                  >{{ t(`system.formatPlugins.${rowAction(row)}`) }}</el-button>
                </div>
              </template>
            </el-table-column>
            <template #empty>
              <el-empty :description="search || (tab.name === 'system' && hasCapabilityFilters) ? t('system.formatPlugins.filteredEmpty') : t('system.formatPlugins.empty')" :image-size="64" />
            </template>
          </el-table>
          <el-pagination
            v-if="tab.total > 10"
            v-model:current-page="tab.pagination.page"
            v-model:page-size="tab.pagination.size"
            :page-sizes="[10, 20, 50, 100]" :total="tab.total"
            layout="total, sizes, prev, pager, next" class="format-plugins__pagination"
          />
        </section>
      </el-tab-pane>
    </el-tabs>

    <el-drawer v-model="detailsOpen" :title="detailsTitle" size="min(520px, calc(100vw - 24px))">
      <template v-if="selected">
        <div class="format-plugins__detail-hero">
          <strong>{{ selectedCategory }}</strong>
          <el-tag :type="stateType(selected)">{{ t(`system.formatPlugins.states.${rowState(selected)}`) }}</el-tag>
        </div>
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item :label="t('system.formatPlugins.format')">{{ selected.format_id }}</el-descriptions-item>
          <el-descriptions-item v-if="selected.kind === 'builtin' && selected.descriptor.id" :label="t('system.formatPlugins.descriptor')">{{ selected.descriptor.id }}</el-descriptions-item>
          <el-descriptions-item v-if="selected.plugin_id" :label="t('system.formatPlugins.plugin')">{{ selected.plugin_id }}</el-descriptions-item>
          <el-descriptions-item v-if="selected.release_version" :label="t('system.formatPlugins.version')">{{ selected.release_version }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.extensions')">{{ extensions(selected) }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.capabilityScope')">
            {{ shapeLabel(selected) }}
            <div v-if="selected.runtime_capabilities?.length" class="format-plugins__capability-tags">
              <el-tag v-for="value in selected.runtime_capabilities" :key="value" size="small" effect="plain">{{ runtimeCapabilityLabel(value) }}</el-tag>
            </div>
          </el-descriptions-item>
          <el-descriptions-item v-if="!selected.runtime_required || !selected.runtime_hosts?.length" :label="t('system.formatPlugins.host')">{{ runtimeHostName(selected) }}</el-descriptions-item>
          <el-descriptions-item v-if="selected.runtime_required" :label="t('system.formatPlugins.runtime')">{{ runtimeLabel(selected) }}</el-descriptions-item>
          <el-descriptions-item v-if="selected.kind === 'system'" :label="t('system.formatPlugins.externalTableOverride')">
            {{ selected.external_table_override ? t('system.formatPlugins.supported') : t('system.formatPlugins.notSupported') }}
          </el-descriptions-item>
        </el-descriptions>
        <section class="format-plugins__detail-section" :aria-label="t('system.formatPlugins.operations.title')">
          <h4>{{ t('system.formatPlugins.operations.title') }}</h4>
          <dl class="format-plugins__operations">
            <div v-for="key in operationKeys" :key="key">
              <dt>{{ t('system.formatPlugins.operations.' + key) }}</dt>
              <dd>
                <strong>{{ methodLabel(selected, key) }}</strong>
                <el-tag v-if="selected.operations?.[key]?.runtime_required" size="small" :type="isReady(selected, key) ? 'success' : 'warning'">
                  {{ operationStatus(selected, key) }}
                </el-tag>
                <span v-else-if="selected.runtime_required && hasMethod(selected, key)" class="format-plugins__muted">{{ t('system.formatPlugins.notRequired') }}</span>
                <template v-if="selected.operations?.[key]?.required_operators?.length">
                  <code class="format-plugins__operator-list">{{ selected.operations[key].required_operators.join(', ') }}</code>
                  <small v-for="check in selected.operations[key].hosts" :key="check.engine_id"
                    class="format-plugins__operator-check" :class="{ 'is-unavailable': check.status !== 'available' }">
                    {{ hostCheckLabel(selected, check) }}
                  </small>
                </template>
              </dd>
            </div>
          </dl>
          <p class="format-plugins__muted">{{ t('system.formatPlugins.operations.note') }}</p>
        </section>
        <section v-if="selected.runtime_required && selected.runtime_hosts?.length" class="format-plugins__detail-section">
          <h4>{{ t('system.formatPlugins.runtimeHosts') }}</h4>
          <div class="format-plugins__detail-hosts">
            <div v-for="host in selected.runtime_hosts" :key="host.engine_id" class="format-plugins__detail-host">
              <div>
                <strong>{{ host.engine_name }} (#{{ host.engine_id }})</strong>
                <small>{{ host.lifecycle_state || '—' }} · {{ host.connection_status || '—' }}</small>
              </div>
              <el-tag size="small" :type="host.available ? 'success' : 'warning'">{{ runtimeState(host.status) }}</el-tag>
            </div>
          </div>
        </section>
      </template>
    </el-drawer>

    <el-dialog v-if="canRegister" v-model="registrationOpen" :title="t('system.formatPlugins.register')" width="min(500px, calc(100vw - 24px))"
      :show-close="!saving" :close-on-click-modal="!saving" :close-on-press-escape="!saving">
      <el-form label-position="top" :disabled="saving" @submit.prevent="registerHost">
        <el-form-item :label="t('system.formatPlugins.runtimeName')" required>
          <el-input v-model.trim="registration.name" maxlength="255" />
        </el-form-item>
        <el-form-item :label="t('system.formatPlugins.origin')" required>
          <el-input v-model.trim="registration.origin" maxlength="512" placeholder="https://formats.example.org" />
          <div class="format-plugins__hint">{{ t('system.formatPlugins.discoveryHint') }}</div>
        </el-form-item>
        <el-alert v-if="registrationError" :title="registrationError" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="registrationOpen = false">{{ t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" :disabled="!registrationReady" @click="registerHost">{{ t('system.formatPlugins.discover') }}</el-button>
      </template>
    </el-dialog>

    <el-dialog v-if="platform" v-model="approvalOpen" :title="t('system.formatPlugins.approve')" width="min(640px, calc(100vw - 24px))"
      :show-close="!saving" :close-on-click-modal="!saving" :close-on-press-escape="!saving">
      <el-form label-position="top" :disabled="saving" @submit.prevent="submitApproval">
        <el-form-item :label="t('system.formatPlugins.engine')" required>
          <el-select v-model="approval.engineID" @change="selectHost" filterable :loading="hostsLoading" :placeholder="t('system.formatPlugins.selectEngine')" class="format-plugins__engine-select">
            <el-option v-for="host in hosts" :key="host.id" :label="`${host.name} (#${host.id}) · ${host.connection_status}`" :value="host.id" :disabled="host.connection_status !== 'online'" />
          </el-select>
          <div v-if="selectedHost?.origin" class="format-plugins__hint">{{ selectedHost.origin }}</div>
          <div v-if="!hostsLoading && !hosts.length" class="format-plugins__hint">
            {{ hostsError || t('system.formatPlugins.noHosts') }}
          </div>
        </el-form-item>
        <el-form-item v-if="approval.engineID" :label="t('system.formatPlugins.releases')" required>
          <el-select v-if="reported.length" v-model="approval.pluginID" @change="selectRelease" filterable class="format-plugins__engine-select">
            <el-option v-for="item in reported" :key="item.plugin_id" :value="item.plugin_id"
              :label="[item.manifest?.descriptor?.format, item.plugin_id, item.version].filter(Boolean).join(' · ')" />
          </el-select>
          <span v-else class="format-plugins__hint">{{ t('system.formatPlugins.noReleases') }}</span>
        </el-form-item>
        <el-form-item v-if="release" :label="t('system.formatPlugins.digest')" required>
          <el-input v-model.trim="approval.digest" maxlength="71" @input="approval.verified = false" />
          <div v-if="approval.digest && approval.digest !== release.manifest_digest" class="format-plugins__mismatch">{{ t('system.formatPlugins.digestMismatch') }}</div>
          <div v-else class="format-plugins__hint">{{ t('system.formatPlugins.digestHint') }}</div>
        </el-form-item>
        <el-form-item v-if="release && !release.manifest" :label="t('system.formatPlugins.manifest')" required>
          <el-input v-model="approval.manifest" type="textarea" :rows="5" maxlength="65536" show-word-limit @input="approval.verified = false" />
        </el-form-item>
        <el-descriptions v-if="manifestDescriptor" :title="t('system.formatPlugins.manifestPreview')" :column="2" border size="small">
          <el-descriptions-item :label="t('system.formatPlugins.preview.plugin')">{{ manifestDescriptor.id || '—' }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.preview.version')">{{ manifestDescriptor.version || '—' }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.preview.format')">{{ manifestDescriptor.format || '—' }}</el-descriptions-item>
          <el-descriptions-item :label="t('system.formatPlugins.preview.extensions')">{{ manifestExtensions }}</el-descriptions-item>
        </el-descriptions>
        <el-checkbox v-if="release" v-model="approval.verified">{{ t('system.formatPlugins.verified') }}</el-checkbox>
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
import { computed, reactive, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { allowsConsoleRoute } from '@common-ui'
import { useAuthStore } from '../store/auth'
import { formatPluginsAPI } from '../api/formatPlugins'

const { t, te } = useI18n()
const auth = useAuthStore()
const platform = computed(() => auth.contextType === 'platform')
const canManage = computed(() => allowsConsoleRoute('/system/format-plugins', auth.contextType, auth.permissions))
const scope = computed(() => {
  const context = auth.authContext
  if (!canManage.value || context?.principal?.type !== 'user' || context.delegation) return null
  return [auth.contextType, context.context?.tenant_id, context.principal.id].join('/')
})

const pagination = reactive({
  builtin: { page: 1, size: 20 },
  system: { page: 1, size: 20 },
  external: { page: 1, size: 20 }
})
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
const detailsOpen = ref(false)
const selected = ref(null)
const capabilityFilter = ref('')
const runtimeFilter = ref('all')
const hosts = ref([])
const hostsLoading = ref(false)
const hostsError = ref('')
const canRegister = computed(() => platform.value && auth.hasPermission('platform.engine_deployment.create'))
const registrationOpen = ref(false)
const registration = reactive({ name: '', origin: '' })
const registrationError = ref('')
const registrationReady = computed(() => registration.name && /^https:\/\/[^/@?#\s]+\/?$/.test(registration.origin))
const emptyApproval = () => ({ engineID: undefined, pluginID: undefined, digest: '', manifest: '', verified: false })
const approval = ref(emptyApproval())
const selectedHost = computed(() => hosts.value.find(item => item.id === approval.value.engineID))
const reported = computed(() => selectedHost.value?.releases || [])
const release = computed(() => reported.value.find(item => item.plugin_id === approval.value.pluginID))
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
  approval.value.engineID > 0 && selectedHost.value?.connection_status === 'online' &&
  release.value?.manifest_digest === approval.value.digest && /^sha256:[0-9a-f]{64}$/.test(approval.value.digest) && !!approval.value.manifest.trim())
const operationKeys = ['identify', 'metadata', 'read', 'preview', 'write']
function hasMethod(row, key) {
  const method = row.operations?.[key]?.method
  return !!method && !['undeclared', 'unsupported'].includes(method) && te('system.formatPlugins.methods.' + method)
}
function methodLabel(row, key) {
  const method = row.operations?.[key]?.method
  if (!method || !te('system.formatPlugins.methods.' + method)) return t('system.formatPlugins.methods.unknown')
  if (key === 'write' && method === 'rows') return t('system.formatPlugins.operations.writeRows')
  if (key === 'write' && method === 'child_rows') return t('system.formatPlugins.operations.writeLayer')
  return t('system.formatPlugins.methods.' + method)
}
function isReady(row, key) {
  return ['available', 'approved', 'enabled'].includes(row.operations?.[key]?.status)
}
function operationStatus(row, key) {
  return runtimeState(row.operations?.[key]?.status)
}
function hostCheckLabel(row, check) {
  const host = row.runtime_hosts.find(item => item.engine_id === check.engine_id)
  const issues = []
  if (check.missing_operators?.length) issues.push(runtimeState('missing_operators') + ' · ' + check.missing_operators.join(', '))
  if (check.workflow_only?.length) issues.push(runtimeState('workflow_only') + ' · ' + check.workflow_only.join(', '))
  return [host?.engine_name, '#' + check.engine_id, issues.join(' / ') || runtimeState(check.status)].filter(Boolean).join(' · ')
}
function operationDescription(row, key) {
  const label = methodLabel(row, key)
  if (!hasMethod(row, key)) return label
  const environment = row.operations[key].runtime_required
    ? [t('system.formatPlugins.operations.requiresRuntime'), operationStatus(row, key)].join(' · ')
    : t('system.formatPlugins.notRequired')
  return [label, environment, ...(row.operations[key].required_operators || [])].join(' · ')
}
function catalogRow(row, kind) {
  return {
    ...row,
    kind,
    plugin_id: kind === 'builtin' ? '' : row.descriptor.id,
    release_version: row.descriptor.version,
    extensions: row.descriptor.identification?.extensions,
    dataType: row.descriptor.data_type,
    layouts: row.descriptor.layouts
  }
}
const builtinRows = computed(() => capabilityRows.value.filter(row => row.management_kind === 'builtin').map(row => catalogRow(row, 'builtin')))
const systemCapabilityRows = computed(() => capabilityRows.value.filter(row => row.management_kind === 'format_plugin' && row.origin === 'system').map(row => catalogRow(row, 'system')))
const normalizedSearch = computed(() => search.value.trim().toLowerCase())
function matchesSearch(row) {
  if (!normalizedSearch.value) return true
  const values = [
    row.format_id, row.descriptor.id, row.release_version, row.dataType, shapeLabel(row),
    ...operationKeys.flatMap(key => row.operations?.[key]?.required_operators || []),
    ...(row.layouts || []), ...(row.extensions || []), ...(row.runtime_capabilities || []),
    ...(row.runtime_capabilities || []).map(runtimeCapabilityLabel)
  ]
  return values.some(value => String(value || '').toLowerCase().includes(normalizedSearch.value))
}
const builtinSearchRows = computed(() => builtinRows.value.filter(matchesSearch))
const systemSearchRows = computed(() => systemCapabilityRows.value.filter(matchesSearch))
const capabilityFilterOptions = computed(() => [...new Set(systemCapabilityRows.value.flatMap(row => Array.isArray(row.runtime_capabilities) ? row.runtime_capabilities : []))].sort())
const filteredCapabilityRows = computed(() => systemSearchRows.value.filter(row => {
  const matchesCapability = !capabilityFilter.value || (Array.isArray(row.runtime_capabilities) && row.runtime_capabilities.includes(capabilityFilter.value))
  const matchesRuntime = runtimeFilter.value === 'all' || runtimeFilter.value === systemStatus(row)
  return matchesCapability && matchesRuntime
}))
const hasCapabilityFilters = computed(() => !!capabilityFilter.value || runtimeFilter.value !== 'all')
function localTab(name, title, hint, items) {
  const { page, size } = pagination[name]
  return { name, title, hint, total: items.length, pagination: pagination[name], items: items.slice((page - 1) * size, page * size) }
}
const tabs = computed(() => [
  localTab('builtin', t('system.formatPlugins.builtinTitle'), t('system.formatPlugins.builtinHint'), builtinSearchRows.value),
  localTab('system', t('system.formatPlugins.systemPluginTitle'), t('system.formatPlugins.systemPluginHint', { online: systemSearchRows.value.filter(row => row.runtime_available).length }), filteredCapabilityRows.value),
  {
    name: 'external', title: t('system.formatPlugins.externalTitle'),
    hint: platform.value ? t('system.formatPlugins.externalHint')
      : t('system.formatPlugins.tenantHint', { enabled: rows.value.filter(row => row.selected && row.available).length }),
    total: total.value, pagination: pagination.external, items: rows.value
  }
])
const visibleTotal = computed(() => tabs.value.reduce((sum, tab) => sum + tab.total, 0))
const selectedCategory = computed(() => tabs.value.find(tab => tab.name === selected.value?.kind)?.title)
const detailsTitle = computed(() => selected.value ? t('system.formatPlugins.detailsTitle', { format: selected.value.format_id }) : '')
function extensions(row) {
  return row.extensions?.join(', ') || '—'
}
function shapeLabel(row) {
  const type = row.dataType && t(`system.formatPlugins.types.${row.dataType}`, row.dataType)
  const layouts = row.layouts?.map(layout => t(`system.formatPlugins.layoutNames.${layout}`, layout))
  return [type, layouts?.join(' / ')].filter(Boolean).join(' · ') || '—'
}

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
    const params = { page: pagination.external.page, page_size: pagination.external.size, ...(search.value ? { search: search.value } : {}) }
    const response = await (platform.value ? formatPluginsAPI.listReleases : formatPluginsAPI.listChoices)(params, request.signal)
    const capabilityResponse = await (platform.value
      ? formatPluginsAPI.listPlatformCapabilities(request.signal)
      : formatPluginsAPI.listTenantCapabilities(request.signal))
    if (request.signal.aborted || ticket !== requestID) return
    if (!response || !Array.isArray(response.data) || !Number.isInteger(response.total) || response.total < 0) throw new Error('invalid_response')
    if (!Array.isArray(capabilityResponse)) throw new Error('invalid_response')
    total.value = response.total
    capabilityRows.value = capabilityResponse
    const last = Math.max(1, Number.isInteger(response.total_pages) ? response.total_pages : Math.ceil(response.total / pagination.external.size))
    if (pagination.external.page > last) {
      pagination.external.page = last
      return
    }
    // Only validated addp.format.table/v1 declarations have operations.
    rows.value = response.data.map(row => ({
      ...row, kind: 'external', runtime_required: true,
      dataType: row.operations ? 'table' : undefined,
      layouts: row.operations ? ['single'] : [],
      runtime_capabilities: row.operations ? ['external_read'] : []
    }))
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
  registrationOpen.value = false
  hosts.value = []
  rows.value = []
  capabilityRows.value = []
  total.value = 0
  searchDraft.value = ''
  search.value = ''
  activeTab.value = 'builtin'
  capabilityFilter.value = ''
  runtimeFilter.value = 'all'
  detailsOpen.value = false
  selected.value = null
  for (const state of Object.values(pagination)) Object.assign(state, { page: 1, size: 20 })
})
watch([scope, () => pagination.external.page, () => pagination.external.size, search], loadList, { immediate: true })
watch([builtinSearchRows, filteredCapabilityRows], ([builtin, system]) => {
  for (const [name, items] of Object.entries({ builtin, system })) {
    const state = pagination[name]
    state.page = Math.min(state.page, Math.max(1, Math.ceil(items.length / state.size)))
  }
})
watch([capabilityFilter, runtimeFilter], () => { pagination.system.page = 1 })
watch(search, () => {
  pagination.builtin.page = 1
  pagination.system.page = 1
})
onBeforeUnmount(() => read?.abort())

function submitSearch() {
  const next = searchDraft.value.trim()
  if (next === search.value && pagination.external.page === 1) return loadList()
  search.value = next
  pagination.external.page = 1
}
function resetSearch() {
  searchDraft.value = ''
  resetCapabilityFilters()
  pagination.builtin.page = pagination.system.page = 1
  search.value = ''
  pagination.external.page = 1
}
function resetCapabilityFilters() {
  capabilityFilter.value = ''
  runtimeFilter.value = 'all'
}
function rowKey(row) {
  return [row.format_id, row.plugin_id, row.release_version, row.engine_id || ''].join('/')
}

function stateType(row) {
  const state = rowState(row)
  if (['approved', 'enabled', 'runtimeReady', 'available'].includes(state)) return 'success'
  if (['registered', 'withdrawn'].includes(state)) return 'info'
  return 'warning'
}
function systemStatus(row) {
  if (row.runtime_status === 'partial') return 'partial'
  return row.runtime_available ? 'available' : 'unavailable'
}
function rowState(row) {
  if (row.kind === 'builtin') return 'registered'
  if (row.kind === 'system') return row.runtime_available ? 'runtimeReady' : systemStatus(row)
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
  if (row.kind === 'builtin') return t('system.formatPlugins.notRequired')
  if (row.kind === 'system' && row.runtime_hosts?.length > 1) {
    return t('system.formatPlugins.hostCount', { count: row.runtime_hosts.length })
  }
  const host = row.runtime_hosts?.find(item => item.available) || row.runtime_hosts?.[0]
  if (host?.engine_name) return `${host.engine_name}${host.engine_id ? ` (#${host.engine_id})` : ''}`
  if (row.engine_name) return `${row.engine_name}${row.engine_id ? ` (#${row.engine_id})` : ''}`
  if (row.runtime_capabilities?.includes('model_3d_info')) return t('system.formatPlugins.missingModel3D')
  return t('system.formatPlugins.noRuntimeHost')
}
function runtimeCapabilityLabel(value) {
  return t(`system.formatPlugins.runtimeCapabilities.${value}`, value)
}
function openDetails(row) {
  selected.value = row
  detailsOpen.value = true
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

function openRegistration() {
  registration.name = ''
  registration.origin = ''
  registrationError.value = ''
  registrationOpen.value = true
}
async function registerHost() {
  const target = scope.value
  if (!target || !canRegister.value || !registrationReady.value || saving.value) return
  saving.value = true
  registrationError.value = ''
  try {
    await formatPluginsAPI.registerHost({ ...registration })
    if (target !== scope.value) return
    registrationOpen.value = false
    ElMessage.success(t('system.formatPlugins.registered'))
    openApproval()
  } catch (error) {
    if (target === scope.value) registrationError.value = error.response?.status === 400
      ? t('system.formatPlugins.discoveryFailed') : message(error)
  } finally {
    saving.value = false
  }
}
function selectHost(id) {
  approval.value = { ...emptyApproval(), engineID: id }
  approvalError.value = ''
  if (reported.value.length === 1) selectRelease(reported.value[0].plugin_id)
}
function selectRelease(id) {
  approval.value = { ...emptyApproval(), engineID: approval.value.engineID, pluginID: id }
  if (release.value?.manifest) approval.value.manifest = JSON.stringify(release.value.manifest)
  approvalError.value = ''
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
  const target = scope.value
  hostsLoading.value = true
  try {
    const response = await formatPluginsAPI.listHosts()
    if (target !== scope.value) return
    if (!Array.isArray(response)) throw new Error('invalid_response')
    hosts.value = response.filter(host => Number.isSafeInteger(host?.id) && host.id > 0 && typeof host.name === 'string')
  } catch (error) {
    if (target === scope.value) hostsError.value = message(error)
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
    if (manifest.protocol !== release.value.protocol || manifest.descriptor?.id !== release.value.plugin_id ||
        manifest.descriptor?.version !== release.value.version) {
      approvalError.value = t('system.formatPlugins.manifestMismatch')
      return
    }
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
      activeTab.value = 'external'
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
  grid-template-columns: minmax(0, 1fr);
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
.format-plugins__header h2 {
  margin: 0;
  color: var(--addp-text-primary);
  font-size: 28px;
  line-height: 1.2;
}
.format-plugins__heading p,
.format-plugins__toolbar p {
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
.format-plugins__tabs {
  min-width: 0;
  padding: 0 18px 18px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
  background: var(--el-bg-color-overlay);
}
.format-plugins__tabs :deep(.el-tabs__header) {
  margin: 0 0 12px;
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
.format-plugins__count {
  padding: 0 7px;
  border-radius: 10px;
  background: var(--el-fill-color);
  font-size: 12px;
  line-height: 20px;
  font-variant-numeric: tabular-nums;
}
.format-plugins__tabs :deep(.is-active) .format-plugins__count {
  background: var(--el-color-primary-light-9);
}
.format-plugins__panel {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
}
.format-plugins__toolbar,
.format-plugins__filters-inline {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-height: 26px;
}
.format-plugins__toolbar {
  justify-content: space-between;
}
.format-plugins__capability-filter {
  width: 155px;
}
.format-plugins__identity {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 2px;
  line-height: 20px;
}
.format-plugins__identity > strong,
.format-plugins__identity > span {
  overflow: hidden;
  text-overflow: ellipsis;
}
.format-plugins__identity small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.format-plugins__table :deep(.format-plugins__operation .cell) {
  padding: 0 4px;
  word-break: normal;
  overflow-wrap: anywhere;
}
.format-plugins__method {
  display: grid;
  justify-items: center;
  font-size: 13px;
  line-height: 20px;
}
.format-plugins__method small {
  color: var(--el-color-primary);
  font-size: 12px;
}
.format-plugins__operator-list,
.format-plugins__operator-check {
  flex-basis: 100%;
  overflow-wrap: anywhere;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
.format-plugins__operator-list {
  color: var(--el-text-color-regular);
}
.format-plugins__operator-check.is-unavailable,
.format-plugins__method small.is-unavailable {
  color: var(--el-color-warning);
}
.format-plugins__operations,
.format-plugins__detail-section p {
  margin: 0;
  line-height: 1.6;
}
.format-plugins__operations > div {
  display: grid;
  grid-template-columns: 30% minmax(0, 1fr);
  align-items: center;
  padding: 8px 0;
  border-bottom: 1px solid var(--el-border-color-lighter);
  font-size: 13px;
}
.format-plugins__operations dd {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px;
  margin: 0;
}
.format-plugins__capability-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  align-items: center;
}
.format-plugins__row-actions :deep(.el-button + .el-button),
.format-plugins__filters :deep(.el-button + .el-button),
.format-plugins__actions :deep(.el-button + .el-button) {
  margin-left: 0;
}
.format-plugins__table :deep(.format-plugins__state .el-tag) {
  height: auto;
  min-height: 20px;
  white-space: normal;
  line-height: 1.4;
}
.format-plugins__table :deep(.el-table__body td) {
  height: 61px;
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
  margin-bottom: 16px;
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
  overflow-wrap: anywhere;
}
.format-plugins__detail-host small {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.format-plugins__muted {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.format-plugins__table :deep(.el-table__cell) {
  padding: 9px 0;
}
.format-plugins__table :deep(.el-table__header-wrapper th) {
  background: var(--el-fill-color-light);
}
.format-plugins__pagination {
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 6px;
}
.format-plugins__engine-select {
  width: min(560px, 100%);
}
.format-plugins__mismatch {
  color: var(--el-color-danger);
  font-size: 13px;
}
.format-plugins__hint {
  margin-top: 6px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
@media (max-width: 680px) {
  .format-plugins__header { gap: 12px; }
  .format-plugins__header h2 { font-size: 24px; }
  .format-plugins__filters { align-items: stretch; }
  .format-plugins__search { width: 100%; }
  .format-plugins__result-count { width: 100%; margin-left: 0; }
  .format-plugins__tabs { padding: 0 10px 12px; }
  .format-plugins__filters-inline, .format-plugins__capability-filter { width: 100%; }
}
</style>

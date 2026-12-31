<template>
  <section v-if="scope" class="format-plugins">
    <header class="format-plugins__header">
      <h2>{{ t('system.formatPlugins.title') }}</h2>
      <div>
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
    </form>
    <div class="format-plugins__summary" role="status" aria-live="polite">
      {{ t('system.formatPlugins.summary', { total }) }}
    </div>
    <el-alert v-if="listError" :title="listError" type="error" :closable="false" show-icon />
    <section class="format-plugins__builtin" aria-labelledby="runtime-bound-formats-title">
      <div class="format-plugins__section-header">
        <h3 id="runtime-bound-formats-title">{{ t('system.formatPlugins.runtimeBoundTitle') }}</h3>
        <span class="format-plugins__runtime-detail">{{ t('system.formatPlugins.runtimeBoundHint') }}</span>
      </div>
      <el-table v-loading="loading" :data="capabilityRows" border stripe row-key="format_id">
        <el-table-column prop="format_id" :label="t('system.formatPlugins.format')" min-width="130" show-overflow-tooltip />
        <el-table-column :label="t('system.formatPlugins.runtimeCapabilities')" min-width="220" show-overflow-tooltip>
          <template #default="{ row }">
            {{ Array.isArray(row.runtime_capabilities) && row.runtime_capabilities.length
              ? row.runtime_capabilities.map(runtimeCapabilityLabel).join(', ') : '—' }}
          </template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.runtime')" min-width="240" show-overflow-tooltip>
          <template #default="{ row }">
            <div v-if="Array.isArray(row.runtime_hosts) && row.runtime_hosts.length">
              <div v-for="host in row.runtime_hosts" :key="`${row.format_id}-${host.engine_id}`" class="format-plugins__runtime-host">
                <span>{{ host.engine_name }} (#{{ host.engine_id }})</span>
                <el-tag size="small" :type="host.available ? 'success' : 'warning'">{{ runtimeState(host.status) }}</el-tag>
              </div>
            </div>
            <span v-else class="format-plugins__runtime-detail">{{ runtimeState(row.runtime_status) }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('system.formatPlugins.state')" min-width="150">
          <template #default="{ row }">
            <el-tag :type="row.runtime_available ? 'success' : 'warning'">
              {{ runtimeState(row.runtime_status) }}
            </el-tag>
          </template>
        </el-table-column>
        <template #empty><el-empty :description="t('system.formatPlugins.runtimeBoundEmpty')" :image-size="56" /></template>
      </el-table>
    </section>
    <el-table v-loading="loading" :data="rows" border stripe :row-key="rowKey">
      <el-table-column prop="format_id" :label="t('system.formatPlugins.format')" min-width="130" show-overflow-tooltip />
      <el-table-column prop="plugin_id" :label="t('system.formatPlugins.plugin')" min-width="190" show-overflow-tooltip />
      <el-table-column :label="t('system.formatPlugins.version')" min-width="96">
        <template #default="{ row }">{{ row.release_version || '—' }}</template>
      </el-table-column>
      <el-table-column :label="t('system.formatPlugins.extensions')" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">{{ Array.isArray(row.extensions) && row.extensions.length ? row.extensions.join(', ') : '—' }}</template>
      </el-table-column>
      <el-table-column v-if="platform" prop="manifest_digest" :label="t('system.formatPlugins.digest')" min-width="240" show-overflow-tooltip />
      <el-table-column v-else :label="t('system.formatPlugins.host')" min-width="170" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.engine_name || '—' }}<span v-if="row.engine_id"> (#{{ row.engine_id }})</span></div>
          <small class="format-plugins__runtime-detail">{{ runtimeLabel(row) }}</small>
        </template>
      </el-table-column>
      <el-table-column v-if="platform" :label="t('system.formatPlugins.runtime')" min-width="220" show-overflow-tooltip>
        <template #default="{ row }">
          <div v-if="Array.isArray(row.runtime_hosts) && row.runtime_hosts.length">
            <div v-for="host in row.runtime_hosts" :key="`${host.engine_id}-${host.engine_name}`" class="format-plugins__runtime-host">
              <span>{{ host.engine_name }} (#{{ host.engine_id }})</span>
              <el-tag size="small" :type="host.available ? 'success' : 'warning'">{{ runtimeState(host.status) }}</el-tag>
            </div>
          </div>
          <span v-else class="format-plugins__runtime-detail">{{ runtimeState(row.runtime_status) }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="t('system.formatPlugins.state')" min-width="145">
        <template #default="{ row }">
          <el-tag :type="platform ? (row.approved && row.runtime_available ? 'success' : 'info') : (row.selected && row.available ? 'success' : 'info')">
            {{ t(`system.formatPlugins.states.${rowState(row)}`) }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="t('system.formatPlugins.actions')" width="122">
        <template #default="{ row }">
          <el-button
            v-if="platform ? row.approved : row.selected || row.available"
            text
            :type="platform || row.selected ? 'danger' : 'primary'"
            :disabled="saving || loading"
            @click="confirmChange(row)"
          >
            {{ t(`system.formatPlugins.${rowAction(row)}`) }}
          </el-button>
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
function runtimeCapabilityLabel(value) {
  return t(`system.formatPlugins.runtimeCapabilities.${value}`, value)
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
  gap: 16px;
  min-width: 0;
}
.format-plugins__header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}
.format-plugins__header h2 {
  margin: 0;
  color: var(--addp-text-primary);
}
.format-plugins__filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.format-plugins__search {
  width: min(360px, 100%);
}
.format-plugins__engine-select {
  width: min(560px, 100%);
}
.format-plugins__hint {
  color: var(--el-text-color-secondary);
  font-size: 13px;
  margin-top: 6px;
}
.format-plugins__runtime-host {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 2px 0;
}
.format-plugins__runtime-detail {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.format-plugins__summary {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.format-plugins__builtin {
  display: grid;
  gap: 8px;
}
.format-plugins__section-header {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 10px;
}
.format-plugins__section-header h3 {
  margin: 0;
  color: var(--addp-text-primary);
  font-size: 16px;
}
.format-plugins__pagination {
  justify-content: flex-end;
  margin-top: 4px;
}
@media (max-width: 680px) {
  .format-plugins__filters {
    align-items: stretch;
  }
  .format-plugins__search {
    width: 100%;
  }
}
</style>

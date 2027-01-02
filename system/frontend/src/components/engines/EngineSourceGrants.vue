<template>
  <section class="source-grants" data-testid="engine-source-grants">
    <el-alert v-if="view === 'list'" type="info" :closable="false" :title="t(listMode === 'history' ? 'system.engine.sourceGrants.historyBoundary' : 'system.engine.sourceGrants.boundary')" />
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <StatusAnnouncer :message="success" />
    <el-alert v-if="success" type="success" :closable="false" :title="success" />
    <div v-if="view === 'create' && requirements.length && canCreate" class="grant-form" data-testid="source-grant-form">
      <h3>{{ t('system.engine.sourceGrants.create') }} · {{ requirements.length }}</h3>
      <el-alert v-if="formError" type="error" :closable="false" :title="formError" />
      <el-alert v-if="!canReadCandidates" type="warning" :closable="false" :title="t('system.engine.sourceGrants.candidatesRequired')" />
      <el-form label-position="top" @submit.prevent="create">
        <div :inert="saving || !!attempt || undefined">
          <el-form-item :label="t('system.engine.sourceGrants.action')" required>
            <template v-if="tableForm">
              <div class="table-choices" data-testid="table-grant-actions">
                <el-checkbox v-for="key in ['metadata_read','read','structure','write']" :key="key"
                  :model-value="choices.includes(key)" @change="toggleChoice(key, $event)">{{ t('system.engine.sourceGrants.table.' + key) }}</el-checkbox>
              </div>
              <p class="filter-hint">{{ t('system.engine.sourceGrants.table.writeHint') }}</p>
              <p v-if="hasParent && (choices.includes('structure') || choices.includes('write'))" class="filter-hint">{{ t('system.engine.sourceGrants.table.rangeHint') }}</p>
              <el-alert v-if="choices.includes('structure')" type="warning" :closable="false"
                :title="t('system.engine.sourceGrants.table.' + (hasParent ? 'scopeHint' : 'exactHint'))" />
            </template>
            <el-select v-else v-model="form.action" data-testid="source-grant-action" :placeholder="t('system.engine.sourceGrants.selectAction')">
              <el-option v-for="action in availableActions" :key="action" :value="action" :label="actionLabel(action)" :disabled="action === 'read' && metadataOnlyCount > 0" />
            </el-select>
            <p v-if="authorizationReady && metadataOnlyCount" class="filter-hint" role="status" data-testid="source-grant-read-limit">
              {{ metadataOnlyCount === requirements.length
                ? t('system.engine.sourceGrants.metadataOnlySelection')
                : t('system.engine.sourceGrants.mixedReadLimit', { count: metadataOnlyCount }) }}
            </p>
          </el-form-item>
          <el-form-item v-if="engine.engine_type === 'git' && form.action === 'read'" :label="t('system.engine.sourceGrants.versionScope')" required>
            <el-radio-group v-model="form.versionScope" data-testid="source-grant-version">
              <el-radio v-for="scope in ['current', 'history']" :key="scope" :value="scope">{{ t('system.engine.sourceGrants.version.' + scope) }}</el-radio>
            </el-radio-group>
          </el-form-item>
          <el-form-item :label="t('system.engine.sourceGrants.recipientType')" required>
            <el-select ref="recipientTypeSelect" v-model="form.recipientType" data-testid="source-grant-recipient-type" @change="loadCandidates"><el-option v-for="kind in form.action === 'create' ? ['user'] : ['user','department','project_group']" :key="kind" :value="kind" :label="t(`system.engine.sourceGrants.types.${kind}`)" /></el-select>
          </el-form-item>
          <el-form-item :label="t('system.engine.sourceGrants.recipient')" required>
            <TenantMemberSelect v-if="form.recipientType === 'user'" v-model="form.recipientID" :members="members" principal-type="user" active-only value-field="principal_id" stringify-value :loading="candidateLoading" :disabled="!canReadCandidates" :current-membership-id="auth.authContext?.context?.tenant_membership_id" />
            <el-select v-else data-testid="source-grant-recipient" v-model="form.recipientID" filterable clearable :loading="candidateLoading" :disabled="!canReadCandidates"><el-option v-for="item in candidates" :key="item.id" :value="item.id" :label="`${item.name} · ${item.id}`" /></el-select>
          </el-form-item>
          <el-form-item :label="t('system.engine.sourceGrants.expiry')" required><el-select v-model="form.expiryMode" data-testid="source-grant-expiry"><el-option v-for="mode in form.action === 'create' ? ['at_time'] : ['at_time','until_revoked']" :key="mode" :value="mode" :label="t(`system.engine.sourceGrants.${mode}`)" /></el-select></el-form-item>
          <el-form-item v-if="form.expiryMode === 'at_time'" :label="t('system.engine.sourceGrants.at_time')" required><el-date-picker v-model="form.expiresAt" type="datetime" /></el-form-item>
          <el-form-item :label="t('system.engine.sourceGrants.reason')" required><el-input v-model="form.reason" data-testid="source-grant-reason" type="textarea" maxlength="2000" show-word-limit /></el-form-item>
        </div>
      </el-form>
      <el-table v-if="outcomes.length" :data="outcomes" data-testid="source-grant-outcomes">
        <el-table-column :label="t('system.engine.dataAuthorization.target')"><template #default="{ row }">{{ row.targetLabel }}</template></el-table-column>
        <el-table-column :label="t('system.engine.sourceGrants.action')"><template #default="{ row }">{{ grantLabel(row) }}</template></el-table-column>
        <el-table-column :label="t('system.engine.sourceGrants.state')"><template #default="{ row }">{{ row.done ? t(row.recovered ? 'system.engine.sourceGrants.historyRecovered' : 'system.engine.sourceGrants.created') : row.terminal ? t('system.engine.sourceGrants.alreadyIssued') : row.error }}</template></el-table-column>
        <el-table-column :label="t('system.engine.sourceGrants.command')" prop="requestID" show-overflow-tooltip />
      </el-table>
      <div><el-button :disabled="saving" @click="closeGrant">{{ t('common.cancel') }}</el-button><el-button type="primary" data-testid="source-grant-confirm" :loading="saving" :disabled="!canCreate || !canReadCandidates || (!attempt && (!targetReady || (tableForm && !choices.length)))" @click="create">{{ t(attempt ? 'system.engine.sourceGrants.retry' : 'system.engine.sourceGrants.create') }}</el-button></div>
    </div>
    <template v-if="canRead">
      <template v-if="view === 'list'">
        <el-form class="grant-filters" label-position="top" data-testid="source-grant-filters" @submit.prevent="applyFilters">
          <el-form-item v-if="listMode === 'history'" class="record-state-filter" :label="t('system.engine.sourceGrants.state')">
            <el-select v-model="filterDraft.state" :placeholder="t('system.engine.sourceGrants.allStates')" data-testid="source-grant-state-filter" @change="applyFilters">
              <el-option value="" :label="t('system.engine.sourceGrants.allStates')" />
              <el-option v-for="value in ['active', 'revoked', 'expired']" :key="value" :value="value" :label="t(`system.engine.sourceGrants.recordStates.${value}`)" />
            </el-select>
          </el-form-item>
          <el-form-item :label="t('system.engine.dataAuthorization.target')">
            <ResourceTreeSelect ref="tableFilterInput" v-model="filterDraft.tableSearch" data-testid="source-grant-table-filter"
              :adapter="filterAdapter" :engine-id="engine.id" :selectable-filter="selectableFilter" :tree-disabled="revoking"
              :disabled="!authorizationReady" :scope-key="`${authorizationKey}:${view}:${listMode}:${canSelectScope}`" :maxlength="filterPath ? undefined : 200"
              :placeholder="t('system.engine.sourceGrants.tableSearch')" :tree-label="t('system.engine.sourceGrants.selectFromTree')"
              :title="t('system.engine.dataAuthorization.target')" :error-text="t('system.engine.sourceGrants.treeFilterFailed')"
              @input="scheduleFilters" @select="selectFilterTarget" />
            <span v-if="filterPath" class="filter-hint" data-testid="source-grant-exact-filter">{{ t('system.engine.sourceGrants.exactTableFilter') }}</span>
          </el-form-item>
          <el-form-item class="recipient-type-filter" :label="t('system.engine.sourceGrants.recipientType')">
            <el-select v-model="filterDraft.recipientType" data-testid="source-grant-type-filter" clearable :placeholder="t('system.engine.sourceGrants.allRecipientTypes')" @change="changeRecipientType">
              <el-option v-for="kind in Object.keys(recipientSources)" :key="kind" :value="kind" :label="t(`system.engine.sourceGrants.types.${kind}`)" />
            </el-select>
          </el-form-item>
          <el-form-item :label="t('system.engine.sourceGrants.recipient')">
            <TenantMemberSelect v-if="filterDraft.recipientType === 'user'" v-model="filterDraft.recipientID" data-testid="source-grant-recipient-filter" :members="filterMembers" principal-type="user" value-field="principal_id" stringify-value :disabled="!canReadFilterRecipients || filterRecipientStatus !== 'ready'" :loading="filterRecipientStatus === 'loading'" :placeholder="t('system.engine.sourceGrants.allAccounts')" :current-membership-id="auth.authContext?.context?.tenant_membership_id" @change="applyFilters" />
            <el-select v-else v-model="filterDraft.recipientID" data-testid="source-grant-recipient-filter" filterable clearable :disabled="!filterDraft.recipientType || !canReadFilterRecipients || filterRecipientStatus !== 'ready'" :loading="filterRecipientStatus === 'loading'" :placeholder="t(filterDraft.recipientType ? 'system.engine.sourceGrants.allRecipients' : 'system.engine.sourceGrants.selectRecipientType')" @change="applyFilters">
              <el-option v-for="item in filterOrganizations" :key="item.id" :value="String(item.id)" :label="[item.name, item.code].filter(Boolean).join(' · ')" />
            </el-select>
          </el-form-item>
        </el-form>
        <p class="filter-hint">{{ t(accountScope ? 'system.engine.sourceGrants.accountSourcesHint' : 'system.engine.sourceGrants.recipientFilterBoundary') }}</p>
        <el-alert v-if="filterDraft.recipientType && (!canReadFilterRecipients || filterRecipientStatus === 'failed')" type="warning" :closable="false" :title="t(`system.engine.sourceGrants.recipientNames.${canReadFilterRecipients ? 'failed' : 'forbidden'}`)" />
        <el-button v-if="canInspectWrites" data-testid="inspect-writes" :type="effective ? 'primary' : 'default'" @click="toggleInspection">{{ t('system.engine.sourceGrants.table.' + (effective ? 'back' : 'inspect')) }}</el-button>
        <el-alert v-if="effective" :closable="false" :type="error ? 'warning' : 'info'" data-testid="effective-result"
          :title="t('system.engine.sourceGrants.table.' + (error ? 'unknown' : loading ? 'checking' : rows.length ? 'verified' : 'empty'))" />
        <el-button :loading="loading" @click="load">{{ t('common.refresh') }}</el-button>
        <el-table :key="listProjection" ref="grantTable" :data="rows" v-loading="loading" data-testid="source-grant-list" :empty-text="t(effective && error ? 'system.engine.sourceGrants.table.unknown' : 'system.engine.sourceGrants.noMatchingSources')">
          <el-table-column v-if="accountScope" type="expand">
            <template #default="{ row: target }">
              <div class="source-details" data-testid="account-grant-sources">
                <p>{{ t('system.engine.sourceGrants.inspection.observedAt') }}：{{ formatTime(target.inspection.observed_at) }}</p>
                <h4>{{ t('system.engine.sourceGrants.source') }}</h4>
                <el-table :data="target.inspection.sources" :empty-text="t('system.engine.sourceGrants.inspection.noSources')">
                  <el-table-column :label="t('system.engine.dataAuthorization.target')" min-width="180"><template #default="{ row }">{{ approvalPathLabel(row.catalog_path) || engine.name }} · {{ scopeLabel(row) }}</template></el-table-column>
                  <el-table-column :label="t('system.engine.sourceGrants.action')" min-width="180"><template #default="{ row }">{{ grantLabel(row) }}</template></el-table-column>
                  <el-table-column :label="t('system.engine.sourceGrants.source')" min-width="220"><template #default="{ row }"><EngineGrantRecipient :type="row.recipient_type" :id="row.recipient_id" v-bind="recipientPresentation(row)" /></template></el-table-column>
                  <!-- Element Plus probes column slots with an empty row and $index -1. -->
                  <el-table-column :label="t('system.engine.dataAuthorization.mode')" min-width="150"><template #default="{ row, $index }"><span v-if="$index >= 0">{{ t(`system.engine.dataAuthorization.modes.${row.approval_mode}`) }}</span></template></el-table-column>
                  <el-table-column :label="t('system.engine.sourceGrants.expiry')" min-width="180"><template #default="{ row }">{{ expiryLabel(row) }}</template></el-table-column>
                  <el-table-column :label="t('system.engine.sourceGrants.sourceCount')" prop="grant_count" min-width="100" />
                  <el-table-column v-if="canRevoke" width="100" fixed="right"><template #default="{ row }"><el-button data-testid="source-grant-revoke" link type="danger" @click="openRevoke(row)">{{ t('system.engine.sourceGrants.revokeSource') }}</el-button></template></el-table-column>
                </el-table>

              </div>
            </template>
          </el-table-column>
          <el-table-column :label="t('system.engine.sourceGrants.action')" min-width="180"><template #default="{ row }">{{ grantLabel(row) }}</template></el-table-column>
          <el-table-column :label="t('system.engine.dataAuthorization.target')" min-width="180"><template #default="{ row }">{{ approvalPathLabel(row.catalog_path) || engine.name }} · {{ scopeLabel(row) }}</template></el-table-column>
          <el-table-column :label="t('system.engine.sourceGrants.recipient')" min-width="220"><template #default="{ row }"><EngineGrantRecipient :type="row.recipient_type" :id="row.recipient_id" v-bind="recipientPresentation(row)" /></template></el-table-column>
          <el-table-column v-if="accountScope" :label="t('system.engine.sourceGrants.source')" min-width="140"><template #default="{ row }"><el-button data-testid="account-grant-expand" link type="primary" @click="grantTable?.toggleRowExpansion(row)">{{ t('system.engine.sourceGrants.viewSources', { count: row.inspection.sources.length }) }}</el-button></template></el-table-column>
          <el-table-column v-if="!accountScope" :label="t('system.engine.dataAuthorization.mode')" min-width="150"><template #default="{ row }">{{ row.approval_mode ? t(`system.engine.dataAuthorization.modes.${row.approval_mode}`) : '—' }}</template></el-table-column>
          <el-table-column v-if="!accountScope" :label="t('system.engine.sourceGrants.expiry')" min-width="180"><template #default="{ row }">{{ expiryLabel(row) }}</template></el-table-column>
          <el-table-column :label="t(accountScope ? 'system.engine.sourceGrants.ruleStatus' : 'system.engine.sourceGrants.state')" min-width="220"><template #default="{ row }"><span v-if="accountScope" data-testid="account-grant-status">{{ t(`system.engine.sourceGrants.inspection.reasons.${row.inspection.reason}`) }}</span><span v-else>{{ t(`system.engine.sourceGrants.states.${state(row)}`) }}</span></template></el-table-column>
          <el-table-column v-if="listMode === 'current' && !accountScope" :label="t('system.engine.sourceGrants.sourceCount')" min-width="120"><template #default="{ row }">{{ row.grant_count }}</template></el-table-column>
          <el-table-column v-if="listMode === 'history'" :label="t('system.engine.sourceGrants.command')" prop="request_id" min-width="220" show-overflow-tooltip />
          <el-table-column v-if="canRevoke && listMode === 'current' && !accountScope" width="100" fixed="right"><template #default="{ row }"><el-button data-testid="source-grant-revoke" link type="danger" @click="openRevoke(row)">{{ t('system.engine.sourceGrants.revoke') }}</el-button></template></el-table-column>

        </el-table>
        <el-pagination layout="prev, pager, next, total" :total="total" :page-size="20" :current-page="page" @current-change="changePage" />
      </template>
    </template>
    <el-alert v-else-if="view !== 'create'" type="info" :closable="false" :title="t('system.engine.sourceGrants.readRequired')" />
    <el-dialog v-if="authorizationReady" v-model="revokeVisible" class="addp-dialog" append-to-body width="min(600px, calc(100vw - 24px))" :title="t('system.engine.sourceGrants.revoke')" :close-on-click-modal="!revoking" :close-on-press-escape="!revoking" :show-close="!revoking" @open-auto-focus="revokeCancel?.$el?.focus()">
      <p>{{ approvalPathLabel(revokeRow?.catalog_path) || engine.name }} · {{ scopeLabel(revokeRow) }}</p>
      <EngineGrantRecipient v-if="revokeRow" :type="revokeRow.recipient_type" :id="revokeRow.recipient_id" v-bind="recipientPresentation(revokeRow)" />
      <el-alert type="warning" :closable="false" :title="t('system.engine.sourceGrants.revokeBoundary')" />
      <el-alert v-if="revokeRow && revokeRow.recipient_type !== 'user'" type="warning" :closable="false" :title="t('system.engine.sourceGrants.revokeOrganizationBoundary')" />
      <p>{{ grantLabel(revokeRow) }}</p>
      <p v-if="remainingSources" data-testid="remaining-write-sources">{{ t('system.engine.sourceGrants.table.remaining', { count: remainingSources }) }}</p>
      <p>{{ t('system.engine.sourceGrants.revokeCount', { count: revokeRow?.grant_count }) }}</p>
      <el-alert v-if="revokeError" type="error" :closable="false" :title="revokeError" />
      <el-form label-position="top"><el-form-item :label="t('system.engine.sourceGrants.reason')" required><el-input v-model="revokeReason" data-testid="source-grant-revoke-reason" type="textarea" maxlength="2000" :disabled="revoking" /></el-form-item></el-form>
      <template #footer><el-button ref="revokeCancel" :disabled="revoking" @click="revokeVisible = false">{{ t('common.cancel') }}</el-button><el-button type="danger" data-testid="source-grant-revoke-confirm" :loading="revoking" :disabled="!canRevoke" @click="revoke">{{ t('system.engine.sourceGrants.revoke') }}</el-button></template>
    </el-dialog>

  </section>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { ResourceTreeSelect, StatusAnnouncer, serializeEngineCatalogTarget } from '@common-ui'
import { enginesAPI } from '../../api/engines'
import { iamAPI } from '../../api/iam'
import { useAuthStore } from '../../store/auth'
import { approvalPathLabel, approvalTargetsEqual, approvalTargetFromSelection, isApprovalTarget, isApprovalNode } from '../../utils/engineApprovalCatalog'
import { captureIndependentGrant, independentGrantBinding, supportsDirectoryCreate, tableGrantActions } from '../../utils/independentGrant'
import { readNativeApprovalFacts } from '@common-ui'
import TenantMemberSelect from '../iam/TenantMemberSelect.vue'
import EngineGrantRecipient from './EngineGrantRecipient.vue'

const props = defineProps({ engine: { type: Object, required: true }, authorizationKey: { type: String, required: true }, authorizationReady: Boolean, targetReady: Boolean, view: { type: String, required: true, validator: value => ['list', 'create'].includes(value) }, listMode: { type: String, required: true, validator: value => ['current', 'history'].includes(value) }, requirements: { type: Array, default: () => [] }, catalogAdapter: { type: Object, default: null }, scopeAdapter: { type: Object, default: null } })
const recipientTypeSelect = ref(null), revokeCancel = ref(null), grantTable = ref(null)
const emit = defineEmits(['close', 'busy', 'issued']), auth = useAuthStore(), { t, locale } = useI18n()
const canCreate = computed(() => auth.hasPermission('system.engine_access_grant.create'))
const canRead = computed(() => auth.hasPermission('system.engine_access_grant.read'))
const canRevoke = computed(() => auth.hasPermission('system.engine_access_grant.revoke'))
const scopeLabel = row => t(`system.engine.sourceGrants.scopeKinds.${typeof row?.node_recursive === 'boolean' ? row.node_recursive ? 'recursive' : 'direct' : 'item'}`)
const recipientSources = {
  user: { permission: 'iam.tenant_membership.read', api: iamAPI.memberships, id: 'principal_id' },
  department: { permission: 'iam.department.read', api: iamAPI.departments, id: 'id' },
  project_group: { permission: 'iam.project_group.read', api: iamAPI.projectGroups, id: 'id' }
}
const form = reactive({ versionScope: 'current', action: '', recipientType: 'user', recipientID: '', expiryMode: '', expiresAt: null, reason: '' })
const canReadCandidates = computed(() => auth.hasPermission(recipientSources[form.recipientType]?.permission))
const rows = ref([]), total = ref(0), page = ref(1), loading = ref(false), error = ref(''), success = ref('')
const listMode = computed(() => props.listMode)
const accountScope = computed(() => listMode.value === 'current' && appliedFilters.value.recipient_type === 'user' && !!appliedFilters.value.recipient_id)
// Different projections have different row contracts and columns. Do not reuse
// Element Plus's previous row store when switching to account source details.
const listProjection = computed(() => listMode.value === 'history' ? 'history' : accountScope.value ? 'account' : 'relations')
const filterDraft = reactive({ tableSearch: '', recipientType: '', recipientID: '', state: '' })
const filterPath = ref(null)
let filterSelectionSequence = 0
const tableFilterInput = ref(null)
const appliedFilters = ref({})
const filterMembers = ref([])
const recipientNames = ref({})
const canReadFilterRecipients = computed(() => auth.hasPermission(recipientSources[filterDraft.recipientType]?.permission))
const filterRecipientStatus = computed(() => recipientNames.value[filterDraft.recipientType]?.status)
const filterOrganizations = computed(() => filterDraft.recipientType === 'user' ? [] : Object.values(recipientNames.value[filterDraft.recipientType]?.items || {}))
const candidates = ref([]), members = ref([]), candidateLoading = ref(false), formError = ref(''), saving = ref(false), attempt = ref(null)
const outcomes = ref([])
const revokeVisible = ref(false), revokeRow = ref(null), revokeReason = ref(''), revokeError = ref(''), revoking = ref(false)
let generation = 0, readSequence = 0, candidateSequence = 0
let filterTimer = null
const message = e => e?.response?.data?.error || t('system.engine.sourceGrants.failed')
const formatTime = value => new Date(value).toLocaleString(locale.value)
const metadataOnlyCount = computed(() => props.requirements.filter(row => row.metadata_only).length)
const sqlEngine = computed(() => ['postgresql', 'mysql'].includes(props.engine.engine_type))
const canSelectScope = computed(() => sqlEngine.value && accountScope.value)
const filterAdapter = computed(() => canSelectScope.value ? props.scopeAdapter : props.catalogAdapter)
const selectableFilter = node => isApprovalTarget(node) || (canSelectScope.value && isApprovalNode(node))
const canApprove = computed(() => auth.hasPermission('system.engine_access_grant.approve'))
const tableForm = computed(() => canApprove.value && props.requirements.length > 0 &&
  props.requirements.every(row => tableGrantActions(props.engine.engine_type, row, ['write']).length))
const choices = ref([])
const hasParent = computed(() => props.requirements.some(row => typeof row.node_recursive === 'boolean'))
function toggleChoice(key, checked) {
  choices.value = choices.value.filter(k => k !== key && !(checked && ['read','metadata_read'].includes(key) && ['read','metadata_read'].includes(k)))
  if (checked) choices.value.push(key)
}
const effective = computed(() => !!appliedFilters.value.effective_write)
const canInspectWrites = computed(() => sqlEngine.value && accountScope.value && !!filterPath.value && !!appliedFilters.value.catalog_path)
function toggleInspection() {
  if (!canInspectWrites.value) return
  const next = !effective.value
  captureFilters()
  if (next) appliedFilters.value.effective_write = true
  load()
}
const availableActions = computed(() => props.requirements.length && props.requirements.every(row => supportsDirectoryCreate(props.engine.engine_type, row))
  ? ['metadata_read', 'read', 'create'] : ['metadata_read', 'read'])
watch(() => form.action, action => {
  form.versionScope = 'current'
  if (action !== 'create') return
  if (form.recipientType !== 'user') {
    form.recipientType = 'user'
    loadCandidates()
  }
  form.expiryMode = 'at_time'
})
const actionLabel = action => {
  const key = action === 'create' && ['postgresql', 'mysql'].includes(props.engine.engine_type) ? 'createTable' : action
  return ['metadata_read', 'read', 'create', 'createTable', 'insert', 'update', 'delete', 'overwrite', 'alter_schema', 'drop'].includes(key)
    ? t(`system.engine.sourceGrants.actions.${key}`) : '—'
}
const grantLabel = row => {
  const label = actionLabel(row?.action)
  if (props.engine.engine_type !== 'git' || row?.action !== 'read') return label
  return label + ' · ' + t('system.engine.sourceGrants.version.' + (row.version_scope || row.versionScope || 'current'))
}
const expiryLabel = row => row.expiry_mode === 'until_revoked' ? t('system.engine.sourceGrants.until_revoked') : row.expires_at ? formatTime(row.expires_at) : '—'
const state = row => row.revocation ? 'revoked' : row.expires_at && new Date(row.expires_at).getTime() <= Date.now() ? 'expired' : 'issued'
function recipientPresentation(row, cache = recipientNames.value) {
  const names = cache[row.recipient_type]
  const identity = names?.items?.[String(row.recipient_id)]
  return { identity, status: identity ? 'ready' : names?.status === 'ready' ? 'unavailable' : names?.status || 'loading' }
}
async function fetchRecipientNames(kind) {
  const source = recipientSources[kind]
  if (!source || !auth.hasPermission(source.permission)) return { status: 'forbidden' }
  try {
    const items = await source.api.listAll(kind === 'user' ? { principal_type: 'user' } : {})
    return { status: 'ready', items: Object.fromEntries(items.map(item => [String(item[source.id]), item])), members: items }
  } catch { return { status: 'failed' } }
}
async function loadRecipientNames(epoch, seq) {
  const kinds = Object.keys(recipientSources)
  await Promise.all(kinds.map(async kind => {
    const source = recipientSources[kind]
    if (!source) return
    recipientNames.value[kind] = { status: auth.hasPermission(source.permission) ? 'loading' : 'forbidden' }
    if (!auth.hasPermission(source.permission)) return
    // Include inactive history identities; eligibility belongs to the grant form.
    const names = await fetchRecipientNames(kind)
    if (epoch !== generation || seq !== readSequence) return
    recipientNames.value[kind] = names
    if (kind === 'user' && names.status === 'ready') filterMembers.value = names.members
  }))
}
function validAccountObservation(row) {
  const observation = row.inspection
  return observation?.account_id === appliedFilters.value.recipient_id && approvalTargetsEqual(observation.catalog_path, row.catalog_path) && Array.isArray(observation.sources) &&
    ['grant', 'no_grant', 'source_unavailable', 'target_unavailable', 'write_unverified'].includes(observation.reason) &&
    observation.rule_covered === (observation.reason === 'grant') && Number.isFinite(new Date(observation.observed_at).getTime())
}
async function load() {
  if (!props.authorizationReady) return
  if (props.view === 'create') return
  if (filterTimer !== null) captureFilters()
  if (!canRead.value) return
  const epoch = generation, seq = ++readSequence
  // Preserve total while loading: resetting it makes Element Plus clamp page 2
  // to page 1 and issue a competing request before the response arrives.
  loading.value = true; error.value = ''; rows.value = []; recipientNames.value = {}
  try {
    const list = listMode.value === 'history' ? enginesAPI.listSourceGrantHistory : enginesAPI.listSourceGrants
    const result = await list(props.engine.id, { page: page.value, page_size: 20, ...appliedFilters.value })
    if (epoch !== generation || seq !== readSequence) return
    if (!Array.isArray(result?.data) || !Number.isSafeInteger(result.total) || result.total < 0) throw new Error('invalidHistory')
    if (effective.value && result.data.some(row => !tableGrantActions(props.engine.engine_type, row, ['structure', 'write']).includes(row.action) ||
      !approvalTargetsEqual(row.catalog_path, filterPath.value) ||
      row.inspection?.reason !== 'grant' || !row.inspection.sources?.length || row.inspection.sources.some(source => source.action !== row.action))) throw new Error('invalidInspection')
    if (accountScope.value && result.data.some(row => !validAccountObservation(row))) throw new Error('invalidInspection')
    rows.value = result.data; total.value = result.total
    await loadRecipientNames(epoch, seq)
  } catch (e) { if (epoch === generation && seq === readSequence) error.value = message(e) }
  finally { if (epoch === generation && seq === readSequence) loading.value = false }
}
function changePage(value) { if (filterTimer !== null) return applyFilters(); if (value === page.value) return; page.value = value; load() }
function cancelFilterTimer() { clearTimeout(filterTimer); filterTimer = null }
function captureFilters() {
  cancelFilterTimer()
  const tableSearch = filterDraft.tableSearch.trim()
  appliedFilters.value = { ...(filterPath.value ? { catalog_path: serializeEngineCatalogTarget(filterPath.value) } : tableSearch ? { table_search: tableSearch } : {}),
    ...(listMode.value === 'history' && filterDraft.state ? { state: filterDraft.state } : {}),
    ...(filterDraft.recipientType ? { recipient_type: filterDraft.recipientType, ...(filterDraft.recipientID ? { recipient_id: filterDraft.recipientID } : {}) } : {}) }
  page.value = 1
}
function applyFilters() { captureFilters(); load() }
function changeRecipientType() { filterDraft.recipientID = ''; applyFilters() }
function scheduleFilters() {
  filterSelectionSequence++
  filterPath.value = null
  cancelFilterTimer()
  // Invalidate in-flight results as soon as input changes, before the debounce.
  readSequence++; rows.value = []; error.value = ''
  if (!filterDraft.tableSearch.trim()) return applyFilters()
  loading.value = true
  filterTimer = setTimeout(applyFilters, 300)
}
function fitsCatalogFilter(path) {
  return new TextEncoder().encode(serializeEngineCatalogTarget(path)).length <= 4096
}
async function selectFilterTarget(selection) {
  if (!selection) return
  const epoch = generation, seq = ++filterSelectionSequence
  try {
    const node = selection.raw?.node
    const resolved = canSelectScope.value && isApprovalNode(node) ? await filterAdapter.value.resolveTarget(node)
      : await approvalTargetFromSelection(selection, props.engine.id, filterAdapter.value)
    const path = { ...resolved, engine_id: String(resolved.engine_id) }
    if (path.engine_id !== String(props.engine.id)) throw new Error('invalidCatalogTarget')
    if (epoch !== generation || seq !== filterSelectionSequence) return
    if (!fitsCatalogFilter(path)) throw new Error('invalidCatalogTarget')
    filterPath.value = path; filterDraft.tableSearch = approvalPathLabel(path) || props.engine.name
    applyFilters()
    nextTick(() => tableFilterInput.value?.focus())
  } catch { if (epoch === generation && seq === filterSelectionSequence) error.value = t('system.engine.sourceGrants.treeFilterFailed') }
}
async function loadCandidates({ preserveSelection = false } = {}) {
  const epoch = generation, seq = ++candidateSequence, kind = form.recipientType
  const selectedID = preserveSelection ? form.recipientID : ''
  candidates.value = []; members.value = []; if (!preserveSelection) form.recipientID = ''; candidateLoading.value = false; formError.value = ''
  if (!props.authorizationReady) return
  if (!props.requirements.length || !canCreate.value || !canReadCandidates.value) return
  candidateLoading.value = true
  try {
    const result = await recipientSources[kind].api.listAll({ status: 'active', ...(kind === 'user' ? { principal_type: 'user' } : {}) })
    if (epoch !== generation || seq !== candidateSequence) return
    if (kind === 'user') {
      members.value = result.filter(item => item.principal_type === 'user' && item.status === 'active' && item.principal_status === 'active' && !item.ended_at && (!item.expires_at || new Date(item.expires_at).getTime() > Date.now()))
      candidates.value = members.value.map(item => ({ id: String(item.principal_id), name: item.display_name || item.username || String(item.principal_id) }))
    } else candidates.value = result.filter(item => item.status === 'active').map(item => ({ id: String(item.id), name: item.name }))
    if (preserveSelection) form.recipientID = candidates.value.some(item => item.id === selectedID) ? selectedID : ''
  } catch (e) { if (epoch === generation && seq === candidateSequence) formError.value = message(e) }
  finally { if (epoch === generation && seq === candidateSequence) candidateLoading.value = false }
}
function closeGrant() {
  if (saving.value) return
  attempt.value = null; emit('busy', false); emit('close')
}
async function create() {
  if (!props.authorizationReady || saving.value || !canCreate.value || !props.requirements.length || !canReadCandidates.value || (!attempt.value && !props.targetReady)) return
  const epoch = generation
  saving.value = true; formError.value = ''; success.value = ''
  try {
    const recovering = !!attempt.value
    const captured = attempt.value || (await Promise.all(props.requirements.map(async requirement => {
      const node = typeof requirement.node_recursive === 'boolean'
      const observed = node ? null : await readNativeApprovalFacts(requirement.catalog_path, enginesAPI.getAuthorizationFacts)
      if (!node && observed.state !== 'complete') throw new Error('invalidDataItemBoundary')
      const type = props.engine.engine_type
      const writes = tableForm.value ? tableGrantActions(type, requirement, choices.value) : []
      const reads = tableForm.value ? choices.value.filter(k => k === 'read' || k === 'metadata_read') : [form.action]
      if (!writes.length && !reads.length) throw new Error('invalidGrant')
      return [...reads, ...writes].map(action => {
        const binding = node ? null : independentGrantBinding(observed, type, action)
        const target = { ...requirement, binding, engine_type: type }
        if (node && writes.includes(action)) target.node_recursive = true
        return captureIndependentGrant(props.engine.id, target, { ...form, action }, candidates.value)
      })
    }))).flat()
    if (epoch !== generation || !props.authorizationReady || !canCreate.value) return
    const first = captured[0]
    const composition = captured.filter(command => command.compositionPaths.length).map(command =>
      t('system.engine.sourceGrants.confirmComposition', { target: command.targetLabel, files: command.compositionPaths.join('；') })).join('\n')
    const nodeScopes = [...new Set(captured.filter(command => typeof command.nodeRecursive === 'boolean').map(command =>
      t('system.engine.sourceGrants.confirmNode', { target: command.targetLabel, recursion: t(`system.engine.sourceGrants.scopeKinds.${command.nodeRecursive ? 'recursive' : 'direct'}`) })))].join('\n')
    const whole = captured.filter(command => command.wholeScope).map(command => t('system.engine.sourceGrants.confirmWhole', { target: command.targetLabel })).join('\n')
    const drop = captured.some(command => command.action === 'drop')
    const tableBatch = captured.some(command => ['drop','insert'].includes(command.action))
    const summary = t(tableBatch ? 'system.engine.sourceGrants.table.confirm' : 'system.engine.sourceGrants.confirmBody', {
      target: [...new Set(captured.map(command => command.targetLabel))].join(' / '), recipient: first.recipientLabel,
      action: [...new Set(captured.map(grantLabel))].join(' / '),
      expiry: first.expiryMode === 'until_revoked' ? t('system.engine.sourceGrants.until_revoked') : formatTime(first.expiresAt)
    })
    await ElMessageBox.confirm([summary, composition, whole, nodeScopes, drop && t('system.engine.sourceGrants.table.dropWarning')].filter(Boolean).join('\n'),
      t('system.engine.sourceGrants.create'), { customClass: 'addp-message-box', confirmButtonText: t(drop ? 'system.engine.sourceGrants.table.confirmDrop' : 'common.confirm'),
        cancelButtonText: t('common.cancel'), ...(drop ? { type: 'warning', closeOnClickModal: false } : {}) })
    if (epoch !== generation || !props.authorizationReady || !canCreate.value) return
    if (!recovering) outcomes.value = []
    if (tableBatch && !canApprove.value) return
    attempt.value = captured
    for (const command of captured) {
      if (outcomes.value.some(row => row.requestID === command.requestID && (row.done || row.terminal))) continue
      let outcome
      try {
        const result = await enginesAPI.createSourceGrant(props.engine.id, command.payload)
        if (epoch !== generation) return
        if (result?.request_id !== command.requestID || result.approval_mode !== 'independent' || result.action !== command.action ||
          (command.versionScope && result.version_scope !== command.versionScope) || result.node_recursive !== command.nodeRecursive || !result.granted_at) throw new Error('invalidIssuance')
        outcome = { ...command, done: true, error: '', recovered: recovering || !!result.revocation }
      } catch (e) {
        if (epoch !== generation) return
        outcome = { ...command, done: false, terminal: e?.response?.data?.error_code === 'engine_access_grant_relation_exists', error: message(e) }
      }
      outcomes.value = [...outcomes.value.filter(row => row.requestID !== command.requestID), outcome]
      if (!canCreate.value || (tableBatch && !canApprove.value)) return
    }
    const pending = outcomes.value.filter(row => !row.done && !row.terminal)
    const terminal = outcomes.value.filter(row => row.terminal)
    if (!pending.length) {
      if (!terminal.length) {
        success.value = t(recovering ? 'system.engine.sourceGrants.historyRecovered' : 'system.engine.sourceGrants.created')
      } else if (!outcomes.value.some(row => row.done)) {
        success.value = t('system.engine.sourceGrants.alreadyIssued')
      } else {
        success.value = t('system.engine.sourceGrants.createdWithExisting', { issued: outcomes.value.filter(row => row.done).length, existing: terminal.length })
      }
      // Locate only this batch's recipient; keep list filtering server-side.
      filterDraft.recipientType = first.recipientType
      filterDraft.recipientID = first.recipientID
      const singleTarget = captured.length === 1 && !first.engineRoot
      filterDraft.tableSearch = singleTarget ? first.targetLabel : ''
      filterPath.value = null
      // Git labels include the ref kind (branch:main), but text search only matches names.
      if (singleTarget && props.engine.engine_type === 'git') {
        const path = { ...props.requirements[0].catalog_path, engine_id: String(props.engine.id) }
        if (fitsCatalogFilter(path)) filterPath.value = path
        else filterDraft.tableSearch = ''
      }
      captureFilters()
      saving.value = false; attempt.value = null; emit('busy', false); emit('issued')
    } else {
      formError.value = t('system.engine.sourceGrants.partialFailure')
      // A definite duplicate rejection is not an unknown issuance. Do not keep
      // an immutable retry command that could later grant after withdrawal.
      if (outcomes.value.every(row => row.done || row.terminal)) attempt.value = null
    }
    await load()
  } catch (e) { if (epoch === generation && e !== 'cancel' && e !== 'close') formError.value = e?.message === 'invalidGrant' || e?.message === 'invalidEngineCatalogTarget' ? t('system.engine.sourceGrants.invalid') : message(e) }
  finally { if (epoch === generation) saving.value = false }
}
const remainingSources = computed(() => {
  if (!effective.value || !revokeRow.value) return 0
  const sources = rows.value.find(item => item.action === revokeRow.value.action)?.inspection?.sources || []
  const anchor = revokeRow.value
  return sources.filter(source => {
    if (source.approval_mode === 'table_creator' || anchor.approval_mode === 'table_creator') {
      return source.request_id !== anchor.request_id
    }
    return source.recipient_type !== anchor.recipient_type || source.recipient_id !== anchor.recipient_id ||
      !approvalTargetsEqual(source.catalog_path, anchor.catalog_path)
  }).length
})
function openRevoke(row) { if (!props.authorizationReady || !canRevoke.value || listMode.value !== 'current') return; revokeRow.value = row; revokeReason.value = ''; revokeError.value = ''; revokeVisible.value = true }
async function revoke() {
  if (!props.authorizationReady || revoking.value || !canRevoke.value || !revokeRow.value) return
  const reason = revokeReason.value.trim(), row = revokeRow.value, epoch = generation
  if (!reason || Array.from(reason).length > 2000) { revokeError.value = t('system.engine.sourceGrants.invalidReason'); return }
  revoking.value = true; revokeError.value = ''
  try {
    const result = await enginesAPI.revokeSourceGrant(props.engine.id, row.request_id, reason)
    if (epoch !== generation) return
    if (result?.request_id !== row.request_id || !result.revoked_at || !Array.isArray(result.revoked_request_ids) || !result.revoked_request_ids.includes(row.request_id)) throw new Error('invalidRevocation')
    revokeVisible.value = false; success.value = t('system.engine.sourceGrants.revoked'); await load()
  } catch (e) { if (epoch === generation) revokeError.value = message(e) }
  finally { if (epoch === generation) revoking.value = false }
}

watch(() => JSON.stringify(props.requirements), (value, previous) => {
  const current = JSON.parse(value), prior = previous ? JSON.parse(previous) : []
  // Completing the first observation of already-selected targets must not erase
  // a draft typed while Meta was unavailable. A changed observed permission or
  // target set still invalidates both the command and its draft.
  const completedObservation = !attempt.value && prior.length === current.length && prior.every((row, index) =>
    approvalTargetsEqual(row.catalog_path, current[index].catalog_path) && (!row.source || JSON.stringify(row) === JSON.stringify(current[index])))
  generation++; attempt.value = null; outcomes.value = []; saving.value = false; formError.value = ''
  ElMessageBox.close()
  if (!tableForm.value) choices.value = []
  if (form.action === 'create' && !availableActions.value.includes('create')) form.action = ''
  if (form.action === 'read' && metadataOnlyCount.value) form.action = ''
  if (!completedObservation) { choices.value = []; form.action = ''; form.recipientType = 'user'; form.recipientID = ''; form.expiryMode = ''; form.expiresAt = null; form.reason = '' }
  loadCandidates({ preserveSelection: completedObservation }); load()
})
watch(() => props.authorizationKey, () => {
  ElMessageBox.close()
  cancelFilterTimer(); generation++; attempt.value = null; outcomes.value = []; candidates.value = []; members.value = []; rows.value = []; recipientNames.value = {}; total.value = 0; page.value = 1

  choices.value = []
  filterDraft.tableSearch = ''; filterDraft.recipientType = ''; filterDraft.recipientID = ''; filterDraft.state = ''; appliedFilters.value = {}; filterMembers.value = []
  filterPath.value = null
  saving.value = revoking.value = loading.value = false; revokeVisible.value = false; error.value = formError.value = success.value = ''; load()
}, { immediate: true })
watch(() => props.authorizationReady, ready => {
  if (!ready) {
    cancelFilterTimer(); generation++; readSequence++; candidateSequence++
    saving.value = revoking.value = loading.value = candidateLoading.value = false
    ElMessageBox.close()
  } else {
    loadCandidates({ preserveSelection: true }); load()
  }
})
watch([() => props.view, () => props.listMode], ([view]) => {
  cancelFilterTimer(); readSequence++; error.value = ''; loading.value = false
  if (view !== 'list') success.value = ''
  if (view === 'list') captureFilters()
  load()
})
watch([saving, attempt, revoking], () => emit('busy', saving.value || !!attempt.value || revoking.value), { immediate: true })
onBeforeUnmount(() => { cancelFilterTimer(); generation++; ElMessageBox.close() })
</script>

<style scoped>
.table-choices { display: flex; flex-wrap: wrap; width: 100%; }
.source-grants { display: grid; gap: 16px; min-width: 0; }
h3 { margin: 0; }
.el-select { width: 100%; }
.grant-form { display: grid; gap: 16px; }
.grant-filters { display: flex; flex-wrap: wrap; align-items: flex-start; gap: 12px; }
.grant-filters .el-form-item { flex: 1 1 260px; min-width: 0; margin-bottom: 0; }
.grant-filters .recipient-type-filter { flex: 0 1 180px; }
.grant-filters .record-state-filter { flex: 0 1 150px; }
.grant-filters :deep(.iam-member-select) { min-width: 0; }
.source-details { padding: 12px; display: grid; gap: 12px; }
.filter-hint { margin: 0; color: var(--addp-text-secondary); }
p { overflow-wrap: anywhere; }
</style>

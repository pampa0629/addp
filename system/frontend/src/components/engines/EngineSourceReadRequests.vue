<template>
  <section class="source-read-requests" data-testid="source-read-requests">
    <div class="section-heading">
      <h3>{{ t('system.engine.sourceReadRequests.title') }}</h3>
      <el-button :loading="loading" @click="load">{{ t('common.refresh') }}</el-button>
    </div>
    <el-alert :title="t('system.engine.sourceReadRequests.boundary')" type="info" :closable="false" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-table :data="rows" v-loading="loading" data-testid="source-read-request-list" :empty-text="t('system.engine.sourceReadRequests.empty')">
      <el-table-column :label="t('system.engine.sourceReadRequests.requester')" min-width="150">
        <template #default="{ row }">{{ row.requester_principal_id || '—' }}</template>
      </el-table-column>
      <el-table-column :label="t('system.engine.sourceReadRequests.document')" min-width="260">
        <template #default="{ row }"><span class="request-locator" :title="row.locator">{{ row.locator }}</span></template>
      </el-table-column>
      <el-table-column :label="t('system.engine.sourceReadRequests.reason')" min-width="220" prop="reason" show-overflow-tooltip />
      <el-table-column :label="t('system.engine.sourceReadRequests.requestedAt')" min-width="180">
        <template #default="{ row }">{{ formatTime(row.requested_at) }}</template>
      </el-table-column>
      <el-table-column :label="t('system.engine.sourceReadRequests.actions')" width="180" fixed="right">
        <template #default="{ row }">
          <el-button link type="success" :loading="decisioning === row.request_id" @click="openDecision(row, 'approve')">{{ t('system.engine.sourceReadRequests.approve') }}</el-button>
          <el-button link type="danger" :loading="decisioning === row.request_id" @click="openDecision(row, 'reject')">{{ t('system.engine.sourceReadRequests.reject') }}</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-pagination v-if="total" layout="prev, pager, next, total" :total="total" :page-size="pageSize" :current-page="page" @current-change="changePage" />
    <el-dialog v-model="dialogVisible" :title="t(`system.engine.sourceReadRequests.${decisionAction}`)" width="min(560px, calc(100vw - 24px))" :close-on-click-modal="!decisioning" :close-on-press-escape="!decisioning" :show-close="!decisioning">
      <p v-if="decisionRow" class="request-locator">{{ decisionRow.locator }}</p>
      <el-alert v-if="decisionAction === 'approve'" :title="t('system.engine.sourceReadRequests.approveEffect')" type="warning" :closable="false" />
      <el-form label-position="top" @submit.prevent="decide">
        <el-form-item :label="t('system.engine.sourceReadRequests.decisionReason')" required>
          <el-input v-model="decisionReason" type="textarea" maxlength="2000" show-word-limit data-testid="source-read-request-decision-reason" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="!!decisioning" @click="dialogVisible = false">{{ t('common.cancel') }}</el-button>
        <el-button :type="decisionAction === 'approve' ? 'success' : 'danger'" :loading="!!decisioning" :disabled="!decisionReason.trim()" data-testid="source-read-request-decision-confirm" @click="decide">{{ t(`system.engine.sourceReadRequests.${decisionAction}`) }}</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup>
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../../store/auth'
import { sourceReadRequestsAPI } from '../../api/sourceReadRequests'

const props = defineProps({ engine: { type: Object, required: true }, authorizationReady: Boolean })
const { t, locale } = useI18n()
const auth = useAuthStore()
const rows = ref([]), total = ref(0), page = ref(1), pageSize = 20
const loading = ref(false), error = ref('')
const dialogVisible = ref(false), decisionRow = ref(null), decisionAction = ref('approve'), decisionReason = ref(''), decisioning = ref('')
const formatTime = value => value ? new Date(value).toLocaleString(locale.value) : '—'

async function load() {
  if (!props.authorizationReady || !auth.hasPermission('system.engine_access_grant.approve')) return
  loading.value = true; error.value = ''
  try {
    const response = await sourceReadRequestsAPI.list({ engine_id: String(props.engine.id), status: 'pending', page: page.value, page_size: pageSize })
    rows.value = response.data || []; total.value = Number(response.total || 0)
  } catch (e) {
    rows.value = []; total.value = 0; error.value = e?.response?.data?.error || t('system.engine.sourceReadRequests.loadFailed')
  } finally { loading.value = false }
}
function changePage(value) { page.value = value; load() }
function openDecision(row, action) { decisionRow.value = row; decisionAction.value = action; decisionReason.value = ''; dialogVisible.value = true }
async function decide() {
  if (!decisionRow.value || !decisionReason.value.trim() || decisioning.value) return
  const id = decisionRow.value.request_id; decisioning.value = id; error.value = ''
  try {
    const call = decisionAction.value === 'approve' ? sourceReadRequestsAPI.approve : sourceReadRequestsAPI.reject
    await call(id, decisionReason.value.trim()); dialogVisible.value = false; await load()
  } catch (e) { error.value = e?.response?.data?.error || t('system.engine.sourceReadRequests.decisionFailed') }
  finally { decisioning.value = '' }
}
watch(() => [props.authorizationReady, props.engine.id], () => { page.value = 1; load() }, { immediate: true })
onMounted(load)
</script>

<style scoped>
.request-locator { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>

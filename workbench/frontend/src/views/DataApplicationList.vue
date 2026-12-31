<template>
  <div class="page" data-testid="data-application-list">
    <div class="page-header">
      <div><h2>{{ t('workbench.dataApplications') }}</h2><p>{{ t('workbench.dataApplicationsSubtitle') }}</p></div>
      <div class="header-actions">
        <el-button v-if="authStore.hasPermission('workbench.data_application.create')" plain @click="externalAIWorkspaceDialog?.open()">{{ t('workbench.externalAI.createWorkspace') }}</el-button>
        <el-button v-if="authStore.hasPermission('workbench.data_application.create')" type="primary" @click="router.push('/applications/new')"><el-icon><Plus /></el-icon>{{ t('workbench.createDataApplication') }}</el-button>
      </div>
    </div>
    <el-card v-loading="loading || Boolean(deletingID)">
      <el-table :data="items">
        <el-table-column prop="name" :label="t('workbench.name')" min-width="180" />
        <el-table-column :label="t('workbench.publicationStatus')" width="140">
          <template #default="scope"><el-tag :type="statusType(scope.row.publication_status)">{{ t(`workbench.statuses.${scope.row.publication_status}`) }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="current_revision_number" :label="t('workbench.revision')" width="100" />
        <el-table-column prop="updated_at" :label="t('workbench.updatedAt')" min-width="180" />
        <el-table-column width="240" fixed="right">
          <template #default="scope">
            <el-button v-if="authStore.hasPermission('workbench.data_application.update')" link type="primary" @click="router.push(`/applications/${scope.row.id}`)">{{ t('workbench.edit') }}</el-button>
            <el-button v-if="scope.row.publication_status === 'published' && authStore.hasPermission('workbench.data_application.execute')" link type="primary" @click="openDelivery(scope.row)">{{ t('workbench.deliver') }}</el-button>
            <el-button v-if="!scope.row.current_revision_number && authStore.hasPermission('workbench.data_application.delete')" link type="danger" @click="remove(scope.row)">{{ t('workbench.delete') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-pagination v-model:current-page="page" :page-size="20" :total="total" layout="prev, pager, next, total" @current-change="load" />
    </el-card>

    <DataApplicationDeliveryDialog ref="deliveryDialog" />
    <ExternalAIWorkspaceDialog ref="externalAIWorkspaceDialog" @imported="openImportedApplication" />
  </div>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus } from '@element-plus/icons-vue'
import { createLatestRequestCoordinator } from '@common-ui'
import { deleteDataApplication, listDataApplications } from '../api/dataApplications'
import { commitLatestDataApplicationRequest, confirmDataApplicationAction, dataApplicationDeletionContext, dataApplicationListPageContext } from '../utils/dataApplicationDraft.mjs'
import { navigateWorkbenchRoute } from '../utils/moduleNavigation'
import DataApplicationDeliveryDialog from '../components/DataApplicationDeliveryDialog.vue'
import ExternalAIWorkspaceDialog from '../components/ExternalAIWorkspaceDialog.vue'
import { useAuthStore } from '../store/auth'

const { t } = useI18n()
const authStore = useAuthStore()
const rawRouter = useRouter()
const router = { push: (location) => navigateWorkbenchRoute(rawRouter, location) }
const items = ref([])
const total = ref(0)
const page = ref(1)
const loading = ref(false)
const deletingID = ref('')
const deliveryDialog = ref(null)
const externalAIWorkspaceDialog = ref(null)
const listLoadRequests = createLatestRequestCoordinator()
const listDeletionRequests = createLatestRequestCoordinator()

function statusType(status) {
  if (status === 'published') return 'success'
  if (status === 'offline') return 'info'
  return 'warning'
}

async function load() {
  const targetPage = page.value
  const targetContext = dataApplicationListPageContext(targetPage)
  const request = listLoadRequests.begin(targetContext)
  commitListLoad(request, () => { loading.value = true })
  try {
    const { data } = await listDataApplications({ page: targetPage, page_size: 20 })
    commitListLoad(request, () => {
      items.value = data.data || []
      total.value = data.total || 0
    })
  } catch (error) {
    commitListLoad(request, () => {
      ElMessage.error(error?.response?.data?.error || t('workbench.loadFailed'))
    })
  } finally {
    commitListLoad(request, () => { loading.value = false })
  }
}

async function remove(row) {
  const targetContext = dataApplicationDeletionContext(row.id, row.version)
  const request = listDeletionRequests.begin(targetContext)
  try {
    const confirmed = await confirmDataApplicationAction(
      (message) => ElMessageBox.confirm(message, t('workbench.confirmTitle'), {
        confirmButtonText: t('workbench.delete'), cancelButtonText: t('workbench.cancel'), confirmButtonClass: 'el-button--danger', customClass: 'addp-message-box',
      }),
      t('workbench.deleteDataApplicationConfirm'),
    )
    if (!confirmed || currentDeletionContext(row.id) !== targetContext) return
    if (!commitListDeletion(request, targetContext, () => { deletingID.value = row.id })) return
    await deleteDataApplication(row.id, row.version)
    if (!commitListDeletion(request, targetContext, () => {
      if (items.value.length === 1 && page.value > 1) page.value -= 1
      ElMessage.success(t('workbench.dataApplicationDeleted'))
    })) return
    await load()
  } catch (error) {
    commitListDeletion(request, targetContext, () => {
      ElMessage.error(error?.response?.data?.error || t('workbench.deleteFailed'))
    })
  } finally {
    commitListDeletion(request, targetContext, () => { deletingID.value = '' })
  }
}

function commitListLoad(request, commit) {
  return commitLatestDataApplicationRequest(
    listLoadRequests,
    request,
    dataApplicationListPageContext(page.value),
    commit,
  )
}

function currentDeletionContext(applicationID) {
  const current = items.value.find((item) => item.id === applicationID)
  return current ? dataApplicationDeletionContext(current.id, current.version) : ''
}

function commitListDeletion(request, targetContext, commit) {
  return commitLatestDataApplicationRequest(listDeletionRequests, request, targetContext, commit)
}

function invalidateListRequests() {
  listLoadRequests.invalidate()
  listDeletionRequests.invalidate()
}

function openDelivery(row) {
  return deliveryDialog.value?.open(row.id, row.current_revision_number)
}

function openImportedApplication(application) {
  if (!application?.id) return
  router.push(`/applications/${application.id}`)
}

onMounted(load)
onBeforeUnmount(invalidateListRequests)
</script>

<style scoped>
.page{display:flex;flex-direction:column;gap:16px}.page-header{display:flex;justify-content:space-between;align-items:center}.header-actions{display:flex;gap:8px;flex-wrap:wrap}.page-header h2{margin:0;color:var(--addp-text-primary)}.page-header p{margin:6px 0 0;color:var(--addp-text-secondary)}.el-pagination{margin-top:16px;justify-content:flex-end}@media (max-width:768px){.page-header{align-items:stretch;flex-direction:column}.header-actions{margin-top:12px}}
</style>

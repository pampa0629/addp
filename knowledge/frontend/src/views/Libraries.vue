<template>
  <main>
    <header>
      <div>
        <h1>{{ t('knowledge.title') }}</h1>
        <p>{{ t('knowledge.subtitle') }}</p>
      </div>
      <div class="actions">
        <el-button v-if="canRequestJoin" text :icon="UserFilled" @click="showJoin = true">
          {{ t('knowledge.requestJoin') }}
        </el-button>
        <template v-if="standalone">
          <LangSwitcher />
          <el-button text @click="logout">{{ t('knowledge.logout') }}</el-button>
        </template>
        <el-button v-if="canCreate" type="primary" :icon="Plus" @click="showCreate = true">
          {{ t('knowledge.create') }}
        </el-button>
      </div>
    </header>
    <el-alert v-if="created" type="success" :title="t('knowledge.created', { name: created.name, id: created.id })" @close="created = null" />
    <TenantSearch v-if="canRead" :libraries="rows" />
    <div v-if="canRead" class="layout">
      <aside v-loading="loading">
        <div class="heading">
          <h2>{{ t('knowledge.available') }}</h2>
          <el-button text :icon="Refresh" :aria-label="t('knowledge.reload')" @click="load(page)" />
        </div>
        <el-alert v-if="failure" type="error" :title="t('knowledge.loadFailed')" :closable="false" />
        <el-empty v-else-if="!loading && !rows.length" :description="t('knowledge.empty')" :image-size="76" />
        <button v-for="row in rows" :key="row.id" class="library"
                :aria-pressed="current?.id === row.id" @click="current = row">
          <el-icon><Collection /></el-icon><span>{{ row.name }}</span>
        </button>
        <el-pagination v-if="total > pageSize" small layout="prev, pager, next" :pager-count="5"
          :current-page="page" :page-size="pageSize" :total="total" @current-change="load" />
      </aside>
      <section>
        <template v-if="current">
          <div class="library-heading">
            <div>
              <h2>{{ current.name }}</h2>
              <p>{{ t('knowledge.libraryId', { id: current.id }) }}</p>
            </div>
            <div class="actions">
              <el-button v-if="canManageLibrary" text :icon="Edit" @click="showLibraryRename = true">
                {{ t('knowledge.renameLibrary') }}
              </el-button>
              <el-button text :icon="User" @click="showMembers">{{ t('knowledge.members') }}</el-button>
              <ImportBatches ref="imports" v-if="auth.hasPermission('meta.catalog.read')" :key="current.id"
                             :library="current.id" :can-edit="canManageLibrary" />
              <el-button text :icon="Folder" @click="showDirectories">{{ t('knowledge.directories') }}</el-button>
            </div>
          </div>
          <DocumentPanel v-if="auth.hasPermission('meta.catalog.read')" :key="current.id" :library="current.id"
                         :can-edit="canManageLibrary" @view-batch="imports?.open($event)" />
          <el-alert v-else type="info" :closable="false" :title="t('knowledge.needMeta')" />
        </template>
        <el-empty v-else :description="t(failure ? 'knowledge.unavailable' : 'knowledge.pickLibrary')" />
      </section>
    </div>
    <el-alert v-else :title="t(canCreate ? 'knowledge.createOnly' : 'knowledge.unavailable')" type="info" :closable="false" />
    <el-dialog v-model="showCreate" :title="t('knowledge.create')" width="min(440px, 92vw)"
               :close-on-click-modal="false" :close-on-press-escape="!saving" :show-close="!saving" @closed="resetForm">
      <el-form label-position="top" @submit.prevent="create">
        <el-form-item :label="t('knowledge.name')">
          <el-input v-model="name" maxlength="120" show-word-limit autofocus :disabled="saving" />
        </el-form-item>
        <el-alert v-if="saveFailed" type="error" :title="t('knowledge.saveFailed')" :closable="false" />
        <div class="actions">
          <el-button :disabled="saving" @click="showCreate = false">{{ t('knowledge.cancel') }}</el-button>
          <el-button type="primary" native-type="submit" :disabled="!name.trim()" :loading="saving">{{ t('knowledge.confirm') }}</el-button>
        </div>
      </el-form>
    </el-dialog>
    <el-dialog v-model="showLibraryRename" :title="t('knowledge.renameLibrary')" width="min(440px, 92vw)"
               :close-on-click-modal="false" :close-on-press-escape="!libraryRenameSaving" :show-close="!libraryRenameSaving"
               @closed="resetLibraryRename">
      <el-form label-position="top" @submit.prevent="renameLibrary">
        <el-form-item :label="t('knowledge.name')">
          <el-input v-model="libraryRenameName" maxlength="120" show-word-limit autofocus :disabled="libraryRenameSaving" />
        </el-form-item>
        <el-alert v-if="libraryRenameFailed" type="error" :title="t('knowledge.libraryRenameFailed')" :closable="false" />
        <div class="actions">
          <el-button :disabled="libraryRenameSaving" @click="showLibraryRename = false">{{ t('knowledge.cancel') }}</el-button>
          <el-button type="primary" native-type="submit" :disabled="!libraryRenameName.trim()" :loading="libraryRenameSaving">{{ t('knowledge.confirm') }}</el-button>
        </div>
      </el-form>
    </el-dialog>
    <el-dialog v-model="membersVisible" :title="t('knowledge.members')" width="min(520px, 92vw)">
      <el-alert v-if="membersFailed" type="error" :title="t('knowledge.membersFailed')" :closable="false" />
      <el-table v-else v-loading="membersLoading" :data="members" row-key="membership" empty-text="">
        <el-table-column prop="membership" :label="t('knowledge.membership')" />
        <el-table-column :label="t('knowledge.role')">
          <template #default="scope">
            <el-select v-if="canManageMembers && scope.row.role !== 'owner'" :model-value="scope.row.role"
              size="small" :loading="memberSaving === scope.row.membership"
              @change="changeMemberRole(scope.row, $event)">
              <el-option value="viewer" :label="t('knowledge.role_viewer')" />
              <el-option value="editor" :label="t('knowledge.role_editor')" />
            </el-select>
            <span v-else>{{ t('knowledge.role_' + scope.row.role) }}</span>
          </template>
        </el-table-column>
        <el-table-column v-if="canManageMembers" :label="t('knowledge.memberActions')" width="140">
          <template #default="scope">
            <el-button v-if="scope.row.role !== 'owner'" text type="danger" size="small"
              :loading="memberSaving === scope.row.membership" @click="askRemoveMember(scope.row)">
              {{ t('knowledge.removeMember') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-if="!membersLoading && !membersFailed && !members.length" :description="t('knowledge.noMembers')" :image-size="60" />
      <el-alert v-if="memberActionFailed" type="error" :title="t('knowledge.memberUpdateFailed')" :closable="false" />
      <div v-if="isLibraryOwner" class="dialog-actions">
        <el-button text :icon="Tickets" @click="showJoinRequests">{{ t('knowledge.joinRequests') }}</el-button>
      </div>
    </el-dialog>
    <el-dialog v-if="memberToRemove" :model-value="true" :title="t('knowledge.removeMember')" width="min(460px, 94vw)" @close="memberToRemove = null">
      {{ t('knowledge.removeMemberWarning', { membership: memberToRemove.membership }) }}
      <template #footer>
        <el-button @click="memberToRemove = null">{{ t('knowledge.cancel') }}</el-button>
        <el-button type="danger" :loading="memberSaving === memberToRemove.membership" @click="removeMember">{{ t('knowledge.removeMember') }}</el-button>
      </template>
    </el-dialog>
    <el-dialog v-model="joinRequestsVisible" :title="t('knowledge.joinRequests')" width="min(560px, 92vw)">
      <el-alert v-if="joinRequestsFailed" type="error" :title="t('knowledge.joinRequestsFailed')" :closable="false" />
      <el-table v-else v-loading="joinRequestsLoading" :data="joinRequests" row-key="membership" empty-text="">
        <el-table-column prop="membership" :label="t('knowledge.membership')" />
        <el-table-column prop="status" :label="t('knowledge.requestStatus')">
          <template #default="scope">{{ t('knowledge.status_' + scope.row.status) }}</template>
        </el-table-column>
        <el-table-column :label="t('knowledge.actions')" width="180">
          <template #default="scope">
            <div class="actions">
              <el-button size="small" type="primary" :loading="reviewing === scope.row.membership"
                @click="reviewJoin(scope.row, 'approved')">{{ t('knowledge.approve') }}</el-button>
              <el-button size="small" :disabled="Boolean(reviewing)" @click="reviewJoin(scope.row, 'rejected')">{{ t('knowledge.reject') }}</el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-if="!joinRequestsLoading && !joinRequestsFailed && !joinRequests.length" :description="t('knowledge.noJoinRequests')" :image-size="60" />
    </el-dialog>
    <el-dialog v-model="directoriesVisible" :title="t('knowledge.directories')" width="min(520px, 92vw)">
      <el-alert v-if="directoriesFailed" type="error" :title="t('knowledge.directoriesFailed')" :closable="false" />
      <el-tree v-else v-loading="directoriesLoading" :data="directoryRoots" lazy :load="loadDirectories" :props="directoryProps" node-key="id" empty-text="">
        <template #default="{ data }">
          <span class="directory-node"><span>{{ data.name }}</span>
            <el-button v-if="canManageLibrary" text size="small" @click.stop="askRenameDirectory(data)">
              {{ t('knowledge.renameDirectory') }}
            </el-button>
            <el-button v-if="canManageLibrary" text type="danger" size="small" @click.stop="askDeleteDirectory(data)">
              {{ t('knowledge.deleteDirectory') }}
            </el-button>
          </span>
        </template>
      </el-tree>
      <el-empty v-if="!directoriesLoading && !directoriesFailed && !directoryRoots.length" :description="t('knowledge.noDirectories')" :image-size="60" />
      <div v-if="canManageLibrary" class="dialog-actions">
        <el-button type="primary" :icon="FolderAdd" @click="showDirectoryForm = true">{{ t('knowledge.createDirectory') }}</el-button>
      </div>
    </el-dialog>
    <el-dialog v-model="showDirectoryForm" :title="t('knowledge.createDirectory')" width="min(440px, 92vw)"
               :close-on-click-modal="false" :close-on-press-escape="!directorySaving" :show-close="!directorySaving"
               @closed="resetDirectoryForm">
      <el-form label-position="top" @submit.prevent="createDirectory">
        <el-form-item :label="t('knowledge.directoryName')">
          <el-input v-model="directoryName" maxlength="120" show-word-limit autofocus :disabled="directorySaving" />
        </el-form-item>
        <el-form-item :label="t('knowledge.directoryParent')">
          <el-select v-model="directoryParent" clearable :placeholder="t('knowledge.directoryRoot')" :disabled="directorySaving">
            <el-option v-for="directory in directoryOptions" :key="directory.id" :value="directory.id" :label="directory.path" />
          </el-select>
        </el-form-item>
        <el-alert v-if="directoryActionFailed" type="error" :title="t('knowledge.directoryCreateFailed')" :closable="false" />
        <div class="actions">
          <el-button :disabled="directorySaving" @click="showDirectoryForm = false">{{ t('knowledge.cancel') }}</el-button>
          <el-button type="primary" native-type="submit" :disabled="!directoryName.trim()" :loading="directorySaving">{{ t('knowledge.confirm') }}</el-button>
        </div>
      </el-form>
    </el-dialog>
    <el-dialog v-if="directoryToDelete" :model-value="true" :title="t('knowledge.deleteDirectory')" width="min(460px, 94vw)" @close="directoryToDelete = null">
      {{ t('knowledge.deleteDirectoryWarning', { name: directoryToDelete.name }) }}
      <el-alert v-if="directoryActionFailed" type="error" :title="t('knowledge.directoryDeleteFailed')" :closable="false" />
      <template #footer>
        <el-button @click="directoryToDelete = null">{{ t('knowledge.cancel') }}</el-button>
        <el-button type="danger" :loading="directorySaving" @click="deleteDirectory">{{ t('knowledge.deleteDirectory') }}</el-button>
      </template>
    </el-dialog>
    <el-dialog v-if="directoryToRename" :model-value="true" :title="t('knowledge.renameDirectory')" width="min(440px, 94vw)" @close="directoryToRename = null">
      <el-form label-position="top" @submit.prevent="renameDirectory">
        <el-form-item :label="t('knowledge.directoryName')">
          <el-input v-model="directoryRenameName" maxlength="120" show-word-limit autofocus :disabled="directorySaving" />
        </el-form-item>
        <el-alert v-if="directoryActionFailed" type="error" :title="t('knowledge.directoryRenameFailed')" :closable="false" />
        <div class="actions">
          <el-button :disabled="directorySaving" @click="directoryToRename = null">{{ t('knowledge.cancel') }}</el-button>
          <el-button type="primary" native-type="submit" :disabled="!directoryRenameName.trim()" :loading="directorySaving">{{ t('knowledge.renameDirectory') }}</el-button>
        </div>
      </el-form>
    </el-dialog>
    <el-dialog v-model="showJoin" :title="t('knowledge.requestJoin')" width="min(440px, 92vw)"
               :close-on-click-modal="false" :close-on-press-escape="!joinSaving" :show-close="!joinSaving" @closed="resetJoinForm">
      <el-form label-position="top" @submit.prevent="requestJoin">
        <el-form-item :label="t('knowledge.libraryIdInput')">
          <el-input v-model="joinLibraryId" inputmode="numeric" maxlength="19" autofocus :disabled="joinSaving" />
        </el-form-item>
        <el-alert v-if="joinSucceeded" type="success" :title="t('knowledge.joinSubmitted')" :closable="false" />
        <el-alert v-if="joinFailed" type="error" :title="t('knowledge.joinFailed')" :closable="false" />
        <div class="actions">
          <el-button :disabled="joinSaving" @click="showJoin = false">{{ t('knowledge.cancel') }}</el-button>
          <el-button type="primary" native-type="submit" :disabled="!validJoinLibraryId || joinSucceeded" :loading="joinSaving">{{ t('knowledge.submitJoin') }}</el-button>
        </div>
      </el-form>
    </el-dialog>
  </main>
</template>

<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Collection, Edit, Folder, FolderAdd, Plus, Refresh, Tickets, User, UserFilled } from '@element-plus/icons-vue'
import { createLatestRequestScope, LangSwitcher } from '@common-ui'
import { libraries, currentLibraryRole } from '../api/libraries'
import { useAuthStore } from '../store/auth'
import DocumentPanel from './DocumentPanel.vue'
import ImportBatches from './ImportBatches.vue'
import TenantSearch from './TenantSearch.vue'

const { t } = useI18n()
const auth = useAuthStore()
const router = useRouter()
const imports = ref(null)
const standalone = window.top === window.self
const canRead = computed(() => auth.contextType === 'tenant' && auth.hasPermission('knowledge.library.read'))
const canRequestJoin = computed(() => canRead.value)
const canCreate = computed(() => auth.contextType === 'tenant' && auth.hasPermission('knowledge.library.create'))
const rows = ref([]), current = ref(null), created = ref(null)
const page = ref(1), total = ref(0), pageSize = 10
const loading = ref(false), failure = ref(false)
const name = ref(''), showCreate = ref(false), saving = ref(false), saveFailed = ref(false)
const showLibraryRename = ref(false), libraryRenameName = ref(''), libraryRenameSaving = ref(false), libraryRenameFailed = ref(false)
const membersVisible = ref(false), membersLoading = ref(false), membersFailed = ref(false), members = ref([])
const joinRequestsVisible = ref(false), joinRequestsLoading = ref(false), joinRequestsFailed = ref(false), joinRequests = ref([]), reviewing = ref('')
const directoriesVisible = ref(false), directoriesLoading = ref(false), directoriesFailed = ref(false), directoryRoots = ref([])
const directoryProps = { label: 'name', children: 'children', isLeaf: 'leaf' }
const showDirectoryForm = ref(false), directoryName = ref(''), directoryParent = ref('')
const directorySaving = ref(false), directoryActionFailed = ref(false), directoryToDelete = ref(null), directoryToRename = ref(null), directoryRenameName = ref('')
const memberSaving = ref(''), memberActionFailed = ref(false), memberToRemove = ref(null)
const showJoin = ref(false), joinLibraryId = ref(''), joinSaving = ref(false), joinFailed = ref(false), joinSucceeded = ref(false)
const listScope = createLatestRequestScope(), writeScope = createLatestRequestScope()
const membersScope = createLatestRequestScope()
const detailScope = createLatestRequestScope(), joinScope = createLatestRequestScope(), reviewScope = createLatestRequestScope()
const validJoinLibraryId = computed(() => /^[1-9]\d*$/.test(joinLibraryId.value.trim()))
const libraryRole = computed(() => currentLibraryRole(members.value, auth.authContext))
const canManageLibrary = computed(() => Boolean(current.value) && auth.hasPermission('knowledge.library.update') &&
  ['owner', 'editor'].includes(libraryRole.value))
const directoryOptions = computed(() => {
  const output = []
  const visit = (rows, prefix = '') => rows.forEach(row => {
    const path = prefix ? `${prefix} / ${row.name}` : row.name
    output.push({ id: row.id, path })
    if (Array.isArray(row.children)) visit(row.children, path)
  })
  visit(directoryRoots.value)
  return output
})
const isLibraryOwner = computed(() => libraryRole.value === 'owner')
const canManageMembers = computed(() => canManageLibrary.value && auth.hasPermission('iam.tenant_membership.read') && isLibraryOwner.value)

async function load(number, preferred = current.value?.id) {
  if (!canRead.value) return
  const ticket = listScope.invalidate()
  current.value = null
  rows.value = []
  total.value = 0
  failure.value = false
  loading.value = true
  try {
    const result = await listScope.request(options => libraries.get('', {
      ...options, params: { page: number, page_size: pageSize }
    }))
    if (!listScope.current(ticket)) return
    if (!result.data.length && number > 1 && result.total_pages < number) return load(Math.max(1, result.total_pages))
    rows.value = result.data
    page.value = result.page
    total.value = result.total
    current.value = result.data.find(row => row.id === preferred) || result.data[0] || null
  } catch {
    if (listScope.current(ticket)) failure.value = true
  } finally {
    if (listScope.current(ticket)) loading.value = false
  }
}

function resetForm() {
  name.value = ''
  saveFailed.value = false
}
function resetLibraryRename() {
  libraryRenameName.value = ''
  libraryRenameFailed.value = false
}
watch(current, row => {
  if (row && !showLibraryRename.value) libraryRenameName.value = row.name
})
async function renameLibrary() {
  if (!current.value || !canManageLibrary.value || libraryRenameSaving.value || !libraryRenameName.value.trim()) return
  const ticket = writeScope.invalidate()
  libraryRenameSaving.value = true
  libraryRenameFailed.value = false
  try {
    const result = await writeScope.request(options => libraries.patch(current.value.id, { name: libraryRenameName.value.trim() }, options))
    if (!writeScope.current(ticket)) return
    current.value = result
    const row = rows.value.find(item => item.id === result.id)
    if (row) row.name = result.name
    showLibraryRename.value = false
  } catch {
    if (writeScope.current(ticket)) libraryRenameFailed.value = true
  } finally {
    if (writeScope.current(ticket)) libraryRenameSaving.value = false
  }
}
async function create() {
  if (!canCreate.value || saving.value || !name.value.trim()) return
  const ticket = writeScope.invalidate()
  saving.value = true
  saveFailed.value = false
  try {
    const result = await writeScope.request(options => libraries.post('', { name: name.value.trim() }, options))
    if (!writeScope.current(ticket)) return
    showCreate.value = false
    created.value = result
    if (canRead.value) await load(1, result.id)
  } catch {
    if (writeScope.current(ticket)) saveFailed.value = true
  } finally {
    if (writeScope.current(ticket)) saving.value = false
  }
}
watch(() => current.value?.id, library => {
  membersScope.invalidate()
  reviewScope.invalidate()
  members.value = []
  membersLoading.value = false
  if (library && auth.hasPermission('knowledge.library.update')) loadMembers(library)
}, { flush: 'sync' })

function showMembers() {
  if (!current.value) return
  membersVisible.value = true
  if (!membersLoading.value) loadMembers(current.value.id)
}
async function loadMembers(library) {
  membersLoading.value = true
  membersFailed.value = false
  memberActionFailed.value = false
  const ticket = membersScope.invalidate()
  try {
    const result = await membersScope.request(options => libraries.get(`${library}/members`, options))
    if (membersScope.current(ticket)) members.value = result
  } catch {
    if (membersScope.current(ticket)) {
      members.value = []
      membersFailed.value = true
    }
  } finally {
    if (membersScope.current(ticket)) membersLoading.value = false
  }
}
async function changeMemberRole(row, role) {
  if (!current.value || !canManageMembers.value || row.role === 'owner' || !['viewer', 'editor'].includes(role)) return
  const previous = row.role
  row.role = role
  memberSaving.value = row.membership
  memberActionFailed.value = false
  const ticket = reviewScope.invalidate()
  try {
    await reviewScope.request(options => libraries.put(`${current.value.id}/members/${row.membership}`, { role }, options))
  } catch {
    if (reviewScope.current(ticket)) {
      row.role = previous
      memberActionFailed.value = true
    }
  } finally {
    if (reviewScope.current(ticket)) memberSaving.value = ''
  }
}
function askRemoveMember(row) {
  if (!canManageMembers.value || row.role === 'owner' || memberSaving.value) return
  memberActionFailed.value = false
  memberToRemove.value = row
}
async function removeMember() {
  const row = memberToRemove.value
  if (!current.value || !canManageMembers.value || !row || row.role === 'owner' || memberSaving.value) return
  const ticket = reviewScope.invalidate()
  memberSaving.value = row.membership
  memberActionFailed.value = false
  try {
    await reviewScope.request(options => libraries.delete(`${current.value.id}/readers/${row.membership}`, options))
    if (reviewScope.current(ticket)) {
      members.value = members.value.filter(member => member.membership !== row.membership)
      memberToRemove.value = null
    }
  } catch {
    if (reviewScope.current(ticket)) memberActionFailed.value = true
  } finally {
    if (reviewScope.current(ticket)) memberSaving.value = ''
  }
}
async function showJoinRequests() {
  if (!current.value || !isLibraryOwner.value) return
  const library = current.value.id
  joinRequestsVisible.value = true
  joinRequestsLoading.value = true
  joinRequestsFailed.value = false
  const ticket = joinScope.invalidate()
  try {
    const result = await joinScope.request(options => libraries.get(`${library}/join-requests`, options))
    if (joinScope.current(ticket)) joinRequests.value = result
  } catch {
    if (joinScope.current(ticket)) joinRequestsFailed.value = true
  } finally {
    if (joinScope.current(ticket)) joinRequestsLoading.value = false
  }
}
async function reviewJoin(row, status) {
  if (!current.value || !isLibraryOwner.value || reviewing.value) return
  const library = current.value.id
  reviewing.value = row.membership
  const ticket = reviewScope.invalidate()
  try {
    await reviewScope.request(options => libraries.put(`${library}/join-requests/${row.membership}`, { status }, options))
    if (!reviewScope.current(ticket)) return
    joinRequests.value = joinRequests.value.filter(request => request.membership !== row.membership)
    if (status === 'approved') {
      const membersResult = await detailScope.request(options => libraries.get(`${library}/members`, options))
      if (reviewScope.current(ticket)) members.value = membersResult
    }
  } catch {
    if (reviewScope.current(ticket)) joinRequestsFailed.value = true
  } finally {
    if (reviewScope.current(ticket)) reviewing.value = ''
  }
}
function resetJoinForm() {
  joinLibraryId.value = ''
  joinFailed.value = false
  joinSucceeded.value = false
}
async function requestJoin() {
  if (!canRequestJoin.value || !validJoinLibraryId.value || joinSaving.value) return
  const ticket = joinScope.invalidate()
  joinSaving.value = true
  joinFailed.value = false
  joinSucceeded.value = false
  try {
    await joinScope.request(options => libraries.post(`${joinLibraryId.value.trim()}/join-requests`, {}, options))
    if (joinScope.current(ticket)) joinSucceeded.value = true
  } catch {
    if (joinScope.current(ticket)) joinFailed.value = true
  } finally {
    if (joinScope.current(ticket)) joinSaving.value = false
  }
}
async function showDirectories() {
  if (!current.value) return
  const library = current.value.id
  directoriesVisible.value = true
  directoriesLoading.value = true
  directoriesFailed.value = false
  directoryActionFailed.value = false
  directoryToDelete.value = null
  directoryRoots.value = []
  const ticket = detailScope.invalidate()
  try {
    const result = await detailScope.request(options => libraries.get(`${library}/directories`, options))
    if (detailScope.current(ticket)) directoryRoots.value = result.map(row => ({ ...row, leaf: false }))
  } catch {
    if (detailScope.current(ticket)) directoriesFailed.value = true
  } finally {
    if (detailScope.current(ticket)) directoriesLoading.value = false
  }
}
function resetDirectoryForm() {
  directoryName.value = ''
  directoryParent.value = ''
  directoryActionFailed.value = false
}
function askRenameDirectory(row) {
  if (!canManageLibrary.value || !row) return
  directoryActionFailed.value = false
  directoryToRename.value = row
  directoryRenameName.value = row.name
}
async function renameDirectory() {
  const row = directoryToRename.value
  if (!current.value || !canManageLibrary.value || !row || directorySaving.value || !directoryRenameName.value.trim()) return
  const ticket = detailScope.invalidate()
  directorySaving.value = true
  directoryActionFailed.value = false
  try {
    const result = await detailScope.request(options => libraries.patch(`${current.value.id}/directories/${row.id}`, { name: directoryRenameName.value.trim() }, options))
    if (!detailScope.current(ticket)) return
    row.name = result.name
    directoryToRename.value = null
  } catch {
    if (detailScope.current(ticket)) directoryActionFailed.value = true
  } finally {
    if (detailScope.current(ticket)) directorySaving.value = false
  }
}
async function createDirectory() {
  if (!current.value || !canManageLibrary.value || directorySaving.value || !directoryName.value.trim()) return
  const ticket = detailScope.invalidate()
  directorySaving.value = true
  directoryActionFailed.value = false
  try {
    await detailScope.request(options => libraries.post(`${current.value.id}/directories`, {
      name: directoryName.value.trim(),
      parent: directoryParent.value ? Number(directoryParent.value) : null
    }, options))
    if (detailScope.current(ticket)) {
      showDirectoryForm.value = false
      directorySaving.value = false
      await showDirectories()
    }
  } catch {
    if (detailScope.current(ticket)) directoryActionFailed.value = true
  } finally {
    if (detailScope.current(ticket)) directorySaving.value = false
  }
}
function askDeleteDirectory(directory) {
  if (!canManageLibrary.value || directorySaving.value) return
  directoryActionFailed.value = false
  directoryToDelete.value = directory
}
async function deleteDirectory() {
  if (!current.value || !directoryToDelete.value || !canManageLibrary.value || directorySaving.value) return
  const directory = directoryToDelete.value
  const ticket = detailScope.invalidate()
  directorySaving.value = true
  directoryActionFailed.value = false
  try {
    await detailScope.request(options => libraries.delete(`${current.value.id}/directories/${directory.id}`, options))
    if (detailScope.current(ticket)) {
      directoryToDelete.value = null
      directorySaving.value = false
      await showDirectories()
    }
  } catch {
    if (detailScope.current(ticket)) directoryActionFailed.value = true
  } finally {
    if (detailScope.current(ticket)) directorySaving.value = false
  }
}
async function loadDirectories(node, resolve) {
  const library = current.value?.id
  if (!library) return resolve([])
  const params = node.level ? { parent: node.data.id } : undefined
  try {
    const result = await libraries.get(`${library}/directories`, { params })
    const rows = result.map(row => ({ ...row, leaf: false }))
    if (!node.level) directoryRoots.value = rows
    resolve(rows)
  } catch {
    directoriesFailed.value = true
    resolve([])
  }
}
async function logout() {
  await auth.logout()
  await router.replace('/login')
}
watch([() => auth.authContext, canRead, canCreate], () => {
  listScope.invalidate()
  writeScope.invalidate()
  joinScope.invalidate()
  reviewScope.invalidate()
  rows.value = []
  current.value = created.value = null
  total.value = 0
  saving.value = showCreate.value = loading.value = false
  resetForm()
  joinRequestsVisible.value = false
  joinRequests.value = []
  reviewing.value = ''
  showJoin.value = false
  resetJoinForm()
  showDirectoryForm.value = false
  directoryToDelete.value = null
  resetDirectoryForm()
  showLibraryRename.value = false
  resetLibraryRename()
  memberSaving.value = ''
  memberActionFailed.value = false
  memberToRemove.value = null
  if (canRead.value) load(1)
}, { immediate: true })
onBeforeUnmount(() => { listScope.dispose(); writeScope.dispose(); membersScope.dispose(); detailScope.dispose(); joinScope.dispose(); reviewScope.dispose() })
</script>

<style scoped>
main { max-width: 1480px; margin: auto; padding: 24px; }
header, .heading, .actions, .library, .library-heading { display: flex; align-items: center; gap: 10px; }
header, .heading { justify-content: space-between; flex-wrap: wrap; }
header { margin-bottom: 20px; }
.library-heading { justify-content: space-between; flex-wrap: wrap; }
h1, h2, p { margin: 0; overflow-wrap: anywhere; }
h1 { font-size: 22px; }
h2 { font-size: 17px; }
p { font-size: 14px; color: var(--addp-text-secondary); line-height: 1.6; margin-top: 6px; }
.actions { justify-content: end; flex-wrap: wrap; }
.layout { display: grid; grid-template-columns: minmax(260px, 26%) minmax(0, 1fr); gap: 18px; margin-top: 16px; }
aside, section { background: var(--addp-bg-primary); border: 1px solid var(--addp-border-color); border-radius: 10px; padding: 20px; min-width: 0; }
aside { padding: 14px; align-self: start; }
.heading { margin: 0 6px 12px; }
.library { background: transparent; color: inherit; width: 100%; padding: 12px; cursor: pointer; border: none; text-align: left; border-radius: 6px; font: inherit; }
.library span { overflow-wrap: anywhere; }
.library:hover, .library[aria-pressed=true] { color: var(--el-color-primary); background: var(--el-color-primary-light-9); }
.el-pagination { margin-top: 12px; justify-content: center; }
.el-alert { margin: 12px 0; overflow-wrap: anywhere; }
.dialog-actions { display: flex; justify-content: flex-end; margin-top: 14px; }
.directory-node { display: flex; align-items: center; justify-content: space-between; gap: 10px; width: 100%; min-width: 0; }
.directory-node > span { overflow-wrap: anywhere; }
@media(max-width: 760px) {
  main { padding: 12px; }
  .layout { grid-template-columns: minmax(0, 1fr); gap: 12px; }
  section { padding: 14px; }
}
</style>

<template>
  <main>
    <header>
      <div>
        <h1>{{ t('knowledge.title') }}</h1>
        <p>{{ t('knowledge.subtitle') }}</p>
      </div>
      <div class="actions">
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
              <el-button text :icon="User" @click="showMembers">{{ t('knowledge.members') }}</el-button>
              <el-button text :icon="Folder" @click="showDirectories">{{ t('knowledge.directories') }}</el-button>
            </div>
          </div>
          <DocumentPanel v-if="auth.hasPermission('meta.catalog.read')" :key="current.id" :library="current.id" />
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
    <el-dialog v-model="membersVisible" :title="t('knowledge.members')" width="min(520px, 92vw)">
      <el-alert v-if="membersFailed" type="error" :title="t('knowledge.membersFailed')" :closable="false" />
      <el-table v-else v-loading="membersLoading" :data="members" row-key="membership" empty-text="">
        <el-table-column prop="membership" :label="t('knowledge.membership')" />
        <el-table-column :label="t('knowledge.role')">
          <template #default="scope">{{ t('knowledge.role_' + scope.row.role) }}</template>
        </el-table-column>
      </el-table>
      <el-empty v-if="!membersLoading && !membersFailed && !members.length" :description="t('knowledge.noMembers')" :image-size="60" />
    </el-dialog>
    <el-dialog v-model="directoriesVisible" :title="t('knowledge.directories')" width="min(520px, 92vw)">
      <el-alert v-if="directoriesFailed" type="error" :title="t('knowledge.directoriesFailed')" :closable="false" />
      <el-tree v-else v-loading="directoriesLoading" :data="directoryRoots" lazy :load="loadDirectories" :props="directoryProps" node-key="id" empty-text="">
        <template #default="{ data }"><span>{{ data.name }}</span></template>
      </el-tree>
      <el-empty v-if="!directoriesLoading && !directoriesFailed && !directoryRoots.length" :description="t('knowledge.noDirectories')" :image-size="60" />
    </el-dialog>
  </main>
</template>

<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Collection, Folder, Plus, Refresh, User } from '@element-plus/icons-vue'
import { createLatestRequestScope, LangSwitcher } from '@common-ui'
import { libraries } from '../api/libraries'
import { useAuthStore } from '../store/auth'
import DocumentPanel from './DocumentPanel.vue'

const { t } = useI18n()
const auth = useAuthStore()
const router = useRouter()
const standalone = window.top === window.self
const canRead = computed(() => auth.contextType === 'tenant' && auth.hasPermission('knowledge.library.read'))
const canCreate = computed(() => auth.contextType === 'tenant' && auth.hasPermission('knowledge.library.create'))
const rows = ref([]), current = ref(null), created = ref(null)
const page = ref(1), total = ref(0), pageSize = 10
const loading = ref(false), failure = ref(false)
const name = ref(''), showCreate = ref(false), saving = ref(false), saveFailed = ref(false)
const membersVisible = ref(false), membersLoading = ref(false), membersFailed = ref(false), members = ref([])
const directoriesVisible = ref(false), directoriesLoading = ref(false), directoriesFailed = ref(false), directoryRoots = ref([])
const directoryProps = { label: 'name', children: 'children', isLeaf: 'leaf' }
const listScope = createLatestRequestScope(), writeScope = createLatestRequestScope()
const detailScope = createLatestRequestScope()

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
async function showMembers() {
  if (!current.value) return
  const library = current.value.id
  membersVisible.value = true
  membersLoading.value = true
  membersFailed.value = false
  const ticket = detailScope.invalidate()
  try {
    const result = await detailScope.request(options => libraries.get(`${library}/members`, options))
    if (detailScope.current(ticket)) members.value = result
  } catch {
    if (detailScope.current(ticket)) membersFailed.value = true
  } finally {
    if (detailScope.current(ticket)) membersLoading.value = false
  }
}
async function showDirectories() {
  if (!current.value) return
  const library = current.value.id
  directoriesVisible.value = true
  directoriesLoading.value = true
  directoriesFailed.value = false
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
  rows.value = []
  current.value = created.value = null
  total.value = 0
  saving.value = showCreate.value = loading.value = false
  resetForm()
  if (canRead.value) load(1)
}, { immediate: true })
onBeforeUnmount(() => { listScope.dispose(); writeScope.dispose(); detailScope.dispose() })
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
@media(max-width: 760px) {
  main { padding: 12px; }
  .layout { grid-template-columns: minmax(0, 1fr); gap: 12px; }
  section { padding: 14px; }
}
</style>

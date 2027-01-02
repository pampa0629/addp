<template>
  <div class="panel">
    <div class="row">
      <div class="name">
        <h3>{{ selection?.display.label || t('knowledge.pick') }}</h3>
        <small v-if="selection">{{ selection.display.engine_name }} · {{ selection.display.path }}</small>
      </div>
      <el-button :icon="FolderOpened" :disabled="busy || !!batch" @click="choose('single')">{{ t('knowledge.choose') }}</el-button>
      <el-button v-if="canEdit" :disabled="busy || !!batch" @click="choose('multiple')">{{ t('knowledge.batchLink') }}</el-button>
      <el-button v-if="canEdit" :disabled="busy || !!batch" @click="choose('folder')">{{ t('knowledge.pickFolder') }}</el-button>
    </div>
    <p>{{ t('knowledge.hint') }}</p>
    <BatchLinkList v-if="batch && canEdit" :library="library" :selections="batch" :documents="documents"
                   @preview="previewNode" @finished="loadDocuments(true)" @close="batch = null"
                   @view-batch="emit('view-batch', $event)" />
    <section class="documents" :aria-label="t('knowledge.indexedDocuments')">
      <div class="row">
        <h4>{{ t('knowledge.indexedDocuments') }}</h4>
        <el-button text :loading="documentsLoading" :disabled="busy" @click="refreshDocuments">{{ t('knowledge.reloadDocuments') }}</el-button>
      </div>
      <div class="document-filters" role="group" :aria-label="t('knowledge.indexedDocuments')">
        <el-select v-model="documentStatus" size="small" :aria-label="t('knowledge.statusFilter')" @change="loadDocuments(true)">
          <el-option value="" :label="t('knowledge.allStatuses')" />
          <el-option value="active" :label="t('knowledge.status_active')" />
          <el-option value="building" :label="t('knowledge.status_building')" />
        </el-select>
        <el-select v-model="documentFormat" size="small" :aria-label="t('knowledge.formatFilter')" @change="loadDocuments(true)">
          <el-option value="" :label="t('knowledge.allFormats')" />
          <el-option value="pdf" :label="t('knowledge.format_pdf')" />
          <el-option value="text" :label="t('knowledge.format_text')" />
          <el-option value="markdown" :label="t('knowledge.format_markdown')" />
        </el-select>
      </div>
      <el-alert v-if="documentsFailed" type="error" :title="t('knowledge.documentsFailed')" :closable="false" />
      <el-empty v-else-if="!documentsLoading && !documents.length" :description="t('knowledge.documentsEmpty')" :image-size="60" />
      <div v-for="document in documents" :key="document.engine_id + ':' + document.item_id" class="document-row">
        <button class="document" :aria-pressed="selection?.identity?.locator === document.locator"
                :disabled="busy || !!batch || document.status !== 'active'"
                @click="selectListed(document); previewListed(document)">
          <span class="document-name">{{ document.name }}</span>
          <span class="document-source">{{ t('knowledge.engineNumber', { id: document.engine_id }) }} · {{ t('knowledge.itemNumber', { id: document.item_id }) }}</span>
          <el-tag v-if="document.directory_name" size="small">{{ document.directory_name }}</el-tag>
          <el-tag size="small" :type="document.status === 'active' ? 'success' : 'warning'">
            {{ t('knowledge.status_' + document.status) }}
          </el-tag>
        </button>
        <el-button v-if="canEdit && document.generation" text size="small" :disabled="busy || !!batch || document.status !== 'active'" @click="openDirectoryDialog(document)">
          {{ t('knowledge.setDirectory') }}
        </el-button>
      </div>
      <el-button v-if="documentCursor" class="more" :loading="documentsLoading" @click="loadDocuments(false)">
        {{ t('knowledge.loadMoreDocuments') }}
      </el-button>
    </section>
    <el-dialog v-model="picking" destroy-on-close :title="t(folderMode ? 'knowledge.pickFolder' : multiple ? 'knowledge.batchLink' : 'knowledge.choose')" width="min(960px, 96vw)">
      <p v-if="folderMode">{{ t('knowledge.folderHint', { limit: batchLimit }) }}</p>
      <el-form label-position="top">
        <ResourceTreePicker v-model="draft" :multiple="multiple" :max-selections="batchLimit" :disabled="discovering"
          :mode="folderMode ? 'node' : 'item'" :engine-filter="documentEngine" :node-filter="documentNodeVisible"
          :selectable-filter="folderMode ? selectableFolder : selectableDocument" search-selectable-only
          engine-multiple select-all-engines-by-default :show-engine-selector="false"
          defer-engine-roots :default-expand-root="false"
          :engine-label="t('knowledge.engine')" :engine-placeholder="t('knowledge.engineHint')"
          :title="t('knowledge.metadata')" :search-placeholder="t('knowledge.find')"
          :search-empty-text="t('knowledge.noSource')" :show-selection-summary="false" tree-height="520px"
          @node-click="pickerMode === 'single' && previewNode($event)" />
      </el-form>
      <p v-if="folderMode && draft">{{ draft.display.engine_name }} · {{ draft.display.path }}</p>
      <el-alert v-if="folderNotice" :type="folderNotice === 'folderEmpty' ? 'info' : 'warning'"
                :title="t('knowledge.' + folderNotice, { limit: batchLimit })" :closable="false" />
      <template #footer>
        <el-button @click="picking = false">{{ t('knowledge.cancel') }}</el-button>
        <el-button v-if="folderMode" type="primary" :loading="discovering" :disabled="!canEdit || !draft" @click="reviewFolder">
          {{ t(discovering ? 'knowledge.discoveringFolder' : 'knowledge.reviewFolder') }}
        </el-button>
        <el-button v-else-if="multiple" type="primary" :disabled="!canEdit || !draft.length" @click="select(draft)">
          {{ t('knowledge.reviewBatch', { count: draft.length }) }}
        </el-button>
        <el-button v-else type="primary" :disabled="!draft" @click="select(null)">{{ t('knowledge.select') }}</el-button>
      </template>
    </el-dialog>
    <el-dialog v-model="directoryDialogVisible" :title="t('knowledge.directoryBinding')" width="min(440px, 92vw)"
               :close-on-click-modal="false" :close-on-press-escape="!directorySaving" :show-close="!directorySaving">
      <el-form label-position="top">
        <el-form-item :label="directoryTarget?.name || t('knowledge.documentDirectory')">
          <el-select v-model="directoryDraft" clearable filterable :placeholder="t('knowledge.noDirectory')"
                     :loading="directoryLoading" :disabled="directorySaving">
            <el-option v-for="directory in directoryOptions" :key="directory.id" :value="directory.id" :label="directory.path" />
          </el-select>
        </el-form-item>
        <el-alert v-if="directoryBindingFailed" type="error" :title="t('knowledge.directoryBindingFailed')" :closable="false" />
      </el-form>
      <template #footer>
        <el-button :disabled="directorySaving" @click="directoryDialogVisible = false">{{ t('knowledge.cancel') }}</el-button>
        <el-button type="primary" :loading="directorySaving" @click="saveDirectoryBinding">{{ t('knowledge.saveDirectory') }}</el-button>
      </template>
    </el-dialog>
    <el-dialog v-model="previewVisible" destroy-on-close :title="previewTitle" width="min(960px, 96vw)"
               @closed="closePreview">
      <el-skeleton v-if="previewLoading" :rows="8" animated />
      <template v-else-if="previewError">
        <el-alert type="error" :title="t('knowledge.' + previewError)" :closable="false" show-icon />
        <SourceReadRequest v-if="previewError === 'sourceAuthorizationRequired'" :key="previewLocator"
                           :library="library" :locator="previewLocator" :name="previewTitle" />
      </template>
      <DocumentPreview v-else-if="previewData" :data="previewData" />
      <el-empty v-else :description="t('knowledge.previewEmpty')" />
    </el-dialog>
    <template v-if="selection">
      <div class="row" v-if="canMaintainSelection">
        <el-button v-if="!generation" :disabled="busy" @click="pending = 'link'">{{ t('knowledge.link') }}</el-button>
        <template v-else>
          <GitSyncDialog v-if="selection.gitSource" :key="library + ':' + selection.identity.locator + ':' + generation"
                         :library="library" :locator="selection.identity.locator" :generation="generation"
                         :name="selection.display.label" :disabled="busy" />
          <el-button v-if="selection.gitSource" :disabled="busy" @click="toggleGitRefresh">
            {{ t(followGit ? 'knowledge.stopGitRefresh' : 'knowledge.followGit') }}
          </el-button>
          <el-button :disabled="busy" @click="pending = 'refresh'">{{ t('knowledge.refresh') }}</el-button>
          <el-button :disabled="busy" type="danger" plain @click="pending = 'unlink'">{{ t('knowledge.unlink') }}</el-button>
        </template>
      </div>
    </template>
    <form class="row search" @submit.prevent="search">
      <el-input v-model="query" :placeholder="t('knowledge.query')" clearable maxlength="1024" :disabled="busy" />
      <el-select v-model="searchFormat" clearable size="small" :aria-label="t('knowledge.searchFormatFilter')"
                 :placeholder="t('knowledge.allFormats')" :disabled="busy">
        <el-option value="pdf" :label="t('knowledge.format_pdf')" />
        <el-option value="text" :label="t('knowledge.format_text')" />
        <el-option value="markdown" :label="t('knowledge.format_markdown')" />
      </el-select>
      <el-select v-model="searchStatus" clearable size="small" :aria-label="t('knowledge.searchStatusFilter')"
                 :placeholder="t('knowledge.allStatuses')" :disabled="busy">
        <el-option value="active" :label="t('knowledge.status_active')" />
      </el-select>
      <el-tree-select v-model="searchDirectory" clearable filterable lazy check-strictly size="small"
                      :aria-label="t('knowledge.searchDirectoryFilter')" :placeholder="t('knowledge.allDirectories')"
                      :props="directoryFilterTreeProps" :load="loadDirectoryFilterNode"
                      :disabled="busy" />
      <el-button native-type="submit" type="primary" :icon="Search" :disabled="busy || !query.trim()">{{ t('knowledge.search') }}</el-button>
    </form>
    <el-alert v-if="message" :type="failed ? 'error' : 'info'" :title="t('knowledge.' + message)" :closable="false" show-icon />
    <SourceReadRequest v-if="message === 'sourceAuthorizationRequired' && selection"
                       :key="selection.identity.locator" :library="library"
                       :locator="selection.identity.locator" :name="selection.display.label" />
    <el-progress v-if="busy" :percentage="100" :indeterminate="true" :show-text="false" />
    <article v-for="hit in hits" :key="hit.engine_id + ':' + hit.item_id + ':' + hit.generation + ':' + hit.part">
      <div class="row">
        <div>
          <el-tag>{{ hit.page != null ? t('knowledge.page', { page: hit.page }) : t('knowledge.lines', { start: hit.line_start, end: hit.line_end }) }}</el-tag>
          <small class="hit-source">{{ hitSource(hit) }}</small>
        </div>
        <el-button type="primary" link :disabled="busy" @click="open(hit)">{{ t('knowledge.citation') }}</el-button>
      </div>
      <p>{{ hit.text }}</p>
    </article>
    <el-button v-if="searchCursor" class="more" :loading="busy" @click="loadMoreSearch">{{ t('knowledge.loadMoreSearch') }}</el-button>
    <el-dialog v-if="pending && canMaintainSelection" :model-value="true" :title="t('knowledge.' + pending)"
               width="min(460px, 94vw)" @close="pending = ''">
      {{ t('knowledge.' + pending + 'Warning', { name: selection.display.label }) }}
      <template #footer>
        <el-button @click="pending = ''">{{ t('knowledge.cancel') }}</el-button>
        <el-button type="primary" @click="confirm">{{ t('knowledge.' + pending) }}</el-button>
      </template>
    </el-dialog>
    <el-dialog :model-value="!!pdfUrl" :title="t('knowledge.citation')" width="min(960px, 96vw)"
               destroy-on-close @close="closePdf">
      <iframe v-if="pdfUrl" :src="pdfUrl" :title="t('knowledge.citation')" />
    </el-dialog>
    <el-dialog :model-value="!!textCitation" :title="t('knowledge.citation')" width="min(760px, 96vw)"
               destroy-on-close @close="textCitation = ''">
      <p class="citation-text">{{ textCitation }}</p>
    </el-dialog>
  </div>
</template>

<script setup>
import { computed, ref, onBeforeUnmount, onMounted, toRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { FolderOpened, Search } from '@element-plus/icons-vue'
import { ResourceTreePicker, createLatestRequestScope, documentCapabilityFacts, isDocumentReadableStorageEngine, getResourceTreeNode } from '@common-ui'
import DocumentPreview from '@common-ui/components/previews/DocumentPreview.vue'
import { libraries, linkDocument } from '../api/libraries'
import GitSyncDialog from './GitSyncDialog.vue'
import BatchLinkList from './BatchLinkList.vue'
import { knowledgeSource } from '../api/source'
import SourceReadRequest from './SourceReadRequest.vue'
import { parseLocatorSafe } from '../../../../common-frontend/basic/src/types/resourceLocator.js'
import { documentPath, documentPathFromIds } from '../document'
import { invalidatesSearchResults, knowledgeActionMessage, searchErrorMessage } from '../errorMessages'
import { sourcePreviewError } from '../sourceReadRequest'
import { buildSearchPayload, mergeSearchHits } from '../searchFilters'
import { batchLimit, discoverFolderDocuments, selectableDocument, selectableFolder, supportedFormats } from '../folderDocuments'

const emit = defineEmits(['view-batch'])
const props = defineProps({ library: { type: String, required: true }, canEdit: Boolean })
const { t } = useI18n()
const canEdit = toRef(props, 'canEdit')
const scope = createLatestRequestScope(), documentsScope = createLatestRequestScope(), previewScope = createLatestRequestScope(), directoryScope = createLatestRequestScope()
const draft = ref(null), selection = ref(null), picking = ref(false)
const pickerMode = ref('single'), batch = ref(null)
const multiple = computed(() => pickerMode.value === 'multiple')
const folderMode = computed(() => pickerMode.value === 'folder')
const discoveryScope = createLatestRequestScope()
const discovering = ref(false), folderNotice = ref('')
const followGit = ref(false)
const query = ref(''), message = ref(''), failed = ref(false), busy = ref(false)
const hits = ref([]), pdfUrl = ref(''), textCitation = ref(''), generation = ref('')
const canMaintainSelection = computed(() => canEdit.value && !!selection.value &&
  (!selection.value.listed || !!generation.value))
const documents = ref([]), documentCursor = ref(null), documentsLoading = ref(false), documentsFailed = ref(false)
const directoryDialogVisible = ref(false), directoryTarget = ref(null), directoryDraft = ref('')
const searchFormat = ref(''), searchStatus = ref(''), searchDirectory = ref('')
const searchCursor = ref('')
const documentStatus = ref(''), documentFormat = ref('')
const directoryOptions = ref([]), directoryLoading = ref(false), directorySaving = ref(false), directoryBindingFailed = ref(false)
const previewVisible = ref(false), previewLoading = ref(false), previewError = ref(''), previewData = ref(null), previewTitle = ref('')
const previewLocator = ref('')
const directoryFilterTreeProps = { value: 'id', label: 'name', children: 'children', isLeaf: 'leaf' }
let previewObjectUrl = ''
const documentEngine = engine => isDocumentReadableStorageEngine(engine)
const documentNodeVisible = (node, context) => {
  // A visible ancestor (e.g. a Git ref or NFS root) can be expanded without
  // itself being eligible for a recursive review.
  if (folderMode.value) return Boolean(context.locator.nodeId)
  return !['object', 'file'].includes(context.locator.type) || selectableDocument(node, context)
}
const selectionFormat = item => item.raw?.node ? documentCapabilityFacts(item.raw.node).format : item.resource.format
const previewTitleFor = node => node?.label || node?.metadata?.name || t('knowledge.preview')
function choose(mode) {
  pickerMode.value = mode
  draft.value = multiple.value ? [] : null
  picking.value = true
}
function revokePreviewObjectUrl() {
  if (previewObjectUrl) {
    URL.revokeObjectURL(previewObjectUrl)
    previewObjectUrl = ''
  }
}
function closePreview() {
  previewScope.invalidate()
  revokePreviewObjectUrl()
  previewData.value = null
  previewError.value = ''
  previewLoading.value = false
}
function bytesFromResponse(value) {
  if (value instanceof ArrayBuffer) return new Uint8Array(value)
  if (ArrayBuffer.isView(value)) return new Uint8Array(value.buffer, value.byteOffset, value.byteLength)
  throw new Error('invalid_preview_payload')
}
async function previewNode(node) {
  const { format } = documentCapabilityFacts(node)
  const locator = node?.locator
  const parsed = parseLocatorSafe(locator)
  if (!locator || !['object', 'file'].includes(parsed.type) || !parsed.itemId || !parsed.engineId || !supportedFormats.has(format)) return
  const storageRef = parsed.path.join('/')
  if (!storageRef) return
  const ticket = previewScope.invalidate()
  revokePreviewObjectUrl()
  previewTitle.value = previewTitleFor(node)
  previewVisible.value = true
  previewLoading.value = true
  previewError.value = ''
  previewData.value = null
  previewLocator.value = locator
  try {
    const response = await previewScope.request(options => knowledgeSource.get('/knowledge/source-stream', {
      ...options,
      responseType: 'arraybuffer',
      params: { locator, storage_ref: storageRef }
    }))
    if (!previewScope.current(ticket)) return
    const bytes = bytesFromResponse(response)
    const content = format === 'pdf'
      ? { kind: 'pdf', url: (previewObjectUrl = URL.createObjectURL(new Blob([bytes], { type: 'application/pdf' }))), metadata: { format } }
      : { kind: format, text: new TextDecoder('utf-8', { fatal: true }).decode(bytes), metadata: { format } }
    previewData.value = { object: { path: storageRef, name: node.label, content } }
  } catch (error) {
    if (previewScope.current(ticket)) {
      previewError.value = sourcePreviewError(error)
    }
  } finally {
    if (previewScope.current(ticket)) previewLoading.value = false
  }
}
async function reviewFolder() {
  if (!canEdit.value || !draft.value || discovering.value) return
  const ticket = discoveryScope.invalidate()
  discovering.value = true
  folderNotice.value = ''
  try {
    const rows = await discoveryScope.request(({ signal }) => discoverFolderDocuments(
      props.library, draft.value, (id, locator) => getResourceTreeNode('/api/v1/meta', id, locator), signal
    ))
    if (!discoveryScope.current(ticket) || !canEdit.value || !picking.value) return
    if (!rows.length) folderNotice.value = 'folderEmpty'
    else select(rows)
  } catch (error) {
    if (!discoveryScope.current(ticket)) return
    if ([401, 403, 404].includes(error?.response?.status)) {
      picking.value = false
      draft.value = null
      refreshDocuments()
      failed.value = true
      message.value = 'folderIncomplete'
      return
    }
    folderNotice.value = error?.message === 'folderLimit' ? 'folderLimit' : 'folderIncomplete'
  } finally {
    if (discoveryScope.current(ticket)) discovering.value = false
  }
}
function select(rows) {
  if (busy.value || !draft.value || (rows && (!canEdit.value || !rows.length))) return
  scope.invalidate()
  clearDocumentContext()
  const listed = !rows && documents.value.find(doc => doc.locator === draft.value.identity.locator)
  if (listed) selectListed(listed)
  else selection.value = rows ? null : draft.value
  batch.value = rows
  query.value = ''
  picking.value = false
}
function previewListed(document) {
  if (!document?.locator) return
  return previewNode({
    locator: document.locator,
    label: document.name,
    metadata: { format: document.format || 'pdf' }
  })
}
function selectListed(document) {
  scope.invalidate()
  closePdf()
  textCitation.value = ''
  selection.value = {
    identity: { locator: document.locator },
    listed: true,
    gitSource: document.git_source === true && !!document.generation,
    display: { label: document.name, engine_name: t('knowledge.engineNumber', { id: document.engine_id }), path: document.name },
    resource: { format: document.format || 'pdf' }
  }
  query.value = message.value = ''
  searchCursor.value = ''
  generation.value = document.generation || ''
  hits.value = []
}
function clearDocumentContext() {
  selection.value = null
  pending.value = generation.value = message.value = searchCursor.value = ''
  hits.value = []
  closeCitation()
}
function refreshDocuments() {
  // A manual refresh starts a new visibility check. The old selection and
  // search hits can belong to documents the user can no longer see.
  clearDocumentContext()
  return loadDocuments(true)
}
async function loadDocuments(reset) {
  const ticket = documentsScope.invalidate()
  documentsLoading.value = true
  documentsFailed.value = false
  if (reset) {
    documents.value = []
    documentCursor.value = null
  }
  try {
    const params = { limit: 20 }
    if (documentStatus.value) params.status = documentStatus.value
    if (documentFormat.value) params.format = documentFormat.value
    if (!reset && documentCursor.value) params.cursor = documentCursor.value
    const result = await documentsScope.request(options => libraries.get(`${props.library}/documents`, { ...options, params }))
    if (!documentsScope.current(ticket)) return
    documents.value = reset ? result.data : documents.value.concat(result.data)
    documentCursor.value = result.page?.next_cursor || null
  } catch {
    if (documentsScope.current(ticket)) documentsFailed.value = true
  } finally {
    if (documentsScope.current(ticket)) documentsLoading.value = false
  }
}
async function loadDirectoryOptions() {
  const result = []
  const queue = [{ parent: null, prefix: '' }]
  while (queue.length) {
    const current = queue.shift()
    const params = current.parent ? { parent: current.parent } : undefined
    const rows = await directoryScope.request(options => libraries.get(`${props.library}/directories`, { ...options, params }))
    for (const row of rows) {
      const path = current.prefix ? `${current.prefix} / ${row.name}` : row.name
      result.push({ id: row.id, path })
      queue.push({ parent: row.id, prefix: path })
    }
  }
  return result
}
async function loadDirectoryFilterNode(node, resolve) {
  const parent = node.level === 0 ? null : node.data.id
  try {
    const params = parent ? { parent } : undefined
    const rows = await directoryScope.request(options => libraries.get(`${props.library}/directories`, { ...options, params }))
    resolve(rows.map(row => ({ id: String(row.id), name: row.name, leaf: false })))
  } catch {
    resolve([])
  }
}
async function openDirectoryDialog(document) {
  if (!canEdit.value || !document) return
  directoryTarget.value = document
  directoryDraft.value = document.directory || ''
  directoryBindingFailed.value = false
  directoryDialogVisible.value = true
  directoryLoading.value = true
  const ticket = directoryScope.invalidate()
  try {
    const result = await loadDirectoryOptions()
    if (directoryScope.current(ticket)) {
      directoryOptions.value = result
    }
  } catch {
    if (directoryScope.current(ticket)) directoryBindingFailed.value = true
  } finally {
    if (directoryScope.current(ticket)) directoryLoading.value = false
  }
}
async function saveDirectoryBinding() {
  const document = directoryTarget.value
  if (!document || !canEdit.value || directorySaving.value) return
  directorySaving.value = true
  directoryBindingFailed.value = false
  const path = documentPathFromIds(props.library, document.engine_id, document.item_id)
  const ticket = directoryScope.invalidate()
  try {
    if (directoryDraft.value) {
      await directoryScope.request(options => libraries.put(path + '/directory', { directory: Number(directoryDraft.value) }, options))
    } else {
      await directoryScope.request(options => libraries.delete(path + '/directory', options))
    }
    if (directoryScope.current(ticket)) {
      directoryDialogVisible.value = false
      await loadDocuments(true)
    }
  } catch {
    if (directoryScope.current(ticket)) directoryBindingFailed.value = true
  } finally {
    if (directoryScope.current(ticket)) directorySaving.value = false
  }
}
function closePdf() {
  if (pdfUrl.value) URL.revokeObjectURL(pdfUrl.value.split('#')[0])
  pdfUrl.value = ''
}
function closeCitation() {
  closePdf()
  textCitation.value = ''
}
async function run(action, work) {
  if (!selection.value || busy.value) return
  const path = documentPath(props.library, selection.value.identity.locator)
  return execute(action, path, work, async result => {
    searchCursor.value = ''
    if (action === 'followGit') {
      if (!result?.generation) throw new Error('missing_generation')
      if (generation.value === result.generation) {
        message.value = 'gitCurrent'
        return
      }
      message.value = 'gitRefreshed'
    } else {
      message.value = action === 'unlink' ? 'unlinked' : 'linked'
    }
    generation.value = result?.generation || ''
    await loadDocuments(true)
    if (action === 'unlink') selection.value = null
  })
}
async function execute(action, path, work, onSuccess, append = false) {
  if (busy.value) return
  const ticket = scope.invalidate()
  busy.value = true
  message.value = ''
  failed.value = false
  closeCitation()
  if (action !== 'citation' && !append) hits.value = []
  try {
    const result = await scope.request(options => work(path, options))
    if (!scope.current(ticket)) return
    if (action === 'citation' && result.kind === 'text') {
      textCitation.value = result.text
    } else if (action === 'citation') {
      if (result.blob.type !== 'application/pdf') throw new Error('invalid_pdf')
      pdfUrl.value = URL.createObjectURL(result.blob) + '#page=' + result.page
    } else if (action === 'search') {
      const page = Array.isArray(result) ? { data: result, page: {} } : result
      const pageHits = Array.isArray(page?.data) ? page.data : []
      hits.value = append ? mergeSearchHits(hits.value, page) : pageHits
      searchCursor.value = page?.page?.next_cursor || ''
      if (page?.page?.stale_index) message.value = 'staleIndex'
      else if (!hits.value.length) message.value = 'noHits'
      // Only a fresh picker selection may use a matching hit. A listed row
      // with a withheld maintenance version must stay read-only.
      if (canEdit.value && selection.value && !selection.value.listed && !generation.value) {
        const selected = documentPath(props.library, selection.value.identity.locator)
        const match = pageHits.find(hit => documentPathFromIds(props.library, hit.engine_id, hit.item_id) === selected)
        if (match) generation.value = match.generation
      }
    }
    if (onSuccess) await onSuccess(result)
    return scope.current(ticket)
  } catch (error) {
    if (!scope.current(ticket)) return
    if (!append || invalidatesSearchResults(error)) {
      hits.value = []
      searchCursor.value = ''
    }
    failed.value = true
    const scopedToSelection = action !== 'search' && action !== 'citation'
    message.value = scopedToSelection ? knowledgeActionMessage(error) : searchErrorMessage(error, action === 'citation')
  } finally {
    if (scope.current(ticket)) busy.value = false
  }
}
const pending = ref('')
function toggleGitRefresh() {
  if (followGit.value) {
    followGit.value = false
    message.value = ''
  } else pending.value = 'followGit'
}
async function confirm() {
  const action = pending.value
  pending.value = ''
  if (!action || !canMaintainSelection.value) return
  followGit.value = action === 'followGit'
  await maintain(action)
}
async function maintain(action) {
  const conditional = action === 'followGit'
  if (!canMaintainSelection.value || (conditional && !selection.value.gitSource)) return false
  const ok = await run(action, (path, options) => {
    const format = selectionFormat(selection.value)
    if (action === 'link') return linkDocument(path, format, options)
    const text = ['text', 'markdown'].includes(format)
    const collection = text ? '/text-generations/' : '/generations/'
    const revision = path + collection + encodeURIComponent(generation.value)
    if (action === 'unlink') return libraries.delete(revision, options)
    const params = conditional ? { if_git_changed: true } : undefined
    return libraries.post(revision + '/refresh', null, { ...options, params, timeout: 120000 })
  })
  if (!ok) followGit.value = false
  return ok
}
async function search() {
  if (busy.value || !query.value.trim()) return
  if (followGit.value && !await maintain('followGit')) return
  searchCursor.value = ''
  const payload = buildSearchPayload(query.value, {
    format: searchFormat.value,
    status: searchStatus.value,
    directory: searchDirectory.value,
  })
  payload.limit = 20
  return execute('search', `/${props.library}`, (path, options) => libraries.post(path + '/search/page', payload, options))
}
function loadMoreSearch() {
  if (!query.value.trim() || busy.value || !searchCursor.value) return
  const payload = buildSearchPayload(query.value, {
    format: searchFormat.value,
    status: searchStatus.value,
    directory: searchDirectory.value,
  })
  payload.limit = 20
  payload.cursor = searchCursor.value
  return execute('search', `/${props.library}`, (path, options) => libraries.post(path + '/search/page', payload, options), null, true)
}

function open(hit) {
  const path = documentPathFromIds(props.library, hit.engine_id, hit.item_id)
  if (['text', 'markdown'].includes(hit.format)) {
    return execute('citation', path, async (path, options) => {
      const result = await libraries.get(path + '/text-generations/' + encodeURIComponent(hit.generation) + '/citations/' + hit.part, options)
      return { kind: 'text', text: result.text }
    })
  }
  return execute('citation', path, async (path, options) => ({
    blob: await libraries.get(path + '/generations/' + encodeURIComponent(hit.generation) + '/citations/' + hit.part,
      { ...options, responseType: 'blob' }),
    page: hit.page
  }))
}
function hitSource(hit) {
  const document = documents.value.find(row => row.engine_id === hit.engine_id && row.item_id === hit.item_id)
  return document?.name || `${t('knowledge.engineNumber', { id: hit.engine_id })} · ${t('knowledge.itemNumber', { id: hit.item_id })}`
}
onMounted(() => loadDocuments(true))
watch([picking, draft], () => {
  discoveryScope.invalidate()
  discovering.value = false
  folderNotice.value = ''
}, { flush: 'sync' })
watch([selection, canEdit], () => {
  followGit.value = false
  pending.value = ''
}, { flush: 'sync' })
watch(canEdit, allowed => {
  if (!allowed) {
    directoryDialogVisible.value = false
    batch.value = null
    if (multiple.value || folderMode.value) picking.value = false
  }
})
watch(() => props.library, () => {
  picking.value = false
  batch.value = null
  scope.invalidate()
  clearDocumentContext()
  searchFormat.value = searchStatus.value = searchDirectory.value = ''
  loadDocuments(true)
})
onBeforeUnmount(() => { discoveryScope.dispose(); scope.dispose(); documentsScope.dispose(); previewScope.dispose(); directoryScope.dispose(); closeCitation(); closePreview() })
</script>
<style scoped>
.panel { border-top: 1px solid var(--addp-border-color); margin-top: 18px; padding-top: 20px; }
.document-filters { display: flex; gap: 8px; margin: 10px 0 2px; flex-wrap: wrap; }
.document-filters .el-select { width: 140px; }
.documents { margin: 16px 0 20px; padding: 14px; border: 1px solid var(--addp-border-color); border-radius: 8px; }
.documents h4 { margin: 0; font-size: 14px; }
.document-row { display: flex; align-items: center; gap: 8px; margin-top: 8px; }
.document { display: flex; flex: 1; width: 100%; align-items: center; justify-content: space-between; gap: 12px; padding: 10px; border: 1px solid var(--addp-border-color); border-radius: 6px; background: transparent; color: inherit; text-align: left; cursor: pointer; font: inherit; }
.document:hover, .document[aria-pressed=true] { color: var(--el-color-primary); background: var(--el-color-primary-light-9); }
.document:disabled { cursor: default; opacity: .72; }
.document-name { min-width: 0; overflow-wrap: anywhere; }
.document-source { color: var(--addp-text-secondary); font-size: 12px; margin-left: auto; }
.more { width: 100%; margin-top: 10px; }
.row { display: flex; gap: 10px; align-items: center; justify-content: space-between; flex-wrap: wrap; }
.name { min-width: 0; flex: 1 1 210px; overflow-wrap: anywhere; }
h3 { margin: 0; font-size: 16px; }
small, p { color: var(--addp-text-secondary); }
.hit-source { margin-left: 10px; }
p { line-height: 1.7; font-size: 14px; }
.search { margin: 18px 0; flex-wrap: wrap; }
.search .el-input { flex: 1 1 260px; }
.search .el-select { width: 150px; }
article { margin-top: 14px; padding: 16px; border-radius: 8px; border: 1px solid var(--addp-border-color); }
article p { white-space: pre-wrap; overflow-wrap: anywhere; color: var(--addp-text-primary); margin-bottom: 0; }
iframe { width: 100%; height: 68vh; border: 0; }
</style>

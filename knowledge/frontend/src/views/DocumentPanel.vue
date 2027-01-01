<template>
  <div class="panel">
    <div class="row">
      <div class="name">
        <h3>{{ selection?.display.label || t('knowledge.pick') }}</h3>
        <small v-if="selection">{{ selection.display.engine_name }} · {{ selection.display.path }}</small>
      </div>
      <el-button :icon="FolderOpened" :disabled="busy" @click="choose">{{ t('knowledge.choose') }}</el-button>
    </div>
    <p>{{ t('knowledge.hint') }}</p>
    <section class="documents" :aria-label="t('knowledge.indexedDocuments')">
      <div class="row">
        <h4>{{ t('knowledge.indexedDocuments') }}</h4>
        <el-button text :loading="documentsLoading" @click="loadDocuments(true)">{{ t('knowledge.reloadDocuments') }}</el-button>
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
                :disabled="document.status !== 'active'"
                @click="selectListed(document); previewListed(document)">
          <span class="document-name">{{ document.name }}</span>
          <span class="document-source">{{ t('knowledge.engineNumber', { id: document.engine_id }) }} · {{ t('knowledge.itemNumber', { id: document.item_id }) }}</span>
          <el-tag v-if="document.directory_name" size="small">{{ document.directory_name }}</el-tag>
          <el-tag size="small" :type="document.status === 'active' ? 'success' : 'warning'">
            {{ t('knowledge.status_' + document.status) }}
          </el-tag>
        </button>
        <el-button v-if="canEdit" text size="small" :disabled="document.status !== 'active'" @click="openDirectoryDialog(document)">
          {{ t('knowledge.setDirectory') }}
        </el-button>
      </div>
      <el-button v-if="documentCursor" class="more" :loading="documentsLoading" @click="loadDocuments(false)">
        {{ t('knowledge.loadMoreDocuments') }}
      </el-button>
    </section>
    <el-dialog v-model="picking" destroy-on-close :title="t('knowledge.choose')" width="min(960px, 96vw)">
      <el-form label-position="top">
      <ResourceTreePicker v-model="draft" mode="item" :engine-filter="documentEngine" :node-filter="documentNodeVisible"
          :selectable-filter="selectableDocument" search-selectable-only
          engine-multiple select-all-engines-by-default :show-engine-selector="false"
          defer-engine-roots :default-expand-root="false"
          :engine-label="t('knowledge.engine')" :engine-placeholder="t('knowledge.engineHint')"
          :title="t('knowledge.metadata')" :search-placeholder="t('knowledge.find')"
          :search-empty-text="t('knowledge.noSource')" :show-selection-summary="false" tree-height="520px"
          @node-click="previewNode" />
      </el-form>
      <template #footer>
        <el-button @click="picking = false">{{ t('knowledge.cancel') }}</el-button>
        <el-button type="primary" :disabled="!draft" @click="select">{{ t('knowledge.select') }}</el-button>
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
      <el-alert v-else-if="previewError" type="error" :title="previewAuthorizationRequired ? t('knowledge.sourceAuthorizationRequired') : previewSourceUnavailable ? t('knowledge.sourceUnavailable') : t('knowledge.previewFailed')" :closable="false" show-icon />
      <div v-if="previewAuthorizationRequired" class="source-read-request">
        <el-button type="primary" :loading="sourceReadRequestBusy" @click="requestSourceReadAccess">
          {{ t('knowledge.requestSourceRead') }}
        </el-button>
        <el-button v-if="sourceReadRequestId" text :loading="sourceReadRequestBusy" @click="refreshSourceReadRequest">
          {{ t('knowledge.refreshSourceReadRequest') }}
        </el-button>
        <el-button v-if="sourceReadRequestStatus === 'pending'" text :loading="sourceReadRequestBusy" @click="cancelSourceReadAccess">
          {{ t('knowledge.cancelSourceReadRequest') }}
        </el-button>
        <p class="source-read-request-status">{{ sourceReadRequestStatusText }}</p>
      </div>
      <DocumentPreview v-else-if="previewData" :data="previewData" />
      <el-empty v-else :description="t('knowledge.previewEmpty')" />
    </el-dialog>
    <template v-if="selection">
      <div class="row" v-if="canEdit">
        <el-button v-if="!generation" :disabled="busy" @click="pending = 'link'">{{ t('knowledge.link') }}</el-button>
        <template v-else>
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
    <div v-if="message === 'sourceAuthorizationRequired'" class="source-read-request">
      <el-button type="primary" :loading="sourceReadRequestBusy" @click="requestSourceReadAccess">
        {{ t('knowledge.requestSourceRead') }}
      </el-button>
      <el-button v-if="sourceReadRequestId" text :loading="sourceReadRequestBusy" @click="refreshSourceReadRequest">
        {{ t('knowledge.refreshSourceReadRequest') }}
      </el-button>
      <el-button v-if="sourceReadRequestStatus === 'pending'" text :loading="sourceReadRequestBusy" @click="cancelSourceReadAccess">
        {{ t('knowledge.cancelSourceReadRequest') }}
      </el-button>
      <p class="source-read-request-status">{{ sourceReadRequestStatusText }}</p>
    </div>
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
    <el-dialog v-if="pending && canEdit" :model-value="true" :title="t('knowledge.' + pending)"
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
import { computed, ref, onBeforeUnmount, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { FolderOpened, Search } from '@element-plus/icons-vue'
import { ResourceTreePicker, createLatestRequestScope, isDocumentReadableStorageEngine, isSearchableDocument } from '@common-ui'
import DocumentPreview from '@common-ui/components/previews/DocumentPreview.vue'
import { libraries } from '../api/libraries'
import { cancelSourceReadRequest, createSourceReadRequest, getSourceReadRequest, knowledgeSource } from '../api/source'
import { parseLocatorSafe } from '../../../../common-frontend/basic/src/types/resourceLocator.js'
import { documentPath, documentPathFromIds } from '../document'
import { useAuthStore } from '../store/auth'
import { invalidatesSearchResults, knowledgeActionMessage, searchErrorMessage } from '../errorMessages'
import { sourceReadAuthorizationRequired, sourceReadRequestStatusLabel, sourceUnavailable } from '../sourceReadRequest'
import { buildSearchPayload } from '../searchFilters'

const props = defineProps({ library: { type: String, required: true } })
const { t } = useI18n()
const auth = useAuthStore()
const canEdit = computed(() => auth.hasPermission('knowledge.library.update'))
const scope = createLatestRequestScope(), documentsScope = createLatestRequestScope(), previewScope = createLatestRequestScope(), directoryScope = createLatestRequestScope()
const draft = ref(null), selection = ref(null), picking = ref(false)
const query = ref(''), message = ref(''), failed = ref(false), busy = ref(false)
const hits = ref([]), pdfUrl = ref(''), textCitation = ref(''), generation = ref('')
const documents = ref([]), documentCursor = ref(null), documentsLoading = ref(false), documentsFailed = ref(false)
const directoryDialogVisible = ref(false), directoryTarget = ref(null), directoryDraft = ref('')
const searchFormat = ref(''), searchStatus = ref(''), searchDirectory = ref('')
const searchCursor = ref('')
const documentStatus = ref(''), documentFormat = ref('')
const directoryOptions = ref([]), directoryLoading = ref(false), directorySaving = ref(false), directoryBindingFailed = ref(false)
const previewVisible = ref(false), previewLoading = ref(false), previewError = ref(false), previewData = ref(null), previewTitle = ref('')
const previewAuthorizationRequired = ref(false), previewSourceUnavailable = ref(false)
const sourceReadRequestBusy = ref(false), sourceReadRequestId = ref(''), sourceReadRequestStatus = ref(''), sourceReadRequestContext = ref(null)
const directoryFilterTreeProps = { value: 'id', label: 'name', children: 'children', isLeaf: 'leaf' }
let previewObjectUrl = ''
const documentEngine = engine => isDocumentReadableStorageEngine(engine)
const supportedFormats = new Set(['pdf', 'text', 'markdown'])
const documentNodeVisible = (node, { locator }) => {
  if (!['object', 'file'].includes(locator.type)) return true
  return isSearchableDocument(node, { readerCapability: facts => supportedFormats.has(facts.format) })
}
const selectableDocument = (node, { locator }) => documentNodeVisible(node, { locator })
const selectionFormat = selection => selection?.resource?.format || selection?.raw?.node?.metadata?.format || 'pdf'
const previewFormat = node => String(node?.metadata?.format || '').trim().toLowerCase()
const previewTitleFor = node => node?.label || node?.metadata?.name || t('knowledge.preview')
function choose() {
  draft.value = null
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
  previewError.value = false
  previewAuthorizationRequired.value = false
  previewSourceUnavailable.value = false
  previewLoading.value = false
}
const sourceReadRequestStatusText = computed(() => {
  if (!sourceReadRequestStatus.value) return t('knowledge.sourceReadRequestHint')
  return t('knowledge.sourceReadRequestStatus_' + sourceReadRequestStatusLabel(sourceReadRequestStatus.value))
})
function setSourceReadRequestContext(locator, name = '') {
  if (locator && sourceReadRequestContext.value?.locator && sourceReadRequestContext.value.locator !== locator) {
    sourceReadRequestId.value = ''
    sourceReadRequestStatus.value = ''
  }
  sourceReadRequestContext.value = locator ? { locator, name } : null
}
function resetSourceReadRequest() {
  sourceReadRequestId.value = ''
  sourceReadRequestStatus.value = ''
  sourceReadRequestContext.value = null
}
async function requestSourceReadAccess() {
  const context = sourceReadRequestContext.value || (selection.value && {
    locator: selection.value.identity?.locator,
    name: selection.value.display?.label
  })
  if (!context?.locator || sourceReadRequestBusy.value) return
  sourceReadRequestBusy.value = true
  try {
    const result = await createSourceReadRequest({
      locator: context.locator,
      library: props.library,
      purpose: 'knowledge.read',
      reason: `用于知识库${props.library}中的文档预览、关联和检索${context.name ? `：${context.name}` : ''}`
    })
    sourceReadRequestId.value = result.request_id || ''
    sourceReadRequestStatus.value = sourceReadRequestStatusLabel(result.status)
  } catch (error) {
    const code = error?.response?.data?.error_code
    sourceReadRequestStatus.value = code === 'source_read_already_granted' ? 'approved' : 'unavailable'
  } finally {
    sourceReadRequestBusy.value = false
  }
}
async function refreshSourceReadRequest() {
  if (!sourceReadRequestId.value || sourceReadRequestBusy.value) return
  sourceReadRequestBusy.value = true
  try {
    const result = await getSourceReadRequest(sourceReadRequestId.value)
    sourceReadRequestStatus.value = sourceReadRequestStatusLabel(result.status)
  } finally {
    sourceReadRequestBusy.value = false
  }
}
async function cancelSourceReadAccess() {
  if (!sourceReadRequestId.value || sourceReadRequestBusy.value || sourceReadRequestStatus.value !== 'pending') return
  sourceReadRequestBusy.value = true
  try {
    const result = await cancelSourceReadRequest(sourceReadRequestId.value)
    sourceReadRequestStatus.value = sourceReadRequestStatusLabel(result.status)
  } finally {
    sourceReadRequestBusy.value = false
  }
}
function bytesFromResponse(value) {
  if (value instanceof ArrayBuffer) return new Uint8Array(value)
  if (ArrayBuffer.isView(value)) return new Uint8Array(value.buffer, value.byteOffset, value.byteLength)
  throw new Error('invalid_preview_payload')
}
async function previewNode(node) {
  const format = previewFormat(node)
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
  previewError.value = false
  previewAuthorizationRequired.value = false
  previewSourceUnavailable.value = false
  previewData.value = null
  setSourceReadRequestContext(locator, previewTitle.value)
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
      previewError.value = true
      previewAuthorizationRequired.value = sourceReadAuthorizationRequired(error)
      previewSourceUnavailable.value = sourceUnavailable(error)
    }
  } finally {
    if (previewScope.current(ticket)) previewLoading.value = false
  }
}
function select() {
  if (!draft.value) return
  scope.invalidate()
  closePdf()
  textCitation.value = ''
  resetSourceReadRequest()
  selection.value = draft.value
  query.value = message.value = generation.value = ''
  searchCursor.value = ''
  hits.value = []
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
  resetSourceReadRequest()
  selection.value = {
    identity: { locator: document.locator },
    display: { label: document.name, engine_name: t('knowledge.engineNumber', { id: document.engine_id }), path: document.name },
    resource: { format: document.format || 'pdf' }
  }
  query.value = message.value = ''
  searchCursor.value = ''
  generation.value = document.generation || ''
  hits.value = []
}
async function loadDocuments(reset) {
  const ticket = documentsScope.invalidate()
  documentsLoading.value = true
  documentsFailed.value = false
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
    generation.value = result?.generation || ''
    message.value = action === 'unlink' ? 'unlinked' : 'linked'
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
      hits.value = append ? hits.value.concat(pageHits) : pageHits
      searchCursor.value = page?.page?.next_cursor || ''
      if (pageHits.length && !append) generation.value = pageHits[0].generation
      else if (!hits.value.length) message.value = 'noHits'
    }
    if (onSuccess) await onSuccess(result)
  } catch (error) {
    if (!scope.current(ticket)) return
    if (!append || invalidatesSearchResults(error)) {
      hits.value = []
      searchCursor.value = ''
    }
    failed.value = true
    const scopedToSelection = action !== 'search' && action !== 'citation'
    message.value = scopedToSelection ? knowledgeActionMessage(error) : searchErrorMessage(error)
    if (scopedToSelection && message.value === 'sourceAuthorizationRequired') {
      setSourceReadRequestContext(selection.value?.identity?.locator, selection.value?.display?.label)
    }
  } finally {
    if (scope.current(ticket)) busy.value = false
  }
}
const pending = ref('')
async function confirm() {
  const action = pending.value
  pending.value = ''
  if (!action || !canEdit.value) return
  await run(action, (path, options) => {
    const text = ['text', 'markdown'].includes(selectionFormat(selection.value))
    const collection = text ? '/text-generations/' : '/generations/'
    const revision = path + collection + encodeURIComponent(generation.value)
    if (action === 'unlink') return libraries.delete(revision, options)
    const target = action === 'link' && text ? path + '/text-link' : action === 'link' ? path : revision + '/refresh'
    return libraries.post(target, null, { ...options, timeout: 120000 })
  })
}
function search() {
  if (!query.value.trim()) return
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
watch(() => props.library, () => {
  scope.invalidate()
  closePdf()
  textCitation.value = ''
  selection.value = null
  generation.value = ''
  hits.value = []
  searchFormat.value = searchStatus.value = searchDirectory.value = ''
  searchCursor.value = ''
  resetSourceReadRequest()
  loadDocuments(true)
})
onBeforeUnmount(() => { scope.dispose(); documentsScope.dispose(); previewScope.dispose(); directoryScope.dispose(); closeCitation(); closePreview() })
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
.source-read-request { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-top: 10px; }
.source-read-request-status { flex: 1 1 100%; margin: 0; }
p { line-height: 1.7; font-size: 14px; }
.search { margin: 18px 0; flex-wrap: wrap; }
.search .el-input { flex: 1 1 260px; }
.search .el-select { width: 150px; }
article { margin-top: 14px; padding: 16px; border-radius: 8px; border: 1px solid var(--addp-border-color); }
article p { white-space: pre-wrap; overflow-wrap: anywhere; color: var(--addp-text-primary); margin-bottom: 0; }
iframe { width: 100%; height: 68vh; border: 0; }
</style>

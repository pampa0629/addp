<template>
  <section class="tenant-search" aria-labelledby="tenant-search-title">
    <div class="tenant-search-heading">
      <div>
        <h2 id="tenant-search-title">{{ t('knowledge.tenantSearchTitle') }}</h2>
        <p>{{ t('knowledge.tenantSearchHint') }}</p>
      </div>
    </div>
    <form class="row search" @submit.prevent="search">
      <el-input v-model="query" :placeholder="t('knowledge.tenantSearchQuery')" clearable maxlength="1024"
        :disabled="busy" />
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
      <el-button native-type="submit" type="primary" :icon="Search" :disabled="busy || !query.trim()">
        {{ t('knowledge.search') }}
      </el-button>
    </form>
    <el-alert v-if="message" :type="failed ? 'error' : 'info'" :title="t('knowledge.' + message)"
      :closable="false" show-icon />
    <el-progress v-if="busy" :percentage="100" :indeterminate="true" :show-text="false" />
    <div v-for="hit in hits" :key="tenantHitKey(hit)" class="hit">
      <div class="row">
        <div>
          <el-tag>{{ hit.page != null ? t('knowledge.page', { page: hit.page }) : t('knowledge.lines', { start: hit.line_start, end: hit.line_end }) }}</el-tag>
          <small class="hit-source">{{ sourceLabel(hit) }}</small>
        </div>
        <el-button type="primary" link :disabled="busy" @click="open(hit)">{{ t('knowledge.citation') }}</el-button>
      </div>
      <p>{{ hit.text }}</p>
    </div>
    <el-button v-if="searchCursor" class="more" :loading="busy" @click="loadMore">{{ t('knowledge.loadMoreSearch') }}</el-button>
    <el-dialog :model-value="Boolean(pdfUrl)" :title="t('knowledge.citation')" width="min(960px, 96vw)"
      destroy-on-close @close="closePdf">
      <iframe v-if="pdfUrl" :src="pdfUrl" :title="t('knowledge.citation')" />
    </el-dialog>
    <el-dialog :model-value="Boolean(textCitation)" :title="t('knowledge.citation')" width="min(760px, 96vw)"
      destroy-on-close @close="textCitation = ''">
      <p class="citation-text">{{ textCitation }}</p>
    </el-dialog>
  </section>
</template>

<script setup>
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from '@element-plus/icons-vue'
import { createLatestRequestScope } from '@common-ui'
import { libraries } from '../api/libraries'
import { tenantCitationPath, tenantHitKey } from '../tenantSearch'
import { buildSearchPayload, mergeSearchHits } from '../searchFilters'
import { invalidatesSearchResults, searchErrorMessage } from '../errorMessages'

const props = defineProps({ libraries: { type: Array, default: () => [] } })
const { t } = useI18n()
const scope = createLatestRequestScope()
const query = ref(''), hits = ref([]), busy = ref(false), message = ref(''), failed = ref(false)
const searchFormat = ref(''), searchStatus = ref('')
const searchCursor = ref('')
const pdfUrl = ref(''), textCitation = ref('')

function closePdf() {
  if (pdfUrl.value) URL.revokeObjectURL(pdfUrl.value.split('#')[0])
  pdfUrl.value = ''
}

function closeCitation() {
  closePdf()
  textCitation.value = ''
}

function sourceLabel(hit) {
  const library = props.libraries.find(row => String(row.id) === String(hit.library_id))
  const name = library?.name || t('knowledge.libraryNumber', { id: hit.library_id })
  return `${name} · ${t('knowledge.engineNumber', { id: hit.engine_id })} · ${t('knowledge.itemNumber', { id: hit.item_id })}`
}

function showFailure(error, citation = false) {
  if (invalidatesSearchResults(error)) {
    hits.value = []
    searchCursor.value = ''
    closeCitation()
  }
  failed.value = true
  message.value = searchErrorMessage(error, citation)
}

async function search() {
  const value = query.value.trim()
  if (!value || busy.value) return
  const ticket = scope.invalidate()
  busy.value = true
  failed.value = false
  message.value = ''
  searchCursor.value = ''
  closeCitation()
  hits.value = []
  try {
    const result = await scope.request(options => libraries.post('/search/page', {
      ...buildSearchPayload(value, { format: searchFormat.value, status: searchStatus.value }),
      limit: 20
    }, options))
    if (!scope.current(ticket)) return
    hits.value = Array.isArray(result?.data) ? result.data : []
    searchCursor.value = result?.page?.next_cursor || ''
    if (result?.page?.stale_index) message.value = 'staleIndex'
    else if (!hits.value.length) message.value = 'tenantSearchNoHits'
  } catch (error) {
    if (!scope.current(ticket)) return
    showFailure(error)
  } finally {
    if (scope.current(ticket)) busy.value = false
  }
}

async function loadMore() {
  const value = query.value.trim()
  if (!value || busy.value || !searchCursor.value) return
  const ticket = scope.invalidate()
  busy.value = true
  failed.value = false
  message.value = ''
  try {
    const result = await scope.request(options => libraries.post('/search/page', {
      ...buildSearchPayload(value, { format: searchFormat.value, status: searchStatus.value }),
      limit: 20, cursor: searchCursor.value
    }, options))
    if (!scope.current(ticket)) return
    if (result?.page?.stale_index) closeCitation()
    hits.value = mergeSearchHits(hits.value, result)
    searchCursor.value = result?.page?.next_cursor || ''
    if (result?.page?.stale_index) message.value = 'staleIndex'
  } catch (error) {
    if (!scope.current(ticket)) return
    showFailure(error)
  } finally {
    if (scope.current(ticket)) busy.value = false
  }
}

async function open(hit) {
  if (busy.value) return
  const ticket = scope.invalidate()
  busy.value = true
  failed.value = false
  message.value = ''
  closeCitation()
  try {
    const path = tenantCitationPath(hit)
    if (['text', 'markdown'].includes(hit.format)) {
      const result = await scope.request(options => libraries.get(
        `${path}/text-generations/${encodeURIComponent(hit.generation)}/citations/${hit.part}`,
        options
      ))
      if (!scope.current(ticket)) return
      textCitation.value = result.text
    } else {
      const blob = await scope.request(options => libraries.get(
        `${path}/generations/${encodeURIComponent(hit.generation)}/citations/${hit.part}`,
        { ...options, responseType: 'blob' }
      ))
      if (!scope.current(ticket) || blob.type !== 'application/pdf') throw new Error('invalid_pdf')
      pdfUrl.value = URL.createObjectURL(blob) + '#page=' + hit.page
    }
  } catch (error) {
    if (!scope.current(ticket)) return
    showFailure(error, true)
  } finally {
    if (scope.current(ticket)) busy.value = false
  }
}

onBeforeUnmount(() => { scope.dispose(); closeCitation() })
</script>

<style scoped>
.tenant-search { margin: 0 0 20px; padding: 16px; border: 1px solid var(--addp-border-color); border-radius: 8px; background: var(--addp-bg-primary); }
.tenant-search-heading h2 { margin: 0; font-size: 16px; }
.tenant-search-heading p { margin: 6px 0 0; color: var(--addp-text-secondary); }
.row { display: flex; gap: 10px; align-items: center; justify-content: space-between; flex-wrap: wrap; }
.search { margin: 14px 0; flex-wrap: wrap; }
.search .el-input { flex: 1 1 260px; }
.search .el-select { width: 150px; }
.hit { margin-top: 12px; padding: 14px; border: 1px solid var(--addp-border-color); border-radius: 8px; }
.hit p { margin: 10px 0 0; line-height: 1.7; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--addp-text-primary); }
.more { width: 100%; margin-top: 12px; }
.hit-source { margin-left: 10px; color: var(--addp-text-secondary); }
.citation-text { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.7; }
iframe { width: 100%; height: 68vh; border: 0; }
</style>

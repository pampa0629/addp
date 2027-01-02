<template>
  <section class="history">
    <div class="commits" v-loading="loading">
      <header>
        <small>{{ label('hint') }}</small>
        <el-button link type="primary" @click="load(1)">{{ label('reload') }}</el-button>
      </header>
      <el-alert v-if="error" :title="label(error)" type="warning" :closable="false" />
      <el-empty v-else-if="!loading && !items.length" :description="label('empty')" />
      <div class="rows">
        <button v-for="row in items" :key="row.sha" type="button" :aria-pressed="row.sha === selected"
          class="commit" @click="preview(row.sha)">
          <strong :title="row.message">{{ row.message.split('\n')[0] || label('untitled') }}</strong>
          <span>{{ row.author || label('author') }} · <time :title="label('committed')">{{ formatDate(row.committed_at) }}</time></span>
          <code :title="row.sha">{{ row.sha.slice(0, 10) }}</code>
        </button>
      </div>
      <footer v-if="!error && (page > 1 || more)">
        <el-button size="small" :disabled="page <= 1" @click="load(page - 1)">{{ label('previous') }}</el-button>
        <small>{{ t('manager.explorer.history.page', { page }) }}</small>
        <el-button size="small" :disabled="!more" @click="load(page + 1)">{{ label('next') }}</el-button>
      </footer>
    </div>
    <div class="revision" v-loading="reading">
      <el-alert v-if="readError" type="warning" :closable="false" :title="label(readError)" />
      <template v-else-if="selected && !reading">
        <code class="sha">{{ selected }}</code>
        <img v-if="image" :alt="selected" :src="image" />
        <MarkdownPreview v-else-if="markdown" :key="selected" :source-locator="locator" source-engine-type="git"
          :read-image="readImage" :data="{ object: { content: { text } } }" />
        <pre v-else>{{ text }}</pre>
      </template>
      <el-empty v-else-if="!reading && items.length" :description="label('select')" />
    </div>
  </section>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MarkdownPreview } from '@common-ui/previews'
import client from '@/api/client'

const props = defineProps({ locator: { type: String, required: true } })
const { t, locale } = useI18n()
const label = key => t('manager.explorer.history.' + key)
const formatDate = value => new Date(value).toLocaleString(locale.value)
const markdown = computed(() => /\.(md|markdown)$/i.test(new URL(props.locator).pathname))
const items = ref([]), page = ref(1), more = ref(false), loading = ref(false), error = ref('')
const selected = ref(''), text = ref(''), image = ref(''), reading = ref(false), readError = ref('')
let listRequest, contentRequest
function clearPreview() {
  contentRequest?.abort()
  if (image.value) URL.revokeObjectURL(image.value)
  selected.value = image.value = text.value = readError.value = ''
  reading.value = false
}
async function load(number) {
  listRequest?.abort()
  clearPreview()
  listRequest = new AbortController()
  const { signal } = listRequest
  loading.value = true
  items.value = []
  more.value = false
  error.value = ''
  try {
    const result = await client.get('/manager/git-history', { params: { locator: props.locator, page: number }, signal })
    if (signal.aborted) return
    page.value = number
    items.value = result.items
    more.value = result.has_more
  } catch (err) {
    if (!signal.aborted) error.value = err.response?.status === 403 ? 'denied' : 'failed'
  } finally {
    if (!signal.aborted) loading.value = false
  }
}
function read(imageLocator) {
  return client.get('/manager/git-history/content', {
    params: { locator: props.locator, revision: selected.value, page: page.value, image_locator: imageLocator },
    responseType: 'blob', signal: contentRequest.signal
  })
}
async function readImage(locator) {
  const blob = await read(locator)
  return blob.type.startsWith('image/') ? blob : null
}
async function preview(sha) {
  clearPreview()
  contentRequest = new AbortController()
  const { signal } = contentRequest
  selected.value = sha
  reading.value = true
  try {
    const blob = await read()
    if (signal.aborted) return
    if (blob.type.startsWith('image/')) image.value = URL.createObjectURL(blob)
    else {
      const value = await blob.text()
      if (!signal.aborted) text.value = value
    }
  } catch (err) {
    if (signal.aborted) return
    if (err.response?.status === 403) {
      items.value = []
      error.value = 'denied'
      selected.value = ''
    } else readError.value = 'unavailable'
  } finally {
    if (!signal.aborted) reading.value = false
  }
}
onBeforeUnmount(() => { listRequest?.abort(); clearPreview() })
load(1)
</script>

<style scoped>
.history { display: grid; grid-template-columns: minmax(260px, 32%) minmax(0, 1fr); min-height: 0; flex: 1; container-type: inline-size; }
.commits, .revision { min-height: 0; display: flex; flex-direction: column; }
.commits { border-right: 1px solid var(--el-border-color-light); }
header, footer { display: flex; justify-content: space-between; align-items: center; padding: 12px; gap: 8px; }
.rows, .revision { overflow: auto; flex: 1; }
.commit { display: grid; width: 100%; text-align: left; border: 0; border-top: 1px solid var(--el-border-color-lighter); background: transparent; padding: 14px; color: var(--el-text-color-primary); gap: 6px; cursor: pointer; }
.commit strong, .commit span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.commit span, small { color: var(--el-text-color-secondary); }
.commit:hover { background: var(--el-fill-color-light); }
.commit[aria-pressed=true] { background: var(--el-color-primary-light-9); box-shadow: inset 3px 0 var(--el-color-primary); }
code { color: var(--el-color-primary); }
.sha { overflow-wrap: anywhere; padding: 12px 16px; border-bottom: 1px solid var(--el-border-color-light); }
pre { white-space: pre-wrap; overflow-wrap: anywhere; padding: 16px; margin: 0; }
img { max-width: 100%; height: auto; align-self: center; }
@container (max-width: 660px) {
  .commits, .revision { grid-column: 1 / -1; }
  .commits { max-height: 240px; border-right: 0; }
}
</style>

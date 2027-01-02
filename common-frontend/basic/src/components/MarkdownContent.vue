<template>
  <div ref="body" class="markdown-content" v-html="html" @click="handleCopy" />
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { isRelativeMarkdownImageReference } from '../utils/markdownImageResolver.mjs'

const props = defineProps({
  text: { type: String, default: '' },
  copyCode: Boolean,
  breaks: Boolean,
  resolvedImagesOnly: Boolean,
  imageResolver: { type: Function, default: null }
})
const { t } = useI18n()
const body = ref(null)
const escapeAttribute = (value) => String(value ?? '')
  .replaceAll('&', '&amp;')
  .replaceAll('"', '&quot;')
  .replaceAll('<', '&lt;')
  .replaceAll('>', '&gt;')
const markdownRenderer = () => {
  const renderer = new marked.Renderer()
  const defaultImage = renderer.image.bind(renderer)
  renderer.image = (hrefOrToken, titleOrUndefined, textOrUndefined) => {
    // Marked 12 calls renderer.image with (href, title, text). Keep the
    // object form as well so this shared renderer remains compatible with
    // callers that provide a token object.
    const token = hrefOrToken && typeof hrefOrToken === 'object'
      ? hrefOrToken
      : { href: hrefOrToken, title: titleOrUndefined, text: textOrUndefined }
    const href = String(token.href || '')
    if (!isRelativeMarkdownImageReference(href) || typeof props.imageResolver !== 'function') {
      return hrefOrToken && typeof hrefOrToken === 'object'
        ? defaultImage(hrefOrToken)
        : defaultImage(hrefOrToken, titleOrUndefined, textOrUndefined)
    }
    const alt = escapeAttribute(token.text || '')
    const title = token.title ? ` title="${escapeAttribute(token.title)}"` : ''
    return `<img data-markdown-src="${escapeAttribute(href)}" alt="${alt}"${title}>`
  }
  return renderer
}
const html = computed(() => DOMPurify.sanitize(
  marked.parse(props.text, { gfm: true, breaks: props.breaks, renderer: markdownRenderer() }),
  {
    USE_PROFILES: { html: true },
    ALLOW_DATA_ATTR: false,
    // A historical preview must not fetch unversioned images via raw HTML or external links.
    ...(props.resolvedImagesOnly ? { FORBID_ATTR: ['src', 'srcset', 'poster', 'background'] } : {}),
    ADD_ATTR: ['data-mermaid-id', 'data-markdown-src']
  }
))
const copyLabel = computed(() => t('common.markdown.copyCode'))
let controls = new WeakMap()
let decorations = []
const imageObjectURLs = new Set()
let imageRevision = 0

function decorateCode() {
  const root = body.value
  if (!root) return
  for (const { wrapper, pre } of decorations) {
    if (root.contains(wrapper)) wrapper.replaceWith(pre)
  }
  decorations = []
  controls = new WeakMap()
  if (!props.copyCode) return
  for (const code of root.querySelectorAll('pre > code')) {
    const pre = code.parentElement
    const wrapper = document.createElement('div')
    wrapper.className = 'markdown-code-block'
    const button = document.createElement('button')
    button.type = 'button'
    button.textContent = copyLabel.value
    pre.replaceWith(wrapper)
    wrapper.append(button, pre)
    controls.set(button, code)
    decorations.push({ wrapper, pre })
  }
}

async function handleCopy(event) {
  const button = event.target.closest?.('button')
  const code = button && controls.get(button)
  if (!code || !body.value?.contains(button)) return
  try {
    // Marked's standard code renderer appends a display newline.
    await navigator.clipboard.writeText(code.textContent.replace(/\n$/, ''))
    ElMessage.success(t('common.markdown.copied'))
  } catch {
    ElMessage.error(t('common.markdown.copyFailed'))
  }
}

function releaseImages() {
  imageRevision++
  for (const url of imageObjectURLs) URL.revokeObjectURL(url)
  imageObjectURLs.clear()
}

async function hydrateImages() {
  releaseImages()
  const current = imageRevision
  const root = body.value
  const resolver = props.imageResolver
  if (!root || typeof resolver !== 'function') return
  const groups = new Map()
  for (const image of root.querySelectorAll('img[data-markdown-src]')) {
    const reference = image.dataset.markdownSrc
    if (!groups.has(reference)) groups.set(reference, [])
    groups.get(reference).push(image)
  }
  await Promise.all([...groups].map(async ([reference, images]) => {
    let blob
    try {
      blob = await resolver(reference)
    } catch {
      // Hidden and missing items both keep their Markdown alt text.
    }
    if (current !== imageRevision) return
    const url = blob && URL.createObjectURL(blob)
    if (url) imageObjectURLs.add(url)
    for (const image of images) {
      if (url) {
        image.src = url
        image.removeAttribute('data-markdown-error')
      } else {
        image.removeAttribute('src')
        image.dataset.markdownError = 'true'
      }
    }
  }))
}

onMounted(() => {
  decorateCode()
  hydrateImages()
})
watch([html, copyLabel, () => props.copyCode], decorateCode, { flush: 'post' })
watch([html, () => props.imageResolver], hydrateImages, { flush: 'post' })
onBeforeUnmount(releaseImages)
</script>

<style scoped>
.markdown-content { min-width: 0; overflow-wrap: anywhere; }
.markdown-content :deep(pre) { max-width: 100%; overflow-x: auto; }
.markdown-content :deep(.markdown-code-block) { border: 1px solid var(--addp-border-color); border-radius: 6px; padding: 8px; }
.markdown-content :deep(.markdown-code-block button) { color: var(--el-color-primary); background: transparent; border: 0; padding: 4px 0; cursor: pointer; font: inherit; font-size: 12px; }
.markdown-content :deep(img) { max-width: 100%; height: auto; }
.markdown-content :deep(img[data-markdown-error]) { display: none; }
</style>

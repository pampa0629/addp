<template>
  <component
    :is="rendererComponent"
    :data="data"
    v-bind="componentProps"
  />
</template>

<script setup>
import { computed } from 'vue'
import { resolveDocumentPreviewRenderer } from '../../utils/documentPreviewRenderer.mjs'
import PdfPreview from './PdfPreview.vue'
import TextPreview from './TextPreview.vue'
import UnsupportedPreview from './UnsupportedPreview.vue'

const props = defineProps({
  data: { type: Object, required: true },
  rawMode: { type: Boolean, default: false },
  componentProps: { type: Object, default: () => ({}) }
})

// Keep this host dependency-light. Knowledge's initial document contract is
// PDF/TXT/Markdown. Markdown is rendered as canonical text here so the host
// does not pull Manager's optional mermaid/Office/browser parser dependencies.
// Manager may pass richer components through componentProps when its preview
// protocol declares a renderer that is available in that application.
const components = {
  pdf: PdfPreview,
  text: TextPreview,
  markdown: TextPreview,
  unsupported: UnsupportedPreview
}

const renderer = computed(() => resolveDocumentPreviewRenderer(props.data))
const rendererComponent = computed(() => components[renderer.value] || UnsupportedPreview)
const componentProps = computed(() => ({
  ...(renderer.value === 'markdown' ? { rawMode: props.rawMode } : {}),
  ...(props.componentProps || {})
}))
</script>

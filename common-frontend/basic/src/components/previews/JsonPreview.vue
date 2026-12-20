<template>
  <div class="json-preview">
    <pre class="json-content">{{ formattedJson }}</pre>
    <div v-if="truncated" class="truncate-tip">内容较大，仅展示部分</div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { safeStringify } from '../../utils/formatters'

const props = defineProps({
  data: {
    type: Object,
    required: true
  }
})

const actualContent = computed(() => {
  const content = props.data?.object?.content
  if (typeof content?.text === 'string' && content.text.length > 0) {
    return content.text
  }
  return safeStringify(content?.json ?? content?.JSON)
})

const truncated = computed(() => {
  return Boolean(actualContent.value && (props.data?.object?.content?.truncated || props.data?.object?.truncated))
})

const formattedJson = computed(() => {
  return actualContent.value || '暂无可用内容'
})
</script>

<style scoped>
.json-preview {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.json-content {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, Courier, monospace;
  font-size: 13px;
  line-height: 1.6;
  color: var(--el-text-color-primary);
  padding: 12px;
  background: var(--el-fill-color-lighter);
  border: 1px solid var(--el-border-color-light);
  border-radius: 6px;
  overflow: auto;
  flex: 1 1 auto;
  max-height: var(--addp-preview-text-max-height, 500px);
}

.truncate-tip {
  font-size: 12px;
  color: var(--el-color-primary);
  text-align: center;
}
</style>

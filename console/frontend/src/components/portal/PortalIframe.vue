<template>
  <div class="iframe-wrapper">
    <div class="iframe-container">
      <iframe
        v-if="iframeUrl && !frameError"
        :src="iframeUrl"
        :key="iframeKey || iframeUrl"
        :class="{ 'module-iframe--loading': !frameLoaded }"
        data-testid="module-iframe"
        frameborder="0"
        allow="clipboard-write; clipboard-read; fullscreen"
        @load="handleLoad"
        @error="handleError"
        class="module-iframe"
      ></iframe>
      <div v-else-if="frameError" class="loading-container module-iframe-error" role="alert">
        <p>当前模块暂时不可用，前端服务未就绪，请稍后重试。</p>
        <el-button type="primary" size="small" @click="handleRetry">重试</el-button>
      </div>
      <div v-else class="loading-container">
        <el-icon class="is-loading" :size="32"><Loading /></el-icon>
        <p>等待选择模块...</p>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'
import { Loading } from '@element-plus/icons-vue'

const props = defineProps({
  iframeUrl: { type: String, default: '' },
  iframeKey: { type: [String, Number], default: '' },
})

const emit = defineEmits(['load', 'error', 'retry'])
const frameLoaded = ref(false)
const frameError = ref(false)

watch([() => props.iframeUrl, () => props.iframeKey], () => {
  frameLoaded.value = false
  frameError.value = false
})

function handleLoad() {
  frameLoaded.value = true
  frameError.value = false
  emit('load')
}

function handleError(error) {
  frameLoaded.value = false
  frameError.value = true
  emit('error', error)
}

function handleRetry() {
  frameError.value = false
  emit('retry')
}
</script>

<style scoped>
.iframe-wrapper {
  flex: 1;
  display: flex;
  min-height: 0;
  background: var(--addp-bg-secondary);
}

.iframe-container {
  width: 100%;
  flex: 1;
  min-height: 0;
  background: var(--addp-bg-secondary);
}

.module-iframe {
  width: 100%;
  height: 100%;
  border: none;
  background: var(--addp-bg-secondary);
}

.module-iframe--loading {
  visibility: hidden;
}

.loading-container {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 100%;
  color: var(--addp-text-tertiary);
}
</style>

<template>
  <main class="onemap-shell" aria-labelledby="onemap-title">
    <header class="onemap-header">
      <div>
        <p class="eyebrow">ADDP</p>
        <h1 id="onemap-title">{{ t('onemap.title') }}</h1>
      </div>
      <el-tag type="info">{{ t('onemap.status') }}</el-tag>
    </header>
    <MapWorkspace />
  </main>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import MapWorkspace from '../components/MapWorkspace.vue'
const { t } = useI18n()
</script>

<style scoped>
.onemap-shell { min-height: 100vh; padding: 32px; background: var(--addp-bg-primary); color: var(--addp-text-primary); box-sizing: border-box; }
.onemap-header { display: flex; align-items: center; justify-content: space-between; max-width: 1200px; margin: 0 auto 24px; }
.eyebrow { margin: 0 0 4px; color: var(--el-color-primary); font-size: 12px; letter-spacing: .12em; }
h1, h2 { margin: 0; }
</style>

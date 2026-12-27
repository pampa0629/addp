<template>
  <main class="onemap-shell" aria-labelledby="onemap-title">
    <header class="onemap-header">
      <div>
        <p class="eyebrow">ADDP</p>
        <h1 id="onemap-title">{{ t('onemap.title') }}</h1>
      </div>
      <el-tag type="info">{{ t('onemap.status') }}</el-tag>
    </header>
    <section class="map-placeholder" :aria-label="t('onemap.placeholder')">
      <el-icon :size="48"><MapLocation /></el-icon>
      <h2>{{ t('onemap.placeholder') }}</h2>
      <p>{{ t('onemap.description') }}</p>
    </section>
  </main>
</template>

<script setup>
import { MapLocation } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'
const { t } = useI18n()
</script>

<style scoped>
.onemap-shell { min-height: 100vh; padding: 32px; background: var(--addp-bg-primary); color: var(--addp-text-primary); box-sizing: border-box; }
.onemap-header { display: flex; align-items: center; justify-content: space-between; max-width: 1200px; margin: 0 auto 24px; }
.eyebrow { margin: 0 0 4px; color: var(--el-color-primary); font-size: 12px; letter-spacing: .12em; }
h1, h2 { margin: 0; }
.map-placeholder { min-height: 520px; max-width: 1200px; margin: 0 auto; display: flex; flex-direction: column; align-items: center; justify-content: center; border: 1px dashed var(--addp-border-color); border-radius: 12px; background: var(--addp-bg-secondary); text-align: center; }
.map-placeholder h2 { margin-top: 16px; font-size: 22px; }
.map-placeholder p { max-width: 480px; color: var(--addp-text-secondary); }
</style>

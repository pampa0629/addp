<template>
  <section class="map-workspace" :aria-label="t('onemap.workspaceLabel')">
    <aside class="service-panel" :aria-label="t('onemap.servicePanelLabel')">
      <div class="panel-heading">
        <div>
          <h2>{{ t('onemap.layers') }}</h2>
          <p>{{ t('onemap.layersDescription') }}</p>
        </div>
        <el-tag size="small" type="info">{{ layers.length }}</el-tag>
      </div>
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
      <el-alert v-else-if="loading" :title="t('onemap.catalogLoading')" type="info" :closable="false" show-icon />
      <el-alert
        v-else
        :title="t('onemap.catalogConnected')"
        :description="t('onemap.catalogConnectedDescription')"
        type="info"
        :closable="false"
        show-icon
      />
      <el-button class="refresh-button" size="small" :loading="loading" @click="$emit('refresh')">
        {{ t('onemap.refreshServices') }}
      </el-button>
      <div v-if="layers.length" class="layer-list">
        <button v-for="layer in layers" :key="layer.key" class="layer-row" type="button" :class="{ 'layer-row--blocked': layer.consumptionState !== 'authorized' }" @click="handleLayerClick(layer)">
          <span class="layer-title">{{ layer.title }}</span>
          <el-tag size="small" :type="stateTagType(layer.consumptionState)">
            {{ stateLabel(layer.consumptionState) }}
          </el-tag>
        </button>
      </div>
      <p v-else class="empty-copy">{{ t('onemap.noLayers') }}</p>
    </aside>

    <section class="map-viewport" :aria-label="t('onemap.viewportLabel')">
      <div class="mode-switch" role="group" :aria-label="t('onemap.renderModeLabel')">
        <el-button type="primary" size="small" disabled>{{ t('onemap.mode2d') }}</el-button>
        <el-button size="small" disabled>{{ t('onemap.mode3d') }}</el-button>
      </div>
      <el-icon :size="48"><MapLocation /></el-icon>
      <h2>{{ selectedDescriptor ? selectedDescriptor.title : t('onemap.placeholder') }}</h2>
      <p v-if="descriptorLoading">{{ t('onemap.descriptorLoading') }}</p>
      <p v-else-if="selectedDescriptor">{{ t('onemap.descriptorReady', { count: selectedDescriptor.tile?.layers?.length || 0 }) }}</p>
      <p v-else>{{ t('onemap.mapAdapterDescription') }}</p>
    </section>
  </section>
</template>

<script setup>
import { MapLocation } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'

defineProps({
  layers: { type: Array, default: () => [] },
  loading: { type: Boolean, default: false },
  error: { type: String, default: '' },
  selectedDescriptor: { type: Object, default: null },
  descriptorLoading: { type: Boolean, default: false },
})

const emit = defineEmits(['refresh', 'select-layer', 'open-access'])

const { t } = useI18n()

const stateLabel = state => {
  const key = `onemap.state.${state}`
  const translated = t(key)
  return translated === key ? t('onemap.state.unavailable') : translated
}

const stateTagType = state => ({
  authorized: 'success',
  request_required: 'warning',
  request_pending: 'info',
  expired: 'danger',
  revoked: 'danger',
  unavailable: 'danger',
}[state] || 'info')

const handleLayerClick = layer => {
  if (layer.consumptionState === 'authorized') emit('select-layer', layer)
  else emit('open-access', layer)
}
</script>

<style scoped>
.map-workspace { min-height: 560px; max-width: 1200px; margin: 0 auto; display: grid; grid-template-columns: minmax(250px, 320px) 1fr; overflow: hidden; border: 1px solid var(--addp-border-color); border-radius: 12px; background: var(--addp-bg-secondary); }
.service-panel { padding: 20px; border-right: 1px solid var(--addp-border-color); }
.panel-heading { display: flex; justify-content: space-between; gap: 12px; align-items: flex-start; margin-bottom: 16px; }
.panel-heading h2 { font-size: 18px; }
.panel-heading p, .empty-copy { margin: 6px 0 0; color: var(--addp-text-secondary); font-size: 13px; line-height: 1.5; }
.layer-list { display: grid; gap: 8px; margin-top: 16px; }
.refresh-button { width: 100%; margin-top: 12px; }
.layer-row { display: flex; width: 100%; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 12px; border: 1px solid var(--addp-border-color); border-radius: 8px; background: transparent; color: inherit; text-align: left; cursor: pointer; }
.layer-row:hover { border-color: var(--el-color-primary); }
.layer-row--blocked { opacity: .82; }
.layer-title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.map-viewport { position: relative; display: flex; flex-direction: column; align-items: center; justify-content: center; min-height: 560px; padding: 24px; text-align: center; background: var(--addp-bg-primary); }
.map-viewport h2 { margin: 16px 0 0; font-size: 22px; }
.map-viewport p { max-width: 480px; color: var(--addp-text-secondary); line-height: 1.6; }
.mode-switch { position: absolute; top: 16px; right: 16px; }
@media (max-width: 760px) { .map-workspace { grid-template-columns: 1fr; } .service-panel { border-right: 0; border-bottom: 1px solid var(--addp-border-color); } .map-viewport { min-height: 400px; } }
</style>

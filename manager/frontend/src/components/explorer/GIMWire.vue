<template>
  <section class="wire" :aria-label="tr('attachmentView')">
    <div class="toolbar">
      <el-radio-group v-model="view" size="small" :aria-label="tr('attachmentView')">
        <el-radio-button v-if="combined" :value="-1">{{ tr('wireOverview') }}</el-radio-button>
        <el-radio-button v-for="(end, i) in ends" :key="i" :value="i">
          {{ tr(i ? 'finish' : 'start') }} · {{ end.name }}
        </el-radio-button>
      </el-radio-group>
      <el-button size="small" plain @click="diagram.reset()">{{ tr('reset') }}</el-button>
    </div>
    <GIMWireDiagram ref="diagram" :key="view" :ends="ends" :towers="towers" :view="view" :lane="lane" @focus="view = $event" />
    <div class="legend">
      <span v-if="view === -1" class="chord">{{ tr('chord') }}</span>
      <span class="anchor">{{ tr('stringAnchor') }}</span>
      <span class="tip">{{ tr('wireTip') }}</span>
      <span v-if="mismatches.length" class="template">{{ tr('templateAnchor') }}</span>
      <el-radio-group v-if="ends[0].tips_mm.length > 1" v-model="lane" size="small" :aria-label="tr('bundle')">
        <el-radio-button v-for="n in ends[0].tips_mm.length" :key="n" :value="n - 1">{{ tr('lane', { n }) }}</el-radio-button>
      </el-radio-group>
    </div>
    <div class="points">
      <button v-for="(end, i) in ends" :key="i" :aria-pressed="view === i" @click="view = i">
        <strong>{{ tr(i ? 'finish' : 'start') }} · {{ towers[i].label || towers[i].id }} · {{ end.name }}</strong>
        <span>{{ tr('stringAnchor') }} ({{ end.anchor_mm.join(', ') }})</span>
        <span>{{ tr('wireTip') }} ({{ end.tips_mm[lane].join(', ') }})</span>
        <span v-if="mismatches.includes(i)" class="warning">{{ tr('mountMismatch') }} ({{ end.template_mm.join(', ') }})</span>
        <span v-else>{{ tr(end.template_mm ? 'mountVerified' : 'mountUnknown') }}</span>
      </button>
    </div>
    <small v-if="!combined">{{ tr('localOnly') }}</small>
    <small>{{ tr('wireNote') }}</small>
  </section>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import GIMWireDiagram from './GIMWireDiagram.vue'

const props = defineProps({ ends: { type: Array, required: true }, towers: { type: Array, required: true } })
const { t } = useI18n()
const tr = (key, params) => t('manager.gim.' + key, params || {})
const combined = props.towers[0].id === props.towers[1].id ||
  props.towers.every(tower => tower.detail?.offset_dm && tower.detail.axis_mdeg != null)
const mismatches = [0, 1].filter(i => props.ends[i].template_mm?.some((v, n) => v !== props.ends[i].anchor_mm[n]))
const view = ref(combined ? -1 : 0)
const diagram = ref()
const lane = ref(0)
</script>

<style scoped>
.wire { display: grid; gap: 10px; margin-bottom: 18px; }
.toolbar, .legend { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 14px; }
.toolbar { justify-content: space-between; }
.legend, small, button { color: var(--el-text-color-regular); font-size: 12px; line-height: 1.55; }
.legend .el-radio-group { margin-left: auto; }
.legend span::before { content: ''; display: inline-block; height: 8px; width: 8px; margin-right: 5px; background: var(--el-color-primary); border-radius: 50%; }
.legend .chord::before { width: 16px; height: 0; background: none; border-radius: 0; border-top: 2px dashed var(--el-color-primary); vertical-align: middle; }
.legend .anchor::before { background: var(--el-color-success); }
.legend .template::before { background: var(--el-color-warning); border-radius: 0; }
.points { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(230px, 100%), 1fr)); gap: 10px; }
button { display: grid; gap: 3px; padding: 10px 12px; border-radius: 6px; cursor: pointer; text-align: left;
  background: var(--el-fill-color-extra-light); border: 1px solid var(--el-border-color-lighter); overflow-wrap: anywhere; }
button:hover, button[aria-pressed=true] { border-color: var(--el-color-primary); }
strong { font-size: 14px; color: var(--el-text-color-primary); }
.warning { color: var(--el-color-warning-dark-2); }
</style>

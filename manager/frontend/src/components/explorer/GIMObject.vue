<template>
  <section class="object" :aria-label="tr('details')">
    <div class="top">
      <el-button link type="primary" @click="$emit('back')">← {{ tr(fromLine ? 'backLine' : 'back') }}</el-button>
      <strong v-if="detail.attachments">{{ title }} {{ row.label }}</strong>
      <span>{{ tr('id') }} · {{ row.id }}</span>
    </div>
    <GIMWire v-if="detail.attachments" :library="library" :ends="detail.attachments" :towers="detail.ends.map(id => byID.get(id))" />
    <div class="layout" :class="{ model: parts }">
      <GIMTower v-if="parts" :parts="parts" />
      <div class="properties">
        <h3>{{ title }}</h3>
        <p v-for="path in detail.paths" :key="path.join('/')">{{ tr('section', { n: path[0] + 1 }) }} / {{ tr('strain', { n: path[1] + 1 }) }}</p>
        <dl>
          <template v-for="(field, i) in fields" :key="field">
            <dt>{{ tr(field) }}</dt><dd>{{ row[['label', 'parameter', 'measure'][i]] || '—' }}</dd>
          </template>
          <template v-if="detail.k_value"><dt>{{ tr('kValue') }}</dt><dd>{{ detail.k_value }}</dd></template>
          <template v-if="detail.strings != null"><dt>{{ tr('strings') }}</dt><dd>{{ detail.strings }}</dd></template>
        </dl>
        <template v-if="tower">
          <template v-if="parts">
            <h4>{{ tr('diagram') }}</h4>
            <p>{{ tr('modelHeight', { height }) }}</p>
            <el-tag v-if="mismatch" type="warning">{{ tr('different') }}</el-tag>
            <p>{{ tr('schematic') }}</p>
          </template>
          <p v-else>{{ tr('noModel') }}</p>
          <h4>{{ tr('related', { n: related.length }) }}</h4>
          <div class="links">
            <el-button v-for="(wire, i) in related" :key="wire.id" link type="primary" @click="$emit('open', wire)">
              {{ i + 1 }} · {{ tr(wire.detail.type || 'wire') }} {{ wire.label }} · {{ endLabels(wire).join(' → ') }}
            </el-button>
          </div>
        </template>
        <template v-else>
          <h4>{{ tr('declared') }}</h4>
          <p>{{ (detail.declared || ['', '']).map(v => v || '—').join(' → ') }}</p>
          <h4>{{ tr('verified') }}</h4>
          <template v-if="detail.ends">
            <div class="ends">
              <template v-for="(id, i) in detail.ends" :key="i">
                <span v-if="i">→</span>
                <el-button type="primary" plain @click="$emit('open', byID.get(id))">{{ endLabels(row)[i] }}</el-button>
              </template>
            </div>
            <el-alert v-if="conflict" type="warning" :closable="false" :title="tr('conflict')" />
            <p>{{ tr('evidence') }}</p>
            <p v-if="!detail.attachments">{{ tr('noAttachments') }}</p>
          </template>
          <p v-else>{{ tr('unverified') }}</p>
        </template>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import GIMWire from './GIMWire.vue'
import GIMTower from './GIMTower.vue'
const props = defineProps({ library: Object, fromLine: Boolean, row: { type: Object, required: true }, rows: { type: Array, required: true } })
defineEmits(['back', 'open'])
const { t } = useI18n()
const tr = (key, params) => t('manager.gim.' + key, params || {})
const detail = computed(() => props.row.detail || {})
const tower = computed(() => props.row.kind === 'tower')
const title = computed(() => tower.value ? props.row.label || tr('tower') : tr(detail.value.type || 'wire'))
const fields = computed(() => tower.value ? ['number', 'nominal', 'height'] : ['phase', 'bundle', 'length'])
const parts = computed(() => detail.value.parts)
const height = computed(() => {
  let lo = Infinity, hi = -Infinity
  for (const group of Object.values(parts.value)) {
    for (let i = 2; i < group.length; i += 3) {
      lo = Math.min(lo, group[i])
      hi = Math.max(hi, group[i])
    }
  }
  return (hi - lo) / 1000
})
const mismatch = computed(() => props.row.measure && Number.isFinite(Number(props.row.measure)) &&
  Math.abs(Number(props.row.measure) - height.value) > 0.001)
const byID = computed(() => new Map(props.rows.map(r => [r.id, r])))
const related = computed(() => props.rows.filter(r => r.detail?.ends?.includes(props.row.id)))
const endLabels = wire => wire.detail.ends.map(id => byID.value.get(id)?.label || id)
const conflict = computed(() => detail.value.declared?.some((v, i) => {
  const label = byID.value.get(detail.value.ends[i])?.label
  return v && label && v !== label
}))
</script>

<style scoped>
.object { overflow: auto; min-height: 0; container-type: inline-size; }
.top, .ends { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; margin-bottom: 16px; }
.top { justify-content: space-between; font-size: 12px; color: var(--el-text-color-secondary); }
.layout { display: grid; gap: 20px; align-items: start; }
@container (min-width: 550px) { .model { grid-template-columns: minmax(0, 1.15fr) minmax(220px, 1fr); } }
h3 { font-size: 20px; margin: 0 0 8px; }
h4 { font-size: 14px; margin: 18px 0 10px; }
p { font-size: 13px; line-height: 1.6; margin: 6px 0; color: var(--el-text-color-regular); }
dl { display: grid; grid-template-columns: auto 1fr; gap: 9px 22px; font-size: 14px; padding: 14px; background: var(--el-fill-color-light); border-radius: 6px; }
dt { color: var(--el-text-color-regular); }
dd { margin: 0; font-weight: 600; }
.properties { min-width: 0; overflow-wrap: anywhere; }
.links { max-height: 164px; overflow: auto; display: grid; gap: 4px; justify-items: start; }
.links .el-button { margin: 0; height: auto; white-space: normal; line-height: 1.5; }
</style>

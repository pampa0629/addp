<template>
  <section class="gim" :aria-label="t('manager.gim.title')">
    <header>
      <div class="heading">
        <el-popover v-if="tree.length" v-model:visible="expanded" trigger="click" placement="bottom-start" :width="300">
          <template #reference>
            <el-button plain size="small" :icon="Operation">{{ t('manager.gim.tree') }}</el-button>
          </template>
          <el-tree :data="tree" node-key="key" :default-expanded-keys="['project']" :expand-on-click-node="false"
            :aria-label="t('manager.gim.tree')" class="project-tree" @node-click="navigate" />
        </el-popover>
        <h3>{{ t('manager.gim.title') }}</h3>
      </div>
      <span>{{ t('manager.gim.summary', { nodes: summary.node_count, edges: summary.edge_count }) }}</span>
    </header>
    <el-alert v-if="summary.missing_child_count" type="warning" :closable="false"
      :title="t('manager.gim.missing', { count: summary.missing_child_count })" />
    <GIMObject v-if="selected" :library="data.gim_strings" :from-line="line" :key="selected.id" :row="selected" :rows="rows" @open="open" @back="selected = null" />
    <div v-if="!selected && (scope || available)" class="controls">
      <el-radio-group v-if="available" v-model="line" size="small" :aria-label="t('manager.gim.view')">
        <el-radio-button :value="false">{{ t('manager.gim.inventory') }}</el-radio-button>
        <el-radio-button :value="true">{{ t('manager.gim.line') }}</el-radio-button>
      </el-radio-group>
      <div v-if="scope" class="scope">
        <el-tag closable @close="navigate({})">{{ scope.label }}</el-tag>
      </div>
    </div>
    <GIMLine v-if="line" v-show="!selected" :key="scope?.section + '/' + scope?.strain"
      :layout="layout" :total="counts.tower" @open="open" />
    <template v-else-if="!selected">
      <div class="controls">
        <el-radio-group v-model="kind" :aria-label="t('manager.gim.title')">
          <el-radio-button v-for="type in ['tower', 'wire']" :key="type" :value="type">
            {{ t('manager.gim.' + type) }} ({{ counts[type] }})
          </el-radio-button>
        </el-radio-group>
        <el-input v-model="search" clearable :placeholder="t('manager.gim.search')" :aria-label="t('manager.gim.search')" />
      </div>
      <el-table :data="pageRows" row-key="id" height="100%" stripe @row-click="open">
        <el-table-column :label="t('manager.gim.details')" width="76">
          <template #default="{ row }">
            <el-button link type="primary" :aria-label="t('manager.gim.details') + ' ' + (row.label || row.id)" @click.stop="open(row)">
              {{ row.detail?.parts ? t('manager.gim.model') : t('manager.gim.details') }}
            </el-button>
          </template>
        </el-table-column>
        <el-table-column v-for="(field, index) in fields" :key="field" :label="t('manager.gim.' + field)"
          :min-width="index === 0 ? 170 : 125" show-overflow-tooltip>
          <template #default="{ row }">{{ row[keys[index]] || '—' }}</template>
        </el-table-column>
      </el-table>
      <el-pagination v-if="filtered.length > limit" v-model:current-page="page" :page-size="limit"
        :total="filtered.length" layout="prev, pager, next" :pager-count="5" />
      <small>{{ t('manager.gim.note') }}</small>
    </template>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Operation } from '@element-plus/icons-vue'
import GIMLine from './GIMLine.vue'
import { lineLayout } from './gimLine.js'
import GIMObject from './GIMObject.vue'

const props = defineProps({ data: { type: Object, required: true } })
const { t } = useI18n()
const limit = 20
const line = ref(false)
const kind = ref('tower')
const search = ref('')
const page = ref(1)
const keys = ['id', 'label', 'parameter', 'measure']
const fields = computed(() => kind.value === 'tower'
  ? ['id', 'number', 'nominal', 'height'] : ['id', 'phase', 'bundle', 'length'])
const summary = computed(() => props.data.item_meta?.attributes?.find(a => a.key === 'format_info')?.value?.gim || {})
const rows = computed(() => props.data.rows || [])
const expanded = ref(false)
const scope = ref(null)
const selected = ref(null)
const open = row => { selected.value = row }
const tree = computed(() => {
  const sections = new Map()
  for (const row of rows.value) {
    for (const [section, strain] of row.detail?.paths || []) {
      if (!sections.has(section)) sections.set(section, new Map())
      const strains = sections.get(section)
      if (!strains.has(strain)) strains.set(strain, [])
      strains.get(strain).push(row)
    }
  }
  if (!sections.size) return []
  const entries = [...sections.keys()].sort((a, b) => a - b).map(section => {
    const label = t('manager.gim.section', { n: section + 1 })
    const strains = sections.get(section)
    const children = [...strains.keys()].sort((a, b) => a - b).map(strain => {
      const key = section + '/' + strain
      const objects = strains.get(strain)
      const groups = ['tower', 'wire'].map(type => {
        const matches = objects.filter(r => r.kind === type)
        return {
          key: key + '/' + type, label: t('manager.gim.' + type) + ' (' + matches.length + ')', section, strain, type,
          children: matches.map(r => ({
            key: key + '/' + r.id, id: r.id,
            label: type === 'tower' ? r.label || r.id
              : [t('manager.gim.' + (r.detail.type || 'wire')), r.label, r.id].filter(Boolean).join(' · ')
          }))
        }
      }).filter(group => group.children.length)
      return { key, label: t('manager.gim.strain', { n: strain + 1 }), section, strain, children: groups }
    })
    return { key: String(section), label, section, children }
  })
  return [{ key: 'project', label: t('manager.gim.title'), children: entries }]
})
function navigate(node) {
  expanded.value = false
  if (node.id) {
    open(rows.value.find(row => row.id === node.id))
    return
  }
  scope.value = node.section == null ? null : {
    section: node.section, strain: node.strain,
    label: [t('manager.gim.section', { n: node.section + 1 }),
      node.strain == null ? '' : t('manager.gim.strain', { n: node.strain + 1 })].filter(Boolean).join(' / ')
  }
  if (!available.value || node.type) line.value = false
  selected.value = null
  search.value = ''
  page.value = 1
  kind.value = node.type || (counts.value.tower || !counts.value.wire ? 'tower' : 'wire')
}
const scoped = computed(() => {
  const node = scope.value
  return !node ? rows.value : rows.value.filter(row => row.detail?.paths?.some(([section, strain]) =>
    node.section === section && (node.strain == null || node.strain === strain)))
})
const layout = computed(() => lineLayout(scoped.value))
const available = computed(() => layout.value.towers.size >= 2)
const counts = computed(() => ({ tower: scoped.value.filter(r => r.kind === 'tower').length,
  wire: scoped.value.filter(r => r.kind === 'wire').length }))
const filtered = computed(() => {
  const query = search.value.trim().toLowerCase()
  return scoped.value.filter(row => row.kind === kind.value && keys.some(key => String(row[key] || '').toLowerCase().includes(query)))
})
const pageRows = computed(() => filtered.value.slice((page.value - 1) * limit, page.value * limit))
watch([search, kind], () => { page.value = 1 })
watch(kind, () => { search.value = '' })
watch(rows, () => {
  line.value = false
  navigate({})
}, { immediate: true })
</script>

<style scoped>
.gim {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 18px;
  flex: 1;
  min-height: 0;
  min-width: 0;
  overflow: auto;
}
.heading { display: flex; align-items: center; gap: 10px; }
.project-tree { max-height: 320px; overflow: auto; }
.el-table :deep(.el-table__row) { cursor: pointer; }
header, .controls { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
h3 { margin: 0; font-size: 16px; font-weight: 600; }
header span, small { font-size: 13px; line-height: 1.6; color: var(--el-text-color-secondary); }
.el-input { max-width: 250px; }
.el-table { flex: 1; min-height: 180px; }
.el-pagination { align-self: flex-end; }
</style>

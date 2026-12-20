<template>
  <div class="comparison">
    <div class="bar">
      <strong>{{ from }} → {{ to }}</strong>
      <span>{{ changed.length ? t('common.versionReview.summary', counts) : label('identical') }}</span>
      <el-checkbox v-model="only">{{ label('changesOnly') }}</el-checkbox>
    </div>
    <section v-for="row in only ? changed : rows" :key="row.key">
      <div class="bar">
        <strong>{{ title(row) }}</strong>
        <el-tag v-if="row.status !== 'same'" :type="tags[row.status]">{{ label(row.status) }}</el-tag>
        <span v-if="row.key.startsWith('edge/')">{{ row.before ?? row.after }}</span>
      </div>
      <template v-if="row.key === 'query'">
        <small v-if="sql.grouped">{{ label('grouped') }}</small>
        <div class="pair sql">
          <div v-for="(side, i) in [from, to]" :key="i">
            <small>{{ side }}</small>
            <pre><span v-for="(line, n) in sql.rows" :key="n" :class="{
              removed: !i && line[1] === undefined, added: i && line[0] === undefined
            }">{{ line[i] }}</span></pre>
          </div>
        </div>
      </template>
      <template v-else-if="!row.key.startsWith('edge/')">
        <div v-if="row.params?.length" class="params">
          <small>{{ label('params') }}</small>
          <div v-for="p in row.params" :key="p.key"><b>{{ p.key }}</b> · {{ p.before ?? '—' }} → {{ p.after ?? '—' }}</div>
        </div>
        <div class="pair">
          <div><small>{{ from }}</small><pre>{{ row.before ?? '—' }}</pre></div>
          <div><small>{{ to }}</small><pre>{{ row.after ?? '—' }}</pre></div>
        </div>
      </template>
    </section>
  </div>
</template>
<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { sqlLines } from '../utils/definitionComparison.mjs'

const props = defineProps({ rows: { type: Array, required: true }, from: String, to: String, changesOnly: Boolean })
const { t } = useI18n()
const label = key => t('common.versionReview.' + key)
const tags = { added: 'success', removed: 'danger', modified: 'warning' }
const only = ref(props.changesOnly)
const changed = computed(() => props.rows.filter(row => row.status !== 'same'))
const counts = computed(() => {
  const result = { added: 0, removed: 0, modified: 0 }
  for (const row of changed.value) result[row.status]++
  return result
})
const sql = computed(() => {
  const row = props.rows.find(r => r.key === 'query')
  return sqlLines(row.before, row.after)
})
function title({ key }) {
  if (key.startsWith('node/')) return label('node') + ' · ' + key.slice(5)
  return label(key.startsWith('edge/') ? 'edge' : key)
}
</script>
<style scoped>
.comparison { overflow-wrap: anywhere; min-width: 0; }
.bar { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
section { border-top: 1px solid var(--el-border-color); padding-top: 10px; margin-top: 10px; }
.pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; margin-top: 8px; }
small { color: var(--el-text-color-secondary); }
pre, .params { margin: 6px 0 0; background: var(--el-fill-color-light); padding: 10px; border-radius: 6px; white-space: pre-wrap; max-height: 36vh; overflow: auto; }
.sql { max-height: 40vh; overflow: auto; }
.sql pre { max-height: none; white-space: pre; line-height: 1.6; }
.sql span { display: block; min-height: 1.6em; width: max-content; min-width: 100%; }
.sql span::before { content: '  '; }
.sql .removed { background: var(--el-color-danger-light-9); }
.sql .removed::before { content: '− '; color: var(--el-color-danger); }
.sql .added { background: var(--el-color-success-light-9); }
.sql .added::before { content: '+ '; color: var(--el-color-success); }
@media (max-width: 620px) { .pair { grid-template-columns: minmax(0, 1fr); } }
</style>

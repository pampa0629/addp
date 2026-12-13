<template>
  <section class="iceberg-structure" data-testid="iceberg-structure">
    <h4>Apache Iceberg <el-tag v-if="native.format_version" size="small" effect="plain">v{{ native.format_version }}</el-tag></h4>
    <dl>
      <div><dt>{{ t('icebergStructure.uuid') }}</dt><dd>{{ native.table_uuid }}</dd></div>
      <template v-if="native.schema">
        <div><dt>{{ t('icebergStructure.snapshot') }}</dt><dd>{{ native.snapshot_id ?? t('icebergStructure.noSnapshot') }}</dd></div>
        <div><dt>{{ t('icebergStructure.schema') }}</dt><dd>{{ native.schema_id }}</dd></div>
        <div><dt>{{ t('icebergStructure.spec') }}</dt><dd>{{ native.spec_id }}</dd></div>
        <div class="partitions">
          <dt>{{ t('icebergStructure.partition') }}</dt>
          <dd v-if="!native.partition_spec.fields?.length">{{ t('icebergStructure.unpartitioned') }}</dd>
          <dd v-for="(field, index) in native.partition_spec.fields" :key="index">
            {{ field.transform || t('icebergStructure.unknown') }}({{ fieldNames.get(field['source-id']) ?? '#' + field['source-id'] }})
          </dd>
        </div>
      </template>
    </dl>
    <el-table v-if="native.schema || table.fields?.length" :data="table.fields || []" size="small" border>
      <el-table-column prop="name" :label="t('icebergStructure.field')" min-width="150" show-overflow-tooltip />
      <el-table-column v-if="native.schema" :label="t('icebergStructure.fieldId')" width="100">
        <template #default="{ row }">{{ fieldIds.get(row.name) ?? '—' }}</template>
      </el-table-column>
      <el-table-column prop="native_type" :label="t('icebergStructure.type')" min-width="134" show-overflow-tooltip />
      <el-table-column :label="t('icebergStructure.required')" width="100">
        <template #default="{ row }">{{ t(row.nullable ? 'icebergStructure.no' : 'icebergStructure.yes') }}</template>
      </el-table-column>
    </el-table>
    <p v-if="!native.schema">{{ t(table.fields?.length ? 'icebergStructure.rescan' : 'icebergStructure.basic') }}</p>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({ table: { type: Object, required: true } })
const { t } = useI18n()
const native = computed(() => props.table.native)
const fieldIds = computed(() => new Map((native.value.schema.fields || []).map(field => [field.name, field.id])))
const fieldNames = computed(() => new Map((native.value.schema.fields || []).map(field => [field.id, field.name])))
</script>

<style scoped>
.iceberg-structure {
  min-width: 0;
  padding: 16px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: var(--el-border-radius-base);
}
h4 { display: flex; gap: 8px; align-items: center; margin: 0; }
dl {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 235px), 1fr));
  gap: 12px;
  margin: 14px 0;
}
dt, p { font-size: 13px; color: var(--el-text-color-secondary); }
dd { margin: 4px 0 0; font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
.partitions { grid-column: 1 / -1; }
.partitions dd { display: inline-block; margin-right: 12px; max-width: 100%; }
p { margin-bottom: 0; }
</style>

<template>
  <section v-loading="loading" class="catalog">
    <el-alert v-if="failed" type="error" :title="t('inference.catalog.failed')" :closable="false" />
    <template v-else>
      <div class="filters">
        <el-input v-model="search" clearable :prefix-icon="Search" :aria-label="t('inference.catalog.search')" :placeholder="t('inference.catalog.search')" />
        <el-select v-model="operation" :aria-label="t('inference.deployment.operations')">
          <el-option :label="t('inference.catalog.all')" value="all" />
          <el-option v-for="op in operations" :key="op" :value="op" :label="operationLabel(op)" />
        </el-select>
      </div>
      <p>{{ t('inference.catalog.hint') }}</p>
      <el-table :data="rows" row-key="id" :empty-text="t(deployments.length ? 'inference.catalog.noMatch' : 'inference.catalog.empty')">
        <el-table-column :label="t('inference.catalog.model')" min-width="210">
          <template #default="{ row }">
            <strong>{{ row.name }}</strong>
            <div class="secondary" :title="row.upstream_model">{{ isCPU(row.provider) && row.upstream_model ? 'SHA-256 · ' + row.upstream_model.slice(0, 12) + '…' : row.upstream_model }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="t('inference.deployment.operations')" min-width="190">
          <template #default="{ row }">
            <div v-for="op in row.operations" :key="op">{{ operationLabel(op) }}</div>
            <template v-if="isCPU(row.provider)">
              <div v-if="!row.verification" class="secondary">{{ t('inference.catalog.unverified') }}</div>
              <template v-else>
                <div class="secondary">{{ t(row.verification.oriented_detection ? 'inference.catalog.verifiedDetection' : 'inference.catalog.verified') }}</div>
                <div v-if="row.verification.instance_markers">{{ t('inference.catalog.instance') }}</div>
                <div v-if="row.verification.building_foreground">{{ t('inference.catalog.building') }}</div>
              </template>
            </template>
          </template>
        </el-table-column>
        <el-table-column :label="t('inference.services.title')" min-width="160">
          <template #default="{ row }">
            {{ row.provider?.name || t('inference.catalog.notVisible') }}
            <div v-if="row.provider" class="secondary">{{ t('inference.scope.' + row.provider.scope_type) }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="t('inference.catalog.status')" min-width="140">
          <template #default="{ row }">
            <el-tag :type="row.configState === 'enabled' ? 'success' : 'info'" effect="plain">
              {{ t('inference.catalog.' + row.configState) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="t('inference.catalog.profiles')" min-width="260">
          <template #default="{ row }">
            <div v-if="!row.profiles.length" class="secondary">{{ t('inference.catalog.noProfile') }}</div>
            <div v-for="profile in row.profiles" :key="profile.id" class="profile">
              {{ profile.name }}
              <span class="secondary"> · {{ t('inference.scope.' + profile.scope_type) }} · {{ t('inference.status.' + profile.status) }}</span>
              <div class="secondary">{{ profile.code }} · v{{ profile.version }}</div>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </template>
  </section>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from '@element-plus/icons-vue'
import { isCPU } from '../utils/modelOnboarding'

const props = defineProps({
  providers: { type: Array, required: true },
  deployments: { type: Array, required: true },
  profiles: { type: Array, required: true },
  loading: Boolean,
  failed: Boolean
})
const { t, te } = useI18n()
const search = ref('')
const operation = ref('all')
const operations = ['chat', 'embedding', 'rerank', 'segmentation', 'semantic_segment', 'oriented_detection']
function operationLabel(op) {
  const key = 'inference.catalog.operations.' + op
  return te(key) ? t(key) : op
}
function configState(provider, deployment) {
  if (!provider) return 'notVisible'
  if (provider.status !== 'active') return 'serviceDisabled'
  return deployment.status === 'active' ? 'enabled' : 'deploymentDisabled'
}
const catalog = computed(() => {
  const services = new Map(props.providers.map(item => [item.id, item]))
  const profiles = new Map()
  for (const profile of props.profiles) {
    const id = profile.model_deployment_id
    if (!profiles.has(id)) profiles.set(id, [])
    profiles.get(id).push(profile)
  }
  return props.deployments.map(item => {
    const provider = services.get(item.provider_connection_id)
    const verification = item.verified_cpu?.digest === item.upstream_model &&
      Boolean(item.verified_cpu?.oriented_detection) === item.operations?.includes('oriented_detection') ? item.verified_cpu : null
    return { ...item, provider, verification, configState: configState(provider, item), profiles: profiles.get(item.id) || [] }
  })
})
const rows = computed(() => {
  const query = search.value.trim().toLowerCase()
  return catalog.value.filter(row => {
    if (operation.value !== 'all' && !row.operations?.includes(operation.value)) return false
    return !query || [row.name, row.upstream_model, row.provider?.name, ...row.profiles.flatMap(p => [p.name, p.code])]
      .some(value => value?.toLowerCase().includes(query))
  })
})
</script>

<style scoped>
.catalog { min-height: 150px; }
.filters { display: grid; grid-template-columns: minmax(0, 390px) minmax(0, 270px); gap: 12px; }
.secondary, p { color: var(--addp-text-secondary); font-size: 13px; }
.secondary { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.profile + .profile { margin-top: 8px; }
@media (max-width: 700px) {
  .filters { grid-template-columns: minmax(0, 1fr); }
}
</style>

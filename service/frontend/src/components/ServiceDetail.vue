<template>
  <section v-loading="loading" class="service-detail">
    <header>
      <el-button link type="primary" @click="emit('back')">← {{ t('service.common.back') }}</el-button>
      <div v-if="service" class="identity">
        <h2>{{ service.title || service.service_name || service.name }}</h2>
        <ServiceStatus :service="service" :kind="kind" />
        <span>{{ t('service.serviceCard.sourceType.' + kind) }} · ID {{ service.id }}</span>
      </div>
      <div v-if="service || kind === 'registered'" class="operations">
        <ServiceBasicInfo v-if="scoped && service?.can_manage && auth.hasPermission('service.definition.update')"
          :key="kind + service.id" :kind="kind" :service="service" :disabled="loading || editDisabled"
          @saved="emit('saved', $event)" @reload="emit('reload')" />
        <slot name="actions" />
      </div>
    </header>
    <slot name="feedback" />
    <template v-if="service">
      <el-tabs v-model="tab">
        <el-tab-pane name="overview" :label="t('service.management.overview')"><slot name="overview" /></el-tab-pane>
        <el-tab-pane v-if="!scoped || service.can_manage" name="configuration" :label="t('service.management.configuration')" :lazy="scoped"><slot name="configuration" /></el-tab-pane>
        <el-tab-pane v-if="$slots.invoke" name="invoke" :label="t('service.management.invoke')" lazy><slot name="invoke" /></el-tab-pane>
        <el-tab-pane v-if="scoped && service.can_manage" name="stewards" :label="t('service.stewards.title')" lazy>
          <ServiceManagement :key="kind + service.id" :kind="kind" :service-id="service.id" @transferred="emit('back')" />
        </el-tab-pane>
        <el-tab-pane v-if="mayManageMembers"
          name="members" :label="t('service.memberAccess.title')" lazy>
          <ServiceMemberAccess :key="kind + service.id" :kind="kind" :service-id="service.id" />
        </el-tab-pane>
        <el-tab-pane v-if="mayCheckAccess && showAccess" name="access" :label="t('service.access.title')" />
      </el-tabs>
      <ServiceApplicationAccess v-if="mayCheckAccess" :key="kind + service.id" v-show="tab === 'access'" :kind="kind" :service-id="service.id"
        @visibility="setAccessVisibility" />
    </template>
    <el-empty v-else-if="!loading" :description="emptyText || t('service.common.loadFailed')" />
  </section>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ServiceBasicInfo from './ServiceBasicInfo.vue'
import ServiceManagement from './ServiceManagement.vue'
import ServiceMemberAccess from './ServiceMemberAccess.vue'
import ServiceApplicationAccess from './ServiceApplicationAccess.vue'
import ServiceStatus from './ServiceStatus.vue'
import { useAuthStore } from '../store/auth'

const props = defineProps({ kind: { type: String, required: true }, service: Object, loading: Boolean, editDisabled: Boolean, emptyText: String })
const emit = defineEmits(['back', 'saved', 'reload'])
const { t } = useI18n()
const auth = useAuthStore()
const tab = ref('overview')
const showAccess = ref(false)
const scoped = computed(() => ['map', 'query'].includes(props.kind))
const mayManageMembers = computed(() => {
  const { kind, service } = props
  if (!service?.can_manage) return false
  if (kind === 'map') return service.published && auth.hasPermission('service.map_access.update')
  return kind === 'query' && auth.hasPermission('service.query_access.update')
})
const mayCheckAccess = computed(() => (props.kind === 'query' || (props.kind === 'map' && props.service?.published)) &&
  auth.hasPermission('service.application_access.update'))
function setAccessVisibility(visible) {
  showAccess.value = visible
  if (!visible && tab.value === 'access') tab.value = 'overview'
}
</script>

<style scoped>
.service-detail { padding: 24px; color: var(--addp-text-primary); overflow-wrap: anywhere; }
header, .identity, .operations { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; }
header { margin-bottom: 16px; }
.identity { min-width: 0; color: var(--addp-text-secondary); font-size: 13px; }
h2 { font-size: 22px; line-height: 32px; margin: 0; color: var(--addp-text-primary); }
.operations { margin-inline-start: auto; gap: 8px; }
.operations :deep(.el-button + .el-button) { margin-left: 0; }
.service-detail :deep(.el-tab-pane) { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; }
.service-detail :deep(.el-card) { box-shadow: none; }
.service-detail :deep(.el-card__header) { font-weight: 600; padding-block: 14px; }
.service-detail :deep(.el-descriptions__table) { table-layout: fixed; }
.service-detail :deep(.el-descriptions__cell) { overflow-wrap: anywhere; }
.service-detail :deep(.el-descriptions__label) { width: 18%; }
@media (max-width: 700px) {
  .service-detail { padding: 16px; }
  .service-detail :deep(.el-descriptions) { overflow-x: auto; }
  .service-detail :deep(.el-descriptions__table) { min-width: 520px; }
  .operations { margin-inline-start: 0; }
}
</style>

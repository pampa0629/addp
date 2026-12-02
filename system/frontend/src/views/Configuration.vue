<template>
  <section class="system-configuration" data-testid="system-configuration">
    <header class="configuration-header">
      <div class="configuration-title">
        <el-button :icon="ArrowLeft" text circle :title="t('system.configuration.back')" :aria-label="t('system.configuration.back')" @click="openConsoleRoute('/configuration')" />
        <h1>{{ t('system.configuration.moduleName') }}</h1>
      </div>
      <p>{{ t(auth.contextType === 'tenant' ? 'system.configuration.tenantContext' : 'system.configuration.platformContext') }}</p>
    </header>
    <el-tabs v-model="activeTab">
      <el-tab-pane v-for="tab in tabs" :key="tab.name" :name="tab.name" :label="t(tab.label)">
        <component :is="tab.component" v-if="activeTab === tab.name" />
      </el-tab-pane>
    </el-tabs>
  </section>
</template>

<script setup>
import { computed, markRaw } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowLeft } from '@element-plus/icons-vue'
import { openConsoleRoute } from '@common-ui'
import { useAuthStore } from '../store/auth'
import SecurityPolicy from './SecurityPolicy.vue'
import EngineConfiguration from '../components/configuration/EngineConfiguration.vue'
import InfraConfiguration from '../components/configuration/InfraConfiguration.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const domains = [
  { name: 'security-policy', label: 'system.iam.tabs.securityPolicy', permission: 'iam.security_policy.read', platformOnly: true, component: markRaw(SecurityPolicy) },
  { name: 'engine-configuration', label: 'system.configuration.engines', permission: 'system.engine_raster_policy.read', component: markRaw(EngineConfiguration) },
  { name: 'infra-configuration', label: 'system.infraConfiguration.tab', permission: 'system.infra_configuration.read', platformOnly: true, component: markRaw(InfraConfiguration) }
]
const tabs = computed(() => domains.filter(tab =>
  (!tab.platformOnly || auth.contextType === 'platform') && auth.hasPermission(tab.permission)))
const activeTab = computed({
  get: () => tabs.value.find(tab => tab.name === route.query.tab)?.name || tabs.value[0]?.name || '',
  set: name => router.replace({ query: { ...route.query, tab: name === tabs.value[0]?.name ? undefined : name } })
})
</script>

<style scoped>
.system-configuration { min-width: 0; }
.configuration-header { margin-bottom: 24px; }
.configuration-title { display: flex; align-items: center; gap: 6px; }
.configuration-header h1 { margin: 0; color: var(--addp-text-primary); font-size: 24px; font-weight: 600; letter-spacing: 0; }
.configuration-header p { margin: 0; color: var(--addp-text-secondary); font-size: 14px; }
</style>

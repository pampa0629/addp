<template>
  <div class="registered-service-detail">
    <ServiceDetail kind="registered" :service="service" :loading="loading" @back="goBack" :key="$route.params.id" :empty-text="$t('service.registered.loadDetailFailed')">
      <template #feedback>
        <div v-if="loading" class="loading">{{ $t('service.common.loading') }}</div>
      </template>
      <template #actions>
        <el-button v-if="canUpdate" @click="refreshMetadata" :disabled="!service || loading || refreshing">
          {{ refreshing ? $t('service.registered.refreshing') : $t('service.registered.refreshMetadata') }}
        </el-button>
        <el-button @click="healthCheck" :disabled="!service || loading || checking">
          {{ checking ? $t('service.registered.checking') : $t('service.registered.healthCheck') }}
        </el-button>
        <el-button v-if="canUpdate" @click="goToEdit" :disabled="!service || loading">{{ $t('service.common.edit') }}</el-button>
        <el-button v-if="canDelete" @click="handleDelete" type="danger" :disabled="!service || loading || deleting">{{ $t('service.common.delete') }}</el-button>
      </template>
      <template #overview>
        <el-card :header="$t('service.registered.sectionBasicInfo')">
          <el-descriptions :column="1" border>
            <el-descriptions-item :label="$t('service.registered.serviceNameLabel')">
              <code>{{ service.service_name }}</code>
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.titleLabel')">
              {{ service.title }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.descriptionLabel')">
              {{ service.description || '-' }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.keywordsLabel')">
              <span v-if="service.keywords && service.keywords.length > 0">
                <el-tag v-for="kw in service.keywords" :key="kw" type="info" size="small">
                  {{ kw }}
                </el-tag>
              </span>
              <span v-else>-</span>
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.serviceTypeLabel')">
              <el-tag type="primary" size="small">
                {{ serviceTypeText(service.service_type) }}
              </el-tag>
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.colCreatedAt')">
              {{ formatDate(service.created_at) }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.updatedAt')">
              {{ formatDate(service.updated_at) }}
            </el-descriptions-item>
          </el-descriptions>
        </el-card>
        <el-card :header="$t('service.registered.healthStatusTitle')">
          <el-descriptions :column="1" border>
            <el-descriptions-item :label="$t('service.registered.currentStatus')">
              <ServiceStatus kind="registered" :service="service" />
            </el-descriptions-item>
            <el-descriptions-item v-if="service.error_message" :label="$t('service.registered.errorMessage')">
              <el-text type="danger">{{ service.error_message }}</el-text>
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.colLastChecked')">
              {{ formatDate(service.last_checked_at) }}
            </el-descriptions-item>
          </el-descriptions>
        </el-card>
      </template>
      <template #configuration>
        <el-card :header="$t('service.registered.sectionAuthConfig')">
          <el-descriptions :column="1" border>
            <el-descriptions-item :label="$t('service.registered.authTypeLabel')">
              <el-tag type="info" size="small">
                {{ authTypeText(service.auth_type) }}
              </el-tag>
            </el-descriptions-item>
            <el-descriptions-item :label="$t('service.registered.authCredentials')">
              <el-tag v-if="service.has_auth_config" type="success" size="small">{{ $t('service.registered.configured') }}</el-tag>
              <el-tag v-else type="info" size="small">{{ $t('service.common.notConfigured') }}</el-tag>
            </el-descriptions-item>
          </el-descriptions>
        </el-card>
        <el-card v-if="service.metadata && Object.keys(service.metadata).length > 0" :header="$t('service.registered.metadataTitle')">
          <div class="metadata-box">
            <pre>{{ JSON.stringify(service.metadata, null, 2) }}</pre>
          </div>
        </el-card>

        <!-- 图层列表卡片 -->
        <el-card v-if="service.layers && service.layers.length > 0" :header="$t('service.registered.layersTitle')">
          <table class="layers-table">
            <thead>
              <tr>
                <th>{{ $t('service.registered.layerName') }}</th>
                <th>{{ $t('service.registered.layerDisplayName') }}</th>
                <th>{{ $t('service.registered.layerGeomType') }}</th>
                <th>{{ $t('service.registered.layerCrs') }}</th>
                <th>{{ $t('service.registered.layerStatus') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="layer in service.layers" :key="layer.id">
                <td><code>{{ layer.layer_name }}</code></td>
                <td>{{ layer.display_name || '-' }}</td>
                <td>{{ layer.geometry_type || '-' }}</td>
                <td>{{ layer.crs || '-' }}</td>
                <td>
                  <el-tag size="small" :type="layer.enabled ? 'success' : 'info'">
                    {{ layer.enabled ? $t('service.registered.layerEnabled') : $t('service.registered.layerDisabled') }}
                  </el-tag>
                </td>
              </tr>
            </tbody>
          </table>
        </el-card>
      </template>
      <template #invoke>
        <el-card :header="$t('service.registered.colEndpoint')">
          <el-descriptions :column="1" border>
            <el-descriptions-item :label="$t('service.registered.originalEndpoint')">
              <div class="endpoint-box">
                <code>{{ service.endpoint_url }}</code>
                <el-button @click="copyToClipboard(service.endpoint_url)" size="small">
                  {{ $t('service.common.copy') }}
                </el-button>
              </div>
            </el-descriptions-item>
            <el-descriptions-item v-if="service.endpoints?.proxy" :label="$t('service.registered.proxyEndpoint')">
              <div class="endpoint-box">
                <code>{{ service.endpoints.proxy }}</code>
                <el-button @click="copyToClipboard(service.endpoints.proxy)" size="small">
                  {{ $t('service.common.copy') }}
                </el-button>
              </div>
              <div class="help-text">{{ $t('service.registered.proxyHelp') }}</div>
              <el-button v-if="canTest" :disabled="proxyTesting" size="small" @click="testProxy">
                {{ $t('service.common.test') }}
              </el-button>
              <output v-if="canTest && proxyResult">{{ proxyResult }}</output>
            </el-descriptions-item>
            <el-descriptions-item v-if="service.health_check_url" :label="$t('service.registered.healthCheckUrlLabel')">
              <code>{{ service.health_check_url }}</code>
            </el-descriptions-item>
          </el-descriptions>
        </el-card>
      </template>
    </ServiceDetail>
  </div>
</template>

<script>
import ServiceStatus from '../components/ServiceStatus.vue'
import ServiceDetail from '../components/ServiceDetail.vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import registeredServiceAPI from '@/api/registeredService'
import { canTestOwnService, copyToClipboard as copyTextToClipboard } from '../utils/serviceHelper'
import { navigateServiceRoute } from '@/utils/moduleNavigation'
import { createAuthenticatedFetch, publishConsolePageDescriptor } from '@common-ui'
import { useAuthStore } from '../store/auth'

export default {
  name: 'RegisteredServiceDetail',
  components: { ServiceDetail, ServiceStatus },
  computed: {
    canTest() { return canTestOwnService(useAuthStore().authContext, this.service) },
    canUpdate() { return useAuthStore().hasPermission('service.external_registration.update') },
    canDelete() { return useAuthStore().hasPermission('service.external_registration.delete') }
  },
  watch: {
    '$route.params.id': {
      immediate: true,
      handler() {
        this.detailEpoch++
        this.service = null
        this.proxyResult = ''
        this.proxyTesting = false
        this.deleting = false
        this.refreshing = false
        this.checking = false
        return this.loadService()
      }
    },
    '$i18n.locale'() {
      this.publishPageDescriptor()
    }
  },
  data() {
    return {
      service: null,
      proxyResult: '',
      proxyTesting: false,
      detailEpoch: 0,
      loadSequence: 0,
      deleting: false,
      loading: false,
      refreshing: false,
      checking: false
    }
  },
  beforeUnmount() {
    this.detailEpoch++
    this.loadSequence++
  },
  methods: {
    async testProxy() {
      const epoch = this.detailEpoch
      this.proxyTesting = true
      this.proxyResult = ''
      try {
        const fetch = createAuthenticatedFetch(useAuthStore, { moduleName: 'Service' })
        const response = await fetch(this.service.endpoints.proxy, { redirect: 'error', credentials: 'omit' })
        if (this.detailEpoch === epoch) this.proxyResult = `HTTP ${response.status}`
        await response.body?.cancel()
      } catch (error) {
        if (this.detailEpoch === epoch) this.proxyResult = error.message
      } finally {
        if (this.detailEpoch === epoch) this.proxyTesting = false
      }
    },
    isCurrentService(id, epoch) {
      return this.detailEpoch === epoch && String(this.$route.params.id) === String(id)
    },
    publishPageDescriptor() {
      if (!this.service) return
      publishConsolePageDescriptor(this.$router, 'service', {
        title: this.$t('service.registered.recentVisitTitle'),
        subject: this.service.title || this.service.name || ''
      }).catch(() => {})
    },
    async loadService() {
      const id = this.$route.params.id
      const epoch = this.detailEpoch
      const sequence = ++this.loadSequence
      const isCurrent = () => this.isCurrentService(id, epoch) && sequence === this.loadSequence
      this.loading = true
      try {
        const response = await registeredServiceAPI.getService(id)
        if (!isCurrent()) return
        this.service = response
        this.publishPageDescriptor()
      } catch (error) {
        if (!isCurrent()) return
        ElMessage.error(this.$t('service.registered.loadFailed2') + ': ' + (error.message || this.$t('service.common.unknownError')))
        console.error('Failed to load service:', error)
        this.goBack()
      } finally {
        if (isCurrent()) this.loading = false
      }
    },

    async refreshMetadata() {
      if (!this.service || this.loading || this.refreshing) return
      const id = this.service.id
      const epoch = this.detailEpoch
      const isCurrent = () => this.isCurrentService(id, epoch)
      if (!isCurrent()) return
      this.refreshing = true
      try {
        await ElMessageBox.confirm(
          this.$t('service.registered.refreshConfirm'),
          this.$t('service.registered.refreshMetadata'),
          {
            type: 'warning', customClass: 'addp-message-box',
            confirmButtonText: this.$t('service.common.refresh'),
            cancelButtonText: this.$t('service.common.cancel'),
            distinguishCancelAndClose: true
          }
        )
        if (!isCurrent()) return
        await registeredServiceAPI.refreshMetadata(id, { force: true })
        if (!isCurrent()) return
        ElMessage.success(this.$t('service.registered.refreshSuccess'))
        await this.loadService()
      } catch (error) {
        if (!isCurrent()) return
        if (error === 'cancel' || error === 'close') return
        ElMessage.error(this.$t('service.registered.refreshFailed') + ': ' + (error.message || this.$t('service.common.unknownError')))
        console.error('Failed to refresh metadata:', error)
      } finally {
        if (isCurrent()) this.refreshing = false
      }
    },

    async healthCheck() {
      if (!this.service || this.loading || this.checking) return
      const id = this.service.id
      const epoch = this.detailEpoch
      const isCurrent = () => this.isCurrentService(id, epoch)
      if (!isCurrent()) return
      this.checking = true
      try {
        const response = await registeredServiceAPI.healthCheck(id)
        if (!isCurrent()) return
        const result = response
        ElMessage({
          message: this.$t('service.registered.healthCheckResult', { status: result.status, message: result.message, time: result.response_time }),
          type: result.status === 'healthy' ? 'success' : 'warning',
          showClose: true,
          duration: 6000
        })
        // 重新加载服务以更新健康状态
        await this.loadService()
      } catch (error) {
        if (!isCurrent()) return
        ElMessage.error(this.$t('service.registered.healthCheckFailed') + ': ' + (error.message || this.$t('service.common.unknownError')))
        console.error('Failed to perform health check:', error)
      } finally {
        if (isCurrent()) this.checking = false
      }
    },

    async handleDelete() {
      if (!this.service || this.loading || this.deleting) return
      const id = this.service.id
      const epoch = this.detailEpoch
      const isCurrent = () => this.isCurrentService(id, epoch)
      if (!isCurrent()) return
      this.deleting = true
      try {
        await ElMessageBox.confirm(
          this.$t('service.registered.deleteConfirm'),
          this.$t('service.common.deleteConfirmTitle'),
          {
            type: 'warning', customClass: 'addp-message-box',
            confirmButtonText: this.$t('service.common.delete'),
            cancelButtonText: this.$t('service.common.cancel'),
            confirmButtonClass: 'el-button--danger',
            autofocus: false, distinguishCancelAndClose: true
          }
        )
        if (!isCurrent()) return
        await registeredServiceAPI.deleteService(id)
        if (!isCurrent()) return
        ElMessage.success(this.$t('service.registered.deleteSuccess'))
        await this.goBack()
      } catch (error) {
        if (!isCurrent()) return
        if (error === 'cancel' || error === 'close') return
        ElMessage.error(this.$t('service.registered.deleteFailed') + ': ' + (error.message || this.$t('service.common.unknownError')))
        console.error('Failed to delete service:', error)
      } finally {
        if (isCurrent()) this.deleting = false
      }
    },

    async copyToClipboard(text) {
      const success = await copyTextToClipboard(text)
      if (success) {
        ElMessage.success(this.$t('service.common.copied'))
      } else {
        ElMessage.error(this.$t('service.common.copyFailed'))
      }
    },

    serviceTypeText(serviceType) {
      const typeMap = {
        wms: 'WMS - Web Map Service',
        wfs: 'WFS - Web Feature Service',
        wmts: 'WMTS - Web Map Tile Service',
        ogc_api: 'OGC API Features',
        xyz: 'XYZ Tiles',
        rest: 'REST API'
      }
      return typeMap[serviceType] || serviceType.toUpperCase()
    },

    authTypeText(authType) {
      const typeMap = {
        none: this.$t('service.registered.authNone'),
        basic: 'Basic Auth',
        bearer: 'Bearer Token',
        api_key: 'API Key'
      }
      return typeMap[authType] || authType
    },

    formatDate(dateString) {
      if (!dateString) return '-'
      return new Date(dateString).toLocaleString(this.$i18n.locale)
    },

    goBack() {
      navigateServiceRoute(this.$router, '/services', { history: 'replace' })
    },

    goToEdit() {
      if (!this.service || this.loading || !this.isCurrentService(this.service.id, this.detailEpoch)) return
      navigateServiceRoute(this.$router, `/services/${this.service.id}/edit`)
    }
  }
}
</script>

<style scoped>
.endpoint-box {
  display: flex;
  align-items: center;
  gap: 10px;
}

.endpoint-box code {
  flex: 1;
  padding: 8px 12px;
  background-color: var(--addp-bg-secondary);
  border: 1px solid var(--addp-border-color);
  border-radius: 4px;
  font-size: 13px;
  word-break: break-all;
}

.help-text {
  margin-top: 6px;
  font-size: 12px;
  color: var(--addp-text-secondary);
}

.metadata-box {
  background-color: var(--addp-bg-secondary);
  border: 1px solid var(--addp-border-color);
  border-radius: 4px;
  padding: 16px;
  overflow-x: auto;
}

.metadata-box pre {
  margin: 0;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  line-height: 1.5;
  color: var(--addp-text-primary);
}

.layers-table {
  width: 100%;
  border-collapse: collapse;
}

.layers-table thead {
  background-color: var(--addp-bg-secondary);
}

.layers-table th,
.layers-table td {
  padding: 12px;
  text-align: left;
  border-bottom: 1px solid var(--addp-border-color);
  font-size: 14px;
}

.layers-table th {
  font-weight: 500;
  color: var(--addp-text-primary);
}

.layers-table tbody tr:hover {
  background-color: var(--addp-bg-secondary);
}

code {
  padding: 2px 6px;
  background-color: var(--addp-bg-secondary);
  border: 1px solid var(--addp-border-color);
  border-radius: 3px;
  font-family: 'Courier New', monospace;
  font-size: 13px;
  color: var(--el-color-primary);
}
</style>

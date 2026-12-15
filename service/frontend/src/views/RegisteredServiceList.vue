<template>
  <ServiceList kind="registered" :rows="services" :loading="loading" :total="total" :error="error"
    :can-create="canCreate" @create="goToCreate" @detail="goToDetail" @load="loadServices">
    <el-table-column :label="$t('service.registered.colServiceType')" min-width="102">
      <template #default="{ row }">{{ serviceTypeText(row.service_type) }}</template>
    </el-table-column>
    <el-table-column :label="$t('service.registered.colEndpoint')" prop="endpoint_url" min-width="180" show-overflow-tooltip />
    <el-table-column :label="$t('service.registered.colAuthType')" min-width="110">
      <template #default="{ row }">{{ authTypeText(row.auth_type) }}</template>
    </el-table-column>
    <el-table-column :label="$t('service.registered.colLastChecked')" min-width="150">
      <template #default="{ row }">{{ formatDate(row.last_checked_at) }}</template>
    </el-table-column>
    <template #actions="{ row }">
      <el-button v-if="canUpdate" link type="primary" @click="goToEdit(row.id)">{{ $t('service.common.edit') }}</el-button>
      <el-dropdown trigger="click">
        <el-button link type="primary">{{ $t('service.management.more') }}</el-button>
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item @click="healthCheck(row.id)">{{ $t('service.registered.healthCheck') }}</el-dropdown-item>
            <el-dropdown-item v-if="canUpdate" @click="refreshMetadata(row.id)">{{ $t('service.registered.refreshMetadata') }}</el-dropdown-item>
            <el-dropdown-item v-if="canDelete" divided :disabled="deleting" @click="confirmDelete(row.id)">{{ $t('service.common.delete') }}</el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
    </template>
  </ServiceList>
</template>

<script>
import ServiceList from '../components/ServiceList.vue'
import { useAuthStore } from '@/store/auth'
import { ElMessage, ElMessageBox } from 'element-plus'
import registeredServiceAPI from '@/api/registeredService'
import { navigateServiceRoute } from '@/utils/moduleNavigation'

export default {
  name: 'RegisteredServiceList',
  components: { ServiceList },
  data() {
    return {
      services: [],
      request: 0,
      filters: null,
      total: 0,
      deleting: false,
      loading: false,
      error: null
    }
  },
  computed: {
    canCreate() { return useAuthStore().hasPermission('service.external_registration.create') },
    canUpdate() { return useAuthStore().hasPermission('service.external_registration.update') },
    canDelete() { return useAuthStore().hasPermission('service.external_registration.delete') },
  },
  methods: {
    async loadServices(filters = this.filters) {
      this.filters = filters
      const current = ++this.request
      this.loading = true
      this.error = null
      try {
        const { page, limit, search } = filters
        const params = { page, limit }
        if (search) params.search = search

        const response = await registeredServiceAPI.listServices(params)
        if (current !== this.request) return
        this.services = response.data || []
        this.total = response.total || 0
      } catch (error) {
        if (current !== this.request) return
        this.services = []
        this.error = this.$t('service.registered.loadFailed') + ': ' + (error.message || this.$t('service.common.unknownError'))
        console.error('Failed to load registered services:', error)
      } finally {
        if (current === this.request) this.loading = false
      }
    },

    async confirmDelete(id) {
      if (this.deleting) return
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
        await registeredServiceAPI.deleteService(id)
        ElMessage.success(this.$t('service.registered.deleteSuccess'))
        if (this.services.length === 1 && this.filters.page > 1) this.filters.page--
        else await this.loadServices()
      } catch (error) {
        if (error === 'cancel' || error === 'close') return
        ElMessage.error(this.$t('service.registered.deleteFailed') + ': ' + (error.message || this.$t('service.common.unknownError')))
        console.error('Failed to delete registered service:', error)
      } finally {
        this.deleting = false
      }
    },

    async refreshMetadata(id) {
      try {
        await registeredServiceAPI.refreshMetadata(id, { force: false })
        ElMessage.success(this.$t('service.registered.refreshSuccess'))
        await this.loadServices()
      } catch (error) {
        ElMessage.error(this.$t('service.registered.refreshFailed') + ': ' + (error.message || this.$t('service.common.unknownError')))
        console.error('Failed to refresh metadata:', error)
      }
    },

    async healthCheck(id) {
      try {
        const response = await registeredServiceAPI.healthCheck(id)
        const result = response
        ElMessage({
          message: this.$t('service.registered.healthCheckResult', { status: result.status, message: result.message, time: result.response_time }),
          type: result.status === 'healthy' ? 'success' : 'warning',
          showClose: true,
          duration: 6000
        })
        await this.loadServices()
      } catch (error) {
        ElMessage.error(this.$t('service.registered.healthCheckFailed') + ': ' + (error.message || this.$t('service.common.unknownError')))
        console.error('Failed to perform health check:', error)
      }
    },

    serviceTypeText(serviceType) {
      const typeMap = {
        wms: 'WMS',
        wfs: 'WFS',
        wmts: 'WMTS',
        ogc_api: 'OGC API',
        xyz: 'XYZ',
        rest: 'REST'
      }
      return typeMap[serviceType] || serviceType.toUpperCase()
    },

    authTypeText(authType) {
      const typeMap = {
        none: this.$t('service.registered.authNone'),
        basic: 'Basic',
        bearer: 'Bearer',
        api_key: 'API Key'
      }
      return typeMap[authType] || authType
    },

    formatDate(dateString) {
      if (!dateString) return '-'
      return new Date(dateString).toLocaleString(this.$i18n.locale)
    },

    goToCreate() {
      navigateServiceRoute(this.$router, '/services/create')
    },

    goToDetail(id) {
      navigateServiceRoute(this.$router, `/services/${id}`)
    },

    goToEdit(id) {
      navigateServiceRoute(this.$router, `/services/${id}/edit`)
    },

  }
}
</script>

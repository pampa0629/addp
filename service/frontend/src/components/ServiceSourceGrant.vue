<template>
  <el-card :header="t('service.sourceGrant.title')" data-testid="service-source-grant">
    <p v-if="!revision">{{ t('service.sourceGrant.unbound') }}</p>
    <template v-else>
      <el-descriptions :column="1" border>
        <el-descriptions-item :label="t('service.sourceGrant.revision')"><code>{{ revision }}</code></el-descriptions-item>
        <el-descriptions-item :label="t('service.sourceGrant.status')">
          <el-tag :type="status === 'issued' ? 'success' : status === 'revoked' || status === 'expired' ? 'danger' : 'info'">{{ t('service.sourceGrant.' + status) }}</el-tag>
          <el-button v-if="canRead && engineId && itemId" link type="primary" :loading="status === 'loading'" @click="load">{{ t('service.common.refresh') }}</el-button>
          <el-button v-if="canReissue" link type="warning" :loading="reissuing" @click="reissue">{{ t('service.sourceGrant.reissue') }}</el-button>
        </el-descriptions-item>
        <el-descriptions-item v-if="record" :label="t('service.sourceGrant.expires')">
          {{ record.expires_at ? new Date(record.expires_at).toLocaleString(locale) : t('service.sourceGrant.untilRevoked') }}
        </el-descriptions-item>
      </el-descriptions>
      <p>
        {{ t('service.sourceGrant.hint', { id: itemId || '—' }) }}
        <el-button v-if="record && auth.hasPermission('system.engine.read')" link type="primary"
          @click="openConsoleRoute('/system/engines/' + encodeURIComponent(engineId) + '?tab=data-authorization')">
          {{ t('service.sourceGrant.open') }}
        </el-button>
      </p>
    </template>
  </el-card>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { openConsoleRoute } from '@common-ui'
import { listServiceSourceGrants, sourceGrantState } from '@common-ui/api/serviceSourceGrants'
import { useAuthStore } from '../store/auth'
import client from '../api/client'
import queryServiceAPI from '../api/queryService'
import { ElMessage } from 'element-plus'

const props = defineProps({ kind: String, service: Object, engineId: [Number, String], itemId: [Number, String] })
const emit = defineEmits(['reissued'])
const { t, locale } = useI18n()
const auth = useAuthStore()
const canRead = computed(() => auth.hasPermission('system.engine_access_grant.read'))
const canReissue = computed(() => props.kind === 'query' && props.service?.can_manage && status.value === 'revoked' && auth.hasPermission('service.definition.update'))
const reissuing = ref(false)
const revision = computed(() => props.service.source_revision)
const record = ref(null)
const status = ref('unknown')
let sequence = 0
let timer
function updateState() {
  status.value = sourceGrantState(record.value)
  if (status.value === 'issued' && record.value.expires_at) {
    timer = setTimeout(updateState, Math.min(2147483647, Math.max(1, Date.parse(record.value.expires_at) - Date.now())))
  }
}
async function reissue() {
  if (!canReissue.value || reissuing.value) return
  reissuing.value = true
  try {
    const updated = await queryServiceAPI.reissueSourceGrant(props.service.id, props.service.version)
    ElMessage.success(t('service.sourceGrant.reissueSuccess'))
    emit('reissued', updated)
  } catch (e) {
    ElMessage.error(e.response?.data?.error || t('service.sourceGrant.reissueFailed'))
  } finally {
    reissuing.value = false
  }
}

async function load() {
  const request = ++sequence
  clearTimeout(timer)
  record.value = null
  status.value = canRead.value ? 'unknown' : 'restricted'
  const { engineId, itemId, service, kind } = props
  if (!canRead.value || !engineId || !itemId || !revision.value) return
  status.value = 'loading'
  try {
    const rows = await listServiceSourceGrants(client, engineId, itemId)
    if (request !== sequence) return
    record.value = rows.find(row => row.service_type === kind && row.service_id === service.id && row.revision === revision.value)
    if (record.value) updateState()
    else status.value = 'unknown'
  } catch (e) {
    if (request === sequence) status.value = e.response?.status === 403 ? 'restricted' : 'unknown'
  }
}
watch([revision, canRead, () => props.service.id, () => props.kind, () => props.engineId, () => props.itemId], load, { immediate: true })
onBeforeUnmount(() => { sequence++; clearTimeout(timer) })
</script>

<style scoped>
p { color: var(--addp-text-secondary); margin: 12px 0 0; line-height: 1.6; }
.el-button { margin-inline-start: 12px; }
</style>

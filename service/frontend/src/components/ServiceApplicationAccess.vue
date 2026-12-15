<template>
  <section v-if="access.can_manage || failed" v-loading="busy">
    <el-alert v-if="failed" type="error" :closable="false" :title="t('service.access.failed')">
      <el-button link @click="load">{{ t('service.common.refresh') }}</el-button>
    </el-alert>
    <template v-if="access.can_manage">
      <div class="access-row">
        <el-select v-model="selected" filterable clearable :disabled="busy" @input="selected = ''" :aria-label="t('service.access.consumer')" :placeholder="t('service.access.consumer')">
          <el-option v-for="app in available" :key="app.id" :label="label(app)" :value="app.id" />
        </el-select>
        <el-button type="primary" :disabled="busy || !available.some(app => app.id === selected)" @click="change('consumers', selected, true)">{{ t('service.access.grant') }}</el-button>
      </div>
      <el-table :data="granted" row-key="id" :empty-text="t('service.access.empty')">
        <el-table-column :label="t('service.access.application')" min-width="180">
          <template #default="{ row }">{{ label(row) }}</template>
        </el-table-column>
        <el-table-column :label="t('service.common.status')" min-width="120">
          <template #default="{ row }">
            <el-tag :type="row.active ? 'success' : 'info'">{{ t(row.active ? 'service.common.enabled' : 'service.access.suspended') }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="t('service.common.actions')" width="100" fixed="right">
          <template #default="{ row }">
            <el-popconfirm :confirm-button-text="t('service.common.confirm')" :cancel-button-text="t('service.common.cancel')"
              :title="t('service.access.confirm', { name: label(row) })" @confirm="change('consumers', row.id, false)">
              <template #reference><el-button link type="danger" :disabled="busy">{{ t('service.access.revoke') }}</el-button></template>
            </el-popconfirm>
          </template>
        </el-table-column>
      </el-table>
      <details v-if="access.owner">
        <summary>{{ t('service.access.managers') }} · {{ access.managers?.length || 0 }}</summary>
        <p>{{ t('service.access.hint') }}</p>
        <div class="access-row">
          <AccessMemberSelect v-model="member" :path="path" :disabled="busy" :excluded="excluded" />
          <el-button :disabled="busy || !validMemberId(member) || excluded.includes(member)" @click="change('managers', member, true)">{{ t('service.access.assign') }}</el-button>
        </div>
        <div v-for="row in access.managers" :key="row.membership_id" class="access-row">
          <span>{{ memberLabel(row) }}</span>
          <el-button link type="danger" :disabled="busy" @click="change('managers', row.membership_id, false)">{{ t('service.access.remove') }}</el-button>
        </div>
      </details>
    </template>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import client from '../api/client'
import AccessMemberSelect from './AccessMemberSelect.vue'
import { memberLabel, validMemberId } from './accessMember'
import { useAuthStore } from '../store/auth'

const emit = defineEmits(['visibility'])
const props = defineProps({ kind: { type: String, required: true }, serviceId: { type: Number, required: true } })
const { t } = useI18n()
const path = '/service/application-access/' + props.kind + '/' + props.serviceId
const access = ref({})
const busy = ref(false)
const failed = ref(false)
const selected = ref('')
const member = ref('')
const auth = useAuthStore()
const excluded = computed(() => [
  auth.authContext?.context?.tenant_membership_id,
  ...(access.value.managers || []).map(row => row.membership_id)
])
const available = computed(() => access.value.applications?.filter(app => app.active && !app.granted) || [])
const granted = computed(() => access.value.applications?.filter(app => app.granted) || [])
const label = app => app.name + ' · ' + app.id

async function change(target, id, grant) {
  if (busy.value) return
  busy.value = true
  failed.value = false
  try {
    if (target) await client[grant ? 'put' : 'delete'](path + '/' + target + '/' + id)
    selected.value = member.value = ''
    access.value = await client.get(path)
  } catch {
    access.value = {}
    failed.value = true
  } finally {
    emit('visibility', Boolean(access.value.can_manage || failed.value))
    busy.value = false
  }
}
const load = () => change()
onMounted(load)
</script>

<style scoped>
.access-row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin: 0 0 12px; }
.access-row .el-select { width: min(360px, 100%); }
summary { cursor: pointer; }
p, summary { color: var(--addp-text-secondary); font-size: 13px; margin: 12px 0; }
</style>

<template>
  <section v-loading="busy" class="member-access">
    <p>{{ t(scopeKey) }}</p>
    <div class="access-row">
      <AccessMemberSelect v-model="member" :path="path" :disabled="busy || !grants" :excluded="excluded"
        @update:model-value="error = ''" />
      <el-button @click="grant" type="primary" :disabled="!canGrant">{{ t('service.access.grant') }}</el-button>
      <el-button :disabled="busy" @click="load">{{ t('service.common.refresh') }}</el-button>
    </div>
    <el-alert v-if="error" type="error" :closable="false" :title="t(error)" />
    <el-table v-if="grants" :data="grants" row-key="membership_id" :empty-text="t('service.memberAccess.empty')">
      <el-table-column :label="t('service.access.displayName')" min-width="145">
        <template #default="{ row }">{{ row.display_name || t('service.common.unknown') }}</template>
      </el-table-column>
      <el-table-column :label="t('service.access.username')" min-width="145">
        <template #default="{ row }">{{ row.username || '—' }}</template>
      </el-table-column>
      <el-table-column prop="membership_id" :label="t('service.access.member')" min-width="150" />
      <el-table-column :label="t('service.memberAccess.grantedAt')" min-width="185">
        <template #default="{ row }">{{ new Date(row.granted_at).toLocaleString(locale) }}</template>
      </el-table-column>
      <el-table-column :label="t('service.common.actions')" width="100" fixed="right">
        <template #default="{ row }">
          <el-popconfirm :title="t(confirmKey, { id: memberLabel(row) })" width="260"
            :confirm-button-text="t('service.common.confirm')" :cancel-button-text="t('service.common.cancel')"
            @confirm="change(row.membership_id, false)">
            <template #reference>
              <el-button link type="danger" :disabled="busy">{{ t('service.access.revoke') }}</el-button>
            </template>
          </el-popconfirm>
        </template>
      </el-table-column>
    </el-table>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { useI18n } from 'vue-i18n'
import client from '../api/client'
import AccessMemberSelect from './AccessMemberSelect.vue'
import { memberLabel, validMemberId } from './accessMember'

const props = defineProps({ kind: { type: String, required: true }, serviceId: { type: Number, required: true } })
const { t, locale } = useI18n()
const query = props.kind === 'query'
const path = (query ? '/service/query/' : '/service/maps/') + props.serviceId + '/access-grants'
const scopeKey = query ? 'service.memberAccess.queryScope' : 'service.memberAccess.scope'
const confirmKey = query ? 'service.memberAccess.queryConfirm' : 'service.memberAccess.confirm'
const member = ref('')
const grants = ref(null)
const busy = ref(false)
const error = ref('')
const excluded = computed(() => grants.value?.map(row => row.membership_id) || [])
const canGrant = computed(() => grants.value && !busy.value && validMemberId(member.value) && !excluded.value.includes(member.value))

function grant() {
  if (canGrant.value) change(member.value, true)
}

async function load() {
  busy.value = true
  error.value = ''
  member.value = ''
  try {
    grants.value = (await client.get(path)).data
  } catch {
    grants.value = null
    error.value = 'service.memberAccess.unavailable'
  } finally {
    busy.value = false
  }
}

async function change(id, granting) {
  if (busy.value) return
  busy.value = true
  try {
    await client[granting ? 'put' : 'delete'](path + '/' + id)
  } catch (failure) {
    busy.value = false
    if (failure.response?.status === 403) {
      error.value = 'service.memberAccess.denied'
    } else {
      grants.value = null
      error.value = 'service.memberAccess.failed'
    }
    return
  }
  ElMessage.success(t(granting ? 'service.memberAccess.granted' : 'service.memberAccess.revoked', { id }))
  await load()
}

onMounted(load)
</script>

<style scoped>
.member-access { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
p { margin: 0; color: var(--addp-text-secondary); }
.access-row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
</style>

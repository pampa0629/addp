<template>
  <section v-loading="busy" class="member-access">
    <p>{{ t('service.memberAccess.scope') }}</p>
    <form @submit.prevent="grant">
      <el-input v-model.trim="member" inputmode="numeric" clearable :disabled="busy || !grants" @input="error = ''"
        :aria-label="t('service.access.member')" :placeholder="t('service.access.member')" />
      <el-button native-type="submit" type="primary" :disabled="!canGrant">{{ t('service.access.grant') }}</el-button>
      <el-button :disabled="busy" @click="load">{{ t('service.common.refresh') }}</el-button>
    </form>
    <p v-if="validation" role="alert" class="invalid">{{ t(validation) }}</p>
    <el-alert v-if="error" type="error" :closable="false" :title="t(error)" />
    <el-table v-if="grants" :data="grants" row-key="membership_id" :empty-text="t('service.memberAccess.empty')">
      <el-table-column prop="membership_id" :label="t('service.access.member')" min-width="150" />
      <el-table-column :label="t('service.memberAccess.grantedAt')" min-width="185">
        <template #default="{ row }">{{ new Date(row.granted_at).toLocaleString(locale) }}</template>
      </el-table-column>
      <el-table-column :label="t('service.common.actions')" width="100" fixed="right">
        <template #default="{ row }">
          <el-popconfirm :title="t('service.memberAccess.confirm', { id: row.membership_id })" width="260"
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

const props = defineProps({ serviceId: { type: Number, required: true } })
const { t, locale } = useI18n()
const path = '/service/maps/' + props.serviceId + '/access-grants'
const member = ref('')
const grants = ref(null)
const busy = ref(false)
const error = ref('')
const validation = computed(() => {
  if (!member.value) return ''
  // The map endpoint parses the decimal membership ID as uint32. Keep the DTO value as a string.
  if (!/^[1-9]\d*$/.test(member.value) || Number(member.value) > 0xffffffff) return 'service.memberAccess.invalid'
  return grants.value?.some(row => row.membership_id === member.value) ? 'service.memberAccess.duplicate' : ''
})
const canGrant = computed(() => Boolean(grants.value && !busy.value && member.value && !validation.value))

function grant() {
  if (canGrant.value) change(member.value, true)
}

async function load() {
  busy.value = true
  error.value = ''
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
  if (granting) member.value = ''
  ElMessage.success(t(granting ? 'service.memberAccess.granted' : 'service.memberAccess.revoked', { id }))
  await load()
}

onMounted(load)
</script>

<style scoped>
.member-access { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
p { margin: 0; color: var(--addp-text-secondary); }
.invalid { color: var(--el-color-danger); font-size: 13px; }
form { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.el-input { width: min(300px, 100%); }
</style>

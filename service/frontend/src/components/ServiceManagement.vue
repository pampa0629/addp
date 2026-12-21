<template>
  <section v-loading="busy">
    <el-alert v-if="failed" :title="t('service.access.failed')" type="error" :closable="false">
      <el-button link @click="load">{{ t('service.common.refresh') }}</el-button>
    </el-alert>
    <template v-if="view">
      <el-descriptions :column="1" border>
        <el-descriptions-item :label="t('service.stewards.owner')">
          {{ ownerLabel }}
          <el-tag v-if="view.owner" size="small">{{ t('service.stewards.me') }}</el-tag>
        </el-descriptions-item>
      </el-descriptions>
      <h3>{{ t('service.stewards.managers') }}</h3>
      <p>{{ t('service.stewards.hint') }}</p>
      <div v-if="editable" class="controls">
        <AccessMemberSelect v-model="member" :path="path" :excluded="[auth.authContext?.context?.tenant_membership_id]" :disabled="busy" />
        <el-button type="primary" :disabled="!selectable || assigned" @click="change('managers', member, true)">
          {{ t('service.stewards.assign') }}
        </el-button>
        <el-popconfirm :title="t('service.stewards.confirm', { id: member })" :width="320"
          :confirm-button-text="t('service.stewards.transfer')" :cancel-button-text="t('service.common.cancel')"
          @confirm="change('owner', member, true)">
          <template #reference>
            <el-button :disabled="!selectable">{{ t('service.stewards.transfer') }}</el-button>
          </template>
        </el-popconfirm>
      </div>
      <el-table :data="view.managers" :empty-text="t('service.stewards.empty')">
        <el-table-column :label="t('service.access.displayName')" prop="display_name" />
        <el-table-column :label="t('service.access.username')" prop="username" />
        <el-table-column :label="t('service.access.member')" prop="membership_id" />
        <el-table-column v-if="editable" :label="t('service.common.actions')" width="110">
          <template #default="{ row }">
            <el-popconfirm :title="t('service.stewards.remove', { id: row.membership_id })"
              :confirm-button-text="t('service.access.remove')" :cancel-button-text="t('service.common.cancel')"
              @confirm="change('managers', row.membership_id, false)">
              <template #reference><el-button link type="danger" :disabled="busy">{{ t('service.access.remove') }}</el-button></template>
            </el-popconfirm>
          </template>
        </el-table-column>
      </el-table>
    </template>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import client from '../api/client'
import { useAuthStore } from '../store/auth'
import AccessMemberSelect from './AccessMemberSelect.vue'
import { memberLabel, validMemberId } from './accessMember'

const props = defineProps({ kind: { type: String, required: true }, serviceId: { type: Number, required: true } })
const emit = defineEmits(['transferred'])
const path = '/service/management/' + props.kind + '/' + props.serviceId
const { t } = useI18n()
const auth = useAuthStore()
const view = ref(null)
const busy = ref(false)
const failed = ref(false)
const member = ref('')
const ownerLabel = computed(() => {
  if (view.value.current_owner) return memberLabel(view.value.current_owner)
  return view.value.initial_principal
    ? t('service.stewards.principal', { id: view.value.initial_principal })
    : t('service.stewards.admin')
})
const editable = computed(() => view.value?.owner && auth.hasPermission('service.definition.update'))
const selectable = computed(() => !busy.value && validMemberId(member.value) && member.value !== auth.authContext?.context?.tenant_membership_id)
const assigned = computed(() => view.value?.managers.some(row => row.membership_id === member.value))

async function change(target, id, assign) {
  if (busy.value) return
  busy.value = true
  failed.value = false
  try {
    if (target) await client[assign ? 'put' : 'delete'](path + '/' + target + '/' + id)
    member.value = ''
    if (target === 'owner') {
      view.value = null
      emit('transferred')
      return
    }
    view.value = await client.get(path)
  } catch {
    view.value = null
    failed.value = true
  } finally {
    busy.value = false
  }
}
const load = () => change()
onMounted(load)
</script>

<style scoped>
.controls { display: flex; flex-wrap: wrap; gap: 12px; margin-block: 16px; }
.controls .el-button + .el-button { margin-left: 0; }
p { color: var(--addp-text-secondary); }
</style>

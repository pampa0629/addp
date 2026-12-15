<template>
  <section v-if="access.can_manage || failed" v-loading="busy">
    <el-divider content-position="left">{{ t('service.access.title') }}</el-divider>
    <el-alert v-if="failed" type="error" :closable="false" :title="t('service.access.failed')">
      <el-button link @click="load">{{ t('service.common.refresh') }}</el-button>
    </el-alert>
    <template v-if="access.can_manage">
      <div class="access-row">
        <el-select v-model="selected" filterable :aria-label="t('service.access.consumer')" :placeholder="t('service.access.consumer')">
          <el-option v-for="app in available" :key="app.id" :label="label(app)" :value="app.id" />
        </el-select>
        <el-button type="primary" :disabled="busy || !selected" @click="change('consumers', selected, true)">{{ t('service.access.grant') }}</el-button>
      </div>
      <p v-if="!granted.length">{{ t('service.access.empty') }}</p>
      <div v-for="app in granted" :key="app.id" class="access-row">
        <span>{{ label(app) }} {{ app.active ? '' : t('service.access.suspended') }}</span>
        <el-popconfirm :confirm-button-text="t('service.common.confirm')" :cancel-button-text="t('service.common.cancel')" :title="t('service.access.confirm', { name: label(app) })" @confirm="change('consumers', app.id, false)">
          <template #reference><el-button link type="danger">{{ t('service.access.revoke') }}</el-button></template>
        </el-popconfirm>
      </div>
      <details v-if="access.owner">
        <summary>{{ t('service.access.managers') }} · {{ access.managers?.length || 0 }}</summary>
        <p>{{ t('service.access.hint') }}</p>
        <div class="access-row">
          <el-input v-model.trim="member" inputmode="numeric" :aria-label="t('service.access.member')" :placeholder="t('service.access.member')" />
          <el-button :disabled="busy || !/^[1-9]\d*$/.test(member) || access.managers?.includes(member)" @click="change('managers', member, true)">{{ t('service.access.assign') }}</el-button>
        </div>
        <div v-for="id in access.managers" :key="id" class="access-row">
          <span>{{ t('service.access.member') }} · {{ id }}</span>
          <el-button link type="danger" @click="change('managers', id, false)">{{ t('service.access.remove') }}</el-button>
        </div>
      </details>
    </template>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import client from '../api/client'

const emit = defineEmits(['visibility'])
const props = defineProps({ kind: { type: String, required: true }, serviceId: { type: Number, required: true } })
const { t } = useI18n()
const path = '/service/application-access/' + props.kind + '/' + props.serviceId
const access = ref({})
const busy = ref(false)
const failed = ref(false)
const selected = ref('')
const member = ref('')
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
.access-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin: 10px 0; }
.access-row span { overflow-wrap: anywhere; }
summary { cursor: pointer; }
p, summary { color: var(--addp-text-secondary); font-size: 13px; margin: 12px 0; }
</style>

<template>
  <el-button v-if="auth.hasPermission('service.definition.publish') && (!row.published || (row.offline && row.publisher_self))"
    :link="inline" type="primary" :loading="busy" @click="emit('change', row, 'publish')">
    {{ t(row.offline ? 'service.map.resume' : 'service.map.publish') }}
  </el-button>
  <template v-if="row.published && row.publisher_self && !row.offline">
    <el-button v-if="auth.hasPermission('service.definition.offline')" :link="inline" :loading="busy"
      type="warning" @click="emit('change', row, 'offline')">{{ t('service.map.offline') }}</el-button>
    <el-button v-if="auth.hasPermission('service.data_read.execute')" :link="inline" :loading="busy"
      type="primary" @click="emit('preview', row)">{{ t('service.map.preview') }}</el-button>
  </template>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../store/auth'

defineProps({ row: { type: Object, required: true }, inline: Boolean, busy: Boolean })
const emit = defineEmits(['change', 'preview'])
const auth = useAuthStore()
const { t } = useI18n()
</script>

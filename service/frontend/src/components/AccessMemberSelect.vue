<template>
  <div class="member-picker">
    <el-select v-model="selected" remote filterable maxlength="128" clearable value-on-clear="" @input="onInput" :disabled="disabled"
      :aria-label="t('service.access.searchMember')" :placeholder="t('service.access.searchMember')"
      :remote-method="search" :loading="loading" @visible-change="resetSearch">
      <el-option v-for="row in options" :key="row.membership_id" :value="row.membership_id"
        :label="memberLabel(row)" :disabled="excluded.includes(row.membership_id)" />
      <template v-if="options.length === 20" #footer>{{ t('service.access.refineSearch') }}</template>
    </el-select>
    <span v-if="failed" role="alert">{{ t('service.access.searchFailed') }}</span>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { memberLabel, validMemberId } from './accessMember'
import client from '../api/client'

const selected = defineModel({ type: String, required: true })
const props = defineProps({
  path: { type: String, required: true },
  excluded: { type: Array, required: true },
  disabled: Boolean
})
const { t } = useI18n()
const options = ref([])
const loading = ref(false)
const failed = ref(false)
let sequence = 0

// Clear the previous choice immediately, before Element Plus debounces the next lookup.
function onInput() {
  selected.value = ''
  search('')
}

function resetSearch(open) {
  if (!open) search('')
}

async function search(input) {
  const request = ++sequence
  const keyword = input.trim()
  options.value = []
  failed.value = false
  loading.value = Boolean(keyword)
  if (!keyword) return
  try {
    const rows = await client.post(props.path + '/member-search', { search: keyword })
    if (request === sequence) options.value = rows.filter(row => validMemberId(row.membership_id))
  } catch {
    if (request === sequence) failed.value = true
  } finally {
    if (request === sequence) loading.value = false
  }
}
</script>

<style scoped>
.member-picker { width: min(360px, 100%); }
[role="alert"] { display: block; margin-top: 4px; font-size: 13px; color: var(--el-color-danger); }
</style>

<template>
  <div class="source-read-request">
    <el-button type="primary" :loading="busy" @click="submit">{{ t('knowledge.requestSourceRead') }}</el-button>
    <el-button v-if="requestId" text :loading="busy" @click="refresh">{{ t('knowledge.refreshSourceReadRequest') }}</el-button>
    <el-button v-if="requestId && status === 'pending'" text :loading="busy" @click="withdraw">
      {{ t('knowledge.cancelSourceReadRequest') }}
    </el-button>
    <p>{{ status ? t('knowledge.sourceReadRequestStatus_' + status) : t('knowledge.sourceReadRequestHint') }}</p>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cancelSourceReadRequest, createSourceReadRequest, getSourceReadRequest } from '../api/source'
import { sourceReadRequestStatusLabel } from '../sourceReadRequest'

const props = defineProps({
  library: { type: String, required: true },
  locator: { type: String, required: true },
  name: String
})
const { t } = useI18n()
// Each keyed instance owns only its document's request, including late responses.
const busy = ref(false), requestId = ref(''), status = ref('')

async function run(work) {
  if (busy.value) return
  busy.value = true
  try {
    const result = await work()
    status.value = sourceReadRequestStatusLabel(result.status)
  } catch (error) {
    status.value = error?.response?.data?.error_code === 'source_read_already_granted' ? 'approved' : 'unavailable'
  } finally {
    busy.value = false
  }
}

function submit() {
  return run(async () => {
    const result = await createSourceReadRequest({
      locator: props.locator,
      library: props.library,
      purpose: 'knowledge.read',
      reason: t('knowledge.sourceReadReason', { library: props.library, name: props.name || t('knowledge.preview') })
    })
    requestId.value = result.request_id || ''
    return result
  })
}

function refresh() {
  if (requestId.value) return run(() => getSourceReadRequest(requestId.value))
}

function withdraw() {
  if (requestId.value && status.value === 'pending') return run(() => cancelSourceReadRequest(requestId.value))
}
</script>

<style scoped>
.source-read-request { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-top: 10px; }
p { flex: 1 1 100%; margin: 0; line-height: 1.7; color: var(--addp-text-secondary); }
</style>

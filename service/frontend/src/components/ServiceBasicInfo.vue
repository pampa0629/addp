<template>
  <el-button :disabled="disabled" @click="open">{{ t('service.management.editInfo') }}</el-button>
  <el-dialog v-model="visible" :title="t('service.management.editInfo')" width="min(520px, 92vw)" append-to-body
    :close-on-click-modal="false" :close-on-press-escape="!saving" :show-close="!saving">
    <el-form label-position="top" @submit.prevent="save">
      <el-form-item :label="t('service.query.titleLabel')" required>
        <el-input v-model="draft.title" :disabled="saving" :maxlength="kind === 'map' ? 200 : 255" show-word-limit />
      </el-form-item>
      <template v-if="kind === 'query'">
        <el-form-item :label="t('service.query.descriptionLabel')">
          <el-input v-model="draft.description" :disabled="saving" type="textarea" :rows="3" />
        </el-form-item>
        <el-form-item :label="t('service.query.keywordsLabel')">
          <el-select v-model="draft.keywords" multiple filterable allow-create default-first-option :reserve-keyword="false"
            :disabled="saving" :placeholder="t('service.management.addKeyword')" />
        </el-form-item>
      </template>
    </el-form>
    <el-alert v-if="error" type="warning" :closable="false" :title="error" />
    <p v-else>{{ t('service.management.infoHint') }}</p>
    <template #footer>
      <el-button :disabled="saving" @click="visible = false">{{ t('service.common.cancel') }}</el-button>
      <el-button v-if="conflict" type="primary" @click="reload">{{ t('service.query.reloadDefinition') }}</el-button>
      <el-button v-else type="primary" :disabled="!draft.title.trim() || disabled" :loading="saving" @click="save">
        {{ t('service.common.save') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import client from '../api/client'
import queryServiceAPI from '../api/queryService'

const props = defineProps({ service: { type: Object, required: true }, kind: String, disabled: Boolean })
const emit = defineEmits(['saved', 'reload'])
const { t } = useI18n()
const visible = ref(false)
const saving = ref(false)
const error = ref('')
const conflict = ref(false)
const draft = ref({ title: '' })

function open() {
  const { version, title, description, keywords } = props.service
  draft.value = { version, title }
  if (props.kind === 'query') {
    draft.value.description = description || ''
    draft.value.keywords = [...(keywords || [])]
  }
  error.value = ''
  conflict.value = false
  visible.value = true
}

function reload() {
  visible.value = false
  emit('reload')
}

async function save() {
  const title = draft.value.title.trim()
  if (!title || saving.value || conflict.value || props.disabled) return
  saving.value = true
  try {
    const { id } = props.service
    const body = { ...draft.value, title }
    const updated = props.kind === 'query'
      ? await queryServiceAPI.updateService(id, body)
      : await client.put('/service/maps/' + id + '/title', body)
    visible.value = false
    emit('saved', updated)
  } catch (failure) {
    const data = failure.response?.data
    conflict.value = data?.error_code === 'resource_version_conflict'
    error.value = conflict.value ? t('service.query.versionConflict') : (data?.error || t('service.common.saveFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
p { margin: 0; color: var(--addp-text-secondary); }
</style>

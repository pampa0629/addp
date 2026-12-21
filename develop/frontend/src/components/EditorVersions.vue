<template>
  <el-button @click="visible = true">{{ t('common.versionReview.entry') }}</el-button>
  <TaskRevisions v-if="visible" editor :task="task" :dirty="dirty" @close="visible = false" />
</template>
<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import TaskRevisions from './TaskRevisions.vue'

defineProps({ task: { type: Object, required: true }, dirty: Boolean })
const { t } = useI18n()
const visible = ref(false)
</script>

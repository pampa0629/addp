<template>
  <el-dialog
    v-model="visible"
    class="addp-dialog external-ai-workspace-dialog"
    :title="t('workbench.externalAI.title')"
    width="min(820px, calc(100vw - 24px))"
    destroy-on-close
    @closed="clear"
  >
    <div v-loading="loading" class="workspace-content">
      <template v-if="!workspace">
        <el-alert :title="t('workbench.externalAI.createHint')" type="info" show-icon :closable="false" />
        <el-form class="workspace-form" label-position="top" @submit.prevent="createWorkspace">
          <el-form-item :label="t('workbench.name')" required>
            <el-input v-model="form.name" maxlength="200" :placeholder="t('workbench.externalAI.namePlaceholder')" />
          </el-form-item>
          <el-form-item :label="t('workbench.description')">
            <el-input v-model="form.description" type="textarea" :rows="3" maxlength="2000" :placeholder="t('workbench.externalAI.descriptionPlaceholder')" />
          </el-form-item>
        </el-form>
      </template>

      <template v-else>
        <el-alert :title="t('workbench.externalAI.workspaceReady')" type="success" show-icon :closable="false" />
        <div class="workspace-summary">
          <div><span>{{ t('workbench.externalAI.workspaceID') }}</span><code>{{ workspace.workspace_id }}</code></div>
          <div v-if="workspace.application_id"><span>{{ t('workbench.externalAI.applicationID') }}</span><code>{{ workspace.application_id }}</code></div>
          <div v-else><span>{{ t('workbench.externalAI.applicationID') }}</span><span>{{ t('workbench.externalAI.pendingApplication') }}</span></div>
          <div><span>{{ t('workbench.externalAI.expiresAt') }}</span><span>{{ workspace.expires_at || t('workbench.externalAI.noExpiry') }}</span></div>
          <div><span>{{ t('workbench.externalAI.status') }}</span><el-tag size="small">{{ workspace.status }}</el-tag></div>
        </div>
        <div class="workspace-actions">
          <el-button @click="copyContext">{{ t('workbench.externalAI.copyContext') }}</el-button>
          <el-button @click="copyArtifact">{{ t('workbench.externalAI.copyArtifact') }}</el-button>
          <el-button @click="downloadArtifact">{{ t('workbench.externalAI.downloadArtifact') }}</el-button>
        </div>

        <el-form label-position="top">
          <el-form-item :label="t('workbench.externalAI.artifactLabel')" required>
            <div class="artifact-toolbar">
              <input ref="fileInput" type="file" accept="application/json,.json" hidden @change="readArtifactFile" />
              <el-button size="small" @click="fileInput?.click()">{{ t('workbench.externalAI.loadFile') }}</el-button>
              <span class="muted">{{ t('workbench.externalAI.artifactHint') }}</span>
            </div>
            <el-input v-model="artifactText" type="textarea" :rows="16" spellcheck="false" class="artifact-input" />
          </el-form-item>
        </el-form>

        <el-alert v-if="parseError" :title="parseError" type="error" show-icon :closable="false" />
        <div v-if="diagnostics.length" class="diagnostics">
          <strong>{{ t('workbench.externalAI.diagnostics') }}</strong>
          <el-alert v-for="(item, index) in diagnostics" :key="index" :title="diagnosticMessage(item)" :type="diagnosticType(item)" show-icon :closable="false" />
        </div>
        <el-alert v-if="validationStatus" :title="validationStatusLabel" :type="validationType" show-icon :closable="false" />
      </template>
    </div>
    <template #footer>
      <el-button @click="visible = false">{{ t('common.cancel') }}</el-button>
      <template v-if="!workspace">
        <el-button type="primary" :loading="loading" :disabled="!form.name.trim()" @click="createWorkspace">{{ t('workbench.externalAI.createWorkspace') }}</el-button>
      </template>
      <template v-else>
        <el-button :loading="validating" @click="validateArtifact">{{ t('workbench.externalAI.validate') }}</el-button>
        <el-button type="primary" :loading="importing" :disabled="!canImport" @click="importArtifact">{{ t('workbench.externalAI.importDraft') }}</el-button>
      </template>
    </template>
  </el-dialog>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { createApplicationWorkspace, importApplicationArtifact, validateApplicationArtifact } from '../api/applicationWorkspaces'

const emit = defineEmits(['imported'])
const { t } = useI18n()
const visible = ref(false)
const loading = ref(false)
const validating = ref(false)
const importing = ref(false)
const form = ref({ name: '', description: '' })
const workspace = ref(null)
const artifact = ref(null)
const artifactText = ref('')
const diagnostics = ref([])
const validationStatus = ref('')
const parseError = ref('')
const fileInput = ref(null)

const validationType = computed(() => validationStatus.value === 'ready_for_review' ? 'success' : 'warning')
const validationStatusLabel = computed(() => t(`workbench.externalAI.validationStatuses.${validationStatus.value}`, validationStatus.value))
const canImport = computed(() => validationStatus.value === 'ready_for_review' && Boolean(artifact.value))

function emptySnapshot() {
  return {
    schema_version: 'addp.workbench_data_application/v1',
    page: { id: crypto.randomUUID(), title: form.value.name.trim(), display_mode: 'desktop', refresh_interval_seconds: 0, visible_sections: ['title', 'parameters', 'query_actions'], placements: [] },
    components: [], parameters: [], parameter_presets: [], parameter_bindings: [], selection_bindings: [],
  }
}

function scaffoldArtifact(data) {
  return {
    artifact_schema_version: data.artifact_schema_version || 'addp.workbench_application_artifact/v1',
    workspace_id: data.workspace_id,
    ...(data.application_id ? { application_id: data.application_id } : {}),
    source_revision: data.application_id ? String(data.application_version || 1) : '0',
    content_hash: '',
    name: form.value.name.trim(),
    description: form.value.description.trim(),
    snapshot: emptySnapshot(),
  }
}

function open() {
  visible.value = true
  form.value = { name: '', description: '' }
  workspace.value = null
  artifact.value = null
  artifactText.value = ''
  diagnostics.value = []
  validationStatus.value = ''
  parseError.value = ''
}

async function createWorkspace() {
  if (!form.value.name.trim()) return
  loading.value = true
  try {
    const { data } = await createApplicationWorkspace({ name: form.value.name.trim(), description: form.value.description.trim() })
    const workspaceData = data?.workspace || data
    workspace.value = { ...workspaceData, capability_manifest: data?.manifest || data?.capability_manifest || workspaceData?.capability_manifest }
    artifact.value = scaffoldArtifact(workspace.value)
    artifactText.value = JSON.stringify(artifact.value, null, 2)
    ElMessage.success(t('workbench.externalAI.created'))
  } catch (error) {
    ElMessage.error(error?.response?.data?.error || t('workbench.externalAI.createFailed'))
  } finally {
    loading.value = false
  }
}

function parseArtifact() {
  parseError.value = ''
  try {
    const value = JSON.parse(artifactText.value)
    if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error(t('workbench.externalAI.invalidArtifact'))
    if (value.workspace_id !== workspace.value.workspace_id) throw new Error(t('workbench.externalAI.workspaceMismatch'))
    if (workspace.value.application_id && value.application_id && value.application_id !== workspace.value.application_id) throw new Error(t('workbench.externalAI.applicationMismatch'))
    artifact.value = value
    return value
  } catch (error) {
    artifact.value = null
    parseError.value = error?.message || t('workbench.externalAI.invalidArtifact')
    return null
  }
}

async function validateArtifact() {
  const value = parseArtifact()
  if (!value) return
  validating.value = true
  diagnostics.value = []
  validationStatus.value = ''
  try {
    const { data } = await validateApplicationArtifact(workspace.value.workspace_id, value)
    validationStatus.value = data.status || ''
    diagnostics.value = Array.isArray(data.diagnostics) ? data.diagnostics : []
    if (data.normalized_artifact) {
      artifact.value = data.normalized_artifact
      artifactText.value = JSON.stringify(data.normalized_artifact, null, 2)
    }
    if (data.status === 'ready_for_review') ElMessage.success(t('workbench.externalAI.validationPassed'))
  } catch (error) {
    ElMessage.error(error?.response?.data?.error || t('workbench.externalAI.validationFailed'))
  } finally {
    validating.value = false
  }
}

async function importArtifact() {
  const value = parseArtifact()
  if (!value) return
  importing.value = true
  try {
    const { data } = await importApplicationArtifact(workspace.value.workspace_id, value)
    ElMessage.success(t('workbench.externalAI.imported'))
    emit('imported', data.application)
    visible.value = false
  } catch (error) {
    ElMessage.error(error?.response?.data?.error || t('workbench.externalAI.importFailed'))
  } finally {
    importing.value = false
  }
}

function diagnosticMessage(item) {
  if (typeof item === 'string') return item
  return item?.message || item?.detail || item?.code || t('workbench.externalAI.unknownDiagnostic')
}
function diagnosticType(item) { return item?.severity === 'warning' ? 'warning' : 'error' }
async function copyText(value) {
  try {
    await navigator.clipboard.writeText(value)
    ElMessage.success(t('workbench.externalAI.copied'))
  } catch {
    ElMessage.error(t('workbench.externalAI.copyFailed'))
  }
}
function copyArtifact() { return copyText(artifactText.value) }
function copyContext() { return copyText(JSON.stringify({ workspace: workspace.value, capability_manifest: workspace.value.capability_manifest, artifact: artifact.value }, null, 2)) }
function downloadArtifact() {
  const blob = new Blob([artifactText.value], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = 'addp-app.manifest.json'
  link.click()
  URL.revokeObjectURL(url)
}
function readArtifactFile(event) {
  const [file] = event.target.files || []
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => { artifactText.value = String(reader.result || ''); parseArtifact(); validationStatus.value = ''; diagnostics.value = [] }
  reader.readAsText(file)
  event.target.value = ''
}
function clear() {
  workspace.value = null
  artifact.value = null
  diagnostics.value = []
  validationStatus.value = ''
  parseError.value = ''
}

defineExpose({ open })
</script>

<style scoped>
.workspace-content{min-height:140px;display:flex;flex-direction:column;gap:16px}.workspace-form{margin-top:16px}.workspace-summary{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;padding:14px;background:var(--addp-bg-secondary);border:1px solid var(--addp-border-color);border-radius:8px}.workspace-summary>div{display:flex;flex-direction:column;gap:4px;min-width:0}.workspace-summary span:first-child{font-size:12px;color:var(--addp-text-secondary)}.workspace-summary code{overflow-wrap:anywhere}.workspace-actions,.artifact-toolbar{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.muted{color:var(--addp-text-secondary);font-size:12px}.artifact-input :deep(textarea){font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px}.diagnostics{display:flex;flex-direction:column;gap:8px}.diagnostics>strong{font-size:14px}@media(max-width:640px){.workspace-summary{grid-template-columns:1fr}}
</style>

<template>
  <section class="sources" data-testid="service-sources">
    <div class="tools">
      <ResourceTreeSelect v-model="input" data-testid="service-source-item" :adapter="adapter" :engine-id="engine.id"
        :disabled="!ready || saving" :selectable-filter="isApprovalTarget" :scope-key="String(engine.id)"
        :placeholder="label('placeholder')" :tree-label="t('system.engine.sourceGrants.selectFromTree')"
        :title="label('title')" :error-text="label('resolveFailed')"
        @input="clear" @select="select" @keyup.enter="lookup" />
      <el-button type="primary" :loading="loading" :disabled="!ready || saving || !input.trim()" @click="lookup">
        {{ label('search') }}
      </el-button>
    </div>
    <p>{{ label(engine.engine_type === 'nfs' ? 'workspace' : 'scope') }}</p>
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <template v-if="loaded">
      <h3><template v-if="rows[0] || selected">{{ rows[0]?.source_name || selected.full_name }} · </template>{{ label('item') }} {{ itemId }}</h3>
      <el-table :data="rows" row-key="revision" :empty-text="label('empty')">
        <el-table-column :label="label('service')" min-width="168">
          <template #default="{row}">
            <strong>{{ serviceLabel(row) }}</strong>
            <div v-if="auth.hasPermission('service.definition.read')">
              <el-button v-if="!owners[key(row)]" link type="primary" :loading="pending[key(row)]" @click="owner(row)">{{ label('owner') }}</el-button>
              <span v-else>{{ label('ownerLabel') }} · {{ owners[key(row)] }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="label('revision')" min-width="190">
          <template #default="{row}"><code>{{ row.revision }}</code></template>
        </el-table-column>
        <el-table-column :label="label('issuedAt')" min-width="174">
          <template #default="{row}">{{ date(row.issued_at) }}<div>{{ label('issuer') }} {{ row.issuer_id }}</div></template>
        </el-table-column>
        <el-table-column :label="label('expires')" min-width="164">
          <template #default="{row}">{{ row.expires_at ? date(row.expires_at) : t('system.engine.sourceGrants.until_revoked') }}</template>
        </el-table-column>
        <el-table-column :label="label('state')" min-width="150">
          <template #default="{row}">
            <el-tag :type="state(row) === 'issued' ? 'success' : 'info'">{{ label(state(row)) }}</el-tag>
            <template v-if="row.revoked_at">
              <div>{{ date(row.revoked_at) }}</div>
              <div>{{ label('actor') }} {{ row.revoked_by }}</div><div>{{ row.reason }}</div>
            </template>
          </template>
        </el-table-column>
        <el-table-column v-if="canRevoke" width="100" fixed="right" :label="label('actions')">
          <template #default="{row}">
            <el-button v-if="state(row) === 'issued'" link type="danger" :disabled="saving" @click="open(row)">
              {{ label('revoke') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </template>
    <el-dialog :model-value="!!target" :title="label('confirm')" width="min(520px, 92vw)" :show-close="!saving"
      :close-on-click-modal="false" :close-on-press-escape="!saving" @close="cancel">
      <template v-if="target">
        <strong>{{ serviceLabel(target) }} · {{ target.source_name }} · {{ label('item') }} {{ itemId }}</strong>
        <p>{{ label('revision') }} · <code>{{ target.revision }}</code></p>
        <el-alert :title="label('impact')" type="warning" :closable="false" show-icon />
        <el-form label-position="top" @submit.prevent>
          <el-form-item :label="label('reason')" required>
            <el-input v-model="reason" type="textarea" :disabled="saving" :rows="3" maxlength="2000" show-word-limit />
          </el-form-item>
        </el-form>
        <el-alert v-if="failed" :title="label('revokeFailed')" type="error" :closable="false" />
      </template>
      <template #footer>
        <el-button :disabled="saving" @click="cancel">{{ t('common.cancel') }}</el-button>
        <el-button type="danger" :disabled="failed || !reason.trim() || !canRevoke || !ready || !target || state(target) !== 'issued'" :loading="saving" @click="revoke">{{ label('confirm') }}</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup>
import { onBeforeUnmount, ref, computed, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { useI18n } from 'vue-i18n'
import { ResourceTreeSelect, getResourceItemByCatalogPath } from '@common-ui'
import { listServiceSourceGrants, sourceGrantState } from '@common-ui/api/serviceSourceGrants'
import client, { explicitWriteClient } from '../../api/client'
import { useAuthStore } from '../../store/auth'
import { isApprovalTarget } from '../../utils/engineApprovalCatalog'

const props = defineProps({ engine: Object, adapter: Object, ready: Boolean })
const emit = defineEmits(['busy'])
const { t, locale } = useI18n()
const label = name => t('system.engine.serviceSources.' + name)
const auth = useAuthStore()
const canRevoke = computed(() => auth.hasPermission('system.engine_access_grant.revoke'))
const input = ref(''), selected = ref(null), itemId = ref('')
const rows = ref([]), loading = ref(false), loaded = ref(false), error = ref('')
const owners = ref({}), pending = ref({})
const target = ref(null), reason = ref(''), saving = ref(false), failed = ref(false)
const now = ref(Date.now())
const state = row => sourceGrantState(row, now.value)
const date = value => new Date(value).toLocaleString(locale.value)
const key = row => row.service_type + '/' + row.service_id
const serviceLabel = row => label(row.service_type) + ' · ID ' + row.service_id
let generation = 0, timer

function clock() {
  now.value = Date.now()
  const deadlines = rows.value.filter(row => row.expires_at && state(row) === 'issued').map(row => Date.parse(row.expires_at))
  if (deadlines.length) timer = setTimeout(clock, Math.min(2147483647, Math.min(...deadlines) - now.value))
}
function clear() {
  generation++
  clearTimeout(timer)
  target.value = selected.value = null
  owners.value = {}; pending.value = {}
  rows.value = []
  loading.value = loaded.value = false
  itemId.value = error.value = ''
}
watch(() => props.ready, () => { clear(); input.value = '' })
onBeforeUnmount(clear)
function select(value) {
  clear()
  selected.value = value.raw?.node?.metadata?.data_item
  input.value = selected.value?.full_name || ''
  lookup()
}
async function lookup() {
  if (!props.ready || saving.value || loading.value || !input.value.trim()) return
  const choice = selected.value
  clear()
  selected.value = choice
  const version = generation
  const engine = props.engine.id
  loading.value = true
  try {
    let id = input.value.trim()
    if (choice) {
      const item = await getResourceItemByCatalogPath('/api/v1/meta', { engine_id: engine, catalog_path: choice.full_name })
      if (String(choice.engine_id) !== String(engine) || String(item.engine_id) !== String(engine) || !item.fingerprint || item.fingerprint !== choice.item_fingerprint) throw Error()
      id = String(item.id)
    }
    if (generation !== version) return
    if (!/^[1-9]\d*$/.test(id) || !Number.isSafeInteger(Number(id))) { error.value = label('invalid'); return }
    const result = await listServiceSourceGrants(client, engine, id)
    if (generation !== version) return
    if (choice && result.some(row => row.item_fingerprint !== choice.item_fingerprint)) throw Error()
    rows.value = result
    itemId.value = id
    loaded.value = true
    clock()
  } catch {
    if (generation === version) error.value = label(choice ? 'resolveFailed' : 'readFailed')
  } finally {
    if (generation === version) loading.value = false
  }
}
async function owner(row) {
  const version = generation, path = key(row)
  if (pending.value[path]) return
  pending.value[path] = true
  try {
    const view = await client.get('/service/management/' + path)
    if (version !== generation) return
    const member = view.current_owner
    owners.value[path] = member ? [member.display_name, member.username, member.membership_id].filter(Boolean).join(' · ')
      : view.initial_principal ? label('principal') + ' ' + view.initial_principal : label('tenantAdmin')
  } catch {
    if (version === generation) owners.value[path] = label('unavailable')
  } finally {
    if (version === generation) pending.value[path] = false
  }
}
function open(row) {
  if (!canRevoke.value || sourceGrantState(row) !== 'issued') return
  reason.value = ''
  failed.value = false
  target.value = row
}
function cancel() {
  if (!saving.value) target.value = null
}
async function revoke() {
  const row = target.value, version = generation
  if (!props.ready || saving.value || failed.value || !canRevoke.value || !reason.value.trim() || !row ||
      !rows.value.includes(row) || sourceGrantState(row) !== 'issued') return
  saving.value = true
  emit('busy', true)
  try {
    await explicitWriteClient.post('/system/engines/' + encodeURIComponent(props.engine.id) + '/access_grants/service-sources/' + encodeURIComponent(row.revision) + '/revoke', { reason: reason.value.trim() })
    if (generation !== version) return
    target.value = null
    ElMessage.success(label('success'))
  } catch {
    if (generation === version) failed.value = true
    return
  } finally {
    saving.value = false
    emit('busy', false)
  }
  await lookup()
}
</script>

<style scoped>
.sources { display: grid; gap: 14px; min-width: 0; overflow-wrap: anywhere; }
.tools { display: flex; gap: 12px; flex-wrap: wrap; }
.tools .resource-tree-select { flex: 1; min-width: 220px; max-width: 540px; }
p { color: var(--addp-text-secondary); line-height: 1.6; margin: 0; }
code { overflow-wrap: anywhere; }
.el-dialog p, .el-form { margin-block: 12px; }
h3 { margin: 0; font-size: 15px; }
</style>

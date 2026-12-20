import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import 'element-plus/dist/index.css'
import '@common-ui/styles/theme.css'
import { createAddpI18n } from '@common-ui/composables/useAddpI18n'
import ManualScanDialog from '../src/components/ManualScanDialog.vue'
import MetadataScan from '../src/views/MetadataScan.vue'
import metaApi from '../src/api/meta'
import { useAuthStore } from '../src/store/auth'
import zh from '../src/i18n/zh-cn.json'
import en from '../src/i18n/en.json'

const options = new URLSearchParams(location.search)
const locale = options.get('lang') === 'zh-cn' ? 'zh-cn' : 'en'
localStorage.setItem('addp-lang', locale)
const { i18n } = createAddpI18n({ moduleMessages: { 'zh-cn': zh, en }, listenToConsole: false })
i18n.global.locale.value = locale
const submissions = ref([])
const checked = options.get('checked') === 'true'
const pinia = createPinia()
const record = payload => submissions.value.push(payload)

// Exercise both engine button states with the same already-scanned leaves.
async function engineScan(app) {
  const scannedAt = '2026-01-01T00:00:00Z'
  const redis = options.get('scope') === 'redis'
  const type = redis ? 'redis' : 'elasticsearch'
  const term = redis ? 'keyspace' : 'index'
  const names = redis ? ['keyspace'] : ['addp_orders.v1', 'addp_empty.v1']
  const entries = names.map((name, id) => ({
    name, id: id + 1, scan_status: 'completed', scanned_at: scannedAt
  }))
  metaApi.getResources = async () => [{
    id: 33, name: redis ? 'Hosted Redis' : 'Hosted Elasticsearch', engine_type: type, resource_type: type,
    connection_status: 'online', lifecycle_state: 'active', catalog_top_term: term, catalog_leaf_term: term,
    scanned_at: checked ? scannedAt : null
  }]
  metaApi.getScanTasks = async () => []
  metaApi.listCatalogTopEntries = async () => entries
  metaApi.getScannedCatalogTopEntries = async () => entries
  metaApi.createManualScanRun = async payload => {
    record(payload)
    return { execution_id: 'fixture-scan' }
  }
  metaApi.getScanRun = async execution_id => ({ execution_id, status: 'success' })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/scan', name: 'MetadataScan', component: MetadataScan }]
  })
  await router.push('/scan?engine_id=33')
  app.use(router)
  const scope = { type: 'tenant', tenant_id: '1' }
  useAuthStore(pinia).authContext = {
    context: scope, authorization: { role_assignments: [{ scope, permissions: ['meta.scan_task.execute'] }] }
  }
}

// Mount the production view or dialog and CSS without a backend or personal identity.
async function mount() {
  const wholeEngine = ['engine', 'redis'].includes(options.get('scope'))
  const context = {
    engine: { id: 33, name: 'Fixture HDFS', engine_type: 'hdfs', lifecycle_state: 'active', connection_status: 'online' },
    scope: { kind: 'catalog', entries: [{ path: 'samples', locator: 'addp://engine/33/path/samples?type=directory' }] },
    force: checked
  }
  const app = createApp({ render: () => h('div', [
    wholeEngine ? h(MetadataScan) : h(ManualScanDialog, { context, onSubmit: record }),
    h('pre', { 'data-testid': 'manual-scan-submissions' }, JSON.stringify(submissions.value))
  ]) }).use(pinia).use(i18n).use(ElementPlus)
  if (wholeEngine) await engineScan(app)
  app.mount('#app')
}

mount()

import {
  Coin, Reading, Tools, Folder, ChatDotRound, Memo, Setting,
  Upload, Box, DataAnalysis, Grid, CircleCheck, Edit, Link, Operation, DataLine,
  List, Connection, Search, Document, Share, DataBoard, Odometer, Plus,
  TrendCharts, SortDown, FolderOpened, Warning, Monitor, Notebook,
  Files, Tickets, Key, Refresh, Lock, SetUp,
  MapLocation, Collection, Cpu, Bell, Aim,
} from '@element-plus/icons-vue'
import { splitConsoleRoute } from '../utils/consoleNavigation'

// ─── 群组导航配置 ────────────────────────────────────────────────────────────
// label 值为 i18n key，渲染时通过 t(group.label) 翻译

export const MODULE_GROUPS = [
  { key: 'data-prepare', label: 'console.groups.dataPrepare', icon: Coin,         modules: ['transfer', 'meta', 'security', 'manager'] },
  { key: 'data-govern',  label: 'console.groups.dataGovern',  icon: Reading,      modules: ['standard', 'modeling', 'quality', 'ontology'] },
  { key: 'dev-monitor',  label: 'console.groups.devMonitor',  icon: Tools,        modules: ['develop', 'service', 'workbench', 'orchestrator', 'monitor'] },
  { key: 'asset',        label: 'console.groups.asset',       icon: Folder,       modules: ['catalog', 'asset', 'portal', 'onemap'] },
  { key: 'knowledge-intelligence', label: 'console.groups.knowledgeIntelligence', icon: ChatDotRound, modules: ['agent', 'knowledge', 'graph'] },
  { key: 'api-docs',     label: 'console.groups.apiDocs',     icon: Memo,         modules: [], isApiDocs: true },
  { key: 'system',       label: 'console.groups.system',      icon: Setting,      modules: ['system'] },
]

// ─── 首页模块卡片配置 ────────────────────────────────────────────────────────
// label/desc 值为 i18n key，渲染时通过 t(card.label) / t(card.desc) 翻译

export const ALL_HOME_CARDS = [
  { module: 'ontology', label: 'console.modules.ontology.label', icon: Connection, cssVar: '--el-color-primary', desc: 'console.modules.ontology.desc', access: [{ context: 'tenant', permissions: ['ontology.revision.read'] }, { context: 'platform', permissions: ['ontology.platform_definition.read'] }] },
  { module: 'transfer',     label: 'console.modules.transfer.label',     icon: Upload,       cssVar: '--addp-module-transfer',     desc: 'console.modules.transfer.desc', access: [
    { context: 'tenant', permissions: ['transfer.task.read'] },
    { context: 'tenant', permissionMode: 'all', permissions: ['transfer.task.create', 'meta.catalog.read'] },
  ] },
  { module: 'meta',         label: 'console.modules.meta.label',         icon: Box,          cssVar: '--addp-module-meta',          desc: 'console.modules.meta.desc' },
  { module: 'security',     label: 'console.modules.security.label',     icon: Lock,         cssVar: '--addp-module-security',      desc: 'console.modules.security.desc' },
  { module: 'manager',      label: 'console.modules.manager.label',      icon: DataAnalysis, cssVar: '--addp-module-manager',       desc: 'console.modules.manager.desc' },
  { module: 'standard',     label: 'console.modules.standard.label',     icon: Reading,      cssVar: '--addp-module-standard',      desc: 'console.modules.standard.desc' },
  { module: 'modeling',     label: 'console.modules.modeling.label',     icon: Grid,         cssVar: '--addp-module-modeling',      desc: 'console.modules.modeling.desc' },
  { module: 'quality',      label: 'console.modules.quality.label',      icon: CircleCheck,  cssVar: '--addp-module-quality',       desc: 'console.modules.quality.desc' },
  { module: 'develop',      label: 'console.modules.develop.label',      icon: Edit,         cssVar: '--addp-module-develop',       desc: 'console.modules.develop.desc' },
  { module: 'service',      label: 'console.modules.service.label',      icon: Link,         cssVar: '--addp-module-service',       desc: 'console.modules.service.desc' },
  { module: 'workbench',    label: 'console.modules.workbench.label',    icon: DataBoard,    cssVar: '--addp-module-workbench',     desc: 'console.modules.workbench.desc' },
  { module: 'orchestrator', label: 'console.modules.orchestrator.label', icon: Operation,    cssVar: '--addp-module-orchestrator',  desc: 'console.modules.orchestrator.desc' },
  { module: 'monitor',      label: 'console.modules.monitor.label',      icon: DataLine,     cssVar: '--addp-module-monitor',       desc: 'console.modules.monitor.desc' },
  { module: 'catalog',      label: 'console.modules.catalog.label',      icon: Collection,   cssVar: '--addp-module-catalog',       desc: 'console.modules.catalog.desc' },
  { module: 'asset',        label: 'console.modules.asset.label',        icon: Folder,       cssVar: '--addp-module-asset',         desc: 'console.modules.asset.desc' },
  { module: 'system',       label: 'console.modules.system.label',       icon: Setting,      cssVar: '--addp-module-system',        desc: 'console.modules.system.desc' },
  { module: 'agent',        label: 'console.modules.agent.label',        icon: ChatDotRound, cssVar: '--addp-module-agent',         desc: 'console.modules.agent.desc' },
  { module: 'knowledge', label: 'console.modules.knowledge.label', icon: Collection, cssVar: '--el-color-primary', desc: 'console.modules.knowledge.desc' },
  { module: 'onemap',    label: 'console.modules.onemap.label',    icon: MapLocation, cssVar: '--addp-module-onemap', desc: 'console.modules.onemap.desc' },
  { module: 'graph',        label: 'console.modules.graph.label',        icon: Share,        cssVar: '--addp-module-graph',         desc: 'console.modules.graph.desc' },
]

// ─── 模块 URL（开发与生产均使用 Console 同源正式入口）─────────────────

function _url(module) {
  return `${window.location.origin}/module-ui/${module}/`
}

export const MODULE_URLS = {
  ontology:     _url('ontology'),
  system:       _url('system'),
  manager:      _url('manager'),
  meta:         _url('meta'),
  transfer:     _url('transfer'),
  orchestrator: _url('orchestrator'),
  develop:      _url('develop'),
  service:      _url('service'),
  workbench:    _url('workbench'),
  monitor:      _url('monitor'),
  standard:     _url('standard'),
  modeling:     _url('model'),
  quality:      _url('quality'),
  security:     _url('security'),
  catalog:      _url('catalog'),
  asset:        _url('asset'),
  agent:        _url('agent'),
  knowledge:    _url('knowledge'),
  graph:        _url('graph'),
  inference:    _url('inference'),
  onemap:       _url('onemap'),
}

export const PORTAL_URL = window.location.origin

// ─── 页面映射（menu index 的 page 段 → 实际 URL 路径段）────────────────────
// 规则：map[page] 存在则用 map[page]；否则 page 直接透传。
// '' 键表示无 page 时的默认路由。

export const PAGE_MAPS = {
  ontology: { '': 'ontologies' },
  manager: {
    'data-explorer': 'data-explorer',
    'data-retrieval': 'data-retrieval',
    'tasks/quick-view': 'tasks/quick-view',
    'tasks/spatial': 'tasks/spatial',
    'tasks/embedding': 'tasks/embedding',
    '': 'data-explorer',
  },
  meta: {
    'scan': 'scan',
    '': 'scan',
  },
  transfer: {
    'tasks': 'tasks',
    '': 'tasks',
  },
  orchestrator: {
    'orchestrations': 'orchestrations',
    '': 'orchestrations',
  },
  develop: {
    'sql': 'sql',
    'notebook': 'notebook',
    'workflow': 'workflow',
    'tasks': 'tasks',
    '': 'sql',
  },
  service: {
    'services': 'services',
    'query-services': 'query-services',
    'catalog': 'catalog',
    'tile': 'tile',
    '': 'query-services',
  },
  workbench: {
    'applications': 'applications',
    '': 'applications',
  },
  monitor: {
    'dashboard': 'dashboard',
    'executions': 'executions',
    'alerts': 'alerts',
    'notifications': 'notifications',
    '': 'dashboard',
  },
  standard: {
    '': 'domains',
  },
  modeling: {
    '': 'entities',
  },
  quality: {
    '': 'plans',
  },
  security: {
    '': 'sensitive-data-definitions',
  },
  catalog: {
    '': 'entries',
  },
  asset: {
    '': 'assets',
  },
  graph: {
    'ontologies':        'ontologies',
    'graphs':            'graphs',
    'analysis':          'analysis',
    'knowledge-service': 'knowledge-service',
    '':                  'ontologies',
  },
  inference: {
    'settings/models': 'settings/models',
    '': 'settings/models',
  },
  onemap: {
    '': '',
  },
  // system 和 agent 无需映射，page 直接透传
}

// ─── 模块默认路由（navigateToModule 使用）───────────────────────────────────

export const DEFAULT_ROUTES = {
  ontology: '/ontology/ontologies',
  system:       '/system/iam/security',
  manager:      '/manager/data-explorer',
  meta:         '/meta/scan',
  transfer:     '/transfer/tasks',
  orchestrator: '/orchestrator/orchestrations',
  develop:      '/develop/sql',
  service:      '/service/query-services',
  workbench:    '/workbench/applications',
  monitor:      '/monitor/dashboard',
  standard:     '/standard/domains',
  modeling:     '/modeling/entities',
  quality:      '/quality/plans',
  security:     '/security/sensitive-data-definitions',
  catalog:      '/catalog/entries',
  asset:        '/asset/assets',
  agent:        '/agent',
  knowledge:    '/knowledge/libraries',
  graph:        '/graph/ontologies',
  inference:    '/inference/settings/models',
  onemap:       '/onemap',
}

// ─── 侧边栏菜单配置（数据驱动渲染，替代 300 行硬编码 template）──────────────
// flat: true 表示直接渲染一个 el-menu-item，而不是 el-sub-menu

// ─── 侧边栏菜单配置（label 值为 i18n key，渲染时通过 t(label) 翻译）─────────
const formatPluginsMenu = { index: '/system/format-plugins', icon: Collection, label: 'console.menus.system.formatPlugins' }

export const SIDEBAR_MENUS = {
  ontology: {
    label: 'console.menus.ontology.label', icon: Connection,
    items: [
      { index: '/ontology/platform/definitions', icon: Connection, label: 'console.menus.ontology.platform', contexts: ['platform'], permissions: ['ontology.platform_definition.read'] },
      { index: '/ontology/ontologies', icon: Connection, label: 'console.menus.ontology.list', contexts: ['tenant'], permissions: ['ontology.revision.read'] }
    ],
  },
  transfer: {
    label: 'console.menus.transfer.label', icon: Upload,
    items: [
      { index: '/transfer/tasks',        icon: List, label: 'console.menus.transfer.tasks', contexts: ['tenant'], permissions: ['transfer.task.read'] },
      { index: '/transfer/tasks/create', icon: Plus, label: 'console.menus.transfer.create', contexts: ['tenant'], permissionMode: 'all', permissions: ['transfer.task.create', 'meta.catalog.read'], fallbackFor: '/transfer/tasks' },
    ],
  },
  meta: {
    label: 'console.menus.meta.label', icon: Box,
    items: [
      { index: '/meta/scan',  icon: Search,  label: 'console.menus.meta.scan' },
    ],
  },
  manager: {
    label: 'console.menus.manager.label', icon: DataAnalysis,
    items: [
      { index: '/manager/data-explorer',  icon: Search,   label: 'console.menus.manager.dataExplorer' },
      { index: '/manager/data-retrieval', icon: Document, label: 'console.menus.manager.dataRetrieval' },
      {
        index: '/manager/tasks', icon: Operation, label: 'console.menus.manager.dataTasks',
        children: [
          { index: '/manager/tasks/quick-view', icon: Monitor, label: 'console.menus.manager.quickViewTasks' },
          { index: '/manager/tasks/spatial', icon: MapLocation, label: 'console.menus.manager.spatialDataTasks' },
          { index: '/manager/tasks/embedding', icon: Connection, label: 'console.menus.manager.embeddingTasks' },
        ],
      },
    ],
  },
  standard: {
    label: 'console.menus.standard.label', icon: Reading,
    items: [
      { index: '/standard/domains',              icon: Share,        label: 'console.menus.standard.domains' },
      { index: '/standard/glossaries',           icon: Document,     label: 'console.menus.standard.glossaries' },
      { index: '/standard/elements',             icon: DataBoard,    label: 'console.menus.standard.elements' },
      { index: '/standard/code-sets',            icon: List,         label: 'console.menus.standard.codeSets' },
      { index: '/standard/units',                icon: Odometer,     label: 'console.menus.standard.units' },
      { index: '/standard/metrics',              icon: TrendCharts,  label: 'console.menus.standard.metrics', recentLabel: 'console.menus.standard.recentMetrics' },
      { index: '/standard/documents',            icon: FolderOpened, label: 'console.menus.standard.documents' },
    ],
  },
  modeling: {
    label: 'console.menus.modeling.label', icon: Grid,
    items: [
      { index: '/modeling/entities',       icon: DataBoard,  label: 'console.menus.modeling.entities' },
      { index: '/modeling/er-diagram',     icon: Share,      label: 'console.menus.modeling.erDiagram' },
      { index: '/modeling/dw-layers',      icon: Grid,       label: 'console.menus.modeling.dwLayers' },
      { index: '/modeling/logical-tables', icon: Connection, label: 'console.menus.modeling.logicalTables' },
      { index: '/modeling/metric-implementations', icon: TrendCharts, label: 'console.menus.modeling.metricImplementations', permissions: ['model.metric_implementation.read'] },
      { index: '/modeling/star-schema',    icon: Grid,       label: 'console.menus.modeling.starSchema' },
    ],
  },
  quality: {
    label: 'console.menus.quality.label', icon: CircleCheck,
    items: [
      { index: '/quality/overview', icon: CircleCheck, label: 'console.menus.quality.overview', permissionMode: 'all', permissions: ['quality.plan.read', 'quality.issue.read', 'monitor.execution.read'] },
      { index: '/quality/rules', icon: List, label: 'console.menus.quality.rules', permissions: ['quality.rule.read'] },
      { index: '/quality/plans', icon: List, label: 'console.menus.quality.plans', recentLabel: 'console.menus.quality.recentPlans', permissions: ['quality.plan.read'] },
      { index: '/quality/issues',            icon: Warning, label: 'console.menus.quality.issues', recentLabel: 'console.menus.quality.recentIssues', permissions: ['quality.issue.read'] },
    ],
  },
  security: {
    label: 'console.menus.security.label', icon: Lock,
    items: [
      { index: '/security/classification-grading', icon: SortDown, label: 'console.menus.security.classificationGrading' },
      { index: '/security/sensitive-data-definitions', icon: Key, label: 'console.menus.security.sensitiveDataDefinitions' },
      { index: '/security/protection-enrollments', icon: CircleCheck, label: 'console.menus.security.protectedResources' },
    ],
  },
  develop: {
    label: 'console.menus.develop.label', icon: Edit,
    items: [
      { index: '/develop/sql',       icon: Monitor,    label: 'console.menus.develop.sql' },
      { index: '/develop/workflow',  icon: Connection, label: 'console.menus.develop.workflow' },
      { index: '/develop/notebook',  icon: Notebook,   label: 'console.menus.develop.notebook' },
      { index: '/develop/tasks',     icon: List,       label: 'console.menus.develop.tasks', recentLabel: 'console.menus.develop.recentTasks' },
    ],
  },
  service: {
    label: 'console.menus.service.label', icon: Link,
    items: [
      { index: '/service/query-services',  icon: Upload,       label: 'console.menus.service.queryServices' },
      { index: '/service/maps', icon: MapLocation, label: 'console.menus.service.maps', permissions: ['service.definition.read'] },
      { index: '/service/tile',            icon: Grid,         label: 'console.menus.service.tile' },
      { index: '/service/graph-services',  icon: Share,        label: 'console.menus.service.graphServices' },
      { index: '/service/services',        icon: Connection,   label: 'console.menus.service.services' },
      { index: '/service/catalog',         icon: FolderOpened, label: 'console.menus.service.catalog', recentLabel: 'console.menus.service.recentCatalog' },
    ],
  },
  workbench: {
    label: 'console.menus.workbench.label', icon: DataBoard,
    items: [
      { index: '/workbench/applications', icon: Grid, label: 'console.menus.workbench.dataApplications' },
    ],
  },
  orchestrator: {
    label: 'console.menus.orchestrator.label', icon: Operation,
    items: [
      { index: '/orchestrator/orchestrations', icon: List,  label: 'console.menus.orchestrator.orchestrations' },
    ],
  },
  monitor: {
    label: 'console.menus.monitor.label', icon: Odometer,
    items: [
      { index: '/monitor/resource-overview', icon: Grid, label: 'console.menus.monitor.resourceOverview' },
      { index: '/monitor/node-resources', icon: Monitor, label: 'console.menus.monitor.nodeResources' },
      { index: '/monitor/engine-resources', icon: Cpu, label: 'console.menus.monitor.engineResources', contexts: ['platform'] },
      { index: '/monitor/service-resources', icon: Box, label: 'console.menus.monitor.serviceResources' },
      { index: '/monitor/http-quality', icon: TrendCharts, label: 'console.menus.monitor.httpQuality', contexts: ['platform'] },
      { index: '/monitor/dashboard',  icon: Monitor, label: 'console.menus.monitor.dashboard', recentLabel: 'console.menus.monitor.recentDashboard' },
      { index: '/monitor/executions', icon: List,    label: 'console.menus.monitor.executions', recentLabel: 'console.menus.monitor.recentExecutions' },
      { index: '/monitor/cdc-resources', icon: Connection, label: 'console.menus.monitor.cdcResources', contexts: ['platform', 'tenant'] },
      { index: '/monitor/traces', icon: Connection, label: 'console.menus.monitor.traces', contexts: ['platform'] },
      { index: '/monitor/platform-alerts', icon: Bell, label: 'console.menus.monitor.platformAlerts', contexts: ['platform'] },
      { index: '/monitor/alerts',     icon: Warning, label: 'console.menus.monitor.alerts', recentLabel: 'console.menus.monitor.recentAlerts' },
      { index: '/monitor/notifications', icon: Connection, label: 'console.menus.monitor.notifications', recentLabel: 'console.menus.monitor.recentNotifications' },
      { index: '/monitor/advanced', icon: Setting, label: 'console.menus.monitor.advanced', contexts: ['platform'], children: [
        { index: '/monitor/monitoring-targets', icon: Aim, label: 'console.menus.monitor.monitoringTargets' },
      ] },
    ],
  },
  catalog: {
    label: 'console.menus.catalog.label', icon: Collection,
    items: [
      { index: '/catalog/entries', icon: List, label: 'console.menus.catalog.entries' },
      { index: '/catalog/domains', icon: DataAnalysis, label: 'console.menus.catalog.domains', permissions: ['catalog.entry.read'] },
      { index: '/catalog/me/entries', icon: Collection, label: 'console.menus.catalog.myEntries', permissions: ['catalog.entry.read'] },
      { index: '/catalog/collections', icon: FolderOpened, label: 'console.menus.catalog.collections', permissions: ['catalog.collection.read'] },
      { index: '/catalog/governance/tasks', icon: Warning, label: 'console.menus.catalog.tasks', permissions: ['catalog.entry.update'] },
      { index: '/catalog/governance/coverage', icon: DataAnalysis, label: 'console.menus.catalog.coverage', permissions: ['catalog.inventory.read'] },
    ],
  },
  asset: {
    label: 'console.menus.asset.label', icon: Folder,
    items: [
      { index: '/asset/type-definitions', icon: Grid,         label: 'console.menus.asset.typeDefinitions' },
      { index: '/asset/categories',       icon: Files,        label: 'console.menus.asset.categories', recentLabel: 'console.menus.asset.recentCategories' },
      { index: '/asset/assets',           icon: List,         label: 'console.menus.asset.assets' },
      { index: '/asset/applications',     icon: Tickets,      label: 'console.menus.asset.applications', recentLabel: 'console.menus.asset.recentApplications' },
      { index: '/asset/dashboard',        icon: DataAnalysis, label: 'console.menus.asset.dashboard', recentLabel: 'console.menus.asset.recentDashboard' },
    ],
  },
  agent: {
    label: 'console.menus.agent.label', icon: ChatDotRound,
    flat: true,
    index: '/agent',
  },
  knowledge: { label: 'console.modules.knowledge.label', icon: Collection, flat: true, index: '/knowledge/libraries' },
  onemap: { label: 'console.modules.onemap.label', icon: MapLocation, flat: true, index: '/onemap' },
  graph: {
    label: 'console.menus.graph.label', icon: Share,
    items: [
      { index: '/graph/ontologies',        icon: Share,      label: 'console.menus.graph.ontologies' },
      { index: '/graph/graphs',            icon: Connection, label: 'console.menus.graph.graphs' },
      { index: '/graph/analysis',          icon: DataLine,   label: 'console.menus.graph.analysis' },
      { index: '/graph/knowledge-service', icon: Link,       label: 'console.menus.graph.knowledgeService', recentLabel: 'console.menus.graph.recentKnowledgeService' },
    ],
  },
  system: {
    label: 'console.menus.system.label', icon: Setting,
    items: [
      {
        index: '/system/iam', icon: Lock, label: 'console.menus.system.iam',
        children: [
          {
            index: '/system/iam/organization', icon: Connection, label: 'console.menus.system.iamOrganization',
            access: [
              { context: 'platform', permissions: ['platform.tenant.read'] },
              { context: 'tenant', permissions: ['iam.department.read', 'iam.project_group.read'] },
            ],
          },
          {
            index: '/system/iam/accounts', icon: Tickets, label: 'console.menus.system.iamAccounts',
            access: [
              { context: 'platform', permissions: ['iam.user.read', 'iam.platform_administrator_change.read', 'iam.emergency_session_revocation.read'] },
              { context: 'tenant', permissions: ['iam.tenant_membership.read', 'iam.tenant_invitation.read', 'iam.service_account.read', 'iam.emergency_session_revocation.read'] },
            ],
          },
          {
            index: '/system/iam/roles', icon: Key, label: 'console.menus.system.iamRoles',
            access: [
              { context: 'tenant', permissions: ['iam.tenant_role.read', 'iam.tenant_role_assignment.read'] },
            ],
          },
          {
            index: '/system/iam/application-access', icon: Link, label: 'console.menus.system.iamApplicationAccess',
            access: [{ context: 'tenant', permissions: ['iam.api_consumer.read', 'iam.oauth_client.read'] }],
          },
          {
            index: '/system/iam/security', icon: Lock, label: 'console.menus.system.iamSecurity',
            access: [
              { context: 'platform', permissions: ['iam.security_policy.read', 'audit.event.read'] },
              { context: 'tenant', permissions: ['audit.tenant_event.read'] },
            ],
          },
        ],
      },
      {
        index: 'system-deployment-management', icon: Box, label: 'console.menus.system.deploymentManagement',
        children: [
          { index: '/system/host-nodes', icon: Connection, label: 'console.menus.system.hostNodes', access: [{ context: 'platform', permissions: ['platform.host_node.read'] }] },
          { index: '/system/modules', icon: Operation, label: 'console.menus.system.modules', recentLabel: 'console.menus.system.recentModules', permissions: ['platform.module.read'] },
          { index: '/system/engine-deployments', icon: Connection, label: 'console.menus.system.engineDeployments', access: [{ context: 'platform', permissions: ['platform.engine_deployment.read'] }] },
          { ...formatPluginsMenu, contexts: ['platform'] },
        ],
      },
      { index: '/system/engines',      icon: Connection, label: 'console.menus.system.engines', recentLabel: 'console.menus.system.recentEngines', permissions: ['system.engine.read'] },
      { ...formatPluginsMenu, contexts: ['tenant'] },
      { index: '/configuration',       icon: SetUp,      label: 'console.configuration.title', recentLabel: 'console.menus.system.recentConfiguration' },
      { index: '/system/cleanup',      icon: Refresh,    label: 'console.menus.system.cleanup', recentLabel: 'console.menus.system.recentCleanup', permissions: ['system.cleanup.read'] },
    ],
  },
}

// ─── 核心纯函数：根据模块名和页面名构建无认证信息的 iframe URL ─────────────

export function buildModuleUrl(module, page) {
  const base = MODULE_URLS[module]
  if (!base) return null

  const map = PAGE_MAPS[module]
  const [pagePath, queryPart] = splitConsoleRoute(page)
  // map[pagePath] 存在则用映射值；否则透传 pagePath（'' 键作为默认路由）
  const mappedPage = (map && map[pagePath] !== undefined) ? map[pagePath] : pagePath
  const actualPage = queryPart ? `${mappedPage}?${queryPart}` : mappedPage

  const url = actualPage ? `${base.replace(/\/$/, '')}/${actualPage}` : base

  return url
}

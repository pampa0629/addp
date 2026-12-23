import { matchesNavigationAccess } from '../utils/navigationAccess'

// 功能入口搜索索引（仅搜索模块/页面/功能，不含数据资产）
// label: 显示名 i18n key，keywords: 中英文关键词用于模糊匹配，route: 导航目标
export const SEARCH_INDEX = [
  // 数据传输
  { labelKey: 'console.menus.transfer.tasks',       module: 'transfer', route: '/transfer/tasks', contexts: ['tenant'], permissions: ['transfer.task.read'], keywords: ['传输任务', '数据导入', '数据接入', 'transfer', 'import', '同步'] },
  { labelKey: 'console.menus.transfer.create', module: 'transfer', route: '/transfer/tasks/create', contexts: ['tenant'], permissionMode: 'all', permissions: ['transfer.task.create', 'meta.catalog.read'], keywords: ['创建传输任务', 'create transfer task'] },
  // 元数据
  { labelKey: 'console.menus.meta.scan',            module: 'meta',         route: '/meta/scan',             keywords: ['元数据扫描', '扫描', '元数据', 'metadata', 'scan'] },
  // 数据管理
  { labelKey: 'console.menus.manager.dataExplorer',       module: 'manager', route: '/manager/data-explorer',       keywords: ['数据探查', '数据浏览', '数据目录', 'explorer', 'browse'] },
  { labelKey: 'console.menus.manager.dataRetrieval',      module: 'manager', route: '/manager/data-retrieval',      keywords: ['数据检索', '搜索', 'retrieval', 'search'] },
  { labelKey: 'console.menus.manager.quickViewTasks', module: 'manager', route: '/manager/tasks/quick-view', keywords: ['数据任务', '快显任务', '瓦片缓存', '物化视图', 'COG', 'GLB', '3D Tiles', 'KSplat', 'COPC', 'quick view'] },
  { labelKey: 'console.menus.manager.spatialDataTasks', module: 'manager', route: '/manager/tasks/spatial', keywords: ['数据任务', '空间数据任务', '矢量瓦片集', '栅格 Mosaic', 'spatial data tasks'] },
  { labelKey: 'console.menus.manager.embeddingTasks', module: 'manager', route: '/manager/tasks/embedding', keywords: ['数据任务', '向量化任务', '向量化', '向量', 'vector', 'embedding'] },
  { labelKey: 'console.menus.ontology.list', module: 'ontology', route: '/ontology/ontologies', contexts: ['tenant'], permissions: ['ontology.revision.read'], keywords: ['领域本体', '语义', '修订', 'ontology', 'semantic'] },
  // 数据标准
  { labelKey: 'console.menus.standard.domains',      module: 'standard', route: '/standard/domains',      keywords: ['业务域', '业务领域', 'domain'] },
  { labelKey: 'console.menus.standard.glossaries',   module: 'standard', route: '/standard/glossaries',   keywords: ['业务术语', '术语', 'glossary', 'term'] },
  { labelKey: 'console.menus.standard.elements',     module: 'standard', route: '/standard/elements',     keywords: ['数据元', '元素', 'element', 'standard'] },
  { labelKey: 'console.menus.standard.codeSets',     module: 'standard', route: '/standard/code-sets',    keywords: ['码值', '码值集', 'code', 'codeset'] },
  { labelKey: 'console.menus.modeling.metricImplementations', module: 'modeling', route: '/modeling/metric-implementations', keywords: ['指标实现', 'metric implementation'] },
  { labelKey: 'console.menus.standard.metrics',      module: 'standard', route: '/standard/metrics',      keywords: ['指标', '指标定义', 'metric', 'kpi'] },
  { labelKey: 'console.menus.standard.documents',    module: 'standard', route: '/standard/documents',    keywords: ['标准文档', '文档', 'document'] },
  // 数据建模
  { labelKey: 'console.menus.modeling.dwLayers',     module: 'modeling', route: '/modeling/dw-layers',    keywords: ['数仓分层', '分层', 'data warehouse', 'layer'] },
  { labelKey: 'console.menus.modeling.entities',     module: 'modeling', route: '/modeling/entities',     keywords: ['业务实体', '实体', 'entity'] },
  { labelKey: 'console.menus.modeling.logicalTables',module: 'modeling', route: '/modeling/logical-tables',keywords: ['逻辑表', '逻辑模型', 'logical table'] },
  { labelKey: 'console.menus.modeling.starSchema',   module: 'modeling', route: '/modeling/star-schema',  keywords: ['维度建模', '事实表', '维度表', 'dimensional modeling'] },
  // 数据质量
  { labelKey: 'console.menus.quality.overview', module: 'quality', route: '/quality/overview', permissionMode: 'all', permissions: ['quality.plan.read', 'quality.issue.read', 'monitor.execution.read'], keywords: ['质量统计', '质量概览', 'quality overview'] },
  { labelKey: 'console.menus.quality.plans', module: 'quality', route: '/quality/plans', permissions: ['quality.plan.read'], keywords: ['质量方案', '质量检查', 'quality plan'] },
  { labelKey: 'console.menus.quality.rules', module: 'quality', route: '/quality/rules', permissions: ['quality.rule.read'], keywords: ['质量规则', 'quality rule'] },
  { labelKey: 'console.menus.quality.issues',           module: 'quality', route: '/quality/issues', permissions: ['quality.issue.read'], keywords: ['质量问题', '问题工单', 'issue'] },
  // 数据安全
  { labelKey: 'console.menus.security.classificationGrading', module: 'security', route: '/security/classification-grading', keywords: ['分类分级体系', '安全分类', '安全等级', '分类目录', '保护等级', 'classification', 'grading', 'grade'] },
  { labelKey: 'console.menus.security.sensitiveDataDefinitions', module: 'security', route: '/security/sensitive-data-definitions', keywords: ['敏感数据定义', '敏感数据类型', '识别方式', '检测能力', '默认保护规则', '保护基线', '脱敏', '遮盖', '手机号', '隐私', 'sensitive data', 'detector', 'mask', 'protection baseline', 'protection rule', 'privacy'] },
  { labelKey: 'console.menus.security.protectedResources', module: 'security', route: '/security/protection-enrollments', keywords: ['受保护资源', '保护纳管', '纳入数据保护', 'enrollment', 'protected resources'] },
  // 数据开发
  { labelKey: 'console.menus.develop.sql',      module: 'develop', route: '/develop/sql',      keywords: ['SQL', 'SQL工作台', '查询', '开发', 'workbench', 'query'] },
  { labelKey: 'console.menus.develop.notebook', module: 'develop', route: '/develop/notebook', keywords: ['Notebook', 'Jupyter', '笔记本', '开发'] },
  { labelKey: 'console.menus.develop.workflow', module: 'develop', route: '/develop/workflow',  keywords: ['工作流', '算子', '工作流编辑', 'workflow', 'operator'] },
  { labelKey: 'console.menus.develop.tasks',    module: 'develop', route: '/develop/tasks',     keywords: ['开发任务', '查询任务', '脚本任务', 'development task'] },
  // 数据服务
  { labelKey: 'console.menus.service.queryServices', module: 'service', route: '/service/query-services', keywords: ['查询服务', '发布API', 'API', '接口', 'query service', 'publish'] },
  { labelKey: 'console.menus.service.maps', module: 'service', route: '/service/maps', keywords: ['地图服务', 'WMS', 'iServer'], permissions: ['service.definition.read'] },
  { labelKey: 'console.menus.service.tile',          module: 'service', route: '/service/tile',           keywords: ['瓦片服务', '地图瓦片', 'tile', 'map tile', 'OGC'] },
  { labelKey: 'console.menus.service.services',      module: 'service', route: '/service/services',       keywords: ['服务注册', '外部服务', 'service registry'] },
  { labelKey: 'console.menus.service.catalog',       module: 'service', route: '/service/catalog',        keywords: ['服务目录', '服务列表', 'catalog'] },
  // 数据服务消费
  { labelKey: 'console.menus.workbench.dataApplications', module: 'workbench', route: '/workbench/applications', keywords: ['数据应用', '数据服务消费', '动态查询', '可视化', '联动', '应用发布', '组合展示', 'workbench', 'service consumer', 'data application', 'application revision'] },
  // 任务编排
  { labelKey: 'console.menus.orchestrator.orchestrations', module: 'orchestrator', route: '/orchestrator/orchestrations', keywords: ['编排任务', '工作流编排', 'orchestration', 'dag'] },
  // 运行监控
  { labelKey: 'console.menus.monitor.resourceOverview', module: 'monitor', route: '/monitor/resource-overview', keywords: ['资源总览', 'TOP5', 'CPU忙碌率', '采集覆盖', 'resource overview', 'coverage'] },
  { labelKey: 'console.menus.monitor.nodeResources', module: 'monitor', route: '/monitor/node-resources', keywords: ['主机监控', '内存', '负载', 'node resources', 'memory', 'load'] },
  { labelKey: 'console.menus.monitor.cdcResources', module: 'monitor', route: '/monitor/cdc-resources', keywords: ['CDC', 'Debezium', 'Kafka Connect', 'Redpanda', '逻辑复制', '消费积压'] },
  { labelKey: 'console.menus.monitor.engineResources', module: 'monitor', route: '/monitor/engine-resources', keywords: ['引擎监控', 'PostgreSQL', '数据库连接', '事务', 'engine monitoring'] },
  { labelKey: 'console.menus.monitor.serviceResources', module: 'monitor', route: '/monitor/service-resources', keywords: ['服务监控', '进程内存', 'CPU核占用', 'service resources', 'process RSS'] },
  { labelKey: 'console.menus.monitor.httpQuality', module: 'monitor', route: '/monitor/http-quality', keywords: ['HTTP', '请求', '失败率', 'QPS', '慢接口', 'latency'] },
  { labelKey: 'console.menus.monitor.traces', module: 'monitor', route: '/monitor/traces', keywords: ['调用链', 'Trace', 'Span', '依赖关系'] },
  { labelKey: 'console.menus.monitor.monitoringTargets', module: 'monitor', route: '/monitor/monitoring-targets', keywords: ['采集配置', '采集来源', 'monitoring targets', 'metrics'] },
  { labelKey: 'console.menus.monitor.dashboard',   module: 'monitor', route: '/monitor/dashboard',  keywords: ['监控仪表盘', '监控', '运行状态', 'monitor', 'dashboard'] },
  { labelKey: 'console.menus.monitor.executions',  module: 'monitor', route: '/monitor/executions', keywords: ['执行记录', '任务历史', 'execution history'] },
  { labelKey: 'console.menus.monitor.transferExecutions', module: 'monitor', route: '/monitor/executions?module=transfer&task_type=sync', keywords: ['传输执行', '传输执行记录', 'transfer execution'] },
  { labelKey: 'console.menus.monitor.orchestrationExecutions', module: 'monitor', route: '/monitor/executions?module=orchestrator&task_type=orchestration', keywords: ['编排执行', '编排执行记录', 'orchestrator execution'] },
  { labelKey: 'console.menus.monitor.metadataScanExecutions', module: 'monitor', route: '/monitor/executions?module=meta&task_type=scan', keywords: ['元数据扫描执行', '扫描执行记录', 'meta scan execution'] },
  { labelKey: 'console.menus.monitor.developExecutions', module: 'monitor', route: '/monitor/executions?module=develop', keywords: ['开发执行', '查询执行', '工作流执行', '脚本执行', 'develop execution'] },
  { labelKey: 'console.menus.monitor.qualityPlanExecutions', module: 'monitor', route: '/monitor/executions?module=quality&task_type=quality_plan', permissions: ['monitor.execution.read'], keywords: ['质量检查执行', '质量执行记录', '质量门禁', 'quality plan execution'] },
  { labelKey: 'console.menus.monitor.managerExecutions', module: 'monitor', route: '/monitor/executions?module=manager', keywords: ['数据管理执行', '快显执行', '向量化执行', 'manager execution'] },
  { labelKey: 'console.menus.monitor.graphBuildExecutions', module: 'monitor', route: '/monitor/executions?module=graph&task_type=kg_build', keywords: ['图谱构建执行', '知识图谱任务执行', 'graph build execution'] },
  { labelKey: 'console.menus.monitor.modelExecutions', module: 'monitor', route: '/monitor/executions?module=model', keywords: ['数据建模执行', '物化执行', 'model execution'] },
  { labelKey: 'console.menus.monitor.alerts',      module: 'monitor', route: '/monitor/alerts',     keywords: ['告警', '风险', 'alert', 'incident'] },
  { labelKey: 'console.menus.monitor.notifications', module: 'monitor', route: '/monitor/notifications', keywords: ['Webhook', '邮件', '通知', '投递', 'email', 'notification', 'delivery'] },
  // 企业资源目录
  { labelKey: 'console.menus.catalog.domains', module: 'catalog', route: '/catalog/domains', keywords: ['业务域总览', '业务域资源', '标准引用', 'domain overview', 'business domain'] },
  { labelKey: 'console.menus.catalog.entries', module: 'catalog', route: '/catalog/entries', keywords: ['企业资源目录', '企业资源', '业务元数据', '业务域', '按域查看', 'catalog', 'enterprise catalog', 'inventory', 'domain'] },
  { labelKey: 'console.menus.catalog.myEntries', module: 'catalog', route: '/catalog/me/entries', keywords: ['我的目录', '收藏', '关注', 'my catalog', 'favorites', 'following'] },
  { labelKey: 'console.menus.catalog.collections', module: 'catalog', route: '/catalog/collections', keywords: ['目录集合', '项目集合', '协作', 'catalog collection', 'project group'] },
  { labelKey: 'console.menus.catalog.tasks', module: 'catalog', route: '/catalog/governance/tasks', keywords: ['责任治理', '责任失效', '责任移交', 'responsibility governance', 'responsibility transfer'] },
  { labelKey: 'console.menus.catalog.coverage', module: 'catalog', route: '/catalog/governance/coverage', permissions: ['catalog.inventory.read'], keywords: ['治理覆盖率', '治理完整度', 'catalog governance coverage', 'completeness'] },
  // 资产管理
  { labelKey: 'console.menus.asset.assets',          module: 'asset', route: '/asset/assets',          keywords: ['资产', '数据资产', 'asset'] },
  { labelKey: 'console.menus.asset.categories',      module: 'asset', route: '/asset/categories',      keywords: ['资产目录', '分类', 'category'] },
  { labelKey: 'console.menus.asset.applications',    module: 'asset', route: '/asset/applications',    keywords: ['申请', '审批', '授权', 'application', 'approval'] },
  { labelKey: 'console.menus.asset.dashboard',       module: 'asset', route: '/asset/dashboard',       keywords: ['资产看板', '运营', 'dashboard'] },
  // 知识图谱
  { labelKey: 'console.modules.knowledge.label', module: 'knowledge', route: '/knowledge/libraries', keywords: ['知识库', '文档', 'knowledge', 'library', 'PDF'] },
  { labelKey: 'console.menus.graph.ontologies',       module: 'graph', route: '/graph/ontologies',        keywords: ['本体', '本体建模', 'ontology'] },
  { labelKey: 'console.menus.graph.graphs',            module: 'graph', route: '/graph/graphs',            keywords: ['知识图谱', '图谱', 'knowledge graph', 'graph'] },
  { labelKey: 'console.menus.graph.analysis',          module: 'graph', route: '/graph/analysis',          keywords: ['图算法', '图分析', 'graph algorithm', 'analysis'] },
  { labelKey: 'console.menus.graph.knowledgeService',  module: 'graph', route: '/graph/knowledge-service', keywords: ['知识服务', 'knowledge service'] },
  // 智能体
  { labelKey: 'console.menus.agent.label', module: 'agent', route: '/agent', keywords: ['智能体', 'AI', '对话', '助手', 'agent', 'chat', 'assistant'] },
  { labelKey: 'console.menus.inference.models', module: 'inference', route: '/inference/settings/models', keywords: ['AI', '推理', '模型', 'Provider', 'Deployment', 'Profile', 'inference', 'model'] },
  // 系统管理
  {
    labelKey: 'console.menus.system.iamOrganization', module: 'system', route: '/system/iam/organization',
    access: [
      { context: 'platform', permissions: ['platform.tenant.read'] },
      { context: 'tenant', permissions: ['iam.department.read', 'iam.project_group.read'] },
    ],
    keywords: ['租户', '组织', '部门', '项目组', 'tenant', 'organization', 'department', 'project group']
  },
  {
    labelKey: 'console.menus.system.iamAccounts', module: 'system', route: '/system/iam/accounts',
    access: [
      { context: 'platform', permissions: ['iam.user.read', 'iam.platform_administrator_change.read', 'iam.emergency_session_revocation.read'] },
      { context: 'tenant', permissions: ['iam.tenant_membership.read', 'iam.tenant_invitation.read', 'iam.service_account.read', 'iam.emergency_session_revocation.read'] },
    ],
    keywords: ['账号', '用户', '邀请', '租户服务账号', '平台运行账号', 'Client Credentials', 'service account', 'account', 'user', 'invitation']
  },
  {
    labelKey: 'console.personalCenter', module: 'system', route: '/system/account',
    access: [{ context: 'any' }],
    keywords: ['个人中心', '我的账号', '组织归属', '我的部门', '我的项目组', '账号安全', '多因素认证', 'personal center', 'my account', 'department', 'project group', 'MFA', 'TOTP']
  },
  {
    labelKey: 'console.menus.system.iamRoles', module: 'system', route: '/system/iam/roles',
    access: [{ context: 'tenant', permissions: ['iam.tenant_role.read', 'iam.tenant_role_assignment.read'] }],
    keywords: ['角色', '权限', '角色分配', 'role', 'permission', 'assignment']
  },
  {
    labelKey: 'console.menus.system.iamApplicationAccess', module: 'system', route: '/system/iam/application-access',
    access: [{ context: 'tenant', permissions: ['iam.api_consumer.read', 'iam.oauth_client.read'] }],
    keywords: ['应用接入', 'API消费方', 'API密钥', '外部应用', '用户委托', 'OAuth', 'api consumer', 'oauth client']
  },
  {
    labelKey: 'console.menus.system.iamSecurity', module: 'system', route: '/system/iam/security',
    access: [
      { context: 'platform', permissions: ['iam.security_policy.read', 'audit.event.read'] },
      { context: 'tenant', permissions: ['audit.tenant_event.read'] },
    ],
    keywords: ['安全策略', '审计', 'security', 'audit']
  },
  { labelKey: 'console.menus.system.modules',      module: 'system', route: '/system/modules',      permissions: ['platform.module.read'], keywords: ['模块管理', '服务注册', '运行实例', 'worker', 'module', 'runtime', 'registry'] },
  { labelKey: 'console.menus.system.engines',      module: 'system', route: '/system/engines',      keywords: ['引擎管理', '数据引擎', '引擎配置', 'engine', 'database'] },
  { labelKey: 'console.menus.system.formatPlugins', module: 'system', route: '/system/format-plugins', keywords: ['格式插件', '插件发布', 'format plugin'] },
]

/**
 * 简单模糊搜索，无需外部依赖
 * @param {string} query
 * @param {(key: string) => string} translate
 * @returns {Array}
 */
export function searchIndex(query, translate, grantedPermissions = [], contextType = null) {
  if (!query || query.trim() === '') return []
  const q = query.trim().toLowerCase()
  const granted = new Set(grantedPermissions)
  const results = []
  for (const item of SEARCH_INDEX) {
    if (!matchesNavigationAccess(item, contextType, granted)) continue
    const label = translate(item.labelKey).toLowerCase()
    const kwMatch = item.keywords.some(k => k.toLowerCase().includes(q))
    const labelMatch = label.includes(q)
    if (labelMatch || kwMatch) {
      results.push({ ...item, label: translate(item.labelKey), score: labelMatch ? 2 : 1 })
    }
  }
  return results.sort((a, b) => b.score - a.score).slice(0, 8)
}

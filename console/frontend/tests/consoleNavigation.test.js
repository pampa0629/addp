import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

import { buildConsoleNavigationRequest } from '../../../common-frontend/basic/src/utils/taskOwnerUrl'
import {
  buildConsoleModuleRoute,
  navigateConsoleModuleRoute
} from '../../../common-frontend/basic/src/utils/moduleRouteNavigation'
import { isSynchronizedIframeRoute, splitConsoleRoute } from '../src/utils/consoleNavigation'
import { searchIndex } from '../src/config/searchIndex'

describe('Console navigation bridge', () => {
  it('groups Knowledge, Knowledge Graph and Agent under one navigation group', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))
    const en = JSON.parse(readFileSync(new URL('../src/i18n/en.json', import.meta.url), 'utf8'))

    expect(configSource).toContain("key: 'knowledge-intelligence'")
    expect(configSource).toContain("label: 'console.groups.knowledgeIntelligence'")
    expect(configSource).toContain("modules: ['agent', 'knowledge', 'graph']")
    expect(configSource).not.toContain("key: 'agent'")
    expect(configSource).not.toContain("key: 'knowledge'")
    expect(configSource).not.toContain("key: 'graph'")
    expect(zhCn.console.groups.knowledgeIntelligence).toBe('知识与智能组')
    expect(en.console.groups.knowledgeIntelligence).toBe('Knowledge & Intelligence')
  })

  it('separates Catalog domain overview from contextual resource browsing', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    expect(configSource).toContain("index: '/catalog/entries'")
    expect(configSource).toContain("index: '/catalog/domains'")
    expect(searchIndex('业务域', key => key, ['catalog.entry.read'], 'tenant').map(item => item.route)).toContain('/catalog/domains')
  })

  it('removes retired Standard collection entry points', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))
    const en = JSON.parse(readFileSync(new URL('../src/i18n/en.json', import.meta.url), 'utf8'))
    expect(configSource).not.toContain("/standard/collections")
    expect(searchIndex('标准集', key => key, []).map(item => item.route)).not.toContain('/standard/collections')
    expect(zhCn.console.menus.standard.collections).toBeUndefined()
    expect(en.console.menus.standard.collections).toBeUndefined()
  })

  it('builds explicit push and synchronized replace requests', () => {
    expect(buildConsoleNavigationRequest('/monitor/executions')).toEqual({
      route: '/monitor/executions',
      history: 'push',
      synchronized: false
    })
    expect(buildConsoleNavigationRequest('/manager/data-explorer?tab=profile', {
      history: 'replace',
      synchronized: true,
      pageDescriptor: {
        title: ' 图谱浏览 ',
        subject: ' 企业关系图谱 '
      }
    })).toEqual({
      route: '/manager/data-explorer?tab=profile',
      history: 'replace',
      synchronized: true,
      pageDescriptor: {
        title: '图谱浏览',
        subject: '企业关系图谱',
        recent: true
      }
    })
  })

  it('rejects invalid routes and history modes', () => {
    expect(() => buildConsoleNavigationRequest('//example.com')).toThrow()
    expect(() => buildConsoleNavigationRequest('/manager/data-explorer', { history: 'legacy' })).toThrow()
  })

  it('preserves the ResourceLocator query delimiter when splitting a Console route', () => {
    expect(splitConsoleRoute(
      '/manager/data-explorer?locator=addp://engine/2/path/public/farmland?type=table%26item_id=51572'
    )).toEqual([
      '/manager/data-explorer',
      'locator=addp://engine/2/path/public/farmland?type=table%26item_id=51572'
    ])
  })

  it('keeps the current iframe when the active module synchronizes its route', () => {
    expect(isSynchronizedIframeRoute(
      'manager',
      '/manager/data-explorer?locator=addp://engine/2/path/public/farmland?type=table%26item_id=51572'
    )).toBe(true)
    expect(isSynchronizedIframeRoute('manager', '/monitor/executions')).toBe(false)

    const portalSource = readFileSync(new URL('../src/views/Portal.vue', import.meta.url), 'utf8')
    expect(portalSource).toContain('isSynchronizedIframeRoute(synchronizedIframeModule, fullPath)')
    expect(portalSource).toContain('if (url && !keepCurrentIframe)')
    expect(portalSource).toContain('iframeNavigationKey.value += 1')
    expect(portalSource).toContain("targetModule !== currentModule.value")

    const iframeSource = readFileSync(new URL('../src/components/portal/PortalIframe.vue', import.meta.url), 'utf8')
    expect(iframeSource).toContain(':key="iframeKey || iframeUrl"')
  })

  it('delegates fullscreen permission to the active module iframe', () => {
    const iframeSource = readFileSync(new URL('../src/components/portal/PortalIframe.vue', import.meta.url), 'utf8')
    expect(iframeSource).toContain('allow="clipboard-write; clipboard-read; fullscreen"')
  })

  it('shows a retryable degradation state when a module iframe cannot load', () => {
    const iframeSource = readFileSync(new URL('../src/components/portal/PortalIframe.vue', import.meta.url), 'utf8')
    const portalSource = readFileSync(new URL('../src/views/Portal.vue', import.meta.url), 'utf8')
    expect(iframeSource).toContain('@error="handleError"')
    expect(iframeSource).toContain('当前模块暂时不可用，前端服务未就绪，请稍后重试。')
    expect(iframeSource).toContain("emit('retry')")
    expect(portalSource).toContain('@retry="handleIframeRetry"')
  })

  it('places configuration management under the System navigation group', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    expect(configSource).not.toContain("key: 'configuration'")
    expect(configSource).not.toContain("configuration: '/configuration'")
    expect(configSource).toContain("index: '/configuration',       icon: SetUp")

    const portalSource = readFileSync(new URL('../src/views/Portal.vue', import.meta.url), 'utf8')
    expect(portalSource).not.toContain('group.isConfiguration')
    expect(portalSource).toContain("if (module === 'configuration')")
    expect(portalSource).toContain("activeGroup.value = 'system'")
    expect(portalSource).toContain("sidebarModules.value = ['system']")
  })

  it('lists Manager task categories vertically under the Data Tasks parent menu', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const searchSource = readFileSync(new URL('../src/config/searchIndex.js', import.meta.url), 'utf8')
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))
    const en = JSON.parse(readFileSync(new URL('../src/i18n/en.json', import.meta.url), 'utf8'))

    for (const path of ['quick-view', 'spatial', 'embedding']) {
      expect(configSource).toContain(`index: '/manager/tasks/${path}'`)
      expect(searchSource).toContain(`route: '/manager/tasks/${path}'`)
    }
    expect(configSource).not.toContain("index: '/manager/derived-tasks'")
    expect(zhCn.console.menus.manager.quickViewTasks).toBe('快显任务')
    expect(zhCn.console.menus.manager.spatialDataTasks).toBe('空间数据任务')
    expect(zhCn.console.menus.manager.embeddingTasks).toBe('向量化任务')
    expect(en.console.menus.manager.quickViewTasks).toBe('Quick-view Tasks')
    expect(en.console.menus.manager.spatialDataTasks).toBe('Spatial Data Tasks')
    expect(en.console.menus.manager.embeddingTasks).toBe('Vectorization Tasks')
  })

  it('uses Monitor as the only module-wide execution list for migrated modules', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const searchSource = readFileSync(new URL('../src/config/searchIndex.js', import.meta.url), 'utf8')
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))

    expect(configSource).not.toContain("index: '/transfer/executions'")
    expect(searchSource).not.toContain("route: '/transfer/executions'")
    expect(configSource).not.toContain("index: '/orchestrator/executions'")
    expect(searchSource).not.toContain("route: '/orchestrator/executions'")
    expect(searchIndex('传输执行', key => key, ['monitor.execution.read'], 'tenant').map(item => item.route))
      .toContain('/monitor/executions?module=transfer&task_type=sync')
    expect(searchIndex('编排执行', key => key, ['monitor.execution.read'], 'tenant').map(item => item.route))
      .toContain('/monitor/executions?module=orchestrator&task_type=orchestration')
    expect(searchIndex('传输执行', key => key === 'console.menus.monitor.transferExecutions'
      ? zhCn.console.menus.monitor.transferExecutions
      : key, ['monitor.execution.read'], 'tenant')).toContainEqual(expect.objectContaining({ label: '传输执行记录' }))
    expect(zhCn.console.menus.monitor.transferExecutions)
      .not.toBe(zhCn.console.menus.monitor.orchestrationExecutions)
  })

  it('groups IAM navigation into five business-category pages', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const routerSource = readFileSync(new URL('../../../system/frontend/src/router/index.js', import.meta.url), 'utf8')
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))
    const en = JSON.parse(readFileSync(new URL('../src/i18n/en.json', import.meta.url), 'utf8'))

    for (const page of ['organization', 'accounts', 'roles', 'application-access', 'security']) {
      expect(configSource).toContain(`index: '/system/iam/${page}'`)
      expect(routerSource).toContain(`path: 'iam/${page}'`)
    }
    expect(configSource).not.toContain("system:       '/system/iam',")
    expect(zhCn.console.menus.system.iamOrganization).toBe('组织管理')
    expect(zhCn.console.menus.system.iamAccounts).toBe('账号管理')
    expect(zhCn.console.menus.system.iamRoles).toBe('角色管理')
    expect(zhCn.console.menus.system.iamApplicationAccess).toBe('应用接入')
    expect(zhCn.console.menus.system.iamSecurity).toBe('审计管理')
    expect(en.console.menus.system.iamOrganization).toBe('Organization')
    expect(en.console.menus.system.iamAccounts).toBe('Accounts')
    expect(en.console.menus.system.iamRoles).toBe('Roles')
    expect(en.console.menus.system.iamApplicationAccess).toBe('Application Access')
    expect(en.console.menus.system.iamSecurity).toBe('Audit Management')

    expect(searchIndex('角色分配', key => zhCn.console.menus.system.iamRoles, [
      'iam.tenant_role_assignment.read'
    ], 'tenant').map(item => item.route)).toContain('/system/iam/roles')
    expect(searchIndex('角色分配', key => key, [
      'iam.tenant_role_assignment.read'
    ], 'platform')).toEqual([])
    expect(searchIndex('多因素认证', key => key, [], 'tenant').map(item => item.route))
      .toContain('/system/account')
  })

  it('keeps the enterprise Catalog reachable from every Console discovery surface', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    expect(configSource).toContain("modules: ['catalog', 'asset', 'portal', 'onemap']")
    expect(configSource).toContain("catalog:      '/catalog/entries'")
    expect(configSource).toContain("index: '/catalog/entries'")
    expect(configSource).toContain("index: '/catalog/me/entries'")
    expect(configSource).toContain("index: '/catalog/collections'")
    expect(configSource).toContain("index: '/catalog/governance/tasks'")
    expect(configSource).toContain("index: '/catalog/governance/coverage'")

    const searchSource = readFileSync(new URL('../src/config/searchIndex.js', import.meta.url), 'utf8')
    expect(searchSource).toContain("module: 'catalog', route: '/catalog/entries'")
    expect(searchSource).toContain("module: 'catalog', route: '/catalog/me/entries'")
    expect(searchSource).toContain("module: 'catalog', route: '/catalog/collections'")
    expect(searchSource).toContain("module: 'catalog', route: '/catalog/governance/tasks'")
    expect(searchSource).toContain("module: 'catalog', route: '/catalog/governance/coverage'")

    const apiDocsSource = readFileSync(new URL('../src/views/ApiDocs.vue', import.meta.url), 'utf8')
    expect(apiDocsSource).toContain("name: 'catalog'")
    expect(apiDocsSource).toContain("viewer('/swagger-spec/catalog')")

    const viteSource = readFileSync(new URL('../vite.config.js', import.meta.url), 'utf8')
    expect(viteSource).toContain("'/module-health/catalog'")
    expect(viteSource).toContain("'/swagger-spec/catalog'")

    expect(searchIndex('治理覆盖率', key => key, [])).toEqual([])
    expect(searchIndex('治理覆盖率', key => key, ['catalog.inventory.read'], 'tenant')).toEqual([])
    expect(searchIndex('治理覆盖率', key => key, ['catalog.inventory.read', 'catalog.entry.read'], 'tenant').map(item => item.route))
      .toContain('/catalog/governance/coverage')
    expect(searchIndex('我的目录', key => key, ['catalog.entry.read'], 'tenant').map(item => item.route))
      .toContain('/catalog/me/entries')
    expect(searchIndex('目录集合', key => key, ['catalog.collection.read'], 'tenant').map(item => item.route))
      .not.toContain('/catalog/collections')
    expect(searchIndex('目录集合', key => key, ['catalog.collection.read', 'catalog.entry.read'], 'tenant').map(item => item.route))
      .toContain('/catalog/collections')
    expect(searchIndex('责任治理', key => key, ['catalog.entry.update'], 'tenant').map(item => item.route))
      .not.toContain('/catalog/governance/tasks')
    expect(searchIndex('责任治理', key => key, ['catalog.entry.update', 'catalog.entry.read'], 'tenant').map(item => item.route))
      .toContain('/catalog/governance/tasks')
  })


  it('shows Quality navigation only for matching human permissions', () => {
	for (const [locale,label] of [['zh-cn','质量规则'],['en','Quality rules']]) {
		const messages=JSON.parse(readFileSync(new URL(`../src/i18n/${locale}.json`,import.meta.url),'utf8'))
		expect(messages.console.menus.quality.rules).toBe(label)
	}
	const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
	expect(configSource).toContain("index: '/quality/rules', icon: List, label: 'console.menus.quality.rules', permissions: ['quality.rule.read']")
	expect(searchIndex('质量规则', key => key, []).map(item => item.route)).not.toContain('/quality/rules')
	expect(searchIndex('质量规则', key => key, ['quality.rule.read'], 'tenant').map(item => item.route)).toContain('/quality/rules')
	expect(configSource).toContain("index: '/quality/plans', icon: List, label: 'console.menus.quality.plans', recentLabel: 'console.menus.quality.recentPlans', permissions: ['quality.plan.read']")
	expect(configSource).not.toContain("index: '/quality/executions'")
	expect(configSource).toContain("index: '/quality/issues',            icon: Warning, label: 'console.menus.quality.issues', recentLabel: 'console.menus.quality.recentIssues', permissions: ['quality.issue.read']")
  })

  it('does not expose the removed standalone CAD raster quick-view page', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const searchSource = readFileSync(new URL('../src/config/searchIndex.js', import.meta.url), 'utf8')
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))
    const en = JSON.parse(readFileSync(new URL('../src/i18n/en.json', import.meta.url), 'utf8'))

    expect(configSource).not.toContain('spatial-quick-view/cad-preview')
    expect(searchSource).not.toContain('spatial-quick-view/cad-preview')
    expect(zhCn.console.menus.manager).not.toHaveProperty('cadPreview')
    expect(en.console.menus.manager).not.toHaveProperty('cadPreview')
  })

  it('keeps Workbench reachable as the general data-service consumer', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    expect(configSource).toContain("modules: ['develop', 'service', 'workbench', 'orchestrator', 'monitor']")
    expect(configSource).toContain("workbench:    '/workbench/applications'")
    expect(configSource).toContain("index: '/workbench/applications'")
    expect(configSource).toContain("index: '/workbench/applications'")

    const searchSource = readFileSync(new URL('../src/config/searchIndex.js', import.meta.url), 'utf8')
    expect(searchSource).toContain("module: 'workbench', route: '/workbench/applications'")
    expect(searchSource).toContain("module: 'workbench', route: '/workbench/applications'")

    const apiDocsSource = readFileSync(new URL('../src/views/ApiDocs.vue', import.meta.url), 'utf8')
    expect(apiDocsSource).toContain("name: 'workbench'")
    expect(apiDocsSource).toContain("viewer('/swagger-spec/workbench')")

    const viteSource = readFileSync(new URL('../vite.config.js', import.meta.url), 'utf8')
    expect(viteSource).toContain("'/module-health/workbench'")
    expect(viteSource).toContain("'/swagger-spec/workbench'")
    expect(viteSource).toContain('createModuleFrontendProxies()')
  })

  it('exposes the consolidated Security information architecture', () => {
    const configSource = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const searchSource = readFileSync(new URL('../src/config/searchIndex.js', import.meta.url), 'utf8')
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))
    const en = JSON.parse(readFileSync(new URL('../src/i18n/en.json', import.meta.url), 'utf8'))

    expect(configSource).toContain("security:     '/security/sensitive-data-definitions'")
    expect(configSource).toContain("index: '/security/classification-grading'")
    expect(configSource).toContain("index: '/security/sensitive-data-definitions'")
    expect(configSource).toContain("index: '/security/protection-enrollments'")
    expect(configSource).not.toContain("index: '/security/protection-baselines'")
    expect(configSource).not.toContain("index: '/security/sensitive-data-types'")
    expect(configSource).not.toContain("index: '/security/classifications'")
    expect(configSource).not.toContain("index: '/security/grades'")
    expect(searchSource).toContain("route: '/security/classification-grading'")
    expect(searchSource).toContain("route: '/security/sensitive-data-definitions'")
    expect(searchSource).toContain("route: '/security/protection-enrollments'")
    expect(searchSource).not.toContain("route: '/security/protection-baselines'")
    expect(zhCn.console.menus.security.classificationGrading).toBe('分类分级体系')
    expect(zhCn.console.menus.security.sensitiveDataDefinitions).toBe('敏感数据定义')
    expect(zhCn.console.menus.security.protectedResources).toBe('受保护资源')
    expect(en.console.menus.security.classificationGrading).toBe('Classification & Grading')
    expect(en.console.menus.security.sensitiveDataDefinitions).toBe('Sensitive Data Definitions')
    expect(en.console.menus.security.protectedResources).toBe('Protected Resources')
  })

  it('localizes the Workbench module name for every Console discovery surface', () => {
    const zhCn = JSON.parse(readFileSync(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8'))
    const en = JSON.parse(readFileSync(new URL('../src/i18n/en.json', import.meta.url), 'utf8'))

    expect(zhCn.console.modules.workbench.label).toBe('工作台')
    expect(zhCn.console.menus.workbench.label).toBe('工作台')
    expect(zhCn.console.menus.workbench.dataApplications).toBe('数据应用')
    expect(en.console.modules.workbench.label).toBe('Workbench')
    expect(en.console.menus.workbench.label).toBe('Workbench')
    expect(en.console.menus.workbench.dataApplications).toBe('Data Applications')
  })

  it('builds a Console route from one module-local fullPath', () => {
    expect(buildConsoleModuleRoute('develop', '/workflow?action=edit&id=544'))
      .toBe('/develop/workflow?action=edit&id=544')
    expect(buildConsoleModuleRoute('develop', '/')).toBe('/develop')
    expect(() => buildConsoleModuleRoute('develop', '/develop/workflow'))
      .toThrow('must not include the Console module prefix')
  })

  it('uses local replace and one Console push for iframe module navigation', async () => {
    const listeners = new Map()
    const previousWindow = globalThis.window
    const postedMessages = []
    const parent = {
      postMessage(message) {
        postedMessages.push(message)
        queueMicrotask(() => {
          listeners.get('message')?.({
            source: parent,
            data: {
              type: 'addp:console-bridge:response',
              channel: message.channel,
              requestId: message.requestId,
              ok: true,
              data: {}
            }
          })
        })
      }
    }
    globalThis.window = {
      parent,
      addEventListener(type, listener) {
        listeners.set(type, listener)
      },
      removeEventListener(type, listener) {
        if (listeners.get(type) === listener) listeners.delete(type)
      },
      setTimeout,
      clearTimeout
    }

    const calls = []
    const router = {
      currentRoute: { value: { fullPath: '/tasks' } },
      resolve: location => ({ fullPath: `${location.path}?action=edit&id=${location.query.id}` }),
      async push(location) {
        calls.push(['push', location])
      },
      async replace(location) {
        calls.push(['replace', location])
        this.currentRoute.value.fullPath = this.resolve(location).fullPath
      }
    }

    try {
      await navigateConsoleModuleRoute(router, 'develop', {
        path: '/workflow',
        query: { action: 'edit', id: '544' }
      })
    } finally {
      if (previousWindow === undefined) delete globalThis.window
      else globalThis.window = previousWindow
    }

    expect(calls).toEqual([['replace', {
      path: '/workflow',
      query: { action: 'edit', id: '544' }
    }]])
    expect(postedMessages).toHaveLength(1)
    expect(postedMessages[0].payload).toEqual({
      route: '/develop/workflow?action=edit&id=544',
      history: 'push',
      synchronized: true
    })
  })
})


it('orders modeling from entity design to table design and publishing in both shells', () => {
  const config = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
  const layout = readFileSync(new URL('../../../model/frontend/src/components/Layout.vue', import.meta.url), 'utf8')
  const routes = ['entities', 'er-diagram', 'dw-layers', 'logical-tables', 'metric-implementations', 'star-schema']
  const consoleRoutes = [...config.matchAll(/index: '\/modeling\/([^']+)'/g)].map(match => match[1])
  const standaloneRoutes = [...layout.matchAll(/<el-menu-item\b[^>]*\bindex="\/([^"]+)"/g)].map(match => match[1])
  expect(consoleRoutes).toEqual(routes)
  expect(standaloneRoutes).toEqual(routes)
  expect(config).toContain("modeling:     '/modeling/entities'")
})


describe('System configuration ownership', () => {
  it('exposes one configuration menu and removes the standalone raster page', () => {
    const menus = readFileSync(new URL('../src/config/portalConfig.js', import.meta.url), 'utf8')
    const router = readFileSync(new URL('../../../system/frontend/src/router/index.js', import.meta.url), 'utf8')
    const layout = readFileSync(new URL('../../../system/frontend/src/components/Layout.vue', import.meta.url), 'utf8')
    expect(menus.split("index: '/configuration'").length - 1).toBe(1)
    for (const source of [menus, router, layout]) expect(source).not.toContain('engine-raster-policies')
  })
})

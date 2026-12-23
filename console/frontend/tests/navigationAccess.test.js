import { describe, expect, it, vi } from 'vitest'
import { filterSidebarMenus, firstAccessibleModuleRoute, matchesNavigationAccess } from '../src/utils/navigationAccess'
import { consoleRouteAccess } from '@common-ui'
import zhCn from '../src/i18n/zh-cn.json'
import en from '../src/i18n/en.json'

const menus = {
  system: {
    items: [{
      index: '/system/iam',
      children: [
        {
          index: '/system/iam/accounts',
          access: [
            { context: 'platform', permissions: ['iam.user.read', 'iam.platform_administrator_change.read'] },
            { context: 'tenant', permissions: ['iam.tenant_membership.read', 'iam.tenant_invitation.read'] }
          ]
        },
        {
          index: '/system/iam/roles',
          access: [{ context: 'tenant', permissions: ['iam.tenant_role.read'] }]
        },
        {
          index: '/system/iam/security',
          access: [{ context: 'platform', permissions: ['audit.event.read'] }]
        }
      ]
    }]
  }
}

describe('Console navigation access filtering', () => {
  it('uses one tenant-only rule for Knowledge navigation, search and the independent module', async () => {
    vi.stubGlobal('window', { location: { origin: 'https://console.example' } })
    try {
      const { SIDEBAR_MENUS, buildModuleUrl } = await import('../src/config/portalConfig.js')
      const { SEARCH_INDEX } = await import('../src/config/searchIndex.js')
      const entry = SEARCH_INDEX.find(item => item.module === 'knowledge')
      expect(entry.route).toBe('/knowledge/libraries')
      expect(buildModuleUrl('knowledge', 'libraries')).toBe('https://console.example/module-ui/knowledge/libraries')
      for (const [context, permissions, visible] of [
        ['tenant', ['knowledge.library.read'], true],
        ['tenant', ['knowledge.library.create'], true],
        ['tenant', ['knowledge.library.update'], false],
        ['tenant', ['meta.catalog.read'], false],
        ['platform', ['knowledge.library.read'], false]
      ]) {
        const menu = filterSidebarMenus(SIDEBAR_MENUS, context, permissions).knowledge
        expect(firstAccessibleModuleRoute(menu)).toBe(visible ? entry.route : '')
        expect(matchesNavigationAccess(entry, context, permissions)).toBe(visible)
      }
    } finally { vi.unstubAllGlobals() }
  })

  it('shows format plugins in both management contexts with the matching permission', async () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', hostname: 'localhost', origin: 'http://localhost' } })
    try {
      const path = '/system/format-plugins'
      const { SIDEBAR_MENUS } = await import('../src/config/portalConfig.js')
      const { SEARCH_INDEX } = await import('../src/config/searchIndex.js')
      const search = SEARCH_INDEX.find(entry => entry.route === path)
      const cases = [
        ['tenant', 'system.format_activation.update', true],
        ['platform', 'system.format_release.update', true],
        ['tenant', 'system.format_release.update', false],
        ['platform', 'system.format_activation.update', false],
        ['tenant', 'system.engine.read', false]
      ]
      for (const [context, permission, visible] of cases) {
        const { system } = filterSidebarMenus({ system: SIDEBAR_MENUS.system }, context, [permission])
        const deployment = system.items.find(item => item.index === 'system-deployment-management')
        expect(deployment?.children.some(item => item.index === path) ?? false).toBe(visible && context === 'platform')
        expect(system.items.some(item => item.index === path)).toBe(visible && context === 'tenant')
        expect(matchesNavigationAccess(search, context, [permission])).toBe(visible)
      }
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('provides both languages for every sidebar and recent-visit menu label', async () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', hostname: 'localhost', origin: 'http://localhost' } })
    try {
      const { SIDEBAR_MENUS } = await import('../src/config/portalConfig.js')
      const check = entry => {
        for (const key of [entry.label, entry.recentLabel].filter(Boolean)) {
          for (const [locale, messages] of [['zh-cn', zhCn], ['en', en]]) {
            const value = key.split('.').reduce((node, part) => node?.[part], messages)
            expect(typeof value, `${locale}: ${key}`).toBe('string')
            expect(value.trim(), `${locale}: ${key}`).not.toBe('')
          }
        }
        for (const child of [...(entry.items || []), ...(entry.children || [])]) check(child)
      }
      Object.values(SIDEBAR_MENUS).forEach(check)
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('routes machine account and external application readers to their own category', async () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', hostname: 'localhost', origin: 'http://localhost' } })
    try {
      const { SIDEBAR_MENUS } = await import('../src/config/portalConfig.js')
      const { SEARCH_INDEX } = await import('../src/config/searchIndex.js')
      for (const [permission, category] of [['iam.service_account.read', 'accounts'], ['iam.oauth_client.read', 'application-access'], ['iam.api_consumer.read', 'application-access']]) {
        const permissions = [permission]
        const visible = filterSidebarMenus({ system: SIDEBAR_MENUS.system }, 'tenant', permissions)
        expect(firstAccessibleModuleRoute(visible.system)).toBe(`/system/iam/${category}`)
        for (const candidate of ['accounts', 'application-access']) {
          const path = `/system/iam/${candidate}`
          for (const entry of [SEARCH_INDEX.find(item => item.route === path), { access: consoleRouteAccess(path) }]) {
            expect(matchesNavigationAccess(entry, 'tenant', permissions)).toBe(candidate === category)
          }
        }
      }
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('allows emergency records through the existing accounts entry for either authorized context', async () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', hostname: 'localhost', origin: 'http://localhost' } })
    try {
      const path = '/system/iam/accounts'
      const { SIDEBAR_MENUS } = await import('../src/config/portalConfig.js')
      const { SEARCH_INDEX } = await import('../src/config/searchIndex.js')
      const searchEntry = SEARCH_INDEX.find(entry => entry.route === path)
      for (const context of ['tenant', 'platform']) {
        const read = ['iam.emergency_session_revocation.read']
        const executeOnly = ['iam.emergency_session_revocation.execute']
        for (const entry of [searchEntry, { access: consoleRouteAccess(path) }]) {
          expect(matchesNavigationAccess(entry, context, read)).toBe(true)
          expect(matchesNavigationAccess(entry, context, executeOnly)).toBe(false)
        }
        const visible = permissions => filterSidebarMenus({ system: SIDEBAR_MENUS.system }, context, permissions)
        expect(firstAccessibleModuleRoute(visible(read).system)).toBe(path)
        expect(firstAccessibleModuleRoute(visible(executeOnly).system)).toBe('')
      }
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('labels the Catalog responsibility queue precisely in both languages', () => {
    expect(zhCn.console.menus.catalog.tasks).toBe('责任治理队列')
    expect(en.console.menus.catalog.tasks).toBe('Responsibility Governance Queue')
  })

  it('orders deployment management pages and preserves each existing platform permission', async () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', hostname: 'localhost', origin: 'http://localhost' } })
    try {
      const { SIDEBAR_MENUS } = await import('../src/config/portalConfig.js')
      const pages = [
        ['/system/host-nodes', 'platform.host_node.read'],
        ['/system/modules', 'platform.module.read'],
        ['/system/engine-deployments', 'platform.engine_deployment.read'],
        ['/system/format-plugins', 'system.format_release.update'],
      ]
      const group = (context, permissions) => filterSidebarMenus({ system: SIDEBAR_MENUS.system }, context, permissions)
        .system.items.find(item => item.index === 'system-deployment-management')
      const allPermissions = pages.map(([, permission]) => permission)
      expect(group('platform', allPermissions).children.map(item => item.index)).toEqual(pages.map(([path]) => path))
      for (const [path, permission] of pages) {
        expect(group('platform', [permission]).children.map(item => item.index)).toEqual([path])
      }
      expect(group('platform', [])).toBeUndefined()
      expect(group('tenant', allPermissions)).toBeUndefined()
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('requires every permission when an entry declares all mode', () => {
    const entry = { permissions: ['quality.plan.read', 'quality.issue.read', 'monitor.execution.read'], permissionMode: 'all' }
    for (const missing of entry.permissions) {
      expect(matchesNavigationAccess(entry, 'tenant', entry.permissions.filter(p => p !== missing))).toBe(false)
    }
    expect(matchesNavigationAccess(entry, 'tenant', entry.permissions)).toBe(true)
  })
  it('matches access rules by both AuthContext type and any granted permission', () => {
    const entry = menus.system.items[0].children[0]
    expect(matchesNavigationAccess(entry, 'platform', ['iam.user.read'])).toBe(true)
    expect(matchesNavigationAccess(entry, 'tenant', ['iam.user.read'])).toBe(false)
    expect(matchesNavigationAccess(entry, 'tenant', ['iam.tenant_membership.read'])).toBe(true)
  })

  it('recursively keeps only IAM categories with management permission', () => {
    const filtered = filterSidebarMenus(menus, 'platform', ['iam.user.read'])
    expect(filtered.system.items[0].children.map(item => item.index)).toEqual([
      '/system/iam/accounts'
    ])
  })

  it('removes a nested parent when none of its children are available', () => {
    const restricted = {
      system: {
        items: [{
          index: '/system/iam',
          children: [{
            index: '/system/iam/roles',
            access: [{ context: 'tenant', permissions: ['iam.tenant_role.read'] }]
          }]
        }]
      }
    }
    expect(filterSidebarMenus(restricted, 'platform', []).system.items).toEqual([])
  })

  it('chooses the same first visible page for module cards and module root addresses', async () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', hostname: 'localhost', origin: 'http://localhost' } })
    try {
      const { SIDEBAR_MENUS } = await import('../src/config/portalConfig.js')
      for (const [module, permissions, expected] of [
        ['transfer', ['transfer.task.create', 'meta.catalog.read'], '/transfer/tasks/create'],
        ['monitor', ['monitor.execution.read'], '/monitor/executions'],
        ['system', ['iam.tenant_role.read'], '/system/iam/roles'],
        ['agent', ['agent.session.read'], '/agent'],
        ['monitor', [], ''],
      ]) {
        const visible = filterSidebarMenus({ [module]: SIDEBAR_MENUS[module] }, 'tenant', permissions)[module]
        expect(firstAccessibleModuleRoute(visible), module).toBe(expected)
      }
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('keeps Console sidebars as unique page destinations without duplicate create actions', async () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', hostname: 'localhost', origin: 'http://localhost' } })
    try {
      const { SIDEBAR_MENUS } = await import('../src/config/portalConfig.js')
      for (const [module, menu] of Object.entries(SIDEBAR_MENUS)) {
        const items = menu.items?.flatMap(item => item.children || [item]) || [menu]
        const indexes = items.map(item => item.index)
        for (const context of ['platform', 'tenant']) {
          const placed = items.filter(item => !item.contexts?.length || item.contexts.includes(context))
          expect(new Set(placed.map(item => item.index)).size, `${module}/${context} has duplicate destinations`).toBe(placed.length)
          expect(new Set(placed.map(item => item.label)).size, `${module}/${context} has duplicate labels`).toBe(placed.length)
        }

        for (const item of items) {
          expect(consoleRouteAccess(item.index), item.index).toBeTruthy()
          if (!/\/(?:create|new|edit)(?:\/|$)/.test(item.index)) continue
          expect(item.fallbackFor, `${item.index} needs a parent page`).toBeTruthy()
          expect(indexes, `${item.index} needs a visible parent`).toContain(item.fallbackFor)
          const permissions = [item.index, item.fallbackFor]
            .flatMap(path => consoleRouteAccess(path) || [])
            .flatMap(rule => rule.permissions || [])
          const visible = filterSidebarMenus({ [module]: menu }, 'tenant', permissions)[module].items
          expect(visible.map(entry => entry.index)).not.toContain(item.index)
        }
      }
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

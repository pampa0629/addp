import { describe, expect, it, vi } from 'vitest'
import { createServer } from 'node:http'
import { readFileSync } from 'node:fs'
import ts from 'typescript'
import { buildDevelopTaskEditorLocation } from '../../../../develop/frontend/src/utils/developTaskRoute.js'
import { createMemoryHistory, createRouter } from 'vue-router'
import { waitForTransferTargetScan, login, browserAPIFromResponse, browserAPIFromNavigation, identity, isAnonymousRefreshConsoleError, matchesRedirectURL, isReadonlyTaskConfigCheckRequest } from '../../e2e/online/transfer-browser-support.js'

const base = 'http://addp.invalid'

const tenantIdentity = () => ({ principal: { id: '7', type: 'user' },
  context: { type: 'tenant', tenant_id: '2' },
  authorization: { role_assignments: [{ permissions: ['security.enrollment.read', 'meta.catalog.read'] }] } })
const browserResponse = authorization => ({ ok: () => true, request: () => ({ headers: () => ({ authorization }) }) })

async function withSessionAuthority(run) {
  const authority = { credential: 'Bearer before-navigation', payload: tenantIdentity(), requests: [] }
  const server = createServer((request, response) => {
    authority.requests.push({ method: request.method, path: request.url })
    response.setHeader('Content-Type', 'application/json')
    if (request.headers.authorization !== authority.credential) {
      response.writeHead(401)
      response.end(JSON.stringify({ error_code: 'authentication_required' }))
      return
    }
    response.end(JSON.stringify(authority.payload))
  })
  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', resolve)
  })
  try {
    await run(authority, `http://127.0.0.1:${server.address().port}`)
  } finally {
    server.closeAllConnections()
    await new Promise(resolve => server.close(resolve))
  }
}

describe('SQL target automatic scan', () => {
  const id = '64b6d4df-439f-4d73-9318-f6f94d45e13c'
  const execution = { execution_id: 'parent', metadata: { metadata_scan: { status: 'submitted', execution_id: id } } }
  const child = { execution_id: id, parent_execution_id: 'parent', module: 'meta', task_type: 'scan',
    source: 'transfer', status: 'success', scan_context: { engine_id: 3, scan_depth: 'deep' } }
  const response = data => ({ ok: () => true, json: async () => data })

  it('reads only the child submitted by this Transfer execution', async () => {
    const get = vi.fn().mockResolvedValueOnce(response({ status: 'running' })).mockResolvedValue(response(child))
    await waitForTransferTargetScan({ get }, execution, 3)
    expect(get.mock.calls).toEqual([[`/api/v1/meta/executions/${id}`], [`/api/v1/meta/executions/${id}`]])
  })

  it('rejects missing, failed or unrelated scans without submitting a manual scan', async () => {
    const get = vi.fn()
    await expect(waitForTransferTargetScan({ get }, {}, 3)).rejects.toThrow()
    expect(get).not.toHaveBeenCalled()
    for (const change of [{ status: 'failed' }, { parent_execution_id: 'other' }, { execution_id: 'other' },
      { source: 'manual' }, { scan_context: { engine_id: 4, scan_depth: 'deep' } },
      { scan_context: { engine_id: 3, scan_depth: 'basic' } }]) {
      get.mockResolvedValue(response({ ...child, ...change }))
      await expect(waitForTransferTargetScan({ get }, execution, 3)).rejects.toThrow()
    }
  })
})

describe('current browser session API binding', () => {
  it('rebinds generation, cache reload, next model and withdrawal to each real navigation response', async () => {
    await withSessionAuthority(async (authority, gateway) => {
      const expected = identity(tenantIdentity())
      let current
      let deliver
      const page = { waitForResponse: predicate => new Promise(resolve => {
        deliver = response => { expect(predicate(response)).toBe(true); resolve(response) }
      }) }
      try {
        for (const phase of ['ifc-generation', 'ifc-cache-reload', '3ds-generation', '3ds-cache-reload', 'withdrawn-ifc', 'withdrawn-3ds', 'spark-save', 'spark-workflow-batch', 'spark-query-batch', 'spark-detail-readback']) {
          const previous = current
          current = await browserAPIFromNavigation(page, gateway, expected, async () => {
            authority.credential = `Bearer current-${phase}`
            deliver(browserResponse(authority.credential))
          }, response => response.ok())
          expect((await current.get('/api/v1/system/auth/context')).status()).toBe(200)
          if (previous) {
            try {
              expect((await previous.get('/api/v1/system/auth/context')).status()).toBe(401)
            } finally { await previous.dispose() }
          }
        }
        expect(authority.requests.every(item => item.method === 'GET' && item.path === '/api/v1/system/auth/context')).toBe(true)
      } finally { await current?.dispose() }
    })
  })

  it('fails closed if navigation switches user or tenant, or rejects the current credential', async () => {
    for (const change of [
      authority => { authority.payload.principal.id = '8' },
      authority => { authority.payload.context.tenant_id = '3' },
      authority => { authority.credential = 'Bearer unrelated' }
    ]) {
      await withSessionAuthority(async (authority, gateway) => {
        let deliver
        const page = { waitForResponse: predicate => new Promise(resolve => {
          deliver = response => { expect(predicate(response)).toBe(true); resolve(response) }
        }) }
        await expect(browserAPIFromNavigation(page, gateway, identity(tenantIdentity()), async () => {
          change(authority)
          deliver(browserResponse('Bearer before-navigation'))
        }, response => response.ok())).rejects.toThrow()
        expect(authority.requests).toHaveLength(1)
      })
    }
  })

  it('rejects the pre-navigation credential and binds the actual new browser request', async () => {
    await withSessionAuthority(async (authority, gateway) => {
      const expected = identity(tenantIdentity())
      const previous = await browserAPIFromResponse(browserResponse(authority.credential), gateway, expected)
      authority.credential = 'Bearer after-navigation'
      try {
        expect((await previous.get('/api/v1/system/auth/context')).status()).toBe(401)
      } finally {
        await previous.dispose()
      }
      const current = await browserAPIFromResponse(browserResponse(authority.credential), gateway, expected)
      try {
        expect((await current.get('/api/v1/system/auth/context')).status()).toBe(200)
        expect(authority.requests.every(item => item.method === 'GET' && item.path === '/api/v1/system/auth/context')).toBe(true)
      } finally {
        await current.dispose()
      }
    })
  })

  it('refuses another user, tenant, context, principal type or permission set', async () => {
    for (const change of [
      payload => { payload.principal.id = '8' },
      payload => { payload.context.tenant_id = '3' },
      payload => { payload.context.type = 'platform' },
      payload => { payload.principal.type = 'service' },
      payload => { payload.authorization.role_assignments[0].permissions = ['security.enrollment.read'] }
    ]) {
      await withSessionAuthority(async (authority, gateway) => {
        change(authority.payload)
        await expect(browserAPIFromResponse(browserResponse(authority.credential), gateway, identity(tenantIdentity()))).rejects.toThrow()
        expect(authority.requests).toHaveLength(1)
      })
    }
  })

  it('does not substitute a fixture credential for a missing or rejected browser credential', async () => {
    await withSessionAuthority(async (authority, gateway) => {
      for (const value of [undefined, '', 'Basic unrelated']) {
        await expect(browserAPIFromResponse(browserResponse(value), gateway, identity(tenantIdentity()))).rejects.toThrow()
      }
      expect(authority.requests).toEqual([])
      await expect(browserAPIFromResponse(browserResponse('Bearer obsolete'), gateway, identity(tenantIdentity()))).rejects.toThrow(/401/)
      expect(authority.requests).toHaveLength(1)
    })
  })
})

describe('read-only task configuration check safety guard', () => {
  it('allows only real checks, session refresh and declared persisted facts', () => {
    for (const [method, path] of [
      ['POST', '/api/v1/transfer/task-config-checks'], ['POST', '/api/v1/system/refresh'],
      ['GET', '/api/v1/system/auth/context'], ['GET', '/api/v1/meta/engines'],
      ['GET', '/api/v1/meta/resource-tree/7/search'], ['GET', '/api/v1/meta/items/9/fields'],
      ['GET', '/api/v1/transfer/capabilities'], ['GET', '/api/v1/transfer/task-definitions'],
      ['GET', '/api/v1/transfer/task-definitions/8/executions']
    ]) expect(isReadonlyTaskConfigCheckRequest(method, path), `${method} ${path}`).toBe(true)
  })
  it('rejects task mutations, execution, scanning and business reads', () => {
    for (const [method, path] of [
      ['POST', '/api/v1/transfer/task-definitions'], ['PUT', '/api/v1/transfer/task-definitions/8'],
      ['DELETE', '/api/v1/transfer/task-definitions/8'], ['POST', '/api/v1/transfer/task-definitions/8/start'],
      ['POST', '/api/v1/meta/scan/run/manual'], ['POST', '/api/v1/develop/queries'],
      ['GET', '/api/v1/manager/preview'], ['GET', '/api/v1/manager/items/7/preview'],
      ['GET', '/api/v1/manager/data-items/7/content'], ['GET', '/api/v1/meta/items/7/rows'],
      ['GET', '/api/v1/transfer/task-config-checks'], ['POST', '/api/v1/meta/engines']
    ]) expect(isReadonlyTaskConfigCheckRequest(method, path), `${method} ${path}`).toBe(false)
  })
})

describe('Online login target route', () => {
  function sparkHostedCalls() {
    const file = ts.createSourceFile('spark-multicluster.spec.js', readFileSync(
      new URL('../../e2e/online/spark-multicluster.spec.js', import.meta.url), 'utf8'), ts.ScriptTarget.Latest, true, ts.ScriptKind.JS)
    const calls = []
    function visit(node) {
      if (ts.isCallExpression(node)) calls.push(node)
      ts.forEachChild(node, visit)
    }
    visit(file)
    return calls
  }

  it('Spark dual-cluster login requests the canonical workflow creation page', () => {
    const redirects = sparkHostedCalls().filter(node => ts.isIdentifier(node.expression) && node.expression.text === 'login')
      .map(node => {
        expect(node.arguments).toHaveLength(4)
        expect(ts.isStringLiteral(node.arguments[3])).toBe(true)
        return node.arguments[3].text
      })
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/workflow', component: {} }] })
    const canonical = `/develop${router.resolve(buildDevelopTaskEditorLocation('workflow')).fullPath}`
    expect(redirects).toEqual([canonical])
    expect(matchesRedirectURL(new URL(canonical, base), new URL(redirects[0], base))).toBe(true)
    expect(matchesRedirectURL(new URL(canonical, base), new URL('/develop/workflow', base))).toBe(false)
  })

  it('Spark dual-cluster reads bind verified browser requests instead of pinning a login credential', () => {
    const calls = sparkHostedCalls()
    expect(calls.filter(node => ts.isPropertyAccessExpression(node.expression) && node.expression.name.text === 'newContext')).toHaveLength(0)
    for (const helper of ['browserAPIFromNavigation', 'browserAPIFromResponse']) {
      expect(calls.some(node => ts.isIdentifier(node.expression) && node.expression.text === helper), helper).toBe(true)
    }
  })

  it('accepts the same full locator after Vue Router serializes its query', () => {
    const locator = 'addp://2/security_fixture/customers?item_id=7&fingerprint=abc'
    const expected = new URL(`/manager/data-explorer?locator=${encodeURIComponent(locator)}`, base)
    const router = createRouter({ history: createMemoryHistory(), routes: [
      { path: '/manager/data-explorer', name: 'DataExplorer', component: {} }
    ] })
    const actual = new URL(router.resolve({ name: 'DataExplorer', query: { locator } }).fullPath, base)
    expect(actual.search).not.toBe(expected.search)
    expect(actual.searchParams.get('locator')).toBe(locator)
    expect(matchesRedirectURL(actual, expected)).toBe(true)
  })

  it('accepts query order and encoding differences without dropping any parameter', () => {
    expect(matchesRedirectURL(new URL('/manager/data-explorer?q=a+b&locator=x', base),
      new URL('/manager/data-explorer?locator=x&q=a%20b', base))).toBe(true)
  })

  it('rejects another page, locator, missing or extra parameters and changed duplicate values', () => {
    const expected = new URL('/manager/data-explorer?locator=x&tag=a&tag=b', base)
    for (const path of [
      '/forbidden?locator=x&tag=a&tag=b',
      '/manager/data-explorer?locator=y&tag=a&tag=b',
      '/manager/data-explorer?tag=a&tag=b',
      '/manager/data-explorer?locator=x&tag=a&tag=b&extra=1',
      '/manager/data-explorer?locator=x&tag=b&tag=a'
    ]) expect(matchesRedirectURL(new URL(path, base), expected), path).toBe(false)
  })
})

describe('anonymous session refresh diagnostics', () => {
  const message = (path, text = 'Failed to load resource: the server responded with a status of 401 (Unauthorized)', type = 'error') => ({
    type: () => type, text: () => text, location: () => ({ url: path })
  })

  it('recognizes only the native refresh 401 before business starts', () => {
    const native = message(`${base}/api/v1/system/refresh`)
    expect(isAnonymousRefreshConsoleError(native, false)).toBe(true)
    expect(isAnonymousRefreshConsoleError(native, true)).toBe(false)
    for (const other of [
      message(`${base}/api/v1/system/auth/context`), message(''),
      message(`${base}/api/v1/system/refresh`, 'application failure'),
      message(`${base}/api/v1/system/refresh`, 'Failed to load resource: the server responded with a status of 500 (Internal Server Error)'),
      message(`${base}/api/v1/system/refresh`, native.text(), 'warning')
    ]) expect(isAnonymousRefreshConsoleError(other, false)).toBe(false)
  })
})


describe('Online login completes on the actual landing state', () => {
  function pageFixture(mode = 'direct') {
    const destination = '/monitor/executions?execution_id=current'
    let href = 'http://addp.invalid/login', listener, submitted = false, chosen = false, polls = 0
    const emit = () => listener({ url: () => 'http://addp.invalid/api/v1/system/auth/context',
      headers: () => ({ authorization: 'Bearer observed-browser-request' }) })
    const absentContextWait = vi.fn(() => Promise.reject(new Error('absent context must not be awaited')))
    const choose = vi.fn(async () => { chosen = true; href = new URL(destination, base).href; emit() })
    const context = { waitFor: absentContextWait,
      isVisible: async () => submitted && mode === 'context' && ++polls >= 2 && !chosen,
      locator: () => ({ click: choose }) }
    const page = { on: (_event, callback) => { listener = callback }, url: () => href,
      goto: async path => { href = new URL(path, base).href },
      locator: selector => {
        if (selector === '.auth-login-contexts') return context
        if (selector.includes('one-time-code')) return { isVisible: async () => mode === 'mfa' }
        return { fill: async () => {}, click: async () => {
          submitted = true
          if (mode === 'direct') { href = new URL(destination, base).href; emit() }
        } }
      },
      waitForURL: async predicate => { expect(predicate(new URL(href))).toBe(true) } }
    return { page, destination, absentContextWait, choose }
  }
  it('returns after the exact redirect without a five-second absent-context wait', async () => {
    const fixture = pageFixture()
    expect(await login(fixture.page, 'ordinary', 'not-a-real-password', fixture.destination)).toBe('observed-browser-request')
    expect(fixture.absentContextWait).not.toHaveBeenCalled()
    expect(fixture.choose).not.toHaveBeenCalled()
  })
  it('waits for and selects a delayed real tenant-context step', async () => {
    const fixture = pageFixture('context')
    expect(await login(fixture.page, 'ordinary', 'not-a-real-password', fixture.destination)).toBe('observed-browser-request')
    expect(fixture.choose).toHaveBeenCalledTimes(1)
    expect(fixture.absentContextWait).not.toHaveBeenCalled()
  })
  it('continues to reject an MFA requirement without bypassing it', async () => {
    const fixture = pageFixture('mfa')
    await expect(login(fixture.page, 'ordinary', 'not-a-real-password', fixture.destination)).rejects.toThrow('must not require MFA')
    expect(fixture.choose).not.toHaveBeenCalled()
  })
})

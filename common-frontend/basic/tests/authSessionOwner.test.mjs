import assert from 'node:assert/strict'
import test from 'node:test'

import { clearRuntimeAccessToken, createBrowserAuthSession } from '../src/auth/authSession.js'

function installBrowser(location) {
  const browserWindow = new EventTarget()
  browserWindow.self = browserWindow
  browserWindow.top = browserWindow
  browserWindow.location = location
  const previous = new Map()
  for (const [key, value] of Object.entries({ window: browserWindow, document: {}, BroadcastChannel: undefined })) {
    previous.set(key, Object.getOwnPropertyDescriptor(globalThis, key))
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
  }
  return () => {
    for (const [key, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor)
      else delete globalThis[key]
    }
    clearRuntimeAccessToken()
  }
}

test('standalone module sessions redirect to Console before touching the refresh cookie', async () => {
  const navigations = []
  const restore = installBrowser({
    origin: 'http://localhost:5174',
    href: 'http://localhost:5174/engines?tab=details#overview',
    search: '?tab=details',
    hash: '#overview',
    replace(url) { navigations.push(url) }
  })
  let refreshes = 0
  const session = createBrowserAuthSession({
    consoleOrigin: 'http://localhost:5170',
    moduleName: 'manager',
    refresh: async () => {
      refreshes++
      return { access_token: 'must-not-refresh', expires_in: 900 }
    }
  })

  await assert.rejects(session.initialize(), error => error.code === 'auth_console_owner_redirect')
  assert.deepEqual(navigations, ['http://localhost:5170/module-ui/manager/engines?tab=details#overview'])
  assert.equal(refreshes, 0)
  session.dispose()
  restore()
})

test('the Console owner and explicitly isolated standalone fixtures retain local session behavior', async t => {
  const restore = installBrowser({
    origin: 'http://localhost:5170',
    href: 'http://localhost:5170/',
    search: '',
    hash: '',
    replace() { throw new Error('unexpected redirect') }
  })
  let refreshes = 0
  const session = createBrowserAuthSession({
    consoleOrigin: 'http://localhost:5170',
    moduleName: 'console',
    refresh: async () => {
      refreshes++
      return { access_token: 'console-token', expires_in: 900 }
    }
  })
  t.after(() => { session.dispose(); restore() })
  assert.equal(await session.initialize(), 'console-token')
  assert.equal(refreshes, 1)

  clearRuntimeAccessToken()
  const standalone = createBrowserAuthSession({
    consoleOrigin: 'http://localhost:5170',
    moduleName: 'manager',
    allowStandalone: true,
    refresh: async () => ({ access_token: 'fixture-token', expires_in: 900 })
  })
  t.after(() => standalone.dispose())
  assert.equal(await standalone.initialize(), 'fixture-token')
})

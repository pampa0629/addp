import assert from 'node:assert/strict'
import { test } from 'node:test'
async function isolatedSession(t) {
  const browserWindow = new EventTarget(); browserWindow.self = browserWindow; browserWindow.top = browserWindow
  class Channel { addEventListener() {} postMessage() {} close() {} }
  const globals = { window: browserWindow, document: {}, BroadcastChannel: Channel, navigator: { locks: { request(_n, _o, callback) { return callback() } } } }
  const descriptors = new Map(Object.keys(globals).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)]))
  for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
  const module = await import(`../src/auth/authSession.js?timing=${Date.now()}-${Math.random()}`)
  const session = module.createBrowserAuthSession({ refresh: async () => ({ access_token: 'server-token', expires_in: 900 }) })
  t.after(() => { session.dispose(); for (const [key, descriptor] of descriptors) { if (descriptor) Object.defineProperty(globalThis, key, descriptor); else delete globalThis[key] } })
  return session
}
test('initialization without a peer uses a bounded single wait before refresh', async t => { const session = await isolatedSession(t); const started = performance.now(); assert.equal(await session.initialize(), 'server-token'); assert.ok(performance.now() - started < 340) })
test('forced refresh without a rotated peer uses a bounded single wait before refresh', async t => { const session = await isolatedSession(t); session.acceptToken('old-token', 900); const started = performance.now(); assert.equal(await session.refreshAccessToken({ force: true }), 'server-token'); assert.ok(performance.now() - started < 290) })

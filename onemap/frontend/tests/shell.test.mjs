import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'

test('onemap uses the formal module entry and controlled 2D shell', async () => {
  const vite = await readFile(new URL('../vite.config.js', import.meta.url), 'utf8')
  const view = await readFile(new URL('../src/views/MapShell.vue', import.meta.url), 'utf8')
  const messages = await readFile(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8')
  assert.match(vite, /withModuleFrontend\('onemap'/)
  const adapter = await readFile(new URL('../src/map/serviceAdapter.js', import.meta.url), 'utf8')
  const services = await readFile(new URL('../src/api/services.js', import.meta.url), 'utf8')
  assert.match(view, /MapWorkspace/)
  assert.match(view, /listConsumerServices/)
  assert.match(services, /consumer\/services/)
  assert.match(adapter, /map_service_descriptor_unavailable/)
  assert.match(messages, /二维地图工作区/)
})

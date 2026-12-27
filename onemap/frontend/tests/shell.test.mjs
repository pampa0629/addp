import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'

test('onemap uses the formal module entry and placeholder shell', async () => {
  const vite = await readFile(new URL('../vite.config.js', import.meta.url), 'utf8')
  const view = await readFile(new URL('../src/views/MapShell.vue', import.meta.url), 'utf8')
  const messages = await readFile(new URL('../src/i18n/zh-cn.json', import.meta.url), 'utf8')
  assert.match(vite, /withModuleFrontend\('onemap'/)
  assert.match(view, /onemap\.placeholder/)
  assert.match(messages, /地图工作区/)
})

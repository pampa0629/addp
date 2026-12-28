import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const readSource = path => readFileSync(new URL(`../src/${path}`, import.meta.url), 'utf8')

test('Portal home links to the standalone OneMap module', () => {
  const home = readSource('views/Home.vue')
  const zhCn = JSON.parse(readSource('i18n/zh-cn.json')).portal.home
  const en = JSON.parse(readSource('i18n/en.json')).portal.home

  assert.match(home, /href="\/module-ui\/onemap\/"/)
  assert.match(home, /onemapEntryTitle/)
  assert.equal(zhCn.openOnemap, '打开一张图')
  assert.equal(en.openOnemap, 'Open OneMap')
})

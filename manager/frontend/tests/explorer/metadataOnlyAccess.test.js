import { describe, expect, it } from 'vitest'
import zhCnMessages from '../../src/i18n/zh-cn.json'
import enMessages from '../../src/i18n/en.json'

describe('metadata-only preview guidance', () => {
  it('explains that directory navigation does not grant file content access', () => {
    const descriptions = [
      zhCnMessages.manager.explorer.metadataOnlyDescription,
      enMessages.manager.explorer.metadataOnlyDescription
    ]
    for (const description of descriptions) {
      expect(description).toMatch(/directory navigation|目录导航/)
      expect(description).toMatch(/metadata|元数据/)
      expect(description).toMatch(/exact read grant|精确读取授权/)
    }
  })
})

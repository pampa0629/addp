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
      expect(description).toMatch(/metadata viewing|元数据查看/)
      expect(description).toMatch(/directory grant|目录授权/)
      expect(description).toMatch(/exact read grant|精确读取授权/)
    }
  })
})

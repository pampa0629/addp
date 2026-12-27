import { describe, expect, it } from 'vitest'
import { uploadedLocatorsVisible } from '../../src/utils/uploadVisibility'

describe('uploadedLocatorsVisible', () => {
  it('accepts every uploaded locator returned by the refreshed node', () => {
    const children = [
      { locator: 'addp://engine/39/path/addp-demo/knowledge/a.pdf?type=object&item_id=1' },
      { locator: 'addp://engine/39/path/addp-demo/knowledge/b.pdf?type=object&item_id=2' }
    ]
    expect(uploadedLocatorsVisible(children, [children[0].locator, children[1].locator])).toBe(true)
  })

  it('does not treat a successful write as visible when the catalog is stale', () => {
    const uploaded = 'addp://engine/39/path/addp-demo/knowledge/new.pdf?type=object&item_id=3'
    expect(uploadedLocatorsVisible([{ locator: 'old' }], [uploaded])).toBe(false)
  })

  it('matches the uploaded locator after the catalog adds its item id', () => {
    const uploaded = 'addp://engine/39/path/addp-demo/knowledge/new.pdf?type=object'
    const catalog = 'addp://engine/39/path/addp-demo/knowledge/new.pdf?type=object&item_id=3'
    expect(uploadedLocatorsVisible([{ locator: catalog }], [uploaded])).toBe(true)
  })

  it('accepts an upload response without file locators', () => {
    expect(uploadedLocatorsVisible([], [])).toBe(true)
  })
})

import { describe, expect, it, vi } from 'vitest'
import { resolveLocatorIdentity } from '../../src/utils/dataExplorerLocator'

describe('resolveLocatorIdentity', () => {
  it('adds the Meta item identity to a path-only business locator', async () => {
    const lookup = vi.fn().mockResolvedValue({ id: 49910, engine_id: 14, item_type: 'file' })
    const locator = 'addp://engine/14/path/exports/kowloon-20261217/09-facade-20261229-exec1.glb?type=file'

    await expect(resolveLocatorIdentity(locator, lookup)).resolves.toBe(
      'addp://engine/14/path/exports/kowloon-20261217/09-facade-20261229-exec1.glb?type=file&item_id=49910'
    )
    expect(lookup).toHaveBeenCalledWith('/api/v1/meta', {
      engine_id: 14,
      catalog_path: 'exports/kowloon-20261217/09-facade-20261229-exec1.glb'
    })
  })

  it('keeps an already identified locator unchanged', async () => {
    const lookup = vi.fn()
    const locator = 'addp://engine/14/path/exports/result.glb?type=file&item_id=49910'

    await expect(resolveLocatorIdentity(locator, lookup)).resolves.toBe(locator)
    expect(lookup).not.toHaveBeenCalled()
  })

  it('fails closed when the visible Meta item does not match the locator type', async () => {
    const lookup = vi.fn().mockResolvedValue({ id: 49910, engine_id: 14, item_type: 'directory' })
    const locator = 'addp://engine/14/path/exports/result.glb?type=file'

    await expect(resolveLocatorIdentity(locator, lookup)).resolves.toBe(locator)
  })
})

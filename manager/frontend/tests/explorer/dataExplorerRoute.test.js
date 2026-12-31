import { describe, expect, it } from 'vitest'

import {
  buildCatalogEntryConsoleRoute,
  buildDataExplorerQuery,
  normalizeDataExplorerTab,
  resolveDataExplorerRouteState
} from '../../src/utils/dataExplorerRoute'

describe('dataExplorerRoute', () => {
  const locator = 'addp://engine/11/path/public/farmland?type=table&item_id=88'

  it('keeps only supported item tabs', () => {
    expect(normalizeDataExplorerTab('profile')).toBe('profile')
    expect(normalizeDataExplorerTab('ATTRIBUTES')).toBe('attributes')
    expect(normalizeDataExplorerTab('unknown')).toBe('preview')
  })

  it('omits the default preview tab from route query', () => {
    expect(buildDataExplorerQuery(locator, 'preview')).toEqual({
      locator,
      tab: undefined
    })
  })

  it('preserves the explicit embedded preview mode for a direct result link', () => {
    expect(buildDataExplorerQuery(locator, 'preview', 'embedded')).toEqual({
      locator,
      tab: undefined,
      preview: 'embedded'
    })
    expect(resolveDataExplorerRouteState({ locator, preview: 'embedded' })).toMatchObject({
      locator,
      preview: 'embedded',
      query: { locator, preview: 'embedded' }
    })
  })

  it('drops unsupported embedded preview modes', () => {
    expect(resolveDataExplorerRouteState({ locator, preview: 'download' })).toMatchObject({
      locator,
      query: { locator },
      changed: true
    })
  })

  it('builds a Console-owned CatalogEntry route for cross-module navigation', () => {
    expect(buildCatalogEntryConsoleRoute(' 30b94349-9434-407d-8577-b3f1472cd7ea ')).toBe(
      '/catalog/entries/30b94349-9434-407d-8577-b3f1472cd7ea'
    )
    expect(buildCatalogEntryConsoleRoute('')).toBe('/catalog/entries')
  })

  it('does not retain a tab without a selected resource', () => {
    expect(buildDataExplorerQuery('', 'attributes')).toEqual({
      locator: undefined,
      tab: undefined
    })
  })

  it('canonicalizes the full recoverable query', () => {
    expect(resolveDataExplorerRouteState({
      locator: ` ${locator} `,
      tab: ['ATTRIBUTES', 'profile'],
      legacy: 'old'
    })).toEqual({
      locator,
      tab: 'attributes',
      query: { locator, tab: 'attributes' },
      changed: true
    })
  })

  it('repairs a nested locator identity split by the outer query parser', () => {
    const nested = 'addp://engine/14/path/format-samples/netcdf/nc4-int64.nc?type=file'
    expect(resolveDataExplorerRouteState({ locator: nested, item_id: '44752' }).locator)
      .toBe(`${nested}&item_id=44752`)
  })

  it('removes a tab and unknown query when no resource is selected', () => {
    expect(resolveDataExplorerRouteState({ tab: 'profile', legacy: 'old' })).toEqual({
      locator: '',
      tab: 'preview',
      query: {},
      changed: true
    })
  })
})

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const repositoryRoot = new URL('../../../', import.meta.url)
const read = path => readFileSync(new URL(path, repositoryRoot), 'utf8')

const moduleManifest = JSON.parse(read('console/frontend/src/config/module-manifest.json'))
const consoleRoutes = moduleManifest.frontends
  .filter(entry => entry.console_key && entry.url_segment)
  .map(entry => ({
    publicModule: entry.console_key,
    frontend: entry.key,
    urlSegment: entry.url_segment,
  }))

describe('Console public routes and iframe entry ownership', () => {
  const consoleConfig = read('console/frontend/src/config/portalConfig.js')
  const nginx = read('nginx/nginx.conf')

  it('uses a trailing slash for module roots so they match Nginx locations', () => {
    expect(consoleConfig).toContain('`${window.location.origin}/module-ui/${module}/`')
    expect(consoleConfig).toContain('moduleManifest.frontends')
    expect(consoleConfig).toContain(".map(entry => [entry.console_key, _url(entry.url_segment)])")
  })

  for (const { publicModule, frontend, urlSegment } of consoleRoutes) {
    it(`${publicModule} uses the same private entry in Console, Vite and Nginx`, () => {
      const vite = read(`${frontend}/frontend/vite.config.js`)
      const router = read(`${frontend}/frontend/src/router/index.js`)
      const manifestEntry = moduleManifest.frontends.find(entry => entry.key === frontend)
      expect(manifestEntry).toMatchObject({
        console_key: publicModule,
        url_segment: urlSegment,
      })
      expect(vite).toContain(`withModuleFrontend('${frontend}',`)
      expect(nginx).toContain(`location /module-ui/${urlSegment}/ {`)
      expect(nginx).not.toContain(`location /${urlSegment}/ {`)
      expect(router).toContain('import.meta.env.BASE_URL')
    })
  }

  it('keeps the independent Portal and data application routes', () => {
    expect(nginx).toContain('location /portal/ {')
    expect(nginx).toContain('location /data-apps/ {')
    expect(nginx).not.toContain('location = /agent {')
  })

  it('proxies the Workbench runtime and its Vite resources without taking Console public routes', () => {
    const vite = read('console/frontend/vite.config.js')
    expect(consoleRoutes).toContainEqual({ publicModule: 'workbench', frontend: 'workbench', urlSegment: 'workbench' })
    expect(vite).toContain('...createModuleFrontendProxies()')
    expect(vite).not.toContain("'/workbench': {")
  })

  it('preserves the existing direct Swagger document routes', () => {
    expect(nginx).toContain('location = /ontology/swagger/doc.json {')
    expect(nginx).toContain('location = /catalog/swagger/doc.json {')
  })
})

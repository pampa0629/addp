import { defineConfig } from '@playwright/test'
import { createHash, X509Certificate } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { resolve } from 'node:path'

const artifactDir = process.env.ADDP_ONLINE_ARTIFACT_DIR || resolve(tmpdir(), 'addp-online-browser')

const chromiumArgs = ['--use-gl=angle', '--use-angle=swiftshader-webgl', '--enable-unsafe-swiftshader']
// Node's extra CA applies to API requests. Chromium also needs the disposable tile certificate.
if (process.env.ADDP_ONLINE_PMTILES_CASE && process.env.NODE_EXTRA_CA_CERTS) {
  const certificate = new X509Certificate(readFileSync(process.env.NODE_EXTRA_CA_CERTS))
  const key = certificate.publicKey.export({ type: 'spki', format: 'der' })
  const fingerprint = createHash('sha256').update(key).digest('base64')
  chromiumArgs.push(`--ignore-certificate-errors-spki-list=${fingerprint}`)
}

export default defineConfig({
  testDir: './e2e/online',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: 'line',
  outputDir: resolve(artifactDir, 'playwright'),
  timeout: 180_000,
  expect: { timeout: 45_000 },
  use: {
    baseURL: process.env.CONSOLE_URL || 'http://127.0.0.1:5170',
    headless: true,
    launchOptions: {
      args: chromiumArgs
    },
    screenshot: 'only-on-failure',
    trace: 'off',
    viewport: { width: 1440, height: 900 }
  }
})

import { expect, it, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { embeddedGLB, fetchOfflineModel } from '@/utils/offlineModel'
vi.mock('@addp/common-frontend', () => ({ saveBlobDownload: vi.fn() }))

const source = readFileSync(new URL('../../../../business/fixtures/manager/addp_online_model_fixture.glb', import.meta.url))
const wrap = bytes => 'ADDP &nbsp; / &nbsp; MODEL3D<script type="application/octet-stream" id="model">' +
  bytes.toString('base64') + '</script>'

it('extracts exact binary bytes and rejects malformed or ambiguous attachments', () => {
  expect(Buffer.from(embeddedGLB(wrap(source)))).toEqual(source)
  for (const input of ['<script>alert(1)</script>', wrap(source) + wrap(source), wrap(source.subarray(1)), wrap(source.subarray(0, -4))]) {
    expect(() => embeddedGLB(input)).toThrow()
  }
})

it('rejects external dependencies and unsupported extensions even in valid chunk frames', () => {
  const end = 20 + source.readUInt32LE(12)
  for (const extra of [{ images: [{ uri: 'https://example.com/file' }] }, { extensionsUsed: ['EXT_unknown'] },
    { buffers: [{ byteLength: source.readUInt32LE(end), uri: 'blob:other' }] }]) {
    const json = JSON.stringify({ ...JSON.parse(source.subarray(20, end).toString()), ...extra })
    const block = Buffer.from(json + ' '.repeat((4 - Buffer.byteLength(json) % 4) % 4))
    const glb = Buffer.concat([source.subarray(0, 20), block, source.subarray(end)])
    glb.writeUInt32LE(glb.length, 8)
    glb.writeUInt32LE(block.length, 12)
    expect(() => embeddedGLB(wrap(glb))).toThrow()
  }
})

it('must use a current authorized attachment, with a bounded body', async () => {
  const url = '/api/v1/manager/downloads/file?locator=city'
  const options = { origin: 'https://addp.example' }
  const denied = vi.fn(async () => new Response('', { status: 403 }))
  await expect(fetchOfflineModel(url, denied, options)).rejects.toMatchObject({ status: 403 })
  for (const headers of [{ 'Content-Disposition': 'inline' },
    { 'Content-Disposition': 'attachment; filename=city.html', 'Content-Length': String(90 * 1024 * 1024) }]) {
    await expect(fetchOfflineModel(url, async () => new Response(wrap(source), { headers }), options)).rejects.toThrow()
  }
})

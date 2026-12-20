import { fetchStorageAttachment } from './storageSource'

const modelTag = '<script type="application/octet-stream" id="model">'
const maxModel = 64 * 1024 * 1024
const maxPage = 88 * 1024 * 1024
const extensions = new Set(['KHR_materials_clearcoat', 'KHR_materials_unlit', 'KHR_texture_transform'])

// Treat the attachment as untrusted text. Never construct a document or load
// scripts from it. The marker identifies a layout, not a trusted publisher.
export function embeddedGLB(text) {
  const start = text.indexOf(modelTag)
  const offset = start + modelTag.length
  const end = text.indexOf('</script>', offset)
  if (start < 0 || end <= offset || end - offset > 4 * Math.ceil(maxModel / 3) ||
      text.indexOf(modelTag, offset) !== -1 ||
      !text.slice(0, start).includes('ADDP &nbsp; / &nbsp; MODEL3D')) throw new Error()
  const encoded = text.slice(offset, end)
  if (encoded.length % 4 || /[^A-Za-z0-9+/=]/.test(encoded)) throw new Error()
  const raw = atob(encoded)
  if (raw.length < 32 || raw.length > maxModel) throw new Error()
  const bytes = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i)
  const view = new DataView(bytes.buffer)
  const read = i => view.getUint32(i, true)
  const bin = 20 + read(12)
  if (read(0) !== 0x46546c67 || read(4) !== 2 || read(8) !== bytes.length ||
      read(16) !== 0x4e4f534a || bin % 4 || bin + 8 > bytes.length ||
      read(bin + 4) !== 0x004e4942 || read(bin) % 4 || bin + 8 + read(bin) !== bytes.length) throw new Error()
  const json = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes.subarray(20, bin)))
  const size = json.buffers?.[0]?.byteLength
  if (json.asset?.version !== '2.0' || !json.meshes?.length ||
      !Array.isArray(json.buffers) || json.buffers.length !== 1 || 'uri' in json.buffers[0] ||
      !Number.isSafeInteger(size) || size <= 0 || Math.ceil(size / 4) * 4 !== read(bin) ||
      [...(json.extensionsUsed || []), ...(json.extensionsRequired || [])].some(key => !extensions.has(key)) ||
      (json.images || []).some(image => 'uri' in image || !Number.isInteger(image.bufferView) ||
        !['image/png', 'image/jpeg'].includes(image.mimeType))) throw new Error()
  return bytes.buffer
}

export async function fetchOfflineModel(url, authenticatedFetch, options) {
  const { response, fileName } = await fetchStorageAttachment(url, authenticatedFetch, options)
  const reader = response.body.getReader()
  const chunks = []
  let total = 0
  try {
    if (!/\.html$/i.test(fileName) || Number(response.headers.get('Content-Length')) > maxPage) throw new Error()
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      total += value.byteLength
      if (total > maxPage) throw new Error()
      chunks.push(value)
    }
  } finally {
    await reader.cancel()
  }
  const text = await new Blob(chunks).text()
  options.signal?.throwIfAborted()
  return embeddedGLB(text)
}

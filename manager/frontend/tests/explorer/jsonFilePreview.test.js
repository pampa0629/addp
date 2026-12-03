import { describe, expect, it } from 'vitest'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'
import JsonPreview from '@common-ui/components/previews/JsonPreview.vue'

function render(content) {
  return renderToString(createSSRApp({
    render: () => h(JsonPreview, { data: { object: { content } } })
  }))
}

describe('JSON document preview', () => {
  it('preserves adjacent 38-digit integers in the source text', async () => {
    const text = '[99999999999999999999999999999999999998,99999999999999999999999999999999999999,null]'
    const html = await render({ text, json: JSON.parse(text) })
    expect(html).toContain(text)
  })

  it.each([false, 0])('renders a structured scalar without source text: %s', async value => {
    expect(await render({ json: value })).toContain('>' + String(value) + '</pre>')
  })
})

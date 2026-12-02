// Read the compositor output. The source WebGL buffer may be discarded after drawing.
export async function gribScreenshotColors(page, canvas, swatches) {
  const colors = await swatches.evaluateAll(elements => elements.map(element => getComputedStyle(element).backgroundColor))
  const png = (await canvas.screenshot()).toString('base64')
  return page.evaluate(async ({ png, colors }) => {
    const image = new Image()
    image.src = 'data:image/png;base64,' + png
    await image.decode()
    const copy = document.createElement('canvas')
    copy.width = image.width
    copy.height = image.height
    const context = copy.getContext('2d')
    context.drawImage(image, 0, 0)
    const rgba = context.getImageData(0, 0, copy.width, copy.height).data
    const palette = colors.map(color => color.match(/\d+/g).slice(0, 3).map(Number))
    const counts = palette.map(() => 0)
    for (let offset = 0; offset < rgba.length; offset += 4) {
      const bin = palette.findIndex(rgb => rgb.every((value, channel) => Math.abs(value - rgba[offset + channel]) <= 2))
      if (bin >= 0) counts[bin]++
    }
    return { counts, total: copy.width * copy.height }
  }, { png, colors })
}

// Read inside the draw callback so the layer retains its alpha channel.
export function gribLayerPixels(preview, coordinates, projection) {
  return preview.evaluate((element, { coordinates, projection }) => {
    const map = element.__vueParentComponent.setupState.map
    const layer = map?.getLayers().getArray().at(-1)
    if (layer?.getSource()?.getState() !== 'ready') return null
    if (projection) {
      const viewProjection = map.getView().getProjection()
      if (viewProjection.getCode() !== projection || viewProjection.getUnits() !== 'm' || layer.getSource().getWrapX()) return null
    }
    return new Promise(resolve => {
      layer.once('postrender', event => {
        const gl = event.context
        const [width, height] = map.getSize()
        resolve(coordinates.map(coordinate => {
          const [x, y] = map.getPixelFromCoordinate(coordinate)
          if (!(x >= 0 && x < width && y >= 0 && y < height)) return null
          const pixel = new Uint8Array(4)
          gl.readPixels(Math.floor(x * gl.drawingBufferWidth / width),
            gl.drawingBufferHeight - 1 - Math.floor(y * gl.drawingBufferHeight / height),
            1, 1, gl.RGBA, gl.UNSIGNED_BYTE, pixel)
          return [...pixel]
        }))
      })
      map.renderSync()
    })
  }, { coordinates, projection })
}

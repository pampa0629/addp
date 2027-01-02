import { onMounted, onBeforeUnmount } from 'vue'
import { Matrix4, OrthographicCamera, Vector3 } from 'three'
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js'

// The viewport owns one camera. Both the tower and the route render without WebGL.
export function useGIMProjection(surface, box, draw, direction = new Vector3(0.52, -1, 0.12)) {
  const camera = new OrthographicCamera()
  const projection = new Matrix4()
  let width, height
  let controls, observer, frame
  function schedule() {
    if (frame) return
    frame = requestAnimationFrame(() => {
      frame = 0
      const { clientWidth: w, clientHeight: h } = surface.value
      if (!w || !h) return
      camera.updateMatrixWorld()
      projection.multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse)
      const screen = point => {
        point.applyMatrix4(projection)
        return point.set((1 + point.x) * w / 2, (1 - point.y) * h / 2, point.z)
      }
      draw(screen, camera)
    })
  }
  function fit(bounds) {
    const center = bounds.getCenter(new Vector3())
    const size = bounds.getSize(new Vector3())
    const span = Math.max(size.length(), 1)
    camera.zoom = 1
    camera.up.set(0, 0, 1)
    camera.position.copy(center).addScaledVector(direction.clone().normalize(), 2 * span)
    camera.far = 6 * span
    controls ??= new OrbitControls(camera, surface.value)
    controls.target.copy(center)
    controls.minZoom = 0.5
    controls.maxZoom = 32
    controls.update()
    controls.saveState()
    // Fit to the initial camera axes, including long narrow corridors.
    const right = new Vector3().crossVectors(camera.up, direction).normalize()
    const up = new Vector3().crossVectors(direction, right).normalize()
    width = size.dot(new Vector3(Math.abs(right.x), Math.abs(right.y), 0))
    height = size.dot(new Vector3(Math.abs(up.x), Math.abs(up.y), Math.abs(up.z)))
    resize()
  }
  function resize() {
    const { clientWidth: w, clientHeight: h } = surface.value
    if (!w || !h) return
    const scale = Math.max(width / Math.max(w - 80, w * 0.65), height / Math.max(h - 70, h * 0.7), 1e-6) / 2
    camera.right = w * scale
    camera.left = -camera.right
    camera.top = h * scale
    camera.bottom = -camera.top
    camera.updateProjectionMatrix()
    schedule()
  }
  onMounted(() => {
    fit(box)
    controls.addEventListener('change', schedule)
    observer = new ResizeObserver(resize)
    observer.observe(surface.value)
  })
  onBeforeUnmount(() => {
    observer?.disconnect()
    controls?.removeEventListener('change', schedule)
    controls?.dispose()
    cancelAnimationFrame(frame)
  })
  return { reset: () => controls.reset(), schedule, fit }
}

export function projectMembers(data, screen, offset = null, scale = 1) {
  const point = new Vector3()
  const commands = []
  for (let i = 0; i < data.length; i += 3) {
    point.fromArray(data, i).multiplyScalar(scale)
    if (offset) point.add(offset)
    screen(point)
    commands.push(i % 6 ? 'L' : 'M', point.x.toFixed(2), ' ', point.y.toFixed(2))
  }
  return commands.join('')
}

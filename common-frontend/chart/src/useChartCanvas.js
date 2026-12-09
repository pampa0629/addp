import { nextTick, onBeforeUnmount, onMounted } from 'vue'
import { init } from 'echarts/core'

function hasRenderableSize(target) {
  return target && target.clientWidth > 0 && target.clientHeight > 0
}

function chartTheme(target) {
  const style = getComputedStyle(target)
  const color = name => style.getPropertyValue(name).trim()
  return {
    selectionColor: color('--el-color-warning'),
    textColor: color('--addp-text-primary'),
    secondaryTextColor: color('--addp-text-secondary'),
    backgroundColor: color('--addp-bg-primary'),
    borderColor: color('--addp-border-color'),
    splitLineColor: color('--addp-border-color-light'),
  }
}

export function useChartCanvas(element, { prepare, setup, renderer = 'canvas' }) {
  let chart = null
  let resizeObserver
  let themeObserver
  let mounted = false

  async function refresh() {
    await nextTick()
    if (!mounted) return
    const apply = prepare()
    if (!apply) {
      chart?.clear()
      return
    }
    if (!hasRenderableSize(element.value)) return
    if (!chart) {
      chart = init(element.value, null, { renderer })
      setup?.(chart)
    }
    apply(chart, chartTheme(element.value))
  }

  onMounted(() => {
    mounted = true
    themeObserver = new MutationObserver(refresh)
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'style'] })
    resizeObserver = new ResizeObserver(() => {
      if (!hasRenderableSize(element.value)) return
      if (chart) chart.resize()
      else refresh()
    })
    resizeObserver.observe(element.value)
    refresh()
  })
  onBeforeUnmount(() => {
    mounted = false
    themeObserver?.disconnect()
    resizeObserver?.disconnect()
    chart?.dispose()
    chart = null
  })
  return refresh
}

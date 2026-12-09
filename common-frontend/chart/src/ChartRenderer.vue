<template>
  <div ref="element" class="chart-renderer" />
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { use } from 'echarts/core'
import { BarChart, LineChart, PieChart } from 'echarts/charts'
import { DataZoomComponent, GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { useChartCanvas } from './useChartCanvas.js'
import { buildChartOption, resultSelectionFromChartEvent, validateChartResult } from './chartResult.mjs'

use([BarChart, LineChart, PieChart, DataZoomComponent, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

const props = defineProps({
  rows: { type: Array, default: () => [] },
  config: { type: Object, required: true },
  hasMore: { type: Boolean, default: false },
  valueAxes: { type: Array, default: () => [] },
  maxRows: { type: Number, default: undefined },
  showValueLabels: { type: Boolean, default: true },
  zoomable: { type: Boolean, default: false },
  initialZoom: { type: Object, default: null }
})
const emit = defineEmits(['invalid', 'result-select', 'zoom-change'])
const { locale } = useI18n()
const element = ref(null)
const refresh = useChartCanvas(element, {
  prepare() {
    const validation = validateChartResult(props.rows, props.config, props.hasMore, props.valueAxes, props.maxRows)
    if (!validation.valid) {
      emit('invalid', validation.reason)
      return null
    }
    return (chart, theme) => {
      const zoom = props.zoomable ? chart.getOption()?.dataZoom?.[0] || props.initialZoom : null
      chart.setOption(buildChartOption(props.rows, props.config, locale.value, {
        ...theme, valueAxes: props.valueAxes, showValueLabels: props.showValueLabels,
        zoomable: props.zoomable, zoomStart: zoom?.start, zoomEnd: zoom?.end,
      }), true)
    }
  },
  setup(chart) {
    chart.on('datazoom', () => {
      const zoom = chart.getOption()?.dataZoom?.[0]
      if (props.zoomable && zoom) emit('zoom-change', { start: zoom.start, end: zoom.end })
    })
    chart.on('click', event => {
      const selection = resultSelectionFromChartEvent(event, props.rows.length)
      if (selection) emit('result-select', selection)
    })
  },
})
watch(() => [props.rows, props.config, props.hasMore, props.valueAxes, props.maxRows, props.showValueLabels, props.zoomable, locale.value], refresh, { deep: true })
</script>

<style scoped>
.chart-renderer { flex: 1; width: 100%; min-height: 420px; }
</style>

<template>
  <p v-if="!series" role="alert">{{ t('common.elevationProfile.invalid') }}</p>
  <p v-else-if="!hasElevation">{{ t('common.elevationProfile.empty') }}</p>
  <div ref="element" v-show="hasElevation" class="elevation-profile-chart"
    role="img" :aria-label="t('common.elevationProfile.title')" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { use } from 'echarts/core'
import { LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { SVGRenderer } from 'echarts/renderers'
import { buildElevationProfileOption, elevationProfileSeries } from './elevationProfile.mjs'
import { useChartCanvas } from './useChartCanvas.js'

use([LineChart, GridComponent, LegendComponent, TooltipComponent, SVGRenderer])

const props = defineProps({
  rows: { type: Array, required: true },
  lineField: { type: String, required: true },
})
const { t, locale } = useI18n()
const element = ref(null)
const series = computed(() => elevationProfileSeries(props.rows, props.lineField))
const hasElevation = computed(() => series.value?.some(line => line.data.some(([, elevation]) => elevation !== null)) ?? false)

const refresh = useChartCanvas(element, {
  renderer: 'svg',
  prepare() {
    if (!hasElevation.value) return null
    return (chart, theme) => chart.setOption(buildElevationProfileOption(series.value, {
      distance: t('common.elevationProfile.distance'),
      elevation: t('common.elevationProfile.elevation'),
    }, locale.value, theme), true)
  },
})
watch([series, locale], refresh)
</script>

<style scoped>
.elevation-profile-chart { width: 100%; height: 360px; }
</style>

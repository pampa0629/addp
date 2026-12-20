<template>
  <el-alert v-if="netcdfVersion && stateReady && !canSaveState" type="warning" :closable="false" :title="$t('gridPreview.loadStateFailed')" />
  <GridContainerPreview v-if="!netcdfVersion || stateReady" :key="locator + netcdfVersion"
    :source-version="netcdfVersion" :view-state="viewState" :alternate-child="globeChild"
    :variables="variables" :load-slice="readSlice" @view-state-change="saveGrid">
    <template v-if="netcdfVersion" #variable-actions="{ child }">
      <el-button v-if="child.native?.preview?.view === 'mantle_sections'" size="small"
        @click="toggleGlobe(child.name)">
        {{ $t(globeChild === child.name ? 'gridPreview.openTable' : 'gridPreview.globe') }}
      </el-button>
    </template>
    <template #message-preview="{ child }">
      <GRIBFieldMap
        v-if="gribSourceVersion && isGRIBMapProfile(child.native?.map_profile)"
        :key="`${locator}:${gribSourceVersion}:${child.name}`"
        :locator="locator" :source-version="gribSourceVersion" :message="child.name"
        :profile="child.native.map_profile" :time="child.native.message?.time" />
    </template>
    <template #alternate-preview="{ child }">
      <NetCDFGlobePreview :key="child.name" :variable="child.native" :load-slice="readSlice"
        :initial-view="savedGlobe?.variable === child.name ? savedGlobe : undefined"
        :take-prepared="() => store.locatedFile?.takeGlobe(locator, netcdfVersion, child.name)"
        @change-view="saveGlobe(child.name, $event, true)" />
    </template>
    <template #spatial="{ spatial }">
      <GeoJsonPreview :data="footprintPreview(spatial)" />
    </template>
  </GridContainerPreview>
</template>
<script setup>
import { computed, defineAsyncComponent, ref, watch } from 'vue'
import { GridContainerPreview } from '@common-ui/previews'
import { GeoJsonPreview } from '@common-ui-map'
import GRIBFieldMap from './GRIBFieldMap.vue'
import { isGRIBMapProfile } from '@/utils/gribMapProfile'
import { useExplorerStore } from '@/stores/explorer'
import dataExplorerAPI from '../../api/dataExplorer'
const store = useExplorerStore()
const emit = defineEmits(['view-state-change'])
const NetCDFGlobePreview = defineAsyncComponent(() => import('./NetCDFGlobePreview.vue'))
const props = defineProps({ data: { type: Object, required: true }, locator: { type: String, required: true }, viewState: Object, stateReady: { type: Boolean, default: true }, canSaveState: { type: Boolean, default: true } })
const variables = computed(() => (props.data.object?.attributes?.type_info?.container?.children || [])
  .filter(child => child?.native)
  .map(child => ({ ...child.native, name: child.name })))
const netcdfVersion = computed(() => props.data.object?.attributes?.format_info?.netcdf?.source_version || '')
const savedGlobe = computed(() => {
  const state = props.viewState?.globe
  return netcdfVersion.value && state?.source_version === netcdfVersion.value &&
    variables.value.some(v => v.name === state.variable && v.preview?.view === 'mantle_sections') ? state : null
})
const globeChild = ref('')
watch([() => props.locator, netcdfVersion, () => props.stateReady], () => {
  globeChild.value = savedGlobe.value?.open ? savedGlobe.value.variable : ''
}, { immediate: true })
function toggleGlobe(variable) {
  const open = globeChild.value !== variable
  globeChild.value = open ? variable : ''
  saveGlobe(variable, savedGlobe.value?.variable === variable ? savedGlobe.value : { layer: 0 }, open)
}
function saveGlobe(variable, settings, open) {
  emit('view-state-change', {
    ...props.viewState,
    globe: { ...settings, source_version: netcdfVersion.value, variable, open }
  })
}
function saveGrid(grid) {
  const globe = savedGlobe.value
  if (globe && globe.variable !== grid.selection.variable) {
    globeChild.value = ''
    emit('view-state-change', { ...grid, globe: { ...globe, open: false } })
    return
  }
  emit('view-state-change', globe ? { ...grid, globe } : grid)
}
const gribSourceVersion = computed(() => props.data.object?.attributes?.format_info?.grib?.source_version || '')
function readSlice(selection, signal) {
  return dataExplorerAPI.readGridSlice(props.locator, selection, signal)
}
function footprintPreview(spatial) {
  return { mode: 'object', source_srid: 4326, object: { content: { kind: 'geojson', geojson: spatial.footprint } } }
}
</script>

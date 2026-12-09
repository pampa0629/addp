<template>
  <el-alert v-if="netcdfVersion && stateReady && !canSaveState" type="warning" :closable="false" :title="$t('gridPreview.loadStateFailed')" />
  <GridContainerPreview v-if="!netcdfVersion || stateReady" :key="locator + netcdfVersion"
    :source-version="netcdfVersion" :view-state="viewState" @view-state-change="$emit('view-state-change', $event)" :variables="variables" :load-slice="readSlice">
    <template #message-preview="{ child }">
      <GRIBFieldMap
        v-if="gribSourceVersion && isGRIBMapProfile(child.native?.map_profile)"
        :key="`${locator}:${gribSourceVersion}:${child.name}`"
        :locator="locator" :source-version="gribSourceVersion" :message="child.name"
        :profile="child.native.map_profile" :time="child.native.message?.time" />
    </template>
    <template #spatial="{ spatial }">
      <GeoJsonPreview :data="footprintPreview(spatial)" />
    </template>
  </GridContainerPreview>
</template>
<script setup>
import { computed } from 'vue'
import { GridContainerPreview } from '@common-ui/previews'
import { GeoJsonPreview } from '@common-ui-map'
import GRIBFieldMap from './GRIBFieldMap.vue'
import { isGRIBMapProfile } from '@/utils/gribMapProfile'
import dataExplorerAPI from '../../api/dataExplorer'
defineEmits(['view-state-change'])
const props = defineProps({ data: { type: Object, required: true }, locator: { type: String, required: true }, viewState: Object, stateReady: { type: Boolean, default: true }, canSaveState: { type: Boolean, default: true } })
const variables = computed(() => (props.data.object?.attributes?.type_info?.container?.children || [])
  .filter(child => child?.native)
  .map(child => ({ ...child.native, name: child.name })))
const netcdfVersion = computed(() => props.data.object?.attributes?.format_info?.netcdf?.source_version || '')
const gribSourceVersion = computed(() => props.data.object?.attributes?.format_info?.grib?.source_version || '')
async function readSlice(selection, signal) {
  const response = await dataExplorerAPI.getGridSlice(props.locator, selection, signal)
  const preview = response?.preview_type && response?.data ? response.data : (response?.data || response)
  return preview.object.content.json
}
function footprintPreview(spatial) {
  return { mode: 'object', source_srid: 4326, object: { content: { kind: 'geojson', geojson: spatial.footprint } } }
}
</script>

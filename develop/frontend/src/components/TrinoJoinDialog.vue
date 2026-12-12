<template>
  <el-dialog
    :model-value="true"
    class="addp-dialog"
    :title="t('develop.query.join.title')"
    width="min(920px, calc(100vw - 24px))"
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    :show-close="!busy"
    @close="emit('close')"
  >
    <div v-loading="busy" class="join-layout">
      <section>
        <strong>{{ t('develop.query.join.chooseRight') }}</strong>
        <ResourceTreePicker
          v-model="selection"
          :load-engine-options="() => engines"
          :engine-id="engineIds"
          :engine-multiple="true"
          :show-engine-selector="false"
          :show-selection-summary="false"
          :show-count="false"
          title=""
          mode="any"
          :selectable-filter="canSelect"
          tree-height="340px"
          @node-click="clearInvalidSelection"
        >
          <template #engine-suffix="{ engine }">
            <el-tag v-if="engine.catalog_name" size="small">{{ engine.catalog_name }}</el-tag>
          </template>
        </ResourceTreePicker>
      </section>
      <el-form label-position="top" :disabled="busy">
        <el-form-item :label="t('develop.query.join.condition')">
          <el-select v-model="kind">
            <el-option v-for="op in ['equal', 'intersects', 'contains', 'distance']" :key="op" :value="op" :label="t('develop.query.join.' + op)" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="kind === 'distance'" :label="t('develop.query.join.threshold')">
          <el-input-number v-model="distance" :min="0" :controls="false" />
        </el-form-item>
        <el-text v-if="spatial" type="warning">{{ t('develop.query.join.crs') }}</el-text>
        <section v-for="side in sides" :key="side.name" v-loading="side.loading">
          <strong>{{ t('develop.query.join.' + side.name) }} · {{ side.path || t('develop.query.join.chooseRight') }}</strong>
          <el-text v-if="side.error" type="danger">{{ t('develop.query.join.error') }}</el-text>
          <template v-else-if="side.locator && !side.loading">
            <el-text v-if="!side.fields.length" type="info">{{ t('develop.query.join.manual') }}</el-text>
            <el-text v-else-if="spatial && !side.fields.some(isGeometryField)" type="warning">
              {{ t('develop.query.join.noGeometry') }}
            </el-text>
            <div class="field-pair">
              <el-form-item v-for="role in ['key', 'result']" :key="role" :label="t('develop.query.join.' + role)">
                <el-select v-if="side.fields.length" v-model="side[role]" filterable>
                  <el-option v-for="field in side.fields" :key="field.name" :value="field.name" :label="field.name"
                    :disabled="role === 'key' && spatial !== isGeometryField(field)" />
                </el-select>
                <el-input v-else v-model="side[role]" :placeholder="role === 'result' ? side.key : ''" />
              </el-form-item>
            </div>
          </template>
        </section>
        <el-text type="info">{{ t('develop.query.join.preview') }}</el-text>
      </el-form>
    </div>
    <template #footer>
      <el-button :disabled="busy" @click="emit('close')">{{ t('develop.query.cancel') }}</el-button>
      <el-button type="primary" :loading="busy" :disabled="!params" @click="emit('generate', params)">
        {{ t('develop.query.generateQueryTemplate') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ResourceTreePicker, getResourceFields, parseLocatorSafe } from '@common-ui'
import { isGeometryField, joinDefaults, joinParams } from '../utils/trinoJoin.mjs'

const props = defineProps({
  leftLocator: { type: String, required: true },
  engines: { type: Array, required: true },
  engineIds: { type: Array, required: true },
  busy: Boolean
})
const emit = defineEmits(['generate', 'close'])
const { t } = useI18n()
const selection = ref(null)
const kind = ref('equal')
const spatial = computed(() => kind.value !== 'equal')
const distance = ref()
const sides = reactive([{ name: 'left' }, { name: 'right' }])
const canSelect = (_, { locator }) => Boolean(locator?.itemId && locator.itemId !== parseLocatorSafe(props.leftLocator)?.itemId)
function clearInvalidSelection(node) {
  if (!canSelect(node, { locator: parseLocatorSafe(node?.locator) })) selection.value = null
}

for (const side of sides) {
  watch(() => side.name === 'left' ? props.leftLocator : selection.value?.identity?.locator, async (locator, _, onCleanup) => {
    const parsed = parseLocatorSafe(locator)
    const engine = props.engines.find(item => Number(item.id) === Number(parsed?.engineId))
    const path = locator ? [engine?.catalog_name, ...parsed.path].filter(Boolean).join('.') : ''
    Object.assign(side, { locator, path, fields: [], key: '', result: '', loading: !!locator, error: false })
    if (!locator) return
    let current = true
    onCleanup(() => { current = false })
    try {
      const fields = await getResourceFields('/api/v1/meta', { locator })
      if (current) Object.assign(side, { fields }, joinDefaults(fields, spatial.value))
    } catch {
      if (current) side.error = true
    } finally {
      if (current) side.loading = false
    }
  }, { immediate: true })
}
watch(spatial, value => {
  for (const side of sides) side.key = joinDefaults(side.fields, value).key
})
const params = computed(() => joinParams(sides[0], sides[1], kind.value, distance.value))
</script>

<style scoped>
.join-layout, .field-pair {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 3fr);
  gap: 20px;
}
.field-pair { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
strong { display: block; margin: 12px 0 6px; overflow-wrap: anywhere; }
@media (max-width: 760px) {
  .join-layout { grid-template-columns: minmax(0, 1fr); }
}
</style>

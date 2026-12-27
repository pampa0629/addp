<template>
  <section class="module-map" aria-labelledby="module-map-title">
    <div class="module-map-header">
      <div>
        <h3 id="module-map-title" class="module-map-title">{{ t('console.home.moduleMap.title') }}</h3>
        <p class="module-map-subtitle">{{ t('console.home.moduleMap.subtitle') }}</p>
      </div>
    </div>

    <div class="module-map-filter" role="tablist" :aria-label="t('console.home.moduleMap.categoryFilter')">
      <button
        v-for="category in CATEGORY_DEFINITIONS"
        :key="category.id"
        type="button"
        class="category-filter"
        :class="{ 'is-active': selectedCategory === category.id, 'is-empty': categoryModuleCount(category.id) === 0 }"
        role="tab"
        :aria-selected="selectedCategory === category.id"
        :disabled="categoryModuleCount(category.id) === 0"
        @click="selectedCategory = category.id"
      >
        <span class="category-filter-index">{{ category.id }}</span>
        <strong>{{ t(category.label) }}</strong>
        <small>{{ categoryModuleCount(category.id) }}</small>
      </button>
    </div>

    <div ref="canvasRef" class="module-map-canvas">
      <svg
        class="module-map-lines"
        :viewBox="`0 0 ${canvasSize.width} ${canvasSize.height}`"
        preserveAspectRatio="none"
        aria-hidden="true"
      >
        <defs>
          <marker id="module-map-arrow" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto" markerUnits="strokeWidth">
            <path d="M 0 0 L 8 4 L 0 8 z" fill="context-stroke" />
          </marker>
        </defs>
        <path
          v-for="edge in edgePaths"
          :key="edge.key"
          :d="edge.path"
          class="module-map-edge"
          :marker-start="edge.bidirectional
            ? 'url(#module-map-arrow)'
            : undefined"
          :style="{ animationDelay: edge.delay }"
        />
      </svg>

      <div class="module-map-layout">
        <article ref="baseGroupRef" class="module-map-group module-map-group--base">
          <header class="module-map-group-header">
            <span class="group-marker" />
            <div>
              <h4 class="module-map-base-title">{{ t('console.home.moduleMap.baseCategoryDesc') }}</h4>
            </div>
          </header>

          <div class="module-map-nodes">
            <ModuleNode
              module="meta"
              :color="moduleColor('meta')"
              :icon="moduleIcon('meta')"
              :label="t('console.modules.meta.label')"
              :set-ref="element => setNodeRef('meta', element)"
              @click="handleModuleClick('meta')"
            />
            <div class="module-map-database">
              <span class="module-map-database-icon"><el-icon :size="18"><Coin /></el-icon></span>
              <span class="module-map-database-copy">
                <strong>{{ t('console.home.moduleMap.databaseLabel') }}</strong>
              </span>
            </div>
            <ModuleNode
              module="system"
              :color="moduleColor('system')"
              :icon="moduleIcon('system')"
              :label="t('console.modules.system.label')"
              :set-ref="element => setNodeRef('system', element)"
              @click="handleModuleClick('system')"
            />
          </div>
        </article>

        <div
          class="module-map-category-groups"
          :class="{ 'module-map-category-groups--single': selectedCategory !== 'all' }"
        >
          <article
            v-for="category in visibleCategoryGroups"
            :key="category.id"
            class="module-map-group"
            :class="`module-map-group--category-${category.id}`"
          >
            <header class="module-map-group-header">
              <span class="group-marker" />
              <div>
                <h4><span class="group-index">{{ category.id }}</span>{{ t(category.label) }}</h4>
                <p>{{ t(category.desc) }}</p>
              </div>
            </header>

            <div class="module-map-nodes">
              <ModuleNode
                v-for="module in category.modules"
                :key="module"
                :module="module"
                :color="moduleColor(module)"
                :icon="moduleIcon(module)"
                :label="t(moduleCard(module)?.label || `console.modules.${module}.label`)"
                :set-ref="element => setNodeRef(module, element)"
                @click="handleModuleClick(module)"
              />
            </div>
          </article>

          <p v-if="!visibleCategoryGroups.length" class="module-map-empty module-map-empty--category">
            {{ t('console.home.moduleMap.noCategoryModules') }}
          </p>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, defineComponent, h, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Upload, Coin, DataBoard, Box, DataAnalysis, Lock, Reading, Grid, CircleCheck,
  Connection, Edit, Link, Operation, DataLine, Collection, Folder, ChatDotRound,
  Share, Setting,
} from '@element-plus/icons-vue'

const { t } = useI18n()

const props = defineProps({
  homeCards: { type: Array, required: true },
  portalAvailable: { type: Boolean, default: false },
})

const emit = defineEmits(['module-click', 'portal-click'])

const CATEGORY_DEFINITIONS = [
  { id: '1', label: 'console.home.moduleMap.categories.aggregation.label', desc: 'console.home.moduleMap.categories.aggregation.desc', modules: ['transfer', 'manager'] },
  { id: '2', label: 'console.home.moduleMap.categories.development.label', desc: 'console.home.moduleMap.categories.development.desc', modules: ['develop', 'orchestrator'] },
  { id: '3', label: 'console.home.moduleMap.categories.service.label', desc: 'console.home.moduleMap.categories.service.desc', modules: ['service', 'workbench', 'catalog'] },
  { id: '4', label: 'console.home.moduleMap.categories.standard.label', desc: 'console.home.moduleMap.categories.standard.desc', modules: ['standard', 'modeling', 'quality'] },
  { id: '5', label: 'console.home.moduleMap.categories.security.label', desc: 'console.home.moduleMap.categories.security.desc', modules: ['security', 'manager', 'develop', 'service', 'transfer', 'graph', 'quality'] },
  { id: '6', label: 'console.home.moduleMap.categories.asset.label', desc: 'console.home.moduleMap.categories.asset.desc', modules: ['catalog', 'asset', 'portal', 'onemap'] },
  { id: '7', label: 'console.home.moduleMap.categories.knowledge.label', desc: 'console.home.moduleMap.categories.knowledge.desc', modules: ['ontology', 'graph', 'knowledge', 'agent', 'inference'] },
  { id: '8', label: 'console.home.moduleMap.categories.monitoring.label', desc: 'console.home.moduleMap.categories.monitoring.desc', modules: ['transfer', 'develop', 'orchestrator', 'manager', 'monitor', 'quality'] },
]

const BASE_MODULES = ['meta', 'system']

// 数据流方向来自已核对的 Mermaid 关系图。System 相关边作为平台支撑流，
// 业务模块之间的边作为数据或结果流。基础区作为一个聚合节点对外连线，
// 避免 Meta、System 的内部连线在同一片区域重复穿过。
const FLOW_DEFINITIONS = [
  { from: 'system', to: 'asset', kind: 'support' },
  { from: 'system', to: 'catalog', kind: 'support' },
  { from: 'system', to: 'develop', kind: 'support' },
  { from: 'system', to: 'graph', kind: 'support' },
  { from: 'system', to: 'manager', kind: 'support' },
  { from: 'system', to: 'meta', kind: 'support' },
  { from: 'system', to: 'modeling', kind: 'support' },
  { from: 'system', to: 'monitor', kind: 'support' },
  { from: 'system', to: 'ontology', kind: 'support' },
  { from: 'system', to: 'orchestrator', kind: 'support' },
  { from: 'system', to: 'portal', kind: 'support' },
  { from: 'system', to: 'quality', kind: 'support' },
  { from: 'system', to: 'security', kind: 'support' },
  { from: 'system', to: 'service', kind: 'support' },
  { from: 'system', to: 'standard', kind: 'support' },
  { from: 'system', to: 'transfer', kind: 'support' },
  { from: 'system', to: 'workbench', kind: 'support' },
  { from: 'system', to: 'inference', kind: 'support' },
  { from: 'catalog', to: 'asset', kind: 'data' },
  { from: 'workbench', to: 'asset', kind: 'data' },
  { from: 'asset', to: 'portal', kind: 'data' },
  { from: 'meta', to: 'catalog', kind: 'data' },
  { from: 'modeling', to: 'catalog', kind: 'data' },
  { from: 'standard', to: 'catalog', kind: 'support' },
  { from: 'service', to: 'catalog', kind: 'data' },
  { from: 'develop', to: 'catalog', kind: 'data' },
  { from: 'workbench', to: 'catalog', kind: 'data' },
  { from: 'quality', to: 'catalog', kind: 'support' },
  { from: 'manager', to: 'meta', kind: 'data' },
  { from: 'transfer', to: 'meta', kind: 'data' },
  { from: 'develop', to: 'meta', kind: 'data' },
  { from: 'security', to: 'manager', kind: 'support' },
  { from: 'meta', to: 'manager', kind: 'data' },
  { from: 'transfer', to: 'manager', kind: 'data' },
  { from: 'inference', to: 'manager', kind: 'data' },
  { from: 'security', to: 'develop', kind: 'support' },
  { from: 'meta', to: 'develop', kind: 'data' },
  { from: 'transfer', to: 'develop', kind: 'data' },
  { from: 'inference', to: 'develop', kind: 'data' },
  { from: 'security', to: 'transfer', kind: 'support' },
  { from: 'meta', to: 'transfer', kind: 'data' },
  { from: 'manager', to: 'transfer', kind: 'data' },
  { from: 'standard', to: 'modeling', kind: 'data' },
  { from: 'meta', to: 'modeling', kind: 'data' },
  { from: 'modeling', to: 'standard', kind: 'data' },
  { from: 'standard', to: 'quality', kind: 'data' },
  { from: 'quality', to: 'standard', kind: 'data' },
  { from: 'meta', to: 'service', kind: 'data' },
  { from: 'security', to: 'service', kind: 'support' },
  { from: 'modeling', to: 'service', kind: 'data' },
  { from: 'service', to: 'workbench', kind: 'data' },
  { from: 'service', to: 'ontology', kind: 'data' },
  { from: 'security', to: 'graph', kind: 'support' },
  { from: 'modeling', to: 'graph', kind: 'data' },
  { from: 'transfer', to: 'monitor', kind: 'data' },
  { from: 'develop', to: 'inference', kind: 'data' },
  { from: 'develop', to: 'orchestrator', kind: 'data' },
  { from: 'transfer', to: 'orchestrator', kind: 'data' },
  { from: 'manager', to: 'orchestrator', kind: 'data' },
  { from: 'quality', to: 'orchestrator', kind: 'data' },
  { from: 'ontology', to: 'graph', kind: 'data' },
  { from: 'graph', to: 'knowledge', kind: 'data' },
  { from: 'knowledge', to: 'agent', kind: 'data' },
  { from: 'develop', to: 'monitor', kind: 'data' },
  { from: 'manager', to: 'monitor', kind: 'data' },
  { from: 'quality', to: 'monitor', kind: 'data' },
  { from: 'orchestrator', to: 'monitor', kind: 'data' },
]

const ICONS = {
  transfer: Upload,
  meta: Box,
  manager: DataAnalysis,
  security: Lock,
  standard: Reading,
  modeling: Grid,
  quality: CircleCheck,
  ontology: Connection,
  orchestrator: Operation,
  develop: Edit,
  service: Link,
  workbench: DataBoard,
  monitor: DataLine,
  catalog: Collection,
  asset: Folder,
  portal: DataBoard,
  graph: Share,
  knowledge: Collection,
  agent: ChatDotRound,
  inference: Connection,
  system: Setting,
}

const COLOR_VARS = {
  transfer: '--addp-module-transfer',
  meta: '--addp-module-meta',
  manager: '--addp-module-manager',
  security: '--addp-module-security',
  standard: '--addp-module-standard',
  modeling: '--addp-module-modeling',
  quality: '--addp-module-quality',
  ontology: '--el-color-primary',
  orchestrator: '--addp-module-orchestrator',
  develop: '--addp-module-develop',
  service: '--addp-module-service',
  workbench: '--addp-module-workbench',
  monitor: '--addp-module-monitor',
  catalog: '--addp-module-catalog',
  asset: '--addp-module-asset',
  portal: '--addp-module-portal',
  onemap: '--addp-module-onemap',
  graph: '--el-color-primary',
  knowledge: '--el-color-primary-light-3',
  agent: '--el-color-primary-dark-2',
  inference: '--el-color-primary-light-1',
  system: '--addp-module-system',
}

const ModuleNode = defineComponent({
  name: 'ModuleNode',
  props: {
    module: { type: String, required: true },
    color: { type: String, required: true },
    icon: { type: [Object, Function], required: true },
    label: { type: String, required: true },
    setRef: { type: Function, required: true },
  },
  emits: ['click'],
  setup(nodeProps, { emit }) {
    return () => h('button', {
      ref: nodeProps.setRef,
      type: 'button',
      class: ['module-map-node', `module-map-node--${nodeProps.module}`],
      style: { '--node-color': nodeProps.color },
      'aria-label': nodeProps.label,
      onClick: () => emit('click'),
    }, [
      h('span', { class: 'module-map-node-icon' }, [h(nodeProps.icon, { size: 16 })]),
      h('span', { class: 'module-map-node-copy' }, [
        h('strong', nodeProps.label),
      ]),
    ])
  },
})

const canvasRef = ref(null)
const baseGroupRef = ref(null)
const nodeRefs = ref({})
const edgePaths = ref([])
const canvasSize = ref({ width: 1, height: 1 })
const selectedCategory = ref(CATEGORY_DEFINITIONS[0].id)
let resizeObserver = null
let frameId = 0

const cardMap = computed(() => new Map(props.homeCards.map(card => [card.module, card])))
const availableModules = computed(() => new Set([
  ...props.homeCards.map(card => card.module),
  ...(props.portalAvailable ? ['portal'] : []),
]))

const categoryMap = computed(() => new Map(CATEGORY_DEFINITIONS.map(category => [category.id, category])))

// 业务数据库、System、Meta 是所有使用类别都必须保留的基础入口，
// 其中业务数据库是基础区的视觉节点，Meta 和 System 参与关系聚合。
const baseModules = computed(() => BASE_MODULES)
const visibleCategoryGroups = computed(() => {
  return CATEGORY_DEFINITIONS
    .filter(category => category.id === selectedCategory.value)
    .map(category => ({
      ...category,
      modules: category.modules.filter(module => availableModules.value.has(module)),
    }))
    .filter(category => category.modules.length)
})

function categoryModuleCount(id) {
  const category = categoryMap.value.get(id)
  return category ? category.modules.filter(module => availableModules.value.has(module)).length : 0
}

function moduleCard(module) {
  return cardMap.value.get(module)
}

function moduleIcon(module) {
  return ICONS[module] || DataBoard
}

function moduleColor(module) {
  return `var(${COLOR_VARS[module] || '--el-color-primary'})`
}

function setNodeRef(module, element) {
  if (element) nodeRefs.value[module] = element
  else delete nodeRefs.value[module]
}

function handleModuleClick(module) {
  if (module === 'portal') emit('portal-click')
  else emit('module-click', module)
}

const visibleModuleKeys = computed(() => new Set([
  ...baseModules.value,
  ...visibleCategoryGroups.value.flatMap(category => category.modules),
]))

const visibleEdges = computed(() => {
  const collapsedEdges = new Map()
  FLOW_DEFINITIONS.forEach(edge => {
    if (!visibleModuleKeys.value.has(edge.from) || !visibleModuleKeys.value.has(edge.to)) return

    // 资产流从基础区进入企业资源目录，再由目录进入资产管理和资产门户。
    // 这里隐藏平台 System 对后两个模块的支撑边，避免误读为业务数据库直连。
    if (selectedCategory.value === '6' && ['asset', 'portal'].includes(edge.to) && BASE_MODULES.includes(edge.from)) return

    // 任务监控类的任务数据先进入左侧任务来源，再汇聚到任务编排和统一监控。
    if (selectedCategory.value === '8' && ['orchestrator', 'monitor'].includes(edge.to) && BASE_MODULES.includes(edge.from)) return

    // 安全质量类以 Security 为核心。基础数据先进入安全保护，只有数据质量保留独立的原始数据入口。
    if (selectedCategory.value === '5' && BASE_MODULES.includes(edge.from) && !['security', 'quality'].includes(edge.to)) return

    // 安全质量类的业务模块之间不表达横向依赖，只保留安全节点向外的保护关系。
    if (selectedCategory.value === '5' &&
      CATEGORY_DEFINITIONS.find(category => category.id === '5')?.modules.includes(edge.from) &&
      CATEGORY_DEFINITIONS.find(category => category.id === '5')?.modules.includes(edge.to) &&
      edge.from !== 'security') return

    const from = BASE_MODULES.includes(edge.from) ? 'base' : edge.from
    const to = BASE_MODULES.includes(edge.to) ? 'base' : edge.to
    if (from === to) return

    // 基础大框只向右侧模块输出一条线，隐藏右侧模块回到基础框的重复反向线。
    if (to === 'base') return

    const baseEdge = from === 'base'
    const key = baseEdge
      ? `base-${to}`
      : `pair-${[from, to].sort().join('::')}`
    const current = collapsedEdges.get(key)
    if (!current) {
      collapsedEdges.set(key, { ...edge, from, to, key, bidirectional: false })
      return
    }

    // 右侧两个模块之间的正反向关系共用一条线，并保留双向箭头。
    if (!baseEdge) current.bidirectional = true
    // 同一关系同时存在支撑流和数据流时，优先使用数据流样式。
    if (current.kind === 'support' && edge.kind === 'data') current.kind = 'data'
  })
  return [...collapsedEdges.values()]
})

function edgePairKey(edge) {
  return [edge.from, edge.to].sort().join('::')
}

function edgeLane(edge, edges) {
  // 关系较密的类别按节点所在行直接连线，避免多条汇聚线被额外偏移后相互交叉。
  if (['5', '8'].includes(selectedCategory.value)) return 0

  const pairKeys = [...new Set(edges.map(edgePairKey))]
  const pairIndex = pairKeys.indexOf(edgePairKey(edge))
  const pairCenter = (pairIndex - (pairKeys.length - 1) / 2) * 20
  const pairEdges = edges.filter(candidate => edgePairKey(candidate) === edgePairKey(edge))
  if (pairEdges.length < 2) return pairCenter

  const edgeIndex = pairEdges.findIndex(candidate => candidate.key === edge.key)
  return pairCenter + (edgeIndex - (pairEdges.length - 1) / 2) * 12
}

function scheduleLayout() {
  cancelAnimationFrame(frameId)
  frameId = requestAnimationFrame(updateEdges)
}

function updateEdges() {
  const canvas = canvasRef.value
  if (!canvas) return
  const canvasRect = canvas.getBoundingClientRect()
  canvasSize.value = {
    width: Math.max(canvasRect.width, 1),
    height: Math.max(canvasRect.height, 1),
  }
  const baseEdges = visibleEdges.value
    .filter(edge => edge.from === 'base')
    .sort((left, right) => {
      const leftRect = nodeRefs.value[left.to]?.getBoundingClientRect()
      const rightRect = nodeRefs.value[right.to]?.getBoundingClientRect()
      if (!leftRect || !rightRect) return 0
      return (leftRect.top - rightRect.top) || (leftRect.left - rightRect.left)
    })
  const baseLaneSpacing = baseEdges.length > 1
    ? Math.min(80, 192 / (baseEdges.length - 1))
    : 0
  edgePaths.value = visibleEdges.value
    .filter(edge => {
      const fromRef = edge.from === 'base' ? baseGroupRef.value : nodeRefs.value[edge.from]
      const toRef = edge.to === 'base' ? baseGroupRef.value : nodeRefs.value[edge.to]
      return fromRef && toRef
    })
    .map((edge, index) => {
      const startRect = edge.from === 'base'
        ? baseGroupRef.value.getBoundingClientRect()
        : nodeRefs.value[edge.from].getBoundingClientRect()
      const endRect = edge.to === 'base'
        ? baseGroupRef.value.getBoundingClientRect()
        : nodeRefs.value[edge.to].getBoundingClientRect()
      const horizontal = Math.abs(endRect.left - startRect.left) > 24
      const laneOffset = edge.from === 'base'
        ? (baseEdges.indexOf(edge) - (baseEdges.length - 1) / 2) * baseLaneSpacing
        : edgeLane(edge, visibleEdges.value)
      const start = horizontal
        ? {
            x: (endRect.left >= startRect.left ? startRect.right : startRect.left) - canvasRect.left,
            y: startRect.top + startRect.height / 2 - canvasRect.top,
          }
        : {
            x: startRect.left + startRect.width / 2 - canvasRect.left,
            y: (endRect.top >= startRect.top ? startRect.bottom : startRect.top) - canvasRect.top,
          }
      const end = horizontal
        ? {
            x: (endRect.left >= startRect.left ? endRect.left : endRect.right) - canvasRect.left,
            y: endRect.top + endRect.height / 2 - canvasRect.top,
          }
        : {
            x: endRect.left + endRect.width / 2 - canvasRect.left,
            y: (endRect.top >= startRect.top ? endRect.top : endRect.bottom) - canvasRect.top,
          }
      const distance = horizontal ? Math.abs(end.x - start.x) : Math.abs(end.y - start.y)
      const bend = Math.max(distance * 0.38, 34)
      const direction = horizontal ? (end.x >= start.x ? 1 : -1) : (end.y >= start.y ? 1 : -1)
      const path = horizontal
        ? `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} C ${(start.x + bend * direction).toFixed(1)} ${(start.y + laneOffset).toFixed(1)}, ${(end.x - bend * direction).toFixed(1)} ${(end.y + laneOffset).toFixed(1)}, ${end.x.toFixed(1)} ${end.y.toFixed(1)}`
        : `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} C ${(start.x + laneOffset).toFixed(1)} ${(start.y + bend * direction).toFixed(1)}, ${(end.x + laneOffset).toFixed(1)} ${(end.y - bend * direction).toFixed(1)}, ${end.x.toFixed(1)} ${end.y.toFixed(1)}`
      return {
        key: edge.key,
        kind: edge.kind,
        bidirectional: edge.bidirectional,
        path,
        delay: `${-(index % 8) * 0.12}s`,
      }
    })
}

watch([availableModules, visibleCategoryGroups, visibleEdges], () => nextTick(scheduleLayout), { deep: true })
watch(selectedCategory, () => nextTick(scheduleLayout))

onMounted(() => {
  nextTick(scheduleLayout)
  resizeObserver = new ResizeObserver(scheduleLayout)
  if (canvasRef.value) resizeObserver.observe(canvasRef.value)
})

onBeforeUnmount(() => {
  cancelAnimationFrame(frameId)
  resizeObserver?.disconnect()
})
</script>

<style scoped>
.module-map {
  margin-bottom: 30px;
}

.module-map-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-end;
  gap: 24px;
  margin-bottom: 14px;
}

.module-map-title {
  color: var(--addp-text-primary);
  font-size: 16px;
  font-weight: 650;
  margin: 0 0 5px;
}

.module-map-subtitle {
  color: var(--addp-text-tertiary);
  font-size: 12px;
  margin: 0;
}

.module-map-filter {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 8px;
}

.category-filter {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 32px;
  padding: 5px 10px;
  border: 1px solid var(--addp-border-color);
  border-radius: 8px;
  background: var(--addp-bg-primary);
  color: var(--addp-text-secondary);
  font-size: 11px;
  cursor: pointer;
  transition: border-color 0.18s, background 0.18s, color 0.18s, transform 0.18s;
}

.category-filter:hover:not(:disabled) {
  border-color: var(--el-color-primary-light-5);
  color: var(--el-color-primary);
  transform: translateY(-1px);
}

.category-filter.is-active {
  border-color: var(--el-color-primary);
  background: color-mix(in srgb, var(--el-color-primary) 12%, var(--addp-bg-primary));
  color: var(--el-color-primary);
}

.category-filter.is-empty,
.category-filter:disabled {
  cursor: default;
  opacity: 0.42;
}

.category-filter-index,
.group-index {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 20px;
  width: 20px;
  height: 20px;
  border-radius: 6px;
  background: color-mix(in srgb, var(--el-color-primary) 18%, transparent);
  color: var(--el-color-primary);
  font-size: 11px;
  font-weight: 700;
}

.category-filter small {
  color: var(--addp-text-tertiary);
  font-size: 10px;
}

.module-map-canvas {
  position: relative;
  overflow: visible;
  padding: 18px 0;
  border: 0;
  border-radius: 0;
  background: transparent;
}

.module-map-lines {
  position: absolute;
  inset: 0;
  z-index: 2;
  width: 100%;
  height: 100%;
  overflow: visible;
  pointer-events: none;
}

.module-map-edge {
  fill: none;
  stroke-width: 2;
  stroke-linecap: round;
  opacity: 0.78;
  marker-end: url(#module-map-arrow);
  stroke: color-mix(in srgb, var(--el-color-primary) 76%, var(--addp-text-tertiary));
  stroke-dasharray: 5 13;
  animation: module-flow 1.35s linear infinite;
}

.module-map-edge {
  vector-effect: non-scaling-stroke;
}

@keyframes module-flow {
  to { stroke-dashoffset: -20; }
}

@media (prefers-reduced-motion: reduce) {
  .module-map-edge {
    animation: none;
  }
}

.module-map-layout {
  position: relative;
  z-index: 1;
  display: grid;
  grid-template-columns: minmax(380px, 420px) minmax(0, 1fr);
  align-items: start;
  gap: 36px;
}

.module-map-category-groups {
  display: block;
}

.module-map-category-groups--single {
  width: 100%;
}

.module-map-category-groups--single .module-map-group {
  width: 100%;
}

.module-map-category-groups--single .module-map-nodes {
  display: grid;
  grid-template-columns: repeat(auto-fit, 164px);
  align-items: start;
  justify-content: center;
  column-gap: clamp(96px, 9vw, 160px);
  row-gap: 48px;
}

.module-map-category-groups--single .module-map-node {
  width: 164px;
  flex: 0 0 164px;
}

.module-map-category-groups--single .module-map-node:nth-child(even) {
  margin-top: 28px;
}

/* 两模块类别采用上下错位，避免左右卡片之间的关系与基础区连线叠在一起。 */
.module-map-group--category-1 .module-map-nodes,
.module-map-group--category-2 .module-map-nodes {
  grid-template-columns: 164px;
  row-gap: 48px;
}

/* 三模块类别按一个主模块带出两个结果模块的结构排布。 */
.module-map-group--category-3 .module-map-nodes,
.module-map-group--category-4 .module-map-nodes {
  grid-template-columns: 164px 164px;
  grid-template-rows: repeat(2, 52px);
  column-gap: clamp(72px, 9vw, 140px);
  row-gap: 48px;
}

.module-map-group--category-3 .module-map-node:nth-child(1),
.module-map-group--category-4 .module-map-node:nth-child(1) {
  grid-column: 1;
  grid-row: 1 / span 2;
  align-self: center;
  margin-top: 0;
}

.module-map-group--category-3 .module-map-node:nth-child(2),
.module-map-group--category-3 .module-map-node:nth-child(3),
.module-map-group--category-4 .module-map-node:nth-child(2),
.module-map-group--category-4 .module-map-node:nth-child(3) {
  grid-column: 2;
  margin-top: 0;
}

/* 资产流按 企业资源目录 → 资产管理 → 资产门户 横向展开。 */
.module-map-group--category-6 .module-map-nodes {
  grid-template-columns: repeat(3, 164px);
  column-gap: clamp(48px, 6vw, 96px);
  row-gap: 28px;
}

/* 安全质量类以安全能力为核心，业务模块从安全节点向右侧发散，数据质量保留独立入口。 */
.module-map-group--category-5 .module-map-nodes {
  grid-template-columns: repeat(4, 164px);
  grid-template-rows: repeat(3, 52px);
  column-gap: clamp(40px, 5vw, 76px);
  row-gap: 34px;
}

.module-map-group--category-5 .module-map-node:nth-child(1) {
  grid-column: 1;
  grid-row: 2;
}

.module-map-group--category-5 .module-map-node:nth-child(2),
.module-map-group--category-5 .module-map-node:nth-child(3),
.module-map-group--category-5 .module-map-node:nth-child(4) {
  grid-row: 1;
}

.module-map-group--category-5 .module-map-node:nth-child(2),
.module-map-group--category-5 .module-map-node:nth-child(5) {
  grid-column: 2;
}

.module-map-group--category-5 .module-map-node:nth-child(5),
.module-map-group--category-5 .module-map-node:nth-child(6) {
  grid-row: 3;
}

.module-map-group--category-5 .module-map-node:nth-child(3),
.module-map-group--category-5 .module-map-node:nth-child(6) {
  grid-column: 3;
}

.module-map-group--category-5 .module-map-node:nth-child(4) {
  grid-column: 4;
}

.module-map-group--category-5 .module-map-node:nth-child(7) {
  grid-column: 1;
  grid-row: 3;
}

/* 任务监控把任务来源纵向放在左侧，任务编排和统一监控放在右侧上下两层。 */
.module-map-group--category-8 .module-map-nodes {
  grid-template-columns: repeat(4, 164px);
  grid-template-rows: repeat(4, 52px);
  column-gap: clamp(48px, 5vw, 80px);
  row-gap: 26px;
}

.module-map-group--category-8 .module-map-node:nth-child(1) {
  grid-column: 1;
  grid-row: 1;
}

.module-map-group--category-8 .module-map-node:nth-child(2) {
  grid-column: 1;
  grid-row: 2;
}

.module-map-group--category-8 .module-map-node:nth-child(3) {
  grid-column: 4;
  grid-row: 2;
}

.module-map-group--category-8 .module-map-node:nth-child(4) {
  grid-column: 1;
  grid-row: 3;
}

.module-map-group--category-8 .module-map-node:nth-child(5) {
  grid-column: 4;
  grid-row: 3;
}

.module-map-group--category-8 .module-map-node:nth-child(6) {
  grid-column: 1;
  grid-row: 4;
}

/* 知识链按 Ontology → Graph → Knowledge → Agent 展开，避免回折到前一列。 */
@media (min-width: 1201px) {
  .module-map-group--category-7 .module-map-nodes {
    grid-template-columns: repeat(4, 164px);
    column-gap: 64px;
  }
}

.module-map-group {
  min-width: 0;
  min-height: 0;
  padding: 0;
}

.module-map-group--base {
  --group-color: var(--addp-module-system);
  position: static;
  min-width: 0;
  padding: 18px;
  border: 1px solid color-mix(in srgb, var(--group-color) 42%, var(--addp-border-color));
  border-top: 3px solid var(--group-color);
  border-radius: 12px;
  background: color-mix(in srgb, var(--group-color) 5%, var(--addp-bg-secondary));
}

.module-map-group--category-1 { --group-color: var(--addp-module-transfer); }
.module-map-group--category-2 { --group-color: var(--addp-module-develop); }
.module-map-group--category-3 { --group-color: var(--addp-module-service); }
.module-map-group--category-4 { --group-color: var(--addp-module-standard); }
.module-map-group--category-5 { --group-color: var(--addp-module-security); }
.module-map-group--category-6 { --group-color: var(--addp-module-asset); }
.module-map-group--category-7 { --group-color: var(--el-color-primary); }
.module-map-group--category-8 { --group-color: var(--addp-module-monitor); }

.module-map-group-header {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  min-height: 42px;
  margin-bottom: 18px;
}

.group-marker {
  flex: 0 0 6px;
  width: 6px;
  height: 27px;
  margin-top: 1px;
  border-radius: 3px;
  background: var(--group-color);
}

.module-map-group-header h4 {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--addp-text-primary);
  font-size: 13px;
  line-height: 1.25;
  margin: 0;
}

.module-map-base-title {
  font-weight: 600;
}

.module-map-group-header p {
  color: var(--addp-text-tertiary);
  font-size: 10px;
  line-height: 1.35;
  margin: 4px 0 0;
}

.module-map-nodes {
  display: grid;
  grid-template-columns: repeat(auto-fit, 164px);
  align-items: start;
  justify-content: center;
  column-gap: 64px;
  row-gap: 28px;
}

.module-map-group--base .module-map-nodes {
  grid-template-columns: 164px;
  justify-content: center;
  gap: 12px;
}

.module-map-group--base .module-map-database {
  align-self: center;
}

.module-map-node {
  position: relative;
  z-index: 2;
  display: flex;
  align-items: center;
  gap: 8px;
  box-sizing: border-box;
  width: 164px;
  min-height: 52px;
  padding: 7px 8px;
  color: var(--addp-text-primary);
  border: 1px solid color-mix(in srgb, var(--node-color) 30%, var(--addp-border-color));
  border-radius: 8px;
  background: color-mix(in srgb, var(--node-color) 8%, var(--addp-bg-primary));
  text-align: left;
  cursor: pointer;
  transition: border-color 0.18s, background 0.18s, transform 0.18s, box-shadow 0.18s;
}

.module-map-node:hover,
.module-map-node:focus-visible {
  border-color: var(--node-color);
  background: color-mix(in srgb, var(--node-color) 15%, var(--addp-bg-primary));
  box-shadow: 0 4px 12px color-mix(in srgb, var(--node-color) 15%, transparent);
  outline: none;
  transform: translateY(-1px);
}

.module-map-database {
  display: flex;
  align-items: center;
  gap: 8px;
  box-sizing: border-box;
  width: 164px;
  min-height: 52px;
  padding: 7px 8px;
  border: 1px dashed color-mix(in srgb, var(--addp-module-system) 45%, var(--addp-border-color));
  border-radius: 8px;
  background: color-mix(in srgb, var(--addp-module-system) 7%, var(--addp-bg-primary));
}

.module-map-database-icon {
  display: inline-flex;
  flex: 0 0 28px;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 7px;
  color: var(--addp-module-system);
  background: color-mix(in srgb, var(--addp-module-system) 16%, transparent);
}

.module-map-database-copy {
  display: flex;
  flex-direction: column;
  min-width: 0;
  gap: 2px;
}

.module-map-database-copy strong {
  color: var(--addp-text-primary);
  font-size: 11px;
  font-weight: 600;
  line-height: 1.25;
}

.module-map-database-copy small {
  overflow: hidden;
  color: var(--addp-text-tertiary);
  font-size: 9px;
  line-height: 1.25;
  text-overflow: ellipsis;
  white-space: nowrap;
}

:deep(.module-map-node-icon) {
  display: inline-flex;
  flex: 0 0 28px;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 7px;
  color: var(--node-color);
  background: color-mix(in srgb, var(--node-color) 16%, transparent);
}

:deep(.module-map-node-copy) {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
  gap: 2px;
}

:deep(.module-map-node-copy strong) {
  overflow: hidden;
  color: var(--addp-text-primary);
  font-size: 11px;
  font-weight: 600;
  line-height: 1.25;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.module-map-empty {
  margin: 4px 0;
  color: var(--addp-text-tertiary);
  font-size: 11px;
  line-height: 1.5;
}

.module-map-empty--category {
  grid-column: 1 / -1;
  padding: 28px;
  text-align: center;
}

@media (max-width: 1200px) {
  .module-map-layout {
    grid-template-columns: minmax(380px, 420px) minmax(0, 1fr);
  }

}

@media (max-width: 900px) {
  .module-map-header {
    align-items: flex-start;
    flex-direction: column;
    gap: 10px;
  }

  .module-map-layout {
    grid-template-columns: 1fr;
  }

  .module-map-group--base {
    position: static;
  }

  .module-map-group--base .module-map-nodes {
    grid-template-columns: 164px;
  }

}

@media (max-width: 560px) {
  .module-map-canvas {
    padding: 12px;
  }

  .module-map-group--base .module-map-nodes {
    grid-template-columns: 164px;
  }

}
</style>

import { requestTablePage, rememberTablePage } from '../utils/tablePageHistory'
import { defineStore } from 'pinia'
import { markRaw, toRaw } from 'vue'
import { hasExpandableChildren } from '@common-ui/utils/resourceTreeState.mjs'
import {
  catalogRootTypeForEngine,
  engineRootLocator,
  engineSelectionState,
  isEngineSelectable,
  parseLocator,
  withTransientRetry
} from '@addp/common-frontend'
import client from '@/api/client'
import { previewFailureFromError } from '@/utils/previewFailure'
import { dataExplorerAPI } from '@/api/dataExplorer'
import { mergeAncestorChainIntoResourceTree, mergeResourceNodeFacts } from '@/utils/tileCacheResourceTree'

const SCAN_RUN_POLL_INTERVAL_MS = 2000
const ACTIVE_SCAN_STATUSES = new Set(['pending', 'running'])
const SUCCESS_SCAN_STATUSES = new Set(['success'])
const CANCELLED_SCAN_STATUSES = new Set(['cancelled', 'canceled'])
const FAILED_SCAN_STATUSES = new Set(['failed', 'timeout'])
const engineLoadRequests = new WeakMap()
const nodeLoadRequests = new WeakMap()
const REVEAL_BATCH_SIZE = 3

/**
 * explorerStore - 数据探查状态管理
 * 基于 ResourceLocator URI 系统
 */
export const useExplorerStore = defineStore('explorer', {
  state: () => ({
    // 引擎列表
    engines: [],
    loadingEngines: false,

    // 每个引擎的资源树（按 engineId 索引）
    engineTrees: {},
    // 记录每个引擎已加载的深度
    engineTreeDepths: {},
    engineTreeRequestSeq: {},
    loadingEngineIds: {},
    treeRevision: 0,

    // 节点选择
    selectedLocator: null,
    selectionRequestSeq: 0,
    selectedNodeContext: null,
    selectedChildName: '',
    selectedChildKey: '',
    selectedRefPath: '',
    selectedNestedChildPath: '',

    // 展开的节点（使用 locator URI 作为 key）
    expandedLocators: new Set(),

    // 按资源记录本次刷新的深度，提交时即生效，不依赖历史扫描结果。
    refreshingLocators: new Map(),
    scanExecutions: {},

    // 预览数据
    previewData: null,
    locatedFile: null,
    datasetSelection: null,
    previewError: null,
    activeChildPreviewData: null,
    previewLoading: false,
    childPreviewLoading: false,
    previewRequestSeq: 0,
    childPreviewRequestSeq: 0,

    // 分页
    tablePageHistory: {},
    pagination: {
      page: 1,
      pageSize: 20
    },

    // 新增：节点级缓存（增量加载）
    nodeChildrenCache: {}, // { 'locator': { children: [...], timestamp: 123 } }
    nodeChildrenRequestSeq: {},
    searchResultsCache: {}, // { 'engineId:keyword': { results: [...], timestamp: 123 } }
    cacheConfig: {
      maxAge: 5 * 60 * 1000, // 5分钟过期
      maxSize: 100
    }
  }),

  getters: {
    catalogRootNodes: (state) => {
      return state.engines.map(engine => {
        const rootType = catalogRootTypeForEngine(engine)
        const locator = engineRootLocator(engine)
        const tree = state.engineTrees[engine.id]
        const engineState = engineSelectionState(engine)
        const engineAvailable = isEngineSelectable(engine)

        if (tree) {
          return {
            ...tree,
            engineId: tree.engineId || engine.id,
            engineType: tree.engineType || engine.engine_type,
            engineName: tree.engineName || engine.name,
            connectionStatus: engine.connection_status,
            engineState,
            engineAvailable,
            loaded: true,
            loading: Number(state.loadingEngineIds[engine.id] || 0) > 0
          }
        }

        return {
          id: locator,
          locator: locator,
          label: engine.name,
          type: rootType,
          engineId: engine.id,
          engineType: engine.engine_type,
          engineName: engine.name,
          connectionStatus: engine.connection_status,
          engineState,
          engineAvailable,
          children: [],
          hasChildren: true,
          loaded: false,
          loading: Number(state.loadingEngineIds[engine.id] || 0) > 0
        }
      })
    },

    /**
     * 获取选中的节点
     */
    selectedNode: (state) => {
      if (!state.selectedLocator) return null

      // 在所有引擎树中查找
      for (const engineId in state.engineTrees) {
        const tree = state.engineTrees[engineId]
        const found = findNodeByLocator(tree, state.selectedLocator)
        if (found) return found
      }

      if (state.selectedNodeContext?.locator === state.selectedLocator) {
        return state.selectedNodeContext
      }

      // 未加载树时，仍允许选中 catalog root 占位节点。
      const engine = state.engines.find(e =>
        state.selectedLocator === engineRootLocator(e)
      )
      if (engine) {
        return {
          id: state.selectedLocator,
          locator: state.selectedLocator,
          label: engine.name,
          type: catalogRootTypeForEngine(engine),
          engineId: engine.id,
          engineType: engine.engine_type,
          engineName: engine.name
        }
      }

      return null
    },

    /**
     * 检查节点是否正在刷新
     */
    isRefreshing: (state) => {
      return (locator, depth) => depth
        ? state.refreshingLocators.get(locator) === depth
        : state.refreshingLocators.has(locator)
    },

    /**
     * 检查节点是否已展开
     */
    isExpanded: (state) => {
      return (locator) => state.expandedLocators.has(locator)
    },

    /**
     * 检查是否正在加载某个引擎
     */
    isLoadingEngine: (state) => {
      return (engineId) => Number(state.loadingEngineIds[engineId] || 0) > 0
    },

    engineById: (state) => {
      return (engineId) => state.engines.find(engine => Number(engine.id) === Number(engineId)) || null
    },

    isEngineAvailable: (state) => {
      return (engineId) => isEngineSelectable(
        state.engines.find(engine => Number(engine.id) === Number(engineId)) || null
      )
    },

    engineState: (state) => {
      return (engineId) => engineSelectionState(
        state.engines.find(engine => Number(engine.id) === Number(engineId)) || null
      )
    }
  },

  actions: {
    /**
     * 加载引擎列表
     */
    loadEngines(options = {}) {
      const silent = options.silent === true
      const requestOwner = toRaw(this)
      const activeRequest = engineLoadRequests.get(requestOwner)
      if (activeRequest) {
        if (!silent) {
          activeRequest.visible = true
          this.loadingEngines = true
        }
        return activeRequest.promise
      }
      const request = { visible: !silent, promise: null }
      if (!silent) {
        this.loadingEngines = true
      }
      const operation = () => client.get('/manager/engines')
      const task = withTransientRetry(operation)
        .then(response => {
          // API 客户端已经通过 extractData 提取了 response.data
          // 后端返回 { data: engines }，这里的 response 就是 { data: engines }
          this.engines = response.data || []
          return this.engines
        })
        .catch(error => {
          console.error('加载引擎列表失败:', error)
          throw error
        })
        .finally(() => {
          if (request.visible) {
            this.loadingEngines = false
          }
          if (engineLoadRequests.get(requestOwner) === request) {
            engineLoadRequests.delete(requestOwner)
          }
        })
      request.promise = task
      engineLoadRequests.set(requestOwner, request)
      return task
    },

    async refreshCatalog() {
      const engines = await this.loadEngines({ silent: true })
      const expanded = new Set(this.expandedLocators)
      const previousTrees = this.engineTrees
      const initialSelection = this.selectedLocator
      const selectionEngineId = initialSelection ? parseLocator(initialSelection)?.engineId : null
      const selectionPath = findResourcePath(previousTrees[selectionEngineId], resourceIdentity(initialSelection))
      const selectedPathKeys = new Set(selectionPath.map(node => resourceIdentity(node.locator)))
      const trees = {}
      const depths = {}
      const nextExpanded = new Set()
      const checkedRoots = new Set()

      const readVisibleBranch = async (engineId, node) => {
        const locator = node.locator
        if (!node.hasChildren || (!expanded.has(locator) && !selectedPathKeys.has(resourceIdentity(locator)))) return node
        const fresh = await readVisibleResource(() => dataExplorerAPI.getNodeChildren(engineId, locator))
        if (!fresh) return null
        this.normalizeResourceSubtree(fresh)
        fresh.loaded = true
        await readVisibleChildren(engineId, fresh)
        if (fresh.hasChildren && expanded.has(locator)) nextExpanded.add(fresh.locator)
        return fresh
      }
      const readVisibleChildren = async (engineId, node) => {
        node.children = (await Promise.all((node.children || []).map(child => readVisibleBranch(engineId, child)))).filter(Boolean)
        node.hasChildren = node.children.length > 0
      }

      await Promise.all(engines.map(async engine => {
        const engineId = engine.id
        const placeholder = engineRootLocator(engine)
        const oldRoot = previousTrees[engineId]?.locator || placeholder
        const rootExpanded = expanded.has(oldRoot) || expanded.has(placeholder)
        if (!rootExpanded && engineId !== selectionEngineId) return
        checkedRoots.add(engineId)
        const root = await readVisibleResource(() => dataExplorerAPI.getTree(engineId, 1))
        if (!root) return
        this.normalizeResourceSubtree(root)
        root.loaded = true
        await readVisibleChildren(engineId, root)
        if (rootExpanded && root.hasChildren) nextExpanded.add(root.locator)
        trees[engineId] = root
        depths[engineId] = 1
      }))

      let previousLocator
      let selected
      do {
        previousLocator = this.selectedLocator
        selected = null
        if (!previousLocator) break
        const loc = parseLocator(previousLocator)
        const engine = engines.find(({ id }) => id === loc?.engineId)
        if (engine) {
          const tree = trees[engine.id]
          selected = previousLocator === engineRootLocator(engine) ? tree : findResourcePath(tree, resourceIdentity(previousLocator)).at(-1)
          const checkedSelection = checkedRoots.has(engine.id) && (!tree ||
            (previousLocator === initialSelection && selectionPath.length > 0))
          if (!selected && !checkedSelection && (loc.nodeId || loc.itemId)) {
            // 上下文选择不一定已进入树，例如从右侧详情打开的资源。
            // 只校验精确身份，不把祖先链混回刚重查过的分支。
            const facts = await readVisibleResource(() => dataExplorerAPI.getTreeAncestors(engine.id, previousLocator))
            selected = facts?.ancestors?.at(-1) || null
          }
        }
      } while (previousLocator !== this.selectedLocator)

      // 一次性替换快照。旧的根、子节点、祖先和搜索请求不能再写回缓存。
      this.treeRevision += 1
      nodeLoadRequests.delete(toRaw(this))
      this.engineTrees = trees
      this.engineTreeDepths = depths
      this.nodeChildrenCache = {}
      this.searchResultsCache = {}
      this.expandedLocators = nextExpanded
      if (previousLocator && !selected) {
        this.reset()
      } else if (selected) {
        this.selectedLocator = selected.locator
        this.selectedNodeContext = findNodeByLocator(trees[parseLocator(selected.locator)?.engineId], selected.locator) ? null : selected
      }
      return { previousLocator, locator: this.selectedLocator }
    },

    /**
     * 加载资源树（懒加载某个引擎的内容）
     * @param {number} engineId - 引擎 ID
     * @param {number} expandDepth - 展开深度
     *   - 2: 只加载到目录层（bucket + directory），适合初始加载
     *   - -1: 加载所有深度（包括对象），用于完整视图
     * @param {boolean} forceRefresh - 是否强制刷新（忽略缓存）
     */
    async loadTree(engineId, expandDepth = 2, forceRefresh = false) {
      const revision = this.treeRevision
      const cachedDepth = this.engineTreeDepths[engineId] || 0

      // 如果已经加载过，且当前缓存深度 >= 需要的深度，直接返回缓存
      const cacheDepthMatches = depthCovers(cachedDepth, expandDepth)
      if (!forceRefresh && this.engineTrees[engineId] && cacheDepthMatches) {
        return this.engineTrees[engineId]
      }

      this.loadingEngineIds = {
        ...this.loadingEngineIds,
        [engineId]: Number(this.loadingEngineIds[engineId] || 0) + 1
      }
      const requestSeq = (this.engineTreeRequestSeq[engineId] || 0) + 1
      this.engineTreeRequestSeq = {
        ...this.engineTreeRequestSeq,
        [engineId]: requestSeq
      }

      try {
        const response = await dataExplorerAPI.getTree(engineId, expandDepth)
        if (revision !== this.treeRevision) return this.engineTrees[engineId] || null
        // 后端直接返回 tree 对象（符合 API 规范）
        // API 客户端的 extractData 已提取了 response.data
        const tree = response

        const engine = this.engines.find(e => e.id === engineId)
        if (tree) {
          this.normalizeResourceSubtree(tree)
        }
        if (engine && tree) {
          tree.engineId = tree.engineId || engine.id
          tree.engineType = tree.engineType || engine.engine_type
          tree.engineName = tree.engineName || engine.name
          tree.loaded = true
        }

        const latestSeq = this.engineTreeRequestSeq[engineId]
        const currentDepth = this.engineTreeDepths[engineId] || 0
        const responseIsStale = requestSeq !== latestSeq
        const responseImprovesCache = depthRank(expandDepth) > depthRank(currentDepth)
        const responseDowngradesCache = !forceRefresh && this.engineTrees[engineId] && depthCovers(currentDepth, expandDepth) && !responseImprovesCache
        if (responseIsStale || responseDowngradesCache) {
          return this.engineTrees[engineId] || tree
        }

        // 存储到引擎树缓存中
        this.engineTrees[engineId] = tree
        this.engineTreeDepths[engineId] = expandDepth

        return tree
      } catch (error) {
        if (revision !== this.treeRevision) return this.engineTrees[engineId] || null
        console.error('加载资源树失败:', error)
        throw error
      } finally {
        const count = Number(this.loadingEngineIds[engineId] || 0) - 1
        if (count > 0) {
          this.loadingEngineIds = {
            ...this.loadingEngineIds,
            [engineId]: count
          }
        } else {
          const { [engineId]: _done, ...rest } = this.loadingEngineIds
          this.loadingEngineIds = rest
        }
      }
    },

    async scanNode(locator, scanDepth, hooks = {}) {
      this.refreshingLocators.set(locator, scanDepth)

      try {
        const loc = parseLocator(locator)
        const engine = this.engines.find(entry => Number(entry.id) === Number(loc.engineId))
        const response = scanDepth === 'deep'
          ? await dataExplorerAPI.deepScanNode(loc.engineId, locator, engine?.engine_type)
          : await dataExplorerAPI.refreshNode(loc.engineId, locator)
        const payload = response?.data || response
        const result = scanDepth === 'deep' ? { run: payload } : payload
        const run = result?.run || result?.data?.run
        if (run) {
          this.scanExecutions[locator] = run
          notifyRefreshHook(hooks.onSubmitted, run)
          result.run = await waitForScanRun(run, {
            ...hooks,
            onProgress: (execution) => {
              this.scanExecutions[locator] = execution
              notifyRefreshHook(hooks.onProgress, execution)
            }
          })
          this.scanExecutions[locator] = result.run
          if (CANCELLED_SCAN_STATUSES.has(result.run.status)) {
            notifyRefreshHook(hooks.onCancelled, result.run)
            try {
              await this.loadNodeChildren(locator, true)
            } catch (error) {
              console.error('取消扫描后回读节点事实失败:', error)
            }
            return { ...result, cancelled: true }
          }
          notifyRefreshHook(hooks.onScanCompleted, result.run)
        }

        await this.loadNodeChildren(locator, true)

        return result
      } catch (error) {
        if (error.execution) {
          this.scanExecutions[locator] = error.execution
          try {
            await this.loadNodeChildren(locator, true)
          } catch (reloadError) {
            console.error('扫描失败后回读节点事实失败:', reloadError)
          }
        }
        console.error('刷新节点失败:', error)
        throw error
      } finally {
        this.refreshingLocators.delete(locator)
      }
    },

    /**
     * 刷新节点并重载目标节点的直接子资源。
     */
    async refreshNode(locator, hooks = {}) {
      return await this.scanNode(locator, 'basic', hooks)
    },

    async deepScanNode(locator, hooks = {}) {
      return await this.scanNode(locator, 'deep', hooks)
    },

    /**
     * 刷新数据项元数据，数据预览由当前视图按需读取。
     */
    async refreshItem(locator, settings = {}) {
      this.refreshingLocators.set(locator, 'deep')

      try {
        const loc = parseLocator(locator)
        const response = await client.post(`/manager/engines/${loc.engineId}/items/refresh`, Object.keys(settings).length ? settings : null, {
          params: { locator }
        })

        return response
      } catch (error) {
        console.error('刷新数据项失败:', error)
        throw error
      } finally {
        this.refreshingLocators.delete(locator)
      }
    },

    /**
     * 重读当前预览，容器索引与当前子项按同一读取流程更新。
     */
    async reloadPreview() {
      if (!this.selectedLocator) return null
      const selection = {
        childName: this.selectedChildName,
        childKey: this.selectedChildKey,
        refPath: this.selectedRefPath,
        nestedChildPath: this.selectedNestedChildPath,
        page: this.pagination.page
      }
      return this.loadPreview(
        this.selectedLocator, selection.page, '',
        selection.childName ? '' : selection.refPath,
        selection.childName ? '' : selection.nestedChildPath,
        '', null, selection
      )
    },

    /**
     * 加载预览数据
     */
    async loadPreview(locator, page = 1, childName = '', refPath = '', nestedChildPath = '', childKey = '', graphSample = null, containerSelection = null) {
      if (this.datasetSelection?.locator !== locator) this.datasetSelection = null
      const normalizedChildName = childName || ''
      const normalizedChildKey = childKey || normalizedChildName
      const normalizedRefPath = refPath || ''
      const normalizedNestedChildPath = nestedChildPath || ''
      const isChildPreview = Boolean(normalizedChildName)
      const requestSeq = isChildPreview ? ++this.childPreviewRequestSeq : ++this.previewRequestSeq
      const isCurrentRequest = () => (
        requestSeq === (isChildPreview ? this.childPreviewRequestSeq : this.previewRequestSeq) &&
        this.selectedLocator === locator &&
        this.selectedChildName === normalizedChildName &&
        this.selectedChildKey === normalizedChildKey &&
        this.selectedRefPath === normalizedRefPath &&
        this.selectedNestedChildPath === normalizedNestedChildPath
      )

      this.selectedLocator = locator
      this.pagination.page = page
      this.selectedChildName = normalizedChildName
      this.selectedChildKey = normalizedChildKey
      this.selectedRefPath = normalizedRefPath
      this.selectedNestedChildPath = normalizedNestedChildPath
      this.previewError = null
      if (isChildPreview) {
        this.activeChildPreviewData = null
        this.childPreviewLoading = true
      } else {
        this.childPreviewRequestSeq += 1
        this.previewLoading = true
        this.childPreviewLoading = false
        this.previewData = null
        this.activeChildPreviewData = null
      }

      try {
        const params = {
          locator,
          page,
          page_size: this.pagination.pageSize,
          ...requestTablePage(this.tablePageHistory, locator, this.pagination.pageSize, page)
        }
        if (this.datasetSelection && !isChildPreview) {
          params.dataset_part = this.datasetSelection.part
        }
        if (normalizedChildName) {
          params.child_name = normalizedChildName
        }
        if (normalizedRefPath) {
          params.ref_path = normalizedRefPath
        }
        if (normalizedNestedChildPath) {
          params.nested_child_path = normalizedNestedChildPath
        }
        if (graphSample && typeof graphSample === 'object') {
          if (graphSample.kind) {
            params.graph_sample_kind = graphSample.kind
          }
          if (Array.isArray(graphSample.labels) && graphSample.labels.length) {
            params.graph_node_labels = graphSample.labels.join(',')
          }
          if (graphSample.type) {
            params.graph_relationship_type = graphSample.type
          }
          if (Array.isArray(graphSample.fromLabels) && graphSample.fromLabels.length) {
            params.graph_from_labels = graphSample.fromLabels.join(',')
          }
          if (Array.isArray(graphSample.toLabels) && graphSample.toLabels.length) {
            params.graph_to_labels = graphSample.toLabels.join(',')
          }
        }
        const early = this.locatedFile?.takePreview(params)
        if (!early && !isChildPreview) this.discardLocatedFile()
        const response = await (early || client.get('/manager/preview', { params }))
        // 后端返回 PreviewResult: { preview_type, data, metadata }。
        // createAPIClient 已经抽取过 HTTP response.data，这里只在确实存在 PreviewResult.data 时再拆包。
        const preview = response?.preview_type && response?.data ? response.data : (response?.data || response)
        if (isChildPreview) {
          if (!isCurrentRequest()) {
            return null
          }
          this.activeChildPreviewData = preview
          return preview
        }
        if (!isCurrentRequest()) {
          return null
        }
        rememberTablePage(this.tablePageHistory, page, preview)
        this.previewData = preview
        const defaultChild = this.defaultContainerChildName(preview)
        if (defaultChild) {
          const children = preview.object.content.json.children || []
          const retainedChild = containerSelection?.childName && children.some(child => (
            (child.key || child.name || child.table) === containerSelection.childKey
          ))
          if (retainedChild) {
            await this.loadPreview(locator, containerSelection.page, containerSelection.childName,
              containerSelection.refPath, containerSelection.nestedChildPath, containerSelection.childKey)
          } else {
            await this.loadPreview(locator, 1, defaultChild)
          }
        }
        return this.previewData
      } catch (error) {
        if (!isCurrentRequest()) return null
        this.previewError = previewFailureFromError(error)
        if (this.previewError.timeoutReason) return null
        console.error('加载预览失败:', error)
        throw error
      } finally {
        if (isChildPreview) {
          if (requestSeq === this.childPreviewRequestSeq) {
            this.childPreviewLoading = false
          }
        } else {
          if (requestSeq === this.previewRequestSeq) {
            this.previewLoading = false
          }
        }
      }
    },

    async selectDatasetPart(part) {
      if (!this.selectedLocator || !this.previewData?.dataset_part || !['edges', 'nodes'].includes(part)) return
      this.datasetSelection = { locator: this.selectedLocator, part }
      await this.loadPreview(this.selectedLocator, 1)
    },

    defaultContainerChildName(preview) {
      const content = preview?.object?.content
      const kind = String(content?.kind || '').toLowerCase()
      const json = content?.json || content?.JSON || {}
      if (!json || typeof json !== 'object') {
        return ''
      }
      if (kind !== 'container') {
        return ''
      }
      const explicit = json.active_child || json.default_child
      const children = Array.isArray(json.children) ? json.children : []
      const firstNamedChild = children.find(child => child?.key || child?.name || child?.table || child?.table_name || child?.tableName)
      const selectedChild = explicit
        ? children.find(child => child?.name === explicit || child?.key === explicit)
        : firstNamedChild
      // Array content requires leading indices and an XY window, never a bare child read.
      if (selectedChild?.child_kind === 'array') return ''
      if (explicit) return explicit
      return firstNamedChild?.key || firstNamedChild?.name || firstNamedChild?.table || firstNamedChild?.table_name || firstNamedChild?.tableName || ''
    },

    /**
     * 选择节点
     */
    selectNode(locator) {
      this.cancelLocatorReveal()
      this.selectedLocator = locator
      this.selectedNodeContext = null
    },

    selectNodeContext(node, locator = '') {
      this.cancelLocatorReveal()
      const nodeLocator = locator || node?.locator || node?.id || ''
      this.selectedLocator = nodeLocator || null
      this.selectedNodeContext = node && nodeLocator
        ? {
            ...node,
            id: node.id || nodeLocator,
            locator: nodeLocator
          }
        : null
    },

    /**
     * 展开节点
     */
    expandNode(locator) {
      // 使用替换 Set 的方式确保响应式更新
      this.expandedLocators = new Set([...this.expandedLocators, locator])
    },

    /**
     * 折叠节点
     */
    collapseNode(locator) {
      // 使用替换 Set 的方式确保响应式更新
      // 同时移除当前节点及其所有子节点的展开状态
      const normalizeLocatorPath = (value) => {
        if (!value || typeof value !== 'string') return ''
        return value.split('?')[0] || ''
      }

      const targetPath = normalizeLocatorPath(locator)
      if (!targetPath) {
        this.expandedLocators = new Set(this.expandedLocators)
        return
      }

      const newSet = new Set()
      const descendantPrefix = targetPath.endsWith('/') ? targetPath : `${targetPath}/`
      for (const key of this.expandedLocators) {
        if (!key || typeof key !== 'string') continue

        const currentPath = normalizeLocatorPath(key)
        // 仅保留不在目标节点子树内的展开键
        if (currentPath !== targetPath && !currentPath.startsWith(descendantPrefix)) {
          newSet.add(key)
        }
      }
      this.expandedLocators = newSet
    },

    /**
     * 重置状态
     */
    reset() {
      this.tablePageHistory = {}
      this.cancelLocatorReveal()
      this.selectedLocator = null
      this.selectedNodeContext = null
      this.clearPreview()
    },

    /**
     * 清空依赖实时引擎访问的预览状态，同时保留当前资源树和选择身份。
     */
    clearPreview() {
      this.discardLocatedFile()
      this.datasetSelection = null
      this.selectedChildName = ''
      this.selectedChildKey = ''
      this.selectedRefPath = ''
      this.selectedNestedChildPath = ''
      this.previewData = null
      this.previewError = null
      this.activeChildPreviewData = null
      this.previewLoading = false
      this.childPreviewLoading = false
      this.previewRequestSeq += 1
      this.childPreviewRequestSeq += 1
      this.pagination.page = 1
    },

    /**
     * 增量加载节点子节点（新增）
     * @param {string} locator - 父节点的 ResourceLocator URI
     * @param {boolean} forceRefresh - 是否回读目标及祖先事实（不触发扫描）
     */
    loadNodeChildren(locator, forceRefresh = false) {
      // Pinia 开发工具会为每次 action 创建不同的 this Proxy。
      // 在稳定的原始 Store 上合并展开与详情选择发起的同一请求。
      const requestOwner = toRaw(this)
      let requests = nodeLoadRequests.get(requestOwner)
      if (!requests) {
        requests = new Map()
        nodeLoadRequests.set(requestOwner, requests)
      }
      if (!forceRefresh && requests.has(locator)) return requests.get(locator)
      const request = this.fetchNodeChildren(locator, forceRefresh).finally(() => {
        if (requests.get(locator) === request) requests.delete(locator)
      })
      requests.set(locator, request)
      return request
    },

    async fetchNodeChildren(locator, forceRefresh) {
      const loc = parseLocator(locator)
      const revision = this.treeRevision
      const requestSeq = (this.nodeChildrenRequestSeq[locator] || 0) + 1
      this.nodeChildrenRequestSeq[locator] = requestSeq
      const current = () => this.treeRevision === revision && this.nodeChildrenRequestSeq[locator] === requestSeq
      const cache = !forceRefresh && this.nodeChildrenCache[locator]
      const cached = cache && Date.now() - cache.timestamp < this.cacheConfig.maxAge

      try {
        if (forceRefresh) {
          // 上传、导入和扫描都可能改变整个祖先链的统计；不能只更新当前目录。
          const { chain } = await this.loadAncestorFacts(locator, { current })
          if (!current()) return this.nodeChildrenCache[locator]?.children || []
          for (const ancestor of chain) {
            delete this.nodeChildrenCache[ancestor.locator]
          }
        }
        // 3. 调用后端 API
        const response = cached
          ? { children: cache.children }
          : await dataExplorerAPI.getNodeChildren(loc.engineId, locator)
        if (!current()) return this.nodeChildrenCache[locator]?.children || []
        // API 客户端已经通过 extractData 提取了 response.data。
        // 后端返回当前节点的权威事实及其直接子资源。
        let children = response.children || []

        if (response?.locator) {
          this.normalizeResourceSubtree(response)
        } else if (children.length > 0) {
          children.forEach(child => this.normalizeResourceSubtree(child))
        }

        // 直接子资源响应不包含孙辈事实；保留仍存在容器的已加载子树。
        const currentParent = findNodeByLocator(this.engineTrees[loc.engineId], locator)
        children = mergeDirectChildren(currentParent, children)

        // 4. 更新缓存
        this.nodeChildrenCache[locator] = {
          children,
          timestamp: cached ? cache.timestamp : Date.now()
        }

        // 5. 更新引擎树（增量更新）
        if (this.engineTrees[loc.engineId]) {
          const parentFacts = response?.locator ? { ...response } : {}
          const updated = this.updateTreeNode(this.engineTrees[loc.engineId], locator, {
            ...parentFacts,
            children,
            loaded: true,
            hasChildren: children.length > 0 || response?.hasChildren === true
          })

          if (updated) {
            // 深度克隆引擎树，确保 Vue 3 响应式系统检测到所有层级的变化
            this.engineTrees = {
              ...this.engineTrees,
              [loc.engineId]: deepCloneTree(this.engineTrees[loc.engineId])
            }
          }
        }

        return children
      } catch (error) {
        if (!current()) return this.nodeChildrenCache[locator]?.children || []
        console.error('增量加载子节点失败:', error)
        throw error
      }
    },

    // 定位与强制重载共用同一事实合并路径；本动作不改变选择或展开状态。
    async loadAncestorFacts(locator, { current = () => true, includeChildren = false, enginesReady } = {}) {
      const revision = this.treeRevision
      const loc = parseLocator(locator)
      if (!loc?.engineId) {
        throw new Error('invalid locator')
      }
      if (!loc.itemId && !loc.nodeId) {
        throw new Error('locator requires node_id or item_id')
      }

      if (!current() || revision !== this.treeRevision) return { chain: [], merged: null }
      const engineSeq = this.engineTreeRequestSeq[loc.engineId]
      const nodeSeq = includeChildren ? { ...this.nodeChildrenRequestSeq } : null
      const request = includeChildren
        ? dataExplorerAPI.getTreeAncestors(loc.engineId, locator, { includeChildren })
        : dataExplorerAPI.getTreeAncestors(loc.engineId, locator)
      const [response] = await Promise.all([request, enginesReady])
      if (!current() || revision !== this.treeRevision) return { response, chain: [], merged: null }
      const chain = Array.isArray(response?.ancestors) ? response.ancestors : []
      if (chain.length === 0) {
        throw new Error('ancestor chain is empty')
      }

      const expanded = includeChildren && chain.length > 1 && chain[0].children?.length > 0
      if (expanded) {
        // 在定位开始后触发的同路径刷新优先，不能用较早的响应覆盖新统计。
        if (engineSeq !== this.engineTreeRequestSeq[loc.engineId] ||
            chain.some(node => nodeSeq[node.locator] !== this.nodeChildrenRequestSeq[node.locator])) {
          return { response, chain: [], merged: null }
        }
        // 仅沿途父级携带完整直接子项，目标及旁支仍按需展开。
        if (!chain.slice(0, -1).every((parent, index) =>
          parent.children?.some(child => child.locator === chain[index + 1].locator))) {
          throw new Error('incomplete resource tree path')
        }
      } else if (!this.engineTrees[loc.engineId]) {
        await this.loadTree(loc.engineId, 1)
        if (!current() || revision !== this.treeRevision) return { response, chain: [], merged: null }
      }

      const engine = this.engines.find(e => e.id === loc.engineId)
      chain.forEach(node => this.normalizeResourceSubtree(node))

      const merged = mergeAncestorChainIntoResourceTree(
        this.engineTrees[loc.engineId] ? [this.engineTrees[loc.engineId]] : [],
        expanded ? chain.map(node => ({ ...node, children: [] })) : chain,
        { engine, parseLocator }
      )
      if (expanded) {
        // 同一轮合并更新路径的各级列表，避免旧目录请求随后覆盖新快照。
        this.engineTreeRequestSeq[loc.engineId] = (this.engineTreeRequestSeq[loc.engineId] || 0) + 1
        const timestamp = Date.now()
        for (let i = merged.path.length - 2; i >= 0; i--) {
          const parent = merged.path[i]
          const next = merged.path[i + 1]
          const key = parent.locator
          const children = mergeDirectChildren(parent, chain[i].children)
            .map(child => child.locator === next.locator ? next : child)
          parent.loaded = true
          parent.children = children
          this.nodeChildrenRequestSeq[key] = (this.nodeChildrenRequestSeq[key] || 0) + 1
          this.nodeChildrenCache[key] = { children: chain[i].children, timestamp }
        }
      }
      this.engineTrees = {
        ...this.engineTrees,
        [loc.engineId]: deepCloneTree(merged.path[0] || merged.nodes[0])
      }
      this.engineTreeDepths[loc.engineId] = Math.max(Number(this.engineTreeDepths[loc.engineId] || 0), 1)

      return { response, chain, merged, expanded }
    },

    discardLocatedFile() {
      this.locatedFile?.discard()
      this.locatedFile = null
    },

    cancelLocatorReveal() {
      this.selectionRequestSeq += 1
    },

    /**
     * 根据 locator 展开资源树并选中目标节点。
     * 后端负责返回 catalog root 到目标自身的事实链，前端只合并树节点。
     */
    async revealLocator(locator, { enginesReady, signal, prepare } = {}) {
      const requestSeq = ++this.selectionRequestSeq
      const revision = this.treeRevision
      const current = () => !signal?.aborted && revision === this.treeRevision && requestSeq === this.selectionRequestSeq
      const preparation = prepare?.(current)
      if (preparation) signal?.addEventListener('abort', preparation.discard, { once: true })
      let prepared = false
      try {
        const loc = parseLocator(locator)
        const { response, chain, merged, expanded: childrenIncluded } = await this.loadAncestorFacts(locator, {
          current, includeChildren: true, enginesReady
        })
        if (!current() || !merged) return null

        const expanded = new Set(this.expandedLocators)
        for (const nodeLocator of merged.expandedKeys) {
          expanded.add(nodeLocator)
        }
        this.expandedLocators = expanded

        // 只有路径事实时仍需补齐各级列表，不能将路径误标为已加载。
        const parents = childrenIncluded ? [] : merged.path.slice(0, -1).map(node => node.locator || node.id).filter(Boolean)
        for (let i = 0; i < parents.length; i += REVEAL_BATCH_SIZE) {
          const batch = parents.slice(i, i + REVEAL_BATCH_SIZE)
          await Promise.all(batch.map(parent => this.loadNodeChildren(parent)))
          if (!current()) return null
        }

        const mergedTarget = merged.target || chain[chain.length - 1]
        const targetLocator = response?.target_locator || mergedTarget.locator || mergedTarget.id || locator
        const target = findNodeByLocator(this.engineTrees[loc.engineId], targetLocator) || mergedTarget
        // Hand off before selecting. The panel watches the locator immediately.
        const file = preparation?.take(targetLocator)
        if (file) {
          this.locatedFile = markRaw(file)
          prepared = true
        }
        this.selectNodeContext(target, targetLocator)

        return {
          prepared,
          locator: targetLocator,
          node: target,
          path: merged.path.length ? merged.path : chain,
          response
        }
      } catch (error) {
        if (!current()) return null
        throw error
      } finally {
        if (preparation) {
          signal?.removeEventListener('abort', preparation.discard)
          if (!prepared) preparation.discard()
        }
      }
    },

    /**
     * 搜索资源树节点（新增）
     * @param {number} engineId - 引擎 ID
     * @param {string} keyword - 搜索关键词
     * @param {string[]|null} nodeTypes - 节点类型过滤（可选）
     * @param {number} limit - 返回数量限制
     */
    async searchNodes(engineId, keyword, nodeTypes = null, limit = 50) {
      if (!keyword || keyword.length < 2) {
        return []
      }

      // 生成缓存 key
      const revision = this.treeRevision
      const cacheKey = `${engineId}:${keyword}:${nodeTypes?.join(',') || ''}:${limit}`

      // 检查缓存
      if (this.searchResultsCache[cacheKey]) {
        const cache = this.searchResultsCache[cacheKey]
        if (Date.now() - cache.timestamp < this.cacheConfig.maxAge) {
          return cache.results
        }
      }

      try {
        const params = { q: keyword, limit }
        if (nodeTypes) {
          params.node_types = Array.isArray(nodeTypes) ? nodeTypes.join(',') : nodeTypes
        }

        const response = await dataExplorerAPI.searchNodes(engineId, keyword, nodeTypes, limit)
        if (revision !== this.treeRevision) return []
        // API 客户端已经通过 extractData 提取了 response.data
        // 后端返回 { keyword: ..., total: ..., results: [...] }
        const rawResults = response.results || []
        const results = rawResults.map((node) => this.toSearchResult(node, keyword))
        const total = response.total || 0

        // 更新缓存
        this.searchResultsCache[cacheKey] = {
          results,
          total,
          timestamp: Date.now()
        }

        return results
      } catch (error) {
        if (revision !== this.treeRevision) return []
        console.error('搜索节点失败:', error)
        throw error
      }
    },

    toSearchResult(node, keyword = '') {
      if (node?.node) {
        return node
      }

      const path = this.buildSearchResultPath(node)
      return {
        node,
        path,
        match_type: this.getSearchMatchType(node?.label, keyword),
        score: this.getSearchScore(node?.label, keyword)
      }
    },

    buildSearchResultPath(node) {
      const loc = parseLocator(node?.locator || node?.id)
      if (loc?.path?.length) {
        return loc.path.map(label => ({ label }))
      }

      const fullName = node?.metadata?.full_name
      if (typeof fullName === 'string' && fullName.trim()) {
        return fullName
          .split(/[/.]/)
          .filter(Boolean)
          .map(label => ({ label }))
      }

      return node?.label ? [{ label: node.label }] : []
    },

    getSearchMatchType(label = '', keyword = '') {
      const normalizedLabel = String(label || '').toLowerCase()
      const normalizedKeyword = String(keyword || '').toLowerCase()
      if (!normalizedLabel || !normalizedKeyword) {
        return 'contains'
      }
      if (normalizedLabel === normalizedKeyword) {
        return 'exact'
      }
      if (normalizedLabel.startsWith(normalizedKeyword)) {
        return 'prefix'
      }
      return 'contains'
    },

    getSearchScore(label = '', keyword = '') {
      const matchType = this.getSearchMatchType(label, keyword)
      if (matchType === 'exact') return 1
      if (matchType === 'prefix') return 0.9
      return 0.75
    },

    /**
     * 更新树节点（辅助方法）
     * 在树中查找指定 locator 的节点并更新其属性
     * @param {Object} tree - 树根节点
     * @param {string} locator - 要更新的节点 locator
     * @param {Object} updates - 要更新的属性
     */
    updateTreeNode(tree, locator, updates) {
      if (!tree || !locator) return false

      if (tree.locator === locator) {
        // 找到目标节点，用新对象替换属性，触发 Vue 3 响应式
        Object.assign(tree, updates)
        return true
      }

      // 递归查找子节点，找到后替换父节点的 children 数组（触发响应式）
      if (tree.children && tree.children.length > 0) {
        for (let i = 0; i < tree.children.length; i++) {
          const child = tree.children[i]
          if (child.locator === locator) {
            // 直接替换数组元素为新对象，触发 Vue 3 响应式
            tree.children[i] = { ...child, ...updates }
            return true
          }
          if (this.updateTreeNode(child, locator, updates)) {
            return true
          }
        }
      }

      return false
    },

    /**
     * 规范化资源子树的展开事实。引擎上下文只属于 catalog 根节点，
     * 普通资源通过 locator 中的 engine ID 关联所属引擎。
     * @param {Object} tree - 资源子树根节点
     */
    normalizeResourceSubtree(tree) {
      if (!tree) return

      delete tree.engineId
      delete tree.engineType
      delete tree.engineName
      delete tree.engine_id
      delete tree.engine_type
      delete tree.engine_name
      tree.hasChildren = hasExpandableChildren(tree)

      if (tree.children && tree.children.length > 0) {
        for (const child of tree.children) {
          this.normalizeResourceSubtree(child)
        }
      }
    },

  }
})

/**
 * 深度克隆树节点（用于触发 Vue 3 响应式更新）
 */
function deepCloneTree(node) {
  if (!node) return node
  return {
    ...node,
    children: node.children ? node.children.map(deepCloneTree) : []
  }
}

// 直接子项以本次可见列表为准，只保留仍可展开的同一节点下已加载的后代。
function mergeDirectChildren(parent, children) {
  const existing = new Map((parent?.children || []).map(child => [child.locator || child.id, child]))
  return children.map(child => {
    const previous = existing.get(child.locator || child.id)
    return previous && child.hasChildren ? mergeResourceNodeFacts(previous, child) : child
  })
}

function depthRank(depth) {
  return depth === -1 ? Number.MAX_SAFE_INTEGER : Number(depth || 0)
}

function depthCovers(cachedDepth, requiredDepth) {
  return cachedDepth === -1 || (requiredDepth !== -1 && Number(cachedDepth || 0) >= Number(requiredDepth || 0))
}

/**
 * 在树中查找节点（通过 locator）
 */
function findNodeByLocator(tree, locator) {
  if (!tree || !locator) return null

  if (tree.locator === locator) {
    return tree
  }

  if (tree.children && tree.children.length > 0) {
    for (const child of tree.children) {
      const found = findNodeByLocator(child, locator)
      if (found) return found
    }
  }

  return null
}

function resourceIdentity(locator) {
  if (!locator) return ''
  const loc = parseLocator(locator)
  if (loc?.itemId) return `${loc.engineId}:item:${loc.itemId}`
  if (loc?.nodeId) return `${loc.engineId}:node:${loc.nodeId}`
  return locator
}

function findResourcePath(node, identity) {
  if (!node || !identity) return []
  if (resourceIdentity(node.locator) === identity) return [node]
  for (const child of node.children || []) {
    const path = findResourcePath(child, identity)
    if (path.length) return [node, ...path]
  }
  return []
}

async function readVisibleResource(read) {
  try {
    return await read()
  } catch (error) {
    if ([403, 404].includes(error.response?.status)) return null
    throw error
  }
}

function delay(ms) {
  return new Promise(resolve => window.setTimeout(resolve, ms))
}

function notifyRefreshHook(hook, payload) {
  if (typeof hook === 'function') {
    hook(payload)
  }
}

function scanRunIDOf(run) {
  return run?.execution_id || run?.executionId || run?.id || ''
}

async function waitForScanRun(run, hooks = {}) {
  const runID = scanRunIDOf(run)
  if (!runID) {
    return run
  }

  let latest = run
  notifyRefreshHook(hooks.onProgress, latest)
  while (true) {
    latest = await client.get(`/meta/executions/${runID}`)
    notifyRefreshHook(hooks.onProgress, latest)
    const status = String(latest?.status || '').toLowerCase()
    if (SUCCESS_SCAN_STATUSES.has(status) || CANCELLED_SCAN_STATUSES.has(status)) {
      return latest
    }
    if (FAILED_SCAN_STATUSES.has(status)) {
      const error = new Error('scan execution failed')
      error.execution = latest
      throw error
    }
    if (!ACTIVE_SCAN_STATUSES.has(status) && status) {
      return latest
    }
    await delay(SCAN_RUN_POLL_INTERVAL_MS)
  }
}
 

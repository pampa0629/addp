<template>
  <el-card shadow="never" class="preview-panel">
    <template #header>
      <div class="panel-header">
        <div class="header-left">
          <span class="header-title">{{ title }}</span>
          <el-tag
            v-if="selectedModel3DTilesResult && isQuickViewActive && currentItemFormatLabel"
            size="small"
            type="primary"
            effect="plain"
            class="current-item-format"
          >
            {{ currentItemFormatLabel }}
          </el-tag>
          <el-radio-group v-if="previewData?.dataset_part" size="small"
            :model-value="previewData.dataset_part" :disabled="loading"
            :aria-label="t('manager.explorer.networkPart')" @change="changeNetworkPart">
            <el-radio-button value="edges">{{ t('manager.explorer.networkEdges') }}</el-radio-button>
            <el-radio-button value="nodes">{{ t('manager.explorer.networkNodes') }}</el-radio-button>
          </el-radio-group>
          <!-- 表格空间信息 -->
          <div v-if="showTableInfo" class="table-info">
            <!-- 空间标签（带 tooltip）-->
            <el-tooltip
              v-if="hasGeometry"
              :content="spatialInfoTooltip"
              placement="bottom"
              :show-after="300"
              raw-content
            >
              <el-tag type="danger" size="small" class="info-badge">
                <el-icon><Location /></el-icon>
                {{ t('manager.explorer.spatial') }}
              </el-tag>
            </el-tooltip>
            <!-- 普通表标签 -->
            <el-tag v-else size="small" class="info-badge">
              <el-icon><Collection /></el-icon>
              {{ tableInfoLabel }}
            </el-tag>
            <!-- 总行数 / 预览行数 -->
            <el-tag v-if="tableTotal > 0" size="small" type="info">
              {{ tableTotalText }}
            </el-tag>
          </div>
          <!-- 对象存储元数据信息 -->
          <div v-if="showObjectInfo" class="object-info">
            <!-- 文件类型标签（带 tooltip 显示详细信息）-->
            <el-tooltip
              :content="objectMetadataTooltip"
              placement="bottom"
              :show-after="300"
              raw-content
            >
              <el-tag size="small" type="primary" class="info-badge clickable">
                {{ objectFileTypeLabel }}
              </el-tag>
            </el-tooltip>
          </div>
        </div>
        <div v-if="!isMetadataOnly && ((previewData && !store.previewError) || showDelimitedReadSettings)" class="panel-actions">
          <StaticTrajectoryPreview v-if="showStaticTrajectory" :key="selectedNode.locator" :load-table="loadStaticTrajectoryTable" />
          <ElevationProfilePreview v-if="showElevationProfile"
            :key="JSON.stringify([selectedNode.locator, store.selectedChildName])"
            :locator="selectedNode.locator" :child-name="store.selectedChildName" />
          <template v-if="showDelimitedReadSettings">
            <el-select v-model="csvEncoding" size="small" class="csv-encoding-select"
              :aria-label="t('manager.explorer.fileEncoding')" :disabled="refreshingPreviewItem">
              <el-option v-for="encoding in ['utf-8', 'gbk', 'gb18030', 'utf-16le', 'utf-16be']"
                :key="encoding" :value="encoding" :label="encoding.toUpperCase()" />
            </el-select>
            <el-select v-model="csvHasHeader" size="small" class="csv-header-select"
              :aria-label="t('manager.explorer.headerMode')" :disabled="refreshingPreviewItem">
              <el-option :value="true" :label="t('manager.explorer.firstRowHeader')" />
              <el-option :value="false" :label="t('manager.explorer.firstRowData')" />
            </el-select>
            <el-button size="small" :loading="refreshingPreviewItem"
              @click="handlePreviewAdvisoryRefresh({ encoding: csvEncoding, has_header: csvHasHeader })">
              {{ t('manager.explorer.applyReadSettingsRefresh') }}
            </el-button>
          </template>
          <!-- Markdown 渲染/原文切换按钮 -->
          <el-button
            v-if="isMarkdownContent"
            size="small"
            :type="markdownRawMode ? 'default' : 'primary'"
            @click="markdownRawMode = !markdownRawMode"
          >
            <el-icon><component :is="markdownRawMode ? View : Document" /></el-icon>
            {{ markdownRawMode ? t('manager.explorer.mdRendered') : t('manager.explorer.mdRaw') }}
          </el-button>

          <el-button
            v-if="isXMLContent"
            size="small"
            :type="xmlRawMode ? 'default' : 'primary'"
            @click="xmlRawMode = !xmlRawMode"
          >
            <el-icon><component :is="xmlRawMode ? View : Document" /></el-icon>
            {{ xmlRawMode ? t('manager.explorer.xmlFormatted') : t('manager.explorer.xmlRaw') }}
          </el-button>

          <!-- 向量化按钮 -->
          <el-button
            v-if="showVectorizeButton"
            size="small"
            type="success"
            @click="handleVectorize"
          >
            <el-icon><MagicStick /></el-icon>
            {{ vectorizeButtonText }}
          </el-button>
          <el-tag
            v-else-if="showVectorizedIndicator"
            size="small"
            type="success"
            class="vectorized-indicator"
          >
            <el-icon><Select /></el-icon>
            {{ t('manager.explorer.vectorized') }}
          </el-tag>

          <MAXConversionOptions
            v-if="showModel3DGLBGenerationAction && objectCanonicalFormat === 'max'"
            :key="selectedNode?.locator"
            v-model="model3DOptions"
            size="small"
          />
          <el-button
            v-if="showModel3DGLBGenerationAction"
            size="small"
            type="primary"
            :loading="model3DGLBGenerationLoading"
            @click="handleGenerateModel3DGLB"
          >
            <el-icon><MagicStick /></el-icon>
            {{ t('manager.explorer.generateModel3DGLB') }}
          </el-button>
          <el-button
            v-if="showGaussianSplatKSplatGenerationAction"
            size="small"
            type="primary"
            :loading="gaussianSplatKSplatGenerationLoading"
            @click="handleGenerateGaussianSplatKSplat"
          >
            <el-icon><MagicStick /></el-icon>
            {{ gaussianSplatKSplatActionText }}
          </el-button>
          <el-button
            v-if="showPointCloudCOPCGenerationAction"
            size="small"
            type="primary"
            :loading="pointCloudCOPCGenerationLoading"
            @click="handleGeneratePointCloudCOPC"
          >
            <el-icon><MagicStick /></el-icon>
            {{ t('manager.explorer.generatePointCloudCOPC') }}
          </el-button>
          <div v-if="selectedModel3DTilesResult && isQuickViewActive" class="model3d-tiles-format-switcher">
            <el-segmented
              v-if="readyModel3DTilesFormats.length > 1"
              v-model="selectedModel3DTilesFormat"
              :options="model3DTilesSegmentOptions"
              size="small"
            />
            <el-tag v-else size="small" type="primary" effect="plain">
              {{ model3DTilesQuickViewLabel(selectedModel3DTilesResult.target_format) }}
            </el-tag>
          </div>
          <el-dropdown
            v-if="model3DTilesFormats.length"
            trigger="click"
            :disabled="model3DTilesGenerationLoading"
            @command="handleGenerateModel3DTiles"
          >
            <el-button size="small" type="primary" :loading="model3DTilesGenerationLoading">
              <el-icon><MagicStick /></el-icon>
              {{ t('manager.explorer.generateModel3DTiles') }}
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item
                  v-for="item in model3DTilesFormats"
                  :key="item.target_format"
                  :command="item.target_format"
                  :disabled="!item.can_generate"
                >
                  <el-tooltip :disabled="!item.unavailable_reason" :content="model3DTilesUnavailableReason(item.unavailable_reason)" placement="left">
                    <span>{{ model3DTilesFormatLabel(item.target_format) }}</span>
                  </el-tooltip>
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>

          <el-button
            v-if="showVectorTileSetAction"
            size="small"
            type="primary"
            @click="handleGenerateVectorTileSet"
          >
            <el-icon><Grid /></el-icon>
            {{ t('manager.explorer.generateVectorTiles') }}
          </el-button>

          <!-- 空间快显 / 瓦片缓存入口 -->
          <div v-if="showQuickViewActions" class="quick-view-actions">
            <el-switch
              v-if="showMvtGridToggle"
              v-model="mvtGridVisible"
              size="small"
              class="mvt-grid-switch"
              :active-text="t('manager.spatialPreview.mvtGrid')"
            />
            <el-tag
              v-if="quickViewStatus?.can_use_quick_view"
              size="small"
              type="success"
              class="quick-view-status-badge"
            >
              <el-icon><Select /></el-icon>
            </el-tag>
            <el-tooltip
              v-else-if="showQuickViewUnavailableNotice"
              :content="quickViewUnavailableText"
              placement="bottom"
              :show-after="300"
            >
              <el-icon class="quick-view-status-icon is-info"><InfoFilled /></el-icon>
            </el-tooltip>
            <el-tooltip
              v-else-if="quickViewLoadError"
              :content="quickViewLoadError"
              placement="bottom"
              :show-after="300"
            >
              <el-icon class="quick-view-status-icon is-danger"><WarningFilled /></el-icon>
            </el-tooltip>
            <el-button
              v-if="showBackToBasicPreviewAction"
              size="small"
              :loading="quickViewActionLoading"
              @click="handleBackToBasicPreview"
            >
              {{ t('manager.spatialPreview.backToBasicPreview') }}
            </el-button>
            <el-button
              v-else-if="showSwitchQuickViewAction"
              size="small"
              type="primary"
              :loading="quickViewActionLoading"
              @click="handleSwitchQuickView"
            >
              {{ t('manager.spatialPreview.switchQuickView') }}
            </el-button>
            <el-button
              v-if="showRasterCOGGenerationAction"
              size="small"
              type="primary"
              :loading="rasterCOGGenerationLoading"
              @click="handleGenerateRasterCOG"
            >
              {{ t('manager.spatialPreview.generateRasterCOG') }}
            </el-button>
            <el-button
              v-else-if="showTileCacheGenerationAction"
              size="small"
              type="primary"
              :loading="quickViewActionLoading"
              @click="handleGenerateTileCache"
            >
              {{ t('manager.spatialPreview.generateTileCache') }}
            </el-button>
            <el-button
              v-if="showVectorMaterializedViewAction"
              size="small"
              type="warning"
              :loading="quickViewActionLoading"
              @click="handleVectorMaterializedView"
            >
              <el-icon><MagicStick /></el-icon>
              {{ t('manager.spatialPreview.optimizeQuickView') }}
            </el-button>
          </div>

          <ImageSegmentation v-if="canSegmentSelectedImage" :key="selectedNode.locator" :locator="selectedNode.locator" />

          <el-button v-if="offlineModelUrl" size="small" @click="previewEmbedded = !previewEmbedded">
            {{ t(previewEmbedded ? 'manager.explorer.showSource' : 'manager.explorer.previewEmbedded') }}
          </el-button>

          <!-- 下载按钮 -->
          <el-tooltip
            v-if="showDownloadControl && downloadDisabled && downloadTip"
            :content="downloadTip"
            placement="bottom"
          >
            <span>
              <el-button
                size="small"
                type="primary"
                :loading="downloading"
                :disabled="true"
              >
                <el-icon><Download /></el-icon>
                {{ t('manager.explorer.downloadPage') }}
              </el-button>
            </span>
          </el-tooltip>
          <el-button
            v-if="showDownloadControl && !downloadDisabled"
            size="small"
            type="primary"
            :loading="downloading"
            @click="handleDownload"
          >
            <el-icon><Download /></el-icon>
            {{ t('manager.explorer.downloadPage') }}
          </el-button>
          <el-button
            v-if="showExportControl"
            size="small"
            type="primary"
            :loading="exporting"
            @click="openExportDialog"
          >
            <el-icon><Download /></el-icon>
            {{ t('manager.explorer.exportData') }}
          </el-button>
        </div>
      </div>
    </template>

    <!-- 请求失败不是空数据；持久展示直到重新请求或改选资源。 -->
    <PreviewFailure v-if="store.previewError" :failure="store.previewError" />

    <!-- 无选择节点 -->
    <div v-else-if="!selectedNode" class="empty-state">
      <el-empty :description="t('manager.explorer.selectDataToPreview')" />
    </div>

    <!-- 等待预览响应或暂无预览数据 -->
    <div v-else-if="!previewData && !showQuickViewRenderer && !showModel3DTaskPrompt" class="empty-state">
      <p v-if="loading" role="status" data-testid="preview-loading">{{ t('common.loading') }}</p>
      <el-empty v-else :description="emptyDescription" />
    </div>

    <div v-else-if="isMetadataOnly" class="empty-state" data-testid="metadata-only-preview" role="status">
      <el-empty :description="t('manager.explorer.metadataOnlyTitle')">
        <p>{{ t('manager.explorer.metadataOnlyDescription') }}</p>
      </el-empty>
    </div>

    <GIMInventory v-else-if="previewData?.preview_kind === 'gim_inventory'" :data="previewData" />

    <div v-else-if="previewEmbedded && offlineModelUrl" class="preview-content">
      <Model3DPreview :data="{}" :offline-url="offlineModelUrl" />
    </div>

    <!-- 无可用预览组件 -->
    <div v-else-if="!hasPreviewComponent" class="empty-state">
      <el-empty :description="t('manager.explorer.unsupportedFileType')">
        <template #description>
          <p>{{ t('manager.explorer.unsupportedFileTypeDetail', { ext: fileExtension || t('manager.explorer.thisType') }) }}</p>
          <p style="font-size: 12px; color: var(--addp-text-tertiary); margin-top: 8px;">
            {{ t('manager.explorer.supportedFormats') }}
          </p>
        </template>
      </el-empty>
    </div>

    <!-- 渲染预览组件 -->
    <div v-else class="preview-content" :class="{ 'is-document-flow': isMarkdownContent || isGraphOverview }">
      <el-alert
        v-if="previewRefreshAdvisory"
        class="preview-advisory"
        :title="previewRefreshAdvisoryTitle"
        type="info"
        :closable="false"
        show-icon
      >
        <template #default>
          <div class="preview-advisory-body">
            <el-tooltip
              :content="previewRefreshAdvisoryText"
              placement="bottom"
              :show-after="300"
            >
              <el-icon class="advisory-tip-icon"><InfoFilled /></el-icon>
            </el-tooltip>
            <el-button
              size="small"
              type="primary"
              :loading="refreshingPreviewItem"
              :disabled="!props.selectedNode?.locator"
              @click="handlePreviewAdvisoryRefresh()"
            >
              <el-icon><Refresh /></el-icon>
              {{ t('manager.explorer.refreshItem') }}
            </el-button>
          </div>
        </template>
      </el-alert>
      <div v-if="showMultiRefToolbar" class="preview-ref-toolbar">
        <span class="preview-ref-label">{{ t('containerPreview.refs') }}</span>
        <el-select
          v-model="activeMultiRefPath"
          size="small"
          class="preview-ref-select"
          @change="handleMultiRefChange"
        >
          <el-option
            v-for="ref in multiRefOptions"
            :key="ref.key"
            :label="ref.label"
            :value="ref.path"
          />
        </el-select>
      </div>
      <div v-if="isGraphOverview" class="graph-preview-layout">
        <div class="graph-overview-table">
          <div class="graph-overview-hint">{{ t('manager.explorer.graphOverviewHint') }}</div>
          <el-table
            :data="pagedGraphOverviewRows"
            v-loading="loading"
            size="small"
            highlight-current-row
            :row-class-name="graphOverviewRowClassName"
            @row-click="handleGraphOverviewRowClick"
          >
            <el-table-column
              v-for="col in graphOverviewColumns"
              :key="col"
              :prop="col"
              :label="col"
              show-overflow-tooltip
            />
          </el-table>
          <div v-if="graphOverviewRows.length > 0" class="graph-overview-pagination">
            <el-pagination
              background
              small
              layout="total, sizes, prev, pager, next"
              :total="graphOverviewRows.length"
              :page-size="graphOverviewPageSize"
              :current-page="graphOverviewPage"
              :page-sizes="[10, 20, 50, 100]"
              @current-change="handleGraphOverviewPageChange"
              @size-change="handleGraphOverviewPageSizeChange"
            />
          </div>
        </div>
        <div v-if="showGraphSample" class="graph-sample-panel">
          <div class="graph-sample-header">
            <span class="graph-sample-title">{{ t('manager.explorer.graphSample') }}</span>
            <span class="graph-sample-count">
              {{ graphSampleStatsText }}
            </span>
          </div>
          <div class="graph-sample-grid">
            <div v-if="showGraphNodeSampleTable" class="graph-sample-table">
              <div class="graph-sample-subtitle">{{ t('manager.explorer.graphSampleNodes') }}</div>
              <el-table :data="graphSampleNodeRows" size="small" empty-text="-">
                <el-table-column prop="name" :label="t('manager.explorer.name')" min-width="160" show-overflow-tooltip />
                <el-table-column prop="type" :label="t('manager.explorer.type')" min-width="140" show-overflow-tooltip />
                <el-table-column prop="properties" :label="t('manager.explorer.graphSampleProperties')" min-width="220" show-overflow-tooltip />
              </el-table>
            </div>
            <div v-if="showGraphRelationshipSampleTable" class="graph-sample-table">
              <div class="graph-sample-subtitle">{{ t('manager.explorer.graphSampleRelationships') }}</div>
              <el-table :data="graphSampleRelationshipRows" size="small" empty-text="-">
                <el-table-column prop="type" :label="t('manager.explorer.type')" min-width="130" show-overflow-tooltip />
                <el-table-column prop="start" :label="t('manager.explorer.graphSampleStart')" min-width="140" show-overflow-tooltip />
                <el-table-column prop="end" :label="t('manager.explorer.graphSampleEnd')" min-width="140" show-overflow-tooltip />
                <el-table-column prop="properties" :label="t('manager.explorer.graphSampleProperties')" min-width="180" show-overflow-tooltip />
              </el-table>
            </div>
          </div>
        </div>
      </div>
      <component
        v-if="showQuickViewRenderer"
        :is="quickViewRenderer"
        :key="quickViewRenderKey"
        v-bind="quickViewRendererProps"
        class="quick-view-renderer"
        @tile-advisory="handleTileAdvisory"
        @view-state-change="handleQuickViewStateChange"
      />
      <div v-else-if="showModel3DTaskPrompt" class="model3d-task-prompt">
        <div class="model3d-task-main">
          <div class="model3d-task-title">{{ model3DTaskPromptTitle }}</div>
          <div class="model3d-task-desc">{{ model3DTaskPromptDescription }}</div>
        </div>
        <dl class="model3d-task-facts">
          <div>
            <dt>{{ t('manager.explorer.model3DSourceFormat') }}</dt>
            <dd>{{ model3DTaskPromptFormat }}</dd>
          </div>
          <div>
            <dt>{{ t('manager.explorer.model3DSourceSize') }}</dt>
            <dd>{{ model3DTaskPromptSizeText }}</dd>
          </div>
          <div>
            <dt>{{ t('manager.explorer.model3DSourcePath') }}</dt>
            <dd>{{ model3DTaskPromptPath }}</dd>
          </div>
        </dl>
      </div>
      <component
        v-else-if="previewComponent && !isGraphOverview"
        :is="previewComponent"
        :key="refKey"
        :data="previewComponentData"
        :load-key-value="loadKeyValue"
        v-bind="previewComponentProps"
        :view-state="activeBasicPreviewState"
        :table-state="activeBasicTableState"
        :loading="loading"
        @page-change="handlePageChange"
        @navigate="handleNavigate"
        @child-change="handleChildChange"
        @view-state-change="handleBasicPreviewStateChange"
        @table-state-change="handleBasicTableStateChange"
      />
    </div>

    <ExportDialog
      v-model="exportDialogVisible"
      :formats="exportFormats"
      :default-file-name="defaultExportFileName"
      :exporting="exporting"
      @confirm="handleExport"
    />
  </el-card>
</template>

<script setup>
import GIMInventory from './GIMInventory.vue'
import { computed, ref, watch, onUnmounted } from 'vue'
import { ElMessage, ElMessageBox, ElNotification } from 'element-plus'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { MagicStick, Download, Location, Collection, Document, View, Refresh, Select, InfoFilled, WarningFilled, Grid } from '@element-plus/icons-vue'
import { getPreviewComponent } from '@/plugins/previews'
import { createLatestRequestScope, createAuthenticatedFetch, downloadAuthenticatedExport, downloadFromUrl, ExportDialog, parseLocator, waitForExportSession } from '@addp/common-frontend'
import client from '@/api/client'
import { useAuthStore } from '@/store/auth'
import { downloadStorageSource } from '@/utils/storageSource'
import { StaticTrajectoryPreview } from '@common-ui-map'
import ElevationProfilePreview from './ElevationProfilePreview.vue'
import { ELEVATION_PROFILE_FIELDS } from '@common-ui-chart/elevationProfile.mjs'
import { canPreviewStaticTrajectory, readStaticTrajectoryTable } from '@/utils/staticTrajectoryPreview'
import { dataExplorerAPI } from '@/api/dataExplorer'
import { quickViewAPI } from '@/api/quickView'
import PreviewFailure from './PreviewFailure.vue'
import MAXConversionOptions from '@/components/tasks/MAXConversionOptions.vue'
import { useCurrentResultConfirmation } from '@/composables/useCurrentResultConfirmation'
import { toQuickViewExistingResultPayload } from '@/utils/currentResultConfirmation'
import FlatGeobufQuickView from '@/components/map/FlatGeobufQuickView.vue'
import {
  GaussianSplatPreview,
  Model3DPreview,
  PointCloudPreview,
  ThreeDTilesPreview,
  S3MPreview
} from '@/plugins/previews/spatialComponents'
import VectorTilePreview from '@/components/map/VectorTilePreview.vue'
import ImageSegmentation from "./ImageSegmentation.vue"
import RasterTIFFQuickView from '@/components/map/RasterTIFFQuickView.vue'
import { useExplorerStore } from '@/stores/explorer'
import { navigateManagerRoute } from '@/utils/moduleNavigation'
import { dataFormatDisplayName } from '@/utils/formatDisplay'
import { isXMLTextPreview, withFormattedXMLPreview } from '@/utils/xmlPreview'
import {
  quickViewTileAdvisoryAction as tileAdvisoryAction,
  quickViewTileAdvisoryMessage as tileAdvisoryMessage,
  shouldShowQuickViewTileAdvisoryNotice
} from '@/utils/quickViewTileAdvisory'
import { quickViewActionErrorText, quickViewReasonText } from '@/utils/quickViewReasonText'
import {
  waitForRasterCOGExecution
} from '@/utils/rasterCOGTask'
import {
  hasQuickViewAction,
  isModel3DQuickViewSource,
  isRasterQuickViewRenderSource,
  isTileQuickViewRenderSource,
  resolveQuickViewRenderSource,
  shouldShowQuickViewUnavailableNotice as shouldShowQuickViewUnavailableNoticeForStatus,
  shouldUseBackendQuickViewRenderer
} from '@/utils/quickViewRenderSource'
import {
  waitForQuickViewArtifactReady
} from '@/utils/quickViewArtifactReady'
import {
  rasterExtentSRIDFromMetadata,
  isRasterMosaicMeta,
  isRasterCOGSourceMeta,
  rasterSpatialFacts
} from '@/utils/rasterQuickViewTarget'
import { isVectorTilePreviewTarget } from '@/utils/vectorTileSetResource'
import { vectorTileObjectPreviewProps } from '@/utils/vectorTileObjectPreview'
import {
  combinedMultiRefValue,
  multiRefPreviewOptions
} from '@/utils/multiRefPreview'
import {
  canShowVectorizeAction,
  isVectorizableObjectNode,
  isVectorizableRangeNode,
  normalizedNodeType
} from '@/utils/vectorization'

const { t, locale } = useI18n()
const auth = useAuthStore()
const authenticatedFetch = createAuthenticatedFetch(() => useAuthStore(), { moduleName: 'Manager' })
let sourceDownloadController = null
const router = useRouter()
const executeWithCurrentResultConfirmation = useCurrentResultConfirmation()

const executeConfirmedQuickViewAction = (locator, action, options = {}, confirmationOptions = {}) => executeWithCurrentResultConfirmation(payload => (
  quickViewAPI.executeQuickViewAction(locator, action, { ...toQuickViewExistingResultPayload(payload), ...options })
), confirmationOptions)
const model3DOptions = ref({})

const loadKeyValue = async selection => {
 const response = await client.get('/manager/preview', { params: { locator: props.selectedNode?.locator, page: 1, page_size: 20, ...selection } })
 return response.data
}

const props = defineProps({
  selectedNode: {
    type: Object,
    default: null
  },
  metadataRevision: { type: Number, default: 0 },
  itemMeta: {
    type: Object,
    default: null
  },
  previewData: {
    type: Object,
    default: null
  },
  loading: {
    type: Boolean,
    default: false
  },
  autoPreviewEmbedded: {
    type: Boolean,
    default: false
  }
})

const emit = defineEmits(['page-change', 'navigate', 'child-change', 'item-refreshed'])
const store = useExplorerStore()
const changeNetworkPart = async part => {
  try {
    await store.selectDatasetPart(part)
  } catch {
    // loadPreview clears the previous rows and sets the shared error view.
  }
}

const activeMultiRefPath = ref('')
const activeGraphSampleKey = ref('')
const activeGraphSampleKind = ref('')
const activeGraphSampleTotal = ref(null)
const graphOverviewPage = ref(1)
const graphOverviewPageSize = ref(20)
const quickViewStatus = ref(null)
const previewState = ref(null)
const loadedStateLocator = ref('')
const writableStateLocator = ref('')
let stateLoadSequence = 0
const temporaryPreviewCrs = ref('')
watch(() => JSON.stringify([
  props.selectedNode?.locator || props.selectedNode?.id || '',
  store.selectedChildName, store.selectedChildKey,
  store.selectedRefPath, store.selectedNestedChildPath
]), () => { temporaryPreviewCrs.value = '' }, { flush: 'sync' })
const quickViewLoadError = ref('')
const quickViewActionLoading = ref(false)
const quickViewTileAdvisory = ref(null)
const quickViewTileLastNotice = ref({ key: '', at: 0 })
const rasterCOGGenerationLoading = ref(false)
const model3DGLBGenerationLoading = ref(false)
const gaussianSplatKSplatGenerationLoading = ref(false)
const pointCloudCOPCGenerationLoading = ref(false)
const model3DTilesGenerationLoading = ref(false)
const selectedModel3DTilesFormat = ref('')
const activePreviewMode = ref('basic_preview')
const mvtGridVisible = ref(false)
const resourceActions = ref(null)
const exportDialogVisible = ref(false)
const exporting = ref(false)
const exportRequests = createLatestRequestScope()
const resourceActionRequests = createLatestRequestScope()
let quickViewRequestSeq = 0
let previewModeSelectionVersion = 0
let quickViewStateSaveTimer = 0
let quickViewStatusLocator = ''

// 获取预览插件信息
const activePlugin = computed(() => {
  if (!props.previewData) {
    return null
  }

  try {
    return getPreviewComponent(props.previewData)
  } catch (error) {
    console.error('❌ 获取预览插件失败:', error)
    return null
  }
})

const previewComponent = computed(() => activePlugin.value?.component ?? null)
const previewPluginName = computed(() => activePlugin.value?.name ?? '')

const pptxPreviewSource = computed(() => {
  const object = props.previewData?.object || {}
  const locator = String(props.selectedNode?.locator || '').trim()
  return {
    name: String(props.selectedNode?.label || props.selectedNode?.name || object.path?.split('/').pop() || 'presentation.pptx'),
    locator
  }
})

const previewComponentProps = computed(() => {
  const temporaryCrsProps = {
    temporaryCrs: temporaryPreviewCrs.value,
    'onUpdate:temporaryCrs': value => { temporaryPreviewCrs.value = value }
  }
  if (isMarkdownContent.value) {
    return {
      rawMode: markdownRawMode.value,
      sourceLocator: props.selectedNode?.locator || '',
      sourceEngineType: props.selectedNode?.engineType || props.selectedNode?.engine_type || ''
    }
  }
  if (previewPluginName.value === 'grid-file-preview') {
    const locator = props.selectedNode?.locator || ''
    return { locator, stateReady: loadedStateLocator.value === locator, canSaveState: writableStateLocator.value === locator }
  }
  if (previewPluginName.value === 'container-preview') {
    return {
      ...temporaryCrsProps,
      activeChildPreview: store.activeChildPreviewData,
      activeChildLoading: store.childPreviewLoading,
      selectedChildName: store.selectedChildName,
      selectedChildKey: store.selectedChildKey,
      selectedRefPath: store.selectedRefPath
    }
  }
  if (previewPluginName.value === 'table') return temporaryCrsProps
  if (previewPluginName.value === 'vector-tile') {
	return vectorTileObjectPreviewProps(props.previewData, props.selectedNode?.locator)
  }
  if (previewPluginName.value === 'pptx') {
    return { source: pptxPreviewSource.value }
  }
  return {}
})
const previewComponentData = computed(() => {
  if (!props.previewData) return props.previewData
  if (isXMLContent.value) {
    return withFormattedXMLPreview(props.previewData, xmlRawMode.value)
  }
  if (previewPluginName.value !== 'image' || !isRasterCOGSourceNode.value || !quickViewStatus.value) {
    return props.previewData
  }
  if (quickViewStatus.value?.can_use_quick_view) {
    return props.previewData
  }
  const message = quickViewUnavailableText.value
  if (!message) return props.previewData
  const object = props.previewData.object || {}
  const content = object.content || {}
  return {
    ...props.previewData,
    object: {
      ...object,
      content: {
        ...content,
        text: message
      }
    }
  }
})

// 检查是否有可用的预览组件
const hasPreviewComponent = computed(() => Boolean(previewComponent.value) || showQuickViewRenderer.value || showModel3DTaskPrompt.value)

// 获取文件扩展名（用于错误提示）
const fileExtension = computed(() => {
  if (!props.selectedNode) return ''
  const path = props.selectedNode.path || props.selectedNode.label || ''
  const match = path.match(/\.([^.]+)$/)
  return match ? match[1].toUpperCase() : ''
})

// Generate appropriate empty data message based on node type
const emptyDescription = computed(() => {
  if (!props.selectedNode) return t('manager.explorer.emptyPreview.noData')

  const nodeType = (props.selectedNode.type || '').toLowerCase()

  // MongoDB Database node
  if (nodeType === 'database') {
    return t('manager.explorer.emptyPreview.database')
  }

  // Relational database Schema node
  if (nodeType === 'schema') {
    return t('manager.explorer.emptyPreview.schema')
  }

  // Object storage Bucket/Prefix node
  if (nodeType === 'bucket' || nodeType === 'directory' || nodeType === 'prefix') {
    return t('manager.explorer.emptyPreview.directory')
  }

  return t('manager.explorer.emptyPreview.noData')
})

const multiRefOptions = computed(() => multiRefPreviewOptions(props.previewData, t))
const isRasterMosaicPreview = computed(() => {
  const itemFormat = String(props.previewData?.object?.attributes?.item?.format || '').trim()
  const contentFormat = String(props.previewData?.object?.content?.metadata?.format || '').trim()
  return itemFormat === 'raster_mosaic' || contentFormat === 'raster_mosaic'
})
const selectedRefRasterQuickViewStatus = computed(() => {
  if (!store.selectedRefPath) return null
  const object = props.previewData?.object || {}
  const content = object.content || {}
  const attrs = object.attributes || {}
  const item = attrs.item || {}
  const contentMetadata = content.metadata || {}
  const objectPath = String(object.path || store.selectedRefPath || '').trim()
  const format = String(item.format || contentMetadata.format || '').trim().toLowerCase()
  const contentURL = String(content.url || content.URL || object.url || '').trim()
  if (!contentURL) return null
  if (format !== 'tiff' && !/\.(tif|tiff)$/i.test(objectPath)) return null
  const extent = Array.isArray(contentMetadata.extent) && contentMetadata.extent.length === 4
    ? contentMetadata.extent.map(Number).filter(Number.isFinite)
    : []
  const extentSRID = rasterExtentSRIDFromMetadata(contentMetadata, extent)
  return {
    can_use_quick_view: true,
    status: 'available',
    render_source: 'client_cog_render',
    quick_view: {
      render_source: 'client_cog_render',
      preview_url: contentURL,
      extent: extent.length === 4 ? extent : undefined,
      extent_srid: extent.length === 4 ? extentSRID : undefined
    },
    raster: {
      format: 'tiff',
      profile: 'cog',
      size_bytes: Number(object.size_bytes || contentMetadata.size_bytes || 0),
      width: Number(contentMetadata.width || 0),
      height: Number(contentMetadata.height || 0),
      band_count: Number(contentMetadata.band_count || 0)
    }
  }
})
const showMultiRefToolbar = computed(() => {
  return multiRefOptions.value.length > 0 && (isSelectedChildPreviewActive.value || !isQuickViewActive.value || isRasterMosaicPreview.value)
})

watch(
  () => [
    props.previewData?.object?.path,
    store.selectedRefPath,
    multiRefOptions.value.length
  ],
  () => {
    activeMultiRefPath.value = multiRefOptions.value.length
      ? (store.selectedRefPath || combinedMultiRefValue)
      : ''
  },
  { immediate: true }
)

// 生成组件唯一 key
const refKey = computed(() => {
  if (!props.selectedNode || !props.previewData) {
    return 'empty'
  }

  const nodeId = props.selectedNode.id || ''
  const nodePath = props.selectedNode.path || props.selectedNode.table || ''
  const objectPath = props.previewData?.object?.path || props.previewData?.object?.storage_ref || ''
  const contentType = props.previewData?.object?.content_type || ''
  const content = props.previewData?.object?.content || {}
  const contentKind = content.kind || ''
  const contentJson = content.json || content.JSON || {}
  const contentFormat = contentJson?.format || content.metadata?.format || ''
  const defaultChild = contentJson?.active_child || contentJson?.default_child || ''
  const childrenSignature = Array.isArray(contentJson?.children)
    ? contentJson.children.map((child) => child?.key || child?.name || child?.table || '').filter(Boolean).join('|')
    : ''
  const pluginName = previewPluginName.value || (props.previewData?.mode || 'unknown')
  const graphKey = isGraphOverview.value ? activeGraphSampleKey.value : ''

  return [
    'preview',
    pluginName,
    nodeId,
    nodePath,
    objectPath,
    store.selectedChildName,
    store.selectedChildKey,
    store.selectedRefPath,
    store.selectedNestedChildPath,
    contentType,
    contentKind,
    contentFormat,
    defaultChild,
    childrenSignature,
    graphKey
  ].join('-')
})

const previewMode = computed(() => (props.previewData?.mode || '').toLowerCase())
const isMetadataOnly = computed(() => previewMode.value === 'metadata_only')
const objectData = computed(() => props.previewData?.object || {})
const graphSample = computed(() => props.previewData?.graph || null)
const graphSampleNodes = computed(() => (Array.isArray(graphSample.value?.nodes) ? graphSample.value.nodes : []))
const graphSampleRelationships = computed(() => (Array.isArray(graphSample.value?.relationships) ? graphSample.value.relationships : []))
const showGraphSample = computed(() => isGraphOverview.value && (graphSampleNodes.value.length > 0 || graphSampleRelationships.value.length > 0))
const showGraphNodeSampleTable = computed(() => {
  return graphSampleNodeRows.value.length > 0 && activeGraphSampleKind.value !== 'relationship_shape'
})
const showGraphRelationshipSampleTable = computed(() => {
  return graphSampleRelationshipRows.value.length > 0 && activeGraphSampleKind.value !== 'node_shape'
})
const graphSampleNodeById = computed(() => {
  const nodes = Array.isArray(graphSample.value?.nodes) ? graphSample.value.nodes : []
  return new Map(nodes.map(node => [node.element_id, node]))
})
const graphSampleNodeRows = computed(() => graphSampleNodes.value.map((node, index) => ({
  name: graphNodeLabel(node, index),
  type: graphNodeShape(node),
  properties: graphPropertiesSummary(node?.properties)
})))
const graphSampleRelationshipRows = computed(() => graphSampleRelationships.value.map(rel => ({
  type: rel?.type || '-',
  start: graphEndpointLabel(rel?.start_node_id),
  end: graphEndpointLabel(rel?.end_node_id),
  properties: graphPropertiesSummary(rel?.properties)
})))
const graphOverviewColumns = computed(() => (props.previewData?.columns || []).filter(column => !String(column).startsWith('__')))
const graphOverviewRows = computed(() => Array.isArray(props.previewData?.rows) ? props.previewData.rows : [])
const pagedGraphOverviewRows = computed(() => {
  const start = (graphOverviewPage.value - 1) * graphOverviewPageSize.value
  return graphOverviewRows.value.slice(start, start + graphOverviewPageSize.value)
})
const graphSampleStatsText = computed(() => {
  const params = {
    nodes: graphSampleNodes.value.length,
    relationships: graphSampleRelationships.value.length,
    total: activeGraphSampleTotal.value || graphSampleNodes.value.length + graphSampleRelationships.value.length
  }
  return activeGraphSampleKey.value
    ? t('manager.explorer.graphFilteredSampleStats', params)
    : t('manager.explorer.graphSampleStats', params)
})

const graphNodeShape = (node) => {
  const labels = Array.isArray(node?.labels) ? node.labels.filter(Boolean) : []
  return labels.length ? labels.join('+') : '-'
}

const graphNodeLabel = (node, index = 0) => {
  const props = node?.properties || {}
  const readable = props.name || props.title || props.label || props.id
  if (readable !== null && readable !== undefined && String(readable).trim()) {
    return String(readable)
  }
  const type = graphNodeShape(node)
  return type && type !== '-' ? `${type} #${index + 1}` : `#${index + 1}`
}

const graphPropertiesSummary = (properties) => {
  if (!properties || typeof properties !== 'object') return '-'
  const hidden = new Set(['name', 'title', 'label', 'id'])
  const parts = Object.entries(properties)
    .filter(([key, value]) => {
      const normalizedKey = String(key).toLowerCase()
      if (hidden.has(normalizedKey)) return false
      if (normalizedKey.startsWith('_')) return false
      if (normalizedKey.endsWith('_at') || normalizedKey.endsWith('_time')) return false
      if (normalizedKey.includes('encoder') || normalizedKey.includes('geocoder')) return false
      if (normalizedKey.includes('config')) return false
      return value !== null && value !== undefined && typeof value !== 'object'
    })
    .slice(0, 4)
    .map(([key, value]) => `${key}: ${value}`)
  return parts.length ? parts.join(', ') : '-'
}

const graphEndpointLabel = (elementId) => {
  const node = graphSampleNodeById.value.get(elementId)
  if (!node) return shortGraphElementId(elementId)
  const props = node.properties || {}
  const readable = props.name || props.title || props.label || props.id
  if (readable !== null && readable !== undefined && String(readable).trim()) {
    return String(readable)
  }
  return graphNodeShape(node) || shortGraphElementId(elementId)
}

const graphRelationshipLabel = (rel) => {
  const start = graphEndpointLabel(rel?.start_node_id)
  const end = graphEndpointLabel(rel?.end_node_id)
  return `${start} -> ${end}`
}

const graphSampleKey = (filter) => {
  if (!filter) return ''
  return [
    filter.kind || '',
    (filter.labels || []).join('+'),
    filter.type || '',
    (filter.fromLabels || []).join('+'),
    (filter.toLabels || []).join('+')
  ].join('|')
}

const graphFilterFromOverviewRow = (row) => {
  const kind = row?.__graph_sample_kind || ''
  if (kind === 'node_shape') {
    return {
      kind,
      labels: Array.isArray(row.__graph_node_labels) ? row.__graph_node_labels.filter(Boolean) : []
    }
  }
  if (kind === 'relationship_shape') {
    return {
      kind,
      type: row.__graph_relationship_type || '',
      fromLabels: Array.isArray(row.__graph_from_labels) ? row.__graph_from_labels.filter(Boolean) : [],
      toLabels: Array.isArray(row.__graph_to_labels) ? row.__graph_to_labels.filter(Boolean) : []
    }
  }
  return null
}

const handleGraphOverviewRowClick = async (row) => {
  const filter = graphFilterFromOverviewRow(row)
  if (!filter || !props.selectedNode?.locator) return
  activeGraphSampleKey.value = graphSampleKey(filter)
  activeGraphSampleKind.value = filter.kind || ''
  activeGraphSampleTotal.value = Number(row?.数量) > 0 ? Number(row.数量) : null
  try {
    await store.loadPreview(
      props.selectedNode.locator,
      1,
      store.selectedChildName,
      store.selectedRefPath,
      store.selectedNestedChildPath,
      store.selectedChildKey,
      filter
    )
  } catch (error) {
    activeGraphSampleKey.value = ''
    activeGraphSampleKind.value = ''
    activeGraphSampleTotal.value = null
    ElMessage.error(t('manager.explorer.loadPreviewFailed', { error: error.message || error }))
  }
}

const graphOverviewRowClassName = ({ row }) => {
  const key = graphSampleKey(graphFilterFromOverviewRow(row))
  return key && key === activeGraphSampleKey.value ? 'active-graph-overview-row' : ''
}

const handleGraphOverviewPageChange = (page) => {
  graphOverviewPage.value = page
}

const handleGraphOverviewPageSizeChange = (size) => {
  graphOverviewPageSize.value = size
  graphOverviewPage.value = 1
}

const shortGraphElementId = (value) => {
  const text = String(value || '')
  if (text.length <= 18) return text
  return `${text.slice(0, 8)}...${text.slice(-6)}`
}

const engineId = computed(() => {
  return (
    props.previewData?.engineId ||
    props.previewData?.engine_id ||
    props.selectedNode?.engineId ||
    props.selectedNode?.engine_id ||
    null
  )
})

const storageDownloadUrl = computed(() => {
  const locator = props.selectedNode?.locator || ''
  if (!locator || !selectedActionSupported('download')) {
    return ''
  }
  return `/api/v1/manager/downloads/file?locator=${encodeURIComponent(locator)}`
})

const selectedAction = (name) => resourceActions.value?.actions?.[name] || null
const selectedActionSupported = (name) => selectedAction(name)?.supported === true
const exportFormats = computed(() => {
  const formats = selectedAction('export')?.formats || []
  const preview = props.previewData
  const geometryColumns = preview?.geometry_columns || []
  const spatialLayer = geometryColumns.length === 1 && (Number(preview?.source_srid) > 0 || preview?.source_crs)
  return formats.filter(format => format !== 'filegdb' || spatialLayer)
})

const defaultExportFileName = computed(() => {
  const node = props.selectedNode || {}
  if (node.table) return String(node.table)

  const source = node.path || node.label || node.id || ''
  const parts = String(source).split(/[\\/]/).filter(Boolean)
  return parts.pop() || 'export'
})

const downloadInfo = computed(() => {
  if (!props.selectedNode) {
    return { available: false, reason: '' }
  }

  if (previewMode.value === 'node') {
    return { available: false, reason: t('manager.explorer.dirNodeNoDownload') }
  }

  if (storageDownloadUrl.value) {
    return {
      available: true,
      kind: 'url',
      fileName: props.selectedNode?.label || 'download',
      url: storageDownloadUrl.value
    }
  }

  return { available: false, reason: t('manager.explorer.downloadNotSupported') }
})

const downloading = ref(false)
const refreshingPreviewItem = ref(false)
const selectedEmbeddingState = ref(null)

const loadSelectedItemEmbeddingState = async () => {
  const node = props.selectedNode
  if (!node || !isVectorizableObjectNode(node, props.previewData)) {
    selectedEmbeddingState.value = null
    return
  }
  const locator = node.locator || node.id
  if (!locator) {
    selectedEmbeddingState.value = null
    return
  }
  try {
    const loc = parseLocator(locator)
    if (!loc.itemId) {
      selectedEmbeddingState.value = null
      return
    }
    selectedEmbeddingState.value = await client.get(`/manager/items/${loc.itemId}/embedding`)
  } catch (error) {
    selectedEmbeddingState.value = null
    console.warn('加载 item 向量化状态失败:', error)
  }
}

// 切换节点时重置预览局部状态
watch(
  () => props.selectedNode?.id,
  () => {
    previewModeSelectionVersion += 1
    markdownRawMode.value = false
    xmlRawMode.value = false
    activePreviewMode.value = 'basic_preview'
    quickViewStatus.value = null
    quickViewStatusLocator = ''
    quickViewLoadError.value = ''
    activeGraphSampleKey.value = ''
    activeGraphSampleKind.value = ''
    activeGraphSampleTotal.value = null
    graphOverviewPage.value = 1
  }
)

watch(
  () => store.selectedRefPath,
  () => {
    xmlRawMode.value = false
  }
)

watch(
  () => props.previewData?.rows,
  () => {
    graphOverviewPage.value = 1
  }
)

const previewRefreshAdvisory = computed(() => {
  const advisories = Array.isArray(props.previewData?.preview_advisories)
    ? props.previewData.preview_advisories
    : []
  return advisories.find(advisory =>
    advisory?.action === 'item_refresh' &&
    ['item_refresh_recommended', 'access_index_refresh_recommended'].includes(advisory?.code)
  ) || null
})

const previewRefreshAdvisoryTitle = computed(() => {
  if (previewRefreshAdvisory.value?.code === 'access_index_refresh_recommended') {
    return t('manager.explorer.accessIndexRefreshTitle')
  }
  return t('manager.explorer.itemRefreshRecommendedTitle')
})

const previewRefreshAdvisoryText = computed(() => {
  if (previewRefreshAdvisory.value?.code === 'access_index_refresh_recommended') {
    return t('manager.explorer.accessIndexRefreshText')
  }
  return t('manager.explorer.itemRefreshRecommendedText')
})

const handlePreviewAdvisoryRefresh = async (settings = {}) => {
  if (!props.selectedNode?.locator || refreshingPreviewItem.value) {
    return
  }
  refreshingPreviewItem.value = true
  const locator = props.selectedNode.locator
  try {
    await store.refreshItem(locator, settings)
    emit('item-refreshed', locator)
    ElMessage.success(t('manager.explorer.refreshSuccess'))
  } catch (error) {
    if (props.selectedNode?.locator === locator) {
      csvEncoding.value = scannedEncoding.value
      csvHasHeader.value = scannedHasHeader.value
    }
    ElMessage.error(t('manager.explorer.refreshFailed', { error: error?.message || error }))
  } finally {
    refreshingPreviewItem.value = false
  }
}

const reloadCurrentPreview = async () => {
  const locator = String(props.selectedNode?.locator || props.selectedNode?.id || '').trim()
  if (!locator) return null
  return store.loadPreview(
    locator,
    store.pagination.page || 1,
    store.selectedChildName,
    store.selectedRefPath,
    store.selectedNestedChildPath,
    store.selectedChildKey
  )
}

const refreshQuickViewStatus = async () => {
  await loadQuickViewStatus()
  return quickViewStatus.value
}

const refreshPreviewAfterArtifactReady = async (renderSource) => {
  const result = await waitForQuickViewArtifactReady(
    refreshQuickViewStatus,
    renderSource,
    { maxAttempts: 8, intervalMs: 1000, initialDelayMs: 300 }
  )
  await reloadCurrentPreview()
  if (!result.ready) {
    await loadQuickViewStatus()
  }
  return result
}

const preferredModeWrites = new Map()
const persistPreferredMode = (locator, mode, isCurrent = () => true) => {
  // A failed earlier action is reported by its caller; the next choice can still save.
  const previous = preferredModeWrites.get(locator) || Promise.resolve()
  const write = previous.catch(() => {}).then(() => {
    if (isCurrent()) return quickViewAPI.updatePreferredModeByLocator(locator, mode)
  })
  preferredModeWrites.set(locator, write)
  const clear = () => {
    if (preferredModeWrites.get(locator) === write) preferredModeWrites.delete(locator)
  }
  write.then(clear, clear)
  return write
}

const generationSelectionIsCurrent = (locator, version) => (
  locator === String(props.selectedNode?.locator || props.selectedNode?.id || '').trim() &&
  version === previewModeSelectionVersion
)

const activateGeneratedQuickView = async (locator, version, renderSource) => {
  if (!generationSelectionIsCurrent(locator, version) ||
      !quickViewStatus.value?.can_use_quick_view || quickViewRenderSource.value !== renderSource) return
  try {
    await persistPreferredMode(locator, 'map_quick_view', () => generationSelectionIsCurrent(locator, version))
  } catch (error) {
    console.error('保存快显优先模式失败:', error)
    if (generationSelectionIsCurrent(locator, version)) ElMessage.error(t('manager.spatialPreview.switchQuickViewFailed'))
    return
  }
  if (!generationSelectionIsCurrent(locator, version)) return
  await loadQuickViewStatus()
  if (generationSelectionIsCurrent(locator, version)) activePreviewMode.value = 'map_quick_view'
}

const isGraphOverview = computed(() => {
  return props.previewData?.preview_kind === 'graph_overview'
})

const showDownloadControl = computed(() => {
  if (!props.selectedNode) return false
  if (isGraphOverview.value) return false
  return selectedActionSupported('download') && previewMode.value !== 'node'
})

const previewEmbedded = ref(false)
const offlineModelUrl = computed(() =>
  showDownloadControl.value && !isMetadataOnly.value && fileExtension.value === 'HTML'
    ? storageDownloadUrl.value : '')

watch(
  [offlineModelUrl, () => props.autoPreviewEmbedded, () => props.selectedNode?.locator || ''],
  ([url, autoPreview]) => {
    if (autoPreview && url) previewEmbedded.value = true
  },
  { immediate: true }
)

const downloadDisabled = computed(() => !downloadInfo.value.available)
const downloadTip = computed(() => downloadInfo.value.reason || '')

const showExportControl = computed(() => {
  if (!props.selectedNode) return false
  if (isGraphOverview.value) return false
  return selectedActionSupported('export') && exportFormats.value.length > 0
})

const handleDownload = async () => {
  if (!downloadInfo.value.available) {
    ElMessage.warning(downloadInfo.value.reason || t('manager.explorer.downloadNotSupported'))
    return
  }

  if (downloading.value) return
  const controller = new AbortController()
  sourceDownloadController = controller
  downloading.value = true
  try {
    const info = downloadInfo.value
    switch (info.kind) {
      case 'url':
        if (selectedAction('download')?.requires_current_user === true) {
          await downloadStorageSource(info.url, authenticatedFetch, {
            origin: window.location.origin, signal: controller.signal, language: locale.value
          })
        } else {
          downloadFromUrl(info.url, info.fileName)
        }
        break
      default:
        throw new Error(t('manager.explorer.unknownDownloadType'))
    }
    if (controller.signal.aborted) return
    if (info.note) {
      ElMessage.success(info.note)
    } else {
      ElMessage.success(t('manager.explorer.downloadStarted'))
    }
  } catch (error) {
    if (controller.signal.aborted || error?.name === 'AbortError') return
    // Authentication/authorization refusals are handled by the error message.
    if (error?.status !== 401 && error?.status !== 403) console.error('下载失败:', error)
    ElMessage.error(t('manager.explorer.downloadFailed', { error: error.message || t('manager.explorer.invalidDownloadResponse') }))
  } finally {
    if (sourceDownloadController === controller) {
      downloading.value = false
      sourceDownloadController = null
    }
  }
}

const openExportDialog = () => {
  if (exporting.value) return
  exportDialogVisible.value = true
}

const handleExport = async ({ format, fileName }) => {
  const locator = props.selectedNode?.locator || ''
  if (!locator || !format || exporting.value) return
  const ticket = exportRequests.invalidate()
  exporting.value = true
  try {
    await exportRequests.request(async ({ signal }) => {
      const response = await dataExplorerAPI.createExport({
        source_item_locator: locator,
        format,
        file_name: fileName || defaultExportFileName.value
      }, { signal })
      if (!exportRequests.current(ticket)) return
      const created = response?.data || response
      exportDialogVisible.value = false
      ElMessage.success(t('manager.explorer.exportSubmitted'))
      const ready = await waitForExportSession(id => dataExplorerAPI.getExport(id, { signal }), created.id, {
        signal,
        failedMessage: t('manager.explorer.exportFailedUnknown'),
        timeoutMessage: t('manager.explorer.exportTimeout')
      })
      if (!exportRequests.current(ticket)) return
      await downloadAuthenticatedExport(client, ready, { signal, failedMessage: t('manager.explorer.exportFailedUnknown') })
      if (!exportRequests.current(ticket)) return
      ElMessage.success(t('manager.explorer.downloadStarted'))
    })
  } catch (error) {
    if (!exportRequests.current(ticket) || error?.name === 'AbortError') return
    console.error('导出失败:', error)
    ElMessage.error(t('manager.explorer.exportFailed', { error: error.response?.data?.error || error.message || error }))
  } finally {
    if (exportRequests.current(ticket)) exporting.value = false
  }
}

watch(() => JSON.stringify([
  props.selectedNode?.locator || '', store.selectedChildName, store.selectedChildKey,
  store.selectedRefPath, store.selectedNestedChildPath
]), () => {
  exportRequests.invalidate()
  exporting.value = false
  exportDialogVisible.value = false
}, { flush: 'sync' })

watch(
  () => props.previewData,
  () => {
    loadSelectedItemEmbeddingState()
  }
)

watch(
  () => props.selectedNode?.locator || '',
  async (locator) => {
    previewEmbedded.value = false
    sourceDownloadController?.abort()
    sourceDownloadController = null
    downloading.value = false
    const ticket = resourceActionRequests.invalidate()
    resourceActions.value = null
    if (!locator) return
    try {
      const response = await resourceActionRequests.request(config => dataExplorerAPI.getResourceActions(locator, config))
      if (resourceActionRequests.current(ticket)) resourceActions.value = response?.data || response
    } catch (error) {
      if (!resourceActionRequests.current(ticket) || error?.name === 'AbortError') return
      console.warn('加载资源动作能力失败:', error)
      resourceActions.value = null
    }
  },
  { immediate: true, flush: 'sync' }
)

watch(
  () => props.selectedNode?.locator || props.selectedNode?.id || '',
  () => {
    selectedEmbeddingState.value = null
    loadSelectedItemEmbeddingState()
  },
  { immediate: true }
)

// 组件卸载时清理状态（防止 race condition 导致的错误）
onUnmounted(() => {
  sourceDownloadController?.abort()
  sourceDownloadController = null
  downloading.value = false
  exporting.value = false
  exportRequests.dispose()
  resourceActionRequests.dispose()
  if (quickViewStateSaveTimer) {
    window.clearTimeout(quickViewStateSaveTimer)
    quickViewStateSaveTimer = 0
  }
  quickViewRequestSeq += 1
})

const title = computed(() => {
  if (!props.selectedNode) return t('manager.explorer.dataPreview')

  const node = props.selectedNode
  const nodeType = node.nodeType || node.type
  const childName = store.selectedChildName || store.selectedChildKey

  // 对象/文件系统类型
  if (['object', 'file', 'directory', 'bucket', 'prefix'].includes(nodeType)) {
    const displayPath = node.path || node.table || node.label || node.schema || ''
    const childSuffix = childName ? ` / ${childName}` : ''
    return `${displayPath}${childSuffix} - ${t('manager.explorer.dataPreview')}`
  }

  // 表格类型
  if (node.schema && node.table) {
    return `${node.schema}/${node.table} - ${t('manager.explorer.dataPreview')}`
  }

  return `${node.label || ''} - ${t('manager.explorer.dataPreview')}`
})

// 表格信息相关计算属性
const showTableInfo = computed(() => {
  return previewMode.value === 'table' && props.previewData
})

const isEventStreamTopicPreview = computed(() => {
  return props.previewData?.preview_kind === 'event_stream_topic'
})

const tableInfoLabel = computed(() => {
  if (isGraphOverview.value) return t('manager.explorer.graphOverview')
  if (isEventStreamTopicPreview.value) return t('manager.explorer.eventStreamTopic')
  return t('manager.explorer.dataTable')
})

const tableTotal = computed(() => {
  return props.previewData?.total || 0
})

const tableTotalText = computed(() => {
  const total = tableTotal.value
  const rows = props.previewData?.rows || []
  const rowCount = rows.length

  if (isQuickViewActive.value) {
    return t('manager.explorer.quickViewRows', { total: total.toLocaleString() })
  }

  // 如果预览行数小于总行数，说明只是预览了部分数据
  if (rowCount < total) {
    return t('manager.explorer.previewRows', { rowCount: rowCount.toLocaleString(), total: total.toLocaleString() })
  }

  // 否则显示总计
  return t('manager.explorer.totalRows', { total: total.toLocaleString() })
})

const hasGeometry = computed(() => {
  const geometryColumns = props.previewData?.geometry_columns || []
  const geometryColumn = String(props.previewData?.geometry_column || '').trim()
  return geometryColumns.length > 0 || geometryColumn !== ''
})

const selectedNodePath = computed(() => {
  const node = props.selectedNode || {}
  return String(node.path || node.full_name || node.table || node.name || node.label || node.id || '').trim()
})

const isRasterCOGSourceNode = computed(() => {
  const node = props.selectedNode || {}
  const metadata = props.previewData?.metadata || {}
  if (isRasterCOGSourceMeta(props.previewData, node)) return true
  const format = String(
    props.previewData?.format ||
    metadata.format ||
    node.format ||
    node.file_format ||
    ''
  ).toLowerCase()
  if (['tif', 'tiff'].includes(format)) return true
  return /\.(tif|tiff)$/i.test(selectedNodePath.value)
})

const isRasterMosaicNode = computed(() => isRasterMosaicMeta(props.previewData, props.selectedNode || {}))

const isModel3DGLBSourceNode = computed(() => {
  return isModel3DQuickViewSource(props.previewData, props.selectedNode || {}, selectedNodePath.value)
})

const isGaussianSplatKSplatSourceNode = computed(() => {
  const node = props.selectedNode || {}
  const object = props.previewData?.object || {}
  const attrs = object.attributes || {}
  const item = attrs.item || {}
  const contentMetadata = object.content?.metadata || {}
  const metadata = props.previewData?.metadata || {}
  const dataType = String(item.data_type || metadata.data_type || contentMetadata.data_type || '').trim().toLowerCase()
  const format = String(
    item.format ||
    metadata.source_format ||
    metadata.format ||
    contentMetadata.source_format ||
    contentMetadata.format ||
    node.format ||
    node.file_format ||
    ''
  ).trim().toLowerCase()
  return dataType === 'gaussian_splat' && ['ply', 'splat', 'ksplat'].includes(format)
})

const isPointCloudCOPCSourceNode = computed(() => {
  const node = props.selectedNode || {}
  const object = props.previewData?.object || {}
  const attrs = object.attributes || {}
  const item = attrs.item || {}
  const contentMetadata = object.content?.metadata || {}
  const metadata = props.previewData?.metadata || {}
  const dataType = String(item.data_type || metadata.data_type || contentMetadata.data_type || '').trim().toLowerCase()
  const format = String(
    item.format ||
    metadata.source_format ||
    metadata.format ||
    contentMetadata.source_format ||
    contentMetadata.format ||
    node.format ||
    node.file_format ||
    ''
  ).trim().toLowerCase()
  if (dataType === 'point_cloud' && ['las', 'laz', 'e57', 'pcd', 'xyz', 'copc'].includes(format)) return true
  return /\.(las|laz|e57|pcd|xyz|copc)$/i.test(selectedNodePath.value)
})

const spatialInfoTooltip = computed(() => {
  if (!hasGeometry.value) return ''

  const parts = []
  const geometryColumns = props.previewData?.geometry_columns || []
  const srid = props.previewData?.source_srid || 0
  const sourceCRS = String(props.previewData?.source_crs || '').trim()
  const extent = props.previewData?.extent || []

  // 几何列
  if (geometryColumns.length > 0) {
    parts.push(`${t('manager.explorer.geometryColumns')}: ${geometryColumns.join(', ')}`)
  }

  // SRID
  if (srid > 0) {
    parts.push(`SRID: ${srid}`)
  }
  if (sourceCRS) {
    parts.push(`${t('manager.explorer.sourceCRS')}: ${sourceCRS}`)
  }

  // 空间范围
  if (extent && extent.length === 4) {
    const [minX, minY, maxX, maxY] = extent
    parts.push(`${t('manager.explorer.spatialExtent')}:\n  minX: ${minX}\n  minY: ${minY}\n  maxX: ${maxX}\n  maxY: ${maxY}`)
  }

  return parts.join('\n')
})

const spatialPreviewTarget = computed(() => {
  if (isMetadataOnly.value) return null
  if ((!hasGeometry.value && !isRasterCOGSourceNode.value && !isRasterMosaicNode.value && !isModel3DGLBSourceNode.value && !isGaussianSplatKSplatSourceNode.value && !isPointCloudCOPCSourceNode.value) || !props.selectedNode) return null
  const node = props.selectedNode
  const locator = String(node.locator || node.id || '').trim()
  let parsedLocator = null
  if (locator) {
    try {
      parsedLocator = parseLocator(locator)
    } catch (_error) {
      parsedLocator = null
    }
  }
  const engine = Number(
    node.engineId ||
    node.engine_id ||
    parsedLocator?.engineId ||
    props.previewData?.engineId ||
    props.previewData?.engine_id ||
    engineId.value ||
    0
  )
  if (!engine) return null
  const locatorType = String(parsedLocator?.type || node.nodeType || node.type || '').toLowerCase()
  const schema = String(node.schema || '').trim()
  const table = String(node.table || '').trim()
  const geometryColumns = Array.isArray(props.previewData?.geometry_columns)
    ? props.previewData.geometry_columns
    : []
  const metadata = props.previewData?.metadata || {}
  const rasterSpatial = rasterSpatialFacts(props.previewData, node)
  const extent = Array.isArray(props.previewData?.extent)
    ? props.previewData.extent
    : Array.isArray(metadata.extent)
      ? metadata.extent
      : Array.isArray(rasterSpatial.extent)
        ? rasterSpatial.extent
      : []
  return {
    engineId: engine,
    schema,
    table,
    locator,
    itemID: Number(parsedLocator?.itemId || props.previewData?.item_id || props.previewData?.itemId || 0),
    locatorType,
    geometryColumn: String(props.previewData?.geometry_column || geometryColumns[0] || '').trim(),
    geometryColumns: geometryColumns.map((column) => String(column || '').trim()).filter(Boolean),
    sourceSRID: Number(props.previewData?.source_srid || metadata.source_srid || rasterSpatial.srid || props.previewData?.srid || 0),
    extentSRID: Number(props.previewData?.extent_srid || metadata.extent_srid || rasterSpatial.extent_srid || rasterSpatial.srid || props.previewData?.srid || 0),
    extent,
    recordCount: Number(props.previewData?.total || props.previewData?.rows?.length || 0)
  }
})

const showQuickViewActions = computed(() => {
  return !!spatialPreviewTarget.value && (!!quickViewStatus.value || !!quickViewLoadError.value)
})

const showVectorTileSetAction = computed(() => {
  return isVectorTilePreviewTarget(spatialPreviewTarget.value)
})

const isSelectedChildPreviewActive = computed(() => {
  if (!store.selectedRefPath && !store.selectedChildName && !store.selectedNestedChildPath) return false
  return multiRefOptions.value.length > 0 || previewPluginName.value === 'container-preview'
})

const isQuickViewActive = computed(() => {
  return shouldUseBackendQuickViewRenderer(activePreviewMode.value, quickViewStatus.value, {
    selectedChildPreview: isSelectedChildPreviewActive.value
  })
})

const model3DTilesFormats = computed(() => Array.isArray(quickViewStatus.value?.model3d_tiles?.formats)
  ? quickViewStatus.value.model3d_tiles.formats
  : [])
const readyModel3DTilesFormats = computed(() => model3DTilesFormats.value.filter((item) => item.status === 'ready' && item.preview_url))
const selectedModel3DTilesResult = computed(() => readyModel3DTilesFormats.value.find((item) => item.target_format === selectedModel3DTilesFormat.value) || readyModel3DTilesFormats.value[0] || null)
const model3DTilesFormatLabel = (format) => format === 's3m' ? 'S3M' : '3D Tiles'
const model3DTilesQuickViewLabel = (format) => format === 's3m'
  ? t('manager.explorer.s3mTileQuickView')
  : t('manager.explorer.threeDTilesTileQuickView')
const model3DTilesUnavailableReason = (reason) => {
  const key = String(reason || '').trim()
  const known = new Set(['workflow_engine_discovery_unavailable', 'workflow_engine_list_failed', 'operator_unavailable', 'result_ready', 'generation_running'])
  return known.has(key) ? t(`manager.explorer.model3DTilesReason.${key}`) : key
}
const model3DTilesSegmentOptions = computed(() => readyModel3DTilesFormats.value.map((item) => ({ label: model3DTilesQuickViewLabel(item.target_format), value: item.target_format })))

watch(readyModel3DTilesFormats, (formats) => {
  if (!formats.some((item) => item.target_format === selectedModel3DTilesFormat.value)) {
    selectedModel3DTilesFormat.value = formats[0]?.target_format || ''
  }
}, { immediate: true })

const quickViewRenderSource = computed(() => {
  const selected = selectedModel3DTilesResult.value
  if (selected) return selected.target_format === 's3m' ? 'model3d_s3m' : 'model3d_3d_tiles'
  return resolveQuickViewRenderSource(quickViewStatus.value)
})
const isRasterQuickView = computed(() => isRasterQuickViewRenderSource(quickViewRenderSource.value))

const quickViewRenderer = computed(() => {
  if (selectedRefRasterQuickViewStatus.value) return RasterTIFFQuickView
  if (!isQuickViewActive.value) return null
  if (quickViewRenderSource.value === 'direct_flatgeobuf') return FlatGeobufQuickView
  if (isRasterQuickView.value) return RasterTIFFQuickView
  if (quickViewRenderSource.value === 'model_3d_glb') return Model3DPreview
  if (quickViewRenderSource.value === 'gaussian_splat_ksplat') return GaussianSplatPreview
  if (quickViewRenderSource.value === 'point_cloud_copc') return PointCloudPreview
  if (quickViewRenderSource.value === 'model3d_3d_tiles') return ThreeDTilesPreview
  if (quickViewRenderSource.value === 'model3d_s3m') return S3MPreview
  if (isTileQuickViewRenderSource(quickViewRenderSource.value)) return VectorTilePreview
  return null
})

const canUseQuickViewAction = (action) => hasQuickViewAction(quickViewStatus.value, action)

const showBackToBasicPreviewAction = computed(() => {
  return canUseQuickViewAction('back_to_basic_preview')
})

const showSwitchQuickViewAction = computed(() => {
  return canUseQuickViewAction('switch_quick_view')
})

const showTileCacheGenerationAction = computed(() => {
  return canUseQuickViewAction('generate_vector_tile_cache')
})

const showRasterCOGGenerationAction = computed(() => {
  return canUseQuickViewAction('generate_raster_cog')
})

const isExternalOptimizationTarget = computed(() => {
  return quickViewStatus.value?.optimization?.target_kind === 'external_3857_materialized_view'
})

const isStaleOptimizationTarget = computed(() => {
  return quickViewStatus.value?.optimization?.status === 'stale'
})

const quickViewStatusText = computed(() => {
  if (isExternalOptimizationTarget.value) {
    return t('manager.spatialPreview.externalOptimizationTargetReady')
  }
  if (isStaleOptimizationTarget.value) {
    return t('manager.spatialPreview.optimizationTargetStale')
  }
  return t('manager.spatialPreview.quickViewReady')
})

const quickViewUnavailableText = computed(() => {
  return quickViewReasonText(t, quickViewStatus.value?.unavailable_reason) ||
    t('manager.spatialPreview.quickViewUnavailable')
})

const showQuickViewUnavailableNotice = computed(() => {
  return shouldShowQuickViewUnavailableNoticeForStatus(quickViewStatus.value)
})

const showVectorMaterializedViewAction = computed(() => {
  return canUseQuickViewAction('generate_vector_materialized_view')
})

const showMvtGridToggle = computed(() => {
  return isQuickViewActive.value && isTileQuickViewRenderSource(quickViewRenderSource.value)
})

const quickViewSourceContext = computed(() => ({
  engineId: Number(quickViewStatus.value?.source_engine_id || spatialPreviewTarget.value?.engineId || 0),
  schema: String(quickViewStatus.value?.source_schema || spatialPreviewTarget.value?.schema || '').trim(),
  table: String(quickViewStatus.value?.source_table || spatialPreviewTarget.value?.table || '').trim(),
  geometryColumn: String(quickViewStatus.value?.quick_view?.geometry_column || spatialPreviewTarget.value?.geometryColumn || '').trim()
}))

const quickViewState = computed(() => {
  const state = quickViewStatus.value?.view_state || previewState.value?.view_state
  return state && typeof state === 'object' && !Array.isArray(state) ? state : {}
})

const quickViewRendererStateKey = computed(() => {
  if (quickViewRenderSource.value === 'model_3d_glb') return 'scene_3d'
  if (quickViewRenderSource.value === 'gaussian_splat_ksplat') return 'scene_3d'
  if (quickViewRenderSource.value === 'point_cloud_copc') return 'scene_3d'
  if (quickViewRenderSource.value === 'model3d_3d_tiles' || quickViewRenderSource.value === 'model3d_s3m') return 'scene_3d'
  if (quickViewRenderSource.value === 'direct_flatgeobuf' || isTileQuickViewRenderSource(quickViewRenderSource.value)) return 'map'
  if (isRasterQuickView.value) return 'map'
  return ''
})

const quickViewArtifactVersion = computed(() => {
  const source = quickViewRenderSource.value
  if (source === 'model3d_3d_tiles' || source === 'model3d_s3m') {
    const selected = selectedModel3DTilesResult.value
    return String(selected?.last_execution_id || selected?.result_id || '').trim()
  }
  if (source === 'model_3d_glb') {
    const result = quickViewStatus.value?.model_3d || {}
    return String(result.last_execution_id || result.result_id || '').trim()
  }
  if (source === 'gaussian_splat_ksplat') {
    const result = quickViewStatus.value?.gaussian_splat || {}
    return String(result.last_execution_id || result.result_id || '').trim()
  }
  if (source === 'point_cloud_copc') {
    const result = quickViewStatus.value?.point_cloud || {}
    return String(result.last_execution_id || result.result_id || '').trim()
  }
  return ''
})

const basicPreviewRendererStateKey = computed(() => {
  if (previewPluginName.value === 'grid-file-preview' && props.previewData?.object?.attributes?.format_info?.netcdf) return 'grid'
  if (previewPluginName.value === 'point-cloud') return 'scene_3d'
  if (previewPluginName.value === 'model-3d') return 'scene_3d'
  if (previewPluginName.value === 'gaussian-splat') return 'scene_3d'
  if (previewPluginName.value === 'tiles-3d') return 'scene_3d'
  if (previewPluginName.value === 'cad') return 'map'
  if (previewPluginName.value === 'map' || previewPluginName.value === 'table') return 'map'
  return ''
})

function objectState(value) {
  return value && typeof value === 'object' && !Array.isArray(value) ? value : {}
}

function rendererState(mode, renderer) {
  if (!mode || !renderer) return {}
  const modeState = objectState(quickViewState.value[mode])
  return objectState(modeState[renderer])
}

const activeQuickViewState = computed(() => {
  const state = rendererState('quick_view', quickViewRendererStateKey.value)
  if (quickViewRendererStateKey.value !== 'scene_3d') return state
  if (state.render_source !== quickViewRenderSource.value) return {}
  const artifactVersion = quickViewArtifactVersion.value
  if (artifactVersion && state.artifact_version !== artifactVersion) return {}
  return state
})

const activeBasicPreviewState = computed(() => {
  if (basicPreviewRendererStateKey.value === 'grid') return objectState(previewState.value?.view_state?.basic_preview?.grid)
  return rendererState('basic_preview', basicPreviewRendererStateKey.value)
})

const activeBasicTableState = computed(() => rendererState('basic_preview', 'table'))

function mergeRendererState(mode, renderer, state) {
  const currentModeState = objectState(quickViewState.value[mode])
  return {
    ...quickViewState.value,
    [mode]: {
      ...currentModeState,
      [renderer]: state
    }
  }
}

function scheduleQuickViewStateSave(nextState, immediate = false) {
  const locator = String(props.selectedNode?.locator || '').trim()
  if (!locator) return
  if (quickViewStateSaveTimer) {
    window.clearTimeout(quickViewStateSaveTimer)
  }
  if (quickViewStatus.value) {
    quickViewStatus.value = {
      ...quickViewStatus.value,
      view_state: nextState
    }
  }
  previewState.value = {
    ...(previewState.value || {}),
    view_state: nextState
  }
  const save = async () => {
    quickViewStateSaveTimer = 0
    try {
      await quickViewAPI.updateViewStateByLocator(locator, nextState)
    } catch (error) {
      console.error('保存预览视角状态失败:', error)
      if (immediate) ElMessage.error(t('gridPreview.saveFailed'))
    }
  }
  if (immediate) save()
  else quickViewStateSaveTimer = window.setTimeout(save, 800)
}

function handleBasicTableStateChange(state) {
  handleRendererStateChange('basic_preview', 'table', state)
}

function handleRendererStateChange(mode, renderer, state) {
  if (!mode || !renderer || !state || typeof state !== 'object' || Array.isArray(state)) return
  scheduleQuickViewStateSave(mergeRendererState(mode, renderer, state))
}

const quickViewRendererProps = computed(() => {
  if (selectedRefRasterQuickViewStatus.value) {
    return { status: selectedRefRasterQuickViewStatus.value }
  }
  const target = spatialPreviewTarget.value
  if (!target || !quickViewStatus.value) return {}
  if (quickViewRenderSource.value === 'direct_flatgeobuf') {
    return {
      status: quickViewStatus.value,
      viewState: activeQuickViewState.value
    }
  }
  if (isRasterQuickView.value) {
    return {
      status: quickViewStatus.value,
      viewState: activeQuickViewState.value
    }
  }
  if (quickViewRenderSource.value === 'model_3d_glb') {
    const previewURL = quickViewStatus.value?.quick_view?.preview_url || quickViewStatus.value?.model_3d?.preview_url || ''
    return {
      data: {
        mode: 'object',
        object: {
          content_type: 'model/gltf-binary',
          url: previewURL,
          content: {
            kind: 'model_3d',
            frontend_renderer: 'model_3d',
            url: previewURL,
            metadata: {
              format: 'glb',
              render_source: 'model_3d_glb',
              preview_artifact_status: 'ready',
              model_3d: {
                ...(quickViewStatus.value?.model_3d || {}),
                artifact_format: 'glb',
                model_kind: quickViewStatus.value?.model_3d?.model_kind || 'mesh_scene'
              }
            }
          }
        }
      },
      viewState: activeQuickViewState.value
    }
  }
  if (quickViewRenderSource.value === 'gaussian_splat_ksplat') {
    const previewURL = quickViewStatus.value?.quick_view?.preview_url || quickViewStatus.value?.gaussian_splat?.preview_url || ''
    return {
      data: {
        mode: 'object',
        object: {
          content_type: 'application/vnd.gaussian-ksplat',
          url: previewURL,
          content: {
            kind: 'gaussian_splat',
            frontend_renderer: 'gaussian_splat',
            url: previewURL,
            metadata: {
              format: 'ksplat',
              gaussian_splat: {
                ...(quickViewStatus.value?.gaussian_splat || {}),
                format: 'ksplat'
              }
            }
          }
        }
      },
      viewState: activeQuickViewState.value
    }
  }
  if (quickViewRenderSource.value === 'point_cloud_copc') {
    const previewURL = quickViewStatus.value?.quick_view?.preview_url || quickViewStatus.value?.point_cloud?.preview_url || ''
    return {
      data: {
        mode: 'object',
        object: {
          content_type: 'application/vnd.laszip+copc',
          url: previewURL,
          content: {
            kind: 'point_cloud',
            frontend_renderer: 'point_cloud',
            url: previewURL,
            metadata: {
              format: 'copc',
              render_source: 'point_cloud_copc',
              preview_artifact_status: 'ready',
              point_cloud: {
                ...(quickViewStatus.value?.point_cloud || {}),
                format: 'copc'
              }
            }
          }
        }
      },
      viewState: activeQuickViewState.value
    }
  }
  if (quickViewRenderSource.value === 'model3d_3d_tiles' || quickViewRenderSource.value === 'model3d_s3m') {
    const selected = selectedModel3DTilesResult.value
    const previewURL = selected?.preview_url || ''
    const isS3M = selected?.target_format === 's3m'
    return {
      data: {
        mode: 'object',
        object: {
          content_type: isS3M ? 'application/vnd.supermap.s3m-config' : 'application/json',
          url: previewURL,
          content: {
            kind: 'model_3d', frontend_renderer: isS3M ? 's3m' : '3d_tiles', url: previewURL,
            metadata: {
              format: isS3M ? 's3m' : '3dtiles',
              source_format: isS3M ? 's3m' : '3dtiles',
              manifest_encoding: isS3M ? selected?.manifest_encoding : '',
              tile_extension: isS3M ? selected?.tile_extension : '',
              texture_compression: isS3M ? selected?.texture_compression : '',
              geometry_compression: isS3M ? selected?.geometry_compression : '',
              s3m_version: isS3M ? selected?.s3m_version : ''
            }
          }
        }
      },
      viewState: activeQuickViewState.value
    }
  }
  const source = quickViewSourceContext.value
  return {
    locator: target.locator,
    engineId: source.engineId,
    schema: source.schema,
    table: source.table,
    geom: source.geometryColumn,
    tileUrlTemplate: quickViewStatus.value?.quick_view?.tile_url_template || '',
    tileRenderInfo: quickViewStatus.value?.quick_view || {},
    renderSource: quickViewRenderSource.value,
    defaultTileCacheId: quickViewStatus.value?.default_vector_tile_cache_id || '',
    showMvtGrid: mvtGridVisible.value,
    viewState: activeQuickViewState.value
  }
})

const showQuickViewRenderer = computed(() => Boolean(quickViewRenderer.value))

const quickViewRenderKey = computed(() => {
  if (selectedRefRasterQuickViewStatus.value) {
    return [
      'quick-view-ref-raster',
      store.selectedRefPath,
      selectedRefRasterQuickViewStatus.value.quick_view.preview_url
    ].join('-')
  }
  const target = spatialPreviewTarget.value
  if (!target) return 'quick-view-empty'
  return [
    'quick-view',
    quickViewSourceContext.value.engineId,
    quickViewSourceContext.value.schema || target.locator,
    quickViewSourceContext.value.table || target.locatorType,
    quickViewRenderSource.value,
    quickViewStatus.value?.default_vector_tile_cache_id || '',
    quickViewStatus.value?.quick_view?.flatgeobuf_url || '',
    quickViewStatus.value?.quick_view?.preview_url || '',
    quickViewStatus.value?.model_3d?.result_id || '',
    quickViewStatus.value?.gaussian_splat?.result_id || '',
    quickViewStatus.value?.point_cloud?.result_id || '',
    selectedModel3DTilesResult.value?.result_id || ''
  ].join('-')
})

const loadQuickViewStatus = async () => {
  const target = spatialPreviewTarget.value
  quickViewLoadError.value = ''
  quickViewRequestSeq += 1
  const seq = quickViewRequestSeq
  if (!target) {
    quickViewStatus.value = null
    quickViewStatusLocator = ''
    return
  }
  const locator = target.locator || ''
  if (quickViewStatusLocator !== locator) {
    quickViewStatus.value = null
    quickViewStatusLocator = locator
  }
  try {
    const status = await quickViewAPI.getQuickViewCapabilityByLocator(target.locator)
    if (seq === quickViewRequestSeq) {
      quickViewStatus.value = status
      quickViewStatusLocator = locator
      quickViewTileAdvisory.value = null
      quickViewTileLastNotice.value = { key: '', at: 0 }
      if (status?.preferred_mode === 'map_quick_view' && status?.can_use_quick_view) {
        activePreviewMode.value = 'map_quick_view'
      } else {
        activePreviewMode.value = 'basic_preview'
      }
    }
  } catch (error) {
    if (seq === quickViewRequestSeq) {
      if (quickViewStatusLocator !== locator) {
        quickViewStatus.value = null
      }
      quickViewLoadError.value = t('manager.spatialPreview.quickViewLoadFailed')
    }
    console.error('加载快显状态失败:', error)
  }
}

const loadPreviewState = async (locator) => {
  const sequence = ++stateLoadSequence
  previewState.value = null
  loadedStateLocator.value = ''
  writableStateLocator.value = ''
  if (!locator) return
  try {
    const early = store.locatedFile?.takeState(locator)
    const result = await (early || quickViewAPI.getPreviewStateByLocator(locator))
    if (sequence === stateLoadSequence) {
      previewState.value = result
      writableStateLocator.value = locator
    }
  } catch (error) {
    console.error('加载预览设置失败:', error)
  } finally {
    if (sequence === stateLoadSequence) loadedStateLocator.value = locator
  }
}

const handleSwitchQuickView = async () => {
  const selectionVersion = ++previewModeSelectionVersion
  const target = spatialPreviewTarget.value
  if (!target) return
  quickViewActionLoading.value = true
  try {
    await persistPreferredMode(target.locator, 'map_quick_view')
    if (!generationSelectionIsCurrent(target.locator, selectionVersion)) return
    clearSelectedChildPreview()
    ElMessage.success(t('manager.spatialPreview.switchQuickViewSuccess'))
    await loadQuickViewStatus()
    if (generationSelectionIsCurrent(target.locator, selectionVersion) && quickViewStatus.value?.can_use_quick_view) {
      activePreviewMode.value = 'map_quick_view'
    }
  } catch (error) {
    console.error('切换快显失败:', error)
    ElMessage.error(t('manager.spatialPreview.switchQuickViewFailed'))
  } finally {
    quickViewActionLoading.value = false
  }
}

const clearSelectedChildPreview = () => {
  store.selectedChildName = ''
  store.selectedChildKey = ''
  store.selectedRefPath = ''
  store.selectedNestedChildPath = ''
  store.activeChildPreviewData = null
  store.childPreviewLoading = false
}

const handleQuickViewStateChange = (state) => {
  const rendererStateValue = quickViewRendererStateKey.value === 'scene_3d'
    ? {
        ...state,
        render_source: quickViewRenderSource.value,
        artifact_version: quickViewArtifactVersion.value
      }
    : state
  handleRendererStateChange('quick_view', quickViewRendererStateKey.value, rendererStateValue)
}

const handleBasicPreviewStateChange = (state) => {
  if (basicPreviewRendererStateKey.value === 'grid') {
    const locator = props.selectedNode?.locator
    if (!locator || writableStateLocator.value !== locator) return
    const current = previewState.value?.view_state || {}
    const next = { ...current, basic_preview: { ...current.basic_preview, grid: state } }
    scheduleQuickViewStateSave(next, true)
    return
  }
  handleRendererStateChange('basic_preview', basicPreviewRendererStateKey.value, state)
}

const handleBackToBasicPreview = async () => {
  const selectionVersion = ++previewModeSelectionVersion
  const target = spatialPreviewTarget.value
  if (!target) return
  quickViewActionLoading.value = true
  try {
    await persistPreferredMode(target.locator, 'basic_preview')
    if (!generationSelectionIsCurrent(target.locator, selectionVersion)) return
    activePreviewMode.value = 'basic_preview'
    await loadQuickViewStatus()
  } catch (error) {
    console.error('返回基础预览失败:', error)
    if (generationSelectionIsCurrent(target.locator, selectionVersion)) activePreviewMode.value = 'basic_preview'
  } finally {
    quickViewActionLoading.value = false
  }
}

const handleGenerateTileCache = async () => {
  const target = spatialPreviewTarget.value
  if (!target?.locator) return
  quickViewActionLoading.value = true
  try {
    await executeConfirmedQuickViewAction(target.locator, 'generate_vector_tile_cache')
    ElMessage.success(t('manager.derivedTasks.executeQueued'))
    await loadQuickViewStatus()
  } catch (error) {
    ElMessage.error(error?.response?.data?.error || t('manager.derivedTasks.executeFailed'))
  } finally {
    quickViewActionLoading.value = false
  }
}

const handleGenerateVectorTileSet = async () => {
  const target = spatialPreviewTarget.value
  if (!target?.locator) return
  await navigateManagerRoute(router, {
    name: 'SpatialDataTasks',
    query: {
      task_type: 'vector_tile_set_generation',
      create: '1',
      locator: target.locator
    }
  })
}

const handleVectorMaterializedView = async () => {
  const target = spatialPreviewTarget.value
  if (!target?.locator) return
  quickViewActionLoading.value = true
  try {
    await executeConfirmedQuickViewAction(target.locator, 'generate_vector_materialized_view')
    ElMessage.success(t('manager.derivedTasks.executeQueued'))
    await loadQuickViewStatus()
  } catch (error) {
    ElMessage.error(error?.response?.data?.error || t('manager.derivedTasks.executeFailed'))
  } finally {
    quickViewActionLoading.value = false
  }
}

const handleGenerateRasterCOG = async () => {
  const target = spatialPreviewTarget.value
  if (!target || !quickViewStatus.value) return
  rasterCOGGenerationLoading.value = true
  try {
    const execution = await executeConfirmedQuickViewAction(target.locator, 'generate_raster_cog')
    ElMessage.success(t('manager.spatialPreview.generateRasterCOGSubmitted'))
    const executionID = String(execution?.execution_id || execution?.data?.execution_id || '').trim()
    if (executionID) {
      const result = await waitForRasterCOGExecution(
        executionID,
        (id) => quickViewAPI.getExecutionStatus(id)
      )
      if (result.success) {
        ElMessage.success(t('manager.spatialPreview.generateRasterCOGReady'))
      } else if (result.failed) {
        ElMessage.error(t('manager.spatialPreview.generateRasterCOGExecutionFailed'))
      } else if (!result.completed) {
        ElMessage.warning(t('manager.spatialPreview.generateRasterCOGTimeout'))
      }
    }
    await loadQuickViewStatus()
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') {
      console.error('提交 栅格快显 COG生成失败:', error)
      ElMessage.error(quickViewActionErrorText(t, error, 'manager.spatialPreview.generateRasterCOGFailed'))
    }
  } finally {
    rasterCOGGenerationLoading.value = false
  }
}

const handleGenerateModel3DGLB = async () => {
  const locator = String(props.selectedNode?.locator || props.selectedNode?.id || '').trim()
  if (!locator) {
    ElMessage.warning(t('manager.explorer.model3DGLBMissingIdentity'))
    return
  }
  const selectionVersion = previewModeSelectionVersion
  model3DGLBGenerationLoading.value = true
  try {
    const execution = await executeConfirmedQuickViewAction(locator, 'generate_model_3d_glb',
      objectCanonicalFormat.value === 'max' ? model3DOptions.value : {},
      { hasCurrentResult: quickViewStatus.value?.model_3d?.has_current_result === true })
    const executionID = String(execution?.execution_id || execution?.data?.execution_id || '').trim()
    ElMessage.success(t('manager.explorer.generateModel3DGLBSubmitted'))
    if (!executionID) return
    const result = await waitForRasterCOGExecution(
      executionID,
      (id) => quickViewAPI.getExecutionStatus(id),
      { maxAttempts: 60, intervalMs: 2000 }
    )
    if (result.success) {
      ElMessage.success(t('manager.explorer.generateModel3DGLBReady'))
    } else if (result.failed) {
      ElMessage.error(t('manager.explorer.generateModel3DGLBExecutionFailed'))
    } else if (!result.completed) {
      ElMessage.warning(t('manager.explorer.generateModel3DGLBTimeout'))
    }
    if (!result.success || !generationSelectionIsCurrent(locator, selectionVersion)) return
    await refreshPreviewAfterArtifactReady('model_3d_glb')
    await activateGeneratedQuickView(locator, selectionVersion, 'model_3d_glb')
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') {
      console.error('提交三维模型 GLB 快显生成失败:', error)
      ElMessage.error(quickViewActionErrorText(t, error, 'manager.explorer.generateModel3DGLBFailed'))
    }
  } finally {
    model3DGLBGenerationLoading.value = false
  }
}

const handleGenerateGaussianSplatKSplat = async () => {
  const locator = String(props.selectedNode?.locator || props.selectedNode?.id || '').trim()
  if (!locator) {
    ElMessage.warning(t('manager.explorer.gaussianSplatKSplatMissingIdentity'))
    return
  }
  const selectionVersion = previewModeSelectionVersion
  gaussianSplatKSplatGenerationLoading.value = true
  try {
    const execution = await executeConfirmedQuickViewAction(locator, 'generate_gaussian_splat_ksplat')
    const executionID = String(execution?.execution_id || execution?.data?.execution_id || '').trim()
    ElMessage.success(t('manager.explorer.generateGaussianSplatKSplatSubmitted'))
    if (!executionID) return
    const result = await waitForRasterCOGExecution(
      executionID,
      (id) => quickViewAPI.getExecutionStatus(id),
      { maxAttempts: 60, intervalMs: 2000 }
    )
    if (result.success) {
      ElMessage.success(t('manager.explorer.generateGaussianSplatKSplatReady'))
    } else if (result.failed) {
      ElMessage.error(t('manager.explorer.generateGaussianSplatKSplatExecutionFailed'))
    } else if (!result.completed) {
      ElMessage.warning(t('manager.explorer.generateGaussianSplatKSplatTimeout'))
    }
    if (!result.success || !generationSelectionIsCurrent(locator, selectionVersion)) return
    await refreshPreviewAfterArtifactReady('gaussian_splat_ksplat')
    await activateGeneratedQuickView(locator, selectionVersion, 'gaussian_splat_ksplat')
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') {
      console.error('提交 3DGS KSplat 快显生成失败:', error)
      ElMessage.error(t('manager.explorer.generateGaussianSplatKSplatFailed'))
    }
  } finally {
    gaussianSplatKSplatGenerationLoading.value = false
  }
}

const handleGeneratePointCloudCOPC = async () => {
  const locator = String(props.selectedNode?.locator || props.selectedNode?.id || '').trim()
  if (!locator) {
    ElMessage.warning(t('manager.explorer.pointCloudCOPCMissingIdentity'))
    return
  }
  const selectionVersion = previewModeSelectionVersion
  pointCloudCOPCGenerationLoading.value = true
  try {
    const execution = await executeConfirmedQuickViewAction(locator, 'generate_point_cloud_copc')
    const executionID = String(execution?.execution_id || execution?.data?.execution_id || '').trim()
    ElMessage.success(t('manager.explorer.generatePointCloudCOPCSubmitted'))
    if (!executionID) return
    const result = await waitForRasterCOGExecution(
      executionID,
      (id) => quickViewAPI.getExecutionStatus(id),
      { maxAttempts: 60, intervalMs: 2000 }
    )
    if (result.success) {
      ElMessage.success(t('manager.explorer.generatePointCloudCOPCReady'))
    } else if (result.failed) {
      ElMessage.error(t('manager.explorer.generatePointCloudCOPCExecutionFailed'))
    } else if (!result.completed) {
      ElMessage.warning(t('manager.explorer.generatePointCloudCOPCTimeout'))
    }
    if (!result.success || !generationSelectionIsCurrent(locator, selectionVersion)) return
    await refreshPreviewAfterArtifactReady('point_cloud_copc')
    await activateGeneratedQuickView(locator, selectionVersion, 'point_cloud_copc')
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') {
      console.error('提交点云 COPC 快显生成失败:', error)
      ElMessage.error(t('manager.explorer.generatePointCloudCOPCFailed'))
    }
  } finally {
    pointCloudCOPCGenerationLoading.value = false
  }
}

const handleGenerateModel3DTiles = async (targetFormat) => {
  const locator = String(props.selectedNode?.locator || props.selectedNode?.id || '').trim()
  const format = String(targetFormat || '').trim()
  const action = format === 's3m' ? 'generate_model3d_s3m' : 'generate_model3d_3d_tiles'
  if (!locator || !canUseQuickViewAction(action)) {
    ElMessage.warning(t('manager.explorer.model3DTilesMissingIdentity'))
    return
  }
  const selectionVersion = previewModeSelectionVersion
  model3DTilesGenerationLoading.value = true
  try {
    const execution = await executeConfirmedQuickViewAction(locator, action)
    const executionID = String(execution?.execution_id || execution?.data?.execution_id || '').trim()
    ElMessage.success(t('manager.explorer.generateModel3DTilesSubmitted'))
    if (!executionID) return
    const result = await waitForRasterCOGExecution(executionID, (id) => quickViewAPI.getExecutionStatus(id), { maxAttempts: 180, intervalMs: 2000 })
    if (result.failed) ElMessage.error(t('manager.explorer.generateModel3DTilesFailed'))
    if (!result.success || !generationSelectionIsCurrent(locator, selectionVersion)) return
    await loadQuickViewStatus()
    if (readyModel3DTilesFormats.value.some(item => item.target_format === format)) {
      selectedModel3DTilesFormat.value = format
      await activateGeneratedQuickView(locator, selectionVersion, format === 's3m' ? 'model3d_s3m' : 'model3d_3d_tiles')
    }
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') {
      console.error('提交分块三维模型瓦片生成失败:', error)
      ElMessage.error(t('manager.explorer.generateModel3DTilesFailed'))
    }
  } finally {
    model3DTilesGenerationLoading.value = false
  }
}

const handleTileAdvisory = (advisory) => {
  quickViewTileAdvisory.value = advisory
  const action = tileAdvisoryAction(advisory, quickViewStatus.value, spatialPreviewTarget.value?.sourceSRID)
  const notice = shouldShowQuickViewTileAdvisoryNotice(quickViewTileLastNotice.value, action, advisory, quickViewStatus.value)
  quickViewTileLastNotice.value = notice.lastNotice
  if (notice.show) {
    ElMessage.warning(tileAdvisoryMessage(t, action, advisory, quickViewStatus.value))
  }
}

watch(
  [
    () => spatialPreviewTarget.value
      ? `${spatialPreviewTarget.value.locator}:${spatialPreviewTarget.value.recordCount}`
      : '',
    () => isRasterCOGSourceNode.value ? props.metadataRevision : 0
  ],
  loadQuickViewStatus,
  { immediate: true }
)

watch(
  [() => String(props.selectedNode?.locator || '').trim(), () => auth.user?.id, () => auth.authContext?.context?.tenant_id],
  ([locator]) => loadPreviewState(locator),
  { immediate: true }
)

// 对象存储元数据相关计算属性
const showObjectInfo = computed(() => {
  return (previewMode.value === 'object' || previewMode.value === 'node') &&
         props.previewData?.object &&
         props.previewData.object.node_type === 'object'
})

// Markdown 切换
const markdownRawMode = ref(false)
const isMarkdownContent = computed(() => {
  return (props.previewData?.object?.content?.kind || '').toLowerCase() === 'markdown'
})

const xmlRawMode = ref(false)
const isXMLContent = computed(() => isXMLTextPreview(props.previewData))

const objectSizeBytes = computed(() => {
  return objectData.value?.size_bytes || 0
})

const objectContentType = computed(() => {
  return objectData.value?.content_type || ''
})

const objectContentMetadata = computed(() => {
  return objectData.value?.content?.metadata || {}
})

const model3DGLBPromptMetadata = computed(() => {
  const metadata = objectContentMetadata.value || {}
  if (String(metadata.preview_artifact_status || '').trim() === 'ready') {
    return null
  }
  const taskType = String(metadata.task_type || metadata.preview_artifact_task_type || '').trim()
  if (taskType !== 'model_3d_glb_generation') {
    return null
  }
  return metadata
})

const model3DTilesPromptMetadata = computed(() => {
  const metadata = objectContentMetadata.value || {}
  if (String(metadata.preview_artifact_status || '').trim() === 'ready') {
    return null
  }
  const taskType = String(metadata.task_type || metadata.preview_artifact_task_type || '').trim()
  const sourceFormat = String(
    metadata.source_format ||
    objectData.value?.attributes?.item?.format ||
    ''
  ).trim().toLowerCase()
  if (taskType !== 'model3d_tiles_generation' || sourceFormat !== 'osgb_scene') {
    return null
  }
  return metadata
})

const parseSelectedLocator = () => {
  const locator = String(props.selectedNode?.locator || props.selectedNode?.id || '').trim()
  if (!locator) return { locator: '', parsed: null }
  try {
    return { locator, parsed: parseLocator(locator) }
  } catch (_error) {
    return { locator, parsed: null }
  }
}

const model3DTilesSourcePayload = computed(() => {
  const metadata = model3DTilesPromptMetadata.value
  const node = props.selectedNode || {}
  const { locator, parsed: parsedLocator } = parseSelectedLocator()
  if (!metadata || !locator) return null
  const engineID = Number(
    parsedLocator?.engineId ||
    node.engineId ||
    node.engine_id ||
    objectData.value?.engine_id ||
    objectData.value?.engineId ||
    0
  )
  if (!engineID) return null
  const storage = objectData.value?.attributes?.storage || {}
  const sizeBytes = Number(
    objectData.value?.size_bytes ||
    storage.total_size ||
    storage.size ||
    0
  )
  return {
    item_locator: locator,
    source_engine_id: engineID,
    item_id: Number(parsedLocator?.itemId || props.previewData?.item_id || 0),
    format: 'osgb_scene',
    source_size_bytes: Number.isFinite(sizeBytes) ? sizeBytes : 0
  }
})

const showModel3DGLBGenerationAction = computed(() => {
  return canUseQuickViewAction('generate_model_3d_glb')
})

const showGaussianSplatKSplatGenerationAction = computed(() => {
  return canUseQuickViewAction('generate_gaussian_splat_ksplat')
})
const gaussianSplatKSplatActionText = computed(() => {
  return t('manager.explorer.generateGaussianSplatKSplat')
})

const showPointCloudCOPCGenerationAction = computed(() => {
  return canUseQuickViewAction('generate_point_cloud_copc')
})

const showModel3DTaskPrompt = computed(() => Boolean(model3DGLBPromptMetadata.value || model3DTilesPromptMetadata.value))
const model3DTaskPromptFormat = computed(() => {
  const metadata = model3DTilesPromptMetadata.value || model3DGLBPromptMetadata.value || {}
  return String(metadata.source_format || objectData.value?.attributes?.item?.format || '').trim().toLowerCase() || '-'
})
const model3DTaskPromptTitle = computed(() => (
  model3DTilesPromptMetadata.value
    ? t('manager.explorer.model3DTilesPromptTitle')
    : t('manager.explorer.model3DGLBPromptTitle')
))
const model3DTaskPromptDescription = computed(() => (
  model3DTilesPromptMetadata.value
    ? t('manager.explorer.model3DTilesPromptDescription')
    : t('manager.explorer.model3DGLBPromptDescription')
))
const formatByteCount = (value) => {
  const bytes = Number(value || 0)
  if (!Number.isFinite(bytes) || bytes <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let size = bytes
  let unitIndex = 0
  while (size >= 1024 && unitIndex < units.length - 1) {
    size /= 1024
    unitIndex += 1
  }
  return `${size.toFixed(size >= 10 || unitIndex === 0 ? 0 : 1)} ${units[unitIndex]}`
}
const model3DTaskPromptSizeText = computed(() => {
  const storage = objectData.value?.attributes?.storage || {}
  const sizeBytes = Number(
    model3DTilesSourcePayload.value?.source_size_bytes ||
    quickViewStatus.value?.model_3d?.size_bytes ||
    objectData.value?.size_bytes ||
    storage.total_size ||
    storage.size ||
    0
  )
  return formatByteCount(sizeBytes)
})
const model3DTaskPromptPath = computed(() => {
  return objectData.value?.path || props.selectedNode?.path || props.selectedNode?.label || '-'
})

watch(() => props.selectedNode?.locator, () => { model3DOptions.value = {} })

const scannedItemFacts = computed(() => Object.fromEntries(
  (props.itemMeta?.attributes || []).map(attribute => [attribute.key, attribute.value])
))

const objectCanonicalFormat = computed(() => {
  return String(
    objectContentMetadata.value?.format ||
    objectData.value?.attributes?.item?.format ||
    scannedItemFacts.value?.item?.format ||
    props.previewData?.format ||
    props.selectedNode?.format ||
    ''
  ).trim()
})
const canSegmentSelectedImage = computed(() => {
  const attrs = scannedItemFacts.value || {}
  const item = objectData.value?.attributes?.item || attrs.item || {}
  const file = item.refs?.length === 1 ? item.refs[0] : null
  const oneTiff = item.format === 'tiff' && item.layout === 'multi' && file?.primary && file?.required
  if (!props.selectedNode?.locator || (item.layout !== 'single' && !oneTiff) || store.selectedChildName || (store.selectedRefPath && store.selectedRefPath !== file?.path)) return false
  if (objectCanonicalFormat.value === 'jpeg') return previewPluginName.value === 'image'
  const profile = objectData.value?.attributes?.format_info?.tiff?.profile || attrs.format_info?.tiff?.profile
  return objectCanonicalFormat.value === 'tiff' && ['geotiff', 'cog'].includes(profile)
})
const showElevationProfile = computed(() => {
  const child = store.activeChildPreviewData
  return !isQuickViewActive.value && objectData.value?.content?.json?.format === 'geopackage' &&
    Boolean(props.selectedNode?.locator && store.selectedChildName) &&
    !store.selectedRefPath && !store.selectedNestedChildPath && child?.mode === 'table' &&
    ELEVATION_PROFILE_FIELDS.every(field => child.columns?.includes(field))
})
const showStaticTrajectory = computed(() => canPreviewStaticTrajectory({
  format: objectCanonicalFormat.value,
  itemType: props.itemMeta?.item_type || props.selectedNode?.type,
  mode: props.previewData?.mode,
  childName: store.selectedChildName,
  refPath: store.selectedRefPath
}))
const loadStaticTrajectoryTable = (signal, selection) => readStaticTrajectoryTable(client, props.selectedNode.locator, signal, selection)

const showDelimitedReadSettings = computed(() => ['csv', 'tsv'].includes(objectCanonicalFormat.value) && !store.selectedRefPath && !store.selectedChildName)
const scannedEncoding = computed(() => scannedItemFacts.value?.format_info?.[objectCanonicalFormat.value]?.encoding || objectData.value?.attributes?.format_info?.[objectCanonicalFormat.value]?.encoding || 'utf-8')
const scannedHasHeader = computed(() => scannedItemFacts.value?.type_info?.table?.native?.has_header ?? objectData.value?.attributes?.type_info?.table?.native?.has_header ?? true)
const csvEncoding = ref('utf-8')
const csvHasHeader = ref(true)
watch([() => props.selectedNode?.locator, scannedEncoding, scannedHasHeader], () => {
  csvEncoding.value = scannedEncoding.value
  csvHasHeader.value = scannedHasHeader.value
}, { immediate: true })

const currentItemFormatLabel = computed(() => {
  const format = objectCanonicalFormat.value || String(
    props.selectedNode?.format ||
    props.selectedNode?.file_format ||
    ''
  ).trim()
  return format ? dataFormatDisplayName(format) : ''
})

function metadataValue(key) {
  const value = objectContentMetadata.value?.[key]
  return value !== undefined && value !== null && value !== '' ? value : undefined
}

function mediaDurationSeconds() {
  const durationMS = metadataValue('duration_ms')
  if (durationMS === undefined || durationMS === null || durationMS === '') return undefined
  const value = Number(durationMS)
  return Number.isFinite(value) ? value / 1000 : undefined
}

const objectFileTypeLabel = computed(() => {
  const canonicalFormat = objectCanonicalFormat.value
  if (canonicalFormat) {
    return t('manager.explorer.fileTypeExt', { ext: dataFormatDisplayName(canonicalFormat) })
  }

  const contentType = objectContentType.value
  const path = objectData.value?.path || ''

  // 从 content_type 推断文件类型
  if (contentType.startsWith('image/')) {
    const format = contentType.split('/')[1].toUpperCase()
    return t('manager.explorer.fileTypeImage', { format })
  } else if (contentType.includes('pdf')) {
    return t('manager.explorer.fileTypePdf')
  } else if (contentType.includes('json')) {
    return t('manager.explorer.fileTypeJson')
  } else if (contentType.includes('text')) {
    return t('manager.explorer.fileTypeText')
  } else if (contentType.includes('video')) {
    return t('manager.explorer.fileTypeVideo')
  } else if (contentType.includes('audio')) {
    return t('manager.explorer.fileTypeAudio')
  }

  // 从文件扩展名推断
  const ext = path.split('.').pop()?.toUpperCase()
  if (ext) {
    return t('manager.explorer.fileTypeExt', { ext })
  }

  return t('manager.explorer.fileTypeGeneric')
})

// 图片尺寸信息
const objectImageDimensions = computed(() => {
  if (!objectContentType.value.startsWith('image/')) {
    return null
  }

  const width = metadataValue('width')
  const height = metadataValue('height')

  if (width && height) {
    return `${width} × ${height}`
  }

  return null
})

// 对象元数据 Tooltip 内容（统一显示所有元数据信息）
const objectMetadataTooltip = computed(() => {
  const parts = []
  const contentType = objectContentType.value
  const path = objectData.value?.path || ''

  // 图片特有信息
  if (contentType.startsWith('image/')) {
    // 图片尺寸（宽 高）
    const width = metadataValue('width')
    const height = metadataValue('height')
    if (width && height) {
      parts.push(`${t('manager.explorer.metaWidth')} ${width} ${t('manager.explorer.metaHeight')} ${height}`)
    }

    // 文件大小
    if (objectSizeBytes.value > 0) {
      parts.push(`${t('manager.explorer.metaFileSize')}: ${formatFileSize(objectSizeBytes.value)}`)
    }

    // 图片格式
    const format = metadataValue('encoding')
    if (format && format !== contentType.split('/')[1]) {
      parts.push(`${t('manager.explorer.metaFormat')}: ${format}`)
    }

    // 颜色模式
    const colorMode = metadataValue('color_space')
    if (colorMode) {
      parts.push(`${t('manager.explorer.metaColorMode')}: ${colorMode}`)
    }
  }

  // 视频特有信息
  if (contentType.includes('video')) {
    // 文件大小
    if (objectSizeBytes.value > 0) {
      parts.push(`${t('manager.explorer.metaFileSize')}: ${formatFileSize(objectSizeBytes.value)}`)
    }

    // 视频尺寸（宽 × 高）
    const width = metadataValue('width')
    const height = metadataValue('height')

    if (width && height) {
      parts.push(`${t('manager.explorer.metaResolution')}: ${width} × ${height}`)
    }

    // 时长
    const duration = mediaDurationSeconds()
    if (duration) {
      const durationStr = formatDuration(duration)
      parts.push(`${t('manager.explorer.metaDuration')}: ${durationStr}`)
    }

    const encoding = metadataValue('encoding')
    if (encoding) {
      parts.push(`${t('manager.explorer.metaEncoding')}: ${encoding}`)
    }
  }

  // 音频特有信息
  if (contentType.includes('audio')) {
    // 时长
    const duration = mediaDurationSeconds()
    if (duration) {
      const durationStr = formatDuration(duration)
      parts.push(`${t('manager.explorer.metaDuration')}: ${durationStr}`)
    }

    const encoding = metadataValue('encoding')
    if (encoding) {
      parts.push(`${t('manager.explorer.metaEncoding')}: ${encoding}`)
    }
  }

  // PDF 特有信息
  if (contentType.includes('pdf')) {
    const pages = metadataValue('page_count')
    if (pages) {
      parts.push(t('manager.explorer.metaPdfPages', { value: pages }))
    }

    const author = metadataValue('author')
    if (author) {
      parts.push(t('manager.explorer.metaPdfAuthor', { value: author }))
    }

    const title = metadataValue('title')
    if (title) {
      parts.push(t('manager.explorer.metaPdfTitle', { value: title }))
    }

    const creator = metadataValue('creator')
    if (creator) {
      parts.push(t('manager.explorer.metaPdfCreator', { value: creator }))
    }
  }

  // 最后修改时间
  if (objectLastModified.value) {
    parts.push(t('manager.explorer.metaLastModified', { value: objectLastModified.value }))
  }

  return parts.join('\n')
})

// 格式化视频时长（秒转为 HH:MM:SS）
const formatDuration = (seconds) => {
  if (typeof seconds === 'string') {
    seconds = parseFloat(seconds)
  }
  if (isNaN(seconds) || seconds < 0) {
    return t('manager.explorer.metaUnknown')
  }

  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  const secs = Math.floor(seconds % 60)

  if (hours > 0) {
    return `${hours}:${String(minutes).padStart(2, '0')}:${String(secs).padStart(2, '0')}`
  } else {
    return `${minutes}:${String(secs).padStart(2, '0')}`
  }
}

const objectLastModified = computed(() => {
  const lastModified = objectData.value?.last_modified
  if (!lastModified) return null

  try {
    const date = new Date(lastModified)
    return new Intl.DateTimeFormat(undefined, {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false
    }).format(date)
  } catch (e) {
    return null
  }
})

// 格式化文件大小
const formatFileSize = (bytes) => {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

// 判断是否显示向量化按钮（支持向量化的对象、目录、前缀、Bucket）
const showVectorizeButton = computed(() => {
  if (!props.selectedNode) return false
  if (!props.previewData) return false

  const node = props.selectedNode

  // 检查预览模式（对象存储的节点预览模式是 'object' 或 'node'）
  const previewMode = props.previewData.mode || ''
  if (previewMode !== 'object' && previewMode !== 'node') {
    return false
  }

  return canShowVectorizeAction(node, selectedEmbeddingState.value, props.previewData)
})

const showVectorizedIndicator = computed(() => {
  if (!props.selectedNode) return false
  if (!props.previewData) return false
  return isVectorizableObjectNode(props.selectedNode, props.previewData) &&
    selectedEmbeddingState.value?.embedding?.status === 'ready'
})

// 向量化按钮文本
const vectorizeButtonText = computed(() => {
  if (!props.selectedNode) return t('manager.explorer.vectorize')

  const nodeType = normalizedNodeType(props.selectedNode)

  if (nodeType === 'object') {
    return t('manager.explorer.vectorize')
  } else if (isVectorizableRangeNode(props.selectedNode)) {
    return t('manager.explorer.batchVectorize')
  }

  return t('manager.explorer.vectorize')
})

// 处理向量化按钮点击
const handleVectorize = async () => {
  if (!props.selectedNode) return

  const node = props.selectedNode
  const nodeType = normalizedNodeType(node)

  // 创建通知实例
  let notification = null

  try {
    // 解析 locator 提取参数
    const locator = node.locator || node.id
    const loc = parseLocator(locator)
    let request
    if (nodeType === 'object') {
      if (!isVectorizableObjectNode(node, props.previewData) || !loc.itemId) {
        ElMessage.warning(t('manager.explorer.vectorizeSingleFileOnly'))
        return
      }
      request = {
        scope: 'item',
        target: {
          engine_id: loc.engineId,
          item_id: loc.itemId,
          locator
        }
      }
    } else if (isVectorizableRangeNode(node)) {
      if (!loc.nodeId) {
        ElMessage.warning(t('manager.explorer.batchVectorizeDirOnly'))
        return
      }
      request = {
        scope: 'node',
        target: {
          engine_id: loc.engineId,
          node_id: loc.nodeId,
          locator,
          recursive: true
        }
      }
    } else {
      ElMessage.warning(t('manager.explorer.batchVectorizeDirOnly'))
      return
    }

    const response = await client.post('/manager/embedding_executions', request)

    // 获取响应数据
    const responseData = response?.data || response
    console.log('向量化任务响应:', responseData)

    const executionId = responseData?.execution_id
    if (!executionId) {
      ElMessage.success(t('manager.explorer.vectorizeTaskSubmitted'))
      return
    }

    // 显示进度通知
    const targetName = node.label

    notification = ElNotification({
      title: t('manager.explorer.vectorizeInProgress'),
      message: t('manager.explorer.vectorizingTarget', { name: targetName }),
      type: 'info',
      duration: 0, // 不自动关闭
      position: 'bottom-right'
    })

    pollTaskStatus(executionId, notification, targetName)

  } catch (error) {
    console.error('向量化失败:', error)
    if (notification) {
      notification.close()
    }
    ElMessage.error(t('manager.explorer.vectorizeTaskFailed', { error: error.response?.data?.error || error.message }))
  }
}

// 轮询任务状态
const pollTaskStatus = async (executionId, notification, targetName, maxAttempts = 30) => {
  let attempts = 0
  const pollInterval = 2000 // 2秒

  const poll = async () => {
    try {
      attempts++

      const response = await client.get(`/manager/executions/${executionId}`)
      const payload = response?.data || response
      const data = payload?.data || payload

      console.log(`[轮询 ${attempts}/${maxAttempts}] execution 状态:`, data.status)

      if (data.status === 'success') {
        // 任务成功完成
        notification.close()
        await loadSelectedItemEmbeddingState()

        const metadata = data.metadata || {}
        const total = metadata.total || 0
        const generated = metadata.generated || 0
        const rebuilt = metadata.rebuilt || 0
        const skipped = metadata.ready_skipped || 0
        const failed = metadata.failed || 0
        const successMessage = total > 0
          ? t('manager.explorer.vectorizeBatchStats', {
              name: targetName,
              total,
              vectorized: generated + rebuilt,
              skipped,
              failed
            })
          : t('manager.explorer.vectorizeSuccess', { name: targetName })

        ElNotification({
          title: failed > 0 ? t('manager.explorer.vectorizeDoneWithFailed') : t('manager.explorer.vectorizeDone'),
          message: successMessage,
          type: failed > 0 ? 'warning' : 'success',
          duration: failed > 0 ? 10000 : 5000,
          position: 'bottom-right'
        })
        return
      }

      if (['failed', 'timeout', 'cancelled', 'canceled'].includes(data.status)) {
        // 任务失败
        notification.close()
        ElNotification({
          title: t('manager.explorer.vectorizeFailed2'),
          message: data.error_details?.category
            ? t(`common.executionFailure.${data.error_details.category}`)
            : t('manager.explorer.vectorizeUnknownError'),
          type: 'error',
          duration: 8000,
          position: 'bottom-right'
        })
        return
      }

      // 任务仍在运行
      if (data.status === 'running' || data.status === 'pending') {
        if (attempts >= maxAttempts) {
          // 达到最大轮询次数
          notification.close()
          ElNotification({
            title: t('manager.explorer.vectorizeTimeout'),
            message: t('manager.explorer.vectorizeTimeoutMsg'),
            type: 'warning',
            duration: 6000,
            position: 'bottom-right'
          })
          return
        }

        // 继续轮询
        setTimeout(poll, pollInterval)
        return
      }

    } catch (error) {
      console.error('轮询任务状态失败:', error)

      if (error.response?.status === 404) {
        // 任务不存在（可能已被清理）
        notification.close()
        ElNotification({
          title: t('manager.explorer.vectorizeTaskDone'),
          message: t('manager.explorer.vectorizeTaskDoneMsg'),
          type: 'info',
          duration: 5000,
          position: 'bottom-right'
        })
        return
      }

      // 其他错误，继续轮询
      if (attempts < maxAttempts) {
        setTimeout(poll, pollInterval)
      } else {
        notification.close()
        ElNotification({
          title: t('manager.explorer.vectorizeStatusFailed'),
          message: t('manager.explorer.vectorizeStatusFailedMsg'),
          type: 'warning',
          duration: 5000,
          position: 'bottom-right'
        })
      }
    }
  }

  // 开始第一次轮询
  setTimeout(poll, pollInterval)
}

const handlePageChange = (page) => {
  emit('page-change', page)
}

const handleChildChange = (payload) => {
  emit('child-change', payload)
}

const handleMultiRefChange = (path) => {
  const refPath = path === combinedMultiRefValue ? '' : (path || '')
  activeMultiRefPath.value = path || combinedMultiRefValue
  emit('child-change', {
    childName: '',
    refPath,
    refSwitch: true
  })
}

const handleNavigate = (path) => {
  emit('navigate', path)
}
</script>

<style scoped>
.preview-panel {
  flex: 1;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--addp-bg-primary) !important;
}

.preview-panel :deep(.el-card) {
  background: var(--addp-bg-primary) !important;
  border-color: var(--addp-border-color) !important;
}

.preview-panel :deep(.el-card__body) {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background: var(--addp-bg-primary) !important;
}

.panel-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  font-weight: 600;
  gap: 12px;
}

.header-left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  flex: 1 1 18rem;
  min-width: 0;
}

.header-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.table-info {
  display: flex;
  align-items: center;
  gap: 8px;
}

.object-info {
  display: flex;
  align-items: center;
  gap: 8px;
}

.info-badge {
  display: flex;
  align-items: center;
  gap: 4px;
  font-weight: 600;
}

.info-badge.clickable {
  cursor: help;
}

.info-badge .el-icon {
  font-size: 14px;
}

.csv-encoding-select,
.csv-header-select {
  width: 125px;
  flex-shrink: 0;
}

.panel-actions {
  display: flex;
  max-width: 100%;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  justify-content: flex-end;
}

.quick-view-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.mvt-grid-switch {
  --el-switch-on-color: #ff2d20;
}

.mvt-grid-switch :deep(.el-switch__label) {
  color: var(--addp-text-secondary);
  font-weight: 600;
}

.mvt-grid-switch :deep(.el-switch__label.is-active) {
  color: #ff2d20;
}

.quick-view-status-badge {
  width: 24px;
  justify-content: center;
  padding: 0;
}

.quick-view-status-icon {
  width: 24px;
  height: 24px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 24px;
  font-size: 16px;
  cursor: help;
}

.quick-view-status-icon.is-info {
  color: var(--el-color-info);
}

.quick-view-status-icon.is-danger {
  color: var(--el-color-danger);
}

.empty-state {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--addp-bg-primary) !important;
}

.preview-content {
  --addp-preview-text-max-height: none;
  flex: 1;
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  gap: 10px;
  background: var(--addp-bg-primary) !important;
}

.preview-content.is-document-flow {
  overflow: auto;
  align-items: stretch;
}

.preview-content.is-document-flow > :deep(.markdown-preview-container),
.preview-content.is-document-flow > .graph-preview-layout {
  flex: 0 0 auto;
}

.quick-view-renderer {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  border: 1px solid var(--el-border-color-light);
  border-radius: 6px;
}

.model3d-task-prompt {
  flex: 0 0 auto;
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(260px, 420px);
  gap: 16px;
  align-items: start;
  padding: 14px 16px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 6px;
  background: var(--el-fill-color-blank);
}

.model3d-task-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.model3d-task-desc {
  margin-top: 6px;
  color: var(--addp-text-secondary);
  font-size: 13px;
  line-height: 1.6;
}

.model3d-task-facts {
  display: grid;
  gap: 8px;
  margin: 0;
}

.model3d-task-facts > div {
  display: grid;
  grid-template-columns: 92px minmax(0, 1fr);
  gap: 8px;
  font-size: 12px;
}

.model3d-task-facts dt {
  color: var(--addp-text-tertiary);
}

.model3d-task-facts dd {
  min-width: 0;
  margin: 0;
  color: var(--addp-text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.preview-advisory {
  flex: 0 0 auto;
}

.preview-advisory-body {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  width: 100%;
}

.advisory-tip-icon {
  flex: 0 0 auto;
  color: var(--el-color-info);
  cursor: help;
}

.preview-ref-toolbar {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 6px;
  background: var(--el-fill-color-blank);
}

.preview-ref-label {
  color: var(--addp-text-secondary);
  font-size: 13px;
  white-space: nowrap;
}

.preview-ref-select {
  width: min(420px, 100%);
}

.graph-preview-layout {
  display: grid;
  grid-template-rows: auto auto;
  gap: 12px;
  overflow: visible;
}

.graph-sample-panel {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--addp-border-color);
  border-radius: 6px;
  background: var(--addp-bg-secondary);
  padding: 10px 12px;
}

.graph-sample-header {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}

.graph-sample-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.graph-sample-count {
  font-size: 12px;
  color: var(--addp-text-secondary);
}

.model3d-tiles-format-switcher {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
}

.current-item-format {
  flex: 0 0 auto;
}

.graph-sample-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(360px, 1fr));
  gap: 12px;
}

.graph-sample-table {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.graph-sample-subtitle {
  flex: 0 0 auto;
  font-size: 12px;
  color: var(--addp-text-secondary);
}

.graph-sample-table :deep(.el-table) {
  border: 1px solid var(--addp-border-color);
  border-radius: 6px;
}

.graph-overview-table {
  display: flex;
  flex-direction: column;
  gap: 8px;
  overflow: visible;
}

.graph-overview-hint {
  flex: 0 0 auto;
  font-size: 12px;
  color: var(--addp-text-secondary);
}

.graph-overview-table :deep(.el-table) {
  border: 1px solid var(--addp-border-color);
  border-radius: 6px;
}

.graph-overview-pagination {
  flex: 0 0 auto;
  display: flex;
  justify-content: flex-end;
}

.graph-overview-table :deep(.el-table__row) {
  cursor: pointer;
}

.graph-overview-table :deep(.active-graph-overview-row > td.el-table__cell) {
  background: var(--el-color-primary-light-9);
}

/* 强制覆盖 Element Plus Empty 组件的背景 */
.preview-panel :deep(.el-empty) {
  background: transparent !important;
}

.preview-panel :deep(.el-empty__description) {
  color: var(--addp-text-secondary) !important;
}

@media (max-width: 768px) {
  .model3d-task-prompt {
    grid-template-columns: 1fr;
  }

  .model3d-task-facts > div {
    grid-template-columns: 78px minmax(0, 1fr);
  }
}
</style>

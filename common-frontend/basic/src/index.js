export { default as FieldHelp } from './components/FieldHelp.vue'
// 注意：预览组件（MarkdownPreview、OfficePreview 等）包含重型依赖（marked、mammoth、jszip 等），
// 已移至 ./previews 单独入口，避免不需要预览的模块引入这些依赖。
// 如需预览组件，请从 '@common-ui/previews' 导入。

export { default as AutoRefreshControl } from './components/AutoRefreshControl.vue'
export { createAutoRefresh, autoRefreshOptions } from './utils/autoRefresh.mjs'
export { createAutoFilter } from './utils/autoFilter.mjs'
export { default as RuntimeInstanceTimeFilter } from './components/RuntimeInstanceTimeFilter.vue'
export * from './utils/runtimeInstanceTime.mjs'
export { default as RuntimeInstanceStopReasonSelect } from './components/RuntimeInstanceStopReasonSelect.vue'
export * from './utils/runtimeInstanceStopReason.mjs'
export { getRegisteredEndpoint } from './utils/moduleRuntimeEndpoint.mjs'

// Basic UI Components (no map dependencies)
export { default as BusinessDomainSelect } from './components/BusinessDomainSelect.vue'
export { buildBusinessDomainOptions, businessDomainReferenceOptions } from './utils/businessDomainOptions.mjs'
export { default as EngineTypeIcon } from './components/EngineTypeIcon.vue'
export { default as StorageEngineForm } from './components/StorageEngineForm.vue'
export { default as ResourceTree } from './components/ResourceTree.vue'
export { default as ResourceTreePicker } from './components/ResourceTreePicker.vue'
export { default as ResourceTreeSelect } from './components/ResourceTreeSelect.vue'
export { default as AuthLoginFlow } from './components/AuthLoginFlow.vue'
export { default as StatusAnnouncer } from './components/StatusAnnouncer.vue'
export { default as TransferConfigCheckReport } from './components/TransferConfigCheckReport.vue'
export { projectTransferConfigCheckReport, isTransferConfigCheckReport } from './utils/transferConfigCheckReport.mjs'
export { CONSOLE_ROUTE_ACCESS, consoleRouteAccess, allowsConsoleRoute } from './authorization/consoleRouteAccess'
export { default as ExecutionParameterForm } from './components/ExecutionParameterForm.vue'
export { default as ExecutionSteps } from './components/ExecutionSteps.vue'
export { default as ExecutionEvents } from './components/ExecutionEvents.vue'
export { default as ExecutionFailure } from './components/ExecutionFailure.vue'
export * from './utils/executionFailure.mjs'
export { buildExecutionResultRoute } from './utils/executionNavigation.mjs'
export { default as ExecutionResultPage } from './components/ExecutionResultPage.vue'
export { default as IcebergTableStructure } from './components/IcebergTableStructure.vue'
export { default as MonitorExecutionsButton } from './components/MonitorExecutionsButton.vue'
export { default as TabularResultRenderer } from './components/TabularResultRenderer.vue'
export { default as DataPagination } from './components/DataPagination.vue'
export { default as ExportDialog } from './components/ExportDialog.vue'
export { default as ScalarValueRenderer } from './components/ScalarValueRenderer.vue'
export {
  formatResultCell,
  isStructuredResultValue,
  lastPage,
  normalizeTabularColumns,
  paginateRows,
  presentResultCell,
  safeStructuredResultJSON,
  tabularCellValue
} from './utils/tabularResult'
export { formatScalarValue, validateScalarValueResult } from './utils/scalarValueResult.mjs'
export {
  defaultFieldPresentation,
  fieldPresentationFor,
  fieldPresentationLabel,
  formatFieldPresentationValue,
  formatFieldPresentationValueWithState,
  presentFieldValue
} from './utils/fieldPresentation.mjs'

// Schedule Components
export { default as ScheduleConfig } from './components/ScheduleConfig.vue'
export { default as ScheduleDisplay } from './components/ScheduleDisplay.vue'

// Utils
export { formatBytes, scaleByteValue, scaleDurationValue, formatDurationSeconds, formatDate, safeStringify } from './utils/formatters'
export * from './utils/schedule'
export * from './utils/index'
export * from './utils/exportSession'
export * from './utils/fieldTypes'
export * from './utils/dynamicSchemaColumns'
export * from './utils/engineDisplay'
export * from './utils/engineCapabilities.mjs'
export * from './utils/documentCapabilities.mjs'
export * from './utils/engineAvailability'
export * from './utils/transientRequest'
export * from './utils/consoleBridge'
export * from './utils/taskOwnerUrl'
export * from './composables/useConsolePageDescriptor'
export * from './utils/moduleRouteNavigation'
export * from './utils/standardElementRoute.mjs'
export * from './utils/engineResourceRoute.mjs'
export * from './utils/managerDataExplorerRoute'
export * from './utils/orchestrationRoute'
export * from './utils/recoverableRouteState'
export * from './utils/resourceSelection'
export * from './utils/engineCatalogTree.mjs'
export * from './utils/engineApprovalInitialization.mjs'
export * from './utils/gitCatalogIdentity.mjs'
export * from './utils/resourceCandidateSelection.mjs'
export * from './utils/continuousExecution'
export * from './utils/executionLineagePresentation'
export * from './utils/executionStepObservation.mjs'
export * from './utils/focus'
export * from './utils/latestRequest'
export * from './utils/loginRedirect.mjs'
export { toAmisResponse, toAmisListResponse, createAmisInterceptor } from './utils/amis-adaptor'

// Types
export * from './types/index'
export * from './types/tree'
// resourceLocator 已经通过 types/index 导出，无需重复

// Resource capability APIs
export { detectTableMetadata, getResourceFields, getResourceItemByCatalogPath } from './api/resourceCapability'
export { getResourceFacts } from './api/resourceFacts'
export { queryReferenceParts, quoteQueryIdentifier, nativeCatalogSegmentText, nativeCatalogPathText, renderQueryReference } from './utils/queryReference.mjs'

// Resource Tree API
export {
  getResourceTree,
  getResourceTreeAncestors,
  getResourceTreeNode,
  listResourceTreeEngines,
  listSourceEngines,
  refreshResourceTreeNode,
  searchResourceTree
} from './api/resourceTree'

// Composables - Authentication
export {
  createAuthGuard,
  createAuthInterceptor,
  createAuthenticatedFetch,
  createRefreshInterceptor,
  buildLoginRedirectURL,
  createAuthAPI,
  createAPIClient,
  createAuthStore
} from './composables/useAuth'
export {
  createIframeAuthCoordinator,
  getAccessToken,
  getAccessTokenExpiresAt,
  setRuntimeAccessToken,
  clearRuntimeAccessToken,
  subscribeAccessToken
} from './auth/authSession'

// Composables - Tree Management
export { useTreeCache, useTreeLoader } from './composables'

// Composables - Resizable
export { useElementFullscreen } from './composables/useElementFullscreen'
export { useResizable } from './composables/useResizable'
export { readBrowserPreference, tenantUserBrowserPreferenceKey, writeBrowserPreference } from './utils/tenantUserBrowserPreference'

// Composables - Theme Management
export { useTheme } from './composables/useTheme'
export { THEME_CONFIGS, THEME_VALUES, getThemeConfig, isThemeDark } from './config/themes'

// Theme Components
export { default as ThemeSwitcher } from './components/ThemeSwitcher.vue'

// Composables - I18n
export {
  createAddpI18n,
  useAddpI18n,
  getCurrentLang,
  SUPPORTED_LANGS,
  SUPPORTED_LANGUAGES,
  DEFAULT_LANG
} from './composables/useAddpI18n'

// I18n Components
export { default as LangSwitcher } from './components/LangSwitcher.vue'

export { createOrchestrationAPI } from './utils/orchestrationAPI'
export { matchesOrchestrationTask } from './utils/orchestrationRoute'
export { default as ProductionRunActions } from "./components/ProductionRunActions.vue"
export { default as DefinitionComparison } from "./components/DefinitionComparison.vue"
export { compareSections, nodeSections } from "./utils/definitionComparison.mjs"
export { default as ProductionHealth } from "./components/ProductionHealth.vue"
export { default as ProductionImpact } from "./components/ProductionImpact.vue"
export { default as OrchestrationExecuteButton } from './components/OrchestrationExecuteButton.vue'
export { default as RelatedOrchestrationsDialog } from './components/RelatedOrchestrationsDialog.vue'

export { useUnsavedChangesGuard, useConsoleUnsavedChangesGuard } from './composables/useUnsavedChangesGuard'

export { default as ParameterValueInput } from './components/ParameterValueInput.vue'

export { default as ParameterCaption } from './components/ParameterCaption.vue'

export { createModelMetricAPI, publishedMetricSources } from './api/modelMetrics.js'
export { default as ProtectionAccessRequestDialog } from './components/ProtectionAccessRequestDialog.vue'

export { createNavigationDraftSlot, takeConsoleNavigationDraft } from './utils/navigationDraft.mjs'
export { default as HostNodeFilters } from './components/HostNodeFilters.vue'
export { resolveHostNodeFilters, hostNodeKinds } from './utils/hostNodeFilters.mjs'
export { default as HostNodeSelect } from './components/HostNodeSelect.vue'

export { resolveRoleName, resolveRoleDescription } from './utils/rolePresentation.mjs'

export { default as FieldMaskingChoices } from './components/FieldMaskingChoices.vue'

export { default as CleanupAdmission } from './components/CleanupAdmission.vue'
export { default as CleanupModuleResults } from './components/CleanupModuleResults.vue'
export * from './utils/cleanupObservation.mjs'
export { createLatestRequestScope } from './utils/latestRequestScope.mjs'

export { MAX_IDENTITY_TREE_ITEMS, readDataItemIdentityTree, buildDataItemIdentityTree } from './utils/dataItemIdentityTree.mjs'

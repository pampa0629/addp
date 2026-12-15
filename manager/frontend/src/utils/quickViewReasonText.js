const QUICK_VIEW_REASON_KEYS = {
  'spatial metadata is incomplete': 'manager.spatialPreview.spatialMetadataIncomplete',
  'quick view geometry metadata is unavailable': 'manager.spatialPreview.quickViewGeometryUnavailable',
  'quick view CRS is not renderable': 'manager.spatialPreview.quickViewCRSNotRenderable',
  'quick view row count is unavailable': 'manager.spatialPreview.quickViewRowCountUnavailable',
  'direct FlatGeobuf quick view exceeds row limit': 'manager.spatialPreview.directFlatGeobufRowLimitExceeded',
  'tile generation requires geometry metadata': 'manager.spatialPreview.tileGenerationRequiresGeometry',
  'tile generation requires numeric SRID': 'manager.spatialPreview.tileGenerationRequiresNumericSRID',
  'tile generation requires spatial extent': 'manager.spatialPreview.tileGenerationRequiresSpatialExtent',
  'tile generation is unavailable': 'manager.spatialPreview.tileGenerationUnavailable',
  'requires_cog_generation': 'manager.spatialPreview.requiresCOGGeneration',
  'requires_managed_cog': 'manager.spatialPreview.requiresManagedCOG',
  'missing_spatial_extent': 'manager.spatialPreview.missingSpatialExtent',
  'missing_tiff_content_versions': 'manager.explorer.tiffMetadataIncomplete',
  'missing_crs': 'manager.spatialPreview.missingCRS',
  'client_render_budget_exceeded': 'manager.spatialPreview.clientRenderBudgetExceeded',
  'gaussian_splat_preview_not_supported': 'manager.spatialPreview.gaussianSplatPreviewNotSupported',
  'requires_ksplat_generation': 'manager.spatialPreview.requiresKSplatGeneration',
  'source_format_direct_preview': 'manager.spatialPreview.sourceFormatDirectPreview',
  'model_3d_glb_source_not_supported': 'manager.spatialPreview.model3DGLBSourceNotSupported',
  'raster preview URL is unavailable': 'manager.spatialPreview.missingQuickViewURL'
}

export function quickViewReasonText(t, reason) {
  const normalized = String(reason || '').trim()
  const key = QUICK_VIEW_REASON_KEYS[normalized]
  return key ? t(key) : normalized
}

export function quickViewActionErrorText(t, error, fallbackKey) {
  const status = error?.response?.status
  const code = error?.response?.data?.error_code
  if (status === 409 && code === 'tiff_metadata_incomplete') {
    return t('manager.explorer.tiffMetadataIncomplete')
  }
  if (status === 409 && code === 'source_composition_incomplete') {
    return t('manager.explorer.quickViewSourceCompositionIncomplete')
  }
  if (status === 403 && code === 'source_authorization_required') {
    return t('manager.explorer.quickViewSourceAuthorizationRequired')
  }
  if (status === 403) return t('manager.explorer.quickViewPermissionDenied')
  return t(fallbackKey)
}

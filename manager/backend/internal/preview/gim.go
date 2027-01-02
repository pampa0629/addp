package preview

import (
	"bytes"
	"context"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format/plugins/gim"
	"github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/manager/internal/models"
)

// GIM inventory is content. Never derive it from metadata visibility or
// forward a user credential, source path or storage connection to Model3D.
func (r *PreviewResolver) previewGIM(ctx context.Context, req *PreviewResolverRequest, source *PreviewRequest) (*PreviewResult, error) {
	item := req.MetaItem
	target := source.ProviderPath
	if req.CheckModelInventoryRead == nil || req.TenantID == nil || *req.TenantID == 0 || req.Engine.TenantID == nil ||
		*req.Engine.TenantID != *req.TenantID || req.Engine.Version <= 0 ||
		req.Locator.EngineID != req.Engine.ID || item == nil || item.ID == 0 || item.TenantID != *req.TenantID ||
		item.EngineID != req.Engine.ID || item.ItemType != req.ItemType || item.FullName != req.ItemFullName || source.PhysicalPath != item.FullName ||
		!gim.MatchesSource(req.Engine.ID, req.Engine.EngineType, item.ItemType, item.FullName, plugin.GetString(plugin.ConnectionInfo(req.Engine.ConnectionInfo), "bucket"), target) ||
		item.Fingerprint != req.ItemFingerprint || req.ItemFingerprint != commonModels.GenerateItemFingerprint(req.Engine.ID, item.FullName) ||
		req.GridSlice != nil || req.TrajectorySelection != nil || source.ChildName != "" || source.RefPath != "" || source.NestedChildPath != "" {
		return nil, ErrSourceAuthorizationRequired
	}
	attrs := source.Attributes
	if source.ScannedDepth != "deep" || jsonmap.String(attrs, "storage", "engine_type") != req.Engine.EngineType ||
		jsonmap.String(attrs, "storage", "physical_path") != item.FullName || itemDataTypeFromMetaAttributes(attrs) != "model_3d" || itemLayoutFromMetaAttributes(attrs) != "single" ||
		jsonmap.Section(attrs, "item.format_plugin") != nil || !gim.ValidFacts(attrs) {
		return nil, ErrPreviewSourceRefreshRequired
	}
	req.CheckDatasetRead = func(c context.Context) error { return req.CheckModelInventoryRead(c, target) }
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := req.CheckDatasetRead(ctx); err != nil {
		return nil, err
	}
	client := r.runtimeDescriptorListClientForTenant(req.TenantID)
	if client == nil {
		return nil, ErrPreviewSourceUnavailable
	}
	host, err := gim.Resolve(ctx, client, true)
	if err != nil {
		return nil, ErrPreviewSourceUnavailable
	}
	if err = req.CheckDatasetRead(ctx); err != nil {
		return nil, err
	}
	var snapshot bytes.Buffer
	if err = stageVerifiedFile(ctx, source, &snapshot, jsonmap.Int64(attrs, "storage", "total_size"), jsonmap.String(attrs, "storage", "content_hash")); err != nil {
		return nil, err
	}
	if err = req.CheckDatasetRead(ctx); err != nil {
		return nil, err
	}
	inventory, err := gim.Inventory(ctx, host, &snapshot, jsonmap.Int64(attrs, "format_info.gim", "tower_count"), jsonmap.Int64(attrs, "format_info.gim", "wire_count"))
	if err != nil {
		return nil, ErrPreviewSourceUnavailable
	}
	if err = req.CheckDatasetRead(ctx); err != nil {
		return nil, err
	}
	total := len(inventory.Rows)
	result := &models.TablePreview{Mode: "model_3d", PreviewKind: "gim_inventory", Rows: inventory.Rows, GIMStrings: inventory.Strings, Columns: []string{"kind", "id", "label", "parameter", "measure"}, Total: &total, Page: 1, PageSize: total}
	r.attachItemMeta(result, req)
	return r.buildPreviewResult(result, req), nil
}

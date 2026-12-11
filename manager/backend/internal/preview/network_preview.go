package preview

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/instanceprovider"
	"github.com/addp/common/engine/plugin"
	supermap "github.com/addp/common/engine/plugins/supermap_workflow"
	"github.com/addp/common/jsonmap"
	"github.com/addp/manager/internal/models"
)

var (
	ErrPreviewSDXDatasetUnsupported = errors.New("SDX dataset does not support preview")
	ErrPreviewSDXReadOnlyRequired   = errors.New("SDX network preview requires a read-only source connection")
)

// The user selects a presentation, never a physical table. Only the
// tenant-bound primary item can supply the current read boundary.
func (q *PreviewResolverRequest) IsNativeDataset() bool {
	return q.MetaItem != nil && q.Engine != nil && q.Engine.EngineType == "postgresql" && q.ItemType == "table" &&
		jsonmap.String(q.MetaItem.Attributes, "type_info.table.native", "scope_format") == datatype.NativeDatasetScope
}

func (r *PreviewResolver) PreviewNetwork(ctx context.Context, q *PreviewResolverRequest, runtime instanceprovider.RuntimeDescriptorClient, part string, authorize func(context.Context, []authorizationfacts.Binding) error) (*PreviewResult, error) {
	if !q.IsNativeDataset() || q.TenantID == nil || *q.TenantID == 0 || q.MetaItem.TenantID != *q.TenantID || q.MetaItem.EngineID != q.Engine.ID ||
		q.Locator == nil || len(q.Locator.Path) != 2 || q.Locator.Path[1] != q.MetaItem.Name || q.Locator.Path[0] != jsonmap.String(q.MetaItem.Attributes, "storage", "schema_name") ||
		!instanceprovider.IsSuperMapSDXPostgreSQLTable(q.Engine, q.Locator.Path[0], q.MetaItem.Name) || r.metaClient == nil || authorize == nil {
		return nil, ErrPreviewRequiresScannedMeta
	}
	if part == "" {
		part = "edges"
	}
	if (part != "edges" && part != "nodes") || q.ChildName != "" || q.RefPath != "" || q.NestedChildPath != "" || q.GridSlice != nil || q.TrajectorySelection != nil || (q.TablePage != nil && q.TablePage.Cursor != "") {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, ErrPreviewRequiresScannedMeta)
	}
	page, size := q.Pagination.Page, q.Pagination.PageSize
	if size <= 0 || page < 1 || page-1 > math.MaxInt32/size {
		return nil, ErrTablePageCursor
	}
	root := plugin.TabularItemPath(q.Engine.ID, plugin.EngineCatalogTermSchema, q.Locator.Path[0], q.MetaItem.Name)
	facts, err := r.metaClient.ReadAuthorizationFacts(ctx, *q.TenantID, []string{q.MetaItem.Fingerprint})
	if err != nil {
		return nil, previewMetadataLookupError(err)
	}
	if facts == nil || len(facts.Data) != 1 || facts.Data[0].Facts == nil {
		return nil, ErrPreviewRequiresScannedMeta
	}
	b, err := facts.Data[0].Facts.ProvePrimaryTarget(root)
	if err != nil || b.ItemFingerprint != q.MetaItem.Fingerprint || b.Scope == nil || b.Scope.Format != datatype.NativeDatasetScope {
		return nil, ErrPreviewRequiresScannedMeta
	}
	q.CheckDatasetRead = func(c context.Context) error { return authorize(c, []authorizationfacts.Binding{b}) }
	if err = q.CheckDatasetRead(ctx); err != nil {
		return nil, err
	}
	provider, err := instanceprovider.Resolve(ctx, runtime, q.Engine, supermap.RequiredTableReadOperators()...)
	if err != nil {
		return nil, ErrPreviewSourceUnavailable
	}
	network, ok := provider.(*supermap.SDXPostgreSQLTableProvider)
	if !ok {
		return nil, ErrPreviewSourceUnavailable
	}
	ctx = plugin.WithPoolEngineVersion(ctx, q.Engine.ID, q.Engine.Version)
	session, info, err := network.OpenNetworkPart(ctx, plugin.ConnectionInfo(q.Engine.ConnectionInfo), root, part, (page-1)*size)
	if errors.Is(err, supermap.ErrReadOnlyWorkspaceRequired) {
		return nil, ErrPreviewSDXReadOnlyRequired
	}
	if err != nil {
		return nil, ErrPreviewSourceUnavailable
	}
	return r.networkPage(ctx, q, part, session, info)
}

func (r *PreviewResolver) networkPage(ctx context.Context, q *PreviewResolverRequest, part string, session plugin.TableReadSession, info *plugin.BatchData) (result *PreviewResult, err error) {
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if closeErr := session.Close(release); closeErr != nil && err == nil {
			result = nil
			err = ErrPreviewSourceUnavailable
		}
	}()
	if q.CheckTableSchema != nil {
		if err = q.CheckTableSchema(info.Fields); err != nil {
			return nil, err
		}
	}
	page, size := q.Pagination.Page, q.Pagination.PageSize
	if err = q.CheckDatasetRead(ctx); err != nil {
		return nil, err
	}
	batch, err := session.ReadBatch(ctx, size+1)
	if err != nil || batch == nil || batch.Offset != int64((page-1)*size) {
		return nil, ErrPreviewSourceUnavailable
	}
	rows := batch.Rows
	more := len(rows) > size
	if more {
		rows = rows[:size]
	}
	names := make([]string, len(info.Fields))
	for i, f := range info.Fields {
		names[i] = f.Name
	}
	geom := databaseGeometryColumns(info.Spatial, info.Fields)
	ref := info.Spatial.PrimaryCRSRef()
	crs := tablePreviewSpatialCRSContract(geom, info.Spatial.PrimarySRIDValue(), ref, info.Spatial.CRSDefinitionByID(ref))
	table := &models.TablePreview{
		Mode: PreviewModeTable, DatasetPart: part, Columns: names, Fields: info.Fields,
		ColumnMetadata: databasePreviewColumnMetadata(info.Fields), Rows: rows, Page: page, PageSize: size, HasMore: more,
		GeometryColumns: geom, GeometryColumn: crs.GeometryColumn, SourceSRID: crs.SourceSRID,
		SourceCRS: crs.SourceCRS, SourceCRSDefinition: crs.SourceCRSDefinition,
		TransformStatus: crs.TransformStatus, PreviewHint: crs.PreviewHint,
	}
	r.attachItemMeta(table, q)
	return r.buildPreviewResult(table, q), nil
}

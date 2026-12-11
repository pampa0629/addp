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
	ErrPreviewSDXReadOnlyRequired   = errors.New("SDX preview requires a read-only source connection")
)

func (q *PreviewResolverRequest) UsesSDXPreview() bool {
	return q.Engine != nil && q.Engine.EngineType == "postgresql" && q.ItemType == "table" &&
		(q.isSDXNetwork() || (q.Locator != nil && len(q.Locator.Path) == 2 &&
			instanceprovider.IsSuperMapSDXPostgreSQLTable(q.Engine, q.Locator.Path[0], q.Locator.Path[1])))
}

func (q *PreviewResolverRequest) isSDXNetwork() bool {
	return q.MetaItem != nil && jsonmap.String(q.MetaItem.Attributes, "type_info.table.native", "scope_format") == datatype.NativeDatasetScope
}

func (r *PreviewResolver) PreviewSDX(ctx context.Context, q *PreviewResolverRequest, runtime instanceprovider.RuntimeDescriptorClient, part string, authorize func(context.Context, []authorizationfacts.Binding) error) (*PreviewResult, error) {
	if !q.UsesSDXPreview() || q.TenantID == nil || *q.TenantID == 0 || q.MetaItem == nil ||
		q.MetaItem.TenantID != *q.TenantID || q.MetaItem.EngineID != q.Engine.ID ||
		q.Locator == nil || len(q.Locator.Path) != 2 ||
		q.Locator.Path[1] != q.MetaItem.Name || q.Locator.Path[0] != jsonmap.String(q.MetaItem.Attributes, "storage", "schema_name") ||
		!instanceprovider.IsSuperMapSDXPostgreSQLTable(q.Engine, q.Locator.Path[0], q.Locator.Path[1]) ||
		r.metaClient == nil || authorize == nil {
		return nil, ErrPreviewRequiresScannedMeta
	}
	// "part" is a presentation of a network DataItem, never a physical
	// table identifier or a way to turn a single-table Grant into a scope.
	network := q.isSDXNetwork()
	if network && part == "" {
		part = "edges"
	}
	if (network && part != "edges" && part != "nodes") || (!network && part != "") ||
		q.ChildName != "" || q.RefPath != "" || q.NestedChildPath != "" || q.GridSlice != nil ||
		q.TrajectorySelection != nil || (q.TablePage != nil && q.TablePage.Cursor != "") {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, ErrPreviewRequiresScannedMeta)
	}
	if q.Pagination == nil {
		return nil, ErrTablePageCursor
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
	var b authorizationfacts.Binding
	if network {
		b, err = facts.Data[0].Facts.ProvePrimaryTarget(root)
		if err == nil && (b.Scope == nil || b.Scope.Format != datatype.NativeDatasetScope) {
			return nil, ErrPreviewRequiresScannedMeta
		}
	} else {
		b, err = facts.Data[0].Facts.ProveNativeTarget(root)
	}
	if err != nil || b.ItemFingerprint != q.MetaItem.Fingerprint {
		return nil, ErrPreviewRequiresScannedMeta
	}
	q.CheckDatasetRead = func(c context.Context) error { return authorize(c, []authorizationfacts.Binding{b}) }
	if err = q.CheckDatasetRead(ctx); err != nil {
		return nil, err
	}
	provider, err := instanceprovider.Resolve(ctx, runtime, q.Engine, supermap.RequiredTablePreviewOperators()...)
	if err != nil {
		return nil, ErrPreviewSourceUnavailable
	}
	sdx, ok := provider.(*supermap.SDXPostgreSQLTableProvider)
	if !ok {
		return nil, ErrPreviewSourceUnavailable
	}
	ctx = plugin.WithPoolEngineVersion(ctx, q.Engine.ID, q.Engine.Version)
	session, info, err := sdx.OpenPreview(ctx, plugin.ConnectionInfo(q.Engine.ConnectionInfo), root, part, (page-1)*size)
	if errors.Is(err, supermap.ErrReadOnlyWorkspaceRequired) {
		return nil, ErrPreviewSDXReadOnlyRequired
	}
	if errors.Is(err, supermap.ErrPreviewDatasetUnsupported) {
		return nil, ErrPreviewSDXDatasetUnsupported
	}
	if err != nil {
		return nil, ErrPreviewSourceUnavailable
	}
	return r.sdxPage(ctx, q, part, session, info)
}

func (r *PreviewResolver) sdxPage(ctx context.Context, q *PreviewResolverRequest, part string, session plugin.TableReadSession, info *plugin.BatchData) (result *PreviewResult, err error) {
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

package api

import (
	"context"
	"math"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	commonjson "github.com/addp/common/jsonmap"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/preview"
	"github.com/google/uuid"
)

type icebergPageCursor struct {
	Tenant                   uint
	Subject, Item, TableUUID string
	EngineVersion            int64
	Page, Size               int
	Version                  plugin.IcebergReadVersion
}

func (h *ExplorerHandler) icebergPreview(tenant uint, subject, credential, cursor string) func(context.Context, *preview.PreviewRequest) (*models.TablePreview, error) {
	return func(ctx context.Context, req *preview.PreviewRequest) (*models.TablePreview, error) {
		if h.tableReadSystem == nil || h.tableCursors == nil {
			return nil, preview.ErrPreviewSourceUnavailable
		}
		current := icebergPageCursor{Tenant: tenant, Subject: subject, Item: req.ItemFingerprint, EngineVersion: req.Engine.Version, TableUUID: commonjson.String(req.Attributes, "type_info.table.native", "table_uuid"), Page: req.Page, Size: req.PageSize}
		if current.TableUUID == "" || current.Item == "" || req.Page < 1 || req.PageSize < 1 || req.PageSize > 2000 || req.Page > math.MaxInt/req.PageSize {
			return nil, preview.ErrTablePageCursor
		}
		var pinned *plugin.IcebergReadVersion
		if req.Page > 1 || cursor != "" {
			var prior icebergPageCursor
			if req.Page == 1 || h.tableCursors.Decode("iceberg-page", cursor, &prior) != nil {
				return nil, preview.ErrTablePageCursor
			}
			version := prior.Version
			prior.Version = plugin.IcebergReadVersion{}
			if prior != current {
				return nil, preview.ErrTablePageCursor
			}
			pinned = &version
		}
		system := h.tableReadSystem.WithTenantID(tenant)
		engines, err := system.ListEngineRuntimeDescriptors(ctx)
		if err != nil {
			return nil, preview.ErrPreviewSourceUnavailable
		}
		var runtime *commonmodels.EngineRuntimeDescriptor
		for i := range engines {
			r := &engines[i]
			if r.EngineType == "duckdb" && r.IsBuiltin && r.LifecycleState == "active" && r.RuntimeEndpoint != nil {
				if runtime != nil {
					return nil, preview.ErrPreviewSourceUnavailable
				}
				runtime = r
			}
		}
		if runtime == nil {
			return nil, preview.ErrPreviewSourceUnavailable
		}
		reference, err := system.IssueIcebergRead(ctx, tenant, client.IcebergReadIntent{ExecutionID: uuid.NewString(), RuntimeEngineID: runtime.ID, EngineVersion: req.Engine.Version, Target: req.ProviderPath, TableUUID: current.TableUUID, Version: pinned, UserCredential: credential})
		if err != nil {
			return nil, err
		}
		page, err := system.FetchIcebergPage(ctx, tenant, runtime, client.IcebergPageRequest{IcebergReadReference: *reference, Offset: (req.Page - 1) * req.PageSize, Limit: req.PageSize})
		if err != nil {
			return nil, err
		}
		if page.TableUUID != current.TableUUID || (pinned != nil && *pinned != page.Version) {
			return nil, preview.ErrTablePageCursor
		}
		result := &models.TablePreview{Mode: "table", Columns: page.Query.Columns, Fields: page.Query.Fields, Rows: page.Query.Rows, Sequential: true, HasMore: page.HasMore, Page: req.Page, PageSize: req.PageSize}
		if result.HasMore {
			current.Page++
			current.Version = page.Version
			result.NextPageCursor, err = h.tableCursors.Encode("iceberg-page", current)
			if err != nil {
				return nil, err
			}
		}
		return result, nil
	}
}

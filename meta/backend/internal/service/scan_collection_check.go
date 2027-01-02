package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

// Bound only after System has verified the frozen scan plan.
type collectionEngineVersionKey struct{}

type collectionAuthorizationClient interface {
	CheckMetaCollection(context.Context, uint, execution.MetaCollectionAccessRequest) (*execution.MetaCollectionAccessObservation, error)
}

func (s *ScanExecutionService) SetCollectionAuthorizationClient(client collectionAuthorizationClient) {
	s.collectionAuthorization = client
}

func (s *ScanExecutionService) bindCollectionRead(ctx context.Context, run *execution.TaskExecution, lease execution.Lease) (context.Context, error) {
	if _, produced := run.ExecutionConfig["initial_production_receipt"]; produced {
		return s.productionReadContext(ctx, run, lease)
	}
	if _, uploaded := run.ExecutionConfig["upload_receipt"]; uploaded {
		return s.uploadReadContext(ctx, run, lease)
	}
	var refresh *authorization.MetadataRefreshScope
	if raw, exists := run.ExecutionConfig["refresh_scope"]; exists {
		encoded, err := json.Marshal(raw)
		if err != nil || json.Unmarshal(encoded, &refresh) != nil || refresh == nil {
			return nil, commonapi.ErrForbidden
		}
	}
	if run.SourceTaskID == nil && refresh == nil {
		profile, _ := run.ExecutionConfig["engine_type"].(string)
		// Trusted production adapters retain their independently verified owner
		// receipt/parent route. Ordinary PG/NFS runs have no unqualified bypass.
		if run.ParentExecutionID == nil && run.Metadata["schema_change_source"] == nil && (profile == "postgresql" || profile == "nfs" || profile == "") {
			return nil, commonapi.ErrForbidden
		}
		return ctx, nil
	}
	if (refresh == nil && run.Source != "meta") || run.ParentExecutionID != nil {
		return nil, commonapi.ErrForbidden
	}
	if s.collectionAuthorization == nil {
		return nil, ErrScanPlanFactsUnavailable
	}
	facts, err := s.GetScanPlanFacts(ctx, uint(run.TenantID), run.ExecutionID)
	if err != nil {
		return nil, err
	}
	if facts.BasisState != authorizationfacts.AuthorizationBasisComplete || (refresh == nil && (facts.ScanDepth != "basic" || facts.TaskID == nil || run.SourceTaskID == nil || *facts.TaskID != *run.SourceTaskID)) || (refresh != nil && facts.RefreshScope == nil) {
		return nil, commonapi.ErrForbidden
	}
	request := execution.MetaCollectionAccessRequest{ExecutionID: run.ExecutionID, Attempt: lease.Attempt, LeaseToken: lease.Token, ExecutionPlanDigest: facts.ExecutionPlanDigest}
	check := scanresource.CollectionReadCheck(func(callCtx context.Context, resource *commonmodels.Engine) error {
		if err := s.checkScanCancellation(callCtx, run.TenantID, run.ExecutionID); err != nil {
			return err
		}
		objectPaths := resource != nil && resource.EngineType == "minio" && refresh != nil &&
			refresh.Query.Kind == "engine" && refresh.Query.Target.Segments[0].Term == plugin.EngineCatalogTermService
		if resource != nil && (resource.ID != facts.EngineID || resource.TenantID == nil || int(*resource.TenantID) != run.TenantID ||
			(refresh == nil && resource.EngineType != "postgresql") || (refresh != nil && !objectPaths && ((resource.EngineType != "postgresql" && resource.EngineType != "nfs") || (resource.EngineType == "postgresql") != (refresh.Query.Target.Segments[0].Term == "server"))) || strconv.FormatInt(resource.Version, 10) != facts.EngineVersion) {
			return commonapi.ErrForbidden
		}
		observed, err := s.collectionAuthorization.CheckMetaCollection(callCtx, uint(run.TenantID), request)
		if err != nil {
			// Preserve a formal denial in the existing safe execution diagnostics;
			// dependency/transport failures must never be classified as denial.
			if status, ok := client.TenantAPIStatusCode(err); ok && status == http.StatusForbidden {
				return errors.Join(commonapi.ErrForbidden, err)
			}
			return err
		}
		if observed == nil || observed.ExecutionID != request.ExecutionID || observed.ExecutionPlanDigest != request.ExecutionPlanDigest || observed.ObservedAt.IsZero() {
			return commonapi.ErrForbidden
		}
		return nil
	})
	if err := check(ctx, nil); err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, collectionEngineVersionKey{}, facts.EngineVersion)
	ctx = scanresource.WithCollectionReadCheck(ctx, check)
	if refresh != nil {
		ctx = scanresource.WithMetadataRefreshScope(ctx, refresh)
		if run.ExecutionConfig["engine_type"] == "minio" {
			return s.bindObjectRefresh(ctx, run, facts.EngineID)
		}
		if refresh.Query.Kind == "node" && run.ExecutionConfig["engine_type"] == "nfs" {
			ctx = scanresource.WithScanCheckpoint(ctx, func(call context.Context) error { return s.checkScanCancellation(call, run.TenantID, run.ExecutionID) })
		}
	}
	return ctx, nil
}

// The execution plan digest includes both selectors. Recheck the ID against
// the frozen fingerprint before narrowing the management scope to one object.
func (s *ScanExecutionService) bindObjectRefresh(ctx context.Context, run *execution.TaskExecution, engineID uint) (context.Context, error) {
	cfg := scanflow.ParseExecutionConfig(run.ExecutionConfig)
	raw, present := run.ExecutionConfig[refreshObjectFingerprint]
	if !present && cfg.ItemID == 0 {
		return ctx, nil
	}
	frozen, _ := raw.(string)
	if frozen == "" || cfg.ItemID == 0 || cfg.ScanDepth != scanflow.ScanDepthDeep || len(cfg.Targets)+len(cfg.CatalogPaths)+len(cfg.RefGroups) != 0 {
		return nil, commonapi.ErrForbidden
	}
	target, fp, err := s.gimRefreshObject(ctx, uint(run.TenantID), engineID, cfg.ItemID)
	if err != nil {
		return nil, err
	}
	if fp != frozen || scanresource.CheckRefreshContent(ctx, target) != nil {
		return nil, commonapi.ErrForbidden
	}
	return scanresource.WithExactRefreshObject(ctx, target), nil
}

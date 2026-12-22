package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/logger"
	"github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/protection"
)

func (s *FederatedQueryService) executePreparedFederation(
	ctx context.Context, tenantID uint, req plugin.FederatedQueryRequest, sampleCredential string,
	prepare func(context.Context) (plugin.PreparedFederatedQuery, error), actor *models.EngineRuntimeDescriptor,
) (*plugin.QueryResult, error) {
	gate, ok := s.protectionGate.(interface {
		BeginFederatedQuery(context.Context, uint, func(context.Context) (plugin.PreparedFederatedQuery, error)) (plugin.PreparedFederatedQuery, func(), error)
	})
	if !ok {
		return nil, fmt.Errorf("%w: prepared federation gate unavailable", protection.ErrRequired)
	}
	prepared, finish, err := gate.BeginFederatedQuery(ctx, tenantID, prepare)
	if err != nil {
		return nil, err
	}
	defer finish()
	readSet, err := prepared.ReadSet(ctx)
	if err != nil || readSet == nil || len(readSet.Paths) == 0 {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	versions := prepared.EngineVersions()
	observation := client.DevelopQueryReadRequest{
		AuthorizationID: req.ExecutionAuthorizationID, ExecutionID: req.ExecutionID,
		SourceVersions: make(map[string]string), ReadSet: readSet, SampleCredential: sampleCredential,
	}
	if req.TargetEngineID != 0 {
		observation.EngineID = strconv.FormatUint(uint64(req.TargetEngineID), 10)
		observation.EngineVersion = versions[req.TargetEngineID]
	}
	for _, path := range readSet.Paths {
		id := strconv.FormatUint(uint64(path.EngineID), 10)
		observation.SourceVersions[id] = versions[path.EngineID]
	}
	nativeTrino, isTrino := prepared.(*trinoQuery)
	if isTrino {
		observation.TrinoSources = nativeTrino.sourceBindings
	}
	observe := func(phase string) (*client.DevelopQueryReadObservation, error) {
		start := time.Now()
		decision, err := observeSQLSourceRead(ctx, s.systemClient, tenantID, observation)
		if isTrino {
			logger.L().InfoContext(ctx, "trino.authorization", "execution_id", req.ExecutionID, "phase", phase, "duration_ms", time.Since(start).Milliseconds(), "success", err == nil)
		}
		switch {
		case errors.Is(err, client.ErrDevelopQueryReadDenied):
			err = plugin.NewQueryError("develop.query.source_read_denied", err)
		case errors.Is(err, client.ErrTrinoSourceBindingStale):
			err = plugin.NewQueryError(client.TrinoSourceBindingStaleCode, err)
		}
		return decision, err
	}
	decision, err := observe("before_read")
	if err != nil {
		return nil, err
	}

	if native, ok := prepared.(*icebergQuery); ok {
		// BeginFederatedQuery proved the entire read set unmanaged and holds
		// its local projection barrier through execution.
		target, err := dataprotection.DataItemTargetFromCatalogPath(plugin.IcebergCatalogModel(), native.table.Target)
		if err != nil {
			return nil, plugin.ErrQueryReadSetUnresolved
		}
		proof, err := sqlSourceReadProof(ctx, tenantID, observation)
		if err != nil {
			return nil, err
		}
		intent, err := currentIcebergSelection(ctx, tenantID, s.systemClient, s.catalog, native.table)
		if err != nil {
			return nil, err
		}
		native.read = func(ctx context.Context, version *plugin.IcebergReadVersion, offset, size int) (*client.IcebergPage, error) {
			system := s.systemClient.WithTenantID(tenantID)
			request := *intent
			request.ExecutionID, request.RuntimeEngineID, request.Version, request.Develop = req.ExecutionID, actor.ID, version, &proof
			request.Protection = client.IcebergProtection{ItemFingerprint: target.ResourceIdentity, State: client.IcebergUnmanaged}
			grouped := request.Aggregate != nil && request.Aggregate.Keys != nil
			if grouped {
				request.GroupLimit = size
			}
			ref, err := system.IssueIcebergRead(ctx, tenantID, request)
			if err != nil {
				return nil, err
			}
			return system.FetchIcebergPage(ctx, tenantID, actor, client.IcebergPageRequest{ExpectGrouping: grouped, ExpectAggregate: request.Aggregate != nil, IcebergReadReference: *ref, Offset: offset, Limit: size})
		}
	}
	executeCtx, cancel := context.WithDeadline(ctx, decision.ExpiresAt)
	defer cancel()
	result, err := prepared.Execute(executeCtx)
	if errors.Is(err, client.ErrManagerPreviewReadDenied) {
		err = plugin.NewQueryError("develop.query.source_read_denied", err)
	}
	if err != nil {
		return nil, err
	}
	if native, ok := prepared.(*icebergQuery); ok && (native.table.Filter != nil || native.table.Aggregate != nil) {
		if _, err := currentIcebergSelection(ctx, tenantID, s.systemClient, s.catalog, native.table); err != nil {
			return nil, err
		}
	}
	if _, err := observe("before_delivery"); err != nil {
		return nil, err
	}
	return result, nil
}

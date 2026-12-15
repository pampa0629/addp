package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/google/uuid"
)

func (s *SQLEngineService) observeSQLSourceRead(ctx context.Context, tenantID uint, executionID uuid.UUID, engine *commonModels.Engine, authorization *IssuedSQLExecutionAuthorization, readSet *plugin.QueryReadSet, sampleCredential string) (*client.DevelopQueryReadObservation, error) {
	if s.systemService == nil || authorization == nil || engine == nil || readSet == nil {
		return nil, client.ErrDevelopQueryReadDenied
	}
	request := client.DevelopQueryReadRequest{AuthorizationID: strconv.FormatInt(authorization.AuthorizationID, 10), ExecutionID: executionID.String(),
		EngineID: strconv.FormatUint(uint64(engine.ID), 10), EngineVersion: strconv.FormatInt(engine.Version, 10), ReadSet: readSet.Clone(), SampleCredential: sampleCredential}
	return observeSQLSourceRead(ctx, s.systemService, tenantID, request)
}

func observeSQLSourceRead(ctx context.Context, system *client.SystemServiceClient, tenantID uint, request client.DevelopQueryReadRequest) (*client.DevelopQueryReadObservation, error) {
	proof, err := sqlSourceReadProof(ctx, tenantID, request)
	if err != nil {
		return nil, err
	}
	return system.WithTenantID(tenantID).CheckDevelopQueryRead(ctx, proof)
}

func sqlSourceReadProof(ctx context.Context, tenantID uint, request client.DevelopQueryReadRequest) (client.DevelopQueryReadRequest, error) {
	if request.SampleCredential == "" {
		lease, ok := execution.LeaseFromContext(ctx)
		if !ok || lease.ExecutionID != request.ExecutionID || lease.TenantID != int(tenantID) {
			return request, client.ErrDevelopQueryReadDenied
		}
		request.Attempt, request.LeaseToken = lease.Attempt, lease.Token
	}
	return request, nil
}

// Both async execution and synchronous sample trial reads use this single
// source-authorized path. Unsupported proof never falls back to Execute.
func (s *SQLEngineService) executeSourceAuthorizedSQL(ctx context.Context, tenantID uint, executionID uuid.UUID, engine *commonModels.Engine, authorization *IssuedSQLExecutionAuthorization,
	enginePlugin plugin.EnginePlugin, prepared plugin.PreparedQuery, limit int, sampleCredential string, protect func(*plugin.QueryResult) error) (*plugin.QueryResult, error) {
	observe := func(ctx context.Context, set *plugin.QueryReadSet) (*client.DevelopQueryReadObservation, error) {
		return s.observeSQLSourceRead(ctx, tenantID, executionID, engine, authorization, set, sampleCredential)
	}
	return executeGuardedSQL(ctx, enginePlugin, prepared, limit, protect, observe, observe)
}

type queryReadObserver func(context.Context, *plugin.QueryReadSet) (*client.DevelopQueryReadObservation, error)

func executeGuardedSQL(ctx context.Context, enginePlugin plugin.EnginePlugin, prepared plugin.PreparedQuery, limit int, protect func(*plugin.QueryResult) error, atOpen, beforeDelivery queryReadObserver) (*plugin.QueryResult, error) {
	provider, ok := enginePlugin.(plugin.GuardedQueryReadSessionProvider)
	if !ok || limit <= 0 || protect == nil {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	var observed *client.DevelopQueryReadObservation
	session, err := provider.OpenGuardedQueryReadSession(ctx, prepared, func(ctx context.Context, set *plugin.QueryReadSet) error {
		var err error
		observed, err = atOpen(ctx, set)
		if errors.Is(err, client.ErrDevelopQueryReadDenied) {
			return plugin.NewQueryError("develop.query.source_read_denied", err)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	defer session.Close(context.Background())
	if observed == nil {
		return nil, client.ErrDevelopQueryReadDenied
	}
	readSet, err := session.ReadSet(ctx)
	if err != nil || readSet == nil {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	readCtx, cancel := context.WithDeadline(ctx, observed.ExpiresAt)
	defer cancel()
	batch, err := session.ReadBatch(readCtx, limit)
	if err != nil {
		return nil, err
	}
	if batch == nil {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	if err := session.Close(ctx); err != nil {
		return nil, err
	}
	result := &plugin.QueryResult{Fields: batch.Fields, Rows: batch.Rows, Columns: make([]string, len(batch.Fields))}
	for i, field := range batch.Fields {
		result.Columns[i] = field.Name
	}
	if err := protect(result); err != nil {
		return nil, err
	}
	if beforeDelivery != nil {
		if _, err := beforeDelivery(ctx, readSet); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *SQLEngineService) generateGuardedExecutableSampleQuery(ctx context.Context, tenantID uint, userCredential string, executionID uuid.UUID, engine *commonModels.Engine,
	enginePlugin plugin.EnginePlugin, authorization *IssuedSQLExecutionAuthorization, selectedPath *plugin.EngineCatalogPath) (string, string, error) {
	ctx, cancel := context.WithTimeout(plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version), 10*time.Second)
	defer cancel()
	provider, ok := enginePlugin.(plugin.QueryRuntimeProvider)
	if !ok {
		return "", "", plugin.ErrQueryReadSetUnresolved
	}
	opts := plugin.SampleQueryOptions{Path: *selectedPath}
	query, language := provider.GenerateSampleQuery(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), opts)
	query, language = strings.TrimSpace(query), strings.ToLower(strings.TrimSpace(language))
	expectedLanguage := "sql"
	if engine.EngineType == "elasticsearch" {
		expectedLanguage = "es_dsl"
	}
	if query == "" || language != expectedLanguage {
		return "", "", ErrSampleQueryUnavailable
	}
	prepared, err := provider.PrepareQuery(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), plugin.QueryRequest{EngineID: engine.ID, Language: language, Query: query, TargetPath: selectedPath,
		Options: plugin.QueryOptions{EngineID: engine.ID, EngineType: engine.EngineType, ReadOnly: true}})
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrSampleQueryUnavailable, err)
	}
	protect, end, err := s.protectionGate.BeginPreparedQuery(ctx, tenantID, enginePlugin, prepared)
	if err != nil {
		return "", "", err
	}
	defer end()
	var result *plugin.QueryResult
	if engine.EngineType == "elasticsearch" {
		result, err = s.executeAuthorizedIndex(ctx, tenantID, executionID, engine, authorization, prepared, selectedPath, userCredential, protect)
	} else {
		result, err = s.executeSourceAuthorizedSQL(ctx, tenantID, executionID, engine, authorization, enginePlugin, prepared, 10, userCredential, protect)
	}
	if err != nil {
		return "", "", err
	}
	if len(result.Rows) == 0 {
		return "", "", ErrSampleQueryResourceEmpty
	}
	return query, language, nil
}

func (s *SQLEngineService) executeAuthorizedIndex(ctx context.Context, tenantID uint, executionID uuid.UUID, engine *commonModels.Engine, authorization *IssuedSQLExecutionAuthorization,
	prepared plugin.PreparedQuery, target *plugin.EngineCatalogPath, sampleCredential string, protect func(*plugin.QueryResult) error) (*plugin.QueryResult, error) {
	return executeIndexRead(ctx, prepared, target, func(ctx context.Context, set *plugin.QueryReadSet) (*client.DevelopQueryReadObservation, error) {
		return s.observeSQLSourceRead(ctx, tenantID, executionID, engine, authorization, set, sampleCredential)
	}, protect)
}

// The DSL provider resolves its immutable target without opening a PIT.
func executeIndexRead(ctx context.Context, prepared plugin.PreparedQuery, target *plugin.EngineCatalogPath, check queryReadObserver, protect func(*plugin.QueryResult) error) (*plugin.QueryResult, error) {
	set, err := prepared.ReadSet(ctx)
	if err != nil || target == nil || !plugin.IsExactIndexPath(*target) || set == nil || len(set.Paths) != 1 || !plugin.IsExactIndexPath(set.Paths[0]) ||
		set.Paths[0].EngineID != target.EngineID || set.Paths[0].Segments[1] != target.Segments[1] {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	observation, err := check(ctx, set)
	if err != nil {
		return nil, err
	}
	if observation == nil {
		return nil, client.ErrDevelopQueryReadDenied
	}
	readCtx, cancel := context.WithDeadline(ctx, observation.ExpiresAt)
	defer cancel()
	result, err := prepared.Execute(readCtx)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	if err := protect(result); err != nil {
		return nil, err
	}
	if _, err := check(ctx, set); err != nil {
		return nil, err
	}
	return result, nil
}

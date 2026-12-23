package iam

import (
	"context"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/doris"
	"github.com/addp/common/execution"
	"github.com/addp/common/logger"
	commonmodels "github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// The composition root supplies this callback. Meta preparation occurs outside
// IAM transactions; the verifier must use the final transaction for all Grants.
type DevelopQueryReadPreparer func(context.Context, *ExecutionAuthorization) (DevelopQueryReadVerifier, error)
type DevelopQueryReadVerifier func(context.Context, *gorm.DB, *ExecutionAuthorization) (*client.DevelopQueryReadObservation, error)

func (s *ExecutionAuthorizationService) ObserveDevelopQueryRead(ctx context.Context, tenantID int64, request client.DevelopQueryReadRequest, prepare DevelopQueryReadPreparer) (*client.DevelopQueryReadObservation, error) {
	if request.Validate() != nil || tenantID <= 0 || prepare == nil {
		return nil, commonapi.ErrBadRequest
	}
	var original *qualifiedDevelopQueryRead
	err := s.repository.ReadOnlyRepeatableReadTransaction(ctx, func(tx *Repository) error {
		var err error
		original, err = tx.qualifyDevelopQueryRead(ctx, tenantID, request)
		return err
	})
	if err != nil {
		return nil, err
	}
	verify, err := prepare(ctx, original.ExecutionAuthorization)
	if err != nil {
		return nil, err
	}
	if verify == nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	var result *client.DevelopQueryReadObservation
	err = s.repository.ReadOnlyRepeatableReadTransaction(ctx, func(tx *Repository) error {
		current, err := tx.qualifyDevelopQueryRead(ctx, tenantID, request)
		if err != nil {
			return err
		}
		if !sameUserExecutionActor(current.ExecutionAuthorization, original.ExecutionAuthorization) || current.ID != original.ID || current.ExecutionID != original.ExecutionID {
			return ErrExecutionAuthorizationPermissionDenied
		}
		observation, err := verify(ctx, tx.db, current.ExecutionAuthorization)
		if err != nil {
			return err
		}
		if observation == nil || observation.ObservedAt.IsZero() {
			return ErrExecutionAuthorizationUnavailable
		}
		expires := current.expiresAt
		if !observation.ExpiresAt.IsZero() && observation.ExpiresAt.Before(expires) {
			expires = observation.ExpiresAt
		}
		now, err := tx.CurrentDatabaseTime(ctx)
		if err != nil {
			return err
		}
		if !expires.After(now) {
			return ErrExecutionAuthorizationUnavailable
		}
		// Disclose drift only after all current table rules and the execution
		// authority have passed. A stale binding never yields an observation.
		if len(current.versionChanges) > 0 {
			for _, change := range current.versionChanges {
				logger.L().WarnContext(ctx, "Trino source binding is stale", "tenant_id", tenantID,
					"execution_id", request.ExecutionID, "trino_engine_id", request.EngineID,
					"source_engine_id", change.engineID, "catalog", change.catalog,
					"approved_version", change.approved, "current_version", change.current)
			}
			return client.ErrTrinoSourceBindingStale
		}
		result = &client.DevelopQueryReadObservation{ObservedAt: now.UTC(), ExpiresAt: expires.UTC()}
		return nil
	})
	return result, err
}

type trinoSourceVersionChange struct {
	engineID int64
	catalog  string
	approved string
	current  int64
}

type qualifiedDevelopQueryRead struct {
	*ExecutionAuthorization
	expiresAt      time.Time
	versionChanges []trinoSourceVersionChange
}

// A replica is looked up in the same IAM snapshot as the original. The
// original alone must be present in the execution scope and the ReadSet.
func (r *Repository) checkDorisReplica(ctx context.Context, tenantID int64, originalID string, source client.TrinoCatalogSource) (*trinoSourceVersionChange, error) {
	binding := source.Replica
	if binding == nil {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	id, err := strconv.ParseInt(binding.EngineID, 10, 64)
	if err != nil {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	var replica commonmodels.Engine
	err = r.db.WithContext(ctx).Table("system.engines").Select("connection_info", "connection_version").
		Where("id=? AND tenant_id=? AND engine_type='doris' AND lifecycle_state='active' AND deleted_at IS NULL", id, tenantID).Take(&replica).Error
	if err != nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	info := plugin.ConnectionInfo(replica.ConnectionInfo)
	endpoint := plugin.ParseDriverConnInfo(info, (&doris.DorisPlugin{}).DefaultPort(), "")
	if info[doris.ReplicaSourceKey] != originalID || endpoint.Database != source.Database ||
		!strings.EqualFold(plugin.GetString(info, "host"), binding.Host) || endpoint.Port != int(binding.Port) ||
		endpoint.User != binding.User || (strings.EqualFold(endpoint.Host, plugin.NormalizeHost(source.Host)) && endpoint.Port == int(source.Port)) {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	if strconv.FormatInt(replica.ConnectionVersion, 10) != binding.Version {
		return &trinoSourceVersionChange{engineID: id, catalog: source.Catalog, approved: binding.Version, current: replica.ConnectionVersion}, nil
	}
	return nil, nil
}

func (r *Repository) qualifyDevelopQueryRead(ctx context.Context, tenantID int64, request client.DevelopQueryReadRequest) (*qualifiedDevelopQueryRead, error) {
	id, _ := strconv.ParseInt(request.AuthorizationID, 10, 64)
	a, err := r.GetExecutionAuthorization(ctx, id)
	if err != nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	audience := execution.AudienceDevelop
	if request.EngineID == "" {
		audience = execution.AudienceDuckDB
	} else if len(request.SourceVersions) > 0 {
		audience = a.Audience
		if audience != execution.AudienceSpark && audience != execution.AudienceTrino {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
	}
	if (audience == execution.AudienceTrino) != (request.TrinoSources != nil) {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	if a.Audience != audience || a.SourceType != executionAuthorizationSourceUser || a.TenantID != tenantID ||
		a.ExecutionID.String() != request.ExecutionID || a.SealedAt == nil || a.RevokedAt != nil ||
		(a.SourceNotebookSessionAuthorizationID != nil) != (request.NotebookSessionID != "") || a.InternalTask != nil || a.SourceReadScope != nil || a.DevelopFileScope != nil || a.CleanupScope != nil {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	principal, err := r.GetPrincipal(ctx, a.ActorPrincipalID)
	if err != nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	membership, err := r.GetTenantMembershipByID(ctx, a.TenantMembershipID)
	if err != nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	tenant, err := r.GetTenant(ctx, a.TenantID)
	if err != nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	now, err := r.CurrentDatabaseTime(ctx)
	if err != nil {
		return nil, err
	}
	if principal.PrincipalType != PrincipalTypeUser || principal.Status != PrincipalStatusActive || principal.AuthorizationVersion < a.IssuedAuthorizationVersion ||
		membership.PrincipalID != principal.ID || membership.TenantID != a.TenantID || membership.Status != TenantMembershipStatusActive ||
		membership.ExpiresAt != nil && !membership.ExpiresAt.After(now) || tenant.Status != TenantStatusActive || !a.ExpiresAt.After(now) {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	if principal.AuthorizationVersion != a.IssuedAuthorizationVersion {
		engineID, _ := strconv.ParseInt(request.EngineID, 10, 64)
		if engineID <= 0 || request.Attempt <= 0 || len(request.SourceVersions) > 0 {
			return nil, ErrExecutionAuthorizationUnavailable
		}
		eligible, err := r.standaloneSQL(ctx, a, engineID, "read", false, now)
		if err != nil {
			return nil, err
		}
		if !eligible {
			return nil, ErrExecutionAuthorizationUnavailable
		}
	}
	permissions, err := r.ListEffectiveRoleAssignmentPermissions(ctx, principal.ID, principal.PrincipalType, ContextTypeTenant, &membership.TenantID, &membership.ID, now)
	if err != nil {
		return nil, err
	}
	expires := a.ExpiresAt
	required := []string{developExecutionPermission, executionEffectPermissions["read"]}
	if request.NotebookSessionID != "" {
		required = append(required, "develop.task.read", "develop.notebook.update")
	}
	for _, permission := range required {
		var until time.Time
		for _, row := range permissions {
			if row.ScopeType != "tenant" || row.PermissionKey != permission {
				continue
			}
			if row.ValidUntil == nil {
				until = a.ExpiresAt
				break
			}
			if row.ValidUntil.After(until) {
				until = *row.ValidUntil
			}
		}
		if !until.After(now) {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
		if until.Before(expires) {
			expires = until
		}
	}
	var count int64
	versions := make(map[string]string, len(request.SourceVersions)+1)
	if request.EngineID != "" {
		versions[request.EngineID] = request.EngineVersion
	}
	for id, version := range request.SourceVersions {
		versions[id] = version
	}
	namespaces := make(map[uint]string, len(versions))
	var versionChanges []trinoSourceVersionChange
	for id, version := range versions {
		engineID, _ := strconv.ParseInt(id, 10, 64)
		access, err := r.GetExecutionAuthorizationEngineAccess(ctx, a.ID, engineID)
		if err != nil || !containsAllExecutionEffects(access.Effects, []string{"read"}) {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
		var kind string
		engine := r.db.WithContext(ctx).Table("system.engines").Select("engine_type").
			Where("id=? AND tenant_id=? AND lifecycle_state='active' AND deleted_at IS NULL", engineID, tenantID)
		if source, bound := request.TrinoSources[id]; bound {
			var registered commonmodels.Engine
			err = engine.Select("engine_type", "connection_info", "connection_version").Take(&registered).Error
			if err != nil {
				return nil, ErrExecutionAuthorizationUnavailable
			}
			info := plugin.ConnectionInfo(registered.ConnectionInfo)
			port := plugin.GetInt(info, "port")
			if port == 0 {
				enginePlugin, lookupErr := plugin.Get(registered.EngineType)
				if lookupErr != nil {
					return nil, ErrExecutionAuthorizationUnavailable
				}
				port = enginePlugin.DefaultPort()
			}
			if registered.EngineType != source.EngineType || !strings.EqualFold(plugin.GetString(info, "host"), source.Host) ||
				port != int(source.Port) || plugin.GetString(info, "database") != source.Database || plugin.GetString(info, "user") != source.User {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
			if source.EngineType == "doris" {
				if doris.IsReplica(info) {
					return nil, ErrExecutionAuthorizationPermissionDenied
				}
				change, checkErr := r.checkDorisReplica(ctx, tenantID, id, source)
				if checkErr != nil {
					return nil, checkErr
				}
				if change != nil {
					versionChanges = append(versionChanges, *change)
				}
			}
			if strconv.FormatInt(registered.ConnectionVersion, 10) != version {
				versionChanges = append(versionChanges, trinoSourceVersionChange{
					engineID: engineID, catalog: source.Catalog, approved: version, current: registered.ConnectionVersion,
				})
			}
			kind = registered.EngineType
		} else {
			if id == request.EngineID && audience == execution.AudienceDevelop && request.NotebookSessionID == "" {
				engine = engine.Where("version=? OR (engine_type IN ? AND ? BETWEEN pool_only_since_version AND version)", version, []string{"postgresql", "mysql"}, version)
			} else {
				engine = engine.Where("version=?", version)
			}
			err = engine.Scan(&kind).Error
		}
		if err != nil || kind == "" {
			return nil, ErrExecutionAuthorizationUnavailable
		}
		if request.NotebookSessionID != "" && kind != "postgresql" {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
		if len(request.SourceVersions) > 0 && id == request.EngineID {
			if kind != audience {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
			continue
		}
		if (kind == "elasticsearch") != request.IndexRead() || (kind == "hdfs") != request.WorkflowFileRead() {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
		switch kind {
		case "hdfs", "elasticsearch":
			if audience != execution.AudienceDevelop {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
		case "iceberg_rest":
			if (audience != execution.AudienceSpark && audience != execution.AudienceDuckDB) || request.SourceVersions[id] == "" || request.NotebookSessionID != "" {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
			namespaces[uint(engineID)] = "namespace"
		case "postgresql":
			namespaces[uint(engineID)] = plugin.EngineCatalogTermSchema
		case "mysql":
			if audience == execution.AudienceDuckDB {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
			namespaces[uint(engineID)] = plugin.EngineCatalogTermDatabase
		case "clickhouse":
			if audience != execution.AudienceDevelop && audience != execution.AudienceTrino {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
			namespaces[uint(engineID)] = plugin.EngineCatalogTermDatabase
		case "starrocks", "doris":
			if audience != execution.AudienceDevelop && audience != execution.AudienceTrino {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
			namespaces[uint(engineID)] = plugin.EngineCatalogTermDatabase
		case "gaussdb", "tidb", "oceanbase", "oracle", "highgo", "opengauss", "dameng":
			if audience != execution.AudienceDevelop {
				return nil, ErrExecutionAuthorizationPermissionDenied
			}
			namespaces[uint(engineID)] = plugin.EngineCatalogTermSchema
			if kind != "gaussdb" && kind != "oracle" && kind != "highgo" && kind != "opengauss" && kind != "dameng" {
				namespaces[uint(engineID)] = plugin.EngineCatalogTermDatabase
			}
		default:
			return nil, ErrExecutionAuthorizationUnavailable
		}
	}
	for _, path := range request.ReadSet.Paths {
		if source, ok := request.TrinoSources[strconv.FormatUint(uint64(path.EngineID), 10)]; ok && (source.EngineType == "mysql" || source.EngineType == "clickhouse" || source.EngineType == "starrocks" || source.EngineType == "doris") && path.Segments[1].Name != source.Database {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
		if !request.IndexRead() && !request.WorkflowFileRead() && path.Segments[1].Term != namespaces[path.EngineID] {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
	}
	if membership.ExpiresAt != nil && membership.ExpiresAt.Before(expires) {
		expires = *membership.ExpiresAt
	}
	if request.NotebookSessionID != "" {
		session, err := r.GetNotebookSessionAuthorization(ctx, *a.SourceNotebookSessionAuthorizationID)
		if err != nil || session.SessionID.String() != request.NotebookSessionID || session.Audience != notebookSessionAudience || !containsNotebookSessionOperation(session.Operations, notebookExecutionAccessOperation) || session.RevokedAt != nil || session.ExpiresAt.Before(a.ExpiresAt) || session.TenantID != a.TenantID || session.ActorPrincipalID != principal.ID || session.TenantMembershipID != membership.ID || session.IssuedAuthorizationVersion != a.IssuedAuthorizationVersion {
			return nil, ErrNotebookSessionAuthorizationForbidden
		}
		family, err := r.GetRefreshTokenFamily(ctx, session.TokenFamilyID)
		if err != nil || family.PrincipalID != principal.ID || family.ContextType != ContextTypeTenant || family.TenantMembershipID == nil || *family.TenantMembershipID != membership.ID || family.RevokedAt != nil {
			return nil, ErrNotebookSessionAuthorizationForbidden
		}
		expires = earlierTime(expires, family.ExpiresAt)
	} else if request.SampleCredential != "" {
		if a.SourceExecutionAttempt != nil || a.SourceExecutionLeaseToken != nil {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
		auth, err := NewAuthContextService(r)
		if err != nil {
			return nil, err
		}
		user, err := auth.ResolveUserAccessToken(ctx, request.SampleCredential)
		if err != nil {
			return nil, err
		}
		if user == nil || user.Principal.Type != "user" || user.Delegation != nil || user.Context.Type != "tenant" || user.Context.TenantID == nil || user.Context.TenantMembershipID == nil ||
			*user.Context.TenantID != strconv.FormatInt(a.TenantID, 10) || *user.Context.TenantMembershipID != strconv.FormatInt(a.TenantMembershipID, 10) ||
			user.Principal.ID != strconv.FormatInt(a.ActorPrincipalID, 10) || user.Authorization.AuthorizationVersion != strconv.FormatInt(a.IssuedAuthorizationVersion, 10) ||
			!developUserExecutionCredential(user, developExecutionPermission, executionEffectPermissions["read"]) {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
		// A synchronous sample credential cannot turn a queued/running execution
		// into an unleased request, including attempts that have already ended.
		if err := r.db.WithContext(ctx).Table("common.task_executions").Where("execution_id=?", a.ExecutionID).Count(&count).Error; err != nil || count != 0 {
			return nil, ErrExecutionAuthorizationUnavailable
		}
		if user.Token.ExpiresAt.Before(expires) {
			expires = user.Token.ExpiresAt
		}
	} else {
		taskTypes := []string{execution.TaskTypeQuery}
		if request.WorkflowFileRead() {
			taskTypes = []string{execution.TaskTypeWorkflow}
		} else if request.IndexRead() {
			taskTypes = []string{execution.TaskTypeWorkflow}
			if len(request.ReadSet.Paths) == 1 {
				taskTypes = append(taskTypes, execution.TaskTypeQuery)
			}
		}
		deadline, err := r.DevelopClaimDeadline(ctx, a, request.Attempt, request.LeaseToken, taskTypes, now)
		if err != nil {
			return nil, err
		}
		if deadline.Before(expires) {
			expires = deadline
		}
	}
	if !expires.After(now) {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	return &qualifiedDevelopQueryRead{ExecutionAuthorization: a, expiresAt: expires, versionChanges: versionChanges}, nil
}

// DevelopClaimDeadline bounds a read or write by both the current attempt
// and its orchestrator parent when present.
func (r *Repository) DevelopClaimDeadline(ctx context.Context, a *ExecutionAuthorization, attempt int, token string, taskTypes []string, now time.Time) (time.Time, error) {
	lease, err := uuid.Parse(token)
	if err != nil || lease == uuid.Nil || attempt <= 0 || a == nil {
		return time.Time{}, ErrExecutionAuthorizationUnavailable
	}
	if (a.SourceExecutionAttempt == nil) != (a.SourceExecutionLeaseToken == nil) || a.SourceExecutionAttempt != nil && (*a.SourceExecutionAttempt != attempt || *a.SourceExecutionLeaseToken != lease) {
		return time.Time{}, ErrExecutionAuthorizationUnavailable
	}
	var claim struct {
		LeaseExpiresAt       time.Time
		ParentLeaseExpiresAt *time.Time
		ParentExecutionID    *uuid.UUID
	}
	query := r.db.WithContext(ctx).Table("common.task_executions e").Select("e.lease_expires_at, e.parent_execution_id, p.lease_expires_at AS parent_lease_expires_at").
		Joins("LEFT JOIN common.task_executions p ON p.execution_id=e.parent_execution_id AND p.tenant_id=e.tenant_id").
		Where("e.execution_id=? AND e.execution_authorization_id=? AND e.tenant_id=? AND e.module='develop' AND e.task_type IN ? AND e.status='running' AND e.attempt=? AND e.lease_token=? AND e.lease_expires_at>? AND e.actor_principal_id=? AND e.actor_tenant_membership_id=? AND e.issued_authorization_version=?", a.ExecutionID, a.ID, a.TenantID, taskTypes, attempt, lease, now, a.ActorPrincipalID, a.TenantMembershipID, a.IssuedAuthorizationVersion).
		Where("e.parent_execution_id IS NULL OR (p.module='orchestrator' AND p.status='running' AND p.lease_expires_at>? AND p.actor_principal_id=? AND p.actor_tenant_membership_id=? AND p.issued_authorization_version=?)", now, a.ActorPrincipalID, a.TenantMembershipID, a.IssuedAuthorizationVersion).Scan(&claim)
	if query.Error != nil || query.RowsAffected != 1 || a.SourceExecutionAttempt != nil && claim.ParentExecutionID == nil {
		return time.Time{}, ErrExecutionAuthorizationUnavailable
	}
	if claim.ParentLeaseExpiresAt != nil && claim.ParentLeaseExpiresAt.Before(claim.LeaseExpiresAt) {
		return *claim.ParentLeaseExpiresAt, nil
	}
	return claim.LeaseExpiresAt, nil
}

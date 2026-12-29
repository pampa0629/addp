package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/supermap_iserver"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/models"
	"github.com/google/uuid"
)

var (
	ErrSourceDenied      = errors.New("service source grant denied")
	ErrSourceUnavailable = errors.New("service source verification unavailable")
)

// Use canonical JSON values both before insertion (typed slices, structs) and
// after JSONB reload. Editing a title or toggling status never changes a grant.
func outputHash(values ...any) (string, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	var normalized []any
	if err = json.Unmarshal(raw, &normalized); err != nil {
		return "", err
	}
	raw, err = json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return hashString(string(raw)), nil
}

func querySource(q *models.QueryService) (client.ServiceSource, error) {
	snap := q.SourceSnapshot()
	if !q.IsTableMode() || q.UsesFederatedQueryRuntime() || snap == nil || snap.Source == nil || snap.Source.ItemID == 0 || snap.ObjectTable != nil || q.GetEngineID() == 0 || q.TargetTable == "" || q.SchemaName == "" {
		return client.ServiceSource{}, ErrSourceDenied
	}
	// A rescan or data update alone never creates a new publication.
	config := maps.Clone(q.DataConfig)
	delete(config, models.QueryServiceSourceSnapshotKey)
	hash, err := outputHash(q.ServiceName, config, snap.Source.ItemFingerprint, queryServiceDependencyHash(snap), q.Protocols, q.PublicAccess, q.MaxFeatures)
	if err != nil {
		return client.ServiceSource{}, ErrSourceDenied
	}
	return client.ServiceSource{ServiceType: "query", Revision: q.SourceRevision, ServiceID: q.ID, ItemID: snap.Source.ItemID,
		Target: plugin.TabularItemPath(q.GetEngineID(), sourceCatalogNamespaceTerm(snap.SourceEngineType), q.SchemaName, q.TargetTable), DefinitionHash: hash}, nil
}

func sourceError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, client.ErrManagerPreviewReadDenied) {
		return ErrSourceDenied
	}
	return ErrSourceUnavailable
}

func (s *QueryExecutorService) checkQuerySource(ctx context.Context, q *models.QueryService) error {
	if q.SourceRevision == "" {
		return nil
	}
	src, err := querySource(q)
	if err != nil {
		return err
	}
	if s == nil || s.systemService == nil {
		return ErrSourceUnavailable
	}
	return sourceError(s.systemService.WithTenantID(q.TenantID).CheckServiceSource(ctx, src))
}

// A changed read/output contract is a new publication, never a resume.
// A caller cannot supply the revision, relationship or publisher identity.
func (s *QueryServiceService) bindQuerySource(ctx context.Context, q *models.QueryService, previous string) error {
	src, err := querySource(q)
	if err != nil {
		return err
	}
	if src.DefinitionHash == previous {
		return s.roleProtection.checkQuerySource(ctx, q)
	}
	if s.roleProtection == nil || s.roleProtection.systemService == nil {
		return ErrSourceUnavailable
	}
	user, _ := ctx.Value(queryProtectionUserKey{}).(queryProtectionUser)
	src.Revision = uuid.NewString()
	if err := s.roleProtection.systemService.WithTenantID(q.TenantID).IssueServiceSource(ctx, src, user.bearer); err != nil {
		return sourceError(err)
	}
	q.SourceRevision = src.Revision
	return nil
}

// CheckMapDelivery discards a render if the grant was withdrawn while the
// engine was working. Unconverted maps still use their publisher checks.
func (s *MapService) CheckMapDelivery(ctx context.Context, m *models.MapService) error {
	if m.SourceRevision == "" {
		return nil
	}
	var engine *commonmodels.Engine
	if len(m.Targets) > 1 {
		var err error
		engine, err = s.engine(ctx, m)
		if err != nil {
			return err
		}
	}
	return s.mapSource(ctx, m, engine, false, "")
}

func (s *MapService) mapSource(ctx context.Context, m *models.MapService, engine *commonmodels.Engine, issue bool, bearer string) error {
	if len(m.Targets) == 0 || m.SourceRevision == "" {
		return ErrMapDenied
	}
	src := client.ServiceSource{Revision: m.SourceRevision, ServiceType: "map", ServiceID: m.ID, ItemID: m.SourceItemID, Target: m.Targets[0]}
	var err error
	if engine != nil && engine.EngineType == supermap_iserver.Type {
		if err = s.workspaceSource(ctx, m, plugin.ConnectionInfo(engine.ConnectionInfo), &src); err != nil {
			return err
		}
	} else {
		if len(m.Targets) != 1 || m.WorkspacePath != "" {
			return ErrMapDenied
		}
		src.DefinitionHash, err = outputHash(m.Name, m.ServingEngineID, m.MapName, m.RemoteName, m.UpstreamStore)
		if err != nil {
			return ErrMapDenied
		}
	}
	system := s.system.WithTenantID(m.TenantID)
	if issue {
		err = system.IssueServiceSource(ctx, src, bearer)
	} else {
		err = system.CheckServiceSource(ctx, src)
	}
	if errors.Is(err, client.ErrManagerPreviewReadDenied) {
		return ErrMapDenied
	}
	if err != nil {
		return ErrMapUnavailable
	}
	return nil
}

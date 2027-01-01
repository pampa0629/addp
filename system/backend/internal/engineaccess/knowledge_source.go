package engineaccess

import (
	"context"
	"maps"
	"reflect"
	"slices"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PrepareKnowledgeSourceRead resolves the entire confirmed list at issue and
// only the selected document at consumption. No remote I/O under IAM locks.
func (s *Service) PrepareKnowledgeSourceRead(ctx context.Context, auth *iam.ExecutionAuthorization, itemID int64, open bool) (iam.ExecutionSourceReadVerifier, error) {
	if s == nil || s.authorizationFacts == nil || auth == nil || auth.SourceType != "user" || auth.Audience != execution.AudienceKnowledge || auth.SourceReadScope.Validate() != nil {
		return nil, commonapi.ErrForbidden
	}
	scope := auth.SourceReadScope.Knowledge()
	if scope == nil || itemID < 0 || (itemID == 0) != (auth.ID == 0) {
		return nil, commonapi.ErrForbidden
	}
	request := sourceReadRequest{Action: "read", TenantID: auth.TenantID, Source: userProvenance{PrincipalID: auth.ActorPrincipalID, MembershipID: auth.TenantMembershipID, AuthorizationVersion: auth.IssuedAuthorizationVersion}, NativeObjectFormats: map[string]string{}}
	var docs []execution.KnowledgeDocument
	var fps []string
	kinds := map[uint]string{}
	for _, d := range scope.Batch.Entries {
		if itemID != 0 && d.ItemID != itemID {
			continue
		}
		if kinds[d.EngineID] != "" && kinds[d.EngineID] != d.ItemType {
			return nil, commonapi.ErrForbidden
		}
		kinds[d.EngineID] = d.ItemType
		docs = append(docs, d)
		fps = append(fps, d.Fingerprint)
	}
	if len(docs) == 0 {
		return nil, commonapi.ErrForbidden
	}
	facts, err := s.readAuthorizationFacts(ctx, uint(auth.TenantID), fps)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		f := facts[d.Fingerprint]
		target, err := d.Target()
		if err != nil || f == nil || f.Document == nil || f.Document.ItemID != d.ItemID || f.Document.Format != d.Format || f.ItemType != d.ItemType || f.FullName != d.StorageRef {
			return nil, ErrAuthorizationBoundaryChanged
		}
		b, err := f.ProveNativeTarget(target)
		if err != nil {
			return nil, ErrAuthorizationBoundaryChanged
		}
		request.Targets = append(request.Targets, target)
		request.Bindings = append(request.Bindings, b)
		if f.NativeObjectFormat != "" {
			request.NativeObjectFormats[d.Fingerprint] = f.NativeObjectFormat
		}
	}
	return func(ctx context.Context, db *gorm.DB, current *iam.ExecutionAuthorization) (*iam.ExecutionSourceReadObservation, error) {
		if db == nil || current == nil || current.Audience != execution.AudienceKnowledge || current.SourceType != "user" || current.ExecutionID != auth.ExecutionID ||
			current.TenantID != request.TenantID || current.ActorPrincipalID != request.Source.PrincipalID || current.TenantMembershipID != request.Source.MembershipID || current.IssuedAuthorizationVersion != request.Source.AuthorizationVersion || !reflect.DeepEqual(current.SourceReadScope.Knowledge(), scope) {
			return nil, commonapi.ErrForbidden
		}
		var engines []models.Engine
		query := db.WithContext(ctx).Table("system.engines").Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id=? AND id IN ? AND lifecycle_state='active' AND deleted_at IS NULL", current.TenantID, slices.Sorted(maps.Keys(kinds))).Order("id")
		if !open {
			query = query.Select("id", "engine_type", "version")
		}
		if err := query.Find(&engines).Error; err != nil {
			return nil, err
		}
		if len(engines) != len(kinds) {
			return nil, commonapi.ErrForbidden
		}
		for _, e := range engines {
			if int64(e.Version) != scope.Versions[e.ID] || !(kinds[e.ID] == "file" && e.EngineType == "nfs" || kinds[e.ID] == "object" && (e.EngineType == "rustfs" || e.EngineType == "minio")) {
				return nil, commonapi.ErrForbidden
			}
		}
		observed, err := verifyExecutionSourceRead(ctx, db, request)
		if err != nil {
			return nil, err
		}
		o := &iam.ExecutionSourceReadObservation{ObservedAt: observed}
		if itemID != 0 {
			o.Document = &docs[0]
			if !open {
				return o, nil
			}
			if s.executionEngineSnapshot == nil {
				return nil, commonapi.ErrForbidden
			}
			e, err := s.executionEngineSnapshot(&engines[0])
			if err != nil || e == nil || e.ID != docs[0].EngineID || e.TenantID == nil || int64(*e.TenantID) != current.TenantID || int64(e.Version) != scope.Versions[e.ID] || len(e.ConnectionInfo) == 0 {
				return nil, commonapi.ErrForbidden
			}
			o.Engine = e
		}
		return o, nil
	}, nil
}

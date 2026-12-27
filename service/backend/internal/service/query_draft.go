package service

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/logger"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (s *QueryServiceService) Draft(ctx context.Context, tenant, id uint) (*models.QueryDraftView, error) {
	return s.repo.Draft(ctx, tenant, id)
}

// Rebuild from the locked publication. Never trust client-supplied snapshots,
// service identity, status or source grants, even during review.
func (s *QueryServiceService) candidate(ctx context.Context, live *models.QueryService, d *models.QueryDraftView) (*models.QueryService, error) {
	q := *live
	q.DataConfig = maps.Clone(live.DataConfig)
	q.Protocols = maps.Clone(live.Protocols)
	for key, value := range q.Protocols {
		if settings, ok := value.(map[string]any); ok {
			q.Protocols[key] = maps.Clone(settings)
		}
	}
	var err error
	switch {
	case d.Refresh:
		err = s.refreshCandidate(ctx, &q, q.TenantID)
	case d.Metric != nil:
		if q.SourceRevision != "" {
			return nil, commonapi.ErrBadRequest
		}
		err = s.metricCandidate(ctx, &q, q.TenantID, d.Metric)
	case d.Changes != nil:
		changes := d.Changes
		if changes.Status != nil || changes.Version != live.Version {
			return nil, commonapi.ErrBadRequest
		}
		for key, value := range changes.Protocols {
			settings, ok := value.(map[string]any)
			if !ok || (key != "rest_api" && key != "ogc_features") {
				return nil, commonapi.ErrBadRequest
			}
			if _, ok := settings["enabled"].(bool); !ok || len(settings) != 1 {
				return nil, commonapi.ErrBadRequest
			}
		}
		// Only protocol switches are editable. Retain configured formats and versions.
		patch := *changes
		patch.Protocols = nil
		if q.Protocols == nil {
			q.Protocols = models.JSONB{}
		}
		for key, value := range changes.Protocols {
			settings := q.GetProtocolConfig(key)
			if settings == nil {
				settings = map[string]any{}
				q.Protocols[key] = settings
			}
			settings["enabled"] = value.(map[string]any)["enabled"]
		}
		err = applyQueryChanges(&q, &patch)
		if q.IsOGCFeaturesEnabled() && !q.HasGeometry() {
			return nil, commonapi.ErrBadRequest
		}
	default:
		return nil, commonapi.ErrBadRequest
	}
	if err != nil {
		return nil, err
	}
	if err = s.validateProtectionChoices(ctx, &q); err != nil {
		return nil, err
	}
	active := q
	active.Status = "active"
	if err = ValidateQueryPublicationContract(&active); err != nil {
		return nil, err
	}
	if q.IsRESTAPIEnabled() {
		if err = ValidateQueryConsumerContract(&active); err != nil {
			return nil, err
		}
	}
	if q.IsOGCFeaturesEnabled() {
		if err = ValidateOGCConsumerContract(&active); err != nil {
			return nil, err
		}
	}
	return &q, nil
}

func (s *QueryServiceService) SaveDraft(ctx context.Context, id, tenant uint, d models.QueryDraftView) (*models.QueryDraftView, error) {
	_, err := s.repo.WithLockedQuery(ctx, id, tenant, d.Version, func(tx *gorm.DB, live *models.QueryService) error {
		old, err := repository.ReadDraft(tx, tenant, id)
		if err != nil {
			return err
		}
		if old == nil && d.Revision != "" || old != nil && (old.Revision != d.Revision || old.Version != live.Version) {
			return commonapi.ErrConflict
		}
		candidate, err := s.candidate(ctx, live, &d)
		if err != nil {
			return err
		}
		d.DependencyHash = draftDependency(candidate.SourceSnapshot())
		d.Revision = uuid.NewString()
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		row := models.QueryDraft{TenantID: tenant, QueryServiceID: id, Revision: d.Revision, Payload: string(raw)}
		if old == nil {
			return tx.Create(&row).Error
		}
		return tx.Model(&row).Select("revision", "payload").Updates(&row).Error
	})
	return &d, err
}

func removeDraft(tx *gorm.DB, tenant, id uint, revision string) error {
	result := tx.Where("tenant_id=? AND query_service_id=? AND revision=?", tenant, id, revision).Delete(&models.QueryDraft{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrConflict
	}
	return nil
}

func (s *QueryServiceService) DiscardDraft(ctx context.Context, id, tenant uint, r models.QueryDraftRequest) error {
	_, err := s.repo.WithLockedQuery(ctx, id, tenant, r.Version, func(tx *gorm.DB, _ *models.QueryService) error {
		return removeDraft(tx, tenant, id, r.Revision)
	})
	return err
}

// The execution contract omits item identity. Bind it as well for a refresh,
// but ignore scan timestamps and ordinary data changes.
func draftDependency(snapshot *models.QueryServiceDependencySnapshot) string {
	if snapshot == nil || snapshot.Source == nil {
		return dependencyHashOf(snapshot)
	}
	source := snapshot.Source
	raw, _ := json.Marshal([]any{snapshot.DependencyHash, source.ItemID, source.ItemFingerprint})
	return hashString(string(raw))
}

func addsFields(old, next []string) bool {
	known := stringSet(old)
	for _, field := range next {
		if _, ok := known[field]; !ok {
			return true
		}
	}
	return false
}

// Only a proven subset can inherit the previous audience without confirmation.
func queryExpansion(old, q *models.QueryService, d *models.QueryDraftView) bool {
	if d.Refresh || d.Metric != nil || q.PublicAccess && !old.PublicAccess || q.MaxFeatures > old.MaxFeatures ||
		addsFields(old.GetAllowedFields(), q.GetAllowedFields()) || addsFields(old.GetFilterableFields(), q.GetFilterableFields()) {
		return true
	}
	// Defaults, protection and protocol details can change effective scope.
	contract := func(item *models.QueryService) string {
		protocols := maps.Clone(item.Protocols)
		for k := range protocols {
			if !item.IsProtocolEnabled(k) {
				delete(protocols, k)
			}
		}
		choices, err := item.ProtectionChoices()
		if err != nil {
			return ""
		}
		if len(choices) == 0 {
			choices = nil
		}
		raw, err := json.Marshal([]any{item.NamedParameters, choices, protocols})
		if err != nil {
			return ""
		}
		return string(raw)
	}
	before := contract(old)
	return before == "" || before != contract(q)
}

type DraftAuthority struct{ Members, Applications bool }

func queryDraftContractImpact(before, after *models.QueryService) models.QueryDraftContractImpact {
	impact := models.QueryDraftContractImpact{}
	if before == nil || after == nil {
		return impact
	}
	impact.AddedOutputFields, impact.RemovedOutputFields = fieldDifference(before.GetAllowedFields(), after.GetAllowedFields())
	if before.IsRESTAPIEnabled() != after.IsRESTAPIEnabled() || before.IsOGCFeaturesEnabled() != after.IsOGCFeaturesEnabled() {
		impact.ContractChanged = true
	} else {
		beforeDescriptor, beforeErr := BuildQueryConsumerDescriptor(before, false)
		afterDescriptor, afterErr := BuildQueryConsumerDescriptor(after, false)
		if beforeErr != nil || afterErr != nil {
			impact.ContractChanged = beforeErr != nil || afterErr != nil
		} else {
			impact.ContractChanged = beforeDescriptor.ContractFingerprint != afterDescriptor.ContractFingerprint
		}
	}
	// OGC API Features is a separate public endpoint. Its enablement changes
	// the set of callable operations even when the REST contract is unchanged,
	// so report it explicitly and require the same consumer review.
	impact.OGCFeaturesChanged = before.IsOGCFeaturesEnabled() != after.IsOGCFeaturesEnabled()
	impact.ContractChanged = impact.ContractChanged || impact.OGCFeaturesChanged
	impact.WorkbenchReviewRequired = impact.ContractChanged
	return impact
}

func fieldDifference(before, after []string) (added, removed []string) {
	knownBefore := stringSet(before)
	knownAfter := stringSet(after)
	for _, field := range after {
		if _, ok := knownBefore[field]; !ok {
			added = append(added, field)
		}
	}
	for _, field := range before {
		if _, ok := knownAfter[field]; !ok {
			removed = append(removed, field)
		}
	}
	return added, removed
}

func (s *QueryServiceService) audience(ctx context.Context, tx *gorm.DB, before, q *models.QueryService, d *models.QueryDraftView, expanded bool) (*models.QueryDraftReview, error) {
	review := &models.QueryDraftReview{Expanded: expanded, Public: expanded && q.PublicAccess, Impact: queryDraftContractImpact(before, q)}
	var members []models.QueryAccessRule
	var apps []uint
	if expanded {
		if err := tx.Where("tenant_id=? AND query_service_id=? AND revoked_at IS NULL", q.TenantID, q.ID).Order("membership_id").Find(&members).Error; err != nil {
			return nil, err
		}
		if s.roleProtection == nil || s.roleProtection.systemService == nil {
			return nil, ErrSourceUnavailable
		}
		options, err := s.roleProtection.systemService.WithTenantID(q.TenantID).ServiceApplications(ctx, client.APIConsumerServiceReference{ServiceType: "query", ServiceID: q.ID})
		if err != nil {
			return nil, ErrSourceUnavailable
		}
		for _, opt := range options {
			if opt.Granted {
				apps = append(apps, opt.ID)
			}
		}
		slices.Sort(apps)
		review.Members = len(members)
		review.Applications = len(apps)
	}
	raw, err := json.Marshal([]any{q.TenantID, q.ID, q.Version, d.Revision, repository.Actor(ctx).Membership, review, members, apps})
	if err != nil {
		return nil, err
	}
	review.Token = hashString(string(raw))
	return review, nil
}

// Review and commit share the same checks. All publication writes, including
// removal of the draft, commit together or roll back together.
func (s *QueryServiceService) ReviewDraft(ctx context.Context, id, tenant uint, r models.QueryDraftRequest, publish *models.PublishQueryDraftRequest, auth DraftAuthority) (*models.QueryDraftReview, error) {
	var review *models.QueryDraftReview
	updated, err := s.repo.WithLockedQuery(ctx, id, tenant, r.Version, func(tx *gorm.DB, live *models.QueryService) error {
		d, err := repository.ReadDraft(tx, tenant, id)
		if err != nil {
			return err
		}
		if d == nil || d.Version != live.Version || d.Revision != r.Revision {
			return commonapi.ErrConflict
		}
		q, err := s.candidate(ctx, live, d)
		if err != nil {
			return err
		}
		if d.DependencyHash != draftDependency(q.SourceSnapshot()) {
			return commonapi.ErrConflict
		}
		review, err = s.audience(ctx, tx, live, q, d, queryExpansion(live, q, d))
		if err != nil || publish == nil {
			return err
		}
		if review.Token != publish.Token {
			return commonapi.ErrConflict
		}
		if review.Expanded && !publish.ConfirmScope || review.Public && !publish.ConfirmPublic ||
			review.Members > 0 && (!auth.Members || !publish.ConfirmMembers) ||
			review.Applications > 0 && (!auth.Applications || !publish.ConfirmApplications) {
			return commonapi.ErrForbidden
		}
		if live.SourceRevision != "" {
			before, err := querySource(live)
			if err != nil {
				return err
			}
			if err = s.bindQuerySource(ctx, q, before.DefinitionHash); err != nil {
				return err
			}
		}
		if err = removeDraft(tx, tenant, id, d.Revision); err != nil {
			return err
		}
		*live = *q
		return repository.PublishQuery(tx, live)
	})
	if err != nil {
		return nil, err
	}
	if publish != nil {
		if e := s.recordLineagePublication(ctx, updated); e != nil {
			logger.L().Warn("Query lineage publication will be replayed", "service_id", updated.ID, "error", e)
		}
	}
	return review, nil
}

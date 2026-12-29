package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/addp/asset/internal/models"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/infra/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	grantTargetModuleWorkbench         = "workbench"
	grantTargetResourceDataApplication = "data_application"
	grantFulfillmentPollInterval       = 2 * time.Second
)

type grantCatalogResolver interface {
	ResolveReferences(context.Context, uint, []uuid.UUID) ([]commonClient.CatalogReferenceResolution, error)
}

type grantOwnerClient interface {
	FulfillAssetGrant(context.Context, uint, int64, commonClient.WorkbenchAssetResourceGrantRequest) (*commonClient.WorkbenchAssetResourceGrantResponse, error)
	RevokeAssetGrant(context.Context, uint, int64, commonClient.WorkbenchAssetResourceGrantRequest) (*commonClient.WorkbenchAssetResourceGrantResponse, error)
}

type queryGrantOwnerClient interface {
	FulfillAssetGrant(context.Context, uint, int64, commonClient.ServiceQueryAssetResourceGrantRequest) (*commonClient.ServiceQueryAssetResourceGrantResponse, error)
	RevokeAssetGrant(context.Context, uint, int64, commonClient.ServiceQueryAssetResourceGrantRequest) (*commonClient.ServiceQueryAssetResourceGrantResponse, error)
}

type tileGrantOwnerClient interface {
	FulfillAssetGrant(context.Context, uint, int64, commonClient.ServiceTileAssetResourceGrantRequest) (*commonClient.ServiceTileAssetResourceGrantResponse, error)
	RevokeAssetGrant(context.Context, uint, int64, commonClient.ServiceTileAssetResourceGrantRequest) (*commonClient.ServiceTileAssetResourceGrantResponse, error)
}

type catalogGrantResolver struct{ client *commonClient.CatalogClient }

func (resolver catalogGrantResolver) ResolveReferences(ctx context.Context, tenantID uint, ids []uuid.UUID) ([]commonClient.CatalogReferenceResolution, error) {
	return resolver.client.WithTenantID(tenantID).ResolveReferences(ctx, ids)
}

type workbenchGrantOwnerClient struct {
	client *commonClient.WorkbenchResourceGrantClient
}

func (owner workbenchGrantOwnerClient) FulfillAssetGrant(ctx context.Context, tenantID uint, sourceIdentity int64, request commonClient.WorkbenchAssetResourceGrantRequest) (*commonClient.WorkbenchAssetResourceGrantResponse, error) {
	return owner.client.WithTenantID(tenantID).FulfillAssetGrant(ctx, sourceIdentity, request)
}

func (owner workbenchGrantOwnerClient) RevokeAssetGrant(ctx context.Context, tenantID uint, sourceIdentity int64, request commonClient.WorkbenchAssetResourceGrantRequest) (*commonClient.WorkbenchAssetResourceGrantResponse, error) {
	return owner.client.WithTenantID(tenantID).RevokeAssetGrant(ctx, sourceIdentity, request)
}

type GrantFulfillmentService struct {
	db         *gorm.DB
	catalog    grantCatalogResolver
	owner      grantOwnerClient
	queryOwner queryGrantOwnerClient
	tileOwner  tileGrantOwnerClient
	now        func() time.Time
}

type serviceQueryGrantOwnerClient struct {
	client *commonClient.ServiceQueryResourceGrantClient
}

type serviceTileGrantOwnerClient struct {
	client *commonClient.ServiceTileResourceGrantClient
}

func (owner serviceQueryGrantOwnerClient) FulfillAssetGrant(ctx context.Context, tenantID uint, sourceIdentity int64, request commonClient.ServiceQueryAssetResourceGrantRequest) (*commonClient.ServiceQueryAssetResourceGrantResponse, error) {
	return owner.client.WithTenantID(tenantID).FulfillAssetGrant(ctx, sourceIdentity, request)
}

func (owner serviceQueryGrantOwnerClient) RevokeAssetGrant(ctx context.Context, tenantID uint, sourceIdentity int64, request commonClient.ServiceQueryAssetResourceGrantRequest) (*commonClient.ServiceQueryAssetResourceGrantResponse, error) {
	return owner.client.WithTenantID(tenantID).RevokeAssetGrant(ctx, sourceIdentity, request)
}

func (owner serviceTileGrantOwnerClient) FulfillAssetGrant(ctx context.Context, tenantID uint, sourceIdentity int64, request commonClient.ServiceTileAssetResourceGrantRequest) (*commonClient.ServiceTileAssetResourceGrantResponse, error) {
	return owner.client.WithTenantID(tenantID).FulfillAssetGrant(ctx, sourceIdentity, request)
}

func (owner serviceTileGrantOwnerClient) RevokeAssetGrant(ctx context.Context, tenantID uint, sourceIdentity int64, request commonClient.ServiceTileAssetResourceGrantRequest) (*commonClient.ServiceTileAssetResourceGrantResponse, error) {
	return owner.client.WithTenantID(tenantID).RevokeAssetGrant(ctx, sourceIdentity, request)
}

var errGrantAttemptSuperseded = errors.New("grant fulfillment attempt superseded")

// A slow Catalog or Workbench call can finish after a retry or revocation.
// Only the attempt that still owns this state may write its result.
func grantAttempt(db *gorm.DB, a *models.Authorization) *gorm.DB {
	return db.Model(&models.Authorization{}).
		Where("tenant_id = ? AND id = ? AND status = ? AND fulfillment_attempt = ?",
			a.TenantID, a.ID, a.Status, a.FulfillmentAttempt)
}

func NewGrantFulfillmentService(db *gorm.DB, catalog *commonClient.CatalogClient, owner *commonClient.WorkbenchResourceGrantClient) *GrantFulfillmentService {
	return &GrantFulfillmentService{
		db: db, catalog: catalogGrantResolver{client: catalog}, owner: workbenchGrantOwnerClient{client: owner},
		now: func() time.Time { return time.Now().UTC() },
	}
}

func (s *GrantFulfillmentService) SetQueryGrantOwner(owner *commonClient.ServiceQueryResourceGrantClient) {
	if owner != nil {
		s.queryOwner = serviceQueryGrantOwnerClient{client: owner}
	}
}

func (s *GrantFulfillmentService) SetTileGrantOwner(owner *commonClient.ServiceTileResourceGrantClient) {
	if owner != nil {
		s.tileOwner = serviceTileGrantOwnerClient{client: owner}
	}
}

func (s *GrantFulfillmentService) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(grantFulfillmentPollInterval)
		defer ticker.Stop()
		for {
			if _, err := s.ReconcileOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("Asset grant fulfillment failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// ReconcileOnce claims and fulfills at most one authorization so it is easy to
// exercise deterministically in tests and safe for multiple Asset replicas.
func (s *GrantFulfillmentService) ReconcileOnce(ctx context.Context) (bool, error) {
	authorization, err := s.claimOne(ctx)
	if err != nil || authorization == nil {
		return false, err
	}
	if err := s.ensureTarget(ctx, authorization); err != nil {
		if errors.Is(err, errGrantAttemptSuperseded) {
			return true, nil
		}
		s.recordFailure(authorization, err)
		return true, err
	}
	if authorization.TargetModule == "service" && authorization.TargetResourceType == "query_service" {
		var binding models.AuthorizationProviderBinding
		if s.db.Migrator().HasTable(&models.AuthorizationProviderBinding{}) {
			if err := s.db.WithContext(ctx).Where("tenant_id = ? AND authorization_id = ?", authorization.TenantID, authorization.ID).First(&binding).Error; err != nil {
				s.recordFailure(authorization, err)
				return true, err
			}
		} else {
			err := errors.New("Service query authorization binding table is unavailable")
			s.recordFailure(authorization, err)
			return true, err
		}
		if s.queryOwner == nil || binding.SubjectMembershipID <= 0 || binding.ContractFingerprint == "" {
			err := errors.New("Service query authorization is missing provider or subject facts")
			s.recordFailure(authorization, err)
			return true, err
		}
		request, err := commonClient.NewServiceQueryResourceGrantRequest(
			authorization.TargetResourceID, uint(binding.SubjectMembershipID), uint(authorization.UserID), binding.ContractFingerprint, authorization.ExpiresAt,
		)
		if err != nil {
			s.recordFailure(authorization, err)
			return true, err
		}
		var response *commonClient.ServiceQueryAssetResourceGrantResponse
		if authorization.Status == models.AuthorizationStatusPending {
			response, err = s.queryOwner.FulfillAssetGrant(ctx, uint(authorization.TenantID), authorization.ID, request)
		} else {
			response, err = s.queryOwner.RevokeAssetGrant(ctx, uint(authorization.TenantID), authorization.ID, request)
		}
		if err == nil && response != nil {
			now := s.now()
			updates := map[string]any{"fulfillment_last_error": "", "next_attempt_at": nil}
			if authorization.Status == models.AuthorizationStatusPending && response.Status == commonClient.ServiceQueryGrantStatusActive {
				updates["status"] = models.AuthorizationStatusEffective
				updates["fulfilled_at"] = now
			} else if authorization.Status == models.AuthorizationStatusRevocationPending && response.Status == commonClient.ServiceQueryGrantStatusRevoked {
				updates["status"] = models.AuthorizationStatusRevoked
				updates["revoked_at"] = now
			}
			err = grantAttempt(s.db.WithContext(ctx), authorization).Updates(updates).Error
		}
		if err != nil {
			s.recordFailure(authorization, err)
			return true, err
		}
		return true, nil
	}
	if authorization.TargetModule == "service" && authorization.TargetResourceType == "tile_service" {
		var binding models.AuthorizationProviderBinding
		if err := s.db.WithContext(ctx).Where("tenant_id = ? AND authorization_id = ?", authorization.TenantID, authorization.ID).First(&binding).Error; err != nil {
			s.recordFailure(authorization, err)
			return true, err
		}
		if s.tileOwner == nil || binding.SubjectMembershipID <= 0 || binding.ContractFingerprint == "" {
			err := errors.New("Service tile authorization is missing provider or subject facts")
			s.recordFailure(authorization, err)
			return true, err
		}
		request, err := commonClient.NewServiceTileResourceGrantRequest(authorization.TargetResourceID, uint(binding.SubjectMembershipID), uint(authorization.UserID), binding.ContractFingerprint, authorization.ExpiresAt)
		if err != nil {
			s.recordFailure(authorization, err)
			return true, err
		}
		var response *commonClient.ServiceTileAssetResourceGrantResponse
		if authorization.Status == models.AuthorizationStatusPending {
			response, err = s.tileOwner.FulfillAssetGrant(ctx, uint(authorization.TenantID), authorization.ID, request)
		} else {
			response, err = s.tileOwner.RevokeAssetGrant(ctx, uint(authorization.TenantID), authorization.ID, request)
		}
		if err == nil && response != nil {
			now := s.now()
			updates := map[string]any{"fulfillment_last_error": "", "next_attempt_at": nil}
			if authorization.Status == models.AuthorizationStatusPending && response.Status == commonClient.ServiceTileGrantStatusActive {
				updates["status"] = models.AuthorizationStatusEffective
				updates["fulfilled_at"] = now
			} else if authorization.Status == models.AuthorizationStatusRevocationPending && response.Status == commonClient.ServiceTileGrantStatusRevoked {
				updates["status"] = models.AuthorizationStatusRevoked
				updates["revoked_at"] = now
			}
			err = grantAttempt(s.db.WithContext(ctx), authorization).Updates(updates).Error
		}
		if err != nil {
			s.recordFailure(authorization, err)
			return true, err
		}
		return true, nil
	}
	request, err := commonClient.NewWorkbenchDataApplicationGrantRequest(
		authorization.TargetResourceID, authorization.UserID, authorization.ExpiresAt,
	)
	if err != nil {
		s.recordFailure(authorization, err)
		return true, err
	}

	if authorization.Status == models.AuthorizationStatusPending {
		_, err = s.owner.FulfillAssetGrant(ctx, uint(authorization.TenantID), authorization.ID, request)
		if err == nil {
			now := s.now()
			err = grantAttempt(s.db.WithContext(ctx), authorization).
				Updates(map[string]any{
					"status": models.AuthorizationStatusEffective, "fulfilled_at": now,
					"fulfillment_last_error": "", "next_attempt_at": nil,
				}).Error
		}
	} else {
		_, err = s.owner.RevokeAssetGrant(ctx, uint(authorization.TenantID), authorization.ID, request)
		if err == nil {
			now := s.now()
			err = grantAttempt(s.db.WithContext(ctx), authorization).
				Updates(map[string]any{
					"status": models.AuthorizationStatusRevoked, "revoked_at": now,
					"fulfillment_last_error": "", "next_attempt_at": nil,
				}).Error
		}
	}
	if err != nil {
		s.recordFailure(authorization, err)
		return true, err
	}
	return true, nil
}

func (s *GrantFulfillmentService) claimOne(ctx context.Context) (*models.Authorization, error) {
	now := s.now()
	var claimed models.Authorization
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Where(`((status IN ? AND (next_attempt_at IS NULL OR next_attempt_at <= ?))
			       OR (status = ? AND expires_at IS NOT NULL AND expires_at <= ?))`,
			[]string{models.AuthorizationStatusPending, models.AuthorizationStatusRevocationPending}, now,
			models.AuthorizationStatusEffective, now)
		order := database.QueueOrder[int64, time.Time]{Key: "id", Position: "updated_at"}
		if found, err := database.LockFirstQueued(query, order, &claimed); err != nil || !found {
			return err
		}
		if claimed.Status == models.AuthorizationStatusEffective {
			claimed.Status = models.AuthorizationStatusRevocationPending
		}
		claimed.FulfillmentAttempt++
		nextAttempt := now.Add(grantRetryDelay(claimed.FulfillmentAttempt))
		claimed.NextAttemptAt = &nextAttempt
		return tx.Model(&models.Authorization{}).Where("id = ?", claimed.ID).Updates(map[string]any{
			"status": claimed.Status, "fulfillment_attempt": claimed.FulfillmentAttempt, "next_attempt_at": nextAttempt,
		}).Error
	})
	if err != nil || claimed.ID == 0 {
		return nil, err
	}
	return &claimed, nil
}

func (s *GrantFulfillmentService) ensureTarget(ctx context.Context, authorization *models.Authorization) error {
	if authorization.TargetModule != "" || authorization.TargetResourceType != "" || authorization.TargetResourceID != "" {
		if authorization.TargetModule == "service" && (authorization.TargetResourceType == "query_service" || authorization.TargetResourceType == "tile_service") {
			if _, err := strconv.ParseUint(authorization.TargetResourceID, 10, 64); err != nil || strings.TrimSpace(authorization.TargetResourceID) == "" {
				return errors.New("authorization target has an invalid Service resource ID")
			}
			return nil
		}
		if authorization.TargetModule != grantTargetModuleWorkbench || authorization.TargetResourceType != grantTargetResourceDataApplication {
			return errors.New("authorization target is not a Workbench data application")
		}
		resourceID, err := uuid.Parse(authorization.TargetResourceID)
		if err != nil || resourceID == uuid.Nil || resourceID.String() != authorization.TargetResourceID {
			return errors.New("authorization target has an invalid resource ID")
		}
		return nil
	}

	var component models.AssetComponent
	var count int64
	base := func() *gorm.DB {
		return s.db.WithContext(ctx).Table("asset.asset_components AS component").
			Joins("JOIN asset.assets asset ON asset.id = component.asset_id AND asset.tenant_id = component.tenant_id").
			Joins("JOIN asset.type_definitions type ON type.id = asset.type_id").
			Where("component.tenant_id = ? AND component.asset_id = ? AND component.role = 'primary' AND asset.status = 'published' AND type.code = 'application'",
				authorization.TenantID, authorization.AssetID)
	}
	if err := base().Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return errors.New("application Asset has no unique published primary component")
	}
	if err := base().Select("component.*").First(&component).Error; err != nil {
		return fmt.Errorf("load application Asset primary component: %w", err)
	}
	resolutions, err := s.catalog.ResolveReferences(ctx, uint(authorization.TenantID), []uuid.UUID{component.CatalogEntryID})
	if err != nil {
		return fmt.Errorf("resolve application CatalogEntry: %w", err)
	}
	if len(resolutions) != 1 {
		return errors.New("application CatalogEntry resolution count mismatch")
	}
	resolution := resolutions[0]
	resourceID, parseErr := uuid.Parse(resolution.SourceIdentity)
	if parseErr != nil || resourceID == uuid.Nil || resourceID.String() != resolution.SourceIdentity || resolution.ID != component.CatalogEntryID ||
		!resolution.Found || !resolution.Publishable || resolution.EntryType != grantTargetResourceDataApplication ||
		resolution.SourceModule != grantTargetModuleWorkbench || resolution.SourceType != grantTargetResourceDataApplication {
		return errors.New("application CatalogEntry no longer resolves to a published Workbench data application")
	}
	updates := map[string]any{
		"target_module": grantTargetModuleWorkbench, "target_resource_type": grantTargetResourceDataApplication,
		"target_resource_id": resourceID.String(),
	}
	result := grantAttempt(s.db.WithContext(ctx), authorization).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errGrantAttemptSuperseded
	}
	authorization.TargetModule = grantTargetModuleWorkbench
	authorization.TargetResourceType = grantTargetResourceDataApplication
	authorization.TargetResourceID = resourceID.String()
	return nil
}

func (s *GrantFulfillmentService) recordFailure(authorization *models.Authorization, failure error) {
	if failure == nil || authorization == nil {
		return
	}
	message := failure.Error()
	if len(message) > 2000 {
		message = message[:2000]
	}
	_ = grantAttempt(s.db, authorization).
		Update("fulfillment_last_error", message).Error
}

func grantRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := 5 * time.Second
	for index := 1; index < attempt && delay < 5*time.Minute; index++ {
		delay *= 2
	}
	if delay > 5*time.Minute {
		return 5 * time.Minute
	}
	return delay
}

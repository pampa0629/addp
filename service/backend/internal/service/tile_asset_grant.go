package service

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"gorm.io/gorm"
)

var (
	ErrInvalidTileAssetGrant       = errors.New("invalid tile Asset grant")
	ErrTileAssetGrantConflict      = errors.New("tile Asset grant conflict")
	ErrTileAssetGrantUnavailable   = errors.New("tile Asset grant resource unavailable")
	ErrTileAssetGrantContractDrift = errors.New("tile Asset grant contract drift")
)

type TileAssetGrantService struct {
	db     *gorm.DB
	system *client.SystemServiceClient
	repo   *repository.TileAssetGrantRepository
	now    func() time.Time
}

func NewTileAssetGrantService(db *gorm.DB, system *client.SystemServiceClient) *TileAssetGrantService {
	return &TileAssetGrantService{db: db, system: system, repo: repository.NewTileAssetGrantRepository(db), now: func() time.Time { return time.Now().UTC() }}
}

func (s *TileAssetGrantService) Fulfill(ctx context.Context, tenant uint, sourceIdentity string, request models.AssetTileResourceGrantRequest) (*models.AssetTileResourceGrantResponse, error) {
	input, err := s.normalize(ctx, tenant, sourceIdentity, request, true, true)
	if err != nil {
		return nil, err
	}
	result, err := s.repo.Fulfill(input)
	if errors.Is(err, repository.ErrTileAssetGrantConflict) {
		return nil, ErrTileAssetGrantConflict
	}
	if err != nil {
		return nil, err
	}
	return tileAssetGrantResponse(*result), nil
}

func (s *TileAssetGrantService) Revoke(ctx context.Context, tenant uint, sourceIdentity string, request models.AssetTileResourceGrantRequest) (*models.AssetTileResourceGrantResponse, error) {
	input, err := s.normalize(ctx, tenant, sourceIdentity, request, false, false)
	if err != nil {
		return nil, err
	}
	result, err := s.repo.Revoke(input, s.now())
	if errors.Is(err, repository.ErrTileAssetGrantConflict) {
		return nil, ErrTileAssetGrantConflict
	}
	if err != nil {
		return nil, err
	}
	return tileAssetGrantResponse(*result), nil
}

func (s *TileAssetGrantService) Allows(tenant, serviceID, membership uint, now time.Time) (bool, error) {
	if tenant == 0 || serviceID == 0 || membership == 0 {
		return false, ErrInvalidTileAssetGrant
	}
	return s.repo.Allows(tenant, serviceID, membership, now)
}

func (s *TileAssetGrantService) normalize(ctx context.Context, tenant uint, sourceIdentity string, request models.AssetTileResourceGrantRequest, requireFutureExpiry, validateTarget bool) (models.TileAssetGrant, error) {
	sourceID, err := parsePositiveCanonicalTileID(sourceIdentity)
	if err != nil || sourceID <= 0 || tenant == 0 || request.ResourceType != models.TileAssetGrantResourceType ||
		request.SubjectType != models.TileAssetGrantSubjectType || request.Permission != models.TileAssetGrantPermission || strings.TrimSpace(request.ContractFingerprint) == "" {
		return models.TileAssetGrant{}, ErrInvalidTileAssetGrant
	}
	serviceID, err := parsePositiveCanonicalTileID(request.ResourceID)
	if err != nil {
		return models.TileAssetGrant{}, ErrInvalidTileAssetGrant
	}
	membershipID, err := parsePositiveCanonicalTileID(request.SubjectID)
	if err != nil {
		return models.TileAssetGrant{}, ErrInvalidTileAssetGrant
	}
	principalID, err := parsePositiveCanonicalTileID(request.SubjectPrincipalID)
	if err != nil {
		return models.TileAssetGrant{}, ErrInvalidTileAssetGrant
	}
	if request.ExpiresAt != nil {
		expiresAt := request.ExpiresAt.UTC()
		if requireFutureExpiry && !expiresAt.After(s.now()) {
			return models.TileAssetGrant{}, ErrInvalidTileAssetGrant
		}
		request.ExpiresAt = &expiresAt
	} else if requireFutureExpiry {
		return models.TileAssetGrant{}, ErrInvalidTileAssetGrant
	}
	if validateTarget {
		if err := s.validateTarget(ctx, tenant, uint(serviceID), uint(membershipID), request.ContractFingerprint); err != nil {
			return models.TileAssetGrant{}, err
		}
	}
	return models.TileAssetGrant{TenantID: tenant, TileServiceID: uint(serviceID), MembershipID: uint(membershipID), PrincipalID: uint(principalID), SourceModule: models.TileAssetGrantSourceAsset, SourceIdentity: strconv.FormatInt(sourceID, 10), ContractFingerprint: strings.TrimSpace(request.ContractFingerprint), ExpiresAt: request.ExpiresAt}, nil
}

func (s *TileAssetGrantService) validateTarget(ctx context.Context, tenant, serviceID, membershipID uint, fingerprint string) error {
	var tile models.TileService
	if err := s.db.WithContext(ctx).Preload("Layers", "enabled = ?", true).Where("tenant_id = ? AND id = ?", tenant, serviceID).First(&tile).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidTileAssetGrant
		}
		return err
	}
	if tile.Status != "active" || (!tile.IsXYZEnabled() && !tile.IsOGCTilesEnabled()) {
		return ErrTileAssetGrantUnavailable
	}
	descriptor, err := BuildTileConsumerDescriptor(&tile)
	if err != nil {
		return ErrTileAssetGrantUnavailable
	}
	if descriptor.ContractFingerprint != fingerprint {
		return ErrTileAssetGrantContractDrift
	}
	if s.system == nil {
		return ErrTileAssetGrantUnavailable
	}
	if err := s.system.WithTenantID(tenant).CheckServiceMapRecipient(ctx, membershipID); err != nil {
		if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
			return ErrInvalidTileAssetGrant
		}
		return ErrTileAssetGrantUnavailable
	}
	return nil
}

func parsePositiveCanonicalTileID(value string) (int64, error) {
	trimmed := strings.TrimSpace(value)
	parsed, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || parsed <= 0 || strconv.FormatInt(parsed, 10) != trimmed {
		return 0, ErrInvalidTileAssetGrant
	}
	return parsed, nil
}

func tileAssetGrantResponse(row models.TileAssetGrant) *models.AssetTileResourceGrantResponse {
	status := models.TileAssetGrantStatusActive
	if row.RevokedAt != nil {
		status = models.TileAssetGrantStatusRevoked
	}
	return &models.AssetTileResourceGrantResponse{ID: row.ID.String(), SourceIdentity: row.SourceIdentity, Status: status, ContractFingerprint: row.ContractFingerprint, ExpiresAt: row.ExpiresAt, RevokedAt: row.RevokedAt}
}

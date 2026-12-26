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
	ErrInvalidQueryAssetGrant       = errors.New("invalid query Asset grant")
	ErrQueryAssetGrantConflict      = errors.New("query Asset grant conflict")
	ErrQueryAssetGrantUnavailable   = errors.New("query Asset grant resource unavailable")
	ErrQueryAssetGrantContractDrift = errors.New("query Asset grant contract drift")
)

type QueryAssetGrantService struct {
	db     *gorm.DB
	system *client.SystemServiceClient
	repo   *repository.QueryAssetGrantRepository
	now    func() time.Time
}

func NewQueryAssetGrantService(db *gorm.DB, system *client.SystemServiceClient) *QueryAssetGrantService {
	return &QueryAssetGrantService{db: db, system: system, repo: repository.NewQueryAssetGrantRepository(db), now: func() time.Time { return time.Now().UTC() }}
}

func (s *QueryAssetGrantService) Fulfill(ctx context.Context, tenant uint, sourceIdentity string, request models.AssetQueryResourceGrantRequest) (*models.AssetQueryResourceGrantResponse, error) {
	input, err := s.normalize(ctx, tenant, sourceIdentity, request, true, true)
	if err != nil {
		return nil, err
	}
	result, err := s.repo.Fulfill(input)
	if errors.Is(err, repository.ErrQueryAssetGrantConflict) {
		return nil, ErrQueryAssetGrantConflict
	}
	if err != nil {
		return nil, err
	}
	return queryAssetGrantResponse(*result), nil
}

func (s *QueryAssetGrantService) Revoke(ctx context.Context, tenant uint, sourceIdentity string, request models.AssetQueryResourceGrantRequest) (*models.AssetQueryResourceGrantResponse, error) {
	// Revocation is anchored to the stored source identity and original request.
	// It must remain possible after a service is offline or its consumer
	// contract has drifted, so it does not re-resolve the current target.
	input, err := s.normalize(ctx, tenant, sourceIdentity, request, false, false)
	if err != nil {
		return nil, err
	}
	result, err := s.repo.Revoke(input, s.now())
	if errors.Is(err, repository.ErrQueryAssetGrantConflict) {
		return nil, ErrQueryAssetGrantConflict
	}
	if err != nil {
		return nil, err
	}
	return queryAssetGrantResponse(*result), nil
}

func (s *QueryAssetGrantService) normalize(ctx context.Context, tenant uint, sourceIdentity string, request models.AssetQueryResourceGrantRequest, requireFutureExpiry, validateTarget bool) (models.QueryAssetGrant, error) {
	sourceID, err := parsePositiveCanonicalID(sourceIdentity)
	if err != nil || sourceID <= 0 || tenant == 0 || request.ResourceType != models.QueryAssetGrantResourceType ||
		request.SubjectType != models.QueryAssetGrantSubjectType || request.Permission != models.QueryAssetGrantPermission ||
		strings.TrimSpace(request.ContractFingerprint) == "" {
		return models.QueryAssetGrant{}, ErrInvalidQueryAssetGrant
	}
	serviceID, err := parsePositiveCanonicalID(request.ResourceID)
	if err != nil {
		return models.QueryAssetGrant{}, ErrInvalidQueryAssetGrant
	}
	membershipID, err := parsePositiveCanonicalID(request.SubjectID)
	if err != nil {
		return models.QueryAssetGrant{}, ErrInvalidQueryAssetGrant
	}
	principalID, err := parsePositiveCanonicalID(request.SubjectPrincipalID)
	if err != nil {
		return models.QueryAssetGrant{}, ErrInvalidQueryAssetGrant
	}
	if request.ExpiresAt != nil {
		expiresAt := request.ExpiresAt.UTC()
		if requireFutureExpiry && !expiresAt.After(s.now()) {
			return models.QueryAssetGrant{}, ErrInvalidQueryAssetGrant
		}
		request.ExpiresAt = &expiresAt
	} else if requireFutureExpiry {
		return models.QueryAssetGrant{}, ErrInvalidQueryAssetGrant
	}
	if validateTarget {
		if err := s.validateTarget(ctx, tenant, uint(serviceID), uint(membershipID), request.ContractFingerprint); err != nil {
			return models.QueryAssetGrant{}, err
		}
	}
	return models.QueryAssetGrant{
		TenantID: uint(tenant), QueryServiceID: uint(serviceID), MembershipID: uint(membershipID), PrincipalID: uint(principalID),
		SourceModule: models.QueryAssetGrantSourceAsset, SourceIdentity: strconv.FormatInt(sourceID, 10),
		ContractFingerprint: strings.TrimSpace(request.ContractFingerprint), ExpiresAt: request.ExpiresAt,
	}, nil
}

func (s *QueryAssetGrantService) validateTarget(ctx context.Context, tenant, serviceID, membershipID uint, fingerprint string) error {
	var query models.QueryService
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant, serviceID).First(&query).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidQueryAssetGrant
		}
		return err
	}
	descriptor, err := BuildQueryConsumerDescriptor(&query, false)
	if err != nil {
		return ErrQueryAssetGrantUnavailable
	}
	if descriptor.ContractFingerprint != fingerprint {
		return ErrQueryAssetGrantContractDrift
	}
	if s.system == nil {
		return ErrQueryAssetGrantUnavailable
	}
	if err := s.system.WithTenantID(tenant).CheckServiceMapRecipient(ctx, membershipID); err != nil {
		if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
			return ErrInvalidQueryAssetGrant
		}
		return ErrQueryAssetGrantUnavailable
	}
	return nil
}

func parsePositiveCanonicalID(value string) (int64, error) {
	trimmed := strings.TrimSpace(value)
	parsed, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || parsed <= 0 || strconv.FormatInt(parsed, 10) != trimmed {
		return 0, ErrInvalidQueryAssetGrant
	}
	return parsed, nil
}

func queryAssetGrantResponse(row models.QueryAssetGrant) *models.AssetQueryResourceGrantResponse {
	status := models.QueryAssetGrantStatusActive
	if row.RevokedAt != nil {
		status = models.QueryAssetGrantStatusRevoked
	}
	return &models.AssetQueryResourceGrantResponse{
		ID: row.ID.String(), SourceIdentity: row.SourceIdentity, Status: status,
		ContractFingerprint: row.ContractFingerprint, ExpiresAt: row.ExpiresAt, RevokedAt: row.RevokedAt,
	}
}

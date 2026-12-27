package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/gorm"
)

type APIConsumerService struct {
	repo *repository.APIConsumerRepository
}

func NewAPIConsumerService(repo *repository.APIConsumerRepository) *APIConsumerService {
	return &APIConsumerService{repo: repo}
}

func (s *APIConsumerService) Create(
	req *models.CreateAPIConsumerRequest,
	tenantID, principalID uint,
) (*models.APIConsumer, error) {
	rateLimit := req.RateLimitPerMinute
	if rateLimit == 0 {
		rateLimit = 60
	}
	consumer := &models.APIConsumer{
		Name: strings.TrimSpace(req.Name), Description: strings.TrimSpace(req.Description),
		TenantID: tenantID, RateLimitPerMinute: rateLimit, Status: "active",
		CreatedByPrincipalID: principalID,
	}
	if consumer.Name == "" {
		return nil, errors.New("API consumer name is required")
	}
	if err := s.repo.Create(consumer); err != nil {
		return nil, fmt.Errorf("create API consumer: %w", err)
	}
	return consumer, nil
}

func (s *APIConsumerService) Get(id, tenantID uint) (*models.APIConsumer, error) {
	consumer, err := s.repo.FindByIDAndTenant(id, tenantID)
	if err != nil {
		return nil, fmt.Errorf("API consumer not found: %w", err)
	}
	return consumer, nil
}

func (s *APIConsumerService) List(tenantID uint) ([]models.APIConsumer, error) {
	return s.repo.FindByTenantID(tenantID)
}

func (s *APIConsumerService) Update(
	id, tenantID uint,
	req *models.UpdateAPIConsumerRequest,
) (*models.APIConsumer, error) {
	consumer, err := s.repo.FindByIDAndTenant(id, tenantID)
	if err != nil {
		return nil, fmt.Errorf("API consumer not found: %w", err)
	}
	if req.Name != "" {
		consumer.Name = strings.TrimSpace(req.Name)
	}
	if req.Description != nil {
		consumer.Description = strings.TrimSpace(*req.Description)
	}
	if req.RateLimitPerMinute > 0 {
		consumer.RateLimitPerMinute = req.RateLimitPerMinute
	}
	if req.Status != "" {
		consumer.Status = req.Status
	}
	if err := s.repo.Update(consumer); err != nil {
		return nil, fmt.Errorf("update API consumer: %w", err)
	}
	return s.repo.FindByIDAndTenant(id, tenantID)
}

func (s *APIConsumerService) Delete(id, tenantID uint) error {
	return s.repo.Delete(id, tenantID)
}

func (s *APIConsumerService) CreateCredential(
	consumerID, tenantID, principalID uint,
	req *models.CreateAPIConsumerCredentialRequest,
) (*models.APIConsumerCredential, error) {
	credential, err := s.prepareCredential(consumerID, tenantID, principalID, req)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateCredential(credential); err != nil {
		return nil, fmt.Errorf("create API consumer credential: %w", err)
	}
	return credential, nil
}

func (s *APIConsumerService) CreateCredentialWithAudit(
	ctx context.Context,
	consumerID, tenantID, principalID uint,
	req *models.CreateAPIConsumerCredentialRequest,
	audit iam.AuditMetadata,
) (*models.APIConsumerCredential, error) {
	credential, err := s.prepareCredential(consumerID, tenantID, principalID, req)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateCredentialWithAudit(ctx, credential, func(tx *gorm.DB) error {
		return writeAPIConsumerCredentialAudit(ctx, tx, audit, "iam.api_consumer_credential.created", credential.ID, map[string]any{
			"name": credential.Name, "expires_at": credential.ExpiresAt,
			"allowed_source_cidrs": credential.AllowedSourceCIDRs, "status": credential.Status,
		})
	}); err != nil {
		return nil, fmt.Errorf("create API consumer credential: %w", err)
	}
	return credential, nil
}

func (s *APIConsumerService) prepareCredential(
	consumerID, tenantID, principalID uint,
	req *models.CreateAPIConsumerCredentialRequest,
) (*models.APIConsumerCredential, error) {
	consumer, err := s.repo.FindByIDAndTenant(consumerID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("API consumer not found: %w", err)
	}
	if consumer.Status != "active" {
		return nil, errors.New("API consumer is not active")
	}
	if req.ExpiresAt != nil && !req.ExpiresAt.After(time.Now()) {
		return nil, errors.New("credential expiry must be in the future")
	}
	allowedSourceCIDRs, err := normalizeAPIConsumerSourceCIDRs(req.AllowedSourceCIDRs)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", commonapi.ErrBadRequest, err)
	}
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("generate API consumer credential: %w", err)
	}
	plainCredential := "addp_api_" + base64.RawURLEncoding.EncodeToString(randomBytes)
	hash := sha256.Sum256([]byte(plainCredential))
	return &models.APIConsumerCredential{
		APIConsumerID: consumerID, KeyPrefix: plainCredential[:12],
		KeyHash: hex.EncodeToString(hash[:]), Name: strings.TrimSpace(req.Name),
		ExpiresAt: req.ExpiresAt, Status: "active", CreatedByPrincipalID: principalID,
		AllowedSourceCIDRs: allowedSourceCIDRs, PlainTextCredential: plainCredential,
	}, nil
}

func (s *APIConsumerService) ListCredentials(consumerID, tenantID uint) ([]models.APIConsumerCredential, error) {
	if _, err := s.repo.FindByIDAndTenant(consumerID, tenantID); err != nil {
		return nil, fmt.Errorf("API consumer not found: %w", err)
	}
	return s.repo.FindCredentials(consumerID)
}

func (s *APIConsumerService) RevokeCredential(
	consumerID, credentialID, tenantID, principalID uint,
) error {
	if _, err := s.repo.FindByIDAndTenant(consumerID, tenantID); err != nil {
		return fmt.Errorf("API consumer not found: %w", err)
	}
	return s.repo.RevokeCredential(consumerID, credentialID, principalID)
}

func (s *APIConsumerService) RevokeCredentialWithAudit(
	ctx context.Context,
	consumerID, credentialID, tenantID, principalID uint,
	audit iam.AuditMetadata,
) error {
	if _, err := s.repo.FindByIDAndTenant(consumerID, tenantID); err != nil {
		return fmt.Errorf("API consumer not found: %w", err)
	}
	return s.repo.RevokeCredentialWithAudit(ctx, consumerID, credentialID, principalID, func(tx *gorm.DB, credential *models.APIConsumerCredential) error {
		return writeAPIConsumerCredentialAudit(ctx, tx, audit, "iam.api_consumer_credential.revoked", credential.ID, map[string]any{
			"status": credential.Status, "revoked_at": credential.RevokedAt,
		})
	})
}

func (s *APIConsumerService) UpdateCredential(
	consumerID, credentialID, tenantID uint,
	req *models.UpdateAPIConsumerCredentialRequest,
) (*models.APIConsumerCredential, error) {
	return s.updateCredential(context.Background(), consumerID, credentialID, tenantID, req, nil)
}

func (s *APIConsumerService) UpdateCredentialWithAudit(
	ctx context.Context,
	consumerID, credentialID, tenantID uint,
	req *models.UpdateAPIConsumerCredentialRequest,
	audit iam.AuditMetadata,
) (*models.APIConsumerCredential, error) {
	return s.updateCredential(ctx, consumerID, credentialID, tenantID, req, &audit)
}

func (s *APIConsumerService) updateCredential(
	ctx context.Context,
	consumerID, credentialID, tenantID uint,
	req *models.UpdateAPIConsumerCredentialRequest,
	audit *iam.AuditMetadata,
) (*models.APIConsumerCredential, error) {
	if _, err := s.repo.FindByIDAndTenant(consumerID, tenantID); err != nil {
		return nil, fmt.Errorf("API consumer not found: %w", err)
	}
	updates := make(map[string]any)
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: credential name cannot be blank", commonapi.ErrBadRequest)
		}
		updates["name"] = name
	}
	if req.ExpiresAt != nil {
		if !req.ExpiresAt.After(time.Now()) {
			return nil, fmt.Errorf("%w: credential expiry must be in the future", commonapi.ErrBadRequest)
		}
		updates["expires_at"] = req.ExpiresAt
	}
	if req.AllowedSourceCIDRs != nil {
		allowedSourceCIDRs, err := normalizeAPIConsumerSourceCIDRs(*req.AllowedSourceCIDRs)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", commonapi.ErrBadRequest, err)
		}
		encoded, err := json.Marshal(allowedSourceCIDRs)
		if err != nil {
			return nil, fmt.Errorf("%w: encode source CIDRs", commonapi.ErrBadRequest)
		}
		updates["allowed_source_cidrs"] = string(encoded)
	}
	if len(updates) == 0 {
		return nil, fmt.Errorf("%w: credential policy update is empty", commonapi.ErrBadRequest)
	}
	var auditCallback func(*gorm.DB, *models.APIConsumerCredential, *models.APIConsumerCredential) error
	if audit != nil {
		auditCallback = func(tx *gorm.DB, before, after *models.APIConsumerCredential) error {
			return writeAPIConsumerCredentialAudit(ctx, tx, *audit, "iam.api_consumer_credential.updated", after.ID, map[string]any{
				"before": credentialPolicyAuditDetails(before), "after": credentialPolicyAuditDetails(after),
			})
		}
	}
	updated, err := s.repo.UpdateCredentialPolicyWithAudit(ctx, consumerID, credentialID, updates, auditCallback)
	if err != nil {
		return nil, fmt.Errorf("update API consumer credential: %w", err)
	}
	return updated, nil
}

func credentialPolicyAuditDetails(credential *models.APIConsumerCredential) map[string]any {
	return map[string]any{
		"name": credential.Name, "expires_at": credential.ExpiresAt,
		"allowed_source_cidrs": credential.AllowedSourceCIDRs, "status": credential.Status,
	}
}

func writeAPIConsumerCredentialAudit(
	ctx context.Context,
	tx *gorm.DB,
	metadata iam.AuditMetadata,
	eventName string,
	credentialID uint,
	details map[string]any,
) error {
	return iam.NewAuditWriter(iam.NewRepository(tx)).Write(ctx, iam.AuditEvent{
		Metadata: metadata, EventName: eventName, Result: iam.AuditResultSucceeded,
		RiskLevel: iam.AuditRiskHigh, ModuleName: "system", EntityType: "api_consumer_credential",
		EntityID: fmt.Sprint(credentialID), Details: details,
	})
}

func (s *APIConsumerService) ValidateCredential(
	keyHash string,
	sourceIP ...string,
) (*models.APIConsumerCredentialValidationResponse, error) {
	credential, consumer, err := s.repo.FindCredentialWithConsumer(keyHash)
	if err != nil || consumer.Status != "active" ||
		(credential.ExpiresAt != nil && !credential.ExpiresAt.After(time.Now())) {
		return &models.APIConsumerCredentialValidationResponse{Valid: false}, nil
	}
	requestSourceIP := ""
	if len(sourceIP) > 0 {
		requestSourceIP = sourceIP[0]
	}
	if !apiConsumerSourceIPAllowed(credential.AllowedSourceCIDRs, requestSourceIP) {
		return &models.APIConsumerCredentialValidationResponse{Valid: false}, nil
	}
	go func() { _ = s.repo.UpdateCredentialLastUsed(credential.ID) }()
	grants := make([]models.APIConsumerServiceReference, 0, len(consumer.ServiceGrants))
	for _, grant := range consumer.ServiceGrants {
		grants = append(grants, models.APIConsumerServiceReference{
			ServiceType: grant.ServiceType, ServiceID: grant.ServiceID,
		})
	}
	return &models.APIConsumerCredentialValidationResponse{
		Valid: true, APIConsumerID: consumer.ID, APIConsumerName: consumer.Name,
		TenantID: consumer.TenantID, ServiceGrants: grants,
		RateLimitPerMinute: consumer.RateLimitPerMinute, ExpiresAt: credential.ExpiresAt,
		AllowedSourceCIDRs: append([]string(nil), credential.AllowedSourceCIDRs...),
	}, nil
}

func (s *APIConsumerService) ServiceApplications(ctx context.Context, tenant uint, ref client.APIConsumerServiceReference) ([]client.ApplicationOption, error) {
	if !ref.Valid() {
		return nil, commonapi.ErrBadRequest
	}
	return s.repo.ServiceApplications(ctx, tenant, ref)
}

func (s *APIConsumerService) SetApplicationGrant(ctx context.Context, tenant uint, ref client.APIConsumerServiceReference, id uint, allow bool) error {
	if !ref.Valid() || id == 0 {
		return commonapi.ErrBadRequest
	}
	return s.repo.SetApplicationGrant(ctx, tenant, ref, id, allow)
}

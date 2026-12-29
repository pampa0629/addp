package service

import (
	"errors"
	"fmt"
	"time"

	"github.com/addp/asset/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ApplicationService struct {
	db      *gorm.DB
	authSvc *AuthorizationService
}

func NewApplicationService(db *gorm.DB, authSvc *AuthorizationService) *ApplicationService {
	return &ApplicationService{db: db, authSvc: authSvc}
}

// ============================================================
// 请求/响应数据结构
// ============================================================

// CreateApplicationReq 提交申请请求
type CreateApplicationReq struct {
	AssetID     int64  `json:"asset_id" binding:"required"`
	Reason      string `json:"reason" binding:"required"`
	DurationDay int    `json:"duration_day"` // 0 时默认 30 天
}

// ApproveApplicationReq 审批通过请求
type ApproveApplicationReq struct {
	Note string `json:"note"` // 可选备注
}

// RejectApplicationReq 审批驳回请求
type RejectApplicationReq struct {
	Reason string `json:"reason" binding:"required"` // 必填驳回原因
}

// ApplicationListParams 申请列表查询参数
type ApplicationListParams struct {
	Page          int
	PageSize      int
	Status        string // pending/approved/rejected
	DisplayStatus string // pending/fulfilling/authorized/revoking/revoked/rejected
	AssetID       int64
	ApplicantID   int64
}

// ApplicationWithAuth 带资产名称和关联授权信息的申请记录（列表/详情展示用）
type ApplicationWithAuth struct {
	models.Application
	AssetName          string     `json:"asset_name"`
	AssetTypeCode      string     `json:"asset_type_code"`
	AuthID             *int64     `json:"auth_id,omitempty"`
	AuthStatus         *string    `json:"auth_status,omitempty"`
	AuthExpiresAt      *time.Time `json:"auth_expires_at,omitempty"`
	AuthRevokedAt      *time.Time `json:"auth_revoked_at,omitempty"`
	OpenPath           string     `json:"open_path,omitempty"`
	TargetModule       string     `json:"target_module,omitempty"`
	TargetResourceType string     `json:"target_resource_type,omitempty"`
	TargetResourceID   string     `json:"target_resource_id,omitempty"`
}

type ConsumerAccessStatus struct {
	Status             string `json:"status" enums:"none,pending,fulfilling,effective,revoking"`
	OpenPath           string `json:"open_path,omitempty"`
	TargetModule       string `json:"target_module,omitempty"`
	TargetResourceType string `json:"target_resource_type,omitempty"`
	TargetResourceID   string `json:"target_resource_id,omitempty"`
}

// ============================================================
// 业务方法
// ============================================================

// Create 提交资产申请，含重复申请校验
func (s *ApplicationService) Create(tenantID uint, applicantID int64, req *CreateApplicationReq) (*models.Application, error) {
	return s.CreateForMembership(tenantID, applicantID, 0, req)
}

// CreateForMembership freezes the tenant membership that the resource
// provider will use for runtime authorization.
func (s *ApplicationService) CreateForMembership(tenantID uint, applicantID, membershipID int64, req *CreateApplicationReq) (*models.Application, error) {
	durationDay := req.DurationDay
	if durationDay <= 0 {
		durationDay = 30
	}

	var app models.Application
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Creation and approval both lock the published Asset row first, so
		// duplicate checks are serialized with authorization creation.
		var asset models.Asset
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ? AND status = 'published'", req.AssetID, tenantID).
			First(&asset).Error; err != nil {
			return fmt.Errorf("资产不存在或未上架")
		}

		var pendingCount int64
		if err := tx.Model(&models.Application{}).
			Where("tenant_id = ? AND asset_id = ? AND applicant_id = ? AND status = 'pending'",
				tenantID, req.AssetID, applicantID).
			Count(&pendingCount).Error; err != nil {
			return err
		}
		if pendingCount > 0 {
			return errors.New("已有待审核申请，请勿重复提交")
		}

		var authCount int64
		if err := tx.Model(&models.Authorization{}).
			Where("tenant_id = ? AND asset_id = ? AND user_id = ? AND status IN ?",
				tenantID, req.AssetID, applicantID, []string{
					models.AuthorizationStatusPending,
					models.AuthorizationStatusEffective,
					models.AuthorizationStatusRevocationPending,
				}).Count(&authCount).Error; err != nil {
			return err
		}
		if authCount > 0 {
			return errors.New("已有有效授权，无需重复申请")
		}

		app = models.Application{
			TenantID: int64(tenantID), AssetID: req.AssetID, ApplicantID: applicantID,
			Reason: req.Reason, DurationDay: durationDay, Status: "pending",
		}
		if membershipID > 0 {
			requiresSubject := false
			if tx.Migrator().HasTable(&models.AssetOffering{}) {
				var offering models.AssetOffering
				offeringErr := tx.Where("tenant_id = ? AND asset_id = ? AND status = 'active'", tenantID, req.AssetID).First(&offering).Error
				if offeringErr == nil {
					requiresSubject = true
				} else if !errors.Is(offeringErr, gorm.ErrRecordNotFound) {
					return offeringErr
				}
			}
			if requiresSubject && !tx.Migrator().HasTable(&models.ApplicationSubject{}) {
				return errors.New("资产申请主体表不可用")
			}
			if err := tx.Create(&app).Error; err != nil {
				return err
			}
			if tx.Migrator().HasTable(&models.ApplicationSubject{}) {
				return tx.Create(&models.ApplicationSubject{ApplicationID: app.ID, TenantID: int64(tenantID), MembershipID: membershipID}).Error
			}
			return nil
		}
		return tx.Create(&app).Error
	})
	if err != nil {
		return nil, err
	}
	return &app, nil
}

// ConsumerStatus 返回当前用户对已上架资产的消费授权状态。
func (s *ApplicationService) ConsumerStatus(tenantID uint, applicantID, assetID int64) (*ConsumerAccessStatus, error) {
	var assetCount int64
	if err := s.db.Model(&models.Asset{}).
		Where("tenant_id = ? AND id = ? AND status = 'published'", tenantID, assetID).
		Count(&assetCount).Error; err != nil {
		return nil, err
	}
	if assetCount == 0 {
		return nil, gorm.ErrRecordNotFound
	}

	var authorization models.Authorization
	err := s.db.Where("tenant_id = ? AND asset_id = ? AND user_id = ?", tenantID, assetID, applicantID).
		Order("created_at DESC, id DESC").First(&authorization).Error
	if err == nil {
		switch authorization.Status {
		case models.AuthorizationStatusEffective:
			if authorization.ExpiresAt == nil || authorization.ExpiresAt.After(time.Now()) {
				result := &ConsumerAccessStatus{Status: models.AuthorizationStatusEffective, TargetModule: authorization.TargetModule, TargetResourceType: authorization.TargetResourceType, TargetResourceID: authorization.TargetResourceID}
				if authorization.TargetModule == "workbench" && authorization.TargetResourceType == "data_application" {
					result.OpenPath = "/data-apps/" + authorization.TargetResourceID
				} else if authorization.TargetModule == "service" && authorization.TargetResourceType == "tile_service" {
					result.OpenPath = "/module-ui/onemap/"
				}
				return result, nil
			}
		case models.AuthorizationStatusPending:
			return &ConsumerAccessStatus{Status: "fulfilling", TargetModule: authorization.TargetModule, TargetResourceType: authorization.TargetResourceType, TargetResourceID: authorization.TargetResourceID}, nil
		case models.AuthorizationStatusRevocationPending:
			return &ConsumerAccessStatus{Status: "revoking", TargetModule: authorization.TargetModule, TargetResourceType: authorization.TargetResourceType, TargetResourceID: authorization.TargetResourceID}, nil
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	var pendingCount int64
	if err := s.db.Model(&models.Application{}).
		Where("tenant_id = ? AND asset_id = ? AND applicant_id = ? AND status = 'pending'",
			tenantID, assetID, applicantID).
		Count(&pendingCount).Error; err != nil {
		return nil, err
	}
	if pendingCount > 0 {
		return &ConsumerAccessStatus{Status: "pending"}, nil
	}
	return &ConsumerAccessStatus{Status: "none"}, nil
}

// List 申请列表（管理员视角，支持多维度过滤，LEFT JOIN 授权信息）
func (s *ApplicationService) List(tenantID uint, params ApplicationListParams) ([]ApplicationWithAuth, int64, error) {
	var applicantID *int64
	if params.ApplicantID > 0 {
		applicantID = &params.ApplicantID
	}
	return s.list(tenantID, applicantID, params)
}

func (s *ApplicationService) ListForApplicant(tenantID uint, applicantID int64, params ApplicationListParams) ([]ApplicationWithAuth, int64, error) {
	return s.list(tenantID, &applicantID, params)
}

func (s *ApplicationService) applicationsWithAuth() *gorm.DB {
	return s.db.Table("asset.applications app").
		Select(`app.*,
			a.name AS asset_name,
			td.code AS asset_type_code,
			auth.id AS auth_id,
			auth.status AS auth_status,
			auth.expires_at AS auth_expires_at,
			auth.revoked_at AS auth_revoked_at,
			CASE
			     WHEN auth.status = 'effective' AND auth.target_module = 'workbench' AND auth.target_resource_type = 'data_application'
			       THEN CONCAT('/data-apps/', auth.target_resource_id)
			     WHEN auth.status = 'effective' AND auth.target_module = 'service' AND auth.target_resource_type = 'tile_service'
			       THEN '/module-ui/onemap/'
			     ELSE '' END AS open_path,
			auth.target_module, auth.target_resource_type, auth.target_resource_id`).
		Joins("LEFT JOIN asset.assets a ON a.id = app.asset_id").
		Joins("LEFT JOIN asset.type_definitions td ON td.id = a.type_id").
		Joins("LEFT JOIN asset.authorizations auth ON auth.application_id = app.id")
}

func (s *ApplicationService) list(tenantID uint, applicantID *int64, params ApplicationListParams) ([]ApplicationWithAuth, int64, error) {
	if params.Page <= 0 {
		params.Page = 1
	}
	if params.PageSize <= 0 {
		params.PageSize = 20
	}

	query := s.applicationsWithAuth().
		Where("app.tenant_id = ?", tenantID)

	// display_status 优先，映射为具体 SQL 条件
	switch params.DisplayStatus {
	case "pending":
		query = query.Where("app.status = 'pending'")
	case "fulfilling":
		query = query.Where("app.status = 'approved' AND auth.status = 'pending'")
	case "authorized":
		query = query.Where("app.status = 'approved' AND auth.status = 'effective' AND (auth.expires_at IS NULL OR auth.expires_at > NOW())")
	case "revoking":
		query = query.Where("app.status = 'approved' AND auth.status = 'revocation_pending'")
	case "revoked":
		query = query.Where("app.status = 'approved' AND auth.status = 'revoked'")
	case "rejected":
		query = query.Where("app.status = 'rejected'")
	default:
		if params.Status != "" {
			query = query.Where("app.status = ?", params.Status)
		}
	}

	if params.AssetID > 0 {
		query = query.Where("app.asset_id = ?", params.AssetID)
	}
	if applicantID != nil {
		query = query.Where("app.applicant_id = ?", *applicantID)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var results []ApplicationWithAuth
	err := query.
		Order("app.created_at DESC").
		Offset((params.Page - 1) * params.PageSize).
		Limit(params.PageSize).
		Scan(&results).Error

	return results, total, err
}

// Get 获取单条申请详情（含关联授权信息）
func (s *ApplicationService) Get(tenantID uint, id int64) (*ApplicationWithAuth, error) {
	var result ApplicationWithAuth
	err := s.applicationsWithAuth().
		Where("app.id = ? AND app.tenant_id = ?", id, tenantID).
		Scan(&result).Error
	if err != nil {
		return nil, err
	}
	if result.ID == 0 {
		return nil, fmt.Errorf("申请记录不存在")
	}
	return &result, nil
}

// Approve 审批通过：更新申请状态并创建授权记录（事务）
func (s *ApplicationService) Approve(tenantID uint, reviewerID uint, id int64, req *ApproveApplicationReq) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var appAsset models.Asset
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = (SELECT asset_id FROM asset.applications WHERE id = ? AND tenant_id = ?)", id, tenantID).
			Where("tenant_id = ? AND status = 'published'", tenantID).
			First(&appAsset).Error; err != nil {
			return fmt.Errorf("申请记录不存在或资产未上架")
		}

		var app models.Application
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ? AND status = 'pending'", id, tenantID).
			First(&app).Error; err != nil {
			return fmt.Errorf("申请记录不存在或状态不是待审批")
		}

		now := time.Now()
		reviewerInt64 := int64(reviewerID)
		expiresAt := now.Add(time.Duration(app.DurationDay) * 24 * time.Hour)
		var assetTypeCode string
		if err := tx.Table("asset.assets asset").Select("type.code").
			Joins("JOIN asset.type_definitions type ON type.id = asset.type_id").
			Where("asset.id = ? AND asset.tenant_id = ? AND asset.status = 'published'", app.AssetID, tenantID).
			Scan(&assetTypeCode).Error; err != nil {
			return err
		}
		var offering models.AssetOffering
		offeringErr := gorm.ErrRecordNotFound
		if tx.Migrator().HasTable(&models.AssetOffering{}) {
			offeringErr = tx.Where("tenant_id = ? AND asset_id = ? AND status = 'active'", tenantID, app.AssetID).
				First(&offering).Error
		}
		if offeringErr != nil && !errors.Is(offeringErr, gorm.ErrRecordNotFound) {
			return offeringErr
		}
		if errors.Is(offeringErr, gorm.ErrRecordNotFound) && assetTypeCode != "application" {
			return errors.New("该资产类型尚未接入授权履约")
		}
		if offeringErr == nil && (offering.ProviderModule != "service" ||
			(offering.ResourceType == "query_service" && offering.OfferingKey != "query") ||
			(offering.ResourceType == "tile_service" && offering.OfferingKey != "tile") ||
			(offering.ResourceType != "query_service" && offering.ResourceType != "tile_service")) {
			return errors.New("资产 offering 尚未接入授权履约")
		}
		var applicationMembershipID *int64
		if tx.Migrator().HasTable(&models.ApplicationSubject{}) {
			var subject models.ApplicationSubject
			if err := tx.Where("tenant_id = ? AND application_id = ?", tenantID, app.ID).First(&subject).Error; err == nil {
				applicationMembershipID = &subject.MembershipID
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		if offeringErr == nil && (applicationMembershipID == nil || *applicationMembershipID <= 0) {
			return errors.New("Service 服务申请缺少租户成员身份")
		}

		// 更新申请状态
		if err := tx.Model(&app).Updates(map[string]interface{}{
			"status":      "approved",
			"reviewer_id": reviewerInt64,
			"review_note": req.Note,
			"reviewed_at": now,
			"expires_at":  expiresAt,
		}).Error; err != nil {
			return err
		}

		// 创建授权记录
		appID := app.ID
		auth := &models.Authorization{
			TenantID:      int64(tenantID),
			AssetID:       app.AssetID,
			ApplicationID: &appID,
			UserID:        app.ApplicantID,
			ExpiresAt:     &expiresAt,
			Status:        models.AuthorizationStatusPending,
			NextAttemptAt: &now,
		}
		if offeringErr == nil {
			auth.TargetModule = offering.ProviderModule
			auth.TargetResourceType = offering.ResourceType
			auth.TargetResourceID = offering.ResourceIdentity
		}
		if err := tx.Create(auth).Error; err != nil {
			return err
		}
		if offeringErr == nil {
			if !tx.Migrator().HasTable(&models.AuthorizationProviderBinding{}) {
				return errors.New("资产授权 Provider 绑定表不可用")
			}
			return tx.Create(&models.AuthorizationProviderBinding{
				AuthorizationID: auth.ID, TenantID: int64(tenantID), SubjectMembershipID: *applicationMembershipID,
				ContractFingerprint: offering.ContractFingerprint,
			}).Error
		}
		return nil
	})
}

// Reject 审批驳回
func (s *ApplicationService) Reject(tenantID uint, reviewerID uint, id int64, req *RejectApplicationReq) error {
	if req.Reason == "" {
		return errors.New("驳回原因不能为空")
	}

	now := time.Now()
	reviewerInt64 := int64(reviewerID)

	result := s.db.Model(&models.Application{}).
		Where("id = ? AND tenant_id = ? AND status = 'pending'", id, tenantID).
		Updates(map[string]interface{}{
			"status":      "rejected",
			"reviewer_id": reviewerInt64,
			"review_note": req.Reason,
			"reviewed_at": now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("申请记录不存在或状态不是待审批")
	}
	return nil
}

// RevokeByApplication 通过申请 ID 撤销对应的授权（事务）
func (s *ApplicationService) RevokeByApplication(tenantID uint, revokedBy uint, appID int64) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		// 验证申请存在且状态为 approved
		var app models.Application
		if err := tx.Where("id = ? AND tenant_id = ? AND status = 'approved'", appID, tenantID).
			First(&app).Error; err != nil {
			return fmt.Errorf("申请记录不存在或状态不是已通过")
		}

		// 找到对应的待履约或有效授权记录
		var auth models.Authorization
		if err := tx.Where("application_id = ? AND tenant_id = ? AND status IN ?", appID, tenantID,
			[]string{models.AuthorizationStatusPending, models.AuthorizationStatusEffective}).
			First(&auth).Error; err != nil {
			return fmt.Errorf("未找到有效的授权记录")
		}

		now := time.Now()
		revokedByInt64 := int64(revokedBy)

		// application.status 保持 approved；只有 owner 确认撤销后 Authorization 才进入 revoked。
		return tx.Model(&auth).Updates(map[string]interface{}{
			"status":          models.AuthorizationStatusRevocationPending,
			"revoked_by":      revokedByInt64,
			"next_attempt_at": now,
		}).Error
	})
}

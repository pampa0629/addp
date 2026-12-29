package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/addp/asset/internal/models"
	"github.com/addp/asset/internal/search"
	commonClient "github.com/addp/common/client"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AssetService struct {
	db      *gorm.DB
	catalog *commonClient.CatalogClient
	indexer *search.Indexer
}

func NewAssetService(db *gorm.DB, catalog *commonClient.CatalogClient, indexer *search.Indexer) *AssetService {
	return &AssetService{db: db, catalog: catalog, indexer: indexer}
}

var (
	ErrCatalogUnavailable             = errors.New("enterprise Catalog is unavailable")
	ErrCatalogReferenceNotSelectable  = errors.New("CatalogEntry is not selectable")
	ErrCatalogReferenceNotPublishable = errors.New("CatalogEntry is not publishable")
	ErrInvalidAssetAggregate          = errors.New("invalid Asset aggregate")
	ErrAssetNotEditable               = errors.New("Asset is not editable in its current status")
	ErrAssetVersionConflict           = errors.New("Asset version conflict")
)

// AssetListParams 资产列表查询参数
type AssetListParams struct {
	Page        int
	PageSize    int
	Status      string
	TypeID      int64
	CategoryIDs []int64 // nil=不过滤；[-1]=只看未分类资产；正整数集合=匹配任一目录
	Keyword     string
}

// AssetWithType 带类型信息的资产（列表展示用）
type AssetWithType struct {
	models.Asset
	TypeName     string `json:"type_name"`
	TypeCode     string `json:"type_code"`
	CategoryName string `json:"category_name,omitempty"`
}

// AssetDetail 资产详情（含扩展字段和目录信息）
type AssetDetail struct {
	models.Asset
	TypeName     string                  `json:"type_name"`
	TypeCode     string                  `json:"type_code"`
	CategoryName string                  `json:"category_name,omitempty"`
	ExtFields    []models.AssetExtField  `json:"ext_fields"`
	Category     *models.AssetCategory   `json:"category,omitempty"`
	TypeDef      *models.TypeDefinition  `json:"type_def,omitempty"`
	Components   []models.AssetComponent `json:"components"`
	Offerings    []models.AssetOffering  `json:"offerings"`
}

type AssetComponentInput struct {
	CatalogEntryID string `json:"catalog_entry_id"`
	Role           string `json:"role"`
	SortOrder      int    `json:"sort_order"`
}

type AssetOfferingInput struct {
	OfferingKey         string `json:"offering_key"`
	ProviderModule      string `json:"provider_module"`
	ResourceType        string `json:"resource_type"`
	ResourceIdentity    string `json:"resource_identity"`
	ResourceVersion     string `json:"resource_version"`
	ContractFingerprint string `json:"contract_fingerprint"`
}

type CreateAssetReq struct {
	Name        string                `json:"name" binding:"required"`
	Description string                `json:"description"`
	TypeID      int64                 `json:"type_id" binding:"required"`
	CategoryID  *int64                `json:"category_id"`
	Tags        []string              `json:"tags"`
	Components  []AssetComponentInput `json:"components"`
	Offerings   []AssetOfferingInput  `json:"offerings"`
}

// UpdateAssetReq 原子替换资产的完整可编辑聚合。
type UpdateAssetReq struct {
	Version     int64                 `json:"version" binding:"required,min=1"`
	Name        string                `json:"name" binding:"required"`
	Description string                `json:"description"`
	TypeID      int64                 `json:"type_id" binding:"required"`
	CategoryID  *int64                `json:"category_id"`
	Tags        []string              `json:"tags"`
	Components  []AssetComponentInput `json:"components"`
	Offerings   []AssetOfferingInput  `json:"offerings"`
}

// BatchIDsReq 批量操作请求
type BatchIDsReq struct {
	IDs []int64 `json:"ids" binding:"required,min=1"`
}

// BatchCategoryRequest 批量设置资产分类请求
type BatchCategoryRequest struct {
	IDs        []int64 `json:"ids" binding:"required,min=1"`
	CategoryID *int64  `json:"category_id"` // null 表示清除分类
}

// List 查询资产列表（分页 + 过滤）。关键词搜索只走 Asset 自己的搜索投影。
func (s *AssetService) List(tenantID uint, params *AssetListParams) ([]AssetWithType, int64, error) {
	query := s.db.Table("asset.assets a").
		Select("a.*, t.name as type_name, t.code as type_code, c.name as category_name").
		Joins("LEFT JOIN asset.type_definitions t ON t.id = a.type_id AND (t.tenant_id = 0 OR t.tenant_id = a.tenant_id)").
		Joins("LEFT JOIN asset.categories c ON c.id = a.category_id AND c.tenant_id = a.tenant_id").
		Where("a.tenant_id = ?", tenantID)
	if params.Status != "" {
		query = query.Where("a.status = ?", params.Status)
	}
	if params.TypeID > 0 {
		query = query.Where("t.id = ?", params.TypeID)
	}
	if params.CategoryIDs != nil {
		if len(params.CategoryIDs) == 1 && params.CategoryIDs[0] == -1 {
			query = query.Where("a.category_id IS NULL")
		} else {
			query = query.Where("c.id IN ?", params.CategoryIDs)
		}
	}

	if params.Keyword != "" {
		if !s.indexer.Enabled() {
			return nil, 0, errors.New("Asset search projection is unavailable")
		}
		var typeCode string
		if params.TypeID > 0 {
			td, err := NewTypeService(s.db).GetType(tenantID, params.TypeID)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return []AssetWithType{}, 0, nil
			}
			if err != nil {
				return nil, 0, err
			}
			typeCode = td.Code
		}
		offset := int64((params.Page - 1) * params.PageSize)
		msResult, err := s.indexer.Search(int64(tenantID), params.Keyword, typeCode, params.CategoryIDs, int64(params.PageSize), offset)
		if err != nil || msResult == nil {
			return nil, 0, fmt.Errorf("Asset search projection is unavailable: %w", err)
		}
		if len(msResult.IDs) == 0 {
			return []AssetWithType{}, msResult.Total, nil
		}
		var assets []AssetWithType
		// The published index supplies candidates, not authoritative current visibility.
		if err := query.Where("a.status = ? AND a.id IN ?", "published", msResult.IDs).
			Scan(&assets).Error; err != nil {
			return nil, 0, err
		}
		order := make(map[int64]int, len(msResult.IDs))
		for i, id := range msResult.IDs {
			order[id] = i
		}
		sorted := make([]AssetWithType, 0, len(assets))
		for _, asset := range assets {
			if _, ok := order[asset.ID]; ok {
				sorted = append(sorted, asset)
			}
		}
		sort.Slice(sorted, func(i, j int) bool { return order[sorted[i].ID] < order[sorted[j].ID] })
		return sorted, msResult.Total, nil
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (params.Page - 1) * params.PageSize
	var assets []AssetWithType
	if err := query.Order("a.created_at DESC").
		Offset(offset).Limit(params.PageSize).
		Scan(&assets).Error; err != nil {
		return nil, 0, err
	}

	return assets, total, nil
}

// Get 获取资产详情（含扩展字段）
func (s *AssetService) Get(tenantID uint, id int64) (*AssetDetail, error) {
	var asset models.Asset
	if err := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&asset).Error; err != nil {
		return nil, err
	}

	return s.assetDetail(&asset)
}

// GetPublished 获取消费面可见的已上架资产详情。
func (s *AssetService) GetPublished(tenantID uint, id int64) (*AssetDetail, error) {
	var asset models.Asset
	if err := s.db.Where("id = ? AND tenant_id = ? AND status = 'published'", id, tenantID).First(&asset).Error; err != nil {
		return nil, err
	}

	return s.assetDetail(&asset)
}

func (s *AssetService) assetDetail(asset *models.Asset) (*AssetDetail, error) {
	detail := &AssetDetail{Asset: *asset}
	if err := s.db.Where("asset_id = ?", asset.ID).Find(&detail.ExtFields).Error; err != nil {
		return nil, err
	}
	if err := s.db.Where("tenant_id = ? AND asset_id = ?", asset.TenantID, asset.ID).
		Order("sort_order ASC, id ASC").Find(&detail.Components).Error; err != nil {
		return nil, err
	}
	if s.db.Migrator().HasTable(&models.AssetOffering{}) {
		if err := s.db.Where("tenant_id = ? AND asset_id = ?", asset.TenantID, asset.ID).
			Order("id ASC").Find(&detail.Offerings).Error; err != nil {
			return nil, err
		}
	}
	detail.TypeDef, detail.Category = s.displayReferences(asset)
	if detail.TypeDef != nil {
		detail.TypeName = detail.TypeDef.Name
		detail.TypeCode = detail.TypeDef.Code
	}
	if detail.Category != nil {
		detail.CategoryName = detail.Category.Name
	}
	return detail, nil
}

func (s *AssetService) displayReferences(asset *models.Asset) (*models.TypeDefinition, *models.AssetCategory) {
	tenantID := uint(asset.TenantID)
	td, _ := NewTypeService(s.db).GetType(tenantID, asset.TypeID)
	var category *models.AssetCategory
	if asset.CategoryID != nil {
		category, _ = NewCategoryService(s.db).Get(tenantID, *asset.CategoryID)
	}
	return td, category
}

func (s *AssetService) Create(ctx context.Context, tenantID uint, userID uint, req *CreateAssetReq) (*AssetDetail, error) {
	if err := s.validateOwnedReferences(tenantID, req.TypeID, req.CategoryID); err != nil {
		return nil, err
	}
	offerings, err := validateOfferingInputs(req.Offerings)
	if err != nil || (len(offerings) > 0 && len(req.Components) > 0) || (len(offerings) == 0 && len(req.Components) == 0) {
		return nil, ErrInvalidAssetAggregate
	}
	var components []models.AssetComponent
	if len(req.Components) > 0 {
		components, err = s.validateComponents(ctx, tenantID, req.TypeID, req.Components, false)
		if err != nil {
			return nil, err
		}
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, ErrInvalidAssetAggregate
	}
	asset := models.Asset{
		TenantID: int64(tenantID), Name: name, Description: strings.TrimSpace(req.Description),
		TypeID: req.TypeID, CategoryID: req.CategoryID, Tags: models.JSONBArray(req.Tags), Status: "draft",
		OwnerID: int64(userID), Version: 1, CreatedBy: int64(userID),
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&asset).Error; err != nil {
			return err
		}
		for index := range components {
			components[index].TenantID = int64(tenantID)
			components[index].AssetID = asset.ID
		}
		if len(components) > 0 {
			if err := tx.Create(&components).Error; err != nil {
				return err
			}
		}
		for index := range offerings {
			offerings[index].TenantID = int64(tenantID)
			offerings[index].AssetID = asset.ID
		}
		if len(offerings) > 0 {
			return tx.Create(&offerings).Error
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return s.Get(tenantID, asset.ID)
}

// Update atomically replaces the complete editable Asset aggregate.
func (s *AssetService) Update(ctx context.Context, tenantID uint, id int64, userID uint, req *UpdateAssetReq) (*AssetDetail, error) {
	if err := s.validateOwnedReferences(tenantID, req.TypeID, req.CategoryID); err != nil {
		return nil, err
	}
	offerings, err := validateOfferingInputs(req.Offerings)
	if err != nil || (len(offerings) > 0 && len(req.Components) > 0) || (len(offerings) == 0 && len(req.Components) == 0) {
		return nil, ErrInvalidAssetAggregate
	}
	var components []models.AssetComponent
	if len(req.Components) > 0 {
		components, err = s.validateComponents(ctx, tenantID, req.TypeID, req.Components, false)
		if err != nil {
			return nil, err
		}
	}
	name := strings.TrimSpace(req.Name)
	if req.Version <= 0 || name == "" {
		return nil, ErrInvalidAssetAggregate
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		updatedBy := int64(userID)
		result := tx.Model(&models.Asset{}).
			Where("id = ? AND tenant_id = ? AND version = ? AND status IN ('draft','offline')", id, tenantID, req.Version).
			Updates(map[string]any{
				"name": name, "description": strings.TrimSpace(req.Description), "type_id": req.TypeID,
				"category_id": req.CategoryID, "tags": models.JSONBArray(req.Tags), "updated_by": updatedBy,
				"version": gorm.Expr("version + 1"),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			var current models.Asset
			if err := tx.Select("id", "status", "version").Where("id = ? AND tenant_id = ?", id, tenantID).First(&current).Error; err != nil {
				return err
			}
			if current.Status != "draft" && current.Status != "offline" {
				return ErrAssetNotEditable
			}
			return ErrAssetVersionConflict
		}
		if err := tx.Where("tenant_id = ? AND asset_id = ?", tenantID, id).Delete(&models.AssetComponent{}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&models.AssetOffering{}) {
			if err := tx.Where("tenant_id = ? AND asset_id = ?", tenantID, id).Delete(&models.AssetOffering{}).Error; err != nil {
				return err
			}
		}
		for index := range components {
			components[index].TenantID = int64(tenantID)
			components[index].AssetID = id
		}
		if len(components) > 0 {
			if err := tx.Create(&components).Error; err != nil {
				return err
			}
		}
		for index := range offerings {
			offerings[index].TenantID = int64(tenantID)
			offerings[index].AssetID = id
		}
		if len(offerings) > 0 {
			return tx.Create(&offerings).Error
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Get(tenantID, id)
}

// Delete 删除草稿或已下架资产；已发布资产必须先下架。
func (s *AssetService) Delete(tenantID uint, id int64) error {
	var asset models.Asset
	if err := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&asset).Error; err != nil {
		return err
	}
	if asset.Status != "draft" && asset.Status != "offline" {
		return fmt.Errorf("只有草稿或已下架状态的资产可以删除")
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("asset_id = ?", id).Delete(&models.AssetExtField{}).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND asset_id = ?", tenantID, id).Delete(&models.AssetComponent{}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&models.AssetOffering{}) {
			if err := tx.Where("tenant_id = ? AND asset_id = ?", tenantID, id).Delete(&models.AssetOffering{}).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&asset).Error
	}); err != nil {
		return err
	}
	go s.indexer.DeleteAsset(id)
	return nil
}

// Publish 上架（draft/offline → published）
func (s *AssetService) Publish(ctx context.Context, tenantID uint, id int64) error {
	var asset models.Asset
	if err := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&asset).Error; err != nil {
		return err
	}
	if asset.Status != "draft" && asset.Status != "offline" {
		return fmt.Errorf("只有草稿或已下架的资产可以上架")
	}
	return s.publishValidated(ctx, tenantID, []models.Asset{asset})
}

// Offline 下架（published → offline）
func (s *AssetService) Offline(tenantID uint, id int64) error {
	var asset models.Asset
	if err := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&asset).Error; err != nil {
		return err
	}
	if asset.Status != "published" {
		return fmt.Errorf("只有已上架的资产可以下架")
	}
	result := s.db.Model(&models.Asset{}).
		Where("id = ? AND tenant_id = ? AND status = 'published'", id, tenantID).
		Update("status", "offline")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("只有已上架的资产可以下架")
	}
	// 异步更新索引状态（文档保留，仅改 status）
	go s.indexer.UpdateStatus(id, "offline")
	return nil
}

// BatchPublish 批量上架
func (s *AssetService) BatchPublish(ctx context.Context, tenantID uint, ids []int64) (int, error) {
	if !validUniqueAssetIDs(ids) {
		return 0, ErrInvalidAssetAggregate
	}
	var candidates []models.Asset
	if err := s.db.Where("id IN ? AND tenant_id = ? AND status IN ('draft','offline')", ids, tenantID).Find(&candidates).Error; err != nil {
		return 0, err
	}
	if len(candidates) != len(ids) {
		return 0, ErrInvalidAssetAggregate
	}
	if err := s.publishValidated(ctx, tenantID, candidates); err != nil {
		return 0, err
	}
	return len(candidates), nil
}

func (s *AssetService) publishValidated(ctx context.Context, tenantID uint, candidates []models.Asset) error {
	ids := make([]int64, len(candidates))
	for i := range candidates {
		ids[i] = candidates[i].ID
	}
	components, err := s.loadComponentInputs(tenantID, ids)
	if err != nil {
		return err
	}
	offerings, err := s.loadOfferings(tenantID, ids)
	if err != nil {
		return err
	}
	snapshots := make([][]any, 0, len(candidates))
	for _, asset := range candidates {
		if len(offerings[asset.ID]) > 0 {
			if _, err := validateOfferingInputs(offerings[asset.ID]); err != nil {
				return err
			}
		} else {
			if _, err := s.validateComponents(ctx, tenantID, asset.TypeID, components[asset.ID], true); err != nil {
				return err
			}
		}
		snapshots = append(snapshots, []any{asset.ID, asset.Version, asset.Status})
	}
	// Catalog 校验不持有数据库锁。仅发布本次校验的版本，任一资产变更则整批回滚。
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.Asset{}).
			Where("tenant_id = ? AND (id, version, status) IN ?", tenantID, snapshots).
			Updates(map[string]any{"status": "published", "published_at": time.Now()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(candidates)) {
			return ErrAssetVersionConflict
		}
		return nil
	}); err != nil {
		return err
	}
	if !s.indexer.Enabled() {
		return nil
	}
	// 异步批量写入索引：查询实际更新的资产
	go func() {
		var assets []models.Asset
		if err := s.db.Where("id IN ? AND tenant_id = ?", ids, tenantID).Find(&assets).Error; err != nil {
			log.Printf("⚠️  批量上架索引同步：查询资产失败: %v", err)
			return
		}
		docs := make([]search.AssetIndexDoc, 0, len(assets))
		for i := range assets {
			if doc := s.toIndexDoc(&assets[i]); doc != nil {
				docs = append(docs, *doc)
			}
		}
		s.indexer.UpsertAssets(docs)
	}()
	return nil
}

func validUniqueAssetIDs(ids []int64) bool {
	if len(ids) == 0 {
		return false
	}
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return false
		}
		if _, exists := seen[id]; exists {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

// BatchOffline 批量下架
func (s *AssetService) BatchOffline(tenantID uint, ids []int64) (int, error) {
	// 只同步本次实际下架的 ID。锁定候选直到更新提交，避免把请求中的其他租户或未上架资产写入索引。
	var changed []int64
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Asset{}).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND status = 'published' AND id IN ?", tenantID, ids).
			Order("id").Pluck("id", &changed).Error; err != nil || len(changed) == 0 {
			return err
		}
		result := tx.Model(&models.Asset{}).
			Where("tenant_id = ? AND status = 'published' AND id IN ?", tenantID, changed).
			Update("status", "offline")
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(changed)) {
			return ErrAssetVersionConflict
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(changed) > 0 && s.indexer.Enabled() {
		go s.indexer.UpdateStatusBatch(changed, "offline")
	}
	return len(changed), nil
}

// toIndexDoc 将 Asset 模型转换为已上架资产的检索文档
// 注意：会查询数据库获取类型名和资产分类名，适合在 goroutine 中调用
func (s *AssetService) toIndexDoc(asset *models.Asset) *search.AssetIndexDoc {
	doc := &search.AssetIndexDoc{
		ID:          asset.ID,
		TenantID:    asset.TenantID,
		Name:        asset.Name,
		Description: asset.Description,
		Tags:        []string(asset.Tags),
		Status:      asset.Status,
		PublishedAt: search.IndexPublishedAt(asset.PublishedAt),
	}

	td, category := s.displayReferences(asset)
	if td != nil {
		doc.TypeCode = td.Code
		doc.TypeName = td.Name
	}
	if category != nil {
		doc.CategoryID = asset.CategoryID
		doc.CategoryName = category.Name
	}
	return doc
}

// RebuildPublishedIndex rebuilds the optional search projection from published assets.
func (s *AssetService) RebuildPublishedIndex() error {
	if s.indexer == nil || !s.indexer.Enabled() {
		return nil
	}
	var assets []models.Asset
	if err := s.db.Where("status = ?", "published").Order("id ASC").Find(&assets).Error; err != nil {
		return err
	}
	docs := make([]search.AssetIndexDoc, 0, len(assets))
	for idx := range assets {
		docs = append(docs, *s.toIndexDoc(&assets[idx]))
	}
	return s.indexer.ReplaceAssets(docs)
}

// BatchCategory 批量归类（categoryID 为 nil 时清除分类）
func (s *AssetService) BatchCategory(tenantID uint, ids []int64, categoryID *int64) (int, error) {
	if !validUniqueAssetIDs(ids) {
		return 0, ErrInvalidAssetAggregate
	}
	if categoryID != nil {
		var categoryCount int64
		if err := s.db.Model(&models.AssetCategory{}).
			Where("id = ? AND tenant_id = ?", *categoryID, tenantID).
			Count(&categoryCount).Error; err != nil {
			return 0, err
		}
		if categoryCount != 1 {
			return 0, ErrInvalidAssetAggregate
		}
	}
	result := s.db.Model(&models.Asset{}).
		Where("id IN ? AND tenant_id = ?", ids, tenantID).
		Update("category_id", categoryID)
	if result.Error != nil {
		return 0, result.Error
	}
	if s.indexer != nil && s.indexer.Enabled() && result.RowsAffected > 0 {
		var published []models.Asset
		if err := s.db.Where("id IN ? AND tenant_id = ? AND status = ?", ids, tenantID, "published").Find(&published).Error; err != nil {
			log.Printf("⚠️  批量归类已完成，但查询待刷新资产搜索投影失败: %v", err)
			return int(result.RowsAffected), nil
		}
		docs := make([]search.AssetIndexDoc, 0, len(published))
		for idx := range published {
			docs = append(docs, *s.toIndexDoc(&published[idx]))
		}
		s.indexer.UpsertAssets(docs)
	}
	return int(result.RowsAffected), nil
}

func (s *AssetService) validateComponents(ctx context.Context, tenantID uint, typeID int64, inputs []AssetComponentInput, publish bool) ([]models.AssetComponent, error) {
	if err := validateComponentShape(inputs); err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(inputs))
	components := make([]models.AssetComponent, 0, len(inputs))
	for _, input := range inputs {
		id, err := uuid.Parse(input.CatalogEntryID)
		if err != nil || id == uuid.Nil || id.String() != input.CatalogEntryID {
			return nil, ErrInvalidAssetAggregate
		}
		ids = append(ids, id)
		components = append(components, models.AssetComponent{CatalogEntryID: id, Role: input.Role, SortOrder: input.SortOrder})
	}
	resolutions, err := s.resolveCatalogReferences(ctx, tenantID, ids, publish)
	if err != nil {
		return nil, err
	}
	if err := s.validateTypeComposition(typeID, inputs, resolutions); err != nil {
		return nil, err
	}
	return components, nil
}

func validateOfferingInputs(inputs []AssetOfferingInput) ([]models.AssetOffering, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	if len(inputs) != 1 {
		return nil, ErrInvalidAssetAggregate
	}
	input := inputs[0]
	offeringKey := strings.TrimSpace(input.OfferingKey)
	resourceType := strings.TrimSpace(input.ResourceType)
	if (offeringKey != "query" || resourceType != "query_service") && (offeringKey != "tile" || resourceType != "tile_service") {
		return nil, ErrInvalidAssetAggregate
	}
	if strings.TrimSpace(input.ProviderModule) != "service" || strings.TrimSpace(input.ResourceVersion) == "" || strings.TrimSpace(input.ContractFingerprint) == "" {
		return nil, ErrInvalidAssetAggregate
	}
	resourceID := strings.TrimSpace(input.ResourceIdentity)
	parsed, err := strconv.ParseUint(resourceID, 10, 64)
	if err != nil || parsed == 0 || strconv.FormatUint(parsed, 10) != resourceID {
		return nil, ErrInvalidAssetAggregate
	}
	return []models.AssetOffering{{
		OfferingKey: offeringKey, ProviderModule: "service", ResourceType: resourceType,
		ResourceIdentity: resourceID, ResourceVersion: strings.TrimSpace(input.ResourceVersion),
		ContractFingerprint: strings.TrimSpace(input.ContractFingerprint), Status: "active",
	}}, nil
}

func (s *AssetService) resolveCatalogReferences(ctx context.Context, tenantID uint, ids []uuid.UUID, publish bool) ([]commonClient.CatalogReferenceResolution, error) {
	if s.catalog == nil {
		return nil, ErrCatalogUnavailable
	}
	resolutions, err := s.catalog.WithTenantID(tenantID).ResolveReferences(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCatalogUnavailable, err)
	}
	for _, resolution := range resolutions {
		if !resolution.Found || !resolution.Selectable {
			return nil, ErrCatalogReferenceNotSelectable
		}
		if publish && !resolution.Publishable {
			return nil, ErrCatalogReferenceNotPublishable
		}
	}
	return resolutions, nil
}

func (s *AssetService) validateTypeComposition(typeID int64, inputs []AssetComponentInput, resolutions []commonClient.CatalogReferenceResolution) error {
	var typeDefinition models.TypeDefinition
	if err := s.db.Select("code").First(&typeDefinition, typeID).Error; err != nil {
		return ErrInvalidAssetAggregate
	}
	if typeDefinition.Code != "application" {
		return nil
	}
	if len(inputs) != 1 || len(resolutions) != 1 || inputs[0].Role != models.AssetComponentRolePrimary {
		return ErrInvalidAssetAggregate
	}
	resolution := resolutions[0]
	resourceID, err := uuid.Parse(resolution.SourceIdentity)
	if err != nil || resourceID == uuid.Nil || resourceID.String() != resolution.SourceIdentity ||
		resolution.EntryType != "data_application" || resolution.SourceModule != "workbench" || resolution.SourceType != "data_application" {
		return ErrInvalidAssetAggregate
	}
	return nil
}

func validateComponentShape(inputs []AssetComponentInput) error {
	if len(inputs) == 0 || len(inputs) > 200 {
		return ErrInvalidAssetAggregate
	}
	seen := make(map[string]struct{}, len(inputs))
	primaryCount := 0
	for _, input := range inputs {
		if input.SortOrder < 0 || (input.Role != models.AssetComponentRolePrimary && input.Role != models.AssetComponentRoleSupporting) {
			return ErrInvalidAssetAggregate
		}
		if _, exists := seen[input.CatalogEntryID]; exists {
			return ErrInvalidAssetAggregate
		}
		seen[input.CatalogEntryID] = struct{}{}
		if input.Role == models.AssetComponentRolePrimary {
			primaryCount++
		}
	}
	if primaryCount != 1 {
		return ErrInvalidAssetAggregate
	}
	return nil
}

func (s *AssetService) validateOwnedReferences(tenantID uint, typeID int64, categoryID *int64) error {
	if typeID <= 0 {
		return ErrInvalidAssetAggregate
	}
	var typeCount int64
	if err := s.db.Model(&models.TypeDefinition{}).
		Where("id = ? AND enabled = ? AND (tenant_id = 0 OR tenant_id = ?)", typeID, true, tenantID).
		Count(&typeCount).Error; err != nil {
		return err
	}
	if typeCount != 1 {
		return ErrInvalidAssetAggregate
	}
	if categoryID != nil {
		var categoryCount int64
		if err := s.db.Model(&models.AssetCategory{}).Where("id = ? AND tenant_id = ?", *categoryID, tenantID).Count(&categoryCount).Error; err != nil {
			return err
		}
		if categoryCount != 1 {
			return ErrInvalidAssetAggregate
		}
	}
	return nil
}

func (s *AssetService) loadComponentInputs(tenantID uint, assetIDs []int64) (map[int64][]AssetComponentInput, error) {
	var components []models.AssetComponent
	if err := s.db.Where("tenant_id = ? AND asset_id IN ?", tenantID, assetIDs).
		Order("asset_id ASC, sort_order ASC, id ASC").Find(&components).Error; err != nil {
		return nil, err
	}
	result := make(map[int64][]AssetComponentInput, len(assetIDs))
	for _, component := range components {
		result[component.AssetID] = append(result[component.AssetID], AssetComponentInput{
			CatalogEntryID: component.CatalogEntryID.String(), Role: component.Role, SortOrder: component.SortOrder,
		})
	}
	return result, nil
}

func (s *AssetService) loadOfferings(tenantID uint, assetIDs []int64) (map[int64][]AssetOfferingInput, error) {
	if !s.db.Migrator().HasTable(&models.AssetOffering{}) {
		return map[int64][]AssetOfferingInput{}, nil
	}
	var rows []models.AssetOffering
	if err := s.db.Where("tenant_id = ? AND asset_id IN ?", tenantID, assetIDs).
		Order("asset_id ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[int64][]AssetOfferingInput, len(assetIDs))
	for _, row := range rows {
		result[row.AssetID] = append(result[row.AssetID], AssetOfferingInput{
			OfferingKey: row.OfferingKey, ProviderModule: row.ProviderModule, ResourceType: row.ResourceType,
			ResourceIdentity: row.ResourceIdentity, ResourceVersion: row.ResourceVersion,
			ContractFingerprint: row.ContractFingerprint,
		})
	}
	return result, nil
}

func parseUniqueCatalogEntryIDs(inputs []AssetComponentInput) ([]uuid.UUID, error) {
	result := make([]uuid.UUID, 0, len(inputs))
	seen := make(map[string]struct{}, len(inputs))
	for _, input := range inputs {
		if _, exists := seen[input.CatalogEntryID]; exists {
			continue
		}
		id, err := uuid.Parse(input.CatalogEntryID)
		if err != nil || id == uuid.Nil || id.String() != input.CatalogEntryID {
			return nil, ErrInvalidAssetAggregate
		}
		seen[input.CatalogEntryID] = struct{}{}
		result = append(result, id)
	}
	return result, nil
}

// GetTypeFieldSchemas 获取指定类型的扩展字段定义
func (s *AssetService) GetTypeFieldSchemas(tenantID uint, typeID int64) ([]models.TypeFieldSchema, error) {
	var schemas []models.TypeFieldSchema
	visible := visibleTypes(s.db, tenantID).Select("id").Where("id = ?", typeID)
	err := s.db.Where("type_id IN (?)", visible).Order("sort_order ASC").Find(&schemas).Error
	return schemas, err
}

// TypeStat 按资产类型统计的数量
type TypeStat struct {
	TypeID   int64  `json:"type_id"`
	TypeCode string `json:"type_code"`
	TypeName string `json:"type_name"`
	Count    int64  `json:"count"`
}

// StatsResult 资产统计结果
type StatsResult struct {
	TypeStats []TypeStat `json:"type_stats"`
	Total     int64      `json:"total"`
}

// GetStats 获取当前租户已上架资产的统计数据（各类型数量 + 总计）
func (s *AssetService) GetStats(tenantID uint) (*StatsResult, error) {
	type row struct {
		TypeID   int64  `gorm:"column:type_id"`
		TypeCode string `gorm:"column:type_code"`
		TypeName string `gorm:"column:type_name"`
		Count    int64  `gorm:"column:count"`
	}
	var rows []row
	if err := s.db.Table("asset.assets a").
		Select("t.id as type_id, t.code as type_code, t.name as type_name, COUNT(*) as count").
		Joins("JOIN asset.type_definitions t ON t.id = a.type_id AND (t.tenant_id = 0 OR t.tenant_id = a.tenant_id)").
		Where("a.tenant_id = ? AND a.status = 'published'", tenantID).
		Group("t.id, t.code, t.name").
		Order("count DESC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	result := &StatsResult{TypeStats: make([]TypeStat, 0, len(rows))}
	for _, r := range rows {
		result.TypeStats = append(result.TypeStats, TypeStat{
			TypeID:   r.TypeID,
			TypeCode: r.TypeCode,
			TypeName: r.TypeName,
			Count:    r.Count,
		})
		result.Total += r.Count
	}
	return result, nil
}

// DashboardStats 运营看板统计数据
type DashboardStats struct {
	// 资产状态汇总
	AssetTotal     int64 `json:"asset_total"`
	AssetDraft     int64 `json:"asset_draft"`
	AssetPublished int64 `json:"asset_published"`
	AssetOffline   int64 `json:"asset_offline"`
	// 申请结果与当前有效授权用户汇总
	ApplicationTotal         int64 `json:"application_total"`
	ApplicationPending       int64 `json:"application_pending"`
	ApplicationApproved      int64 `json:"application_approved"`
	ApplicationRejected      int64 `json:"application_rejected"`
	EffectiveAuthorizedUsers int64 `json:"effective_authorized_users"`
	// 时间趋势（近 30 天，按天汇总）
	PublishTrend     []DailyCount `json:"publish_trend"`
	ApplicationTrend []DailyCount `json:"application_trend"`
	// 评价汇总
	RatingCount    int64   `json:"rating_count"`
	RatingAvgScore float64 `json:"rating_avg_score"`
}

// DailyCount 按天汇总的数量
type DailyCount struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

// DashboardStatsFilter 约束运营统计使用的 Asset 范围。
// TypeCode 与 AssetID 同时存在时取交集，不跨模块解析来源对象。
type DashboardStatsFilter struct {
	TypeCode string
	AssetID  int64
}

// GetDashboardStats 获取运营看板统计数据
func (s *AssetService) GetDashboardStats(tenantID uint, filter DashboardStatsFilter) (*DashboardStats, error) {
	stats := &DashboardStats{}
	if filter.AssetID > 0 {
		var assetCount int64
		if err := s.dashboardAssetScope(tenantID, filter).Count(&assetCount).Error; err != nil {
			return nil, err
		}
		if assetCount == 0 {
			return nil, gorm.ErrRecordNotFound
		}
	}

	// 1. 资产状态汇总
	type statusRow struct {
		Status string `gorm:"column:status"`
		Count  int64  `gorm:"column:count"`
	}
	var statusRows []statusRow
	if err := s.dashboardAssetScope(tenantID, filter).
		Select("scoped_asset.status, COUNT(*) as count").
		Group("scoped_asset.status").
		Scan(&statusRows).Error; err != nil {
		return nil, err
	}
	for _, r := range statusRows {
		stats.AssetTotal += r.Count
		switch r.Status {
		case "draft":
			stats.AssetDraft = r.Count
		case "published":
			stats.AssetPublished = r.Count
		case "offline":
			stats.AssetOffline = r.Count
		}
	}

	// 2. 申请结果汇总
	var applicationStatusRows []statusRow
	if err := s.db.Table("asset.applications AS application").
		Select("application.status, COUNT(*) as count").
		Where("application.tenant_id = ?", tenantID).
		Where("application.asset_id IN (?)", s.dashboardAssetIDs(tenantID, filter)).
		Group("application.status").
		Scan(&applicationStatusRows).Error; err != nil {
		return nil, err
	}
	for _, row := range applicationStatusRows {
		stats.ApplicationTotal += row.Count
		switch row.Status {
		case "pending":
			stats.ApplicationPending = row.Count
		case "approved":
			stats.ApplicationApproved = row.Count
		case "rejected":
			stats.ApplicationRejected = row.Count
		}
	}

	// 3. 当前未过期、已完成履约的授权，按用户去重。
	if err := s.db.Table("asset.authorizations AS grant_record").
		Select("COUNT(DISTINCT grant_record.user_id)").
		Where("grant_record.tenant_id = ?", tenantID).
		Where("grant_record.asset_id IN (?)", s.dashboardAssetIDs(tenantID, filter)).
		Where("grant_record.status = ?", models.AuthorizationStatusEffective).
		Where("grant_record.expires_at IS NULL OR grant_record.expires_at > ?", time.Now().UTC()).
		Scan(&stats.EffectiveAuthorizedUsers).Error; err != nil {
		return nil, err
	}

	// 4. 近 30 天上架趋势
	publishTrend, err := s.dailyTrend(
		s.db.Table("asset.assets AS trend_asset").
			Where("trend_asset.tenant_id = ? AND trend_asset.status = 'published' AND trend_asset.published_at IS NOT NULL", tenantID).
			Where("trend_asset.id IN (?)", s.dashboardAssetIDs(tenantID, filter)),
		"trend_asset.published_at",
	)
	if err != nil {
		return nil, err
	}
	stats.PublishTrend = publishTrend

	// 5. 近 30 天申请趋势
	appTrend, err := s.dailyTrend(
		s.db.Table("asset.applications AS trend_application").
			Where("trend_application.tenant_id = ?", tenantID).
			Where("trend_application.asset_id IN (?)", s.dashboardAssetIDs(tenantID, filter)),
		"trend_application.created_at",
	)
	if err != nil {
		return nil, err
	}
	stats.ApplicationTrend = appTrend

	// 6. 评价汇总
	type ratingRow struct {
		Count    int64   `gorm:"column:count"`
		AvgScore float64 `gorm:"column:avg_score"`
	}
	var rr ratingRow
	if err := s.db.Table("asset.ratings AS rating").
		Select("COUNT(*) as count, COALESCE(AVG(score), 0) as avg_score").
		Where("rating.tenant_id = ?", tenantID).
		Where("rating.asset_id IN (?)", s.dashboardAssetIDs(tenantID, filter)).
		Scan(&rr).Error; err != nil {
		return nil, err
	}
	stats.RatingCount = rr.Count
	stats.RatingAvgScore = rr.AvgScore

	return stats, nil
}

func (s *AssetService) dashboardAssetScope(tenantID uint, filter DashboardStatsFilter) *gorm.DB {
	query := s.db.Table("asset.assets AS scoped_asset").
		Joins("JOIN asset.type_definitions AS scoped_type ON scoped_type.id = scoped_asset.type_id AND (scoped_type.tenant_id = 0 OR scoped_type.tenant_id = scoped_asset.tenant_id)").
		Where("scoped_asset.tenant_id = ?", tenantID)
	if filter.TypeCode != "" {
		query = query.Where("scoped_type.code = ?", filter.TypeCode)
	}
	if filter.AssetID > 0 {
		query = query.Where("scoped_asset.id = ?", filter.AssetID)
	}
	return query
}

func (s *AssetService) dashboardAssetIDs(tenantID uint, filter DashboardStatsFilter) *gorm.DB {
	return s.dashboardAssetScope(tenantID, filter).Select("scoped_asset.id")
}

// dailyTrend 获取指定查询近 30 天每天的数据量。
func (s *AssetService) dailyTrend(query *gorm.DB, dateCol string) ([]DailyCount, error) {
	type row struct {
		Date  string `gorm:"column:date"`
		Count int64  `gorm:"column:count"`
	}
	dateExpression := fmt.Sprintf("TO_CHAR(DATE_TRUNC('day', %s), 'YYYY-MM-DD')", dateCol)
	if s.db.Dialector.Name() == "mysql" {
		dateExpression = fmt.Sprintf("DATE_FORMAT(%s, '%%Y-%%m-%%d')", dateCol)
	} else if s.db.Dialector.Name() == "sqlite" {
		dateExpression = fmt.Sprintf("strftime('%%Y-%%m-%%d', %s)", dateCol)
	}
	var rows []row
	if err := query.
		Select(dateExpression+" AS date, COUNT(*) AS count").
		Where(fmt.Sprintf("%s >= ?", dateCol), time.Now().UTC().Add(-30*24*time.Hour)).
		Group("date").
		Order("date ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	counts := make([]DailyCount, 0, len(rows))
	for _, r := range rows {
		counts = append(counts, DailyCount{Date: r.Date, Count: r.Count})
	}
	return counts, nil
}

package service

import (
	"errors"

	"github.com/addp/asset/internal/models"
	"gorm.io/gorm"
)

type TypeService struct {
	db *gorm.DB
}

func NewTypeService(db *gorm.DB) *TypeService {
	return &TypeService{db: db}
}

func visibleTypes(db *gorm.DB, tenantID uint) *gorm.DB {
	return db.Model(&models.TypeDefinition{}).Where("(tenant_id = ? OR tenant_id = 0)", tenantID)
}

// ListTypes 返回指定租户可见的资产类型（全局类型 + 租户自定义类型，含禁用）
func (s *TypeService) ListTypes(tenantID uint) ([]models.TypeDefinition, error) {
	var types []models.TypeDefinition
	err := visibleTypes(s.db, tenantID).
		Order("sort_order ASC, id ASC").
		Find(&types).Error
	return types, err
}

// GetType 根据租户和 ID 获取类型定义。全局内置类型对所有租户可见，租户自定义类型只对所属租户可见。
func (s *TypeService) GetType(tenantID uint, id int64) (*models.TypeDefinition, error) {
	var t models.TypeDefinition
	if err := visibleTypes(s.db, tenantID).Where("id = ?", id).First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// SeedBuiltinTypes 初始化内置资产类型（幂等，重复执行安全）
// 若记录已存在则更新当前内置展示定义。
func (s *TypeService) SeedBuiltinTypes() error {
	// 迁移：将旧 code=model 重命名为 algo_model
	if err := s.db.Model(&models.TypeDefinition{}).
		Where("code = ? AND tenant_id = 0", "model").
		Updates(map[string]interface{}{"code": "algo_model", "name": "算法模型"}).Error; err != nil {
		return err
	}
	builtinTypes := []models.TypeDefinition{
		{
			TenantID:    0,
			Name:        "数据集",
			Code:        "dataset",
			Description: "数据库表、文件、空间数据等",
			Enabled:     true,
			SortOrder:   1,
		},
		{
			TenantID:    0,
			Name:        "数据服务",
			Code:        "service",
			Description: "REST API 服务、OGC 服务",
			Enabled:     true,
			SortOrder:   2,
		},
		{
			TenantID:    0,
			Name:        "指标",
			Code:        "metric",
			Description: "业务 KPI、统计指标定义",
			Enabled:     true,
			SortOrder:   3,
		},
		{
			TenantID:    0,
			Name:        "报表/看板",
			Code:        "report",
			Description: "BI 报表、分析看板（手动录入，暂不支持）",
			Enabled:     false,
			SortOrder:   4,
		},
		{
			TenantID:    0,
			Name:        "算法模型",
			Code:        "algo_model",
			Description: "工作流、Notebook、训练模型",
			Enabled:     true,
			SortOrder:   5,
		},
		{
			TenantID:    0,
			Name:        "数据应用",
			Code:        "application",
			Description: "由企业资源目录中的 Workbench 数据应用发布形成",
			Enabled:     true,
			SortOrder:   6,
		},
	}

	for _, t := range builtinTypes {
		var existing models.TypeDefinition
		err := s.db.Where("code = ? AND tenant_id = 0", t.Code).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := s.db.Create(&t).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if existing.Name != t.Name || existing.Description != t.Description || existing.Enabled != t.Enabled {
			// 更新发布期内置展示定义，确保与代码一致。
			if err := s.db.Model(&existing).Updates(map[string]interface{}{
				"name":        t.Name,
				"description": t.Description,
				"enabled":     t.Enabled,
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

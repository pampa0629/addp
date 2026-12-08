package repository

import (
	"context"
	"database/sql"

	"gorm.io/gorm"
)

type FormatReleaseSummary struct {
	PluginID       string `json:"plugin_id"`
	FormatID       string `json:"format_id"`
	ReleaseVersion string `json:"release_version"`
	ManifestDigest string `json:"manifest_digest"`
	Approved       bool   `json:"approved"`
}

type TenantFormatChoice struct {
	PluginID       string `json:"plugin_id"`
	FormatID       string `json:"format_id"`
	ReleaseVersion string `json:"release_version"`
	EngineID       uint   `json:"engine_id"`
	EngineName     string `json:"engine_name"`
	Selected       bool   `json:"selected"`
	Available      bool   `json:"available"`
}

type tenantFormatChoiceRow struct {
	TenantFormatChoice
	ManifestDigest string
	Capabilities   string
}

func ListFormatReleases(ctx context.Context, db *gorm.DB, page, size int) ([]FormatReleaseSummary, int64, error) {
	rows := make([]FormatReleaseSummary, 0)
	var total int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Table("format_plugin_releases")
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Order("format_id, plugin_id, release_version").
			Offset((page - 1) * size).Limit(size).Find(&rows).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return rows, total, err
}

// Include unavailable selections so the current tenant can still disable them.
// The availability test uses the same deployment and host evidence as enable.
func ListTenantFormatChoices(ctx context.Context, db *gorm.DB, tenant uint, page, size int) ([]TenantFormatChoice, int64, error) {
	const exactChoice = "a.engine_id = d.engine_id AND a.format_id = d.format_id AND a.plugin_id = d.plugin_id"
	var rows []tenantFormatChoiceRow
	var total int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		activeChoice := tx.Table("format_plugin_activations AS a").Select("1").
			Where("a.tenant_id = ?", tenant).Where(exactChoice)
		candidates := availableFormatDeployments(tx).
			Where("NOT EXISTS (?)", activeChoice).
			Select("d.format_id, d.plugin_id, d.engine_id, e.name AS engine_name, d.release_version, r.manifest_digest, e.capabilities, FALSE AS selected, TRUE AS available")

		activeDeployment := availableFormatDeployments(tx).Select("1").Where(exactChoice)
		selections := tx.Table("format_plugin_activations AS a").
			Joins("LEFT JOIN engines AS host ON host.id = a.engine_id AND host.tenant_id IS NULL AND host.is_builtin = ?", true).
			Joins("LEFT JOIN format_plugin_deployments AS current_binding ON current_binding.engine_id = a.engine_id AND current_binding.format_id = a.format_id AND current_binding.plugin_id = a.plugin_id").
			Joins("LEFT JOIN format_plugin_releases AS registered ON registered.plugin_id = current_binding.plugin_id AND registered.release_version = current_binding.release_version AND registered.format_id = current_binding.format_id").
			Where("a.tenant_id = ?", tenant).
			Select("a.format_id, a.plugin_id, a.engine_id, COALESCE(host.name, '') AS engine_name, COALESCE(current_binding.release_version, '') AS release_version, COALESCE(registered.manifest_digest, '') AS manifest_digest, host.capabilities, TRUE AS selected, EXISTS (?) AS available", activeDeployment)
		query := tx.Table("(? UNION ALL ?) AS format_choices", candidates, selections)
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Order("format_id, selected DESC, plugin_id, engine_id").
			Offset((page - 1) * size).Limit(size).Find(&rows).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	choices := make([]TenantFormatChoice, 0, len(rows))
	for _, row := range rows {
		row.Available = row.Available && reportsFormatRelease(row.Capabilities, row.PluginID, row.ReleaseVersion, row.ManifestDigest)
		choices = append(choices, row.TenantFormatChoice)
	}
	return choices, total, nil
}

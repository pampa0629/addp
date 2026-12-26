package repository

import (
	"context"
	"database/sql"
	"strings"

	"github.com/addp/common/format"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
)

type FormatReleaseSummary struct {
	PluginID       string   `json:"plugin_id"`
	FormatID       string   `json:"format_id"`
	ReleaseVersion string   `json:"release_version"`
	ManifestDigest string   `json:"manifest_digest"`
	Approved       bool     `json:"approved"`
	Extensions     []string `json:"extensions"`
}

type TenantFormatChoice struct {
	PluginID       string   `json:"plugin_id"`
	FormatID       string   `json:"format_id"`
	ReleaseVersion string   `json:"release_version"`
	EngineID       uint     `json:"engine_id"`
	EngineName     string   `json:"engine_name"`
	Selected       bool     `json:"selected"`
	Available      bool     `json:"available"`
	Extensions     []string `json:"extensions"`
}

// FormatPluginHost is the safe host projection used by platform approval.
// Connection details and capability declarations stay server-side.
type FormatPluginHost struct {
	ID               uint   `json:"id"`
	Name             string `json:"name"`
	ConnectionStatus string `json:"connection_status"`
}

type tenantFormatChoiceRow struct {
	TenantFormatChoice
	ManifestDigest string
	Capabilities   string
	Declaration    string
}

type formatReleaseRow struct {
	PluginID       string
	FormatID       string
	ReleaseVersion string
	ManifestDigest string
	Approved       bool
	Declaration    string
}

func formatSearchPattern(search string) string {
	search = strings.ToLower(strings.TrimSpace(search))
	if search == "" {
		return ""
	}
	// Escape LIKE metacharacters so a search term remains a literal substring.
	search = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search)
	return "%" + search + "%"
}

// ListFormatPluginHosts returns active built-in geopython runtimes that can
// be used as the deployment evidence source for a format release.
func ListFormatPluginHosts(ctx context.Context, db *gorm.DB) ([]FormatPluginHost, error) {
	hosts := make([]FormatPluginHost, 0)
	err := db.WithContext(ctx).Table("engines").
		Select("id, name, connection_status").
		Where("tenant_id IS NULL AND is_builtin = ? AND lifecycle_state = ? AND engine_type = ? AND runtime_registrar = ?",
			true, models.EngineLifecycleActive, "geopython_workflow", "addp-geopython").
		Order("name, id").Find(&hosts).Error
	return hosts, err
}

func ListFormatReleases(ctx context.Context, db *gorm.DB, page, size int, search string) ([]FormatReleaseSummary, int64, error) {
	rows := make([]formatReleaseRow, 0)
	var total int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Table("format_plugin_releases")
		if pattern := formatSearchPattern(search); pattern != "" {
			query = query.Where("(LOWER(format_id) LIKE ? ESCAPE '\\' OR LOWER(plugin_id) LIKE ? ESCAPE '\\' OR LOWER(release_version) LIKE ? ESCAPE '\\')", pattern, pattern, pattern)
		}
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Select("plugin_id, format_id, release_version, manifest_digest, approved, declaration").
			Order("format_id, plugin_id, release_version").
			Offset((page - 1) * size).Limit(size).Find(&rows).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	result := make([]FormatReleaseSummary, 0, len(rows))
	for _, row := range rows {
		extensions, err := externalReleaseExtensions(row.Declaration)
		if err != nil {
			return nil, 0, err
		}
		result = append(result, FormatReleaseSummary{
			PluginID: row.PluginID, FormatID: row.FormatID, ReleaseVersion: row.ReleaseVersion,
			ManifestDigest: row.ManifestDigest, Approved: row.Approved, Extensions: extensions,
		})
	}
	return result, total, nil
}

func externalReleaseExtensions(declaration string) ([]string, error) {
	if declaration == "" {
		return []string{}, nil
	}
	release, err := format.ParseExternalTableRelease(strings.NewReader(declaration))
	if err != nil {
		return nil, err
	}
	return append([]string(nil), release.Descriptor.Identification.Extensions...), nil
}

// Include unavailable selections so the current tenant can still disable them.
// The availability test uses the same deployment and host evidence as enable.
func ListTenantFormatChoices(ctx context.Context, db *gorm.DB, tenant uint, page, size int, search string) ([]TenantFormatChoice, int64, error) {
	const exactChoice = "a.engine_id = d.engine_id AND a.format_id = d.format_id AND a.plugin_id = d.plugin_id"
	var rows []tenantFormatChoiceRow
	var total int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		activeChoice := tx.Table("format_plugin_activations AS a").Select("1").
			Where("a.tenant_id = ?", tenant).Where(exactChoice)
		candidates := availableFormatDeployments(tx).
			Where("NOT EXISTS (?)", activeChoice).
			Select("d.format_id, d.plugin_id, d.engine_id, e.name AS engine_name, d.release_version, r.manifest_digest, r.declaration, e.capabilities, FALSE AS selected, TRUE AS available")

		activeDeployment := availableFormatDeployments(tx).Select("1").Where(exactChoice)
		selections := tx.Table("format_plugin_activations AS a").
			Joins("LEFT JOIN engines AS host ON host.id = a.engine_id AND host.tenant_id IS NULL AND host.is_builtin = ?", true).
			Joins("LEFT JOIN format_plugin_deployments AS current_binding ON current_binding.engine_id = a.engine_id AND current_binding.format_id = a.format_id AND current_binding.plugin_id = a.plugin_id").
			Joins("LEFT JOIN format_plugin_releases AS registered ON registered.plugin_id = current_binding.plugin_id AND registered.release_version = current_binding.release_version AND registered.format_id = current_binding.format_id").
			Where("a.tenant_id = ?", tenant).
			Select("a.format_id, a.plugin_id, a.engine_id, COALESCE(host.name, '') AS engine_name, COALESCE(current_binding.release_version, '') AS release_version, COALESCE(registered.manifest_digest, '') AS manifest_digest, COALESCE(registered.declaration, '') AS declaration, host.capabilities, TRUE AS selected, EXISTS (?) AS available", activeDeployment)
		query := tx.Table("(? UNION ALL ?) AS format_choices", candidates, selections)
		if pattern := formatSearchPattern(search); pattern != "" {
			query = query.Where("(LOWER(format_id) LIKE ? ESCAPE '\\' OR LOWER(plugin_id) LIKE ? ESCAPE '\\' OR LOWER(release_version) LIKE ? ESCAPE '\\' OR LOWER(engine_name) LIKE ? ESCAPE '\\')", pattern, pattern, pattern, pattern)
		}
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
		extensions, err := externalReleaseExtensions(row.Declaration)
		if err != nil {
			return nil, 0, err
		}
		row.Extensions = extensions
		choices = append(choices, row.TenantFormatChoice)
	}
	return choices, total, nil
}

package repository

import (
	"context"
	"encoding/json"
	"regexp"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/format"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// FormatPluginBinding is the System management decision. The caller must also
// match the host's actual release and authorize the source before sending bytes.
type FormatPluginBinding struct {
	EngineID       uint
	PluginID       string
	ReleaseVersion string
	FormatID       string
	ManifestDigest string
	Declaration    string
}

type formatPluginRelease struct {
	PluginID       string
	ReleaseVersion string
	FormatID       string
	ManifestDigest string
	Declaration    string
	Approved       bool
}

// The controlled host includes its loaded releases in its normal Engine registration.
type hostRelease struct {
	PluginID string `json:"plugin_id"`
	Version  string `json:"version"`
	Digest   string `json:"manifest_digest"`
	Protocol string `json:"protocol"`
}

func reportsFormatRelease(caps string, plugin, version, digest string) bool {
	var c struct {
		Extensions struct {
			Formats []hostRelease `json:"format_plugins"`
		} `json:"extensions"`
	}
	if json.Unmarshal([]byte(caps), &c) != nil {
		return false
	}
	matched := false
	for _, release := range c.Extensions.Formats {
		if release.PluginID != plugin {
			continue
		}
		if matched || release.Version != version || release.Digest != digest || release.Protocol != format.ExternalTableProtocol {
			return false
		}
		matched = true
	}
	return matched
}

var ociManifestDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ApproveFormatDeployment records an operator-verified deployment. A release
// cannot be republished with a different artifact or declaration.
func ApproveFormatDeployment(tx *gorm.DB, engineID uint, manifest format.ExternalTableRelease, digest string) error {
	if !ociManifestDigest.MatchString(digest) {
		return commonapi.ErrBadRequest
	}
	var engine models.Engine
	if err := tx.Select("id", "engine_type", "runtime_registrar", "capabilities").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND is_builtin = ? AND tenant_id IS NULL AND lifecycle_state = ?", engineID, true, models.EngineLifecycleActive).
		First(&engine).Error; err != nil {
		return err
	}

	d := manifest.Descriptor
	if _, exists := format.GetFormatDescriptor(d.Format); exists && !format.AllowsExternalTableRuntimeOverride(d.Format) {
		return commonapi.ErrConflict
	}
	if engine.EngineType != "geopython_workflow" || engine.RuntimeRegistrar != "addp-geopython" || engine.Capabilities == nil || !reportsFormatRelease(string(*engine.Capabilities), d.ID, d.Version, digest) {
		return commonapi.ErrConflict
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	candidate := formatPluginRelease{d.ID, d.Version, string(d.Format), digest, string(body), true}
	releases := tx.Table("format_plugin_releases")
	if err = releases.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
		return err
	}
	var stored formatPluginRelease
	if err = tx.Table("format_plugin_releases").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("plugin_id = ? AND release_version = ?", d.ID, d.Version).Take(&stored).Error; err != nil {
		return err
	}
	if stored.ManifestDigest != digest || stored.Declaration != candidate.Declaration {
		return commonapi.ErrConflict
	}
	if !stored.Approved {
		if err = tx.Table("format_plugin_releases").Where("plugin_id = ? AND release_version = ?", d.ID, d.Version).Update("approved", true).Error; err != nil {
			return err
		}
	}
	return tx.Table("format_plugin_deployments").Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "engine_id"}, {Name: "format_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"plugin_id", "release_version", "registrar"}),
	}).Create(map[string]any{"engine_id": engineID, "format_id": d.Format, "plugin_id": d.ID, "release_version": d.Version, "registrar": engine.RuntimeRegistrar}).Error
}

func WithdrawFormatRelease(tx *gorm.DB, plugin, version string) error {
	result := tx.Table("format_plugin_releases").Where("plugin_id = ? AND release_version = ?", plugin, version).Update("approved", false)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func availableFormatDeployments(db *gorm.DB) *gorm.DB {
	return allFormatDeployments(db).
		Where("e.lifecycle_state = ? AND e.connection_status = ?", models.EngineLifecycleActive, models.EngineConnectionOnline)
}

func allFormatDeployments(db *gorm.DB) *gorm.DB {
	return db.Table("format_plugin_deployments AS d").
		Joins("JOIN engines AS e ON e.id = d.engine_id").
		Joins("JOIN format_plugin_releases AS r ON r.plugin_id = d.plugin_id AND r.release_version = d.release_version AND r.format_id = d.format_id").
		Where("e.tenant_id IS NULL AND e.is_builtin = ? AND e.engine_type = ? AND r.approved = ? AND e.runtime_registrar = d.registrar",
			true, "geopython_workflow", true)
}

// EnableFormatPlugin selects only an available, approved deployment. The
// choice follows new releases of the same plugin on the same instance.
func EnableFormatPlugin(tx *gorm.DB, tenant, engine uint, formatID, plugin string) error {
	if tenant == 0 {
		return commonapi.ErrBadRequest
	}
	_, err := readFormatBinding(availableFormatDeployments(tx).Where("d.engine_id = ? AND d.format_id = ? AND d.plugin_id = ?", engine, formatID, plugin))
	if err != nil {
		return err
	}
	return tx.Table("format_plugin_activations").Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "format_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"engine_id", "plugin_id"}),
	}).Create(map[string]any{"tenant_id": tenant, "format_id": formatID, "engine_id": engine, "plugin_id": plugin}).Error
}

func DisableFormatPlugin(tx *gorm.DB, tenant uint, formatID string) error {
	return tx.Exec("DELETE FROM format_plugin_activations WHERE tenant_id = ? AND format_id = ?", tenant, formatID).Error
}

// DisableTenantFormatEngine clears this tenant's selections on the instance,
// including when it is offline or its current release was withdrawn.
func DisableTenantFormatEngine(tx *gorm.DB, tenant, engine uint) error {
	return tx.Exec("DELETE FROM format_plugin_activations WHERE tenant_id = ? AND engine_id = ?", tenant, engine).Error
}

func EnabledFormatPlugin(ctx context.Context, db *gorm.DB, tenant uint, formatID string) (*FormatPluginBinding, error) {
	return readFormatBinding(tenantFormatDeployments(db.WithContext(ctx), tenant).Where("a.format_id = ?", formatID))
}

func tenantFormatDeployments(db *gorm.DB, tenant uint) *gorm.DB {
	return availableFormatDeployments(db).
		Joins("JOIN format_plugin_activations AS a ON a.engine_id = d.engine_id AND a.format_id = d.format_id AND a.plugin_id = d.plugin_id").
		Where("a.tenant_id = ?", tenant)
}

type formatBindingRow struct {
	FormatPluginBinding
	Capabilities string
}

const bindingColumns = "d.engine_id, d.plugin_id, d.format_id, d.release_version, r.manifest_digest, r.declaration, e.capabilities"

// FormatCandidates supplies externally installed readers for initial metadata discovery.
func FormatCandidates(ctx context.Context, db *gorm.DB, tenant uint, extension string) ([]FormatPluginBinding, error) {
	var rows []formatBindingRow
	err := tenantFormatDeployments(db.WithContext(ctx), tenant).Select(bindingColumns).Order("d.format_id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	result := []FormatPluginBinding{}
	for _, row := range rows {
		if !reportsFormatRelease(row.Capabilities, row.PluginID, row.ReleaseVersion, row.ManifestDigest) {
			continue
		}
		var declaration format.ExternalTableRelease
		if err = json.Unmarshal([]byte(row.Declaration), &declaration); err != nil {
			return nil, err
		}
		for _, candidate := range declaration.Descriptor.Identification.Extensions {
			if extension == candidate {
				result = append(result, row.FormatPluginBinding)
				break
			}
		}
	}
	return result, nil
}

func readFormatBinding(query *gorm.DB) (*FormatPluginBinding, error) {
	var result formatBindingRow
	if err := query.Select(bindingColumns).Take(&result).Error; err != nil {
		return nil, err
	}
	if !reportsFormatRelease(result.Capabilities, result.PluginID, result.ReleaseVersion, result.ManifestDigest) {
		return nil, gorm.ErrRecordNotFound
	}
	return &result.FormatPluginBinding, nil
}

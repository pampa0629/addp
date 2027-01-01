package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/format"
	"github.com/addp/common/format/external"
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

const FormatRuntimeRegistrar = "system.format_registry"

// Only platform registrations can become shared hosts. Keep the GeoPython
// operator inventory separate from independently deployed table readers.
func formatDeploymentHosts(db *gorm.DB) *gorm.DB {
	return db.Where("e.tenant_id IS NULL AND ((e.is_builtin = ? AND e.engine_type = ? AND e.runtime_registrar = ?) OR (e.is_builtin = ? AND e.engine_type = ? AND e.runtime_registrar = ?))",
		true, "geopython_workflow", "addp-geopython", false, external.RuntimeEngineType, FormatRuntimeRegistrar)
}

func validFormatHost(kind, registrar string, builtin bool) bool {
	return (builtin && kind == "geopython_workflow" && registrar == "addp-geopython") ||
		(!builtin && kind == external.RuntimeEngineType && registrar == FormatRuntimeRegistrar)
}

// ReportedFormatRelease contains only publication evidence, never runtime configuration.
type ReportedFormatRelease struct {
	PluginID string                       `json:"plugin_id"`
	Version  string                       `json:"version"`
	Digest   string                       `json:"manifest_digest"`
	Protocol string                       `json:"protocol"`
	Manifest *format.ExternalTableRelease `json:"manifest,omitempty"`
}

// Treat duplicate IDs as ambiguous even if only one entry has a usable manifest.
func reportedFormatReleases(caps string) []ReportedFormatRelease {
	var c struct {
		Extensions struct {
			Formats []struct {
				ReportedFormatRelease
				RawManifest json.RawMessage `json:"manifest"`
			} `json:"format_plugins"`
		} `json:"extensions"`
	}
	releases := []ReportedFormatRelease{}
	if json.Unmarshal([]byte(caps), &c) != nil {
		return releases
	}
	counts := make(map[string]int)
	for _, item := range c.Extensions.Formats {
		counts[item.PluginID]++
	}
	for _, item := range c.Extensions.Formats {
		r := item.ReportedFormatRelease
		if counts[r.PluginID] != 1 || r.Protocol != format.ExternalTableProtocol || !ociManifestDigest.MatchString(r.Digest) ||
			r.PluginID == "" || len(r.PluginID) > 128 || r.Version == "" || len(r.Version) > 128 || strings.TrimSpace(r.Version) != r.Version {
			continue
		}
		if item.RawManifest != nil {
			m, err := format.ParseExternalTableRelease(bytes.NewReader(item.RawManifest))
			if err != nil || m.Descriptor.ID != r.PluginID || m.Descriptor.Version != r.Version || len(m.Descriptor.Format) > 128 {
				continue
			}
			if _, exists := format.GetFormatDescriptor(m.Descriptor.Format); exists && !format.AllowsExternalTableRuntimeOverride(m.Descriptor.Format) {
				continue
			}
			r.Manifest = &m
		}
		releases = append(releases, r)
	}
	return releases
}

func reportsFormatRelease(kind, caps, plugin, version, digest, declaration string) bool {
	for _, r := range reportedFormatReleases(caps) {
		if r.PluginID == plugin && r.Version == version && r.Digest == digest {
			if r.Manifest == nil {
				return kind == "geopython_workflow"
			}
			// Approval stores the canonical encoding, independent of registration key order.
			body, err := json.Marshal(r.Manifest)
			return err == nil && string(body) == declaration
		}
	}
	return false
}

var ociManifestDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ApproveFormatDeployment records an operator-verified deployment. A release
// cannot be republished with a different artifact or declaration.
func ApproveFormatDeployment(tx *gorm.DB, engineID uint, manifest format.ExternalTableRelease, digest string) error {
	if !ociManifestDigest.MatchString(digest) {
		return commonapi.ErrBadRequest
	}
	var engine models.Engine
	if err := tx.Select("id", "engine_type", "runtime_registrar", "capabilities", "is_builtin", "connection_status").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND tenant_id IS NULL AND lifecycle_state = ?", engineID, models.EngineLifecycleActive).
		First(&engine).Error; err != nil {
		return err
	}

	d := manifest.Descriptor
	if _, exists := format.GetFormatDescriptor(d.Format); exists && !format.AllowsExternalTableRuntimeOverride(d.Format) {
		return commonapi.ErrConflict
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if !validFormatHost(engine.EngineType, engine.RuntimeRegistrar, engine.IsBuiltin) ||
		(engine.EngineType == external.RuntimeEngineType && engine.ConnectionStatus != models.EngineConnectionOnline) ||
		engine.Capabilities == nil || !reportsFormatRelease(engine.EngineType, string(*engine.Capabilities), d.ID, d.Version, digest, string(body)) {
		return commonapi.ErrConflict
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
	return formatDeploymentHosts(db.Table("format_plugin_deployments AS d")).
		Joins("JOIN engines AS e ON e.id = d.engine_id").
		Joins("JOIN format_plugin_releases AS r ON r.plugin_id = d.plugin_id AND r.release_version = d.release_version AND r.format_id = d.format_id").
		Where("r.approved = ? AND e.runtime_registrar = d.registrar", true)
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
	EngineType string
	FormatPluginBinding
	Capabilities string
}

const bindingColumns = "d.engine_id, d.plugin_id, d.format_id, d.release_version, r.manifest_digest, r.declaration, e.capabilities, e.engine_type"

// FormatCandidates supplies externally installed readers for initial metadata discovery.
func FormatCandidates(ctx context.Context, db *gorm.DB, tenant uint, extension string) ([]FormatPluginBinding, error) {
	var rows []formatBindingRow
	err := tenantFormatDeployments(db.WithContext(ctx), tenant).Select(bindingColumns).Order("d.format_id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	result := []FormatPluginBinding{}
	for _, row := range rows {
		if !reportsFormatRelease(row.EngineType, row.Capabilities, row.PluginID, row.ReleaseVersion, row.ManifestDigest, row.Declaration) {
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
	if !reportsFormatRelease(result.EngineType, result.Capabilities, result.PluginID, result.ReleaseVersion, result.ManifestDigest, result.Declaration) {
		return nil, gorm.ErrRecordNotFound
	}
	return &result.FormatPluginBinding, nil
}

// HasActiveFormatRuntime limits the endpoint projection to tenants with a live binding.
func (r *EngineRepository) HasActiveFormatRuntime(tenant, engine uint) (bool, error) {
	var rows []formatBindingRow
	if err := tenantFormatDeployments(r.db, tenant).Where("d.engine_id = ?", engine).Select(bindingColumns).Find(&rows).Error; err != nil {
		return false, err
	}
	for _, row := range rows {
		if reportsFormatRelease(row.EngineType, row.Capabilities, row.PluginID, row.ReleaseVersion, row.ManifestDigest, row.Declaration) {
			return true, nil
		}
	}
	return false, nil
}

// Independent runtimes publish complete manifests. Persist only parsed format
// evidence. Ignore no entries: an incomplete inventory cannot be marked online.
func DiscoverFormatReleases(payload []byte) ([]ReportedFormatRelease, error) {
	var response struct {
		Plugins []json.RawMessage `json:"format_plugins"`
	}
	if json.Unmarshal(payload, &response) != nil || len(response.Plugins) == 0 {
		return nil, commonapi.ErrBadRequest
	}
	releases := reportedFormatReleases(`{"extensions":` + string(payload) + "}")
	if len(releases) != len(response.Plugins) {
		return nil, commonapi.ErrBadRequest
	}
	for _, r := range releases {
		if r.Manifest == nil {
			return nil, commonapi.ErrBadRequest
		}
	}
	return releases, nil
}

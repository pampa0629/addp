package repository

import (
	"context"
	"database/sql"
	"net"
	"strconv"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/format/external"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
)

type FormatReleaseSummary struct {
	Operations        *FormatOperations   `json:"operations"`
	PluginID          string              `json:"plugin_id"`
	FormatID          string              `json:"format_id"`
	Origin            string              `json:"origin"`
	ManagementKind    string              `json:"management_kind"`
	RuntimeRequired   bool                `json:"runtime_required"`
	RegistrationScope string              `json:"registration_scope"`
	ReleaseVersion    string              `json:"release_version"`
	ManifestDigest    string              `json:"manifest_digest"`
	Approved          bool                `json:"approved"`
	Extensions        []string            `json:"extensions"`
	RuntimeHosts      []FormatRuntimeHost `json:"runtime_hosts"`
	RuntimeStatus     string              `json:"runtime_status"`
	RuntimeAvailable  bool                `json:"runtime_available"`
}

type FormatRuntimeHost struct {
	EngineID         uint   `json:"engine_id"`
	EngineName       string `json:"engine_name"`
	LifecycleState   string `json:"lifecycle_state"`
	ConnectionStatus string `json:"connection_status"`
	Status           string `json:"status"`
	Available        bool   `json:"available"`
}

type TenantFormatChoice struct {
	Operations       *FormatOperations `json:"operations" gorm:"-"`
	PluginID         string            `json:"plugin_id"`
	FormatID         string            `json:"format_id"`
	ReleaseVersion   string            `json:"release_version"`
	EngineID         uint              `json:"engine_id"`
	EngineName       string            `json:"engine_name"`
	Selected         bool              `json:"selected"`
	Available        bool              `json:"available"`
	Extensions       []string          `json:"extensions"`
	RuntimeStatus    string            `json:"runtime_status"`
	RuntimeReason    string            `json:"runtime_reason,omitempty"`
	RuntimeAvailable bool              `json:"runtime_available"`
}

// FormatPluginHost is the safe host projection used by platform approval.
// Connection details and raw capability declarations stay server-side.
type FormatPluginHost struct {
	Origin           string                  `json:"origin,omitempty" gorm:"-"`
	EngineType       string                  `json:"engine_type"`
	Releases         []ReportedFormatRelease `json:"releases" gorm:"-"`
	ID               uint                    `json:"id"`
	Name             string                  `json:"name"`
	ConnectionStatus string                  `json:"connection_status"`
}

// RuntimeFormatCapability is the read-only inventory of registered format
// capabilities. A capability is either a core built-in format or a system
// format plugin whose executable implementation requires a separately managed
// runtime. It deliberately does not represent an external release or tenant
// activation.
type RuntimeFormatCapability struct {
	Operations            FormatOperations        `json:"operations"`
	FormatID              string                  `json:"format_id"`
	Descriptor            format.FormatDescriptor `json:"descriptor"`
	Origin                string                  `json:"origin"`
	ManagementKind        string                  `json:"management_kind"`
	RuntimeRequired       bool                    `json:"runtime_required"`
	RegistrationScope     string                  `json:"registration_scope"`
	RuntimeBound          bool                    `json:"runtime_bound"`
	RuntimeCapabilities   []string                `json:"runtime_capabilities"`
	RuntimeStatus         string                  `json:"runtime_status"`
	RuntimeAvailable      bool                    `json:"runtime_available"`
	RuntimeHosts          []FormatRuntimeHost     `json:"runtime_hosts"`
	ExternalTableOverride bool                    `json:"external_table_override"`
}

// RegisteredFormatCapabilities describes the interfaces before host discovery.
func RegisteredFormatCapabilities() []RuntimeFormatCapability {
	result := make([]RuntimeFormatCapability, 0)
	for _, snapshot := range format.ListFormatCapabilitySnapshots() {
		runtimeRequired := snapshot.RuntimeBound
		capabilityStatus := "not_required"
		capabilityAvailable := true
		managementKind := "builtin"
		registrationScope := "core"
		if runtimeRequired {
			capabilityStatus = "missing"
			capabilityAvailable = false
			managementKind = "format_plugin"
			registrationScope = "system"
		}
		result = append(result, RuntimeFormatCapability{
			FormatID:              string(snapshot.Descriptor.Format),
			Operations:            registeredOperations(snapshot),
			Descriptor:            snapshot.Descriptor,
			Origin:                "system",
			ManagementKind:        managementKind,
			RuntimeRequired:       runtimeRequired,
			RegistrationScope:     registrationScope,
			RuntimeBound:          runtimeRequired,
			RuntimeCapabilities:   runtimeCapabilityNames(snapshot.Implementations),
			RuntimeStatus:         capabilityStatus,
			RuntimeAvailable:      capabilityAvailable,
			RuntimeHosts:          []FormatRuntimeHost{},
			ExternalTableOverride: format.AllowsExternalTableRuntimeOverride(snapshot.Descriptor.Format),
		})
	}
	return result
}

func runtimeCapabilityNames(snapshot format.FormatImplementationSnapshot) []string {
	result := make([]string, 0, 7)
	if snapshot.RuntimeTable {
		result = append(result, "table")
	}
	if snapshot.RuntimeFormatDetector || snapshot.RuntimeModel3D {
		result = append(result, "format_detection")
	}
	if snapshot.RuntimeContainerInfo {
		result = append(result, "container_info")
	}
	if snapshot.RuntimeContainerSlice {
		result = append(result, "container_slice")
	}
	if snapshot.RuntimeModel3D {
		result = append(result, "model_3d_info")
	}
	if snapshot.RuntimeMediaInfo {
		result = append(result, "media_info")
	}
	if snapshot.RuntimeScopeTableReader {
		result = append(result, "scope_table_read")
	}
	if snapshot.RuntimeScopeTableWriter {
		result = append(result, "scope_table_write")
	}
	return result
}

type tenantFormatChoiceRow struct {
	TenantFormatChoice
	ManifestDigest   string
	Capabilities     string
	Declaration      string
	LifecycleState   string
	ConnectionStatus string
	EngineType       string
	RuntimeRegistrar string
	IsBuiltin        bool
}

type formatReleaseRow struct {
	PluginID       string
	FormatID       string
	ReleaseVersion string
	ManifestDigest string
	Approved       bool
	Declaration    string
}

type formatReleaseDeploymentRow struct {
	Declaration      string
	PluginID         string
	FormatID         string
	ReleaseVersion   string
	ManifestDigest   string
	EngineID         uint
	EngineName       string
	LifecycleState   string
	ConnectionStatus string
	EngineType       string
	RuntimeRegistrar string
	IsBuiltin        bool
	Capabilities     string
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

func formatHosts(ctx context.Context, db *gorm.DB) *gorm.DB {
	return db.WithContext(ctx).Table("engines").
		Where("tenant_id IS NULL AND is_builtin = ? AND deleted_at IS NULL", true).
		Where("((engine_type = ? AND runtime_registrar = ?) OR (engine_type = ? AND runtime_registrar = ?))",
			"geopython_workflow", "addp-geopython", "model3d_workflow", "addp-model3d").Order("name, id")
}

// ListFormatPluginHosts only exposes active deployment candidates for approval.
func ListFormatPluginHosts(ctx context.Context, db *gorm.DB) ([]FormatPluginHost, error) {
	var rows []struct {
		FormatPluginHost
		ConnectionInfo models.ConnectionInfo
		Capabilities   string
	}
	if err := formatDeploymentHosts(db.WithContext(ctx).Table("engines AS e")).Order("name, id").Select("id, name, engine_type, connection_status, capabilities, connection_info").
		Where("lifecycle_state = ?", models.EngineLifecycleActive).Find(&rows).Error; err != nil {
		return nil, err
	}
	hosts := make([]FormatPluginHost, 0, len(rows))
	for _, row := range rows {
		if row.EngineType == external.RuntimeEngineType {
			info := plugin.ConnectionInfo(row.ConnectionInfo)
			origin := "https://" + net.JoinHostPort(plugin.GetString(info, "host"), strconv.Itoa(plugin.GetInt(info, "port")))
			if _, _, err := external.RuntimeOrigin(origin); err != nil {
				continue
			}
			row.Origin = origin
		}
		row.Releases = reportedFormatReleases(row.Capabilities)
		hosts = append(hosts, row.FormatPluginHost)
	}
	return hosts, nil
}

// Include disabled instances for diagnostics. Never return this projection over HTTP.
func (r *EngineRepository) ListFormatRuntimeEngines(ctx context.Context) ([]models.Engine, error) {
	var engines []models.Engine
	err := formatHosts(ctx, r.db).
		Where("lifecycle_state IN ?", []string{models.EngineLifecycleActive, models.EngineLifecycleDisabled}).
		Select("id, name, engine_type, is_builtin, connection_info, capabilities, lifecycle_state, connection_status").
		Find(&engines).Error
	return engines, err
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
	deployments, err := listFormatReleaseDeployments(ctx, db, rows)
	if err != nil {
		return nil, 0, err
	}
	result := make([]FormatReleaseSummary, 0, len(rows))
	for _, row := range rows {
		extensions, operations, err := externalReleaseCapabilities(row.Declaration)
		if err != nil {
			return nil, 0, err
		}
		key := formatReleaseKey(row.PluginID, row.FormatID, row.ReleaseVersion)
		hosts := deployments[key]
		available := false
		for _, host := range hosts {
			if host.Available {
				available = true
			}
		}
		status := "missing"
		if len(hosts) > 0 {
			status = "unavailable"
			if available {
				status = "available"
			}
		}
		operationStatus := status
		if !row.Approved {
			operationStatus = "withdrawn"
		} else if available {
			operationStatus = "approved"
		}
		operations.setExternalStatus(operationStatus)
		result = append(result, FormatReleaseSummary{
			PluginID: row.PluginID, FormatID: row.FormatID, ReleaseVersion: row.ReleaseVersion,
			Origin: "external", ManagementKind: "format_plugin", RuntimeRequired: true,
			RegistrationScope: "platform_approved",
			ManifestDigest:    row.ManifestDigest, Approved: row.Approved, Extensions: extensions, Operations: operations,
			RuntimeHosts: hosts, RuntimeStatus: status, RuntimeAvailable: available,
		})
	}
	return result, total, nil
}

func formatReleaseKey(plugin, formatID, version string) string {
	return plugin + "\x00" + formatID + "\x00" + version
}

func listFormatReleaseDeployments(ctx context.Context, db *gorm.DB, releases []formatReleaseRow) (map[string][]FormatRuntimeHost, error) {
	result := make(map[string][]FormatRuntimeHost, len(releases))
	if len(releases) == 0 {
		return result, nil
	}
	plugins, versions, formats := make([]string, 0, len(releases)), make([]string, 0, len(releases)), make([]string, 0, len(releases))
	for _, release := range releases {
		plugins = append(plugins, release.PluginID)
		versions = append(versions, release.ReleaseVersion)
		formats = append(formats, release.FormatID)
	}
	var rows []formatReleaseDeploymentRow
	err := db.WithContext(ctx).Table("format_plugin_deployments AS d").
		Joins("JOIN engines AS e ON e.id = d.engine_id AND e.tenant_id IS NULL AND e.runtime_registrar = d.registrar").
		Joins("JOIN format_plugin_releases AS r ON r.plugin_id = d.plugin_id AND r.release_version = d.release_version AND r.format_id = d.format_id").
		Where("d.plugin_id IN ? AND d.release_version IN ? AND d.format_id IN ?", plugins, versions, formats).
		Select("d.plugin_id, d.format_id, d.release_version, r.manifest_digest, r.declaration, e.id AS engine_id, e.name AS engine_name, e.lifecycle_state, e.connection_status, e.engine_type, e.runtime_registrar, e.is_builtin, e.capabilities").
		Order("d.format_id, d.plugin_id, d.release_version, e.name, e.id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		status, available := runtimeAvailability(row.EngineType, row.RuntimeRegistrar, row.IsBuiltin, row.LifecycleState, row.ConnectionStatus, row.Capabilities, row.PluginID, row.ReleaseVersion, row.ManifestDigest, row.Declaration)
		key := formatReleaseKey(row.PluginID, row.FormatID, row.ReleaseVersion)
		result[key] = append(result[key], FormatRuntimeHost{EngineID: row.EngineID, EngineName: row.EngineName, LifecycleState: row.LifecycleState, ConnectionStatus: row.ConnectionStatus, Status: status, Available: available})
	}
	return result, nil
}

func runtimeAvailability(engineType, registrar string, builtin bool, lifecycle, connection, capabilities, plugin, version, digest, declaration string) (string, bool) {
	if engineType == "" && registrar == "" && lifecycle == "" && connection == "" {
		return "missing", false
	}
	if !validFormatHost(engineType, registrar, builtin) {
		return "invalid_host", false
	}
	if lifecycle != models.EngineLifecycleActive {
		return "disabled", false
	}
	if connection != models.EngineConnectionOnline {
		if connection == models.EngineConnectionOffline {
			return "offline", false
		}
		return "unknown", false
	}
	if !reportsFormatRelease(engineType, capabilities, plugin, version, digest, declaration) {
		return "not_reported", false
	}
	return "online", true
}

// External table operations share one versioned protocol binding. They do not
// depend on the host advertising workflow operator names.
func (ops *FormatOperations) setExternalStatus(status string) {
	if ops != nil {
		for _, op := range []*FormatOperation{&ops.Identify, &ops.Metadata, &ops.Read, &ops.Preview} {
			op.Status = status
		}
	}
}

func externalReleaseCapabilities(declaration string) ([]string, *FormatOperations, error) {
	if declaration == "" {
		return []string{}, nil, nil
	}
	release, err := format.ParseExternalTableRelease(strings.NewReader(declaration))
	if err != nil {
		return nil, nil, err
	}
	// Parsing validates addp.format.table/v1. A saved choice without a
	// deployment has no declaration and must not inherit these capabilities.
	ops := &FormatOperations{
		Identify: runtimeOperation("probe"),
		Metadata: runtimeOperation("inspect"),
		Read:     runtimeOperation("rows"),
		Preview:  runtimeOperation("sample"),
		Write:    FormatOperation{Method: "unsupported"},
	}
	return append([]string(nil), release.Descriptor.Identification.Extensions...), ops, nil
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
		candidates := allFormatDeployments(tx).
			Where("NOT EXISTS (?)", activeChoice).
			Select("d.format_id, d.plugin_id, d.engine_id, e.name AS engine_name, d.release_version, r.manifest_digest, r.declaration, e.capabilities, e.lifecycle_state, e.connection_status, e.engine_type, e.runtime_registrar, e.is_builtin, FALSE AS selected, FALSE AS available")

		activeDeployment := availableFormatDeployments(tx).Select("1").Where(exactChoice)
		selections := tx.Table("format_plugin_activations AS a").
			Joins("LEFT JOIN format_plugin_deployments AS current_binding ON current_binding.engine_id = a.engine_id AND current_binding.format_id = a.format_id AND current_binding.plugin_id = a.plugin_id").
			Joins("LEFT JOIN engines AS host ON host.id = a.engine_id AND host.tenant_id IS NULL AND host.runtime_registrar = current_binding.registrar").
			Joins("LEFT JOIN format_plugin_releases AS registered ON registered.plugin_id = current_binding.plugin_id AND registered.release_version = current_binding.release_version AND registered.format_id = current_binding.format_id").
			Where("a.tenant_id = ?", tenant).
			Select("a.format_id, a.plugin_id, a.engine_id, COALESCE(host.name, '') AS engine_name, COALESCE(current_binding.release_version, '') AS release_version, COALESCE(registered.manifest_digest, '') AS manifest_digest, COALESCE(registered.declaration, '') AS declaration, host.capabilities, COALESCE(host.lifecycle_state, '') AS lifecycle_state, COALESCE(host.connection_status, '') AS connection_status, COALESCE(host.engine_type, '') AS engine_type, COALESCE(host.runtime_registrar, '') AS runtime_registrar, COALESCE(host.is_builtin, FALSE) AS is_builtin, TRUE AS selected, EXISTS (?) AS available", activeDeployment)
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
		status, runtimeAvailable := runtimeAvailability(row.EngineType, row.RuntimeRegistrar, row.IsBuiltin, row.LifecycleState, row.ConnectionStatus, row.Capabilities, row.PluginID, row.ReleaseVersion, row.ManifestDigest, row.Declaration)
		row.RuntimeStatus = status
		row.RuntimeReason = status
		row.RuntimeAvailable = runtimeAvailable
		row.Available = row.Available && runtimeAvailable
		if !row.Selected {
			row.Available = runtimeAvailable
		}
		extensions, operations, err := externalReleaseCapabilities(row.Declaration)
		if err != nil {
			return nil, 0, err
		}
		row.Extensions = extensions
		operationStatus := status
		switch {
		case !row.Selected:
			operationStatus = "not_enabled"
		case row.Available:
			operationStatus = "enabled"
		case runtimeAvailable:
			operationStatus = "withdrawn"
		}
		operations.setExternalStatus(operationStatus)
		row.Operations = operations
		choices = append(choices, row.TenantFormatChoice)
	}
	return choices, total, nil
}

package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	commonmodels "github.com/addp/common/models"
	commonrepo "github.com/addp/common/repository"
	"github.com/addp/system/internal/models"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ModuleRegistryRepository struct{ db *gorm.DB }

// HeartbeatUpdateResult distinguishes a routine lease renewal from a recovery.
// Runtime state is persisted in module_runtime_instances for both cases.
type HeartbeatUpdateResult struct {
	Recovered       bool
	RegistryChanged bool
}

var ErrModuleDefinitionVersionConflict = errors.New("module definition version conflict")
var ErrProcessMetricsDeclarationImmutable = errors.New("process metrics declaration is immutable")

func NewModuleRegistryRepository(db *gorm.DB) *ModuleRegistryRepository {
	return &ModuleRegistryRepository{db: db}
}

func (r *ModuleRegistryRepository) AreActivePermissionsOwnedBy(owner string, keys []string) (bool, error) {
	if len(keys) == 0 {
		return true, nil
	}
	var count int64
	if err := r.db.Table("permissions").
		Where("owner_module = ? AND status = ? AND permission_key IN ?", owner, "active", keys).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count == int64(len(keys)), nil
}

func marshalRegistryJSON(value interface{}) (datatypes.JSON, error) {
	if value == nil {
		return nil, nil
	}
	data, err := json.Marshal(value)
	return datatypes.JSON(data), err
}

func registeredHost(moduleURL, healthCheckURL string) string {
	address := moduleURL
	if address == "" {
		address = healthCheckURL
	}
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// PublishDeclaration changes only publisher-owned fields under the same row lock as administrator updates.
func (r *ModuleRegistryRepository) PublishDeclaration(name string, version int64, fields models.ModuleDeclarationFields) (*models.ModuleDefinition, error) {
	var definition models.ModuleDefinition
	var configuration, provider datatypes.JSON
	var err error
	if fields.ConfigurationManagement != nil {
		if configuration, err = marshalRegistryJSON(fields.ConfigurationManagement); err != nil {
			return nil, err
		}
	}
	if fields.TaskProvider != nil {
		if provider, err = marshalRegistryJSON(fields.TaskProvider); err != nil {
			return nil, err
		}
	}
	err = r.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC().Truncate(time.Microsecond)
		if version == 0 {
			definition = models.ModuleDefinition{ModuleName: name, Enabled: true, RoutePrefix: *fields.RoutePrefix, ConfigurationManagement: configuration, TaskProvider: provider, Version: 1, DeclarationPublishedAt: &now}
			return createModuleDefinition(tx, &definition)
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("module_name = ?", name).First(&definition).Error; err != nil {
			return commonrepo.WrapDBError(err)
		}
		if definition.Version != version {
			return ErrModuleDefinitionVersionConflict
		}
		routeChanged := definition.RoutePrefix != *fields.RoutePrefix
		if definition.DeclarationPublishedAt != nil && !routeChanged && equalDeclarationJSON(definition.ConfigurationManagement, configuration) && equalDeclarationJSON(definition.TaskProvider, provider) {
			return nil
		}
		if err := tx.Model(&definition).Updates(map[string]any{
			"route_prefix": *fields.RoutePrefix, "configuration_management": configuration, "task_provider": provider,
			"version": version + 1, "declaration_published_at": now,
		}).Error; err != nil {
			return err
		}
		if routeChanged && definition.Enabled {
			var active int64
			if err := tx.Model(&models.ModuleRuntimeInstance{}).Where("module_definition_id = ? AND role = ? AND status = ? AND lease_expires_at > ?", definition.ID, models.ModuleRuntimeRoleBackend, models.ModuleRuntimeStatusUp, now).Count(&active).Error; err != nil {
				return err
			}
			if active > 0 {
				if err := bumpModuleRegistryRevision(tx, now); err != nil {
					return err
				}
			}
		}
		return tx.First(&definition, definition.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return &definition, nil
}

// PostgreSQL JSONB can reorder keys and insert whitespace on read.
func equalDeclarationJSON(left, right datatypes.JSON) bool {
	if bytes.Equal(left, right) {
		return true
	}
	var a, b any
	decode := func(raw datatypes.JSON, value *any) error {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		return decoder.Decode(value)
	}
	return decode(left, &a) == nil && decode(right, &b) == nil && reflect.DeepEqual(a, b)
}

func (r *ModuleRegistryRepository) GetDeclaration(name string) (*models.ModuleDefinition, error) {
	var definition models.ModuleDefinition
	if err := r.db.Where("module_name = ?", name).First(&definition).Error; err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &definition, nil
}

var ErrModuleDeclarationNotPublished = errors.New("module declaration not published")

// Register records the process lease against a published definition.
func (r *ModuleRegistryRepository) Register(req *models.ModuleRegistrationRequest, leaseDuration time.Duration) (bool, error) {
	metadata, err := marshalRegistryJSON(req.Metadata)
	if err != nil {
		return false, err
	}
	addresses := append([]string{}, req.HostNodeIPs...)
	hostNodeIPs, err := marshalRegistryJSON(addresses)
	if err != nil {
		return false, err
	}
	now := time.Now()
	changed := false
	err = r.db.Transaction(func(tx *gorm.DB) error {
		var definition models.ModuleDefinition
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("module_name = ?", req.ModuleName).First(&definition).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && definition.DeclarationPublishedAt == nil) {
			return ErrModuleDeclarationNotPublished
		}
		if err != nil {
			return err
		}
		var previous models.ModuleRuntimeInstance
		instanceQuery := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("module_definition_id = ? AND instance_id = ?", definition.ID, req.InstanceID).
			First(&previous)
		instanceChanged := false
		if instanceQuery.Error == nil {
			declarationEqual := previous.ProcessMetrics.Equal(req.ProcessMetrics)
			if !declarationEqual || (previous.ProcessMetrics != nil && (previous.Role != req.Role || previous.ProcessStartedAt == nil || !previous.ProcessStartedAt.Truncate(time.Microsecond).Equal(req.ProcessStartedAt.Truncate(time.Microsecond)))) {
				return ErrProcessMetricsDeclarationImmutable
			}
		}
		switch {
		case errors.Is(instanceQuery.Error, gorm.ErrRecordNotFound):
			instanceChanged = true
		case instanceQuery.Error != nil:
			return instanceQuery.Error
		case previous.Role != req.Role || previous.ModuleURL != req.ModuleURL ||
			previous.Status != models.ModuleRuntimeStatusUp || !previous.LeaseExpiresAt.After(now):
			instanceChanged = true
		}
		if definition.Enabled && instanceChanged &&
			(req.Role == models.ModuleRuntimeRoleBackend || previous.Role == models.ModuleRuntimeRoleBackend) {
			changed = true
		}
		instance := models.ModuleRuntimeInstance{
			ProcessMetrics:     req.ProcessMetrics,
			ModuleDefinitionID: definition.ID, InstanceID: req.InstanceID, Role: req.Role,
			DeclaredNodeID: req.NodeID, RegistrationClientID: req.RegistrationClientID,
			ModuleURL: req.ModuleURL, HealthCheckURL: req.HealthCheckURL,
			RegisteredHost: registeredHost(req.ModuleURL, req.HealthCheckURL),
			HostNodeName:   req.HostNodeName, RuntimeHostname: req.RuntimeHostname,
			HostNodeIPs: addresses,
			Status:      models.ModuleRuntimeStatusUp, LastHeartbeat: now, LeaseExpiresAt: now.Add(leaseDuration),
			ProcessStartedAt: &req.ProcessStartedAt,
			Metadata:         metadata, RegisteredAt: now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "module_definition_id"}, {Name: "instance_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"role": req.Role, "module_url": req.ModuleURL, "health_check_url": req.HealthCheckURL,
				"registered_host": instance.RegisteredHost,
				"host_node_name":  req.HostNodeName, "runtime_hostname": req.RuntimeHostname,
				"host_node_ips": hostNodeIPs,
				"status":        models.ModuleRuntimeStatusUp, "last_heartbeat": now,
				"lease_expires_at": now.Add(leaseDuration), "metadata": metadata, "updated_at": now,
				"process_started_at": req.ProcessStartedAt, "stopped_at": nil, "stop_reason": "",
			}),
		}).Create(&instance).Error; err != nil {
			return err
		}
		if changed {
			return bumpModuleRegistryRevision(tx, now)
		}
		return nil
	})
	return changed, err
}

// Only module_name is supplied as a unique key when creating a definition.
func createModuleDefinition(tx *gorm.DB, value any) error {
	result := tx.Model(&models.ModuleDefinition{}).Create(value)
	if result.Error == nil {
		return nil
	}
	// The normal connection and isolated callers can use different GORM
	// translation settings. Translate at the repository boundary in either case.
	err := result.Error
	if translator, ok := tx.Dialector.(gorm.ErrorTranslator); ok {
		err = translator.Translate(err)
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrModuleDefinitionVersionConflict
	}
	return result.Error
}

// CreateCatalogDefinition records platform administrator intent without a
// runtime lease. Concurrent creation is reported as a version conflict.
func (r *ModuleRegistryRepository) CreateCatalogDefinition(enabled bool) (*models.ModuleDefinition, error) {
	err := r.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		// Use a map: GORM's model default:true must not replace explicit false.
		if err := createModuleDefinition(tx, map[string]any{
			"module_name": "catalog", "route_prefix": "/catalog", "enabled": enabled,
			"version": int64(1), "created_at": now, "updated_at": now,
		}); err != nil {
			return err
		}
		return bumpModuleRegistryRevision(tx, now)
	})
	if err != nil {
		return nil, err
	}
	return r.GetModule("catalog")
}

func (r *ModuleRegistryRepository) UpdateEnabled(moduleName string, enabled bool, version int64) (*models.ModuleDefinition, bool, error) {
	now := time.Now()
	changed := false
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var definition models.ModuleDefinition
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("module_name = ?", moduleName).First(&definition).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return commonapi.ErrNotFound
			}
			return err
		}
		if definition.Version != version {
			return ErrModuleDefinitionVersionConflict
		}
		if definition.Enabled == enabled {
			return nil
		}
		changed = true
		if err := tx.Model(&definition).Updates(map[string]interface{}{
			"enabled": enabled, "version": gorm.Expr("version + 1"), "updated_at": now,
		}).Error; err != nil {
			return err
		}
		return bumpModuleRegistryRevision(tx, now)
	})
	if err != nil {
		return nil, false, err
	}
	definition, err := r.GetModule(moduleName)
	return definition, changed, err
}

func (r *ModuleRegistryRepository) UpdateHeartbeat(moduleName, instanceID string, leaseDuration time.Duration) (bool, error) {
	result, err := r.UpdateHeartbeatWithResult(moduleName, instanceID, leaseDuration)
	return result.RegistryChanged, err
}

func (r *ModuleRegistryRepository) UpdateHeartbeatWithResult(moduleName, instanceID string, leaseDuration time.Duration) (HeartbeatUpdateResult, error) {
	var outcome HeartbeatUpdateResult
	now := time.Now()
	instanceFor := func(db *gorm.DB) *gorm.DB {
		return db.Model(&models.ModuleRuntimeInstance{}).
			Where("instance_id = ? AND module_definition_id = (?)", instanceID,
				db.Model(&models.ModuleDefinition{}).Select("id").Where("module_name = ?", moduleName))
	}
	renewal := map[string]interface{}{
		"last_heartbeat": now, "lease_expires_at": now.Add(leaseDuration),
	}
	// A live lease cannot change topology. Check eligibility in the write itself.
	result := instanceFor(r.db.Session(&gorm.Session{SkipDefaultTransaction: true})).
		Where("status = ? AND lease_expires_at > ?", models.ModuleRuntimeStatusUp, now).
		Updates(renewal)
	if result.Error != nil || result.RowsAffected == 1 {
		return outcome, result.Error
	}

	// Recheck under lock: another heartbeat may already have restored the lease.
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var instance models.ModuleRuntimeInstance
		if err := instanceFor(tx).Select("id", "module_definition_id", "role", "status", "lease_expires_at").
			Clauses(clause.Locking{Strength: "UPDATE"}).First(&instance).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return commonapi.ErrNotFound
			}
			return err
		}
		outcome.Recovered = instance.Status != models.ModuleRuntimeStatusUp || !instance.LeaseExpiresAt.After(now)
		if outcome.Recovered {
			var definition models.ModuleDefinition
			if err := tx.Select("enabled").Where("id = ?", instance.ModuleDefinitionID).First(&definition).Error; err != nil {
				return err
			}
			outcome.RegistryChanged = definition.Enabled && instance.Role == models.ModuleRuntimeRoleBackend
			renewal["status"] = models.ModuleRuntimeStatusUp
			renewal["stopped_at"] = nil
			renewal["stop_reason"] = ""
		}
		if err := tx.Model(&instance).Updates(renewal).Error; err != nil {
			return err
		}
		if outcome.RegistryChanged {
			return bumpModuleRegistryRevision(tx, now)
		}
		return nil
	})
	return outcome, err
}

func (r *ModuleRegistryRepository) GetModule(moduleName string) (*models.ModuleDefinition, error) {
	var definition models.ModuleDefinition
	err := r.db.Where("module_name = ?", moduleName).First(&definition).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	instances, err := r.listCurrentRuntimeInstances([]uint{definition.ID}, time.Now())
	if err != nil {
		return nil, err
	}
	definition.RuntimeInstances = instances[definition.ID]
	return &definition, nil
}

func (r *ModuleRegistryRepository) ListModules() ([]models.ModuleDefinition, error) {
	var definitions []models.ModuleDefinition
	if err := r.db.Order("module_name ASC").Find(&definitions).Error; err != nil {
		return nil, err
	}
	definitionIDs := make([]uint, 0, len(definitions))
	for index := range definitions {
		definitionIDs = append(definitionIDs, definitions[index].ID)
	}
	instances, err := r.listCurrentRuntimeInstances(definitionIDs, time.Now())
	if err != nil {
		return nil, err
	}
	for index := range definitions {
		definitions[index].RuntimeInstances = instances[definitions[index].ID]
	}
	return definitions, nil
}

// listCurrentRuntimeInstances 返回有界当前投影：全部有效租约实例，以及每个
// 当前无有效实例角色的最近一次离线观测。窗口排序在数据库完成，避免加载全部历史。
func (r *ModuleRegistryRepository) listCurrentRuntimeInstances(definitionIDs []uint, now time.Time) (map[uint][]models.ModuleRuntimeInstance, error) {
	result := make(map[uint][]models.ModuleRuntimeInstance, len(definitionIDs))
	if len(definitionIDs) == 0 {
		return result, nil
	}
	base := r.db.Model(&models.ModuleRuntimeInstance{}).
		Where("module_definition_id IN ?", definitionIDs).
		Select(`module_runtime_instances.*,
			CASE WHEN status = ? AND lease_expires_at > ? THEN 1 ELSE 0 END AS effective_up,
			ROW_NUMBER() OVER (
				PARTITION BY module_definition_id, role
				ORDER BY CASE WHEN status = ? AND lease_expires_at > ? THEN 0 ELSE 1 END,
					updated_at DESC, id DESC
			) AS role_rank`,
			models.ModuleRuntimeStatusUp, now, models.ModuleRuntimeStatusUp, now)
	var instances []models.ModuleRuntimeInstance
	if err := r.db.Table("(?) AS current_instances", base).
		Where("effective_up = 1 OR role_rank = 1").
		Order("module_definition_id ASC, role ASC, instance_id ASC").
		Scan(&instances).Error; err != nil {
		return nil, err
	}
	pointers := make([]*models.ModuleRuntimeInstance, 0, len(instances))
	for index := range instances {
		pointers = append(pointers, &instances[index])
	}
	if err := r.resolveNodeBindings(pointers); err != nil {
		return nil, err
	}
	for index := range instances {
		instance := instances[index]
		result[instance.ModuleDefinitionID] = append(result[instance.ModuleDefinitionID], instance)
	}
	return result, nil
}

func (r *ModuleRegistryRepository) ListModuleRuntimeInstances(
	filter models.ModuleRuntimeInstanceFilter,
	now time.Time,
) ([]models.ModuleRuntimeInstanceRow, int64, error) {
	query := r.db.Table("module_runtime_instances")
	timeColumn := "module_runtime_instances.registered_at"
	if filter.TimeBasis == models.ModuleRuntimeTimeOffline {
		// Match the read projection before the lease scanner persists the observation.
		observations := r.db.Model(&models.ModuleRuntimeInstance{}).Select(`module_runtime_instances.*,
			CASE WHEN status = ? AND lease_expires_at <= ? THEN lease_expires_at
			ELSE stopped_at END AS offline_determined_at`, models.ModuleRuntimeStatusUp, now)
		query = r.db.Table("(?) AS module_runtime_instances", observations)
		timeColumn = "module_runtime_instances.offline_determined_at"
		query = query.Where(timeColumn + " IS NOT NULL")
	}
	query = query.Joins("JOIN module_definitions ON module_definitions.id = module_runtime_instances.module_definition_id")
	if filter.ProcessMetricsDeclared != nil {
		if *filter.ProcessMetricsDeclared {
			query = query.Where("module_runtime_instances.process_metrics IS NOT NULL")
		} else {
			query = query.Where("module_runtime_instances.process_metrics IS NULL")
		}
	}
	if len(filter.IDs) > 0 {
		query = query.Where("module_runtime_instances.id IN ?", filter.IDs)
	}
	if len(filter.InstanceIDs) > 0 {
		query = query.Where("module_runtime_instances.instance_id IN ?", filter.InstanceIDs)
	}
	if filter.ModuleName != "" {
		query = query.Where("module_definitions.module_name = ?", filter.ModuleName)
	}
	if filter.RegisteredHost != "" {
		query = query.Where("module_runtime_instances.registered_host = ?", filter.RegisteredHost)
	}
	if filter.NodeIP != "" {
		switch r.db.Dialector.Name() {
		case "mysql":
			query = query.Where("JSON_CONTAINS(module_runtime_instances.host_node_ips, JSON_QUOTE(?))", filter.NodeIP)
		case "sqlite":
			query = query.Where("EXISTS (SELECT 1 FROM json_each(module_runtime_instances.host_node_ips) WHERE value = ?)", filter.NodeIP)
		default:
			addresses, _ := json.Marshal([]string{filter.NodeIP})
			query = query.Where("module_runtime_instances.host_node_ips @> ?::jsonb", string(addresses))
		}
	}
	if filter.NodeName != "" {
		query = query.Where("LOWER(module_runtime_instances.host_node_name) = ? OR LOWER(module_runtime_instances.runtime_hostname) = ?", filter.NodeName, filter.NodeName)
	}
	if filter.Role != "" {
		query = query.Where("module_runtime_instances.role = ?", filter.Role)
	}
	switch filter.Status {
	case models.ModuleRuntimeStatusUp:
		query = query.Where("module_runtime_instances.status = ? AND module_runtime_instances.lease_expires_at > ?", models.ModuleRuntimeStatusUp, now)
	case models.ModuleRuntimeStatusDown:
		query = query.Where("module_runtime_instances.status = ? OR module_runtime_instances.lease_expires_at <= ?", models.ModuleRuntimeStatusDown, now)
	}
	if filter.StopReason != "" {
		query = query.Where(`CASE
			WHEN module_runtime_instances.status = ? AND module_runtime_instances.lease_expires_at <= ? THEN ?
			WHEN module_runtime_instances.status = ? THEN module_runtime_instances.stop_reason
			ELSE '' END = ?`, models.ModuleRuntimeStatusUp, now, models.ModuleRuntimeStopExpired,
			models.ModuleRuntimeStatusDown, filter.StopReason)
	}
	if !filter.TimeFrom.IsZero() {
		query = query.Where(timeColumn+" >= ?", filter.TimeFrom)
	}
	if !filter.TimeTo.IsZero() {
		query = query.Where(timeColumn+" < ?", filter.TimeTo)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var instances []models.ModuleRuntimeInstanceRow
	if err := query.Select("module_runtime_instances.*, module_definitions.module_name AS module_name").
		Order(timeColumn + " DESC, module_runtime_instances.id DESC").
		Offset((filter.Page - 1) * filter.PageSize).
		Limit(filter.PageSize).
		Scan(&instances).Error; err != nil {
		return nil, 0, err
	}
	pointers := make([]*models.ModuleRuntimeInstance, 0, len(instances))
	for index := range instances {
		pointers = append(pointers, &instances[index].ModuleRuntimeInstance)
	}
	if err := r.resolveNodeBindings(pointers); err != nil {
		return nil, 0, err
	}
	return instances, total, nil
}

func (r *ModuleRegistryRepository) MarkStaleModules(now time.Time) (bool, error) {
	// Discover candidates without locking the lease index or opening a
	// transaction on idle scans. A heartbeat may renew a candidate at any
	// point, so recheck the lease in each primary-key update below.
	const expired = "lease_expires_at <= ? AND status = ?"
	var candidates []uint
	err := r.db.Model(&models.ModuleRuntimeInstance{}).Where(expired, now, models.ModuleRuntimeStatusUp).
		Order("id").Pluck("id", &candidates).Error
	if err != nil || len(candidates) == 0 {
		return false, err
	}
	changed := false
	err = r.db.Transaction(func(tx *gorm.DB) error {
		var stopped []uint
		for _, id := range candidates {
			result := tx.Model(&models.ModuleRuntimeInstance{}).Where("id = ?", id).
				Where(expired, now, models.ModuleRuntimeStatusUp).
				Updates(map[string]interface{}{"status": models.ModuleRuntimeStatusDown, "stopped_at": gorm.Expr("lease_expires_at"), "stop_reason": models.ModuleRuntimeStopExpired, "updated_at": now})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 1 {
				stopped = append(stopped, id)
			}
		}
		if len(stopped) == 0 {
			return nil
		}
		var routableCount int64
		if err := tx.Model(&models.ModuleRuntimeInstance{}).
			Joins("JOIN module_definitions ON module_definitions.id = module_runtime_instances.module_definition_id").
			Where("module_runtime_instances.id IN ? AND module_runtime_instances.role = ? AND module_definitions.enabled = ?",
				stopped, models.ModuleRuntimeRoleBackend, true).Count(&routableCount).Error; err != nil {
			return err
		}
		changed = routableCount > 0
		if changed {
			return bumpModuleRegistryRevision(tx, now)
		}
		return nil
	})
	return changed, err
}

func (r *ModuleRegistryRepository) Deregister(moduleName, instanceID string) (bool, error) {
	now := time.Now()
	changed := false
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var definition models.ModuleDefinition
		if err := tx.Where("module_name = ?", moduleName).First(&definition).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var instance models.ModuleRuntimeInstance
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("module_definition_id = ? AND instance_id = ?", definition.ID, instanceID).First(&instance).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if instance.Status != models.ModuleRuntimeStatusUp {
			return nil
		}
		leaseValid := instance.LeaseExpiresAt.After(now)
		changed = definition.Enabled && instance.Role == models.ModuleRuntimeRoleBackend && leaseValid
		stoppedAt := now
		stopReason := models.ModuleRuntimeStopGraceful
		if !leaseValid {
			stoppedAt = instance.LeaseExpiresAt
			stopReason = models.ModuleRuntimeStopExpired
		}
		if err := tx.Model(&instance).Updates(map[string]interface{}{
			"status": models.ModuleRuntimeStatusDown, "lease_expires_at": stoppedAt, "stopped_at": stoppedAt,
			"stop_reason": stopReason, "updated_at": now,
		}).Error; err != nil {
			return err
		}
		if changed {
			return bumpModuleRegistryRevision(tx, now)
		}
		return nil
	})
	return changed, err
}

func (r *ModuleRegistryRepository) GetRegistryRevision(ctx context.Context) (int64, error) {
	var state models.ModuleRegistryState
	err := r.db.WithContext(ctx).Select("revision").Take(&state, 1).Error
	return state.Revision, err
}

// RoutingSnapshot reads the cursor and eligible forwarding addresses from one database snapshot.
func (r *ModuleRegistryRepository) RoutingSnapshot(ctx context.Context, bindings map[string]string, module string) (*commonmodels.ModuleRoutingSnapshot, error) {
	snapshot := &commonmodels.ModuleRoutingSnapshot{ObservedAt: time.Now(), Endpoints: []commonmodels.ModuleRoutingEndpoint{}}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		snapshot.Revision, err = NewModuleRegistryRepository(tx).GetRegistryRevision(ctx)
		if err != nil {
			return err
		}
		query := tx.Table("module_runtime_instances AS i").
			Joins("JOIN module_definitions AS d ON d.id = i.module_definition_id").
			Select("d.module_name, i.instance_id AS endpoint_id, i.module_url AS url, i.lease_expires_at AS expires_at").
			Where("d.enabled = ? AND d.declaration_published_at IS NOT NULL", true).
			Where("i.role = ? AND i.status = ? AND i.module_url <> '' AND i.lease_expires_at > ?", models.ModuleRuntimeRoleBackend, models.ModuleRuntimeStatusUp, snapshot.ObservedAt).
			Order("d.module_name, i.instance_id")
		if module != "" {
			query = query.Where("d.module_name = ?", module)
		}
		external := make([]string, 0, len(bindings))
		for name := range bindings {
			external = append(external, name)
		}
		if len(external) > 0 {
			query = query.Where("d.module_name NOT IN ?", external)
		}
		if err := query.Scan(&snapshot.Endpoints).Error; err != nil {
			return err
		}
		if len(external) == 0 || (module != "" && bindings[module] == "") {
			return nil
		}
		var saved []models.ModuleDiscoverySnapshot
		observations := tx.Table("module_discovery_snapshots AS s").Select("s.*").
			Joins("JOIN module_definitions AS d ON d.module_name = s.module_name").
			Where("s.module_name IN ? AND d.enabled = ? AND d.declaration_published_at IS NOT NULL", external, true).
			Order("s.module_name")
		if module != "" {
			observations = observations.Where("s.module_name = ?", module)
		}
		if err := observations.Scan(&saved).Error; err != nil {
			return err
		}
		for _, row := range saved {
			if row.BindingID != bindings[row.ModuleName] {
				continue
			}
			var endpoints []commonmodels.ModuleRoutingEndpoint
			if err := json.Unmarshal(row.Endpoints, &endpoints); err != nil {
				return err
			}
			for _, endpoint := range endpoints {
				if endpoint.ModuleName == row.ModuleName && endpoint.ExpiresAt.After(snapshot.ObservedAt) {
					snapshot.Endpoints = append(snapshot.Endpoints, endpoint)
				}
			}
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return snapshot, err
}

// WithDiscoveryWriter pins observation and every publication to the same physical
// database session. A disconnected observer cannot use a replacement connection.
func (r *ModuleRegistryRepository) WithDiscoveryWriter(ctx context.Context, module, binding string, observe func(func([]commonmodels.ModuleRoutingEndpoint) error) error) error {
	return commonrepo.WithSessionLock(ctx, r.db, "system.module_discovery/"+module, func(conn *sql.Conn) error {
		return observe(func(endpoints []commonmodels.ModuleRoutingEndpoint) error {
			return publishDiscoverySnapshot(ctx, conn, r.db.Dialector.Name() == "mysql", module, binding, endpoints)
		})
	})
}

func publishDiscoverySnapshot(ctx context.Context, conn *sql.Conn, mysql bool, module, binding string, endpoints []commonmodels.ModuleRoutingEndpoint) error {
	payload, err := json.Marshal(endpoints)
	if err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Only the pinned writer for this module can publish. Compare the stored
	// snapshot explicitly so identical observations preserve the cursor on both
	// providers, independent of the driver's affected-row mode.
	read := "SELECT binding_id,endpoints FROM module_discovery_snapshots WHERE module_name=$1"
	insert := "INSERT INTO module_discovery_snapshots (binding_id,endpoints,module_name) VALUES ($1,$2,$3)"
	update := "UPDATE module_discovery_snapshots SET binding_id=$1,endpoints=$2 WHERE module_name=$3"
	if mysql {
		read = "SELECT binding_id,endpoints FROM module_discovery_snapshots WHERE module_name=?"
		insert = "INSERT INTO module_discovery_snapshots (binding_id,endpoints,module_name) VALUES (?,?,?)"
		update = "UPDATE module_discovery_snapshots SET binding_id=?,endpoints=? WHERE module_name=?"
	}
	var previousBinding string
	var previous datatypes.JSON
	err = tx.QueryRowContext(ctx, read, module).Scan(&previousBinding, &previous)
	statement := update
	switch {
	case errors.Is(err, sql.ErrNoRows):
		statement = insert
	case err != nil:
		return err
	case previousBinding == binding && equalDeclarationJSON(previous, datatypes.JSON(payload)):
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, statement, binding, string(payload), module); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "UPDATE module_registry_state SET revision=revision+1, updated_at=CURRENT_TIMESTAMP(6) WHERE id=1")
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("module registry state is missing")
	}
	return tx.Commit()
}

func bumpModuleRegistryRevision(tx *gorm.DB, now time.Time) error {
	result := tx.Model(&models.ModuleRegistryState{}).Where("id = ?", 1).
		Updates(map[string]interface{}{"revision": gorm.Expr("revision + 1"), "updated_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("module registry state is missing")
	}
	return nil
}

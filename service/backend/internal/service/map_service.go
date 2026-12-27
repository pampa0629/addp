package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	mapRuntime "github.com/addp/common/engine/plugins/mapserver"
	"github.com/addp/common/engine/plugins/supermap_iserver"
	platformmysql "github.com/addp/common/infra/database/mysql"
	commonjson "github.com/addp/common/jsonmap"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/geoserver"
	"github.com/addp/service/internal/iserver"
	"github.com/addp/service/internal/mapserver"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/postgis"
	"github.com/addp/service/internal/protection"
	"github.com/addp/service/internal/repository"
	"github.com/addp/service/internal/wms"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrMapServiceName  = errors.New("invalid map service name")
	ErrMapNameConflict = errors.New("map service name is already in use")
	ErrMapDefinition   = errors.New("invalid map definition or unresolved source")
	ErrMapDenied       = errors.New("map access denied")
	ErrMapUnavailable  = errors.New("map unavailable")
	ErrMapInProgress   = errors.New("map publication changed")
	ErrMapOffline      = errors.New("map offline")
	ErrMapDraft        = errors.New("map not published")
)

var mapServiceName = regexp.MustCompile("^[a-z][a-z0-9-]{0,62}$")

type MapServerConfig struct {
	Directory, LoopbackHost string
}

type MapService struct {
	db         *gorm.DB
	system     *client.SystemServiceClient
	meta       *client.MetaClient
	protection *protection.Gate
	tableRead  postgis.TableRead
	origin     string
	mapServer  MapServerConfig
}

func NewMapService(db *gorm.DB, system *client.SystemServiceClient, meta *client.MetaClient, gate *protection.Gate, origin string, tableRead postgis.TableRead, mapServer MapServerConfig) *MapService {
	return &MapService{db: db, system: system, meta: meta, protection: gate, origin: origin, tableRead: tableRead, mapServer: mapServer}
}

func (s *MapService) URL(name string) string { return s.origin + "/wms/" + name }

// PublishedIDByName resolves the tenant-scoped published identity before the
// invocation grant is checked. It lets the outer Gateway usage event retain a
// stable service ID for denied API Consumer calls as well.
func (s *MapService) PublishedIDByName(ctx context.Context, tenant uint, name string) (uint, error) {
	var row models.MapService
	if err := s.db.WithContext(ctx).Select("id").Where("tenant_id = ? AND name = ? AND published = ?", tenant, name, true).Take(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// List also exposes published WMS summaries to callers and existing
// application operators. Never project source identifiers in these rows.
func (s *MapService) List(ctx context.Context, tenant uint, invoke bool) ([]models.MapService, error) {
	items := []models.MapService{}
	db := s.db.WithContext(ctx)
	a := repository.Actor(ctx)
	if !a.Valid(tenant) {
		return nil, ErrMapDenied
	}
	managed := repository.ServiceScope(db.Model(&models.MapService{}), a, tenant, "map", false).Select("id")
	scope := db.Where("id IN (?)", managed)
	if invoke {
		called := repository.ServiceScope(db.Model(&models.MapService{}), a, tenant, "map", true).Select("id")
		scope = scope.Or("published=? AND id IN (?)", true, called)
	}
	if a.ManageApplications {
		delegated := repository.ApplicationServices(db, a, "map")
		scope = scope.Or("published=? AND id IN (?)", true, delegated)
	}
	err := db.Model(&models.MapService{}).Select("*, id IN (?) AS can_manage", managed).Where("tenant_id=?", tenant).Where(scope).Order("id DESC").Find(&items).Error
	return items, err
}

func (s *MapService) Create(ctx context.Context, tenant uint, definition models.MapDefinition) (*models.MapService, error) {
	if !mapServiceName.MatchString(definition.Name) {
		return nil, ErrMapServiceName
	}
	if strings.TrimSpace(definition.Title) == "" || !iserver.ValidMapName(definition.MapName) {
		return nil, ErrMapDefinition
	}
	a := repository.Actor(ctx)
	if !a.Valid(tenant) {
		return nil, ErrMapDenied
	}
	row := models.MapService{TenantID: tenant, CreatedBy: a.Principal, MapDefinition: definition}
	err := s.db.WithContext(ctx).Create(&row).Error
	if mapNameConflict(err) {
		return nil, ErrMapNameConflict
	}
	return &row, err
}

func mapNameConflict(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" && pgErr.ConstraintName == "idx_service_map_services_name"
	}
	return platformmysql.IsDuplicateKey(err, "map_services", "idx_map_services_name")
}

type mapSourceFacts struct {
	Resolved bool `json:"direct_sources_resolved"`
	Sources  map[string]struct {
		Path        string `json:"catalog_path"`
		Fingerprint string `json:"data_item_fingerprint"`
		ReadOnly    bool   `json:"read_only"`
	} `json:"sources"`
}

func (s *MapService) bind(ctx context.Context, row *models.MapService, conn plugin.ConnectionInfo) error {
	item, err := s.meta.GetItemByIDForTenant(ctx, row.TenantID, row.SourceItemID)
	if err != nil {
		return fmt.Errorf("%w: workspace metadata", ErrMapUnavailable)
	}
	return bindWorkspace(row, conn, item)
}

func bindWorkspace(row *models.MapService, conn plugin.ConnectionInfo, item *commonmodels.MetaItem) error {
	root := plugin.GetString(conn, "workspace_root")
	engine, err := strconv.ParseUint(plugin.GetString(conn, "nfs_engine_id"), 10, 64)
	if item == nil || item.TenantID != row.TenantID || item.ID != row.SourceItemID || item.ItemType != "file" ||
		err != nil || uint64(item.EngineID) != engine || !path.IsAbs(root) || path.Clean(root) != root ||
		!validMapSourcePath(item.FullName, ".smwu") {
		return ErrMapDefinition
	}
	info, _ := item.Attributes["format_info"].(map[string]any)
	raw, err := json.Marshal(info["smwu"])
	if err != nil {
		return ErrMapDefinition
	}
	var manifest struct {
		Maps map[string]mapSourceFacts `json:"maps"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return ErrMapDefinition
	}
	facts := manifest.Maps[row.MapName]
	if !facts.Resolved || len(facts.Sources) == 0 || len(facts.Sources) > 199 {
		return ErrMapDefinition
	}
	files := make([]string, 0, len(facts.Sources))
	for _, fact := range facts.Sources {
		if !fact.ReadOnly || !validMapSourcePath(fact.Path, ".udb") || commonmodels.GenerateItemFingerprint(item.EngineID, fact.Path) != fact.Fingerprint {
			return ErrMapDefinition
		}
		files = append(files, fact.Path)
	}
	slices.Sort(files)
	row.WorkspacePath = path.Join(root, item.FullName)
	row.Targets = []plugin.EngineCatalogPath{plugin.FileItemPath(item.EngineID, item.FullName)}
	for _, file := range slices.Compact(files) {
		row.Targets = append(row.Targets, plugin.FileItemPath(item.EngineID, file))
	}
	return nil
}

// Rebuild only from the current trusted deep scan. Never silently adopt a
// different workspace, mount or map dependency during recovery or rendering.
func (s *MapService) workspaceSource(ctx context.Context, row *models.MapService, conn plugin.ConnectionInfo, src *client.ServiceSource) error {
	if row.UpstreamStore != "" || len(row.Targets) < 2 {
		return ErrMapDenied
	}
	item, err := s.meta.GetItemByIDForTenant(ctx, row.TenantID, row.SourceItemID)
	if err != nil {
		return ErrMapUnavailable
	}
	current := *row
	if bindWorkspace(&current, conn, item) != nil || current.WorkspacePath != row.WorkspacePath || !reflect.DeepEqual(current.Targets, row.Targets) {
		return ErrMapDenied
	}
	src.WorkspaceSHA256 = commonjson.String(item.Attributes, "storage", "content_hash")
	if commonjson.String(item.Attributes, "storage", "content_hash_algorithm") != "sha256" || len(src.WorkspaceSHA256) != sha256.Size*2 {
		return ErrMapDenied
	}
	src.Dependencies = row.Targets[1:]
	src.DefinitionHash, err = outputHash(row.Name, row.ServingEngineID, row.MapName, row.RemoteName, row.WorkspacePath, strings.TrimRight(plugin.GetString(conn, "base_url"), "/"), row.Targets, src.WorkspaceSHA256)
	if err != nil {
		return ErrMapDenied
	}
	return nil
}

func validMapSourcePath(value, ext string) bool {
	return !path.IsAbs(value) && path.Clean(value) == value && !strings.HasPrefix(value, "../") &&
		strings.EqualFold(path.Ext(value), ext) && !strings.ContainsAny(value, "\\\x00\r\n")
}

type mapPublication interface {
	Publish(context.Context, plugin.ConnectionInfo) error
	MapCapabilities(context.Context, plugin.ConnectionInfo) (wms.Capabilities, error)
	GetMap(context.Context, plugin.ConnectionInfo, wms.MapView) ([]byte, error)
}

func (s *MapService) engine(ctx context.Context, row *models.MapService) (*commonmodels.Engine, error) {
	engine, err := s.system.WithTenantID(row.TenantID).GetEngine(ctx, row.ServingEngineID)
	if err != nil || engine == nil || engine.ID != row.ServingEngineID || engine.TenantID == nil || *engine.TenantID != row.TenantID ||
		!mapEngineType(engine.EngineType) || engine.EngineOrigin != "general" || engine.IsBuiltin ||
		engine.LifecycleState != commonmodels.EngineLifecycleActive || engine.ConnectionStatus != commonmodels.EngineConnectionOnline {
		return nil, ErrMapUnavailable
	}
	return engine, nil
}

func mapEngineType(kind string) bool {
	return kind == supermap_iserver.Type || spatialTableEngine(kind)
}

func spatialTableEngine(kind string) bool {
	return kind == geo.Type || kind == mapRuntime.Type
}

func (s *MapService) bindSpatialTable(ctx context.Context, row *models.MapService, sourceEngineID uint) error {
	item, err := s.meta.GetItemByIDForTenant(ctx, row.TenantID, row.SourceItemID)
	if err != nil {
		return fmt.Errorf("%w: PostGIS table metadata", ErrMapUnavailable)
	}
	if item == nil || item.ID != row.SourceItemID || item.TenantID != row.TenantID ||
		item.EngineID != sourceEngineID || item.ItemType != "table" ||
		item.Name != row.MapName || !geo.ValidName(item.Name) ||
		commonjson.String(item.Attributes, "type_info.table.native", "relkind") != "r" {
		return ErrMapDefinition
	}
	namespace, name, ok := strings.Cut(item.FullName, ".")
	if !ok || namespace == "" || name != item.Name {
		return ErrMapDefinition
	}
	row.Targets = []plugin.EngineCatalogPath{plugin.TabularItemPath(item.EngineID, plugin.EngineCatalogTermSchema, namespace, name)}
	return nil
}

func (s *MapService) spatialTableSource(ctx context.Context, tenant, sourceEngineID uint) (*commonmodels.Engine, error) {
	source, err := s.system.WithTenantID(tenant).GetEngine(ctx, sourceEngineID)
	if err != nil || source == nil || source.ID != sourceEngineID || source.TenantID == nil ||
		*source.TenantID != tenant || source.EngineType != "postgresql" || source.LifecycleState != commonmodels.EngineLifecycleActive {
		return nil, ErrMapUnavailable
	}
	return source, nil
}

func (s *MapService) bindPublication(ctx context.Context, row *models.MapService, kind string, info plugin.ConnectionInfo) error {
	switch kind {
	case supermap_iserver.Type:
		return s.bind(ctx, row, info)
	case geo.Type:
		c, err := geo.NewConnection(info)
		if err != nil {
			return ErrMapDefinition
		}
		row.UpstreamStore = c.Base + c.StorePath()
		return s.bindSpatialTable(ctx, row, c.SourceEngineID)
	case mapRuntime.Type:
		c, err := mapRuntime.NewConnection(info)
		if err != nil {
			return ErrMapDefinition
		}
		if err := s.bindSpatialTable(ctx, row, c.SourceEngineID); err != nil {
			return err
		}
		_, err = s.mapServerPublication(ctx, row, c, true)
		return err
	default:
		return ErrMapDefinition
	}
}

func (s *MapService) mapServerPublication(ctx context.Context, row *models.MapService, c mapRuntime.Connection, initial bool) (mapPublication, error) {
	if !path.IsAbs(s.mapServer.Directory) {
		return nil, ErrMapUnavailable
	}
	if len(row.Targets) != 1 || len(row.Targets[0].Segments) != 3 || row.Targets[0].EngineID != c.SourceEngineID {
		return nil, ErrMapDefinition
	}
	target := row.Targets[0]
	schema, table := target.Segments[1].Name, target.Segments[2].Name
	source, err := s.spatialTableSource(ctx, row.TenantID, target.EngineID)
	if err != nil {
		return nil, err
	}
	database, err := mapserver.ConnectionURL(source, c.Reader, s.mapServer.LoopbackHost)
	if err != nil {
		return nil, err
	}
	binding := fmt.Sprintf("mapserver:%x", sha256.Sum256([]byte(c.Base+"\x00"+database.String())))
	// Keep the technical connection and the approved spatial projection
	// together. Existing Mapfiles have only the connection digest.
	bindSource := func(ctx context.Context) (mapserver.Source, error) {
		item, err := s.meta.GetItemByIDForTenant(ctx, row.TenantID, row.SourceItemID)
		if err != nil {
			return mapserver.Source{}, ErrMapUnavailable
		}
		if item == nil || item.TenantID != row.TenantID || item.ID != row.SourceItemID || item.EngineID != source.ID ||
			item.ItemType != "table" || item.FullName != schema+"."+table {
			return mapserver.Source{}, ErrMapDefinition
		}
		spatial := datatype.SpatialInfoFromPayload(commonjson.Section(item.Attributes, "capabilities.spatial"))
		facts := datatype.TableInfoFromPayload(commonjson.Section(item.Attributes, "type_info.table"), table)
		result, err := mapserver.SpatialSource(schema, table, spatial, facts)
		if err != nil {
			return mapserver.Source{}, err
		}
		if initial || row.SourceRevision != "" {
			signature, err := outputHash(result.Key, result.Geometry, result.Kind, result.SRID, result.EPSG)
			if err != nil {
				return mapserver.Source{}, ErrMapDefinition
			}
			if initial {
				row.UpstreamStore = binding + ":" + signature
			} else if row.UpstreamStore != binding+":"+signature {
				return mapserver.Source{}, ErrMapDefinition
			}
		}
		return result, nil
	}
	if initial {
		_, err := bindSource(ctx)
		return nil, err
	}
	if (row.SourceRevision == "" && row.UpstreamStore != binding) || (row.SourceRevision != "" && !strings.HasPrefix(row.UpstreamStore, binding+":")) {
		return nil, ErrMapDefinition
	}
	return mapserver.Publication{
		Directory: s.mapServer.Directory, Alias: row.RemoteName, DatabaseURL: database,
		BindSource: bindSource,
		EnsureRead: func(ctx context.Context, connection mapRuntime.Connection) error {
			return s.tableRead(ctx, source, postgis.Delegation{ProvisionUser: connection.ProvisionUser, ProvisionPassword: connection.ProvisionPassword},
				schema, table, connection.Reader)
		},
	}, nil
}

func (s *MapService) publication(ctx context.Context, row *models.MapService, engine *commonmodels.Engine) (mapPublication, error) {
	if engine.EngineType == supermap_iserver.Type {
		if row.UpstreamStore != "" {
			return nil, ErrMapDefinition
		}
		return iserver.Publication{Name: row.RemoteName, Workspace: row.WorkspacePath, Map: row.MapName}, nil
	}
	if engine.EngineType == mapRuntime.Type {
		c, err := mapRuntime.NewConnection(plugin.ConnectionInfo(engine.ConnectionInfo))
		if err != nil {
			return nil, ErrMapDefinition
		}
		return s.mapServerPublication(ctx, row, c, false)
	}
	return s.geoServerPublication(ctx, row, engine)
}

func (s *MapService) geoServerPublication(ctx context.Context, row *models.MapService, engine *commonmodels.Engine) (geoserver.Publication, error) {
	connection, err := geo.NewConnection(plugin.ConnectionInfo(engine.ConnectionInfo))
	if err != nil || len(row.Targets) != 1 || len(row.Targets[0].Segments) != 3 || row.Targets[0].EngineID != connection.SourceEngineID {
		return geoserver.Publication{}, ErrMapDefinition
	}
	target := row.Targets[0]
	source, err := s.spatialTableSource(ctx, row.TenantID, target.EngineID)
	if err != nil {
		return geoserver.Publication{}, err
	}
	return geoserver.Publication{
		StoreBinding: row.UpstreamStore, Versioned: row.SourceRevision != "",
		Database: plugin.GetString(plugin.ConnectionInfo(source.ConnectionInfo), "database"),
		Schema:   target.Segments[1].Name, Table: target.Segments[2].Name, RemoteName: row.RemoteName,
		EnsureRead: func(ctx context.Context, c geo.Connection, reader string) error {
			return s.tableRead(ctx, source, postgis.Delegation{ProvisionUser: c.ProvisionUser, ProvisionPassword: c.ProvisionPassword}, target.Segments[1].Name, target.Segments[2].Name, reader)
		}}, nil
}

func (s *MapService) allowPublishSources(ctx context.Context, row *models.MapService, credential string) (func(), error) {
	if err := s.system.WithTenantID(row.TenantID).CheckServiceMapPublishRead(ctx, credential, row.Targets); err != nil {
		if errors.Is(err, client.ErrManagerPreviewReadDenied) || errors.Is(err, client.ErrManagerPreviewCredentialRejected) {
			return nil, ErrMapDenied
		}
		return nil, ErrMapUnavailable
	}
	return s.protectMapSources(ctx, row)
}

func (s *MapService) protectMapSources(ctx context.Context, row *models.MapService) (func(), error) {
	sourceType := "nfs"
	if row.UpstreamStore != "" {
		sourceType = "postgresql"
	}
	source, err := plugin.Get(sourceType)
	if err != nil {
		return nil, ErrMapUnavailable
	}
	release, err := s.protection.BeginCatalogPaths(ctx, row.TenantID, source, row.Targets)
	if errors.Is(err, dataprotection.ErrDenied) {
		return nil, ErrMapDenied
	}
	if err != nil {
		return nil, ErrMapUnavailable
	}
	return release, nil
}

func (s *MapService) Publish(ctx context.Context, tenant, actor, id uint, version int64, credential string) (*models.MapService, error) {
	var row models.MapService
	db := s.db.WithContext(ctx)
	if err := db.Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error; err != nil {
		return nil, err
	}
	if err := s.checkMapManager(ctx, tenant, actor, &row); err != nil {
		return nil, err
	}
	if row.Version != version {
		return nil, commonapi.ErrConflict
	}
	if row.Published && !row.Offline {
		return &row, nil
	}
	engine, err := s.engine(ctx, &row)
	if err != nil {
		return nil, err
	}
	connection := plugin.ConnectionInfo(engine.ConnectionInfo)
	originalName := row.RemoteName
	initial := originalName == ""
	if initial && row.SourceRevision != "" {
		return nil, ErrMapDenied
	}
	if initial {
		if err := s.bindPublication(ctx, &row, engine.EngineType, connection); err != nil {
			return nil, err
		}
		row.RemoteName = "addp-" + strings.ReplaceAll(uuid.NewString(), "-", "")
		row.PublisherID = actor
		if engine.EngineType == mapRuntime.Type {
			row.SourceRevision = uuid.NewString()
		}
	}
	// A draft may already have an upstream alias. Never upgrade an
	// unbound published map or issue a second grant on a bound retry.
	bindWorkspaceGrant := engine.EngineType == supermap_iserver.Type && !row.Published && row.SourceRevision == ""
	bindGeo := engine.EngineType == geo.Type && !row.Published && row.SourceRevision == ""
	var release func()
	if bindWorkspaceGrant || initial && engine.EngineType == mapRuntime.Type {
		// Check protection before requesting an independent source grant.
		release, err = s.protectMapSources(ctx, &row)
	} else if row.SourceRevision != "" {
		if err := s.mapSource(ctx, &row, engine, false, ""); err != nil {
			return nil, err
		}
		release, err = s.protectMapSources(ctx, &row)
	} else {
		release, err = s.allowPublishSources(ctx, &row, credential)
	}
	if err != nil {
		return nil, err
	}
	defer release()
	if bindGeo {
		// Only inspect the upstream after checking the publisher and protection.
		// The final alias and store identity must be fixed before issuance.
		p, err := s.geoServerPublication(ctx, &row, engine)
		if err != nil {
			return nil, err
		}
		row.RemoteName, row.UpstreamStore, err = p.Bind(ctx, connection)
		if err != nil {
			return nil, errors.Join(ErrMapUnavailable, err)
		}
	}
	if bindGeo || bindWorkspaceGrant {
		row.PublisherID = actor
		row.SourceRevision = uuid.NewString()
	}
	if initial || bindGeo || bindWorkspaceGrant {
		// Reserve only after rechecking the manager, version and unbound state.
		// Retrying a failed activation reuses this binding and edit version.
		_, err = s.withLockedMap(ctx, tenant, actor, id, version, func(tx *gorm.DB, current *models.MapService) error {
			if current.RemoteName != originalName || current.SourceRevision != "" || current.Published {
				return ErrMapInProgress
			}
			if err := s.mapSource(ctx, &row, engine, true, credential); err != nil {
				return err
			}
			return tx.Model(current).Select("SourceRevision", "PublisherID", "RemoteName", "WorkspacePath", "UpstreamStore", "Targets").Updates(&row).Error
		})
		if err != nil {
			return nil, err
		}
	}
	publication, err := s.publication(ctx, &row, engine)
	if err != nil {
		return nil, err
	}
	// The binding must already be committed. If the remote write succeeds
	// but its reply is lost, a peer can resume that exact object.
	return s.changePublication(ctx, actor, row, func() error {
		if row.Published && engine.EngineType == supermap_iserver.Type {
			_, err = publication.MapCapabilities(ctx, connection)
		} else {
			err = publication.Publish(ctx, connection)
		}
		if err != nil {
			return fmt.Errorf("%w: %w", ErrMapUnavailable, err)
		}
		return nil
	})
}

func (s *MapService) Offline(ctx context.Context, tenant, actor, id uint, version int64) (*models.MapService, error) {
	var row models.MapService
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error; err != nil {
		return nil, err
	}
	if err := s.checkMapManager(ctx, tenant, actor, &row); err != nil {
		return nil, err
	}
	if row.Version != version {
		return nil, commonapi.ErrConflict
	}
	if !row.Published {
		return nil, ErrMapDraft
	}
	return s.changePublication(ctx, actor, row, nil)
}

// A title change must never provision an engine or renew a source grant.
func (s *MapService) UpdateTitle(ctx context.Context, tenant, actor, id uint, version int64, title string) (*models.MapService, error) {
	title = strings.TrimSpace(title)
	if title == "" || len([]rune(title)) > 200 {
		return nil, ErrMapDefinition
	}
	return s.updateMap(ctx, tenant, actor, id, version, func(row *models.MapService) (map[string]any, error) {
		return map[string]any{"title": title}, nil
	})
}

func (s *MapService) updateMap(ctx context.Context, tenant, actor, id uint, version int64, change func(*models.MapService) (map[string]any, error)) (*models.MapService, error) {
	return s.withLockedMap(ctx, tenant, actor, id, version, func(tx *gorm.DB, row *models.MapService) error {
		updates, err := change(row)
		if err != nil || len(updates) == 0 {
			return err
		}
		updates["version"] = version + 1
		result := tx.Model(row).Where("tenant_id = ? AND version = ?", tenant, version).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return commonapi.ErrConflict
		}
		return nil
	})
}

// Hold the same nonblocking lock for management writes and remote activation.
// A peer cannot report an offline success while a restore is in progress.
func (s *MapService) withLockedMap(ctx context.Context, tenant, actor, id uint, version int64, change func(*gorm.DB, *models.MapService) error) (*models.MapService, error) {
	var row models.MapService
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "55P03" || platformmysql.IsNowaitConflict(tx, err) {
				return ErrMapInProgress
			}
			return err
		}
		locked := *s
		locked.db = tx
		if err := locked.checkMapManager(ctx, tenant, actor, &row); err != nil {
			return err
		}
		if row.Version != version {
			return commonapi.ErrConflict
		}
		return change(tx, &row)
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *MapService) changePublication(ctx context.Context, actor uint, expected models.MapService, publish func() error) (*models.MapService, error) {
	return s.updateMap(ctx, expected.TenantID, actor, expected.ID, expected.Version, func(row *models.MapService) (map[string]any, error) {
		if row.RemoteName != expected.RemoteName || row.SourceRevision != expected.SourceRevision ||
			row.Published != expected.Published || row.Offline != expected.Offline {
			return nil, ErrMapInProgress
		}
		if publish == nil {
			if row.Offline {
				return nil, nil
			}
			return map[string]any{"offline": true}, nil
		}
		if err := publish(); err != nil {
			return nil, err
		}
		// The remote probe may have outlived the bound service grant.
		if err := s.CheckMapDelivery(ctx, row); err != nil {
			return nil, err
		}
		return map[string]any{"published": true, "offline": false}, nil
	})
}

func (s *MapService) Access(ctx context.Context, tenant, actor, membership uint, consumer *client.APIConsumerCredentialValidationResponse, name string, canSelfCheck bool) (*models.MapService, mapPublication, plugin.ConnectionInfo, func(), error) {
	var row models.MapService
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND name = ? AND published = ?", tenant, name, true).Take(&row).Error; err != nil {
		return nil, nil, nil, nil, err
	}
	if consumer != nil {
		if !consumer.Valid || consumer.TenantID != row.TenantID || !consumer.Allows(client.APIConsumerServiceReference{ServiceType: "map", ServiceID: row.ID}) {
			return nil, nil, nil, nil, ErrMapDenied
		}
	} else if err := s.allowMapInvocation(ctx, &row, actor, membership, canSelfCheck); err != nil {
		return nil, nil, nil, nil, err
	}
	if row.Offline {
		return nil, nil, nil, nil, ErrMapOffline
	}
	engine, err := s.engine(ctx, &row)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if row.SourceRevision != "" {
		if err := s.mapSource(ctx, &row, engine, false, ""); err != nil {
			return nil, nil, nil, nil, err
		}
	} else {
		check := client.ServiceMapRenderReadRequest{PublisherID: int64(row.PublisherID), Targets: row.Targets}
		if err := s.system.WithTenantID(tenant).CheckServiceMapRenderRead(ctx, check); err != nil {
			if errors.Is(err, client.ErrManagerPreviewReadDenied) {
				return nil, nil, nil, nil, ErrMapDenied
			}
			return nil, nil, nil, nil, ErrMapUnavailable
		}
	}
	release, err := s.protectMapSources(ctx, &row)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	publication, err := s.publication(ctx, &row, engine)
	if err != nil {
		release()
		return nil, nil, nil, nil, err
	}
	return &row, publication, plugin.ConnectionInfo(engine.ConnectionInfo), release, nil
}

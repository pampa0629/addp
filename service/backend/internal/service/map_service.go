package service

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	"github.com/addp/common/engine/plugins/supermap_iserver"
	commonjson "github.com/addp/common/jsonmap"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/geoserver"
	"github.com/addp/service/internal/iserver"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/protection"
	"github.com/addp/service/internal/wms"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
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

type MapService struct {
	db         *gorm.DB
	system     *client.SystemServiceClient
	meta       *client.MetaClient
	protection *protection.Gate
	tableRead  geoserver.TableRead
	origin     string
}

func NewMapService(db *gorm.DB, system *client.SystemServiceClient, meta *client.MetaClient, gate *protection.Gate, origin string, tableRead geoserver.TableRead) *MapService {
	return &MapService{db: db, system: system, meta: meta, protection: gate, origin: origin, tableRead: tableRead}
}

func (s *MapService) URL(name string) string { return s.origin + "/wms/" + name }

func (s *MapService) List(ctx context.Context, tenant uint) ([]models.MapService, error) {
	items := []models.MapService{}
	err := s.db.WithContext(ctx).Where("tenant_id = ?", tenant).Order("id DESC").Find(&items).Error
	return items, err
}

func (s *MapService) Create(ctx context.Context, tenant uint, definition models.MapDefinition) (*models.MapService, error) {
	if !mapServiceName.MatchString(definition.Name) {
		return nil, ErrMapServiceName
	}
	if strings.TrimSpace(definition.Title) == "" || !iserver.ValidMapName(definition.MapName) {
		return nil, ErrMapDefinition
	}
	row := models.MapService{TenantID: tenant, MapDefinition: definition}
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
	var myErr *mysql.MySQLError
	return errors.As(err, &myErr) && myErr.Number == 1062 &&
		(strings.HasSuffix(myErr.Message, ".idx_map_services_name'") ||
			strings.HasSuffix(myErr.Message, "'idx_map_services_name'"))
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
	return kind == supermap_iserver.Type || kind == geo.Type
}

func (s *MapService) bindGeoServer(ctx context.Context, row *models.MapService, info plugin.ConnectionInfo) error {
	connection, err := geo.NewConnection(info)
	if err != nil {
		return ErrMapDefinition
	}
	item, err := s.meta.GetItemByIDForTenant(ctx, row.TenantID, row.SourceItemID)
	if err != nil {
		return fmt.Errorf("%w: PostGIS table metadata", ErrMapUnavailable)
	}
	if item == nil || item.ID != row.SourceItemID || item.TenantID != row.TenantID ||
		item.EngineID != connection.SourceEngineID || item.ItemType != "table" ||
		item.Name != row.MapName || !geo.ValidName(item.Name) ||
		commonjson.String(item.Attributes, "type_info.table.native", "relkind") != "r" {
		return ErrMapDefinition
	}
	namespace, name, ok := strings.Cut(item.FullName, ".")
	if !ok || namespace == "" || name != item.Name {
		return ErrMapDefinition
	}
	row.UpstreamStore = connection.Base + connection.StorePath()
	row.Targets = []plugin.EngineCatalogPath{plugin.TabularItemPath(item.EngineID, plugin.EngineCatalogTermSchema, namespace, name)}
	return nil
}

func (s *MapService) publication(ctx context.Context, row *models.MapService, engine *commonmodels.Engine) (mapPublication, error) {
	if engine.EngineType == supermap_iserver.Type {
		if row.UpstreamStore != "" {
			return nil, ErrMapDefinition
		}
		return iserver.Publication{Name: row.RemoteName, Workspace: row.WorkspacePath, Map: row.MapName}, nil
	}
	connection, err := geo.NewConnection(plugin.ConnectionInfo(engine.ConnectionInfo))
	if err != nil || len(row.Targets) != 1 || len(row.Targets[0].Segments) != 3 || row.Targets[0].EngineID != connection.SourceEngineID {
		return nil, ErrMapDefinition
	}
	target := row.Targets[0]
	source, err := s.system.WithTenantID(row.TenantID).GetEngine(ctx, target.EngineID)
	if err != nil || source == nil || source.ID != target.EngineID || source.TenantID == nil ||
		*source.TenantID != row.TenantID || source.EngineType != "postgresql" || source.LifecycleState != commonmodels.EngineLifecycleActive {
		return nil, ErrMapUnavailable
	}
	return geoserver.Publication{StoreURL: row.UpstreamStore, Database: plugin.GetString(plugin.ConnectionInfo(source.ConnectionInfo), "database"),
		Schema: target.Segments[1].Name, Table: target.Segments[2].Name, RemoteName: row.RemoteName,
		EnsureRead: func(ctx context.Context, c geo.Connection, reader string) error {
			return s.tableRead(ctx, source, c, target.Segments[1].Name, target.Segments[2].Name, reader)
		}}, nil
}

func (s *MapService) allowSources(ctx context.Context, row *models.MapService, credential string, publish bool) (func(), error) {
	system := s.system.WithTenantID(row.TenantID)
	check := system.CheckServiceMapPreviewRead
	if publish {
		check = system.CheckServiceMapPublishRead
	}
	if err := check(ctx, credential, row.Targets); err != nil {
		if errors.Is(err, client.ErrManagerPreviewReadDenied) || errors.Is(err, client.ErrManagerPreviewCredentialRejected) {
			return nil, ErrMapDenied
		}
		return nil, ErrMapUnavailable
	}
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

func (s *MapService) Publish(ctx context.Context, tenant, actor, id uint, credential string) (*models.MapService, error) {
	var row models.MapService
	db := s.db.WithContext(ctx)
	if err := db.Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error; err != nil {
		return nil, err
	}
	if row.PublisherID != 0 && row.PublisherID != actor {
		return nil, ErrMapDenied
	}
	if row.Published && !row.Offline {
		return &row, nil
	}
	engine, err := s.engine(ctx, &row)
	if err != nil {
		return nil, err
	}
	connection := plugin.ConnectionInfo(engine.ConnectionInfo)
	initial := row.RemoteName == ""
	if initial {
		bind := s.bind
		if engine.EngineType == geo.Type {
			bind = s.bindGeoServer
		}
		if err := bind(ctx, &row, connection); err != nil {
			return nil, err
		}
	}
	release, err := s.allowSources(ctx, &row, credential, true)
	if err != nil {
		return nil, err
	}
	defer release()
	if initial {
		row.RemoteName = "addp-" + strings.ReplaceAll(uuid.NewString(), "-", "")
		row.PublisherID = actor
		result := db.Model(&row).Where("remote_name = ''").Select("PublisherID", "RemoteName", "WorkspacePath", "UpstreamStore", "Targets").Updates(&row)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, ErrMapInProgress
		}
	}
	// A project feature remains read-only. Persist an owned alias before the
	// first REST write so retries and WMS reads keep the same remote object.
	if engine.EngineType == geo.Type && !row.Published && !strings.HasPrefix(row.RemoteName, geo.ManagedPrefix) {
		c, err := geo.NewConnection(connection)
		if err != nil {
			return nil, ErrMapDefinition
		}
		var existing json.RawMessage
		err = c.ReadJSON(ctx, c.StorePath()+"/featuretypes/"+row.MapName+".json", &existing)
		if errors.Is(err, geo.ErrNotFound) {
			id := uuid.New()
			layer := geo.ManagedPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(id[:]))
			result := db.Model(&row).Where("remote_name = ? AND published = ?", row.RemoteName, false).Update("remote_name", layer)
			if result.Error != nil {
				return nil, result.Error
			}
			if result.RowsAffected != 1 {
				return nil, ErrMapInProgress
			}
			row.RemoteName = layer
		} else if err != nil {
			return nil, errors.Join(ErrMapUnavailable, geoserver.ErrLayerRead, err)
		}
	}
	publication, err := s.publication(ctx, &row, engine)
	if err != nil {
		return nil, err
	}
	if row.Published {
		if engine.EngineType == geo.Type {
			err = publication.Publish(ctx, connection)
		} else {
			_, err = publication.MapCapabilities(ctx, connection)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrMapUnavailable, err)
		}
		if err := db.Model(&row).Update("offline", false).Error; err != nil {
			return nil, err
		}
		row.Offline = false
		return &row, nil
	}
	if err := publication.Publish(ctx, connection); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMapUnavailable, err)
	}
	if err := db.Model(&row).Update("published", true).Error; err != nil {
		return nil, err
	}
	row.Published = true
	return &row, nil
}

func (s *MapService) Offline(ctx context.Context, tenant, actor, id uint) (*models.MapService, error) {
	var row models.MapService
	db := s.db.WithContext(ctx)
	if err := db.Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error; err != nil {
		return nil, err
	}
	if !row.Published {
		return nil, ErrMapDraft
	}
	if row.PublisherID != actor {
		return nil, ErrMapDenied
	}
	if !row.Offline {
		if err := db.Model(&row).Update("offline", true).Error; err != nil {
			return nil, err
		}
		row.Offline = true
	}
	return &row, nil
}

func (s *MapService) Access(ctx context.Context, tenant, actor uint, name, credential string) (*models.MapService, mapPublication, plugin.ConnectionInfo, func(), error) {
	var row models.MapService
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND name = ? AND published = ?", tenant, name, true).Take(&row).Error; err != nil {
		return nil, nil, nil, nil, err
	}
	if row.PublisherID != actor {
		return nil, nil, nil, nil, ErrMapDenied
	}
	if row.Offline {
		return nil, nil, nil, nil, ErrMapOffline
	}
	release, err := s.allowSources(ctx, &row, credential, false)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	engine, err := s.engine(ctx, &row)
	if err != nil {
		release()
		return nil, nil, nil, nil, err
	}
	publication, err := s.publication(ctx, &row, engine)
	if err != nil {
		release()
		return nil, nil, nil, nil, err
	}
	return &row, publication, plugin.ConnectionInfo(engine.ConnectionInfo), release, nil
}

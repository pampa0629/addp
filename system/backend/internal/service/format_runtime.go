package service

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format/external"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/gorm"
)

// Discovery never uses an ADDP token. The remote declaration cannot choose the
// destination, register workflow operators, or grant a tenant access.
func (s *EngineService) discoverFormats(ctx context.Context, origin string) (*models.JSONString, error) {
	ctx, cancel := context.WithTimeout(ctx, engineConnectionProbeTimeout)
	defer cancel()
	discover := s.formatDiscovery
	if discover == nil {
		discover = external.DiscoverRuntime
	}
	resp, err := discover(ctx, origin)
	if err != nil {
		return nil, commonapi.ErrBadRequest
	}
	defer resp.Body.Close()
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || resp.StatusCode != http.StatusOK || media != "application/json" {
		return nil, commonapi.ErrBadRequest
	}
	const max = 1 << 20
	payload, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || len(payload) > max {
		return nil, commonapi.ErrBadRequest
	}
	releases, err := repository.DiscoverFormatReleases(payload)
	if err != nil {
		return nil, err
	}
	caps, err := plugin.MarshalEngineCapabilities(plugin.EngineCapabilities{
		SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: external.RuntimeEngineType, EngineFamily: "format",
		Extensions: map[string]any{"format_plugins": releases},
	})
	if err != nil {
		return nil, err
	}
	return toJSONStringPtr(caps), nil
}

func (s *EngineService) PrepareFormatRuntime(ctx context.Context, name, origin string) (*models.Engine, error) {
	host, port, err := external.RuntimeOrigin(origin)
	if err != nil || strings.TrimSpace(name) == "" {
		return nil, commonapi.ErrBadRequest
	}
	conn := models.ConnectionInfo{"protocol": "https", "host": host, "port": port}
	key, err := buildConnectionIdentityKey(external.RuntimeEngineType, conn)
	if err != nil {
		return nil, commonapi.ErrBadRequest
	}
	caps, err := s.discoverFormats(ctx, "https://"+net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	return &models.Engine{Name: strings.TrimSpace(name), EngineType: external.RuntimeEngineType, EngineOrigin: "extension",
		RuntimeRegistrar: repository.FormatRuntimeRegistrar, ConnectionInfo: conn, IdentityKey: key, Capabilities: caps,
		LifecycleState: models.EngineLifecycleActive, ConnectionStatus: models.EngineConnectionOnline, LastCheckAt: &now,
		Version: 1, ExternalArtifactPolicy: models.ExternalArtifactPolicyDelete}, nil
}

// RegisterFormatRuntime runs inside the same transaction as its audit entry.
// Re-registering an address cannot replace an instance or change its lifecycle.
func RegisterFormatRuntime(tx *gorm.DB, engine *models.Engine) error {
	repo := repository.NewEngineRepository(tx)
	_, err := repo.FindByIdentityKey(engine.EngineType, nil, engine.IdentityKey)
	if err == nil {
		return commonapi.ErrConflict
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return repo.Create(engine)
}

func isFormatRuntime(engine *models.Engine) bool {
	return engine.EngineType == external.RuntimeEngineType && engine.TenantID == nil && !engine.IsBuiltin &&
		engine.RuntimeRegistrar == repository.FormatRuntimeRegistrar
}

func (s *EngineService) checkFormatRuntime(engine *models.Engine) bool {
	if !isFormatRuntime(engine) || engine.LifecycleState != models.EngineLifecycleActive {
		return false
	}
	info := plugin.ConnectionInfo(engine.ConnectionInfo)
	origin := plugin.GetString(info, "protocol") + "://" + net.JoinHostPort(plugin.GetString(info, "host"), strconv.Itoa(plugin.GetInt(info, "port")))
	caps, err := s.discoverFormats(context.Background(), origin)
	if err == nil && (engine.Capabilities == nil || !capabilitiesJSONEqual(string(*caps), string(*engine.Capabilities))) {
		engine.Capabilities = caps
		err = s.persistCapabilities(engine)
	}
	if err != nil {
		_ = s.updateConnectionStatusForAddress(engine.ID, &engine.IdentityKey, models.EngineConnectionOffline, "格式声明不可用", "")
		return false
	}
	return s.updateConnectionStatusForAddress(engine.ID, &engine.IdentityKey, models.EngineConnectionOnline, "格式声明已核验", "") == nil
}

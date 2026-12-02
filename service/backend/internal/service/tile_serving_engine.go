package service

import (
	"context"
	"errors"

	"github.com/addp/common/engine/plugin"
	native "github.com/addp/common/engine/plugins/native_serving"
	"github.com/addp/common/engine/selection"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/models"
)

var ErrServingUnavailable = errors.New("bound serving engine unavailable")

// AttachNativeServingEngine adopts only pre-binding tile definitions at the registered native endpoint.
func (s *TileServiceService) AttachNativeServingEngine(ctx context.Context, id uint) error {
	if id == 0 {
		return ErrServingUnavailable
	}
	if err := s.repo.BindUnassignedNativeServices(ctx, id); err != nil {
		return err
	}
	s.nativeID.Store(uint64(id))
	return nil
}

type TileServingEngineOption struct {
	ID               uint                        `json:"id"`
	Name             string                      `json:"name"`
	ConnectionStatus string                      `json:"connection_status"`
	Publications     []plugin.ServingPublication `json:"publications"`
}

func (s *TileServiceService) tileEngineOption(d *commonmodels.EngineRuntimeDescriptor) (*TileServingEngineOption, error) {
	if d == nil || d.ID == 0 || d.ID != uint(s.nativeID.Load()) || d.EngineType != native.Type || !d.IsBuiltin || d.LifecycleState != commonmodels.EngineLifecycleActive {
		return nil, nil
	}
	caps, err := selection.ParseCapabilities(d.Capabilities)
	if err != nil {
		return nil, err
	}
	if caps == nil || caps.Serving == nil {
		return nil, nil
	}
	option := &TileServingEngineOption{ID: d.ID, Name: d.Name, ConnectionStatus: d.ConnectionStatus}
	for _, p := range caps.Serving.Publications {
		if p.ServiceType == "tile" {
			option.Publications = append(option.Publications, p)
		}
	}
	if len(option.Publications) == 0 {
		return nil, nil
	}
	return option, nil
}

func (s *TileServiceService) ListServingEngines(ctx context.Context, tenantID uint) ([]TileServingEngineOption, error) {
	engines, err := s.system.WithTenantID(tenantID).ListEngineRuntimeDescriptors(ctx)
	if err != nil {
		return nil, err
	}
	options := []TileServingEngineOption{}
	for i := range engines {
		option, err := s.tileEngineOption(&engines[i])
		if err != nil {
			return nil, err
		}
		if option != nil {
			options = append(options, *option)
		}
	}
	return options, nil
}

func (s *TileServiceService) boundTileCapabilities(ctx context.Context, tenantID, id uint) (*plugin.ServingCapabilities, error) {
	if id == 0 || id != uint(s.nativeID.Load()) {
		return nil, ErrServingUnavailable
	}
	d, err := s.system.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, id)
	if err != nil {
		return nil, errors.Join(ErrServingUnavailable, err)
	}
	option, err := s.tileEngineOption(d)
	if err != nil || option == nil || option.ConnectionStatus != commonmodels.EngineConnectionOnline {
		return nil, ErrServingUnavailable
	}
	return &plugin.ServingCapabilities{Publications: option.Publications}, nil
}

func (s *TileServiceService) CheckServingEngine(ctx context.Context, svc *models.TileService, protocol string) error {
	caps, err := s.boundTileCapabilities(ctx, svc.TenantID, svc.ServingEngineID)
	if err != nil {
		return err
	}
	for _, layer := range svc.Layers {
		p := native.TilePublication(layer.LayerType, protocol)
		if !caps.Supports(p) {
			return ErrServingUnavailable
		}
	}
	return nil
}

// The native tile definition can independently enable XYZ and OGC Tiles after publication.
// WMTS capabilities follow XYZ. Every attached layer must support that definition.
func (s *TileServiceService) requireLayerEngine(ctx context.Context, tenantID, id uint, layerType string) error {
	caps, err := s.boundTileCapabilities(ctx, tenantID, id)
	if err != nil {
		return err
	}
	for _, protocol := range []string{"xyz", "ogc_tiles", "wmts"} {
		if !caps.Supports(native.TilePublication(layerType, protocol)) {
			return ErrServingUnavailable
		}
	}
	return nil
}

var ErrTileProtocol = errors.New("unsupported tile protocol configuration")

func validateTileSwitches(switches map[string]interface{}) error {
	for name, raw := range switches {
		if name != "xyz" && name != "ogc_tiles" {
			return ErrTileProtocol
		}
		settings, ok := raw.(map[string]interface{})
		if !ok {
			return ErrTileProtocol
		}
		if _, ok := settings["enabled"].(bool); !ok {
			return ErrTileProtocol
		}
	}
	return nil
}
